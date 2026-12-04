package plost

import (
	"context"
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Exact, site-scoped read-only metrics for a half-open Unix-second window.
// This also lets operational comparisons follow the selected storage engine.
func (a *App) metricsAPI(w http.ResponseWriter, r *http.Request) error {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == r.Header.Get("Authorization") {
		return failure(401, "需要 Bearer API Key")
	}
	site, err := a.apiKeySite(r.Context(), token)
	if err != nil {
		return failure(401, "API Key 无效或已删除")
	}
	q := r.URL.Query()
	for key, values := range q {
		if (key != "from" && key != "to" && key != "domain") || len(values) != 1 {
			return failure(400, "统计参数无效")
		}
	}
	if q.Get("domain") != "" && q.Get("domain") != site.Domain {
		return failure(403, "凭证不允许读取这个网站")
	}
	from, e1 := strconv.ParseInt(q.Get("from"), 10, 64)
	to, e2 := strconv.ParseInt(q.Get("to"), 10, 64)
	if e1 != nil || e2 != nil || from < 0 || to < from || to > time.Now().Unix()+1 || to-from > 3660*86400 {
		return failure(400, "统计时间范围无效")
	}
	if !a.limits.allow("metrics", token, 60, time.Minute) {
		w.Header().Set("Retry-After", "60")
		return failure(429, "请求过于频繁")
	}
	counts, last, err := a.exactWindowMetrics(r.Context(), site.ID, from, to)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"apiVersion": "1", "site": map[string]string{"domain": site.Domain, "timezone": site.Timezone}, "from": from, "to": to, "counts": counts, "lastEventAt": last})
}

type windowMetrics struct {
	Pageviews int64 `json:"pageviews"`
	Visitors  int64 `json:"visitors"`
	Visits    int64 `json:"visits"`
	Bounces   int64 `json:"bounces"`
	Events    int64 `json:"events"`
}

func (a *App) exactWindowMetrics(ctx context.Context, site, from, to int64) (windowMetrics, int64, error) {
	var counts windowMetrics
	if from == to {
		last, err := a.latestMetricEvent(ctx, site)
		return counts, last, err
	}
	r := Range{From: time.Unix(from, 0), To: time.Unix(to, 0)}
	var err error
	if a.cfg.DatabaseEngine == "opendb" {
		r, err = a.nativeFrozenRange(ctx, r)
	} else {
		var maxID int64
		err = a.rdb.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM events_v2").Scan(&maxID)
		r.maxEventID = &maxID
	}
	if err != nil {
		return counts, 0, err
	}
	if a.cfg.DatabaseEngine == "opendb" {
		counts, err = a.nativeWindowMetrics(ctx, site, r, 768<<20)
		if err != nil {
			return counts, 0, err
		}
		last, err := a.latestMetricEvent(ctx, site)
		return counts, last, err
	} else {
		w, args := where(site, r, nil)
		err = a.rdb.QueryRowContext(ctx, "SELECT count(*),count(DISTINCT "+visitorSQL+"),count(DISTINCT "+visitSQL+") FROM events_v2 WHERE "+w+" AND name='pageview'", args...).Scan(&counts.Pageviews, &counts.Visitors, &counts.Visits)
		if err == nil {
			err = a.rdb.QueryRowContext(ctx, "SELECT count(*) FROM (SELECT 1 FROM events_v2 WHERE "+w+" AND name='pageview' GROUP BY "+visitSQL+" HAVING count(*)=1) AS one_page_visits", args...).Scan(&counts.Bounces)
		}
	}
	if err != nil {
		return counts, 0, err
	}
	w, args := where(site, r, nil)
	if err = a.rdb.QueryRowContext(ctx, "SELECT count(*) FROM events_v2 WHERE "+w+" AND name<>'pageview'", args...).Scan(&counts.Events); err != nil {
		return counts, 0, err
	}
	last, err := a.latestMetricEvent(ctx, site)
	return counts, last, err
}

// Liveness is a separate current observation, as in the operational job.
// Window counts use the same native sequence watermark as product reports.
func (a *App) latestMetricEvent(ctx context.Context, site int64) (int64, error) {
	return a.latestMetricEventAt(ctx, site, time.Now())
}
func (a *App) latestMetricEventAt(ctx context.Context, site int64, now time.Time) (int64, error) {
	if a.cfg.DatabaseEngine == "opendb" {
		cutoff := now.Add(-5 * time.Minute).Unix()
		last, found, err := a.nativeMetricLatest(ctx, site, &cutoff)
		if err != nil {
			return 0, err
		}
		if found {
			return last, nil
		}
		last, _, err = a.nativeMetricLatest(ctx, site, nil)
		return last, err
	}
	var last sql.NullInt64
	err := a.rdb.QueryRowContext(ctx, "SELECT max(timestamp) FROM events_v2 WHERE site_id=?", site).Scan(&last)
	return last.Int64, err
}

// Stream only needed fields and retain bounded exact sets, never a wide
// materialized native aggregate of the complete history.
func (a *App) nativeWindowMetrics(ctx context.Context, site int64, r Range, budget int64) (windowMetrics, error) {
	var out windowMetrics
	w, args := where(site, r, nil)
	rows, err := a.rdb.QueryContext(ctx, "SELECT name,session_visitor_id,user_id,session_id FROM events_v2 WHERE "+w, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	visitors := make(map[string]struct{})
	sessions := make(map[string]int64)
	var retained int64
	var name, hash, user, session string
	for rows.Next() {
		if err = rows.Scan(&name, &hash, &user, &session); err != nil {
			return out, err
		}
		if name != "pageview" {
			out.Events++
			continue
		}
		out.Pageviews++
		if hash == "" {
			hash = user
		}
		if _, ok := visitors[hash]; !ok {
			visitors[hash] = struct{}{}
			out.Visitors++
			retained += 96 + int64(len(hash))
		}
		n, ok := sessions[session]
		if !ok {
			out.Visits++
			out.Bounces++
			retained += 96 + int64(len(session))
		} else if n == 1 {
			out.Bounces--
		}
		sessions[session] = n + 1
		if retained > budget {
			return windowMetrics{}, failure(503, "统计范围超过内存预算，请缩小时间范围")
		}
	}
	if err = rows.Err(); err != nil {
		return windowMetrics{}, err
	}
	return out, ctx.Err()
}
func (a *App) nativeMetricLatest(ctx context.Context, site int64, cutoff *int64) (int64, bool, error) {
	query := "SELECT timestamp FROM events_v2 WHERE site_id=?"
	args := []any{site}
	if cutoff != nil {
		query += " AND timestamp>=?"
		args = append(args, *cutoff)
	}
	rows, err := a.rdb.QueryContext(ctx, query, args...)
	if err != nil {
		return 0, false, err
	}
	defer rows.Close()
	var latest, at int64
	found := false
	for rows.Next() {
		if err = rows.Scan(&at); err != nil {
			return 0, false, err
		}
		if !found || at > latest {
			latest = at
			found = true
		}
	}
	return latest, found, rows.Err()
}
