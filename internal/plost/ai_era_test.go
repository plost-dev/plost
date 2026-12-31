package plost

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

type roundTripFn func(*http.Request) (*http.Response, error)

func (f roundTripFn) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makeTestAPIKey(t *testing.T, x *testApp, domain string) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	b := x.call(t, "POST", "/api/api-keys", map[string]string{"domain": domain, "name": "test"}, 200)
	if err := json.Unmarshal(b, &created); err != nil || created.Key == "" {
		t.Fatalf("failed creating API key: %s", string(b))
	}
	return created.Key
}

func makeShareSlug(t *testing.T, x *testApp, domain string) string {
	t.Helper()
	x.call(t, "PUT", "/api/sites/"+domain+"/share", map[string]any{"enabled": true}, 200)
	var settings struct {
		Shares []struct {
			Slug string `json:"slug"`
		} `json:"shares"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/"+domain+"/settings", nil, 200), &settings); err != nil || len(settings.Shares) == 0 {
		t.Fatalf("missing share slug for %s", domain)
	}
	return settings.Shares[0].Slug
}

func TestAIBotClassificationAndPushAPI(t *testing.T) {
	// 1. Classifier covers training / search / user categories cleanly in specific-to-generic order.
	cases := []struct {
		ua, wantName, wantCat string
	}{
		{"Mozilla/5.0 AppleWebKit/537.36 (compatible; GPTBot/1.2; +https://openai.com/gptbot)", "GPTBot", "training"},
		{"Mozilla/5.0 AppleWebKit/537.36 (compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)", "OAI-SearchBot", "search"},
		{"Mozilla/5.0 AppleWebKit/537.36 (compatible; ChatGPT-User/1.0; +https://openai.com/bot)", "ChatGPT-User", "user"},
		{"ClaudeBot/1.0 (+https://anthropic.com)", "ClaudeBot", "training"},
		{"Claude-User/1.0 (+https://anthropic.com)", "Claude-User", "user"},
		{"PerplexityBot/1.0", "PerplexityBot", "search"},
		{"Perplexity-User/1.0", "Perplexity-User", "user"},
		{"Google-Extended", "Google-Extended", "training"},
	}
	for _, tc := range cases {
		info, ok := eventingest.ClassifyAIBot(tc.ua)
		if !ok || info.Name != tc.wantName || info.Category != tc.wantCat {
			t.Fatalf("ClassifyAIBot(%q) = (%+v, %v), want (%s, %s)", tc.ua, info, ok, tc.wantName, tc.wantCat)
		}
		if !isBot(tc.ua) {
			t.Fatalf("expected isBot(%q) == true so AI crawlers never pollute human traffic", tc.ua)
		}
	}
	if ver := eventingest.VerifyAIBotIP("GPTBot", "23.98.142.180"); ver != "verified" {
		t.Fatalf("expected OpenAI prefix to verify, got %q", ver)
	}
	if ver := eventingest.VerifyAIBotIP("GPTBot", "1.1.1.1"); ver != "spoof_suspected" {
		t.Fatalf("expected non-OpenAI public IP to flag spoof_suspected, got %q", ver)
	}

	// 2. Live collection captures AI bots without inserting into events_v2 + /api/v1/bot-hit batch push works.
	x := newTestApp(t)
	x.enablePlugins(t, "bots")
	x.setup(t)
	x.addSite(t, "bots.example")
	slug := makeShareSlug(t, x, "bots.example")
	key := makeTestAPIKey(t, x, "bots.example")

	payload, _ := json.Marshal(map[string]any{"d": "bots.example", "u": "https://bots.example/docs/intro", "n": "pageview"})
	req, _ := http.NewRequest("POST", x.server.URL+"/api/event", bytes.NewReader(payload))
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)")
	req.Header.Set("Origin", "https://bots.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("expected 202 from /api/event bot collect, got %d", resp.StatusCode)
	}

	var humanCount int
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&humanCount)
	if humanCount != 0 {
		t.Fatalf("expected 0 rows in events_v2 after AI bot hit, got %d", humanCount)
	}

	now := time.Now().Unix()
	batchBody, _ := json.Marshal(map[string]any{
		"hits": []map[string]any{
			{"ua": "GPTBot/1.2", "path": "/pricing", "status": 200, "ip": "23.98.142.180", "at": now - 120},
			{"ua": "Claude-User/1.0", "path": "/docs/api", "status": 200, "ip": "160.79.104.10", "at": now - 60},
			{"ua": "Mozilla/5.0 Chrome/130.0.0.0", "path": "/ignored", "status": 200},
		},
	})
	breq, _ := http.NewRequest("POST", x.server.URL+"/api/v1/bot-hit", bytes.NewReader(batchBody))
	breq.Header.Set("Authorization", "Bearer "+key)
	breq.Header.Set("Content-Type", "application/json")
	bresp, err := http.DefaultClient.Do(breq)
	if err != nil {
		t.Fatal(err)
	}
	defer bresp.Body.Close()
	if bresp.StatusCode != 200 {
		t.Fatalf("expected 200 from /api/v1/bot-hit, got %d", bresp.StatusCode)
	}
	var pushRes struct {
		OK       bool `json:"ok"`
		Recorded int  `json:"recorded"`
		Ignored  int  `json:"ignored"`
	}
	_ = json.NewDecoder(bresp.Body).Decode(&pushRes)
	if !pushRes.OK || pushRes.Recorded != 2 || pushRes.Ignored != 1 {
		t.Fatalf("unexpected bot-hit result: %+v", pushRes)
	}

	var rep aiBotReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/bots.example/ai-bots?period=today", nil, 200), &rep)
	if rep.TotalHits != 3 || rep.VerifiedHits != 2 {
		t.Fatalf("unexpected ai-bots totals: total=%d verified=%d spoof=%d", rep.TotalHits, rep.VerifiedHits, rep.SpoofHits)
	}

	// Share endpoint also returns same read-only AI bot report.
	sresp, err := http.Get(x.server.URL + "/api/share/" + slug + "/ai-bots?period=today")
	if err != nil || sresp.StatusCode != 200 {
		t.Fatalf("expected 200 from share ai-bots, err=%v", err)
	}
	sresp.Body.Close()
}

func TestGEOAuditAndScoring(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "User-agent: GPTBot\nDisallow: /\n\nUser-agent: OAI-SearchBot\nAllow: /\n\nUser-agent: PerplexityBot\nAllow: /\nSitemap: https://geo.example/sitemap.xml\n")
		case "/llms.txt":
			w.Header().Set("Content-Type", "text/markdown")
			_, _ = io.WriteString(w, "# Geo Example\n> Clean docs for LLMs\n- [Pricing](https://geo.example/pricing)\n")
		case "/sitemap.xml":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>https://geo.example/</loc></url></urlset>`)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, `<!doctype html><html><head><title>Geo Example</title><meta name="description" content="AI friendly analytics"><link rel="canonical" href="https://geo.example/"><script type="application/ld+json">{"@context":"https://schema.org","@type":["Organization","WebSite"]}</script></head><body><h1>Geo Example</h1></body></html>`)
		}
	}))
	defer srv.Close()
	targetParsed, _ := url.Parse(srv.URL)

	x := newTestApp(t)
	x.enablePlugins(t, "bots")
	x.setup(t)
	x.addSite(t, "geo.example")
	x.app.geoAuditHTTP = &http.Client{
		Timeout: 5 * time.Second,
		Transport: roundTripFn(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = targetParsed.Scheme
			clone.URL.Host = targetParsed.Host
			clone.Host = "geo.example"
			return http.DefaultTransport.RoundTrip(clone)
		}),
	}

	var runRes struct {
		Report geoAuditReport `json:"report"`
	}
	if err := json.Unmarshal(x.call(t, "POST", "/api/sites/geo.example/geo-audit", nil, 200), &runRes); err != nil {
		t.Fatal(err)
	}
	rep := runRes.Report
	if !rep.Robots.Found || !rep.LlmsTxt.Found || !rep.Sitemap.Found || !rep.Homepage.HasH1 || rep.Homepage.Title != "Geo Example" {
		t.Fatalf("unexpected geo-audit signals: %+v", rep)
	}
	if rep.Score != 95 {
		// 15 home + 5 redirects + 5 meta + 10 robots + 20 search allowed + 20 llms + 10 sitemap + 10 schema (no llms-full = 95)
		t.Fatalf("expected score 95, got %d (issues=%+v)", rep.Score, rep.Issues)
	}
	var gptBlocked, searchAllowed bool
	for _, b := range rep.Robots.Bots {
		if b.Name == "GPTBot" && b.Status == "blocked" {
			gptBlocked = true
		}
		if b.Name == "OAI-SearchBot" && b.Status == "allowed" {
			searchAllowed = true
		}
	}
	if !gptBlocked || !searchAllowed {
		t.Fatalf("expected GPTBot blocked and OAI-SearchBot allowed in matrix: %+v", rep.Robots.Bots)
	}

	// Verify persisted report loads on GET.
	var getRes struct {
		Report *geoAuditReport `json:"report"`
	}
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/geo.example/geo-audit", nil, 200), &getRes)
	if getRes.Report == nil || getRes.Report.Score != 95 {
		t.Fatalf("expected persisted GEO score 95, got %+v", getRes.Report)
	}
}

