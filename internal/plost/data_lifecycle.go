package plost

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	retentionSettingKey = "retention_days"
	retentionInterval   = time.Hour
)

var allowedRetentionDays = []int{0, 90, 180, 365, 730}

func (a *App) invalidateComputedCaches() {
	a.clearHistorySnapshots()
	a.trendMu.Lock()
	clear(a.trends)
	a.trendMu.Unlock()
	a.summaries.mu.Lock()
	clear(a.summaries.entries)
	a.summaries.mu.Unlock()
	a.minuteRankings.mu.Lock()
	clear(a.minuteRankings.generations)
	a.minuteRankings.mu.Unlock()
	a.monthIndex.invalidate()
	a.sessions.clear()
	a.invalidateSiteCache()
}

// invalidateHistory bumps the data epoch and clears computed caches after events are imported, cleared, or pruned.
func (a *App) invalidateHistory(clearLiveSiteID int64) {
	a.collectMu.Lock()
	a.mu.Lock()
	a.epoch++
	if clearLiveSiteID > 0 {
		a.live.clearSite(clearLiveSiteID)
	}
	a.invalidateComputedCaches()
	a.mu.Unlock()
	a.collectMu.Unlock()
	if a.geoManaged() && a.geoUpdating.Load() {
		a.startGeoUpdate() // a download started before cannot save under the new epoch; run it again
	}
	a.changes.notify()
}

func (a *App) deleteEventBatch(ctx context.Context, epoch uint64, limit int, where string, args ...any) (int64, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.epoch != epoch {
		return 0, failure(409, "数据库在清理期间被恢复，操作已停止")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Older OpenDB libraries materialize every matching ID for a bound LIMIT.
	// Use the internal batch size as a literal, keeping all filters parameterized.
	query := "SELECT id FROM events_v2 WHERE " + where
	if a.isOpenDB() && limit == 64 {
		query += " LIMIT 64"
	} else {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	var ids []any
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	res, err := tx.ExecContext(ctx, "DELETE FROM events_v2 WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", ids...)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	a.clearHistorySnapshots()
	n, _ := res.RowsAffected()
	return n, nil
}

// clearSiteEvents deletes all recorded events for a site in bounded batches while keeping the site, share links,
// API keys, icons, and site check configuration intact.
func (a *App) clearSiteEvents(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("site-clear", a.clientIP(r), 6, 5*time.Minute) {
		return failure(429, "操作过于频繁，请稍后再试")
	}
	var in struct {
		Confirmation string `json:"confirmation"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	a.mu.RLock()
	epoch := a.epoch
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	var maxID int64
	if err == nil {
		_ = a.db.QueryRowContext(r.Context(), "SELECT COALESCE(MAX(id),0) FROM events_v2 WHERE site_id=?", s.ID).Scan(&maxID)
	}
	a.mu.RUnlock()
	if err != nil {
		return failure(404, "网站不存在")
	}
	if in.Confirmation != s.Domain {
		return failure(400, "请输入完整域名以确认清空")
	}

	batchSize := a.deleteBatchSize()
	var deleted int64
	defer func() {
		if deleted > 0 {
			a.invalidateHistory(s.ID)
		} else {
			a.live.clearSite(s.ID)
		}
	}()
	if maxID > 0 {
		for {
			n, err := a.deleteEventBatch(r.Context(), epoch, batchSize, "site_id=? AND id<=?", s.ID, maxID)
			deleted += n
			if err != nil {
				return err
			}
			if n < int64(batchSize) {
				break
			}
		}
	}

	return jsonResponse(w, map[string]any{"ok": true, "deleted": deleted})
}

func (a *App) retentionDays(ctx context.Context) int {
	raw := a.setting(ctx, retentionSettingKey, "0")
	days, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || !slices.Contains(allowedRetentionDays, days) {
		return 0
	}
	return days
}

func (a *App) retentionGet(w http.ResponseWriter, r *http.Request) error {
	return jsonResponse(w, map[string]int{"days": a.retentionDays(r.Context())})
}

func (a *App) retentionPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Days int `json:"days"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !slices.Contains(allowedRetentionDays, in.Days) {
		return failure(400, "不支持的数据保留期")
	}
	if err := a.setSetting(r.Context(), retentionSettingKey, strconv.Itoa(in.Days)); err != nil {
		return err
	}
	a.retentionAt.Store(0)
	return jsonResponse(w, map[string]int{"days": in.Days})
}

// runRetention periodically deletes events older than the configured retention period in bounded batches.
func (a *App) runRetention(ctx context.Context, now time.Time) {
	if !a.retentionMu.TryLock() {
		return
	}
	defer a.retentionMu.Unlock()
	if last := a.retentionAt.Load(); last > 0 && now.Unix()-last < int64(retentionInterval/time.Second) {
		return
	}
	a.mu.RLock()
	epoch := a.epoch
	days := a.retentionDays(ctx)
	a.mu.RUnlock()
	if days <= 0 {
		a.retentionAt.Store(now.Unix())
		return
	}
	cutoff := now.Unix() - int64(days)*86400
	batchSize := a.deleteBatchSize()
	var totalDeleted int64
	var hadErr bool
	const maxRetentionBatches = 40
	for range maxRetentionBatches {
		if ctx.Err() != nil {
			hadErr = true
			break
		}
		n, err := a.deleteEventBatch(ctx, epoch, batchSize, "timestamp<?", cutoff)
		totalDeleted += n
		if err != nil {
			hadErr = true
			break
		}
		if n < int64(batchSize) {
			break
		}
	}
	if hadErr {
		a.retentionFailures.Add(1)
	} else {
		a.retentionSuccess.Store(now.Unix())
	}
	if totalDeleted > 0 {
		a.retentionDeleted.Add(totalDeleted)
		a.invalidateHistory(0)
	}
	if !hadErr && totalDeleted < int64(maxRetentionBatches*batchSize) {
		a.retentionAt.Store(now.Unix())
	} else {
		a.retentionAt.Store(now.Unix() - int64(retentionInterval/time.Second) + 60)
	}
}
