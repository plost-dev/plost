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
	x.enablePlugins(t, "events")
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

func TestChannelAttributionUTMDistinctVisitorsAndFilters(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")

	// Mixed-case UTM params and AI shortcut should be ingested, and repeated views by the same visitor deduplicated.
	for i, ev := range []struct{ id, visitor, url, ref string }{
		{"utm-1", "visitor-repeat", "https://example.com/?UTM_Source=kimi&UTM_Medium=CPC&UTM_Campaign=Launch", ""},
		{"utm-2", "visitor-repeat", "https://example.com/pricing?UTM_Source=kimi&UTM_Medium=CPC&UTM_Campaign=Launch", ""},
		{"utm-3", "visitor-paid01", "https://example.com/?utm_source=google&utm_medium=cpc&utm_campaign=Brand", "https://www.google.com/"},
		{"utm-4", "visitor-email1", "https://example.com/?utm_source=digest&utm_medium=newsletter&utm_campaign=Weekly", ""},
		{"utm-5", "visitor-social", "https://example.com/?utm_source=x&utm_medium=paid_social&utm_campaign=Launch", "https://x.com/"},
		{"utm-6", "visitor-direct", "https://example.com/", ""},
	} {
		status := sendTracker(t, x, map[string]any{
			"type": "event",
			"payload": map[string]any{
				"website":  "example.com",
				"hostname": "example.com",
				"url":      ev.url,
				"referrer": ev.ref,
				"v":        ev.visitor,
				"i":        fmt.Sprintf("%s-%d", ev.id, i),
			},
		}, testChrome)
		if status != 202 {
			t.Fatalf("sendTracker %s: got %d", ev.id, status)
		}
	}

	// Verify 24h channels, aiSources, and deduplicated UTM visitor metrics.
	base := "/api/sites/example.com"
	parts := decodePartFields(t, x.call(t, "GET", base+"/parts?period=24h&parts=channels,aiSources,utm,utmMediums,campaigns", nil, 200))
	details := decodePartFields(t, parts["details"])
	asMap := func(raw json.RawMessage) map[string]int64 {
		t.Helper()
		var rows []Row
		if err := json.Unmarshal(raw, &rows); err != nil {
			t.Fatal(err)
		}
		m := make(map[string]int64, len(rows))
		for _, r := range rows {
			m[r.Name] = r.Value
		}
		return m
	}

	ch := asMap(details["channels"])
	if ch["ai"] != 1 || ch["paid_search"] != 1 || ch["email"] != 1 || ch["paid_social"] != 1 || ch["direct"] != 1 {
		t.Fatalf("unexpected channels breakdown: %+v", ch)
	}
	ai := asMap(details["aiSources"])
	if ai["kimi.com"] != 1 || len(ai) != 1 {
		t.Fatalf("unexpected aiSources: %+v", ai)
	}
	utmSrc := asMap(details["utm"])
	if utmSrc["kimi"] != 1 {
		t.Fatalf("expected deduplicated visitor count 1 for kimi, got %+v", utmSrc)
	}
	campaigns := asMap(details["campaigns"])
	if campaigns["Launch"] != 2 || campaigns["Brand"] != 1 || campaigns["Weekly"] != 1 {
		t.Fatalf("expected deduplicated campaign visitors (Launch=2, Brand=1, Weekly=1), got %+v", campaigns)
	}

	// Verify channel and UTM filters on /summary and /parts (24h).
	var paidSummary Summary
	if err := json.Unmarshal(x.call(t, "GET", base+"/summary?period=24h&interval=hour&channel=paid_search", nil, 200), &paidSummary); err != nil {
		t.Fatal(err)
	}
	if paidSummary.Overview.Visitors != 1 || paidSummary.Overview.Pageviews != 1 {
		t.Fatalf("channel=paid_search summary mismatch: %+v", paidSummary.Overview)
	}

	var campSummary Summary
	if err := json.Unmarshal(x.call(t, "GET", base+"/summary?period=24h&interval=hour&utm_campaign=Launch", nil, 200), &campSummary); err != nil {
		t.Fatal(err)
	}
	if campSummary.Overview.Visitors != 2 || campSummary.Overview.Pageviews != 3 {
		t.Fatalf("utm_campaign=Launch summary mismatch: %+v", campSummary.Overview)
	}

	// Verify multi-day monthIndex falls back accurately for channel and UTM filters.
	rng, err := x.app.frozenRange(t.Context(), Range{From: time.Now().AddDate(0, 0, -6), To: time.Now().Add(time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	x.app.monthIndex.mu.Lock()
	_, err = x.app.extendMonthIndex(t.Context(), nil, time.Now().AddDate(0, 0, -7).Unix(), *rng.maxEventID)
	x.app.monthIndex.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	var multiEmail Summary
	if err := json.Unmarshal(x.call(t, "GET", base+"/summary?period=7d&interval=day&channel=email", nil, 200), &multiEmail); err != nil {
		t.Fatal(err)
	}
	if multiEmail.Overview.Visitors != 1 {
		t.Fatalf("7d channel=email with monthIndex mismatch: %+v", multiEmail.Overview)
	}

	var multiMed Summary
	if err := json.Unmarshal(x.call(t, "GET", base+"/summary?period=7d&interval=day&utm_medium=CPC", nil, 200), &multiMed); err != nil {
		t.Fatal(err)
	}
	if multiMed.Overview.Visitors != 1 || multiMed.Overview.Pageviews != 2 {
		t.Fatalf("7d utm_medium=CPC with monthIndex mismatch: %+v", multiMed.Overview)
	}
}
