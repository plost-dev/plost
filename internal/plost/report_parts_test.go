package plost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func decodePartFields(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestReportPartsMatchCompleteFilteredReport(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	now := time.Now().Unix()
	for i, event := range []struct{ name, country, path, visitor, props string }{
		{"pageview", "US", "/entry", "a", "{}"}, {"pageview", "US", "/exit", "a", "{}"},
		{"pageview", "US", "/entry", "b", "{}"}, {"404", "US", "/missing", "a", "{}"},
		{"File Download", "US", "/", "b", `{"url":"/download"}`}, {"Outbound Link: Click", "US", "/", "a", `{"url":"https://example.org"}`},
		{"pageview", "CN", "/excluded", "c", "{}"},
	} {
		_, err := x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code,region,city,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,props)
		 VALUES(1,?,?,?,?,?,?,?,'chatgpt.com',?,'US-CA','San Jose','Chrome','Linux','desktop','en','1920x1080','Test','chatgpt.com','referral','one',?)`,
			now-600+int64(i), event.name, "example.com", event.path, event.visitor, "s"+event.visitor, event.visitor, event.country, event.props)
		if err != nil {
			t.Fatal(err)
		}
	}

	base := "/api/sites/example.com"
	full := decodePartFields(t, x.call(t, "GET", base+"/report?period=24h&country=US&ui=1", nil, 200))
	names := []string{"map", "countries", "regions", "cities", "live"}
	for name := range reportPartColumns {
		names = append(names, name)
	}
	for name := range detailPartNames {
		names = append(names, name)
	}
	parts := decodePartFields(t, x.call(t, "GET", base+"/parts?period=24h&country=US&parts="+strings.Join(names, ","), nil, 200))
	for _, name := range []string{"sources", "countries", "regions", "cities", "browsers", "os", "devices", "languages", "screens", "live", "liveRegions", "livePoints", "details"} {
		if len(full[name]) == 0 || !bytes.Equal(parts[name], full[name]) {
			t.Errorf("on-demand field %s differs from complete report", name)
		}
	}
	// Hidden fields must not be computed. An unusable event property would fail the JSON
	// properties aggregation, but must not affect the requested list of landing pages.
	if _, err := x.app.db.Exec("UPDATE events_v2 SET props='invalid' WHERE name='File Download'"); err != nil {
		t.Fatal(err)
	}
	onlyEntry := decodePartFields(t, x.call(t, "GET", base+"/parts?period=24h&country=US&parts=entryPages,entryPages", nil, 200))
	details := decodePartFields(t, onlyEntry["details"])
	if len(onlyEntry) != 1 || len(details) != 1 || !bytes.Equal(details["entryPages"], decodePartFields(t, full["details"])["entryPages"]) {
		t.Fatal("single-tab request returned fields other than the expected entry page counts")
	}
}

func TestMapKeepsItsRangeWhileLiveVisitorsRefresh(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	x.addSite(t, "other.test")
	base := "/api/sites/example.com/parts"
	now := time.Now()
	q := fmt.Sprintf("?period=all&country=US&asOf=%d&parts=", now.Add(-time.Hour).Unix())
	for _, ev := range []struct {
		site          int
		user, country string
		minutesAgo    int
	}{
		{1, "historical", "US", 90}, {1, "current", "US", 1}, {1, "second-current", "US", 2},
		{1, "another-country", "CA", 1}, {2, "another-site", "US", 1},
	} {
		if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,country_code) VALUES(?,?,'pageview','example.com','/',?,?,?)", ev.site, now.Add(-time.Duration(ev.minutesAgo)*time.Minute).Unix(), ev.user, ev.user, ev.country); err != nil {
			t.Fatal(err)
		}
	}
	geography := decodePartFields(t, x.call(t, "GET", base+q+"map", nil, 200))
	if len(geography) != 3 || geography["details"] == nil || geography["regions"] == nil || string(geography["countries"]) != `[{"name":"US","value":1}]` {
		t.Fatal("map must only load geographic fields for the summary window")
	}
	live := decodePartFields(t, x.call(t, "GET", base+q+"live", nil, 200))
	if len(live) != 4 || string(live["online"]) != "2" || string(live["live"]) != `[{"name":"US","value":2}]` || live["liveRegions"] == nil || live["livePoints"] == nil {
		t.Fatal("current visitors ignored the site's current five-minute window or geographic filter")
	}
}

func TestCustomSummaryAndDetailsUseSameCutoff(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	loc, err := time.LoadLocation("Asia/Tashkent")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	insertPageview(t, x.app, 1, "before", now.Add(-time.Hour))
	insertPageview(t, x.app, 1, "future", now.Add(time.Hour))
	base := "/api/sites/example.com"
	q := fmt.Sprintf("?period=custom&interval=day&from=%s&to=%s", now.AddDate(0, 0, -1).Format(time.DateOnly), now.AddDate(0, 0, 1).Format(time.DateOnly))
	var summary Summary
	if err := json.Unmarshal(x.call(t, "GET", base+"/summary"+q, nil, 200), &summary); err != nil {
		t.Fatal(err)
	}
	var pv int64
	for _, point := range summary.Series {
		pv += point.Pageviews
	}
	if summary.Overview.Pageviews != 1 || pv != 1 || len(summary.Series) != 3 {
		t.Fatal("custom summary must retain the calendar buckets but count through its cutoff")
	}
	partials := decodePartFields(t, x.call(t, "GET", fmt.Sprintf("%s/parts%s&asOf=%d&parts=pageVisitors", base, q, summary.AsOf), nil, 200))
	if raw := decodePartFields(t, partials["details"])["pageVisitors"]; string(raw) != `[{"name":"/","value":1}]` {
		t.Fatal("custom rankings must use the same cutoff as the headline metrics")
	}
}

func TestReportPartsTimeWindowAndAccess(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	base := "/api/sites/example.com/parts"
	at := time.Now().Add(-2 * time.Hour).Unix()
	for i, path := range []string{"/before", "/after"} {
		if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','example.com',?,?,?)", at-1+int64(i*10), path, path, path); err != nil {
			t.Fatal(err)
		}
	}
	path := fmt.Sprintf("?period=24h&parts=pageVisitors&asOf=%d", at)
	check := func(data []byte) {
		t.Helper()
		fields := decodePartFields(t, data)
		var rows []Row
		if err := json.Unmarshal(decodePartFields(t, fields["details"])["pageVisitors"], &rows); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(rows, []Row{{Name: "/before", Value: 1}}) {
			t.Fatal("parts did not use the summary cutoff")
		}
	}
	check(x.call(t, "GET", base+path, nil, 200))
	heatFields := decodePartFields(t, x.call(t, "GET", fmt.Sprintf("%s?parts=heatmap&asOf=%d", base, at), nil, 200))
	var heat []struct{ Value int }
	if err := json.Unmarshal(decodePartFields(t, heatFields["details"])["heatmap"], &heat); err != nil || len(heat) != 1 || heat[0].Value != 1 {
		t.Fatal("visiting hours included events after the summary cutoff")
	}
	for _, bad := range []string{"", "?parts=unknown", "?parts=sources&parts=map", "?parts=map,bad", "?parts=countries&asOf=NaN", "?parts=sources&asOf=1&asOf=2"} {
		x.call(t, "GET", base+bad, nil, 400)
	}
	var share struct{ Token string }
	if err := json.Unmarshal(x.call(t, "POST", "/api/sites/example.com/shares", map[string]string{"name": "report"}, 200), &share); err != nil {
		t.Fatal(err)
	}
	x.call(t, "POST", "/api/logout", nil, 200)
	x.call(t, "GET", base+path, nil, 401)
	check(x.call(t, "GET", "/api/share/"+share.Token+"/parts"+path, nil, 200))
	if _, err := x.app.db.Exec("UPDATE shared_links SET enabled=0"); err != nil {
		t.Fatal(err)
	}
	x.call(t, "GET", "/api/share/"+share.Token+"/parts"+path, nil, 404)
	if _, err := x.app.db.Exec("UPDATE sites SET public=1"); err != nil {
		t.Fatal(err)
	}
	check(x.call(t, "GET", base+path, nil, 200))
}
