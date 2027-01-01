package plost

import (
	"context"
	"database/sql"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
	"github.com/plost-dev/plost/internal/reportquery"
)

func strconvID(id int64) string { return strconv.FormatInt(id, 10) }

type Range struct {
	From   time.Time `json:"from"`
	To     time.Time `json:"to"`
	Period string    `json:"period"`
	// A dashboard snapshot can end before the last calendar bucket in a custom range.
	eventCutoff int64
	maxEventID  *int64 // Last committed event when this report was counted, including delayed arrivals.
}

func (r Range) asOf(t time.Time) Range {
	if end := t.Unix() + 1; end < r.To.Unix() {
		r.eventCutoff = end
	}
	return r
}

type Overview struct {
	Visitors   int64   `json:"visitors"`
	Visits     int64   `json:"visits"`
	Pageviews  int64   `json:"pageviews"`
	Online     int64   `json:"online"`
	BounceRate float64 `json:"bounceRate"`
	Duration   float64 `json:"duration"`
}
type Row struct {
	Name  string `json:"name"`
	Value int64  `json:"value"`
}
type RegionRow struct {
	Country string `json:"country"`
	Name    string `json:"name"`
	Value   int64  `json:"value"`
}

// CityRow is a city's visitors: its English name (the key), its Chinese name when one is known, and its country.
type CityRow struct {
	Country string `json:"country"`
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Value   int64  `json:"value"`
}
type Point struct {
	At         int64   `json:"at"`
	Visitors   int64   `json:"visitors"`
	Pageviews  int64   `json:"pageviews"`
	Visits     int64   `json:"visits"`
	BounceRate float64 `json:"bounceRate"`
	Duration   float64 `json:"duration"`
}
type Report struct {
	Site      Site     `json:"site"`
	Range     Range    `json:"range"`
	Overview  Overview `json:"overview"`
	Previous  Overview `json:"previous"`
	Series    []Point  `json:"series"`
	Sources   []Row    `json:"sources"`
	Pages     []Row    `json:"pages"`
	Countries []Row    `json:"countries"`
	// Regions counts visitors by province or state, for the map: an ISO 3166-2 code, or the name the online GeoIP
	// service gave, under its country.
	Regions []RegionRow `json:"regions"`
	// Cities counts visitors by city, where the GeoIP lookup named one (recorded since cities were added).
	Cities    []CityRow `json:"cities"`
	Browsers  []Row     `json:"browsers"`
	OS        []Row     `json:"os"`
	Devices   []Row     `json:"devices"`
	Languages []Row     `json:"languages"`
	Screens   []Row     `json:"screens"`
	Events    []Row     `json:"events"`
	Readonly  bool      `json:"readonly"`
	// Live counts the visitors online now (the last five minutes, like Overview.Online) by country, for the map, and
	// LivePoints places them where a City GeoIP database could (livepoints.go).
	Live []Row `json:"live"`
	// LiveRegions counts the same visitors by province or state where one was recorded, so the map can place those it
	// has no city for at their province instead of the middle of their country.
	LiveRegions []RegionRow    `json:"liveRegions"`
	LivePoints  []LivePoint    `json:"livePoints"`
	Details     map[string]any `json:"details,omitempty"`
}

func parseRange(q url.Values, zone string) (Range, error) {
	return parseRangeAt(q, zone, time.Now())
}

func parseRangeAt(q url.Values, zone string, now time.Time) (Range, error) {
	loc, err := time.LoadLocation(zone)
	if err != nil {
		loc = time.UTC
	}
	now = now.In(loc)
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	r := Range{From: midnight, To: now.Add(time.Second), Period: q.Get("period")}
	if r.Period == "" {
		r.Period = "today"
	}
	switch r.Period {
	case "today":
	case "yesterday":
		r.From = midnight.AddDate(0, 0, -1)
		r.To = midnight
	case "24h":
		r.From = now.Add(-24 * time.Hour)
	case "realtime":
		r.From = now.Add(-30 * time.Minute)
	case "7d":
		r.From = midnight.AddDate(0, 0, -6)
	case "30d", "28d":
		days := 29
		if r.Period == "28d" {
			days = 27
		}
		r.From = midnight.AddDate(0, 0, -days)
	case "all":
		r.From = time.Unix(0, 0).In(loc)
	case "91d":
		r.From = midnight.AddDate(0, 0, -90)
	case "month":
		r.From = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	case "last_month":
		r.To = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
		r.From = r.To.AddDate(0, -1, 0)
	case "year":
		r.From = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
	case "12mo":
		r.From = midnight.AddDate(-1, 0, 1)
	case "custom":
		from, e := time.ParseInLocation("2006-01-02", q.Get("from"), loc)
		if e != nil {
			return r, failure(400, "日期无效")
		}
		to, e := time.ParseInLocation("2006-01-02", q.Get("to"), loc)
		if e != nil || to.Before(from) || to.Sub(from) > 3660*24*time.Hour {
			return r, failure(400, "日期范围无效")
		}
		r.From = from
		r.To = to.AddDate(0, 0, 1)
	default:
		return r, failure(400, "不支持的统计时间范围")
	}
	return r, nil
}

var filterColumns = map[string]string{
	"source":       "referrer_source",
	"utm_source":   "utm_source",
	"utm_medium":   "utm_medium",
	"utm_campaign": "utm_campaign",
	"page":         "pathname",
	"country":      "country_code",
	"region":       "region",
	"city":         "city",
	"browser":      "browser",
	"os":           "os",
	"device":       "device",
	"language":     "language",
	"screen":       "screen",
	"hostname":     "hostname",
	"title":        "title",
}

