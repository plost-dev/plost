package plost

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPostgresAnalyticsMatchesSQLite(t *testing.T) {
	pg := newPostgresTestApp(t)
	lite := newTestApp(t)
	cutoff := time.Now().Truncate(time.Minute).Add(-time.Minute)
	q := url.Values{"period": {"24h"}, "interval": {"hour"}, "parts": {"channels,aiSources,map,properties,downloads,outbound,entryPages,exitPages,heatmap,pageVisitors"}}
	parts, err := requestedReportParts(q)
	if err != nil {
		t.Fatal(err)
	}
	compare := func(x *testApp) (Summary, map[string]any) {
		t.Helper()
		x.setup(t)
		x.addSite(t, "portability.test")
		site, err := readSite(t.Context(), x.app.db, "portability.test")
		if err != nil {
			t.Fatal(err)
		}
		for i, event := range []struct{ name, path, user, source, props string }{
			{"pageview", "/one", "a", "www.google.co.uk", "{}"},
			{"pageview", "/two", "a", "www.google.co.uk", "{}"},
			{"pageview", "/one", "b", "gemini.google.com", "{}"},
			{"purchase", "/two", "a", "Direct", `{"quantity":2,"member":true,"demo":false,"name":"copy","ignored":[1]}`},
			{"File Download", "/two", "b", "Direct", `{"url":"/public.pdf"}`},
			{"Outbound Link: Click", "/three", "b", "Direct", `{"url":"https://example.test/"}`},
		} {
			_, err = x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,referrer_source,props,country_code,region) VALUES(?,?,?,'portability.test',?,?,?,?,?,'FR','Paris')`, site.ID, cutoff.Add(time.Duration(i-10)*time.Second).Unix(), event.name, event.path, event.user, event.user, event.source, event.props)
			if err != nil {
				t.Fatal(err)
			}
		}
		rng, err := parseRangeAt(q, site.Timezone, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		s, err := x.app.computeSummary(t.Context(), site, rng, q, cutoff)
		if err != nil {
			t.Fatal(err)
		}
		s.ComputedAt = time.Time{}
		result, err := x.app.computeReportParts(t.Context(), site, rng, q, parts, cutoff, nil)
		if err != nil {
			t.Fatal(err)
		}
		var visitors struct{ Rows []RecentVisitor }
		if err = json.Unmarshal(x.call(t, "GET", "/api/sites/portability.test/visitors", nil, 200), &visitors); err != nil || len(visitors.Rows) != 2 {
			t.Fatalf("recent visitors: %v", err)
		}
		for _, path := range []string{"/api/sites", "/api/overview/map", "/api/overview/live", "/api/overview/charts", "/api/sites/portability.test/report?period=24h&ui=1", "/api/sites/portability.test/checks", "/api/sites/portability.test/summary?period=24h&interval=hour"} {
			x.call(t, "GET", path, nil, 200)
		}
		// Exercise both the check-settings UPSERT and boolean argument binding.
		if err = x.app.saveSiteCheck(t.Context(), site, false, "/"); err != nil {
			t.Fatal(err)
		}
		x.event(t, "portability.test", "collected-visitor", "/collected")
		if x.app.cfg.DatabaseEngine == "postgres" {
			for _, body := range []string{
				`{"d":"portability.test","u":"https://portability.test/%00","n":"pageview"}`,
				`{"d":"portability.test","u":"https://portability.test/","n":"click","p":{"item":"demo\u0000test"}}`,
			} {
				req, err := http.NewRequestWithContext(t.Context(), "POST", x.server.URL+"/api/event", strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("User-Agent", "test-browser")
				req.Header.Set("Content-Type", "application/json")
				resp, err := x.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != 400 {
					t.Fatalf("invalid PostgreSQL event accepted: %d", resp.StatusCode)
				}
			}
		}
		return s, result
	}
	one, lp := compare(lite)
	two, pp := compare(pg)
	if !reflect.DeepEqual(one, two) {
		t.Fatalf("summary and trend differ across stores: sqlite=%+v postgres=%+v", one, two)
	}
	if !reflect.DeepEqual(lp, pp) {
		t.Fatalf("report parts differ across stores: sqlite=%+v postgres=%+v", lp, pp)
	}
}
