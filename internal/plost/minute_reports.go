package plost

import (
	"cmp"
	"context"
	"database/sql"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// All small installations stay warm. A larger installation gives recently opened
// sites first choice, filling spare slots with sites that are actively receiving events.
// The correlated lookup takes one entry from the site/timestamp index per site.
func (a *App) minuteReportSites(ctx context.Context) ([]Site, error) {
	a.summaries.mu.Lock()
	viewed := append([]int64(nil), a.summaries.viewed...)
	a.summaries.mu.Unlock()
	if a.isOpenDB() {
		return a.minuteReportSitesOpenDB(ctx, viewed)
	}
	var order strings.Builder
	var args []any
	if len(viewed) > 0 {
		order.WriteString("CASE s.id")
		for i, id := range viewed {
			order.WriteString(" WHEN ? THEN " + strconv.Itoa(i))
			args = append(args, id)
		}
		order.WriteString(" ELSE " + strconv.Itoa(len(viewed)) + " END, ")
	}
	args = append(args, minuteReportSiteLimit)
	rows, err := a.rdb.QueryContext(ctx, `SELECT s.id,s.domain,s.name,s.timezone,s.public,s.created_at
		FROM sites s ORDER BY `+order.String()+`
		COALESCE((SELECT e.timestamp FROM events_v2 e WHERE e.site_id=s.id ORDER BY e.timestamp DESC LIMIT 1),0) DESC,s.id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []Site
	for rows.Next() {
		var site Site
		if err := rows.Scan(&site.ID, &site.Domain, &site.Name, &site.Timezone, &site.Public, &site.CreatedAt); err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	return sites, rows.Err()
}

func (a *App) minuteReportSitesOpenDB(ctx context.Context, viewed []int64) ([]Site, error) {
	rows, err := a.rdb.QueryContext(ctx, "SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sites []Site
	for rows.Next() {
		var site Site
		if err := rows.Scan(&site.ID, &site.Domain, &site.Name, &site.Timezone, &site.Public, &site.CreatedAt); err != nil {
			return nil, err
		}
		sites = append(sites, site)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if len(sites) <= 1 {
		return sites, nil
	}
	latest := make(map[int64]int64, len(sites))
	evRows, err := a.rdb.QueryContext(ctx, "SELECT site_id,max(timestamp) FROM events_v2 GROUP BY site_id")
	if err != nil {
		return nil, err
	}
	defer evRows.Close()
	for evRows.Next() {
		var siteID int64
		var maxAt sql.NullInt64
		if err := evRows.Scan(&siteID, &maxAt); err != nil {
			return nil, err
		}
		if maxAt.Valid {
			latest[siteID] = maxAt.Int64
		}
	}
	if err := evRows.Err(); err != nil {
		return nil, err
	}
	viewedRank := make(map[int64]int, len(viewed))
	for i, id := range viewed {
		viewedRank[id] = i
	}
	rankOf := func(id int64) int {
		if r, ok := viewedRank[id]; ok {
			return r
		}
		return len(viewed)
	}
	slices.SortFunc(sites, func(x, y Site) int {
		if c := cmp.Compare(rankOf(x.ID), rankOf(y.ID)); c != 0 {
			return c
		}
		if c := cmp.Compare(latest[y.ID], latest[x.ID]); c != 0 {
			return c
		}
		return cmp.Compare(x.ID, y.ID)
	})
	if len(sites) > minuteReportSiteLimit {
		sites = sites[:minuteReportSiteLimit]
	}
	return sites, nil
}

type minuteReportWork struct {
	epoch   uint64
	site    Site
	summary Summary
}

// Submit one generation at a time. Only one site is precomputed at a time by
// this worker; on-demand requests for the same key join its existing flight.
func (a *App) precomputeMinute(ctx context.Context, now time.Time, rankings chan<- minuteReportWork) {
	a.mu.RLock()
	sites, err := a.minuteReportSites(ctx)
	epoch := a.epoch
	a.mu.RUnlock()
	if err != nil {
		return
	}
	q := url.Values{"period": {"24h"}, "interval": {"hour"}}
	for _, site := range sites {
		if ctx.Err() != nil {
			return
		}
		a.mu.RLock()
		if a.epoch != epoch {
			a.mu.RUnlock()
			return
		}
		s, flight, _, err := a.lookupSummaryAt(site, q, now)
		a.mu.RUnlock()
		if err != nil {
			continue
		}
		if flight != nil {
			select {
			case <-ctx.Done():
				return
			case <-flight.done:
				if flight.err != nil {
					continue
				}
				s = flight.value
			}
		}
		select {
		case rankings <- minuteReportWork{epoch: epoch, site: site, summary: s}:
		default:
			// A slow details query must not delay the next set of headlines.
		}
	}
}

func (a *App) warmActiveSummaries() {
	defer a.workers.Done()
	ctx := a.jobCtx
	rankings := make(chan minuteReportWork, minuteReportSiteLimit)
	a.startJob(func(ctx context.Context) {
		for {
			select {
			case <-ctx.Done():
				return
			case work := <-rankings:
				a.mu.RLock()
				if a.epoch == work.epoch && time.Since(time.Unix(work.summary.AsOf, 0)) < time.Minute {
					warmCtx, cancel := context.WithDeadline(ctx, time.Unix(work.summary.AsOf, 0).Add(time.Minute))
					a.warmDefaultReportParts(warmCtx, work.site, work.summary)
					cancel()
				}
				a.mu.RUnlock()
			}
		}
	})
	for ctx.Err() == nil {
		a.precomputeMinute(ctx, time.Now(), rankings)
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