func where(site int64, r Range, q url.Values) (string, []any) {
	w := "site_id=? AND timestamp>=? AND timestamp<?"
	end := r.To.Unix()
	if r.eventCutoff != 0 {
		end = min(end, r.eventCutoff)
	}
	args := []any{site, r.From.Unix(), end}
	if r.maxEventID != nil {
		w += " AND events_v2.id<=?"
		args = append(args, *r.maxEventID)
	}
	for _, k := range []string{"source", "utm_source", "utm_medium", "utm_campaign", "page", "country", "region", "city", "browser", "os", "device", "language", "screen", "hostname", "title"} {
		if values, ok := q[k]; ok && len(values) > 0 {
			w += " AND " + filterColumns[k] + "=?"
			args = append(args, short(values[0], 2048))
		}
	}
	if values, ok := q["channel"]; ok && len(values) > 0 && values[0] != "" {
		w += " AND (" + channelSQL + ")=?"
		args = append(args, short(values[0], 64))
	}
	return w, args
}

func (a *App) overview(ctx context.Context, site int64, r Range, q url.Values) (Overview, error) {
	o, err := a.rangeOverview(ctx, site, r, q)
	if err == nil {
		o.Online, err = a.onlineNow(ctx, site, q)
	}
	return o, err
}

func (a *App) rangeOverview(ctx context.Context, site int64, r Range, q url.Values) (Overview, error) {
	if a.cfg.DatabaseEngine == "opendb" {
		return a.nativeRangeOverview(ctx, site, r, q)
	}
	w, args := where(site, r, q)
	var o Overview
	if a.cfg.DatabaseEngine != "postgres" {
		err := a.rdb.QueryRowContext(ctx, reportquery.SQLiteOverview(w, visitorSQL, visitSQL), args...).Scan(&o.Visitors, &o.Visits, &o.Pageviews, &o.BounceRate, &o.Duration)
		return o, err
	}
	err := a.rdb.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+"),count(DISTINCT "+visitSQL+"),count(*) FROM events_v2 WHERE "+w+" AND name='pageview'", args...).Scan(&o.Visitors, &o.Visits, &o.Pageviews)
	if err != nil {
		return o, err
	}
	if o.Visits > 0 {
		err = a.rdb.QueryRowContext(ctx, `SELECT COALESCE(100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*),0),COALESCE(avg(dur),0) FROM (SELECT count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM events_v2 WHERE `+w+` AND name='pageview' GROUP BY `+visitSQL+`) AS visits`, args...).Scan(&o.BounceRate, &o.Duration)
		if err != nil {
			return o, err
		}
	}
	return o, nil
}

// onlineNow counts the visitors of the last five minutes, with the report's filters.
func (a *App) onlineNow(ctx context.Context, site int64, q url.Values) (n int64, err error) {
	live := Range{From: time.Now().Add(-5 * time.Minute), To: time.Now().Add(time.Second)}
	w, args := where(site, live, q)
	err = a.rdb.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w, args...).Scan(&n)
	return
}