func TestAIInsightsQualityAndLandingPages(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "ai", "product")
	x.setup(t)
	x.addSite(t, "insights.example")

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='insights.example'").Scan(&siteID)
	now := time.Now().Unix()

	rows := []struct {
		at                      int64
		nm, path, src, vis, ses string
	}{
		// AI visitor 1: chatgpt.com -> /docs -> /pricing -> Signup (120s, converted)
		{now - 600, "pageview", "/docs", "chatgpt.com", "ai-v1", "ai-s1"},
		{now - 540, "pageview", "/pricing", "chatgpt.com", "ai-v1", "ai-s1"},
		{now - 480, "Signup", "/pricing", "chatgpt.com", "ai-v1", "ai-s1"},
		// AI visitor 2: perplexity.ai -> /docs (single page bounce, not converted)
		{now - 400, "pageview", "/docs", "perplexity.ai", "ai-v2", "ai-s2"},
		// Organic Search visitor: google.com -> /blog (bounce, not converted)
		{now - 300, "pageview", "/blog", "google.com", "seo-v1", "seo-s1"},
	}
	for _, r := range rows {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,?,'insights.example',?,?,?,?,?)",
			siteID, r.at, r.nm, r.path, r.src, r.vis, r.ses, r.vis,
		); err != nil {
			t.Fatal(err)
		}
	}

	var rep aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/insights.example/ai-insights?period=today", nil, 200), &rep)
	if rep.Summary.TotalVisitors != 3 || rep.Summary.AIVisitors != 2 || rep.Summary.AIConversionRate != 50 {
		t.Fatalf("unexpected AI insights summary: %+v", rep.Summary)
	}
	if len(rep.AILandingPages) == 0 || rep.AILandingPages[0].Path != "/docs" || rep.AILandingPages[0].Visitors != 2 {
		t.Fatalf("unexpected AI landing pages: %+v", rep.AILandingPages)
	}
}

