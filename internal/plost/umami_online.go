package plost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Importing from Umami while Plost keeps running. The offline importer (import_umami.go) owns a stopped
// instance and writes everything in one transaction; here collection must go on, so events are written in
// short batches. Every imported row carries source_id "umami:<website>:<event>", which makes a repeat
// import skip what is already there and lets a failed or cancelled run remove exactly what Umami put in.
// A site is only filled up to its first live Plost event, so the two sources never count the same visit.

var umamiBatchSize = 1000 // a variable so tests can make batches small

// umamiConnection is an open Umami snapshot; tests replace it with an in-memory one.
type umamiConnection interface {
	UmamiSource
	Summaries(ctx context.Context) ([]UmamiWebsiteSummary, error)
	Close()
}

type umamiTarget struct {
	WebsiteID string `json:"websiteId"`
	Domain    string `json:"domain"`
}

type umamiJobSite struct {
	WebsiteID       string   `json:"websiteId"`
	Name            string   `json:"name"`
	Domain          string   `json:"domain"`
	Created         bool     `json:"created"`
	Until           int64    `json:"until,omitempty"` // live Plost data starts here; Umami events from then on are left out
	Total           int64    `json:"total"`
	Read            int64    `json:"read"`
	Inserted        int64    `json:"inserted"`
	AlreadyImported int64    `json:"alreadyImported"`
	Skipped         int64    `json:"skipped"`
	OtherTypes      int64    `json:"otherTypes"`
	Days            int      `json:"days"`
	Problems        []string `json:"problems,omitempty"`

	siteID int64
	loc    *time.Location
	window ImportWindow
}

type umamiJob struct {
	Kind       string          `json:"kind"`  // import or remove
	State      string          `json:"state"` // running, done, failed, cancelled
	Phase      string          `json:"phase"` // read, verify, cleanup
	StartedAt  int64           `json:"startedAt"`
	FinishedAt int64           `json:"finishedAt,omitempty"`
	Sites      []*umamiJobSite `json:"sites"`
	Removed    int64           `json:"removed,omitempty"`
	Error      string          `json:"error,omitempty"`

	cancel context.CancelFunc
}

func (a *App) umamiOpen(ctx context.Context, dsn string) (umamiConnection, error) {
	if a.openUmami != nil {
		return a.openUmami(ctx, dsn)
	}
	u, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return nil, failure(400, "请填写 postgres:// 开头的 Umami 数据库地址")
	}
	db, err := OpenUmamiPostgres(ctx, dsn)
	if err != nil {
		var api *apiError
		if errors.As(err, &api) {
			return nil, err
		}
		return nil, failure(400, err.Error())
	}
	return db, nil
}

func (a *App) umamiBusy() bool {
	a.umamiMu.Lock()
	defer a.umamiMu.Unlock()
	return a.umamiJob != nil && a.umamiJob.State == "running"
}

// umamiUpdate changes the shared job under its lock, which the status endpoint also takes.
func (a *App) umamiUpdate(fn func()) {
	a.umamiMu.Lock()
	fn()
	a.umamiMu.Unlock()
}

func (a *App) umamiStatus(w http.ResponseWriter, r *http.Request) error {
	a.umamiMu.Lock()
	body, err := json.Marshal(map[string]any{"job": a.umamiJob})
	a.umamiMu.Unlock()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(body)
	return err
}

// umamiImported lists the sites holding events that came from Umami.
func (a *App) umamiImported(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), `SELECT s.domain, s.name, count(*) FROM events_v2 e JOIN sites s ON s.id=e.site_id
 WHERE e.source_id<>'' AND substr(e.source_id,1,6)='umami:' GROUP BY s.id, s.domain, s.name ORDER BY s.domain`)
	if err != nil {
		return err
	}
	defer rows.Close()
	type imported struct {
		Domain string `json:"domain"`
		Name   string `json:"name"`
		Events int64  `json:"events"`
	}
	out := []imported{}
	for rows.Next() {
		var s imported
		if err := rows.Scan(&s.Domain, &s.Name, &s.Events); err != nil {
			return err
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"sites": out})
}

