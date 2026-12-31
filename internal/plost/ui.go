package plost

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

var uiLocations sync.Map

func uiLocation(zone string) (*time.Location, error) {
	if v, ok := uiLocations.Load(zone); ok {
		return v.(*time.Location), nil
	}
	loc, err := time.LoadLocation(zone)
	if err == nil {
		uiLocations.Store(zone, loc)
	}
	return loc, err
}

func init() {
	// Local calendar day (days since 1970-01-01) times 24 plus the local hour, for per-date grids.
	err := sqlite.RegisterDeterministicScalarFunction("plost_local_day_hour", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		ts, ok := args[0].(int64)
		if !ok {
			return nil, nil
		}
		zone, _ := args[1].(string)
		loc, err := uiLocation(zone)
		if err != nil {
			return nil, err
		}
		t := time.Unix(ts, 0).In(loc)
		day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix() / 86400
		return day*24 + int64(t.Hour()), nil
	})
	if err != nil {
		panic(err)
	}
}

func (a *App) setting(ctx context.Context, key, fallback string) string {
	var value string
	if a.db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&value) != nil {
		return fallback
	}
	return value
}

func (a *App) setSetting(ctx context.Context, key, value string) error {
	_, err := a.db.ExecContext(ctx, "INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, value)
	return err
}
func (a *App) preferences(w http.ResponseWriter, r *http.Request) error {
	return jsonResponse(w, a.uiPreferences(r.Context()))
}

func (a *App) uiPreferences(ctx context.Context) map[string]string {
	style, span := a.sparklineSettings(ctx)
	return map[string]string{"mapboxStyle": a.setting(ctx, "mapbox_style", "standard"), "googleMapStyle": a.setting(ctx, "google_map_style", "roadmap"), "sparklineStyle": style, "sparklineRange": span}
}

// The small trend on each site card in the site list: one of these styles, over the last 24 hours (hourly) or the
// last 30 days (daily). The frontend draws them (SiteSparkline); "area-line" is the original look.
var sparklineStyles = map[string]bool{
	"area-line": true, "smooth": true, "peak": true, "bars": true, "change": true, "heat": true,
}

// retiredSparklineStyles were dropped as too alike or hard to read (2026-11-03, and mirror, blocks, step, dots,
// bars-average and lollipop on 2026-11-04); an account that saved one keeps the nearest look.
var retiredSparklineStyles = map[string]string{
	"bars-today": "bars", "bars-recent": "bars", "bars-cap": "bars", "barcode": "bars",
	"line": "area-line", "line-faint": "area-line", "area": "smooth",
	"mirror": "bars", "blocks": "bars", "step": "area-line", "dots": "bars", "bars-average": "bars", "lollipop": "bars",
}

func (a *App) sparklineSettings(ctx context.Context) (style, span string) {
	style = a.setting(ctx, "sparkline_style", "area-line")
	if near, ok := retiredSparklineStyles[style]; ok {
		style = near
	} else if !sparklineStyles[style] {
		style = "area-line"
	}
	if span = a.setting(ctx, "sparkline_range", "24h"); span != "30d" {
		span = "24h"
	}
	return style, span
}

func (a *App) sparklineSettingsPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Style string `json:"style"`
		Range string `json:"range"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !sparklineStyles[in.Style] || (in.Range != "24h" && in.Range != "30d") {
		return failure(400, "走势图样式无效")
	}
	_, err := a.db.ExecContext(r.Context(), "INSERT INTO settings(key,value) VALUES('sparkline_style',?),('sparkline_range',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", in.Style, in.Range)
	if err != nil {
		return err
	}
	return jsonResponse(w, in)
}
func (a *App) mapStyle(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		StyleID string `json:"styleId"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.StyleID != "standard" && in.StyleID != "streets-v12" && in.StyleID != "dark-v11" {
		return failure(400, "地图样式无效")
	}
	if err := a.setSetting(r.Context(), "mapbox_style", in.StyleID); err != nil {
		return err
	}
	return jsonResponse(w, in)
}
func (a *App) googleMapStyle(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		StyleID string `json:"styleId"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.StyleID != "standard" && in.StyleID != "roadmap" && in.StyleID != "dark" {
		return failure(400, "地图样式无效")
	}
	if err := a.setSetting(r.Context(), "google_map_style", in.StyleID); err != nil {
		return err
	}
	return jsonResponse(w, in)
}
func (a *App) mapboxSettings(w http.ResponseWriter, r *http.Request) error {
	// The token itself is only ever in the env file (env_keys.go); the database keeps the switch.
	token, _ := a.mapKeys()
	enabled := a.setting(r.Context(), "mapbox_enabled", "true") == "true"
	if r.Method == "GET" {
		return jsonResponse(w, a.mapKeyState(enabled, token))
	}
	var in struct {
		Enabled *bool   `json:"enabled"`
		Token   *string `json:"token"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Token != nil {
		if err := a.saveMapKey(EnvMapboxToken, *in.Token); err != nil {
			return err
		}
		token, _ = a.mapKeys()
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
		if enabled && token == "" {
			return failure(400, "请先填写并保存 Mapbox Token")
		}
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	flag := "false"
	if enabled {
		flag = "true"
	}
	if _, err = tx.ExecContext(r.Context(), "INSERT INTO settings(key,value) VALUES('mapbox_enabled',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", flag); err != nil {
		return err
	}
	// One map service at a time: turning Mapbox on turns Google Maps off.
	if enabled {
		if _, err = tx.ExecContext(r.Context(), "INSERT INTO settings(key,value) VALUES('google_maps_enabled','false') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if enabled {
		a.googleMaps.Store(false)
	}
	return jsonResponse(w, a.mapKeyState(enabled, token))
}

func (a *App) groupRows(ctx context.Context, site int64, rng Range, q url.Values, expression, extra string, visitors ...bool) ([]Row, error) {
	w, args := where(site, rng, q)
	count := "count(*)"
	if len(visitors) > 0 && visitors[0] {
		count = "count(DISTINCT " + visitorSQL + ")"
	}
	rows, err := a.rdb.QueryContext(ctx, "SELECT "+expression+","+count+" AS n FROM events_v2 WHERE "+w+extra+" GROUP BY 1 ORDER BY n DESC,1 LIMIT 200", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Name, &r.Value); err != nil {
			return nil, err
		}
		result = append(result, r)
	}
	return result, rows.Err()
}

func (a *App) reportDetails(ctx context.Context, site Site, rng Range, q url.Values) (map[string]any, error) {
	return a.selectedReportDetails(ctx, site, rng, q, nil, time.Now(), nil)
}

// A nil selection serves the existing complete report, including exports. The dashboard asks
// for individual fields so a hidden tab never starts its aggregate query.
func (a *App) selectedReportDetails(ctx context.Context, site Site, rng Range, q url.Values, selected map[string]bool, asOf time.Time, cache *minuteRankings) (map[string]any, error) {
	want := func(key string) bool {
		if (key == "buttons" || key == "forms") && !a.plugin("events", site.ID) {
			return false
		}
		return selected == nil || selected[key]
	}
	result := make(map[string]any)
	if want("map") {
		result["mapboxToken"], result["googleMapsKey"] = "", ""
		result["mapOutline"] = a.setting(ctx, mapOutline, "regions")
		if service, key := a.mapService(ctx); service != "" && a.setting(ctx, mapUseDetail, "true") == "true" {
			result[map[string]string{"mapbox": "mapboxToken", "google": "googleMapsKey"}[service]] = key
		}
	}

	var tasks []func(context.Context) error
	var mu sync.Mutex
	add := func(key string, load func(context.Context) (any, error)) {
		if !want(key) {
			return
		}
		if work := historyWork(ctx); work != nil {
			if rows, ok := work.details[key]; ok {
				result[key] = rows
				return
			}
		}
		tasks = append(tasks, func(ctx context.Context) error {
			value, err := cache.load(ctx, key, load)
			if err == nil {
				mu.Lock()
				result[key] = value
				mu.Unlock()
			}
			if err != nil {
				return fmt.Errorf("report detail %s: %w", key, err)
			}
			return nil
		})
	}
	w, args := where(site.ID, rng, q)
	list := func(key, query string) {
		add(key, func(ctx context.Context) (any, error) {
			if a.isOpenDB() {
				if key == "properties" {
					return a.nativeProperties(ctx, site.ID, rng, q)
				}
				if rows, used, err := a.nativeDimensionRows(ctx, site.ID, rng, q, key); used {
					return rows, err
				}
				if col := map[string]string{"pageVisitors": "pathname", "titles": "title", "hostnames": "hostname"}[key]; col != "" {
					return a.nativeRanking(ctx, site.ID, rng, q, col, " AND name='pageview' AND "+col+"<>''", true, 200)
				}
			}
			return collectRows(a.rdb.QueryContext(ctx, query, args...))
		})
	}
	// Keep the aggregation in the database. JSON iteration and time-zone conversion
	// use each engine's native operations; property labels retain their existing encoding.
	channel := a.channelSQLExpr()
	propRows := "events_v2,json_each(events_v2.props) j"
	propName := "CAST(j.value AS TEXT)"
	propFilter := "j.type IN ('text','integer','real','true','false')"
	propURL := "COALESCE(json_extract(props,'$.url'),'')"
	propLabel := "COALESCE(json_extract(props,'$.label'),'')"
	propForm := "COALESCE(json_extract(props,'$.form'),'')"
	localHour := "plost_local_day_hour(timestamp,?)"
	if a.isPostgres() {
		propRows = "events_v2 CROSS JOIN LATERAL jsonb_each(CASE WHEN jsonb_typeof(CAST(events_v2.props AS jsonb))='object' THEN CAST(events_v2.props AS jsonb) ELSE '{}'::jsonb END) j"
		propName = "CASE WHEN j.value='true'::jsonb THEN '1' WHEN j.value='false'::jsonb THEN '0' ELSE j.value #>> '{}' END"
		propFilter = "jsonb_typeof(j.value) IN ('string','number','boolean')"
		propURL = "COALESCE(CAST(props AS jsonb)->>'url','')"
		propLabel = "COALESCE(CAST(props AS jsonb)->>'label','')"
		propForm = "COALESCE(CAST(props AS jsonb)->>'form','')"
		localHour = "CAST(floor(extract(epoch FROM (to_timestamp(timestamp) AT TIME ZONE ?)) / 3600) AS bigint)"
	}
	if a.cfg.DatabaseEngine == "opendb" {
		var once sync.Once
		var channels, ai []Row
		var loadErr error
		load := func(ctx context.Context) {
			once.Do(func() { channels, ai, loadErr = a.nativeChannels(ctx, site.ID, rng, q) })
		}
		add("channels", func(ctx context.Context) (any, error) { load(ctx); return channels, loadErr })
		add("aiSources", func(ctx context.Context) (any, error) { load(ctx); return ai, loadErr })
	} else {
		list("channels", "SELECT "+channel+",count(DISTINCT "+visitorSQL+") AS n FROM events_v2 WHERE "+w+" AND name='pageview' GROUP BY 1 ORDER BY n DESC,1")
		add("aiSources", func(ctx context.Context) (any, error) {
			return a.groupRows(ctx, site.ID, rng, q, "referrer_source", " AND name='pageview' AND ("+channel+")='ai'", true)
		})
	}
	list("properties", "SELECT events_v2.name||' · '||j.key||' · '||"+propName+",count(*) AS n FROM "+propRows+" WHERE "+w+" AND name NOT IN ('pageview','404','Scroll Depth') AND "+propFilter+" GROUP BY 1 ORDER BY n DESC,1 LIMIT 200")

	for _, group := range []struct {
		name, expression, extra string
		visitors                bool
	}{
		{"utm", "utm_source", " AND name='pageview' AND utm_source<>''", true},
		{"utmMediums", "utm_medium", " AND name='pageview' AND utm_medium<>''", true},
		{"campaigns", "utm_campaign", " AND name='pageview' AND utm_campaign<>''", true},
		{"notFoundPages", "pathname", " AND name='404'", false},
		{"downloads", propURL, " AND name='File Download'", false},
		{"outbound", propURL, " AND name='Outbound Link: Click'", false},
		{"buttons", propLabel, " AND name='Button Click' AND " + propLabel + "<>''", true},
		{"forms", propForm, " AND name='Form Submit' AND " + propForm + "<>''", true},
		{"eventCounts", "name", " AND name NOT IN ('pageview','404','Scroll Depth')", false},
	} {
		add(group.name, func(ctx context.Context) (any, error) {
			if a.isOpenDB() {
				switch group.name {
				case "eventCounts":
					return a.nativeRanking(ctx, site.ID, rng, q, "name", " AND name<>'pageview' AND name<>'404' AND name<>'Scroll Depth'", false, 200)
				case "utm", "utmMediums", "campaigns", "notFoundPages":
					if cached, used, err := a.nativeDimensionRows(ctx, site.ID, rng, q, group.name); used {
						return cached, err
					}
					return a.nativeRanking(ctx, site.ID, rng, q, group.expression, group.extra, group.visitors, 200)
				}
			}
			return a.groupRows(ctx, site.ID, rng, q, group.expression, group.extra, group.visitors)
		})
	}
	for _, dim := range []struct{ key, column string }{{"pageVisitors", "pathname"}, {"titles", "title"}, {"hostnames", "hostname"}} {
		list(dim.key, "SELECT "+dim.column+",count(DISTINCT "+visitorSQL+") AS n FROM events_v2 WHERE "+w+" AND name='pageview' AND "+dim.column+"<>'' GROUP BY 1 ORDER BY n DESC,1 LIMIT 200")
	}
	if a.cfg.DatabaseEngine == "opendb" {
		var once sync.Once
		var entry, exit []Row
		var loadErr error
		load := func(ctx context.Context) {
			once.Do(func() { entry, exit, loadErr = a.nativePageEnds(ctx, site.ID, rng, q) })
		}
		add("entryPages", func(ctx context.Context) (any, error) { load(ctx); return entry, loadErr })
		add("exitPages", func(ctx context.Context) (any, error) { load(ctx); return exit, loadErr })
	} else {
		for _, entry := range []struct{ key, order string }{{"entryPages", "ASC"}, {"exitPages", "DESC"}} {
			list(entry.key, "SELECT pathname,count(DISTINCT visitor) AS n FROM (SELECT pathname,"+visitorSQL+" AS visitor,row_number() OVER (PARTITION BY "+visitSQL+" ORDER BY timestamp "+entry.order+",id "+entry.order+") AS rn FROM events_v2 WHERE "+w+" AND name='pageview') AS ordered_pages WHERE rn=1 GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200")
		}
	}
	if want("heatmap") {
		// Visiting hours cover the seven local dates ending on the summary's date for every period.
		loc, err := uiLocation(site.Timezone)
		if err != nil {
			loc = time.UTC
		}
		now := asOf.In(loc)
		firstDay := time.Date(now.Year(), now.Month(), now.Day()-6, 0, 0, 0, 0, loc)
		week := Range{From: firstDay, maxEventID: rng.maxEventID, To: time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)}
		if selected != nil {
			// A tab may be opened after its summary was shown; use that summary's cutoff.
			week.To = asOf.Truncate(time.Second).Add(time.Second)
			if cache != nil {
				week.To, week.maxEventID = cache.rangeAt.To, cache.rangeAt.maxEventID
			}
		}
		days := make([]map[string]any, 7)
		for i := range days {
			d := time.Date(firstDay.Year(), firstDay.Month(), firstDay.Day()+i, 0, 0, 0, 0, time.UTC)
			days[i] = map[string]any{"date": d.Format("2006-01-02"), "dow": (int(d.Weekday())+6)%7 + 1}
		}
		result["heatmapDays"], result["heatmapHour"] = days, now.Hour()
		add("heatmap", func(ctx context.Context) (any, error) {
			if a.isOpenDB() {
				return a.nativeHeatmap(ctx, site.ID, week, q, loc)
			}
			hw, ha := where(site.ID, week, q)
			rows, err := a.rdb.QueryContext(ctx, "SELECT "+localHour+" AS slot,count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+hw+" AND name='pageview' GROUP BY slot ORDER BY slot", append([]any{site.Timezone}, ha...)...)
			if err != nil {
				return nil, err
			}
			defer rows.Close()
			heat := []map[string]any{}
			for rows.Next() {
				var slot, count int64
				if err := rows.Scan(&slot, &count); err != nil {
					return nil, err
				}
				day := time.Unix(slot/24*86400, 0).UTC()
				heat = append(heat, map[string]any{"date": day.Format("2006-01-02"), "dow": (int(day.Weekday())+6)%7 + 1, "hour": slot % 24, "value": count})
			}
			return heat, rows.Err()
		})
	}
	if err := parallel(ctx, tasks...); err != nil {
		return nil, err
	}
	return result, nil
}

type RecentVisitor struct {
	ID          string   `json:"id"`
	Pathname    string   `json:"pathname"`
	Source      string   `json:"source"`
	Country     string   `json:"country"`
	Browser     string   `json:"browser"`
	OS          string   `json:"os"`
	Device      string   `json:"device"`
	Screen      string   `json:"screen"`
	Language    string   `json:"language"`
	FirstSeen   string   `json:"firstSeen"`
	LastSeen    string   `json:"lastSeen"`
	Active      bool     `json:"active"`
	Pageviews   int64    `json:"pageviews"`
	Events      int64    `json:"events"`
	Pages       []string `json:"pages"`
	Visits      int      `json:"visits"`
	DaysVisited int      `json:"daysVisited"`
	Returning   bool     `json:"returning"`
	DurationSec int64    `json:"durationSec"`
	MaxScroll   int      `json:"maxScroll"`
	LikelyBot   bool     `json:"likelyBot"`
}

func (a *App) recentVisitorsOpenDB(ctx context.Context, siteID, since, activeSince int64) ([]RecentVisitor, error) {
	rows, err := a.rdb.QueryContext(ctx, "SELECT user_id,min(timestamp),max(timestamp),count(*),count(DISTINCT session_id) FROM events_v2 WHERE site_id=? AND timestamp>=? GROUP BY user_id ORDER BY 3 DESC,1 LIMIT 200", siteID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RecentVisitor{}
	byID := map[string]int{}
	ids := make([]any, 0, 200)
	for rows.Next() {
		var v RecentVisitor
		var first, last int64
		if err = rows.Scan(&v.ID, &first, &last, &v.Events, &v.Visits); err != nil {
			return nil, err
		}
		v.FirstSeen = time.Unix(first, 0).UTC().Format(time.RFC3339)
		v.LastSeen = time.Unix(last, 0).UTC().Format(time.RFC3339)
		v.Active = last >= activeSince
		if last > first {
			v.DurationSec = last - first
		}
		v.MaxScroll = -1
		v.Pages = []string{}
		byID[v.ID] = len(list)
		ids = append(ids, v.ID)
		list = append(list, v)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(list) == 0 {
		return list, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(list)), ",")
	args := make([]any, 0, len(list)+2)
	args = append(args, siteID, since)
	args = append(args, ids...)
	evRows, err := a.rdb.QueryContext(ctx, "SELECT user_id,timestamp,id,name,pathname,referrer_source,country_code,browser,os,device,screen,language FROM events_v2 WHERE site_id=? AND timestamp>=? AND user_id IN ("+placeholders+")", args...)
	if err != nil {
		return nil, err
	}
	defer evRows.Close()
	bestAt := make([]int64, len(list))
	bestID := make([]int64, len(list))
	haveLatest := make([]bool, len(list))
	pageSets := make([]map[string]struct{}, len(list))
	for evRows.Next() {
		var uid, name, pathname, source, country, browser, osName, device, screen, lang string
		var ts, evID int64
		if err = evRows.Scan(&uid, &ts, &evID, &name, &pathname, &source, &country, &browser, &osName, &device, &screen, &lang); err != nil {
			return nil, err
		}
		idx, ok := byID[uid]
		if !ok {
			continue
		}
		if name == "pageview" {
			list[idx].Pageviews++
		}
		if pageSets[idx] == nil {
			pageSets[idx] = map[string]struct{}{}
		}
		pageSets[idx][pathname] = struct{}{}
		if !haveLatest[idx] || ts > bestAt[idx] || (ts == bestAt[idx] && evID > bestID[idx]) {
			haveLatest[idx] = true
			bestAt[idx] = ts
			bestID[idx] = evID
			list[idx].Pathname = pathname
			list[idx].Source = source
			list[idx].Country = country
			list[idx].Browser = browser
			list[idx].OS = osName
			list[idx].Device = device
			list[idx].Screen = screen
			list[idx].Language = lang
		}
	}
	if err = evRows.Err(); err != nil {
		return nil, err
	}
	for i := range list {
		if len(pageSets[i]) == 0 {
			continue
		}
		pages := make([]string, 0, len(pageSets[i]))
		for p := range pageSets[i] {
			pages = append(pages, p)
		}
		slices.Sort(pages)
		if len(pages) > 20 {
			pages = pages[:20]
		}
		list[i].Pages = pages
	}
	return list, nil
}

func (a *App) visitors(w http.ResponseWriter, r *http.Request) error {
	site, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	windowSec := int64(1800)
	switch r.URL.Query().Get("window") {
	case "24h":
		windowSec = 86400
	case "7d":
		windowSec = 7 * 86400
	case "30d":
		windowSec = 30 * 86400
	}
	now := unixNow()
	since := now - windowSec
	activeSince := now - 300
	var list []RecentVisitor
	if a.isOpenDB() {
		list, err = a.recentVisitorsOpenDB(r.Context(), site.ID, since, activeSince)
		if err != nil {
			return err
		}
	} else {
		// The Go heap only holds the bounded aggregation result.
		pagesJSON := "json_group_array(DISTINCT pathname)"
		if a.cfg.DatabaseEngine == "postgres" {
			pagesJSON = "json_agg(DISTINCT pathname)"
		}
		rows, qerr := a.rdb.QueryContext(r.Context(), `SELECT user_id,min(timestamp),max(timestamp),sum(CASE WHEN name='pageview' THEN 1 ELSE 0 END),count(*),count(DISTINCT session_id),`+pagesJSON+`,
 (SELECT pathname FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT referrer_source FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT country_code FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT browser FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT os FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT device FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT screen FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1),
 (SELECT language FROM events_v2 last WHERE last.site_id=e.site_id AND last.user_id=e.user_id ORDER BY timestamp DESC,id DESC LIMIT 1)
 FROM events_v2 e WHERE site_id=? AND timestamp>=? GROUP BY e.site_id,e.user_id ORDER BY max(timestamp) DESC,e.user_id LIMIT 200`, site.ID, since)
		if qerr != nil {
			return qerr
		}
		defer rows.Close()
		list = []RecentVisitor{}
		for rows.Next() {
			var v RecentVisitor
			var first, last int64
			var pages string
			if err = rows.Scan(&v.ID, &first, &last, &v.Pageviews, &v.Events, &v.Visits, &pages, &v.Pathname, &v.Source, &v.Country, &v.Browser, &v.OS, &v.Device, &v.Screen, &v.Language); err != nil {
				return err
			}
			v.FirstSeen = time.Unix(first, 0).UTC().Format(time.RFC3339)
			v.LastSeen = time.Unix(last, 0).UTC().Format(time.RFC3339)
			v.Active = last >= activeSince
			if last > first {
				v.DurationSec = last - first
			}
			v.MaxScroll = -1
			_ = json.Unmarshal([]byte(pages), &v.Pages)
			if v.Pages == nil {
				v.Pages = []string{}
			}
			if len(v.Pages) > 20 {
				v.Pages = v.Pages[:20]
			}
			list = append(list, v)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}

	var returningCount, newCount int
	var scrollSum, scrollCount int64
	if len(list) > 0 {
		loc, locErr := uiLocation(site.Timezone)
		if locErr != nil {
			loc = time.UTC
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(list)), ",")
		daysMap := map[string]map[string]struct{}{}
		historySince := now - 90*86400
		if historySince > since {
			historySince = since
		}
		dArgs := make([]any, 0, len(list)+2)
		dArgs = append(dArgs, site.ID, historySince)
		for _, item := range list {
			dArgs = append(dArgs, item.ID)
		}
		if dRows, derr := a.rdb.QueryContext(r.Context(), "SELECT user_id,timestamp FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp>=? AND user_id IN ("+placeholders+")", dArgs...); derr == nil {
			for dRows.Next() {
				var uid string
				var ts int64
				if dRows.Scan(&uid, &ts) == nil {
					set := daysMap[uid]
					if set == nil {
						set = map[string]struct{}{}
						daysMap[uid] = set
					}
					set[time.Unix(ts, 0).In(loc).Format("2006-01-02")] = struct{}{}
				}
			}
			dRows.Close()
		}

		scrollMap := map[string]int{}
		sArgs := make([]any, 0, len(list)+2)
		sArgs = append(sArgs, site.ID, since)
		for _, item := range list {
			sArgs = append(sArgs, item.ID)
		}
		if sRows, serr := a.rdb.QueryContext(r.Context(), "SELECT user_id,props FROM events_v2 WHERE site_id=? AND name='Scroll Depth' AND timestamp>=? AND user_id IN ("+placeholders+")", sArgs...); serr == nil {
			for sRows.Next() {
				var uid, propsRaw string
				if sRows.Scan(&uid, &propsRaw) == nil {
					var m map[string]any
					if json.Unmarshal([]byte(propsRaw), &m) == nil {
						if depthVal, ok := m["depth"].(float64); ok && !math.IsNaN(depthVal) {
							d := max(0, min(100, int(math.Round(depthVal))))
							if prev, exists := scrollMap[uid]; !exists || d > prev {
								scrollMap[uid] = d
							}
						}
					}
				}
			}
			sRows.Close()
		}

		for i := range list {
			item := &list[i]
			item.DaysVisited = len(daysMap[item.ID])
			if item.DaysVisited == 0 && item.Pageviews > 0 {
				item.DaysVisited = 1
			}
			item.Returning = item.DaysVisited >= 2
			if item.Returning {
				returningCount++
			} else {
				newCount++
			}
			if d, ok := scrollMap[item.ID]; ok {
				item.MaxScroll = d
				scrollSum += int64(d)
				scrollCount++
			}
			item.LikelyBot = (item.Events >= 25 && item.MaxScroll < 0 && item.Pageviews == item.Events) || (item.Browser == "" && item.OS == "")
		}
	}

	returnRate := 0.0
	if len(list) > 0 {
		returnRate = math.Round(float64(returningCount)*1000/float64(len(list))) / 10
	}
	avgScroll := -1.0
	if scrollCount > 0 {
		avgScroll = math.Round(float64(scrollSum)*10/float64(scrollCount)) / 10
	}

	var total, online int
	if err = a.rdb.QueryRowContext(r.Context(), "SELECT count(DISTINCT user_id),count(DISTINCT CASE WHEN timestamp>=? THEN user_id END) FROM events_v2 WHERE site_id=? AND timestamp>=?", activeSince, site.ID, since).Scan(&total, &online); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{
		"rows":           list,
		"total":          total,
		"online":         online,
		"returningCount": returningCount,
		"newCount":       newCount,
		"returnRate":     returnRate,
		"avgScroll":      avgScroll,
		"timezone":       site.Timezone,
		"fetchedAt":      time.Now().UTC().Format(time.RFC3339),
	})
}

type cachedTrend struct {
	until  time.Time
	points []Point
}

// dailyTrend is a site's last 30 days, one point a day, for its card in the site list. Thirty days of events is far
// more to read than the 24 hours the card's numbers cover, and the list refreshes every half minute, so the result
// is kept for five minutes.
func (a *App) dailyTrend(ctx context.Context, s Site) ([]Point, error) {
	now := time.Now()
	a.trendMu.Lock()
	cached, ok := a.trends[s.ID]
	a.trendMu.Unlock()
	if ok && now.Before(cached.until) {
		return cached.points, nil
	}
	rng, err := parseRange(url.Values{"period": {"30d"}}, s.Timezone)
	if err != nil {
		return nil, err
	}
	points, err := a.series(ctx, s.ID, rng, nil)
	if err != nil {
		return nil, err
	}
	a.trendMu.Lock()
	if a.trends == nil {
		a.trends = map[int64]cachedTrend{}
	}
	a.trends[s.ID] = cachedTrend{until: now.Add(5 * time.Minute), points: points}
	a.trendMu.Unlock()
	return points, nil
}

// googleMapsKey is a browser key for the Maps JavaScript API, which Google issues as "AIza" and 35 more characters.
var googleMapsKey = regexp.MustCompile(`^AIza[0-9A-Za-z_-]{35}$`)

// googleMapsSettings is the Google Maps alternative to Mapbox for the visitor map. The key is sent to every
// dashboard and share page that shows the map, so it must be a browser key limited to this site's referrer.
func (a *App) googleMapsSettings(w http.ResponseWriter, r *http.Request) error {
	// The key itself is only ever in the env file (env_keys.go); the database keeps the switch.
	_, key := a.mapKeys()
	enabled := a.googleMaps.Load()
	if r.Method == "GET" {
		return jsonResponse(w, a.mapKeyState(enabled, key))
	}
	var in struct {
		Enabled *bool   `json:"enabled"`
		Key     *string `json:"key"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Key != nil {
		if err := a.saveMapKey(EnvGoogleMapsKey, *in.Key); err != nil {
			return err
		}
		_, key = a.mapKeys()
	}
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	if enabled && key == "" {
		return failure(400, "请先填写并保存 Google Maps API Key")
	}
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	flag := "false"
	if enabled {
		flag = "true"
	}
	if _, err = tx.ExecContext(r.Context(), "INSERT INTO settings(key,value) VALUES('google_maps_enabled',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", flag); err != nil {
		return err
	}
	// One map service at a time: turning Google Maps on turns Mapbox off.
	if enabled {
		if _, err = tx.ExecContext(r.Context(), "INSERT INTO settings(key,value) VALUES('mapbox_enabled','false') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	a.googleMaps.Store(enabled)
	return jsonResponse(w, a.mapKeyState(enabled, key))
}

// mapKeyState is what the settings page sees of a map service: whether it is on, whether a key is set (shown only
// by its start), and whether the page may save one into the env file.
func (a *App) mapKeyState(enabled bool, key string) map[string]any {
	return map[string]any{"enabled": enabled, "configured": key != "", "masked": maskKey(key), "editable": a.cfg.EnvFile != ""}
}

// Where the chosen map service (Mapbox or Google Maps) is used: on each site's statistics page, on the site
// overview's globe, or both. Wherever it is not used, or no service is on, the built-in map is shown.
const (
	mapUseDetail   = "map_use_detail"   // On by default: the statistics pages used the service before this setting.
	mapUseOverview = "map_use_overview" // Off by default: the overview keeps its dotted globe.
	// The built-in map's outlines: "regions" (countries with their provinces, the default) or "countries" only, a
	// quarter of the download and much less to draw, for those who want the page as light as it can be.
	mapOutline = "map_outline"
)

func (a *App) mapUsage(w http.ResponseWriter, r *http.Request) error {
	if r.Method == "PUT" {
		var in struct {
			Detail   *bool   `json:"detail"`
			Overview *bool   `json:"overview"`
			Outline  *string `json:"outline"`
		}
		if err := readJSON(w, r, &in); err != nil {
			return err
		}
		if in.Outline != nil {
			if *in.Outline != "regions" && *in.Outline != "countries" {
				return failure(400, "未知的地图轮廓")
			}
			if err := a.setSetting(r.Context(), mapOutline, *in.Outline); err != nil {
				return err
			}
		}
		for key, value := range map[string]*bool{mapUseDetail: in.Detail, mapUseOverview: in.Overview} {
			if value == nil {
				continue
			}
			if err := a.setSetting(r.Context(), key, strconv.FormatBool(*value)); err != nil {
				return err
			}
		}
	}
	return jsonResponse(w, map[string]any{
		"detail":   a.setting(r.Context(), mapUseDetail, "true") == "true",
		"overview": a.setting(r.Context(), mapUseOverview, "false") == "true",
		"outline":  a.setting(r.Context(), mapOutline, "regions"),
	})
}

// mapService is the map service that is on and has its key, with that key, or "" for the built-in map.
func (a *App) mapService(ctx context.Context) (service, key string) {
	if !a.plugin("maps", 0) {
		return "", ""
	}
	mapboxToken, googleKey := a.mapKeys()
	if a.googleMaps.Load() && googleKey != "" {
		return "google", googleKey
	}
	if a.setting(ctx, "mapbox_enabled", "true") == "true" && mapboxToken != "" {
		return "mapbox", mapboxToken
	}
	return "", ""
}

const overviewMapModeKey = "overview_map_mode"

func normalizeOverviewMapMode(mode string) string {
	if mode == "globe" || mode == "map" {
		return mode
	}
	return ""
}

// overviewMap tells the site overview which map to draw: the service with its browser key when the overview is set to
// use it, otherwise nothing and the page keeps its built-in globe.
func (a *App) overviewMap(w http.ResponseWriter, r *http.Request) error {
	mode := normalizeOverviewMapMode(a.setting(r.Context(), overviewMapModeKey, ""))
	service, key := a.mapService(r.Context())
	if service == "" || a.setting(r.Context(), mapUseOverview, "false") != "true" {
		return jsonResponse(w, map[string]string{"service": "", "mode": mode})
	}
	return jsonResponse(w, map[string]string{"service": service, "key": key, "mode": mode})
}

func (a *App) overviewMapPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Mode != "globe" && in.Mode != "map" {
		return failure(400, "操作无效")
	}
	if err := a.setSetting(r.Context(), overviewMapModeKey, in.Mode); err != nil {
		return err
	}
	return jsonResponse(w, map[string]string{"mode": in.Mode})
}
