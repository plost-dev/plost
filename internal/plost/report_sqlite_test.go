package plost

import (
	"context"
	"math"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The reference executes the previous, engine-neutral SQL on the same new
// SQLite database. It never opens PostgreSQL or an existing instance.
func TestSQLiteReportOptimizationPreservesMetrics(t *testing.T) {
	db, err := openDB(filepath.Join(t.TempDir(), "synthetic.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("INSERT INTO sites(id,domain,name,created_at) VALUES(1,'synthetic.test','Synthetic',0)"); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC)
	fixtures := []struct {
		at                                          int
		name, visitor, browser, visit, path, source string
	}{
		{0, "pageview", "a", "legacy-a", "v1", "/one", "Direct"},
		{3600, "pageview", "b", "legacy-b", "v1", "/two", "google.com"}, // distinct visitor within one imported visit
		{7200, "pageview", "", "browser-c", "v2", "/one", "Direct"},     // fallback identity
		{7200, "pageview", "", "browser-c", "v2", "/tie", "Direct"},
		{9000, "purchase", "a", "legacy-a", "custom-only", "/one", "Direct"},
		{86400, "pageview", "a", "legacy-a", "v3", "/two", "Direct"},
		{90000, "pageview", "a", "legacy-a", "v3", "/one", "Direct"},
		{172800, "pageview", "z", "late", "v4", "/late", "Direct"},
	}
	for _, e := range fixtures {
		_, err = db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code) VALUES(1,?,?,'synthetic.test',?,?,?,?,?,'US')", base.Unix()+int64(e.at), e.name, e.path, e.browser, e.visit, e.visitor, e.source)
		if err != nil {
			t.Fatal(err)
		}
	}
	optimized := &App{cfg: Config{DatabaseEngine: "sqlite"}, db: db, rdb: db}
	previous := &App{cfg: Config{DatabaseEngine: "postgres"}, db: db, rdb: db}
	watermark := int64(6)
	for _, zone := range []string{"Etc/UTC", "America/New_York", "Asia/Kathmandu"} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		for _, interval := range []string{"hour", "day", "week", "month"} {
			for _, filter := range []url.Values{{}, {"page": {"/one"}}, {"source": {"Direct"}}, {"country": {"ZZ"}}} {
				for _, snapshot := range []bool{false, true} {
					rng := Range{From: base.In(loc), To: base.Add(4 * 24 * time.Hour).In(loc), Period: "custom"}
					if snapshot {
						rng.maxEventID = &watermark
						rng.eventCutoff = base.Add(25 * time.Hour).Unix()
					}
					q := url.Values{"interval": {interval}}
					for k, v := range filter {
						q[k] = v
					}
					a, err := optimized.rangeOverview(context.Background(), 1, rng, q)
					if err != nil {
						t.Fatal(err)
					}
					b, err := previous.rangeOverview(context.Background(), 1, rng, q)
					if err != nil {
						t.Fatal(err)
					}
					if a.Visitors != b.Visitors || a.Visits != b.Visits || a.Pageviews != b.Pageviews || math.Abs(a.BounceRate-b.BounceRate) > 1e-9 || math.Abs(a.Duration-b.Duration) > 1e-9 {
						t.Fatalf("overview differs %s/%s/%v/snapshot=%v: %+v != %+v", zone, interval, filter, snapshot, a, b)
					}
					x, err := optimized.series(context.Background(), 1, rng, q)
					if err != nil {
						t.Fatal(err)
					}
					y, err := previous.series(context.Background(), 1, rng, q)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(x, y) {
						t.Fatalf("series differs %s/%s/%v/snapshot=%v", zone, interval, filter, snapshot)
					}
				}
			}
		}
	}
	// Empty windows and minute buckets are separate from the longer calendar cases.
	for _, r := range []Range{{From: base.Add(-time.Hour), To: base.Add(-time.Minute), Period: "custom"}, {From: base, To: base.Add(30 * time.Minute), Period: "custom"}} {
		q := url.Values{"interval": {"minute"}}
		a, err := optimized.rangeOverview(context.Background(), 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		b, err := previous.rangeOverview(context.Background(), 1, r, q)
		if err != nil || a != b {
			t.Fatalf("empty/minute overview differs: %v %+v %+v", err, a, b)
		}
		x, err := optimized.series(context.Background(), 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		y, err := previous.series(context.Background(), 1, r, q)
		if err != nil || !reflect.DeepEqual(x, y) {
			t.Fatal("empty/minute series differs", err)
		}
	}
}