func (a *App) umamiConnect(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL string `json:"url"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	src, err := a.umamiOpen(r.Context(), in.URL)
	if err != nil {
		return err
	}
	defer src.Close()
	websites, err := src.Summaries(r.Context())
	if err != nil {
		return failure(400, "读取 Umami 网站列表失败："+err.Error())
	}
	return jsonResponse(w, map[string]any{"websites": websites})
}

func (a *App) umamiStart(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		URL      string        `json:"url"`
		Timezone string        `json:"timezone"`
		Sites    []umamiTarget `json:"sites"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Sites) == 0 {
		return failure(400, "请至少选择一个 Umami 网站")
	}
	if in.Timezone == "" {
		in.Timezone = "Etc/UTC"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return failure(400, "时区无效")
	}
	if a.umamiBusy() {
		return failure(409, "已有导入任务正在进行")
	}
	if a.restoreRunning.Load() {
		return failure(409, "备份恢复正在进行，请稍后再导入")
	}
	src, err := a.umamiOpen(r.Context(), in.URL)
	if err != nil {
		return err
	}
	job, err := a.beginUmamiJob("import", func(ctx context.Context, job *umamiJob) error {
		defer src.Close()
		return a.runUmamiImport(ctx, job, src, in.Sites, in.Timezone)
	})
	if err != nil {
		src.Close()
		return err
	}
	return a.writeJob(w, job)
}

func (a *App) umamiCancel(w http.ResponseWriter, r *http.Request) error {
	a.umamiMu.Lock()
	job := a.umamiJob
	if job != nil && job.State == "running" && job.cancel != nil {
		job.cancel()
	}
	a.umamiMu.Unlock()
	return jsonResponse(w, map[string]bool{"ok": true})
}

func (a *App) umamiRemove(w http.ResponseWriter, r *http.Request) error {
	site, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	if a.umamiBusy() {
		return failure(409, "已有导入任务正在进行")
	}
	job, err := a.beginUmamiJob("remove", func(ctx context.Context, job *umamiJob) error {
		a.umamiUpdate(func() {
			job.Phase = "cleanup"
			job.Sites = []*umamiJobSite{{Name: site.Name, Domain: site.Domain}}
		})
		n, err := a.removeUmamiRows(ctx, job, site.ID, 0)
		if n > 0 {
			a.importedHistoryChanged()
		}
		return err
	})
	if err != nil {
		return err
	}
	return a.writeJob(w, job)
}

func (a *App) writeJob(w http.ResponseWriter, job *umamiJob) error {
	a.umamiMu.Lock()
	body, err := json.Marshal(map[string]any{"job": job})
	a.umamiMu.Unlock()
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	_, err = w.Write(body)
	return err
}

// beginUmamiJob runs one job at a time in the background; it ends with the service.
func (a *App) beginUmamiJob(kind string, run func(context.Context, *umamiJob) error) (*umamiJob, error) {
	a.umamiMu.Lock()
	if a.umamiJob != nil && a.umamiJob.State == "running" {
		a.umamiMu.Unlock()
		return nil, failure(409, "已有导入任务正在进行")
	}
	ctx, cancel := context.WithCancel(a.jobCtx)
	job := &umamiJob{Kind: kind, State: "running", Phase: "read", StartedAt: unixNow(), Sites: []*umamiJobSite{}, cancel: cancel}
	a.umamiJob = job
	a.umamiMu.Unlock()
	started := a.startJob(func(context.Context) {
		defer cancel()
		err := run(ctx, job)
		a.umamiUpdate(func() {
			job.FinishedAt = unixNow()
			job.cancel = nil
			switch {
			case err == nil:
				job.State = "done"
			case errors.Is(err, context.Canceled):
				job.State = "cancelled"
			default:
				job.State = "failed"
				job.Error = umamiErrorText(err)
			}
		})
	})
	if !started {
		cancel()
		a.umamiUpdate(func() { job.State, job.Error = "failed", "服务正在停止" })
		return nil, failure(503, "服务正在停止")
	}
	return job, nil
}

func umamiErrorText(err error) string {
	var api *apiError
	if errors.As(err, &api) {
		return api.message
	}
	return err.Error()
}

