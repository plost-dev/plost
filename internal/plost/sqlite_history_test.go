package plost

import (
	"context"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Compare against the original SQLite SQL paths, not two endpoints that
// both use the new reducer. All reads use the same cutoff and event IDs.
func TestSQLiteHistoryMatchesSQL(t *testing.T) {
	x := newConfiguredTestApp(t, Config{DatabaseEngine: "sqlite", DataDir: t.TempDir(), Version: "test"})
	x.setup(t)
	x.addSite(t, "calendar.test")
	site, err := readSite(t.Context(), x.app.db, "calendar.test")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2025, 11, 1, 0, 0, 0, 0, time.UTC)
	now := at.Add(50 * time.Hour)
	var watermark int64
	if o, series, err := x.app.sqliteCalendar(t.Context(), site.ID, Range{Period: "all", From: at, To: now}, nil); err != nil || o != (Overview{}) || len(series) != 0 {
		t.Fatal("empty calendar", err)
	}
	for _, ev := range []struct {
		offset                                                          int
		name, hash, user, session, source, country, region, city, label string
	}{
		{7200, "pageview", "a", "old-a", "cross", "Direct", "US", "CA", "Springfield", "A"},
		{-30, "pageview", "a", "old-a", "cross", "Search", "US", "CA", "Springfield", "B"},
		{7200, "pageview", "", "a", "cross", "Direct", "US", "CA", "Springfield", "Z"},
		{7300, "pageview", "", "b", "cross", "Direct", "CA", "CA", "Springfield", "C"},
		{7400, "pageview", "b", "old-b", "other", "Direct", "CA", "CA", "Springfield", ""},
		{7500, "pageview", "", "", "", "Legacy", "", "CA", "Springfield", "X"},
		{7500, "pageview", "", "", "", "Legacy", "US", "", "", ""},
		{7800, "purchase", "custom", "u", "custom", "Direct", "GB", "LN", "London", ""},
		{30 * 3600, "pageview", "a", "old-a", "late", "Direct", "US", "NY", "New York", ""},
		{31 * 3600, "pageview", "a", "old-a", "late", "Search", "US", "NY", "New York", ""},
		{51 * 3600, "pageview", "future", "u", "future", "Direct", "GB", "LN", "London", ""},
		{-60, "pageview", "backfill", "u", "backfill", "Direct", "GB", "LN", "London", ""},
	} {
		res, err := x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,session_visitor_id,user_id,session_id,referrer_source,country_code,region,city,city_zh,browser,device,screen,language,os)
  VALUES(?,?,?,'calendar.test','/page',?,?,?,?,?,?,?,?,?,'desktop','wide','en','Linux')`, site.ID, at.Unix()+int64(ev.offset), ev.name, ev.hash, ev.user, ev.session, ev.source, ev.country, ev.region, ev.city, ev.label, ev.source)
		if err != nil {
			t.Fatal(err)
		}
		if ev.hash == "future" {
			watermark, err = res.LastInsertId()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	ctx := t.Context()
	for _, zone := range []string{"Etc/UTC", "Asia/Kathmandu", "America/New_York"} {
		for _, raw := range []string{"interval=month", "interval=day&source=Legacy", "interval=hour&country=US", "interval=week&country=ZZ", "interval=day&source=Direct", "interval=day&country=CA", "interval=day&country=", "interval=day&country=US&browser=Direct", "interval=day&channel=direct", "interval=day&page=%2Fpage"} {
			q, _ := url.ParseQuery("period=all&" + raw)
			r, err := parseRangeAt(q, zone, now)
			if err != nil {
				t.Fatal(err)
			}
			r.maxEventID = &watermark
			r = r.asOf(now)
			expected, err := x.app.overview(ctx, site.ID, r, q)
			if err != nil {
				t.Fatal(err)
			}
			trend, err := x.app.series(ctx, site.ID, r, q)
			if err != nil {
				t.Fatal(err)
			}
			summary, err := x.app.computeSummary(ctx, site, r, q, now)
			if err != nil || summary.Overview != expected || !reflect.DeepEqual(summary.Series, trend) {
				t.Fatalf("summary mismatch %s %s: %v; got %+v / %+v; want %+v / %+v", zone, raw, err, summary.Overview, summary.Series, expected, trend)
			}
			if zone != "Etc/UTC" {
				continue
			}
			full, err := x.app.computeReport(ctx, site, r, q)
			if err != nil || full.Overview != expected || !reflect.DeepEqual(full.Series, trend) {
				t.Fatalf("full report mismatch %s: %v", raw, err)
			}
			parts, err := x.app.computeReportParts(ctx, site, r, q, map[string]bool{"regions": true, "cities": true, "countries": true, "sources": true}, now, nil)
			if err != nil {
				t.Fatal(err)
			}
			for key, rows := range map[string][]Row{"sources": full.Sources, "pages": full.Pages, "countries": full.Countries, "browsers": full.Browsers, "os": full.OS, "devices": full.Devices, "languages": full.Languages, "screens": full.Screens, "events": full.Events} {
				column := reportPartColumns[key]
				if key == "pages" {
					column = "pathname"
				} else if key == "events" {
					column = "name"
				}
				want, e := x.app.rows(ctx, site.ID, r, q, column, key == "pages", key == "events")
				if e != nil || !reflect.DeepEqual(rows, want) {
					t.Fatalf("rank mismatch %s %s: %v got %v want %v", raw, key, e, rows, want)
				}
				if part, ok := parts[key]; ok && !reflect.DeepEqual(part, want) {
					t.Fatalf("partial rank mismatch %s %s", raw, key)
				}
			}
			regions, e := x.app.regions(ctx, site.ID, r, q)
			if e != nil || !reflect.DeepEqual(full.Regions, regions) || !reflect.DeepEqual(parts["regions"], regions) {
				t.Fatalf("region mismatch %s: %v", raw, e)
			}
			cities, e := x.app.cities(ctx, site.ID, r, q)
			if e != nil || !reflect.DeepEqual(full.Cities, cities) || !reflect.DeepEqual(parts["cities"], cities) {
				t.Fatalf("city mismatch %s: %v", raw, e)
			}
		}
	}
	// A queued report must respect cancellation without acquiring a connection.
	busy := &App{sqliteCalendarSlot: make(chan struct{}, 1)}
	busy.sqliteCalendarSlot <- struct{}{}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := busy.sqliteCalendar(cancelled, site.ID, Range{Period: "all"}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation lost: %v", err)
	}
}

func TestSQLiteRankBudget(t *testing.T) {
	budget := 220
	d := sqliteRank{key: "pages", values: make(map[sqliteRankKey]sqliteRankValue)}
	d.add(&budget, 1, sqliteRankKey{name: "first"}, "", nil)
	if d.values == nil {
		t.Fatal("unexpected early fallback")
	}
	d.add(&budget, 2, sqliteRankKey{name: "second"}, "", nil)
	if d.values != nil || budget != 220 {
		t.Fatal("partial counts must be discarded and memory budget returned")
	}
}

// Insert an older event once the workers have started. Its timestamp passes
// the date filter, so only the automatically captured ID can exclude it.
func TestSQLiteHistoryFreezesBackfills(t *testing.T) {
	x := newConfiguredTestApp(t, Config{DatabaseEngine: "sqlite", DataDir: t.TempDir(), Version: "test"})
	x.setup(t)
	x.addSite(t, "backfill.test")
	ctx := t.Context()
	site, err := readSite(ctx, x.app.db, "backfill.test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2025, 11, 15, 12, 0, 0, 0, time.UTC)
	insert := func(key string, at time.Time) error {
		_, err := x.app.db.ExecContext(ctx, `INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id)
  VALUES(?,?,'pageview','backfill.test','/page',?,?,?)`, site.ID, at.Unix(), key, key, key)
		return err
	}
	if err := insert("first", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	q := url.Values{"period": {"all"}, "interval": {"month"}}
	rng, err := parseRangeAt(q, site.Timezone, now)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	var writeErr error
	observed := ObserveReportTasks(ctx, func(ev ReportTaskObservation) {
		if ev.Started {
			once.Do(func() { writeErr = insert("late", now.AddDate(0, -2, 0)) })
		}
	})
	summary, err := x.app.computeSummary(observed, site, rng, q, now)
	if err != nil || writeErr != nil {
		t.Fatalf("summary error %v, insert error %v", err, writeErr)
	}
	if summary.Overview.Pageviews != 1 || len(summary.Series) == 0 || summary.Series[len(summary.Series)-1].Pageviews != 1 {
		t.Fatal("backfill leaked into in-flight summary")
	}
	next, err := x.app.computeSummary(ctx, site, rng, q, now)
	if err != nil || next.Overview.Pageviews != 2 || len(next.Series) < 3 || next.Series[0].Pageviews != 1 {
		t.Fatal("next summary did not include the backfill", err)
	}
}

// Exercise both budget exits after matches have already been counted.
// The 65th browser cannot fit in a visitor mask, and the oversized legacy
// identity cannot fit in the compact key pool.
func TestSQLiteFilteredFallback(t *testing.T) {
	x := newConfiguredTestApp(t, Config{DatabaseEngine: "sqlite", DataDir: t.TempDir(), Version: "test"})
	x.setup(t)
	x.addSite(t, "fallback.test")
	ctx := t.Context()
	site, err := readSite(ctx, x.app.db, "fallback.test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 12, 12, 0, 0, 0, time.UTC)
	q := url.Values{"period": {"all"}, "country": {"US"}, "interval": {"day"}}
	r, err := parseRangeAt(q, site.Timezone, now)
	if err != nil {
		t.Fatal(err)
	}
	const insert = `INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,country_code,user_id,session_id,browser)
 SELECT ?,?+i,'pageview','fallback.test','/','US',CASE WHEN i=70 THEN ? ELSE printf('u%d',i%3) END,printf('s%d',i%5),printf('b%d',i%68) FROM seq`
	_, err = x.app.db.Exec(`WITH RECURSIVE seq(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM seq WHERE i<70) `+insert, site.ID, now.Add(-time.Hour).Unix(), strings.Repeat("x", 65536))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int64{70, 71} {
		r.maxEventID = &n
		want, err := x.app.overview(ctx, site.ID, r, q)
		if err != nil {
			t.Fatal(err)
		}
		series, err := x.app.series(ctx, site.ID, r, q)
		if err != nil {
			t.Fatal(err)
		}
		ranks, err := x.app.rows(ctx, site.ID, r, q, "browser", false, false)
		if err != nil {
			t.Fatal(err)
		}
		got, err := x.app.computeReport(ctx, site, r, q)
		if err != nil || got.Overview != want || !reflect.DeepEqual(got.Series, series) || !reflect.DeepEqual(got.Browsers, ranks) {
			t.Fatalf("inexact fallback at %d: %v, got %+v want %+v", n, err, got.Overview, want)
		}
	}
}

func TestSQLiteCountryIndexMigration(t *testing.T) {
	db, err := openDB(t.TempDir() + "/new.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkMode := func() {
		t.Helper()
		var mode int
		if err := db.QueryRow("PRAGMA temp_store").Scan(&mode); err != nil || mode != 2 {
			t.Fatalf("temp_store after migration: %d (%v)", mode, err)
		}
	}
	if err := ensureSQLiteCountryIndex(db); err == nil {
		t.Fatal("missing events table should fail")
	}
	checkMode()
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sites(id,domain,name,created_at) VALUES(1,'index.test','Index',0);
 INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,country_code) VALUES(1,10,'pageview','index.test','/','u','s','US')`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := migrate(db); err != nil {
			t.Fatal(err)
		}
		checkMode()
		var n int
		if err := db.QueryRow("SELECT count(*) FROM events_v2 INDEXED BY events_country_time WHERE country_code='US' AND site_id=1").Scan(&n); err != nil || n != 1 {
			t.Fatalf("migrated index: %d (%v)", n, err)
		}
	}
}