func TestWebVitalsCollectAndP75(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "vitals")
	x.setup(t)
	x.addSite(t, "vitals.example")

	sendVital := func(ua string, body map[string]any) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", x.server.URL+"/api/vital", bytes.NewReader(b))
		req.Header.Set("User-Agent", ua)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://vitals.example")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}

	desktopUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Chrome/130.0.0.0 Safari/537.36"
	mobileUA := "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) Mobile/15E148 Safari/604.1"
	// Bot sample is ignored cleanly.
	if code := sendVital("GPTBot/1.0", map[string]any{"d": "vitals.example", "u": "https://vitals.example/", "lcp": 900}); code != 202 {
		t.Fatalf("expected 202 for bot vital, got %d", code)
	}
	for _, sample := range []struct {
		ua, u string
		w     int
		lcp   float64
		inp   float64
		cls   float64
		ttfb  float64
	}{
		{desktopUA, "https://vitals.example/", 1440, 1200, 80, 0.02, 220},
		{desktopUA, "https://vitals.example/", 1440, 1800, 120, 0.04, 300},
		{mobileUA, "https://vitals.example/pricing", 390, 2200, 180, 0.08, 420},
		{mobileUA, "https://vitals.example/pricing", 390, 3200, 260, 0.12, 610},
	} {
		if code := sendVital(sample.ua, map[string]any{
			"d": "vitals.example", "u": sample.u, "w": sample.w,
			"lcp": sample.lcp, "inp": sample.inp, "cls": sample.cls, "ttfb": sample.ttfb,
		}); code != 202 {
			t.Fatalf("expected 202 for vital sample, got %d", code)
		}
	}

	var evCount int
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&evCount)
	if evCount != 0 {
		t.Fatalf("expected /api/vital never to insert into events_v2, got %d", evCount)
	}

	var rep vitalsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/vitals.example/vitals?period=today", nil, 200), &rep)
	if rep.Samples != 4 || rep.LCP.P75 == nil || *rep.LCP.P75 != 2200 || rep.LCP.Status != "good" {
		t.Fatalf("unexpected vitals report: samples=%d lcp=%+v", rep.Samples, rep.LCP)
	}
	if len(rep.ByDevice) != 2 || len(rep.ByPage) != 2 {
		t.Fatalf("expected 2 devices & 2 pages, got devices=%d pages=%d", len(rep.ByDevice), len(rep.ByPage))
	}
}