type umamiRow struct {
	ev       Event
	sourceID string
}

// runUmamiImport reads, writes and checks every selected website. On any failure, or when the user
// cancels, it removes the Umami events this run wrote and deletes the sites it created. Rows from an
// earlier import stay: they have smaller ids than anything written after the run began.
func (a *App) runUmamiImport(ctx context.Context, job *umamiJob, src UmamiSource, targets []umamiTarget, timezone string) (err error) {
	started := time.Now()
	a.mu.RLock()
	epoch := a.epoch
	var baseline int64
	err = a.db.QueryRowContext(ctx, "SELECT COALESCE(max(id),0) FROM events_v2").Scan(&baseline)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	var sites []*umamiJobSite
	defer func() {
		if err == nil {
			a.importedHistoryChanged()
			return
		}
		a.umamiUpdate(func() { job.Phase = "cleanup" })
		// The user's cancel ends ctx, but the cleanup still has to run; only stopping the service interrupts it.
		changed := false
		for _, s := range sites {
			if s.siteID == 0 {
				continue
			}
			if s.Created {
				a.mu.RLock()
				_, e := a.db.ExecContext(a.jobCtx, "DELETE FROM sites WHERE id=?", s.siteID)
				a.mu.RUnlock()
				if e != nil {
					err = errors.Join(err, e)
				}
				changed = true
				continue
			}
			n, e := a.removeUmamiRows(a.jobCtx, nil, s.siteID, baseline)
			if e != nil {
				err = errors.Join(err, e)
			}
			changed = changed || n > 0
		}
		if changed {
			a.importedHistoryChanged()
		}
	}()

	websites, err := src.Websites(ctx)
	if err != nil {
		return err
	}
	byID := map[string]UmamiWebsite{}
	for _, w := range websites {
		byID[w.ID] = w
	}
	seen := map[string]string{}
	for _, t := range targets {
		w, ok := byID[t.WebsiteID]
		if !ok {
			return failure(400, "Umami 中没有这个网站："+t.WebsiteID)
		}
		domain, e := normalizeDomain(t.Domain)
		if e != nil {
			return failure(400, w.Name+"："+e.Error())
		}
		if other, dup := seen[domain]; dup {
			return failure(400, fmt.Sprintf("%s 和 %s 不能导入到同一个网站 %s", byID[other].Name, w.Name, domain))
		}
		seen[domain] = t.WebsiteID
		sites = append(sites, &umamiJobSite{WebsiteID: w.ID, Name: firstNonEmpty(w.Name, domain), Domain: domain})
	}
	a.umamiUpdate(func() { job.Sites = sites })

	// Resolve every target, and how much each one will read, before the first event is written.
	for _, s := range sites {
		a.mu.RLock()
		site, e := readSite(ctx, a.db, s.Domain)
		if errors.Is(e, sql.ErrNoRows) {
			in, v := validateSite(siteInput{Domain: s.Domain, Name: s.Name, Timezone: timezone})
			if v != nil {
				a.mu.RUnlock()
				return v
			}
			site, e = a.insertSite(ctx, in)
			if e == nil {
				a.umamiUpdate(func() { s.Created = true })
			}
		}
		if e != nil {
			a.mu.RUnlock()
			return e
		}
		s.siteID = site.ID
		s.window.Until = started
		var earliest int64
		e = a.db.QueryRowContext(ctx, "SELECT COALESCE(min(timestamp),0) FROM events_v2 WHERE site_id=? AND source_id=''", site.ID).Scan(&earliest)
		a.mu.RUnlock()
		if e != nil {
			return e
		}
		if earliest > 0 && earliest < started.Unix() {
			s.window.Until = time.Unix(earliest, 0)
			a.umamiUpdate(func() { s.Until = earliest })
		}
		if s.loc, e = time.LoadLocation(site.Timezone); e != nil {
			return failure(400, "网站 "+site.Domain+" 的时区无效")
		}
		types, e := src.EventTypeCounts(ctx, s.WebsiteID, s.window)
		if e != nil {
			return e
		}
		a.umamiUpdate(func() {
			for t, n := range types {
				if t == 1 || t == 2 {
					s.Total += n
				} else {
					s.OtherTypes += n
				}
			}
		})
	}

	failed := false
	for _, s := range sites {
		if err := a.importUmamiSite(ctx, job, src, s, epoch); err != nil {
			return err
		}
		failed = failed || len(s.Problems) > 0
	}
	if failed {
		return ErrReconcile
	}
	return nil
}