// With a 256-slot table, neither population alone fills the 16 KiB
// pool, but the two together exceed it. Calling the reducer directly
// ensures this is the split path rather than the index-ordered fallback.
func TestSQLiteFilteredSplitMatchesSQL(t *testing.T) {
	x := newConfiguredTestApp(t, Config{DatabaseEngine: "sqlite", DataDir: t.TempDir(), Version: "test"})
	x.setup(t)
	x.addSite(t, "split.test")
	ctx := t.Context()
	site, err := readSite(ctx, x.app.db, "split.test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 12, 12, 0, 0, 0, time.UTC)
	q := url.Values{"period": {"all"}, "browser": {"Edge"}, "interval": {"day"}}
	r, err := parseRangeAt(q, site.Timezone, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = x.app.db.Exec(`WITH RECURSIVE seq(i) AS (VALUES(0) UNION ALL SELECT i+1 FROM seq WHERE i<199)
 INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,browser)
 SELECT ?,?-i*600,'pageview','split.test','/',printf('visitor-%080d',i%100),printf('session-%080d',i%100),'Edge' FROM seq`, site.ID, now.Unix())
	if err != nil {
		t.Fatal(err)
	}
	r, err = x.app.frozenRange(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	want, err := x.app.overview(ctx, site.ID, r, q)
	if err != nil {
		t.Fatal(err)
	}
	series, err := x.app.series(ctx, site.ID, r, q)
	if err != nil {
		t.Fatal(err)
	}
	pts := make([]Point, len(series))
	for i, p := range series {
		pts[i].At = p.At
	}
	w, args := where(site.ID, r, q)
	got, err := x.app.sqliteFilteredCalendar(ctx, q, w+" AND name='pageview'", args, pts, *r.maxEventID)
	if err != nil || got != want || !reflect.DeepEqual(pts, series) {
		t.Fatalf("split counts: %v got %+v want %+v", err, got, want)
	}
}