func TestRevenueAttributionAndStripeWebhook(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "revenue")
	x.setup(t)
	x.addSite(t, "rev.example")
	key := makeTestAPIKey(t, x, "rev.example")

	// Seed a direct pageview first so RPV uses >0 totalVisitors.
	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='rev.example'").Scan(&siteID)
	now := time.Now().Unix()
	for i := 0; i < 4; i++ {
		_, _ = x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','rev.example','/','chatgpt.com',?,?,?)",
			siteID, now-600+int64(i*10), fmt.Sprintf("rv-%d", i), fmt.Sprintf("rs-%d", i), fmt.Sprintf("rv-%d", i),
		)
	}

	postRev := func(body map[string]any) map[string]any {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest("POST", x.server.URL+"/api/v1/revenue", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("revenue API returned %d: %s", resp.StatusCode, string(raw))
		}
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return out
	}

	// 1. Direct JSON order from ChatGPT referrer.
	r1 := postRev(map[string]any{
		"amount": 49.0, "currency": "USD", "order_id": "ord-1",
		"pathname": "/pricing", "referrer": "https://chatgpt.com/", "visitor": "rv-0",
	})
	if r1["recorded"] != true {
		t.Fatalf("expected recorded=true, got %+v", r1)
	}
	// Duplicate order_id is cleanly deduplicated.
	rDup := postRev(map[string]any{
		"amount": 49.0, "currency": "USD", "order_id": "ord-1", "visitor": "rv-0",
	})
	if rDup["deduped"] != true {
		t.Fatalf("expected deduped=true on retry, got %+v", rDup)
	}
	// 2. Stripe checkout.session.completed payload.
	r2 := postRev(map[string]any{
		"type": "checkout.session.completed",
		"data": map[string]any{
			"object": map[string]any{
				"id":           "cs_test_123",
				"amount_total": 9900,
				"currency":     "usd",
				"metadata": map[string]string{
					"pathname": "/checkout", "referrer": "https://google.com/search?q=plost", "utm_campaign": "launch", "visitor": "rv-1",
				},
			},
		},
	})
	if r2["recorded"] != true {
		t.Fatalf("expected stripe webhook recorded=true, got %+v", r2)
	}

	var rep revenueReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/rev.example/revenue?period=today", nil, 200), &rep)
	if rep.TotalRevenue != 148 || rep.Orders != 2 || rep.AOV != 74 || rep.Currency != "USD" {
		t.Fatalf("unexpected revenue summary: %+v", rep)
	}
	if len(rep.ByChannel) < 2 {
		t.Fatalf("expected channel attribution breakdown, got %+v", rep.ByChannel)
	}
}

