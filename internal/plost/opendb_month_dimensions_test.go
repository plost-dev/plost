package plost

import (
	"maps"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestMonthIndexFilteredSummaryAndRankingsMatchNativeSQL(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "filtered.test")
	a, ctx := x.app, t.Context()
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -10)
	type fields struct{ source, path, title, host, browser, os, device, language, screen, country, region string }
	first := fields{"Search", "/a", "Title", "www.test", "Chrome", "Linux", "Desktop", "en", "wide", "US", "East"}
	second := fields{"", "/a", "Other", "www.test", "Chrome", "Linux", "Desktop", "en", "small", "CN", "East"}
	third := fields{"Search", "/b", "", "other.test", "Other", "Android", "Mobile", "zh", "small", "CN", "East"}
	insert := func(offset int64, f fields, user, session string) {
		t.Helper()
		_, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,referrer_source,pathname,title,hostname,browser,os,device,language,screen,country_code,region,user_id,session_id) VALUES(1,?,'pageview',?,?,?,?,?,?,?,?,?,?,?,?,?)", start.Unix()+offset, f.source, f.path, f.title, f.host, f.browser, f.os, f.device, f.language, f.screen, f.country, f.region, user, session)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(86400, first, "a", "cross")
	insert(3600, second, "a", "cross")
	insert(10800, third, "b", "single")
	insert(86401, first, "a", "again")
	insert(99, fields{}, "empty", "empty")
	r, err := a.nativeFrozenRange(ctx, Range{From: start, To: start.AddDate(0, 0, 5)})
	if err != nil {
		t.Fatal(err)
	}
	m := &a.monthIndex
	m.mu.Lock()
	v, err := a.extendMonthIndex(ctx, nil, start.Unix(), *r.maxEventID)
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	bounds, _, err := seriesBounds(r.From, r.To, "day")
	if err != nil {
		t.Fatal(err)
	}
	cases := []url.Values{{}, {"country": {"CN"}, "region": {"East"}, "browser": {"Chrome"}}, {"page": {"/a"}, "source": {""}}, {"page": {""}}, {"screen": {"not-present"}}}
	for k, val := range map[string]string{"browser": "Other", "os": "Android", "device": "Mobile", "language": "zh", "screen": "small", "hostname": "other.test", "country": "US", "page": "/a", "source": "Search", "region": "East"} {
		cases = append(cases, url.Values{k: {val}})
	}
	for _, q := range cases {
		filters, ok := v.conditions(q)
		if !ok {
			t.Fatal("filter missed", q)
		}
		got, series, err := v.summary(ctx, 1, r, bounds, filters)
		if err != nil {
			t.Fatal(err)
		}
		want, points, err := a.nativeCalendarSummary(ctx, 1, r, q, bounds, 768<<20)
		if err != nil {
			t.Fatal(err)
		}
		if got != want || !reflect.DeepEqual(series, points) {
			t.Fatalf("summary mismatch for %v", q)
		}
	}
	site, err := readSite(ctx, a.db, "filtered.test")
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]bool{"eventCounts": true, "map": true, "regions": true}
	for k := range reportPartColumns {
		selected[k] = true
	}
	for k := range monthDetailColumns {
		selected[k] = true
	}
	for _, q := range []url.Values{{}, {"country": {"CN"}}, {"browser": {"Chrome"}, "page": {"/a"}}} {
		got, err := a.computeReportParts(ctx, site, r, q, maps.Clone(selected), r.To, nil)
		if err != nil {
			t.Fatal(err)
		}
		details, err := a.selectedReportDetails(ctx, site, r, q, selected, r.To, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got["details"], details) {
			t.Fatalf("mixed panel selection mismatch for %v", q)
		}
		for name, column := range reportPartColumns {
			rows, err := a.rows(ctx, 1, r, q, column, false, false)
			if err != nil || !reflect.DeepEqual(rows, got[name]) {
				t.Fatalf("%s ranking mismatch for %v: %v", name, q, err)
			}
		}
		regions, err := a.regions(ctx, 1, r, q)
		if err != nil || !reflect.DeepEqual(regions, got["regions"]) {
			t.Fatal("region ranking mismatch", q, err)
		}
	}
	compact := *v
	compact.extended = false
	if _, ok := compact.conditions(url.Values{"page": {"/a"}}); ok {
		t.Fatal("compact index served missing page dimension")
	}
	if _, ok := compact.conditions(url.Values{"country": {"US"}}); !ok {
		t.Fatal("compact index lost geography")
	}
}