func (a *App) rows(ctx context.Context, site int64, r Range, q url.Values, column string, pageviews bool, events bool) ([]Row, error) {
	allowed := map[string]bool{"referrer_source": true, "pathname": true, "country_code": true, "browser": true, "os": true, "device": true, "language": true, "screen": true, "name": true}
	if !allowed[column] {
		return nil, fmt.Errorf("invalid dimension")
	}
	if a.cfg.DatabaseEngine == "opendb" && ((column == "pathname" && pageviews && !events) || (column == "name" && events) || (column != "pathname" && column != "name" && !pageviews && !events)) {
		if rows, used, err := a.nativeDimensionRows(ctx, site, r, q, column); used {
			return rows, err
		}
	}
	w, args := where(site, r, q)
	metric := "count(DISTINCT " + visitorSQL + ")"
	if pageviews || events {
		metric = "count(*)"
	}
	if events {
		w += " AND name<>'pageview'"
	} else {
		w += " AND name='pageview'"
	}
	// Every country, since the map colours each one from this list; other dimensions keep their 50 busiest.
	limit := "50"
	if column == "country_code" {
		limit = "300"
	}
	if a.isOpenDB() {
		n := 50
		if column == "country_code" {
			n = 300
		}
		extra := " AND name='pageview'"
		if events {
			extra = " AND name<>'pageview'"
		}
		return a.nativeRanking(ctx, site, r, q, column, extra, !pageviews && !events, n)
	}
	table := "events_v2"
	if a.isSQLite() {
		table = sqliteFilterTable(q)
	}
	rows, err := a.rdb.QueryContext(ctx, "SELECT "+column+","+metric+" AS n FROM "+table+" WHERE "+w+" GROUP BY "+column+" ORDER BY n DESC,"+column+" LIMIT "+limit, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Row{}
	for rows.Next() {
		var v Row
		if err = rows.Scan(&v.Name, &v.Value); err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, rows.Err()
}

func seriesBounds(start, end time.Time, interval string) ([]time.Time, bool, error) {
	span := end.Sub(start)
	hourly := span <= 26*time.Hour
	monthly := span > 93*24*time.Hour
	if interval != "" {
		hourly = interval == "hour" || interval == "minute"
		monthly = interval == "month"
	}
	if hourly {
		minute := 0
		if interval == "minute" {
			minute = start.Minute()
		}
		start = time.Date(start.Year(), start.Month(), start.Day(), start.Hour(), minute, 0, 0, start.Location())
	}
	if monthly {
		start = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location())
	}
	bounds := []time.Time{start}
	for bounds[len(bounds)-1].Before(end) && len(bounds) < 3000 {
		last := bounds[len(bounds)-1]
		next := last.AddDate(0, 0, 1)
		if hourly {
			next = last.Add(time.Hour)
			if interval == "minute" {
				next = last.Add(time.Minute)
			}
		} else if monthly {
			next = last.AddDate(0, 1, 0)
		} else if interval == "week" {
			next = last.AddDate(0, 0, 7)
		}
		bounds = append(bounds, next)
	}
	if bounds[len(bounds)-1].Before(end) {
		return nil, false, failure(400, "图表间隔过小，请扩大间隔")
	}
	return bounds, hourly, nil
}

func (a *App) series(ctx context.Context, site int64, r Range, q url.Values) ([]Point, error) {
	bounds, err := a.reportBounds(ctx, site, r, q)
	if err != nil {
		return nil, err
	}
	points := []Point{}
	for _, b := range bounds[:len(bounds)-1] {
		points = append(points, Point{At: b.Unix()})
	}
	if len(points) == 0 {
		return points, nil
	}
	if a.cfg.DatabaseEngine == "opendb" {
		return a.nativeSeries(ctx, site, r, q, bounds)
	}
	// Explicit calendar boundaries keep daily grouping correct across DST and non-hour timezones.
	caseSQL := "CASE"
	args := []any{}
	for i, b := range bounds[1:] {
		caseSQL += " WHEN timestamp<? THEN " + strconv.Itoa(i)
		args = append(args, b.Unix())
	}
	caseSQL += " ELSE -1 END"
	w, wa := where(site, r, q)
	args = append(args, wa...)
	// Pageviews fall in the bucket they happened in. A visit belongs to the bucket it started in, so a visit that runs
	// past a bucket boundary is counted once and the buckets add up to the overview's visit total; its bounce and
	// duration are measured over the whole visit. Visitors are distinct within each bucket (hour, day, week or month),
	// as in Umami, so a visitor who returns in a later hour is counted in that hour too.
	visitorBucket := "SELECT bucket,count(DISTINCT visitor) AS n FROM ev GROUP BY bucket"
	query := "WITH ev AS (SELECT " + caseSQL + " AS bucket," + visitorSQL + " AS visitor," + visitSQL + " AS visit,timestamp FROM events_v2 WHERE " + w + " AND name='pageview'), " +
		"vi AS (SELECT min(bucket) AS bucket,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM ev GROUP BY visit), " +
		"b AS (SELECT bucket,count(*) AS pv FROM ev GROUP BY bucket), " +
		"va AS (SELECT bucket,count(*) AS n,100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*) AS bounce,avg(dur) AS dur FROM vi GROUP BY bucket), " +
		"vu AS (" + visitorBucket + ") " +
		"SELECT b.bucket,COALESCE(vu.n,0),b.pv,COALESCE(va.n,0),COALESCE(va.bounce,0),COALESCE(va.dur,0) FROM b LEFT JOIN vu ON vu.bucket=b.bucket LEFT JOIN va ON va.bucket=b.bucket"
	if a.cfg.DatabaseEngine != "postgres" {
		query = reportquery.MaterializeEvents(query)
	}
	rows, err := a.rdb.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i int
		var uv, pv int64
		var visits int64
		var bounce, duration float64
		if err := rows.Scan(&i, &uv, &pv, &visits, &bounce, &duration); err != nil {
			return nil, err
		}
		if i >= 0 && i < len(points) {
			points[i].Visitors = uv
			points[i].Pageviews = pv
			points[i].Visits = visits
			points[i].BounceRate = bounce
			points[i].Duration = duration
		}
	}
	return points, rows.Err()
}

func (a *App) report(r *http.Request, site Site, readonly bool) (Report, error) {
	q := r.URL.Query()
	rng, err := parseRange(q, site.Timezone)
	if err != nil {
		return Report{}, err
	}
	result, err := a.cachedReport(r.Context(), site, rng, q)
	if err != nil {
		return result, err
	}
	result.Site, result.Readonly = site, readonly
	// Who is online now is never served from the cache: these are small scans of the last five minutes.
	err = parallel(r.Context(),
		func(ctx context.Context) (err error) {
			result.Overview.Online, err = a.onlineNow(ctx, site.ID, q)
			return
		},
		func(ctx context.Context) (err error) { result.Live, err = a.liveCountries(ctx, site.ID, q); return },
		func(ctx context.Context) (err error) {
			result.LiveRegions, err = a.liveRegions(ctx, site.ID, q)
			return
		},
	)
	if err != nil {
		return result, err
	}
	result.LivePoints = a.live.points(site.ID, time.Now(), strings.ToUpper(q.Get("country")))
	return result, nil
}

func previousReportRange(rng Range) Range {
	prev := Range{From: rng.From.Add(-rng.To.Sub(rng.From)), To: rng.From, Period: rng.Period, maxEventID: rng.maxEventID}
	if rng.Period == "yesterday" {
		prev.From = rng.From.AddDate(0, 0, -1)
	}
	return prev
}

