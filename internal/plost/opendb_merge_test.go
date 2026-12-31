package plost

import (
	"context"
	"errors"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestNativeRunsSpillAndCleanup(t *testing.T) {
	a := &App{cfg: Config{DataDir: t.TempDir()}}
	seen := map[string]bool{}
	for _, s := range []string{"", "\x00", "\x01", "\x01\x00", strings.Repeat("\x00", 17), strings.Repeat("0", 32), strings.Repeat("a", 64), strings.Repeat("A", 64)} {
		k := nativeKey(s)
		if seen[k] {
			t.Fatal("distinct imported identities collided")
		}
		seen[k] = true
	}
	for _, distinct := range []bool{false, true} {
		r := a.newNativeRuns(t.Context())
		r.limit = 1024
		for range 8 {
			for _, x := range [][2]string{{"a", "u"}, {"b", "u"}, {"a", "v"}, {"b", "u"}, {"b", "u"}, {"c", "v"}} {
				if err := r.add(x[0], x[1]); err != nil {
					t.Fatal(err)
				}
			}
		}
		got, err := r.rank(distinct, 2)
		if err != nil || len(r.offsets) < 2 {
			t.Fatal(err, len(r.offsets))
		}
		want := []Row{{Name: "b", Value: 24}, {Name: "a", Value: 16}}
		if distinct {
			want = []Row{{Name: "a", Value: 2}, {Name: "b", Value: 1}}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
		r.close()
		if _, err = os.Stat(r.dir); !os.IsNotExist(err) {
			t.Fatal("spill directory survived")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	r := a.newNativeRuns(ctx)
	defer r.close()
	cancel()
	if err := r.add("x", ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	r = a.newNativeRuns(t.Context())
	defer r.close()
	r.disk = 1
	if err := r.add("label", "value"); err != nil {
		t.Fatal(err)
	}
	if err := r.flush(); err == nil {
		t.Fatal("disk cap ignored")
	}
}

func TestNativeMergeReportExactGrouping(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "merge.example")
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2025, 11, 1, 0, 0, 0, 0, loc)
	bounds := []time.Time{start, start.AddDate(0, 0, 1), start.AddDate(0, 0, 2)}
	r := Range{From: start, To: bounds[2], Period: "custom"}
	for _, p := range []struct {
		h                          int
		user, hash, visit, country string
	}{
		{27, "u", "h", "a", "US"}, {1, "x", "h", "a", "US"}, {25, "h", "", "", "US"}, {26, "y", "", "", "CA"}, {2, "u", "H", "A", "CA"},
	} {
		_, err = x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_visitor_id,session_id,country_code) VALUES(1,?,'pageview','merge.example','/',?,?,?,?)", start.Add(time.Duration(p.h)*time.Hour).Unix(), p.user, p.hash, p.visit, p.country)
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err = x.app.nativeFrozenRange(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','merge.example','/','late','late')", start.Unix()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []url.Values{nil, {"country": {"US"}}} {
		for _, b := range [][]time.Time{nil, bounds} {
			o, p, err := x.app.nativeCalendarSummary(t.Context(), 1, r, q, b, 16<<20)
			if err != nil {
				t.Fatal(err)
			}
			got, gp, err := x.app.mergeCalendar(t.Context(), 1, r, q, b)
			if err != nil || o != got || !reflect.DeepEqual(p, gp) || got.Pageviews > 5 {
				t.Fatal(o, got, p, gp, err)
			}
		}
	}
}

func TestNativeMetricMergeAcrossRuns(t *testing.T) {
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("native library required")
	}
	x := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), DatabaseEngine: "opendb", OpenDBLibrary: lib})
	x.setup(t)
	x.addSite(t, "merge.example")
	for i := 0; i < 80; i++ {
		sid := string(rune('a' + i%20))
		if i == 79 {
			sid = "single"
		}
		if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(1,?,'pageview','merge.example','/',?,?,?)", i+10, sid, sid, string(rune('a'+i%7))); err != nil {
			t.Fatal(err)
		}
	}
	got, err := x.app.nativeWindowMetrics(t.Context(), 1, Range{From: time.Unix(10, 0), To: time.Unix(90, 0)}, 2048)
	want := windowMetrics{Pageviews: 80, Visitors: 7, Visits: 21, Bounces: 1}
	if err != nil || got != want {
		t.Fatalf("merged metrics %v, want %v, err %v", got, want, err)
	}
}