func (a *App) importUmamiSite(ctx context.Context, job *umamiJob, src UmamiSource, s *umamiJobSite, epoch uint64) error {
	a.umamiUpdate(func() { job.Phase = "read" })
	postgres := a.cfg.DatabaseEngine == "postgres"
	prefix := umamiPrefix(s.WebsiteID)
	days := map[string]*dayAgg{}
	batch := make([]umamiRow, 0, umamiBatchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		inserted, err := a.writeUmamiBatch(ctx, epoch, s.siteID, batch)
		if err != nil {
			return err
		}
		n := int64(len(batch))
		a.umamiUpdate(func() {
			s.Read += n
			s.Inserted += inserted
			s.AlreadyImported += n - inserted
		})
		batch = batch[:0]
		return nil
	}
	var skippedRead int64
	err := src.Events(ctx, s.WebsiteID, s.window, func(e UmamiEvent) error {
		ev, skip, _ := convertUmami(e, s.Domain)
		if postgres && strings.IndexByte(ev.Path, 0) >= 0 {
			ev.Path = short(e.Path, 2048) // PostgreSQL text cannot hold NUL; keep Umami's escaped spelling
		}
		day := e.CreatedAt.In(s.loc).Format("2006-01-02")
		agg := days[day]
		if agg == nil {
			agg = &dayAgg{}
			days[day] = agg
		}
		if skip != "" {
			if e.Type == 2 {
				agg.skippedCustom++
			}
			skippedRead++
			if skippedRead%int64(umamiBatchSize) == 0 {
				a.umamiUpdate(func() { s.Read += int64(umamiBatchSize); s.Skipped += int64(umamiBatchSize) })
			}
			return nil
		}
		if e.VisitID == "" { // events from before Umami recorded visits count as one visit per session
			ev.SessionID = e.SessionID
		}
		if e.Type == 1 {
			agg.pageviews++
		} else {
			agg.custom++
		}
		batch = append(batch, umamiRow{ev: ev, sourceID: prefix + e.ID})
		if len(batch) == umamiBatchSize {
			return flush()
		}
		return nil
	})
	if err == nil {
		err = flush()
	}
	if rest := skippedRead % int64(umamiBatchSize); rest > 0 {
		a.umamiUpdate(func() { s.Read += rest; s.Skipped += rest })
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("导入 %s 失败：%w", s.Name, err)
	}

	a.umamiUpdate(func() { job.Phase = "verify" })
	a.mu.RLock()
	site, err := readSite(ctx, a.db, s.Domain)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	sourceDays, err := src.DayCounts(ctx, s.WebsiteID, site.Timezone, s.window)
	if err != nil {
		return fmt.Errorf("读取 %s 的按日统计失败：%w", s.Name, err)
	}
	bySource := map[string]UmamiDay{}
	keys := map[string]bool{}
	for _, d := range sourceDays {
		bySource[d.Day], keys[d.Day] = d, true
	}
	for d := range days {
		keys[d] = true
	}
	ordered := make([]string, 0, len(keys))
	for d := range keys {
		ordered = append(ordered, d)
	}
	sort.Strings(ordered)
	var problems []string
	for _, day := range ordered {
		conv, want := days[day], bySource[day]
		if conv == nil {
			conv = &dayAgg{}
		}
		bad := func(format string, args ...any) { problems = append(problems, day+"："+fmt.Sprintf(format, args...)) }
		if want.Pageviews != conv.pageviews {
			bad("Umami 有 %d 条浏览，读到 %d 条", want.Pageviews, conv.pageviews)
		}
		if want.CustomRaw != conv.custom+conv.skippedCustom {
			bad("Umami 有 %d 条自定义事件，读到 %d 条", want.CustomRaw, conv.custom+conv.skippedCustom)
		}
		a.mu.RLock()
		got, err := importDay(ctx, a.db, s.siteID, s.WebsiteID, s.loc, day, s.window)
		a.mu.RUnlock()
		if err != nil {
			return err
		}
		if got.Pageviews != conv.pageviews || got.Custom != conv.custom {
			bad("Plost 有 %d 条浏览、%d 条自定义事件，应为 %d、%d", got.Pageviews, got.Custom, conv.pageviews, conv.custom)
		}
		if got.Visitors != want.Visitors || got.Visits != want.Visits {
			bad("Plost 有 %d 位访客、%d 次访问，Umami 为 %d、%d", got.Visitors, got.Visits, want.Visitors, want.Visits)
		}
		if len(problems) >= 20 {
			break
		}
	}
	a.umamiUpdate(func() {
		s.Days = len(ordered)
		s.Problems = problems
	})
	return nil
}

