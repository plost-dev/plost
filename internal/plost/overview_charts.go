package plost

import (
	"context"
	"net/http"
	"net/url"
)

// OverviewCharts feeds the key figures beside the globe on the site list: the last 24 hours against the 24 before,
// summed over all sites, each in its own time zone.
type OverviewCharts struct {
	Totals   Overview `json:"totals"`
	Previous Overview `json:"previous"`
}

func (a *App) overviewCharts(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), "SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY created_at,id")
	if err != nil {
		return err
	}
	sites := []Site{}
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt); err != nil {
			rows.Close()
			return err
		}
		sites = append(sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	type siteSummary struct {
		over Overview
		old  Overview
	}
	parts := make([]siteSummary, len(sites))
	tasks := make([]func(context.Context) error, len(sites))
	for i := range sites {
		idx := i
		s := sites[idx]
		tasks[idx] = func(ctx context.Context) error {
			day, err := parseRange(url.Values{"period": {"24h"}}, s.Timezone)
			if err != nil {
				return err
			}
			over, err := a.overview(ctx, s.ID, day, nil)
			if err != nil {
				return err
			}
			old, err := a.rangeOverview(ctx, s.ID, previousReportRange(day), nil)
			if err != nil {
				return err
			}
			parts[idx] = siteSummary{over: over, old: old}
			return nil
		}
	}
	if err := parallel(r.Context(), tasks...); err != nil {
		return err
	}
	out := OverviewCharts{}
	add := func(to *Overview, o Overview) {
		to.Visitors += o.Visitors
		to.Visits += o.Visits
		to.Pageviews += o.Pageviews
		to.Online += o.Online
	}
	for _, part := range parts {
		add(&out.Totals, part.over)
		add(&out.Previous, part.old)
	}
	return jsonResponse(w, out)
}
