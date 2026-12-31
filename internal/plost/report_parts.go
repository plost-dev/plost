package plost

import (
	"context"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// These are public report fields, never user-supplied SQL identifiers.
var reportPartColumns = map[string]string{
	"sources": "referrer_source", "countries": "country_code", "browsers": "browser",
	"os": "os", "devices": "device", "languages": "language", "screens": "screen",
}

var detailPartNames = map[string]bool{
	"map": true, "channels": true, "aiSources": true, "utm": true, "utmMediums": true,
	"campaigns": true, "pageVisitors": true, "titles": true, "hostnames": true,
	"entryPages": true, "exitPages": true, "notFoundPages": true, "eventCounts": true,
	"properties": true, "downloads": true, "outbound": true, "buttons": true,
	"forms": true, "heatmap": true,
}

func requestedReportParts(q url.Values) (map[string]bool, error) {
	if len(q["parts"]) != 1 || len(q.Get("parts")) > 512 {
		return nil, failure(400, "报表分区无效")
	}
	names := make(map[string]bool)
	for _, part := range strings.Split(q.Get("parts"), ",") {
		if reportPartColumns[part] == "" && !detailPartNames[part] && part != "regions" && part != "cities" && part != "live" {
			return nil, failure(400, "报表分区无效")
		}
		names[part] = true
	}
	// The map and the geographic table share these two lists.
	if names["map"] {
		names["countries"] = true
		names["regions"] = true
	}
	return names, nil
}

func (a *App) reportParts(w http.ResponseWriter, r *http.Request) error {
	site, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	selected, err := requestedReportParts(q)
	if err != nil {
		return err
	}
	if (selected["buttons"] || selected["forms"]) && !a.plugin("events", site.ID) {
		return pluginOff()
	}
	asOf := time.Now()
	if values, ok := q["asOf"]; ok {
		t, err := strconv.ParseInt(q.Get("asOf"), 10, 64)
		if len(values) != 1 || err != nil || t <= 0 || t > asOf.Unix() {
			return failure(400, "报表截止时间无效")
		}
		asOf = time.Unix(t, 0)
	}
	rng, err := parseRangeAt(q, site.Timezone, asOf)
	if err != nil {
		return err
	}
	var cache *minuteRankings
	var generation uint64
	pinned := a.isOpenDB() && rng.Period == "all" && q.Has("asOf")
	if q.Has("snapshot") && (!pinned || len(q["snapshot"]) != 1 || len(q.Get("snapshot")) != 32) {
		return snapshotExpired()
	}
	if q.Has("asOf") {
		reportQuery := summaryQuery(q)
		if pinned {
			key := summaryKey(a.epoch, site, reportQuery, rng)
			rng.maxEventID, generation, err = a.historyBoundary(key, asOf, q.Get("snapshot"))
			if err != nil {
				return err
			}
		}
		if isMinuteReport(reportQuery) {
			cache = a.defaultReportParts(site, asOf.Unix())
			if cache != nil {
				rng = cache.rangeAt
			} else if asOf.Unix()%60 == 0 {
				rng.To = asOf.In(rng.From.Location())
			}
		}
	}
	result, err := a.computeReportParts(r.Context(), site, rng.asOf(asOf), q, selected, asOf, cache)
	if err != nil {
		return err
	}
	if pinned {
		a.summaries.mu.Lock()
		changed := generation != a.summaries.snapshots.generation
		a.summaries.mu.Unlock()
		if changed {
			return snapshotExpired()
		}
	}
	return jsonResponse(w, result)
}

func (a *App) computeReportParts(ctx context.Context, site Site, rng Range, q url.Values, selected map[string]bool, asOf time.Time, cache *minuteRankings) (map[string]any, error) {
	var tasks []func(context.Context) error
	result := make(map[string]any)
	var mu sync.Mutex
	add := func(key string, load func(context.Context) (any, error)) {
		tasks = append(tasks, func(ctx context.Context) error {
			v, err := cache.load(ctx, key, load)
			if err == nil {
				mu.Lock()
				result[key] = v
				mu.Unlock()
			}
			return err
		})
	}

	var history *historyUpdate
	if a.isOpenDB() && rng.Period == "all" && cache == nil && !(len(selected) == 1 && (selected["live"] || selected["heatmap"])) {
		var err error
		rng, err = a.nativeFrozenRange(ctx, rng)
		if err != nil {
			return nil, err
		}
		ctx, history, err = a.startHistory(ctx, site.ID, rng, q, historyParts)
		if err != nil {
			return nil, err
		}
	}
	indexedDetails := make(map[string]any)
	if rng.To.Sub(rng.From) > 26*time.Hour && wantsMonthPanels(selected) {
		frozen, err := a.frozenRange(ctx, rng)
		if err != nil {
			return nil, err
		}
		if view := a.monthViewAt(ctx, frozen); view != nil {
			if filters, ok := view.conditions(q); ok {
				selected = maps.Clone(selected)
				if err := view.fillPanels(ctx, site.ID, frozen, filters, selected, result, indexedDetails); err != nil {
					return nil, err
				}
			}
		}
	}
	if a.isSQLite() && rng.Period == "all" && cache == nil {
		frozen, err := a.frozenRange(ctx, rng)
		if err != nil {
			return nil, err
		}
		rng = frozen
		panels, err := a.sqliteRankings(ctx, site.ID, rng, q, selected)
		if err != nil {
			return nil, err
		}
		if len(panels) > 0 {
			selected = maps.Clone(selected)
			for part, rows := range panels {
				result[part] = rows
				delete(selected, part)
			}
		}
	}
	wantDetails := false
	for part := range selected {
		switch {
		case detailPartNames[part]:
			wantDetails = true
		case part == "regions":
			add(part, func(ctx context.Context) (any, error) { return a.regions(ctx, site.ID, rng, q) })
		case part == "cities":
			add(part, func(ctx context.Context) (any, error) { return a.cities(ctx, site.ID, rng, q) })
		case part == "live":
			// The map's current visitors refresh independently of the cached date range.
			add("online", func(ctx context.Context) (any, error) { return a.onlineNow(ctx, site.ID, q) })
			add("live", func(ctx context.Context) (any, error) { return a.liveCountries(ctx, site.ID, q) })
			add("liveRegions", func(ctx context.Context) (any, error) { return a.liveRegions(ctx, site.ID, q) })
			result["livePoints"] = a.live.points(site.ID, time.Now(), strings.ToUpper(q.Get("country")))
		default:
			if history != nil {
				if rows, ok := history.details[part]; ok {
					result[part] = rows
					continue
				}
			}
			column := reportPartColumns[part]
			add(part, func(ctx context.Context) (any, error) { return a.rows(ctx, site.ID, rng, q, column, false, false) })
		}
	}
	if wantDetails {
		add("details", func(ctx context.Context) (any, error) {
			return a.selectedReportDetails(ctx, site, rng, q, selected, asOf, cache)
		})
	}
	if err := parallel(ctx, tasks...); err != nil {
		return nil, err
	}
	if len(indexedDetails) > 0 {
		if details, ok := result["details"].(map[string]any); ok {
			maps.Copy(details, indexedDetails)
		} else {
			result["details"] = indexedDetails
		}
	}
	a.publishHistoryParts(history, result)
	return result, nil
}