// writeUmamiBatch is one short transaction, so live collection waits at most for a single batch.
func (a *App) writeUmamiBatch(ctx context.Context, epoch uint64, siteID int64, rows []umamiRow) (int64, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.epoch != epoch {
		return 0, failure(409, "数据库在导入期间被恢复，导入已停止")
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, insertImported)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	var inserted int64
	for _, r := range rows {
		ev := r.ev
		res, err := stmt.ExecContext(ctx, siteID, ev.At, ev.Name, ev.Hostname, ev.Path, ev.Source, ev.Referrer, ev.UserID, ev.SessionID, ev.Country,
			ev.Browser, ev.OS, ev.Device, ev.Language, ev.Screen, ev.Title, ev.UTMSource, ev.UTMMedium, ev.UTMCampaign, ev.Props, r.sourceID)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			inserted++
		}
	}
	return inserted, tx.Commit()
}

// removeUmamiRows deletes a site's Umami events with ids above after, a few hundred at a time; live events are never touched.
func (a *App) removeUmamiRows(ctx context.Context, job *umamiJob, siteID, after int64) (int64, error) {
	var removed int64
	for {
		a.mu.RLock()
		ids, err := func() ([]any, error) {
			rows, err := a.db.QueryContext(ctx, "SELECT id FROM events_v2 WHERE site_id=? AND id>? AND source_id<>'' AND substr(source_id,1,6)='umami:' LIMIT 500", siteID, after)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			var ids []any
			for rows.Next() {
				var id int64
				if err := rows.Scan(&id); err != nil {
					return nil, err
				}
				ids = append(ids, id)
			}
			return ids, rows.Err()
		}()
		if err == nil && len(ids) > 0 {
			var res sql.Result
			res, err = a.db.ExecContext(ctx, "DELETE FROM events_v2 WHERE id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+")", ids...)
			if err == nil {
				n, _ := res.RowsAffected()
				removed += n
			}
		}
		a.mu.RUnlock()
		if err != nil || len(ids) == 0 {
			return removed, err
		}
		if job != nil {
			a.umamiUpdate(func() { job.Removed = removed })
		}
	}
}

// importedHistoryChanged drops everything computed from the old history, as a restore does. Collection is
// held for the moment it takes, so no event in flight is turned away by the new epoch.
func (a *App) importedHistoryChanged() {
	a.collectMu.Lock()
	a.mu.Lock()
	a.epoch++
	a.trendMu.Lock()
	clear(a.trends)
	a.trendMu.Unlock()
	a.reports.mu.Lock()
	clear(a.reports.entries)
	a.reports.mu.Unlock()
	a.summaries.mu.Lock()
	clear(a.summaries.entries)
	a.summaries.mu.Unlock()
	a.minuteRankings.mu.Lock()
	clear(a.minuteRankings.generations)
	a.minuteRankings.mu.Unlock()
	a.mu.Unlock()
	a.collectMu.Unlock()
	if a.geoManaged() && a.geoUpdating.Load() {
		a.startGeoUpdate() // a download started before cannot save under the new epoch; run it again
	}
	a.changes.notify()
}