// computeReport runs the statistics of a range, everything in a report except who is online now.
func (a *App) computeReport(ctx context.Context, site Site, rng Range, q url.Values) (Report, error) {
	if ctx.Value(reportObserverKey{}) != nil {
		ctx = context.WithValue(ctx, reportEngineKey{}, a.cfg.DatabaseEngine)
	}
	var work *historyUpdate
	var calendarReady bool
	sqliteAll := a.isSQLite() && rng.Period == "all"
	longNative := a.isOpenDB() && (rng.Period == "all" || rng.To.Sub(rng.From) > 26*time.Hour)
	if a.cfg.DatabaseEngine == "opendb" {
		var err error
		rng, err = a.nativeFrozenRange(ctx, rng)
		if err != nil {
			return Report{}, err
		}
		if !longNative {
			ctx = withNativeVisitCache(ctx)
			cleanup, err := a.primeNativeVisitCache(ctx, site.ID, rng, q)
			if err != nil {
				return Report{}, err
			}
			defer cleanup()
		}
		calendarReady = rng.Period == "all" && q.Get("ui") == "1" && rng.maxEventID != nil && *rng.maxEventID > 0 && *rng.maxEventID/4 < nativeQueryBudget()/2
		if calendarReady {
			ctx, work, err = a.startHistory(ctx, site.ID, rng, q, historyFull)
			if err != nil {
				return Report{}, err
			}
		}
		if work == nil || !work.reusePages && work.coldRows["country_code"] == nil {
			ctx = a.withNativeDimensions(ctx, site.ID, rng, q, nativeQueryBudget())
			dimensionsCleanup, err := a.primeNativeDimensions(ctx, site.ID, rng, q)
			if err != nil {
				return Report{}, err
			}
			defer dimensionsCleanup()
		}
	}
	var panels map[string]any
	if sqliteAll {
		var err error
		rng, err = a.frozenRange(ctx, rng)
		if err != nil {
			return Report{}, err
		}
	}
	result := Report{Site: site, Range: rng}
	if sqliteAll {
		// The calendar and rankings share the same event cutoff. Bound the
		// number of scans irrespective of the number of standard dimensions.
		err := parallel(ctx, func(ctx context.Context) (err error) {
			result.Overview, result.Series, err = a.sqliteCalendar(ctx, site.ID, rng, q)
			return
		}, func(ctx context.Context) (err error) {
			panels, err = a.sqliteRankings(ctx, site.ID, rng, q, nil)
			return
		})
		if err != nil {
			return Report{}, err
		}
		calendarReady = true
	} else if work != nil && work.ready {
		if work.reusePages {
			result = work.next.panels
			result.Site, result.Range = site, rng
		} else if work.next.ends != nil {
			ctx = a.withHistoryEnds(ctx, site.ID, rng, q, work.next.ends)
		}
		result.Overview, result.Series = work.calendar()
	} else if calendarReady {
		var err error
		ctx, result.Overview, result.Series, err = a.historyCalendar(ctx, site.ID, rng, q)
		if err != nil {
			return Report{}, err
		}
	}
	tasks := []func(context.Context) error{
		func(ctx context.Context) (err error) {
			if longNative || sqliteAll {
				if !calendarReady {
					result.Overview, result.Series, err = a.reportCalendar(ctx, site.ID, rng, q)
				}
				if err == nil {
					result.Overview.Online, err = a.onlineNow(ctx, site.ID, q)
				}
			} else {
				result.Overview, err = a.overview(ctx, site.ID, rng, q)
			}
			return
		},
		func(ctx context.Context) (err error) {
			if rows, ok := panels["region"].([]RegionRow); ok {
				result.Regions = rows
			} else if work == nil || !work.reusePages || work.changedGeo {
				result.Regions, err = a.regions(ctx, site.ID, rng, q)
			}
			return
		},
		func(ctx context.Context) (err error) {
			if rows, ok := panels["city"].([]CityRow); ok {
				result.Cities = rows
			} else if work == nil || !work.reusePages || work.changedGeo {
				result.Cities, err = a.cities(ctx, site.ID, rng, q)
			}
			return
		},
	}
	if !longNative && !sqliteAll {
		tasks = append(tasks, func(ctx context.Context) (err error) { result.Series, err = a.series(ctx, site.ID, rng, q); return })
	}
	if rng.Period != "all" {
		prev := previousReportRange(rng)
		tasks = append(tasks, func(ctx context.Context) (err error) {
			if longNative {
				result.Previous, _, err = a.boundedCalendar(ctx, site.ID, prev, q, nil)
				return
			}
			result.Previous, err = a.rangeOverview(ctx, site.ID, prev, q)
			return
		})
	}
	for _, v := range []struct {
		col        string
		out        *[]Row
		pv, events bool
	}{
		{"referrer_source", &result.Sources, false, false}, {"pathname", &result.Pages, true, false}, {"country_code", &result.Countries, false, false}, {"browser", &result.Browsers, false, false}, {"os", &result.OS, false, false}, {"device", &result.Devices, false, false}, {"language", &result.Languages, false, false}, {"screen", &result.Screens, false, false}, {"name", &result.Events, false, true},
	} {
		if rows, ok := panels[v.col].([]Row); ok {
			*v.out = rows
			continue
		}
		if work != nil {
			if v.events && work.reuseEvents {
				result.Events = work.next.panels.Events
				continue
			}
			if !v.events && work.reusePages {
				continue
			}
		}
		tasks = append(tasks, func(ctx context.Context) (err error) {
			*v.out, err = a.rows(ctx, site.ID, rng, q, v.col, v.pv, v.events)
			return
		})
	}
	if q.Get("ui") == "1" {
		tasks = append(tasks, func(ctx context.Context) (err error) {
			result.Details, err = a.reportDetails(ctx, site, rng, q)
			return
		})
	}
	err := parallel(ctx, tasks...)
	if err == nil {
		a.publishHistory(work, result)
	}
	return result, err
}

