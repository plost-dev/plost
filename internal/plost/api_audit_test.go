package plost

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestAPIAuditV1StatsTopPagesBadgeMCPAndOpenAPI(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "mcp", "ai", "product", "bots", "vitals", "seo", "revenue", "pulse")
	x.setup(t)
	x.addSite(t, "api.example")
	x.addSite(t, "empty.example")
	x.addSite(t, "other.example")

	siteID := x.siteID(t, "api.example")
	loc, _ := time.LoadLocation("Asia/Tashkent")
	now := time.Now().In(loc)
	todayAt := now.Add(-2 * time.Minute).Unix()
	yestNoon := time.Date(now.Year(), now.Month(), now.Day()-1, 12, 0, 0, 0, loc)
	yesterdayAt := yestNoon.Unix()

	for _, ev := range []struct {
		at                                            int64
		name, host, path, visitor, session, source    string
		country, region, city, cityZh, browser, os    string
		device, lang, screen, title, uSrc, uMed, uCmp string
	}{
		{todayAt, "pageview", "api.example", "/ai-guide", "v-ai-1111", "s-ai-1", "chatgpt.com", "US", "US-CA", "San Jose", "圣何塞", "Chrome", "macOS", "Desktop", "en-US", "1440x900", "AI Guide", "chatgpt", "referral", "AI-Push"},
		{todayAt, "pageview", "sub.api.example", "/pricing", "v-paid-11", "s-paid-1", "google.com", "DE", "DE-BE", "Berlin", "柏林", "Firefox", "Linux", "Desktop", "de-DE", "1920x1080", "Pricing Page", "google", "cpc", "Spring-Sale"},
		{todayAt, "Signup", "api.example", "/ai-guide", "v-ai-1111", "s-ai-1", "chatgpt.com", "US", "US-CA", "San Jose", "圣何塞", "Chrome", "macOS", "Desktop", "en-US", "1440x900", "AI Guide", "chatgpt", "referral", "AI-Push"},
		{yesterdayAt, "pageview", "api.example", "/old-post", "v-yest-11", "s-yest-1", "Direct", "JP", "JP-13", "Tokyo", "东京", "Safari", "macOS", "Desktop", "ja-JP", "2560x1440", "Old Post", "", "", ""},
	} {
		if _, err := x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,props)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			siteID, ev.at, ev.name, ev.host, ev.path, ev.visitor, ev.session, ev.visitor, ev.source,
			ev.country, ev.region, ev.city, ev.cityZh, ev.browser, ev.os, ev.device, ev.lang, ev.screen, ev.title, ev.uSrc, ev.uMed, ev.uCmp, "{}"); err != nil {
			t.Fatal(err)
		}
	}

	key := createTestAPIKey(t, x, "api.example", "audit-key")
	emptyKey := createTestAPIKey(t, x, "empty.example", "empty-key")

	// Empty Bearer token must immediately return 401; cross-site domain returns 403.
	if code, _, _ := doBearer(t, "GET", x.server.URL+"/api/v1/stats", "", nil, ""); code != 401 {
		t.Fatalf("expected 401 on missing bearer, got %d", code)
	}
	reqEmptyBearer, _ := http.NewRequest("GET", x.server.URL+"/api/v1/stats", nil)
	reqEmptyBearer.Header.Set("Authorization", "Bearer ")
	respEmptyBearer := mustDo(t, x.client, reqEmptyBearer)
	respEmptyBearer.Body.Close()
	if respEmptyBearer.StatusCode != 401 {
		t.Fatalf("expected 401 on empty bearer token, got %d", respEmptyBearer.StatusCode)
	}
	if code, _, _ := doBearer(t, "GET", x.server.URL+"/api/v1/stats?domain=other.example", key, nil, ""); code != 403 {
		t.Fatalf("expected 403 on cross-site /api/v1/stats, got %d", code)
	}

	// /api/v1/stats accuracy across live, today, yesterday, summary.
	var liveStats struct {
		Period string         `json:"period"`
		Data   map[string]int `json:"data"`
	}
	code, _, body := doBearer(t, "GET", x.server.URL+"/api/v1/stats?period=live", key, nil, "")
	if code != 200 || json.Unmarshal(body, &liveStats) != nil || liveStats.Data["online"] != 2 {
		t.Fatalf("stats live mismatch (%d): %s", code, string(body))
	}

	var singleDay struct {
		Visitors  int64 `json:"visitors"`
		Pageviews int64 `json:"pageviews"`
	}
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/stats?period=today", key, nil, "")
	var todayWrap struct {
		Data json.RawMessage `json:"data"`
	}
	if code != 200 || json.Unmarshal(body, &todayWrap) != nil || json.Unmarshal(todayWrap.Data, &singleDay) != nil || singleDay.Visitors != 2 || singleDay.Pageviews != 2 {
		t.Fatalf("stats today mismatch (%d): %s", code, string(body))
	}
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/stats?period=yesterday", key, nil, "")
	if code != 200 || json.Unmarshal(body, &todayWrap) != nil || json.Unmarshal(todayWrap.Data, &singleDay) != nil || singleDay.Visitors != 1 || singleDay.Pageviews != 1 {
		t.Fatalf("stats yesterday mismatch (%d): %s", code, string(body))
	}
	var summaryResp struct {
		Data struct {
			Online    int64                     `json:"online"`
			Today     struct{ Pageviews int64 } `json:"today"`
			Yesterday struct{ Pageviews int64 } `json:"yesterday"`
		} `json:"data"`
	}
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/stats?period=summary", key, nil, "")
	if code != 200 || json.Unmarshal(body, &summaryResp) != nil || summaryResp.Data.Online != 2 || summaryResp.Data.Today.Pageviews != 2 || summaryResp.Data.Yesterday.Pageviews != 1 {
		t.Fatalf("stats summary mismatch (%d): %s", code, string(body))
	}

	// /api/v1/pages?path= empty parameter returns 400, empty site returns [] JSON array.
	if code, _, _ := doBearer(t, "GET", x.server.URL+"/api/v1/pages?path=", key, nil, ""); code != 400 {
		t.Fatalf("expected 400 on empty path query, got %d", code)
	}
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/pages?period=30d", emptyKey, nil, "")
	if code != 200 || !bytes.Contains(body, []byte(`"rows":[]`)) {
		t.Fatalf("expected non-null rows:[] on empty site pages (%d): %s", code, string(body))
	}

	// /api/v1/badge.svg includes Vary: Authorization.
	code, hdr, _ := doBearer(t, "GET", x.server.URL+"/api/v1/badge.svg?metric=visitors&period=today", key, nil, "")
	if code != 200 || !strings.Contains(hdr.Get("Vary"), "Authorization") {
		t.Fatalf("expected 200 + Vary: Authorization on badge, got %d vary=%q", code, hdr.Get("Vary"))
	}

	// /api/v1/top covers all new dimensions, empty-site non-null rows:[], filters, and unknown param 400.
	if code, _, _ := doBearer(t, "GET", x.server.URL+"/api/v1/top?dimension=pages&bogus=1", key, nil, ""); code != 400 {
		t.Fatalf("expected 400 on unknown filter param, got %d", code)
	}
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/top?dimension=channels&period=30d", emptyKey, nil, "")
	if code != 200 || !bytes.Contains(body, []byte(`"rows":[]`)) {
		t.Fatalf("expected non-null rows:[] on empty site top (%d): %s", code, string(body))
	}

	asMap := func(rows []Row) map[string]int64 {
		out := make(map[string]int64, len(rows))
		for _, r := range rows {
			out[r.Name] = r.Value
		}
		return out
	}
	for _, tc := range []struct {
		query string
		want  string
		val   int64
	}{
		{"dimension=channels&period=30d", "ai", 1},
		{"dimension=ai_sources&period=30d", "chatgpt.com", 1},
		{"dimension=utm_source&period=30d", "google", 1},
		{"dimension=utm_medium&period=30d", "cpc", 1},
		{"dimension=utm_campaign&period=30d", "Spring-Sale", 1},
		{"dimension=languages&period=30d", "en-US", 1},
		{"dimension=screens&period=30d", "1440x900", 1},
		{"dimension=hostnames&period=30d", "sub.api.example", 1},
		{"dimension=pages&period=30d&channel=ai", "/ai-guide", 1},
		{"dimension=utm_campaign&period=30d&utm_source=google", "Spring-Sale", 1},
	} {
		code, _, body := doBearer(t, "GET", x.server.URL+"/api/v1/top?"+tc.query, key, nil, "")
		var res struct {
			Rows []Row `json:"rows"`
		}
		if code != 200 || json.Unmarshal(body, &res) != nil {
			t.Fatalf("/api/v1/top?%s failed (%d): %s", tc.query, code, string(body))
		}
		m := asMap(res.Rows)
		if m[tc.want] != tc.val {
			t.Fatalf("/api/v1/top?%s: got %+v, want %q=%d", tc.query, m, tc.want, tc.val)
		}
	}

	// MCP: new plost_get_top dimensions, notifications/cancelled 202, and uptime90d rounding.
	if _, err := x.app.db.Exec("INSERT INTO site_check_settings(site_id,enabled,path) VALUES(?,1,'/') ON CONFLICT(site_id) DO UPDATE SET enabled=1,path='/'", siteID); err != nil {
		t.Fatal(err)
	}
	for i, ok := range []int{1, 1, 0} {
		if _, err := x.app.db.Exec("INSERT INTO site_check_results(site_id,target_url,checked_at,ok,status,duration_ms,error) VALUES(?,?,?,?,200,50,'')",
			siteID, "https://api.example/", now.Add(-time.Duration(i+1)*time.Minute).Unix(), ok); err != nil {
			t.Fatal(err)
		}
	}

	callMCP := func(payload string) (int, map[string]any) {
		t.Helper()
		status, _, body := doBearer(t, "POST", x.server.URL+"/api/v1/mcp", key, []byte(payload), "application/json")
		var doc map[string]any
		if len(body) > 0 && json.Unmarshal(body, &doc) != nil {
			t.Fatalf("invalid JSON-RPC body: %s", string(body))
		}
		return status, doc
	}
	code, _ = callMCP(`{"jsonrpc":"2.0","method":"notifications/cancelled"}`)
	if code != 202 {
		t.Fatalf("expected 202 for notifications/cancelled, got %d", code)
	}
	code, listDoc := callMCP(`{"jsonrpc":"2.0","id":10,"method":"tools/list"}`)
	listRaw, _ := json.Marshal(listDoc["result"])
	for _, dim := range []string{"channels", "ai_sources", "utm_campaign", "hostnames"} {
		if code != 200 || !strings.Contains(string(listRaw), dim) {
			t.Fatalf("MCP tools/list missing dimension %q (%d): %s", dim, code, string(listRaw))
		}
	}
	for _, dim := range []string{"channels", "ai_sources", "utm_campaign"} {
		code, topDoc := callMCP(fmt.Sprintf(`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"plost_get_top","arguments":{"dimension":%q,"period":"30d"}}}`, dim))
		if code != 200 || topDoc["error"] != nil {
			t.Fatalf("MCP plost_get_top(%s) failed (%d): %+v", dim, code, topDoc)
		}
	}
	code, healthDoc := callMCP(`{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"plost_get_health","arguments":{}}}`)
	if code != 200 || healthDoc["error"] != nil {
		t.Fatalf("MCP plost_get_health failed (%d): %+v", code, healthDoc)
	}
	resultMap, _ := healthDoc["result"].(map[string]any)
	contentArr, _ := resultMap["content"].([]any)
	firstText, _ := contentArr[0].(map[string]any)["text"].(string)
	var healthPayload struct {
		Uptime90d *float64 `json:"uptime90d"`
	}
	if json.Unmarshal([]byte(firstText), &healthPayload) != nil || healthPayload.Uptime90d == nil || *healthPayload.Uptime90d != 66.67 {
		t.Fatalf("expected rounded uptime90d=66.67, got %v (%s)", healthPayload.Uptime90d, firstText)
	}

	// OpenAPI 3.1 documents parameters and expanded dimensions.
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/openapi.json", "", nil, "")
	if code != 200 {
		t.Fatalf("openapi returned %d", code)
	}
	var spec struct {
		Info  map[string]string `json:"info"`
		Paths map[string]struct {
			Get *struct {
				Parameters []map[string]any `json:"parameters"`
			} `json:"get"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/v1/stats", "/api/v1/metrics", "/api/v1/pages", "/api/v1/top", "/api/v1/badge.svg"} {
		if spec.Paths[p].Get == nil || len(spec.Paths[p].Get.Parameters) == 0 {
			t.Fatalf("openapi GET %s missing parameter docs", p)
		}
	}
	if !bytes.Contains(body, []byte(`"ai_sources"`)) || !bytes.Contains(body, []byte(`"utm_campaign"`)) {
		t.Fatalf("openapi missing expanded /api/v1/top dimensions: %s", string(body))
	}
}

func TestAPIAuditActivityFiltersCSVExportVisitorsAndOverviewCharts(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "product")
	x.setup(t)
	x.addSite(t, "one.example")
	x.addSite(t, "two.example")

	id1 := x.siteID(t, "one.example")
	id2 := x.siteID(t, "two.example")
	now := time.Now().UTC()
	recentAt := now.Add(-2 * time.Minute).Unix()
	prevAt := now.Add(-26 * time.Hour).Unix()

	for _, ev := range []struct {
		siteID                                        int64
		at                                            int64
		name, host, path, visitor, session, source    string
		country, region, city, cityZh, browser, os    string
		device, lang, screen, title, uSrc, uMed, uCmp string
	}{
		{id1, recentAt, "pageview", "blog.one.example", "/=formula", "vis-one-11", "ses-one-1", "chatgpt.com", "US", "US-CA", "San Jose", "圣何塞", "Chrome", "macOS", "Desktop", "zh-CN", "1440x900", "AI Launch", "chatgpt", "cpc", "Q4-Camp"},
		{id1, recentAt, "pageview", "one.example", "/about", "vis-one-22", "ses-one-2", "Direct", "CN", "CN-GD", "Shenzhen", "深圳", "Safari", "iOS", "Mobile", "en-US", "390x844", "About Us", "", "", ""},
		{id1, recentAt, "Signup", "one.example", "", "vis-one-22", "ses-one-2", "Direct", "CN", "CN-GD", "Shenzhen", "深圳", "Safari", "iOS", "Mobile", "en-US", "390x844", "", "", "", ""},
		{id1, prevAt, "pageview", "one.example", "/yesterday", "vis-one-33", "ses-one-3", "Direct", "CN", "CN-GD", "Shenzhen", "深圳", "Safari", "macOS", "Desktop", "en-US", "1440x900", "Yesterday", "", "", ""},
		{id2, recentAt, "pageview", "two.example", "/home", "vis-two-11", "ses-two-1", "Direct", "JP", "JP-13", "Tokyo", "东京", "Chrome", "Linux", "Desktop", "ja-JP", "1920x1080", "Two Home", "", "", ""},
	} {
		if _, err := x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,props)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			ev.siteID, ev.at, ev.name, ev.host, ev.path, ev.visitor, ev.session, ev.visitor, ev.source,
			ev.country, ev.region, ev.city, ev.cityZh, ev.browser, ev.os, ev.device, ev.lang, ev.screen, ev.title, ev.uSrc, ev.uMed, ev.uCmp, "{}"); err != nil {
			t.Fatal(err)
		}
	}

	// Activity returns geo/UTM/channel fields cleanly.
	var activityRows []struct {
		Name        string `json:"name"`
		Page        string `json:"page"`
		Region      string `json:"region"`
		City        string `json:"city"`
		CityLabel   string `json:"cityLabel"`
		UTMSource   string `json:"utmSource"`
		UTMMedium   string `json:"utmMedium"`
		UTMCampaign string `json:"utmCampaign"`
		Channel     string `json:"channel"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/one.example/activity?period=24h", nil, 200), &activityRows); err != nil {
		t.Fatal(err)
	}
	foundAI := false
	for _, row := range activityRows {
		if row.Page == "/=formula" {
			foundAI = true
			if row.Region != "US-CA" || row.City != "San Jose" || row.CityLabel != "圣何塞" ||
				row.UTMSource != "chatgpt" || row.UTMMedium != "cpc" || row.UTMCampaign != "Q4-Camp" || row.Channel != "ai" {
				t.Fatalf("unexpected enriched activity row: %+v", row)
			}
		}
	}
	if !foundAI {
		t.Fatalf("missing /=formula event in activity response: %+v", activityRows)
	}

	// Dashboard report/summary/parts filters for region, city, language, screen, hostname, title.
	for _, query := range []string{
		"region=US-CA",
		"city=" + url.QueryEscape("San Jose"),
		"language=zh-CN",
		"screen=1440x900",
		"hostname=blog.one.example",
		"title=" + url.QueryEscape("AI Launch"),
	} {
		var sum Summary
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites/one.example/summary?period=24h&interval=hour&"+query, nil, 200), &sum); err != nil {
			t.Fatal(err)
		}
		if sum.Overview.Visitors != 1 || sum.Overview.Pageviews != 1 {
			t.Fatalf("filter %s summary mismatch: %+v", query, sum.Overview)
		}
		var rep Report
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites/one.example/report?period=24h&ui=1&"+query, nil, 200), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Overview.Visitors != 1 || len(rep.Pages) != 1 || rep.Pages[0].Name != "/=formula" {
			t.Fatalf("filter %s report mismatch: overview=%+v pages=%+v", query, rep.Overview, rep.Pages)
		}
	}

	// CSV export includes new sections and neutralizes formula prefixes cleanly.
	csvBody := x.call(t, "GET", "/api/export/one.example?period=24h", nil, 200)
	records, err := csv.NewReader(bytes.NewReader(csvBody)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	seenSections := make(map[string]map[string]string)
	for _, rec := range records[1:] {
		if seenSections[rec[0]] == nil {
			seenSections[rec[0]] = make(map[string]string)
		}
		seenSections[rec[0]][rec[1]] = rec[2]
	}
	for _, want := range []struct{ dim, key, val string }{
		{"channels", "ai", "1"},
		{"ai_sources", "chatgpt.com", "1"},
		{"utm_sources", "chatgpt", "1"},
		{"utm_mediums", "cpc", "1"},
		{"utm_campaigns", "Q4-Camp", "1"},
		{"events", "Signup", "1"},
		{"pages", "'=formula", ""}, // formula injection neutralized only when leading =/+/-/@/\t/\r; "/=formula" starts with '/'
	} {
		if want.val != "" && seenSections[want.dim][want.key] != want.val {
			t.Fatalf("CSV export missing (%s, %s=%s), got %+v", want.dim, want.key, want.val, seenSections[want.dim])
		}
	}

	// Insert a formula-prefixed custom event and re-check escaping on exportCSV.
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'=CMD()',?,?,?,?,'v-formula')",
		id1, recentAt, "one.example", "/about", "v-formula", "s-formula"); err != nil {
		t.Fatal(err)
	}
	csvBody2 := x.call(t, "GET", "/api/export/one.example?period=24h", nil, 200)
	if !bytes.Contains(csvBody2, []byte("events,'=CMD(),1")) {
		t.Fatalf("CSV export did not escape formula prefix: %s", string(csvBody2))
	}

	// Visitors endpoint returns non-null pages slice and accurate totals.
	var visitorsResp struct {
		Rows []struct {
			ID    string   `json:"id"`
			Pages []string `json:"pages"`
		} `json:"rows"`
		Total  int `json:"total"`
		Online int `json:"online"`
	}
	visRaw := x.call(t, "GET", "/api/sites/one.example/visitors", nil, 200)
	if err := json.Unmarshal(visRaw, &visitorsResp); err != nil {
		t.Fatal(err)
	}
	if visitorsResp.Total != 3 || visitorsResp.Online != 3 || len(visitorsResp.Rows) != 3 {
		t.Fatalf("unexpected visitors counts: %+v", visitorsResp)
	}
	for _, row := range visitorsResp.Rows {
		if row.Pages == nil {
			t.Fatalf("visitor %s had nil pages slice in %s", row.ID, string(visRaw))
		}
	}

	// Multi-site /api/overview/charts totals & previous match sum of individual sites.
	var charts OverviewCharts
	if err := json.Unmarshal(x.call(t, "GET", "/api/overview/charts", nil, 200), &charts); err != nil {
		t.Fatal(err)
	}
	if charts.Totals.Visitors != 3 || charts.Totals.Pageviews != 3 || charts.Totals.Online != 4 || charts.Previous.Visitors != 1 || charts.Previous.Pageviews != 1 {
		t.Fatalf("overviewCharts mismatch: %+v", charts)
	}
}