func TestAISummaryBuiltinAndLLMAndMCPTools(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "ai", "mcp", "bots", "revenue", "vitals", "product", "seo", "pulse")
	x.setup(t)
	x.addSite(t, "aihub.example")
	key := makeTestAPIKey(t, x, "aihub.example")

	// 1. Built-in rule summary without any LLM configured; explicit mode="llm" returns 400.
	var builtin aiSummaryResult
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/aihub.example/ai-summary", map[string]string{"period": "7d", "locale": "zh-CN"}, 200), &builtin)
	if builtin.Mode != "builtin" || builtin.Summary == "" || len(builtin.Highlights) == 0 {
		t.Fatalf("unexpected builtin ai-summary: %+v", builtin)
	}
	errBody := x.call(t, "POST", "/api/sites/aihub.example/ai-summary", map[string]string{"period": "7d", "locale": "zh-CN", "mode": "llm"}, 400)
	if !strings.Contains(string(errBody), "AI 模型") {
		t.Fatalf("expected AI model configuration hint on 400, got: %s", string(errBody))
	}

	// 2. Configure OpenAI-compatible mock endpoint -> mode="builtin" stays builtin while mode="" / mode="llm" use LLM.
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected LLM path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"Traffic and AI citations are healthy today."}}]}`)
	}))
	defer llmSrv.Close()

	c, _ := decodeNotifications("")
	c.AIEnabled = true
	c.AIBaseURL = llmSrv.URL + "/v1"
	c.AIModel = "gpt-4o-mini"
	c.AIAPIKey = "sk-test"
	rawCfg, _ := json.Marshal(c)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(rawCfg)
	x.app.aiSummaryHTTP = llmSrv.Client()

	var forcedBuiltin aiSummaryResult
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/aihub.example/ai-summary", map[string]string{"period": "7d", "locale": "zh-CN", "mode": "builtin"}, 200), &forcedBuiltin)
	if forcedBuiltin.Mode != "builtin" || forcedBuiltin.Summary == "" {
		t.Fatalf("expected explicit mode=builtin to skip LLM, got: %+v", forcedBuiltin)
	}

	var llm aiSummaryResult
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/aihub.example/ai-summary", map[string]string{"period": "7d", "locale": "en", "mode": "llm"}, 200), &llm)
	if llm.Mode != "llm" || llm.Model != "gpt-4o-mini" || llm.Summary != "Traffic and AI citations are healthy today." {
		t.Fatalf("unexpected LLM ai-summary: %+v", llm)
	}

	// 3. Call all 5 new MCP tools via JSON-RPC 2.0 /api/v1/mcp.
	for _, tool := range []string{"plost_get_ai_insights", "plost_get_ai_bots", "plost_get_geo_audit", "plost_get_web_vitals", "plost_get_revenue"} {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  "tools/call",
			"params":  map[string]any{"name": tool, "arguments": map[string]any{"period": "7d"}},
		})
		req, _ := http.NewRequest("POST", x.server.URL+"/api/v1/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.Contains(string(raw), `"isError":false`) {
			t.Fatalf("MCP tool %s failed (%d): %s", tool, resp.StatusCode, string(raw))
		}
	}
}

func TestAIInsightsAccuracy(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "ai", "product")
	x.setup(t)

	// 1. Live /api/event ingest with utm_source=chatgpt.com and empty Referer.
	x.addSite(t, "ai-live.example")
	payload, _ := json.Marshal(map[string]any{
		"d": "ai-live.example",
		"u": "https://ai-live.example/docs?utm_source=chatgpt.com",
		"v": "live-ai-v1",
		"n": "pageview",
		"w": 1440,
		"s": "1920x1080",
		"l": "zh-CN",
	})
	req, _ := http.NewRequest("POST", x.server.URL+"/api/event", bytes.NewReader(payload))
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36")
	req.Header.Set("Origin", "https://ai-live.example")
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("expected 202 from /api/event, got %d", resp.StatusCode)
	}

	var liveRep aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/ai-live.example/ai-insights?period=today", nil, 200), &liveRep)
	if liveRep.Summary.AIVisitors != 1 || len(liveRep.AISources) != 1 || liveRep.AISources[0].Name != "chatgpt.com" {
		t.Fatalf("expected utm_source=chatgpt.com with empty Referer to classify as chatgpt.com AI source, got %+v", liveRep)
	}

	// 2. Session accuracy: Direct internal hops preserved, File Download excluded, page goals counted, 0-pv excluded.
	x.addSite(t, "ai-sess.example")
	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='ai-sess.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	rows := []struct {
		at                      int64
		nm, path, src, vis, ses string
	}{
		// ChatGPT session: /guides -> Direct /pricing -> Direct /thanks (60s total duration, 3 pageviews)
		{now - 600, "pageview", "/guides", "chatgpt.com", "ai-v1", "ai-s1"},
		{now - 555, "pageview", "/pricing", "Direct", "ai-v1", "ai-s1"},
		{now - 540, "pageview", "/thanks", "Direct", "ai-v1", "ai-s1"},
		// Perplexity bounce + File Download (File Download must NOT count as conversion)
		{now - 400, "pageview", "/guides", "perplexity.ai", "ai-v2", "ai-s2"},
		{now - 390, "File Download", "/spec.pdf", "perplexity.ai", "ai-v2", "ai-s2"},
		// Direct session with Signup custom event
		{now - 300, "pageview", "/", "Direct", "dir-v1", "dir-s1"},
		{now - 260, "Signup", "/", "Direct", "dir-v1", "dir-s1"},
		// Orphan 0-pageview custom event (must be excluded so Totals match Channels)
		{now - 200, "Signup", "/", "Direct", "orphan-v1", "orphan-s1"},
	}
	for _, r := range rows {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,?,'ai-sess.example',?,?,?,?,?)",
			siteID, r.at, r.nm, r.path, r.src, r.vis, r.ses, r.vis,
		); err != nil {
			t.Fatal(err)
		}
	}

	var beforeGoal aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/ai-sess.example/ai-insights?period=today", nil, 200), &beforeGoal)
	if beforeGoal.Summary.TotalVisitors != 3 || beforeGoal.Summary.AIVisitors != 2 ||
		beforeGoal.Summary.AIConversionRate != 0 || beforeGoal.Summary.AIAvgDuration != 30 {
		t.Fatalf("unexpected pre-goal ai insights summary: %+v", beforeGoal.Summary)
	}
	var chVisitors int64
	for _, c := range beforeGoal.Channels {
		chVisitors += c.Visitors
	}
	if chVisitors != beforeGoal.Summary.TotalVisitors {
		t.Fatalf("channel visitors sum (%d) != summary TotalVisitors (%d)", chVisitors, beforeGoal.Summary.TotalVisitors)
	}

	// Add page-visit goal for /thanks -> ChatGPT session should now count as converted.
	x.call(t, "POST", "/api/sites/ai-sess.example/goals", map[string]any{"name": "Thanks Page", "type": "page", "value": "/thanks"}, 200)

	var afterGoal aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/ai-sess.example/ai-insights?period=today", nil, 200), &afterGoal)
	if afterGoal.Summary.AIConversionRate != 50 || afterGoal.Summary.OverallConversionRate != 66.67 {
		t.Fatalf("expected page goal to raise AI conversion to 50%% and overall to 66.67%%, got %+v", afterGoal.Summary)
	}

	var filteredChannel aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/ai-sess.example/ai-insights?period=today&channel=ai", nil, 200), &filteredChannel)
	if filteredChannel.Summary.TotalVisitors != 2 || filteredChannel.Summary.AIVisitors != 2 ||
		filteredChannel.Summary.AIAvgDuration != 30 || len(filteredChannel.Channels) != 1 ||
		filteredChannel.Channels[0].BounceRate != 50 {
		t.Fatalf("unexpected channel=ai insights: %+v", filteredChannel)
	}

	var filteredSource aiInsightsReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/ai-sess.example/ai-insights?period=today&source=chatgpt.com", nil, 200), &filteredSource)
	if filteredSource.Summary.AIVisitors != 1 || filteredSource.Summary.AIConversionRate != 100 ||
		filteredSource.Summary.AIAvgDuration != 60 || len(filteredSource.Channels) != 1 ||
		filteredSource.Channels[0].Pageviews != 3 || filteredSource.Channels[0].BounceRate != 0 {
		t.Fatalf("expected source=chatgpt.com to preserve Direct internal hops: %+v", filteredSource)
	}
}