// reportViewer resolves the site and the current permission on every request, including cache hits.
func (a *App) reportViewer(r *http.Request) (Site, bool, error) {
	if token := r.PathValue("token"); token != "" {
		s, err := a.sharedSite(r, token)
		if err != nil {
			return Site{}, true, failure(404, "分享不存在或已撤销")
		}
		return s, true, nil
	}
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return Site{}, true, failure(404, "网站不存在")
	}
	u, _ := a.user(r)
	if u == nil && !s.Public {
		return Site{}, true, failure(401, "请先登录，或使用分享链接")
	}
	return s, u == nil, nil
}

func (a *App) siteReport(w http.ResponseWriter, r *http.Request) error {
	s, readonly, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	report, err := a.report(r, s, readonly)
	if err != nil {
		return err
	}
	return jsonResponse(w, report)
}
func escapeSQLLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (a *App) activity(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	query := r.URL.Query()
	rng, err := parseRange(query, s.Timezone)
	if err != nil {
		return err
	}
	limit := 200
	if rawLimit := strings.TrimSpace(query.Get("limit")); rawLimit != "" {
		n, convErr := strconv.Atoi(rawLimit)
		if convErr != nil || n < 1 || n > 200 {
			return failure(400, "limit 参数无效")
		}
		limit = n
	}
	whereSQL, args := where(s.ID, rng, query)
	switch kind := strings.TrimSpace(query.Get("kind")); kind {
	case "", "all":
	case "pageview":
		whereSQL += " AND name='pageview'"
	case "custom":
		whereSQL += " AND name<>'pageview'"
	default:
		return failure(400, "不支持的事件类型")
	}
	if before := strings.TrimSpace(query.Get("before")); before != "" {
		tsRaw, idRaw, ok := strings.Cut(before, ":")
		ts, e1 := strconv.ParseInt(tsRaw, 10, 64)
		id, e2 := strconv.ParseInt(idRaw, 10, 64)
		if !ok || e1 != nil || e2 != nil || ts < 0 || id <= 0 {
			return failure(400, "分页游标无效")
		}
		whereSQL += " AND (timestamp < ? OR (timestamp = ? AND id < ?))"
		args = append(args, ts, ts, id)
	}
	if q := strings.TrimSpace(query.Get("q")); q != "" {
		if len(q) > 120 {
			return failure(400, "搜索关键词过长")
		}
		pat := "%" + escapeSQLLike(strings.ToLower(q)) + "%"
		cols := []string{"name", "pathname", "referrer_source", "country_code", "region", "city", "city_zh", "browser", "os", "device", "utm_source", "utm_medium", "utm_campaign"}
		conds := make([]string, len(cols))
		for i, col := range cols {
			conds[i] = "lower(" + col + ") LIKE ? ESCAPE '\\'"
			args = append(args, pat)
		}
		whereSQL += " AND (" + strings.Join(conds, " OR ") + ")"
	}
	rows, err := a.rdb.QueryContext(r.Context(), "SELECT id,timestamp,name,pathname,referrer_source,country_code,region,city,city_zh,browser,os,device,screen,utm_source,utm_medium,utm_campaign FROM events_v2 WHERE "+whereSQL+" ORDER BY timestamp DESC,id DESC LIMIT "+strconv.Itoa(limit+1), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	result := []map[string]any{}
	var lastAt, lastID int64
	for rows.Next() {
		var id, at int64
		var name, page, source, country, region, city, cityZh, browser, osName, device, screen, utmSource, utmMedium, utmCampaign string
		if err := rows.Scan(&id, &at, &name, &page, &source, &country, &region, &city, &cityZh, &browser, &osName, &device, &screen, &utmSource, &utmMedium, &utmCampaign); err != nil {
			return err
		}
		result = append(result, map[string]any{
			"id":          id,
			"at":          at,
			"name":        name,
			"page":        page,
			"source":      source,
			"country":     country,
			"region":      region,
			"city":        city,
			"cityLabel":   cityZh,
			"browser":     browser,
			"os":          osName,
			"device":      device,
			"screen":      screen,
			"utmSource":   utmSource,
			"utmMedium":   utmMedium,
			"utmCampaign": utmCampaign,
			"channel":     eventingest.ClassifyChannel(source, utmMedium),
		})
		if len(result) == limit {
			lastAt, lastID = at, id
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	hasMore := len(result) > limit
	if query.Get("paged") == "1" {
		nextBefore := ""
		if hasMore {
			result = result[:limit]
			nextBefore = strconv.FormatInt(lastAt, 10) + ":" + strconv.FormatInt(lastID, 10)
		}
		return jsonResponse(w, map[string]any{"rows": result, "hasMore": hasMore, "nextBefore": nextBefore})
	}
	return jsonResponse(w, result)
}

func (a *App) statsAPI(w http.ResponseWriter, r *http.Request) error {
	authHeader := r.Header.Get("Authorization")
	token := strings.TrimPrefix(authHeader, "Bearer ")
	if token == authHeader || token == "" {
		return failure(401, "需要 Bearer API Key")
	}
	// An API key, or a share link's credential as before API keys existed.
	s, scope, err := a.apiKeySiteWithScope(r.Context(), token)
	if err == nil {
		if scope != "read" && scope != "all" {
			return failure(403, "该 API Key 仅用于数据上报，不允许读取统计")
		}
	} else {
		s, err = a.sharedSite(r, token)
	}
	if err != nil {
		return failure(401, "API Key 无效或已删除")
	}
	if !a.limits.allow("stats", token, 60, time.Minute) {
		w.Header().Set("Retry-After", "60")
		return failure(429, "请求过于频繁")
	}
	for key, values := range r.URL.Query() {
		if (key != "period" && key != "domain") || len(values) != 1 {
			return failure(400, "只支持单个 period 和 domain 参数")
		}
	}
	if d := r.URL.Query().Get("domain"); d != "" && d != s.Domain {
		return failure(403, "凭证不允许读取这个网站")
	}
	period := r.URL.Query().Get("period")
	if period == "" {
		period = "summary"
	}
	if period != "summary" && period != "live" && period != "today" && period != "yesterday" {
		return failure(400, "不支持的统计时间范围")
	}
	statsOverview := func(rng Range, o Overview) map[string]any {
		return map[string]any{"date": rng.From.Format("2006-01-02"), "visitors": o.Visitors, "visits": o.Visits, "pageviews": o.Pageviews}
	}
	var data any
	switch period {
	case "live":
		online, err := a.onlineNow(r.Context(), s.ID, nil)
		if err != nil {
			return err
		}
		data = map[string]int64{"online": online}
	case "today":
		today, err := parseRange(url.Values{"period": {"today"}}, s.Timezone)
		if err != nil {
			return err
		}
		t, err := a.rangeOverview(r.Context(), s.ID, today, nil)
		if err != nil {
			return err
		}
		data = statsOverview(today, t)
	case "yesterday":
		yesterday, err := parseRange(url.Values{"period": {"yesterday"}}, s.Timezone)
		if err != nil {
			return err
		}
		y, err := a.rangeOverview(r.Context(), s.ID, yesterday, nil)
		if err != nil {
			return err
		}
		data = statsOverview(yesterday, y)
	case "summary":
		today, err := parseRange(url.Values{"period": {"today"}}, s.Timezone)
		if err != nil {
			return err
		}
		yesterday, err := parseRange(url.Values{"period": {"yesterday"}}, s.Timezone)
		if err != nil {
			return err
		}
		var online int64
		var t, y Overview
		if err := parallel(r.Context(),
			func(ctx context.Context) (err error) { online, err = a.onlineNow(ctx, s.ID, nil); return },
			func(ctx context.Context) (err error) { t, err = a.rangeOverview(ctx, s.ID, today, nil); return },
			func(ctx context.Context) (err error) { y, err = a.rangeOverview(ctx, s.ID, yesterday, nil); return },
		); err != nil {
			return err
		}
		data = map[string]any{
			"online":    online,
			"today":     statsOverview(today, t),
			"yesterday": statsOverview(yesterday, y),
		}
	}
	return jsonResponse(w, map[string]any{"apiVersion": "1", "site": map[string]string{"domain": s.Domain, "timezone": s.Timezone}, "period": period, "generatedAt": time.Now().UTC().Format(time.RFC3339), "onlineWindowSeconds": 300, "data": data})
}

func (a *App) exportCSV(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	report, err := a.report(r, s, false)
	if err != nil {
		return err
	}
	extra, err := a.selectedReportDetails(r.Context(), s, report.Range, r.URL.Query(), map[string]bool{
		"channels": true, "aiSources": true, "utm": true, "utmMediums": true, "campaigns": true,
	}, time.Now(), nil)
	if err != nil {
		return err
	}
	detailRows := func(key string) []Row {
		rows, _ := extra[key].([]Row)
		return rows
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="plost-report.csv"`)
	c := csv.NewWriter(w)
	defer c.Flush()
	_ = c.Write([]string{"dimension", "name", "value"})
	for _, section := range []struct {
		name string
		rows []Row
	}{
		{"sources", report.Sources},
		{"channels", detailRows("channels")},
		{"ai_sources", detailRows("aiSources")},
		{"utm_sources", detailRows("utm")},
		{"utm_mediums", detailRows("utmMediums")},
		{"utm_campaigns", detailRows("campaigns")},
		{"pages", report.Pages},
		{"countries", report.Countries},
		{"browsers", report.Browsers},
		{"os", report.OS},
		{"devices", report.Devices},
		{"languages", report.Languages},
		{"screens", report.Screens},
		{"events", report.Events},
	} {
		for _, row := range section.rows {
			name := row.Name
			if strings.HasPrefix(name, "=") || strings.HasPrefix(name, "+") || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "@") || strings.HasPrefix(name, "\t") || strings.HasPrefix(name, "\r") {
				name = "'" + name
			}
			if err := c.Write([]string{section.name, name, strconvID(row.Value)}); err != nil {
				return err
			}
		}
	}
	c.Flush()
	return c.Error()
}

func escapeCSVCell(value string) string {
	if strings.HasPrefix(value, "=") || strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") || strings.HasPrefix(value, "@") || strings.HasPrefix(value, "\t") || strings.HasPrefix(value, "\r") {
		return "'" + value
	}
	return value
}

func (a *App) exportRawEventsCSV(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	rng, err := parseRange(r.URL.Query(), s.Timezone)
	if err != nil {
		return err
	}
	whereSQL, args := where(s.ID, rng, r.URL.Query())
	rows, err := a.rdb.QueryContext(r.Context(),
		"SELECT timestamp,name,hostname,pathname,referrer,referrer_source,country_code,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,"+visitorSQL+",session_id FROM events_v2 WHERE "+whereSQL+" ORDER BY timestamp ASC,id ASC LIMIT 100000",
		args...,
	)
	if err != nil {
		return err
	}
	defer rows.Close()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="plost-events.csv"`)
	c := csv.NewWriter(w)
	defer c.Flush()
	_ = c.Write([]string{
		"timestamp", "name", "hostname", "pathname", "referrer", "referrer_source",
		"country", "region", "city", "city_zh", "browser", "os", "device",
		"language", "screen", "title", "utm_source", "utm_medium", "utm_campaign",
		"visitor", "session",
	})
	for rows.Next() {
		var ts int64
		var name, host, page, ref, src, country, region, city, cityZh, browser, osName, device, lang, screen, title, uSrc, uMed, uCmp, visitor, session string
		if err := rows.Scan(&ts, &name, &host, &page, &ref, &src, &country, &region, &city, &cityZh, &browser, &osName, &device, &lang, &screen, &title, &uSrc, &uMed, &uCmp, &visitor, &session); err != nil {
			return err
		}
		record := []string{
			time.Unix(ts, 0).UTC().Format(time.RFC3339),
			escapeCSVCell(name),
			escapeCSVCell(host),
			escapeCSVCell(page),
			escapeCSVCell(ref),
			escapeCSVCell(src),
			escapeCSVCell(country),
			escapeCSVCell(region),
			escapeCSVCell(city),
			escapeCSVCell(cityZh),
			escapeCSVCell(browser),
			escapeCSVCell(osName),
			escapeCSVCell(device),
			escapeCSVCell(lang),
			escapeCSVCell(screen),
			escapeCSVCell(title),
			escapeCSVCell(uSrc),
			escapeCSVCell(uMed),
			escapeCSVCell(uCmp),
			escapeCSVCell(visitor),
			escapeCSVCell(session),
		}
		if err := c.Write(record); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	c.Flush()
	return c.Error()
}

func (a *App) openapi(w http.ResponseWriter, r *http.Request) {
	sec := []any{map[string]any{"bearerAuth": []string{}}}
	domainParam := map[string]any{
		"name":        "domain",
		"in":          "query",
		"required":    false,
		"description": "Optional verification against the API key's scoped domain.",
		"schema":      map[string]any{"type": "string"},
	}
	periodParam := func(def string) map[string]any {
		return map[string]any{
			"name":     "period",
			"in":       "query",
			"required": false,
			"schema":   map[string]any{"type": "string", "enum": []string{"today", "yesterday", "24h", "7d", "30d", "all"}, "default": def},
		}
	}
	limitParam := map[string]any{
		"name":     "limit",
		"in":       "query",
		"required": false,
		"schema":   map[string]any{"type": "integer", "minimum": 1, "maximum": 50, "default": 20},
	}
	topParams := []map[string]any{
		{
			"name":     "dimension",
			"in":       "query",
			"required": false,
			"schema":   map[string]any{"type": "string", "enum": v1TopDimensionNames, "default": "pages"},
		},
		periodParam("30d"),
		limitParam,
		domainParam,
	}
	for _, key := range v1TopFilterKeys {
		topParams = append(topParams, map[string]any{
			"name":     key,
			"in":       "query",
			"required": false,
			"schema":   map[string]any{"type": "string"},
		})
	}
	_ = jsonResponse(w, map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]string{"title": "Plost Go statistics API", "version": "0.3.0", "description": "API keys support read (statistics & MCP), ingest (revenue & bot-hit), and all scopes."},
		"paths": map[string]any{
			"/api/v1/stats": map[string]any{
				"get": map[string]any{
					"summary":  "Online, today and yesterday metrics for the API key's site",
					"security": sec,
					"parameters": []map[string]any{
						{
							"name":     "period",
							"in":       "query",
							"required": false,
							"schema":   map[string]any{"type": "string", "enum": []string{"summary", "live", "today", "yesterday"}, "default": "summary"},
						},
						domainParam,
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Site statistics"},
						"400": map[string]any{"description": "Invalid query parameter or period"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"403": map[string]any{"description": "Domain does not match API key scope"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/metrics": map[string]any{
				"get": map[string]any{
					"summary":  "Exact metrics within a Unix-second window [from, to)",
					"security": sec,
					"parameters": []map[string]any{
						{"name": "from", "in": "query", "required": true, "schema": map[string]any{"type": "integer", "minimum": 0}},
						{"name": "to", "in": "query", "required": true, "schema": map[string]any{"type": "integer", "minimum": 0}},
						domainParam,
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Window metrics"},
						"400": map[string]any{"description": "Invalid parameters or time window"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"403": map[string]any{"description": "Domain does not match API key scope"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/pages": map[string]any{
				"get": map[string]any{
					"summary":  "Single-page counters (?path=...) or top pages ranking",
					"security": sec,
					"parameters": []map[string]any{
						{"name": "path", "in": "query", "required": false, "schema": map[string]any{"type": "string", "minLength": 1, "maxLength": 2048}},
						periodParam("30d"),
						limitParam,
						domainParam,
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "Page counters or top pages list"},
						"400": map[string]any{"description": "Invalid query parameter"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"403": map[string]any{"description": "Domain does not match API key scope"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/top": map[string]any{
				"get": map[string]any{
					"summary":    "Top rankings by dimension with optional report filters",
					"security":   sec,
					"parameters": topParams,
					"responses": map[string]any{
						"200": map[string]any{"description": "Dimension ranking rows"},
						"400": map[string]any{"description": "Unsupported dimension, period or filter parameter"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"403": map[string]any{"description": "Domain does not match API key scope"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/badge.svg": map[string]any{
				"get": map[string]any{
					"summary":  "Embeddable SVG badge (public site via ?site= or private site via Bearer API key)",
					"security": []any{map[string]any{}, map[string]any{"bearerAuth": []string{}}},
					"parameters": []map[string]any{
						{"name": "site", "in": "query", "required": false, "schema": map[string]any{"type": "string"}},
						{"name": "metric", "in": "query", "required": false, "schema": map[string]any{"type": "string", "enum": []string{"online", "visitors", "pageviews"}, "default": "visitors"}},
						periodParam("today"),
						{"name": "color", "in": "query", "required": false, "schema": map[string]any{"type": "string", "default": "6d5dfc"}},
						{"name": "label", "in": "query", "required": false, "schema": map[string]any{"type": "string", "maxLength": 40}},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "SVG badge image"},
						"400": map[string]any{"description": "Invalid metric or period"},
						"401": map[string]any{"description": "Authentication or public site parameter required"},
						"403": map[string]any{"description": "Domain does not match API key scope"},
						"404": map[string]any{"description": "Site not found or private"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/bot-hit": map[string]any{
				"post": map[string]any{
					"summary":  "Push AI crawler & agent requests from reverse proxy or edge middleware",
					"security": sec,
					"responses": map[string]any{
						"200": map[string]any{"description": "Recorded/ignored hit summary"},
						"400": map[string]any{"description": "Invalid payload"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/revenue": map[string]any{
				"post": map[string]any{
					"summary":  "Record revenue conversion events or Stripe checkout.session.completed webhooks",
					"security": sec,
					"responses": map[string]any{
						"200": map[string]any{"description": "Recorded or deduplicated confirmation"},
						"400": map[string]any{"description": "Invalid amount or payload"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
			"/api/v1/mcp": map[string]any{
				"post": map[string]any{
					"summary":  "Read-only JSON-RPC 2.0 MCP endpoint scoped to the Bearer API key's site",
					"security": sec,
					"requestBody": map[string]any{
						"required": true,
						"content": map[string]any{
							"application/json": map[string]any{
								"schema": map[string]any{
									"type":     "object",
									"required": []string{"jsonrpc", "method"},
									"properties": map[string]any{
										"jsonrpc": map[string]any{"type": "string", "const": "2.0"},
										"id":      map[string]any{},
										"method":  map[string]any{"type": "string"},
										"params":  map[string]any{"type": "object"},
									},
								},
							},
						},
					},
					"responses": map[string]any{
						"200": map[string]any{"description": "JSON-RPC 2.0 response"},
						"202": map[string]any{"description": "JSON-RPC 2.0 notification accepted"},
						"401": map[string]any{"description": "Missing, invalid or deleted API key"},
						"429": map[string]any{"description": "Rate limit exceeded"},
					},
				},
			},
		},
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]string{"type": "http", "scheme": "bearer"},
			},
		},
	})
}

// regions counts the visitors of each province or state with a recorded one. The busiest come first; the map only
// shades so many, and a country filter leaves just that country's.
func (a *App) regions(ctx context.Context, site int64, r Range, q url.Values) ([]RegionRow, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT country_code,region,count(DISTINCT "+visitorSQL+") AS n FROM events_v2 WHERE "+w+" AND name='pageview' AND region<>'' AND country_code<>'' GROUP BY 1,2 ORDER BY n DESC,1,2 LIMIT 1000", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegionRow{}
	for rows.Next() {
		var v RegionRow
		if err := rows.Scan(&v.Country, &v.Name, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// cities counts the visitors of each recorded city, the busiest first. A city is its country and English name, so
// two towns of the same name in different countries stay apart; the Chinese name shown is the latest one recorded.
func (a *App) cities(ctx context.Context, site int64, r Range, q url.Values) ([]CityRow, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT country_code,city,max(city_zh),count(DISTINCT "+visitorSQL+") AS n FROM events_v2 WHERE "+w+" AND name='pageview' AND city<>'' AND country_code<>'' GROUP BY 1,2 ORDER BY n DESC,1,2 LIMIT 1000", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CityRow{}
	for rows.Next() {
		var v CityRow
		if err := rows.Scan(&v.Country, &v.Name, &v.Label, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// liveRegions counts the visitors of the last five minutes by country and province, with the report's filters; the
// region is empty for visitors without one.
func (a *App) liveRegions(ctx context.Context, site int64, q url.Values) ([]RegionRow, error) {
	live := Range{From: time.Now().Add(-5 * time.Minute), To: time.Now().Add(time.Second)}
	w, args := where(site, live, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT country_code,region,count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w+" AND country_code<>'' GROUP BY 1,2 ORDER BY 3 DESC LIMIT 1000", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RegionRow{}
	for rows.Next() {
		var v RegionRow
		if err := rows.Scan(&v.Country, &v.Name, &v.Value); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// liveCountries counts the visitors of the last five minutes by country, with the report's filters.
func (a *App) liveCountries(ctx context.Context, site int64, q url.Values) ([]Row, error) {
	live := Range{From: time.Now().Add(-5 * time.Minute), To: time.Now().Add(time.Second)}
	w, args := where(site, live, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT country_code, count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w+" AND country_code<>'' GROUP BY 1 ORDER BY 2 DESC LIMIT 250", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Row{}
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.Name, &r.Value); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (a *App) reportBounds(ctx context.Context, site int64, r Range, q url.Values) ([]time.Time, error) {
	start := r.From
	if r.Period == "all" {
		var earliest sql.NullInt64
		// A backfill committed after the snapshot must not move the chart's first day.
		query := "SELECT min(timestamp) FROM events_v2 WHERE site_id=?"
		args := []any{site}
		if r.maxEventID != nil {
			query += " AND id<=?"
			args = append(args, *r.maxEventID)
		}
		if err := a.rdb.QueryRowContext(ctx, query, args...).Scan(&earliest); err != nil {
			return nil, err
		}
		if !earliest.Valid {
			return nil, nil
		}
		t := time.Unix(earliest.Int64, 0).In(start.Location())
		start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
	}
	bounds, _, err := seriesBounds(start, r.To, q.Get("interval"))
	if err != nil {
		return nil, err
	}
	return bounds, nil
}
