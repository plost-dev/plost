package plost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func seedEventV2(t *testing.T, x *testApp, siteID int64, domain string, at int64, name, path, title, src, vis, ses string) {
	t.Helper()
	if _, err := x.app.db.Exec(
		"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,title,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,?,?,?,?,?,?,?,?)",
		siteID, at, name, domain, path, title, src, vis, ses, vis,
	); err != nil {
		t.Fatal(err)
	}
}

func TestJourneysAndRetentionAccuracy(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "product")
	x.setup(t)
	x.addSite(t, "journey.example")
	slug := makeShareSlug(t, x, "journey.example")

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='journey.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	// Align Monday 00:00 UTC cleanly across two cohort weeks.
	mondayOffset := (int(now.Weekday()) + 6) % 7
	curMon := time.Date(now.Year(), now.Month(), now.Day()-mondayOffset, 10, 0, 0, 0, time.UTC)
	prevMon := curMon.AddDate(0, 0, -7)

	// Week -1 AI visitor v-ai-ret: visits prevMon, returns 2 days later and in current week; has multi-step journey with consecutive reload.
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix(), "pageview", "/", "Home", "chatgpt.com", "v-ai-ret", "s-ai-1")
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix()+10, "pageview", "/", "Home", "Direct", "v-ai-ret", "s-ai-1")
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix()+30, "pageview", "/pricing", "Pricing", "Direct", "v-ai-ret", "s-ai-1")
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix()+60, "pageview", "/signup", "Sign Up", "Direct", "v-ai-ret", "s-ai-1")
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix()+75, "Signup", "/signup", "Sign Up", "Direct", "v-ai-ret", "s-ai-1")
	seedEventV2(t, x, siteID, "journey.example", prevMon.AddDate(0, 0, 2).Unix(), "pageview", "/docs", "Docs", "Direct", "v-ai-ret", "s-ai-2")
	seedEventV2(t, x, siteID, "journey.example", now.Unix()-1800, "pageview", "/docs", "Docs", "Direct", "v-ai-ret", "s-ai-3")

	// Week -1 Direct visitor v-dir-bounce: single visit in prevMon, never returns.
	seedEventV2(t, x, siteID, "journey.example", prevMon.Unix()+200, "pageview", "/blog", "Blog", "Direct", "v-dir-bounce", "s-dir-1")

	// Current week / recent 2 sessions matching / -> /pricing -> /signup and / -> /docs.
	base := now.Unix() - 3600
	seedEventV2(t, x, siteID, "journey.example", base, "pageview", "/", "Home", "perplexity.ai", "v-ai-2", "s-cur-1")
	seedEventV2(t, x, siteID, "journey.example", base+20, "pageview", "/pricing", "Pricing", "Direct", "v-ai-2", "s-cur-1")
	seedEventV2(t, x, siteID, "journey.example", base+40, "pageview", "/signup", "Sign Up", "Direct", "v-ai-2", "s-cur-1")
	seedEventV2(t, x, siteID, "journey.example", base+100, "pageview", "/", "Home", "Direct", "v-dir-2", "s-cur-2")
	seedEventV2(t, x, siteID, "journey.example", base+130, "pageview", "/docs", "Docs", "Direct", "v-dir-2", "s-cur-2")

	var rep journeysRetentionReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/journey.example/journeys?period=30d", nil, 200), &rep)

	if rep.TotalSessions != 6 || rep.MultiStepSessions != 3 {
		t.Fatalf("unexpected session totals: total=%d multi=%d", rep.TotalSessions, rep.MultiStepSessions)
	}
	if len(rep.TopJourneys) != 2 {
		t.Fatalf("expected 2 distinct multi-step journeys, got %d (%+v)", len(rep.TopJourneys), rep.TopJourneys)
	}
	top := rep.TopJourneys[0]
	wantSteps := []string{"/", "/pricing", "/signup"}
	if len(top.Steps) != len(wantSteps) || top.Steps[0] != "/" || top.Steps[1] != "/pricing" || top.Steps[2] != "/signup" {
		t.Fatalf("unexpected top journey steps (should collapse duplicate /): %+v", top.Steps)
	}
	if top.Sessions != 2 || top.Visitors != 2 || top.Conversions != 1 || top.ConversionRate != 50 {
		t.Fatalf("unexpected top journey metrics: %+v", top)
	}

	if rep.Comparison.AIVisitors < 1 || rep.Comparison.AIReturned != 1 || rep.Comparison.AIReturnRatePct <= 0 {
		t.Fatalf("expected AI 7d return rate > 0, got %+v", rep.Comparison)
	}
	if len(rep.Cohorts) != 6 {
		t.Fatalf("expected 6 retention cohorts, got %d", len(rep.Cohorts))
	}
	prevCohort := rep.Cohorts[4]
	if prevCohort.Size != 2 || len(prevCohort.Rates) != 2 || prevCohort.Rates[0] != 100 || prevCohort.Rates[1] != 50 {
		t.Fatalf("unexpected W-1 cohort (size=2, W0=100%%, W1=50%%): %+v", prevCohort)
	}

	// Read-only share endpoint works identically.
	sresp, err := http.Get(x.server.URL + "/api/share/" + slug + "/journeys?period=30d")
	if err != nil || sresp.StatusCode != 200 {
		t.Fatalf("expected 200 from share journeys, err=%v status=%v", err, sresp)
	}
	sresp.Body.Close()
}

func TestGEOFixAssetsGeneration(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "bots")
	x.setup(t)
	x.addSite(t, "geofix.example")

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='geofix.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	seedEventV2(t, x, siteID, "geofix.example", now-300, "pageview", "/", "Plost Home", "Direct", "v1", "s1")
	seedEventV2(t, x, siteID, "geofix.example", now-200, "pageview", "/pricing", "Pricing Plans", "Direct", "v1", "s1")
	seedEventV2(t, x, siteID, "geofix.example", now-100, "pageview", "/404-not-found", "Not Found", "Direct", "v2", "s2")

	var audit geoAuditReport
	audit.Domain = "geofix.example"
	audit.Score = 45
	audit.Homepage.Title = "Plost Analytics"
	audit.Homepage.Description = "Fast privacy-first web analytics."
	audit.Sitemap.URL = "https://geofix.example/sitemap.xml"
	audit.Issues = []geoAuditIssue{{Code: "missing_llms_txt", Severity: "medium"}}
	rawAudit, _ := json.Marshal(audit)
	if err := x.app.setSetting(context.Background(), siteGEOAuditKey(siteID), string(rawAudit)); err != nil {
		t.Fatal(err)
	}

	var fix geoFixAssets
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/geofix.example/geo-audit/fix", nil, 200), &fix)

	if !strings.Contains(fix.LlmsTxt, "# Plost Analytics") || !strings.Contains(fix.LlmsTxt, "https://geofix.example/pricing") {
		t.Fatalf("unexpected llms.txt output:\n%s", fix.LlmsTxt)
	}
	if strings.Contains(fix.LlmsTxt, "/404-not-found") {
		t.Fatalf("did not expect 404 paths inside generated llms.txt")
	}
	if !strings.HasPrefix(fix.JsonLD, `<script type="application/ld+json">`) || !strings.HasSuffix(fix.JsonLD, `</script>`) {
		t.Fatalf("unexpected JSON-LD wrapper:\n%s", fix.JsonLD)
	}
	innerJSON := strings.TrimSuffix(strings.TrimPrefix(fix.JsonLD, `<script type="application/ld+json">`+"\n"), "\n</script>")
	var parsedSchema map[string]any
	if err := json.Unmarshal([]byte(innerJSON), &parsedSchema); err != nil {
		t.Fatalf("invalid JSON-LD payload (%v):\n%s", err, innerJSON)
	}
	if !strings.Contains(fix.RobotsTxt, "OAI-SearchBot") || !strings.Contains(fix.RobotsTxt, "PerplexityBot") {
		t.Fatalf("expected AI search bots in generated robots.txt:\n%s", fix.RobotsTxt)
	}
	if fix.AgentPrompt == "" {
		t.Fatal("expected non-empty GEO agentPrompt")
	}
}

func TestAnomalyDetectionAndAlerts(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "pulse", "notifications", "ai", "bots", "vitals")
	x.setup(t)
	x.addSite(t, "anom.example")

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='anom.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	nowUnix := now.Unix()

	// Make site > 48h old for background runAnomalyAlerts.
	if _, err := x.app.db.Exec("UPDATE sites SET created_at=? WHERE id=?", nowUnix-10*86400, siteID); err != nil {
		t.Fatal(err)
	}

	// Baseline over prior 7 days: ~28 pageviews/day -> 200 total across [now-8d, now-24h) => ~28.6/day.
	baseStart := nowUnix - 6*86400
	for i := 0; i < 200; i++ {
		seedEventV2(t, x, siteID, "anom.example", baseStart+int64(i*1800), "pageview", "/", "Home", "Direct", fmt.Sprintf("bv-%d", i%40), fmt.Sprintf("bs-%d", i%40))
	}
	// Recent 24h traffic spike (110 PVs vs ~28.6 baseline) + 404 surge (20 hits on /wp-login.php).
	recentBase := nowUnix - 3600
	for i := 0; i < 110; i++ {
		seedEventV2(t, x, siteID, "anom.example", recentBase+int64(i*20), "pageview", "/", "Home", "Direct", fmt.Sprintf("rv-%d", i%50), fmt.Sprintf("rs-%d", i%50))
	}
	for i := 0; i < 20; i++ {
		seedEventV2(t, x, siteID, "anom.example", recentBase+int64(i*30), "404", "/wp-login.php", "", "Direct", fmt.Sprintf("nf-%d", i), fmt.Sprintf("nfs-%d", i))
	}

	// Recent bot surge (45 hits in last hour, 0 baseline).
	hourBucket := (nowUnix / 3600) * 3600
	botSt := aiBotState{
		Buckets: []aiBotBucket{
			{Hour: hourBucket, Bot: "GPTBot", Vendor: "OpenAI", Category: "training", Path: "/", Hits: 45},
		},
	}
	rawBots, _ := json.Marshal(botSt)
	if err := x.app.setSetting(context.Background(), siteAIBotsKey(siteID), string(rawBots)); err != nil {
		t.Fatal(err)
	}

	// LCP vitals regression (baseline ~1200ms vs recent ~3800ms across 12 samples each).
	var vSamples []vitalSample
	for i := 0; i < 12; i++ {
		lcpBase := 1200.0
		vSamples = append(vSamples, vitalSample{At: baseStart + int64(i*3600), Path: "/", Device: "Desktop", LCP: &lcpBase})
		lcpNow := 3800.0
		vSamples = append(vSamples, vitalSample{At: recentBase + int64(i*60), Path: "/", Device: "Mobile", LCP: &lcpNow})
	}
	rawVit, _ := json.Marshal(vSamples)
	if err := x.app.setSetting(context.Background(), siteVitalsKey(siteID), string(rawVit)); err != nil {
		t.Fatal(err)
	}

	var rep siteAnomaliesReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/anom.example/anomalies", nil, 200), &rep)

	gotKinds := map[string]siteAnomaly{}
	for _, a := range rep.Anomalies {
		gotKinds[a.Kind] = a
	}
	for _, want := range []string{"traffic_spike", "notfound_surge", "bot_surge", "vitals_regression"} {
		if _, ok := gotKinds[want]; !ok {
			t.Fatalf("expected anomaly %q, got %+v", want, rep.Anomalies)
		}
	}
	if gotKinds["notfound_surge"].Sample != "/wp-login.php" || gotKinds["bot_surge"].Sample != "GPTBot" {
		t.Fatalf("unexpected anomaly samples: 404=%q bot=%q", gotKinds["notfound_surge"].Sample, gotKinds["bot_surge"].Sample)
	}

	// Verify runAnomalyAlerts dispatches & deduplicates within the same 12h bucket.
	var sent atomic.Int64
	x.app.notificationSend = func(_ context.Context, _ notificationSettings, channel, subject, body string) error {
		sent.Add(1)
		return nil
	}
	cfg, _ := decodeNotifications("")
	cfg.Telegram = true
	cfg.BotToken = "12345:token"
	cfg.ChatID = "99999"
	cfg.AnomalyAlerts = true

	x.app.runAnomalyAlerts(context.Background(), cfg, now)
	first := sent.Load()
	if first != 4 {
		t.Fatalf("expected 4 anomaly alerts on first pass, got %d", first)
	}
	x.app.runAnomalyAlerts(context.Background(), cfg, now.Add(time.Minute))
	if sent.Load() != first {
		t.Fatalf("expected deduplication within 12h window, sent changed %d -> %d", first, sent.Load())
	}
}

func TestAskPlostToolCallingAndFallback(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "ai", "product")
	x.setup(t)
	x.addSite(t, "ask.example")

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='ask.example'").Scan(&siteID)
	now := time.Now().Unix()
	seedEventV2(t, x, siteID, "ask.example", now-120, "pageview", "/pricing", "Pricing", "chatgpt.com", "ask-v1", "ask-s1")

	// 1. Unconfigured AI returns 400.
	errResp := x.call(t, "POST", "/api/sites/ask.example/ai-chat", map[string]any{
		"messages": []map[string]string{{"role": "user", "content": "How is traffic?"}},
	}, 400)
	if !strings.Contains(string(errResp), "AI 模型") {
		t.Fatalf("expected AI config prompt on 400, got: %s", string(errResp))
	}

	// 2. OpenAI Tool Calling flow: round 0 requests get_overview -> round 1 receives real DB metrics & answers.
	var sawToolResult atomic.Bool
	var callNum atomic.Int64
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := callNum.Add(1)
		bodyBytes, _ := io.ReadAll(r.Body)
		if n == 1 {
			_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_overview","arguments":"{}"}}]}}]}`)
			return
		}
		var reqPayload struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.Unmarshal(bodyBytes, &reqPayload) == nil {
			for _, m := range reqPayload.Messages {
				if m.Role == "tool" && strings.Contains(m.Content, `"visitors":1`) {
					sawToolResult.Store(true)
				}
			}
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Total visitors: 1 (confirmed via get_overview)."}}]}`)
	}))
	defer llmSrv.Close()

	cfg, _ := decodeNotifications("")
	cfg.AIEnabled = true
	cfg.AIBaseURL = llmSrv.URL + "/v1"
	cfg.AIModel = "gpt-4o-mini"
	cfg.AIAPIKey = "sk-test"
	rawCfg, _ := json.Marshal(cfg)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(rawCfg)
	x.app.aiSummaryHTTP = llmSrv.Client()

	var tcRes aiChatResponse
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/ask.example/ai-chat", map[string]any{
		"period":   "today",
		"locale":   "en",
		"messages": []map[string]string{{"role": "user", "content": "Summarize today visitors"}},
	}, 200), &tcRes)

	if !sawToolResult.Load() || tcRes.Mode != "tool_calling" || len(tcRes.ToolsUsed) != 1 || tcRes.ToolsUsed[0] != "get_overview" {
		t.Fatalf("unexpected tool-calling result (sawToolResult=%v): %+v", sawToolResult.Load(), tcRes)
	}

	// 3. Fallback flow when upstream returns HTTP 400 on `tools` payload.
	var fallbackSawSnapshot atomic.Bool
	fbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		if strings.Contains(string(bodyBytes), `"tools"`) {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"error":"tools not supported"}`)
			return
		}
		if strings.Contains(string(bodyBytes), "Verified analytics snapshot:") && strings.Contains(string(bodyBytes), "/pricing") {
			fallbackSawSnapshot.Store(true)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"Snapshot answer ready."}}]}`)
	}))
	defer fbSrv.Close()

	cfg.AIBaseURL = fbSrv.URL + "/v1"
	rawCfg, _ = json.Marshal(cfg)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(rawCfg)
	x.app.aiSummaryHTTP = fbSrv.Client()

	var fbRes aiChatResponse
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/ask.example/ai-chat", map[string]any{
		"period":   "today",
		"locale":   "zh-CN",
		"messages": []map[string]string{{"role": "user", "content": "分析今天表现"}},
	}, 200), &fbRes)

	if !fallbackSawSnapshot.Load() || fbRes.Mode != "context_fallback" || len(fbRes.ToolsUsed) == 0 {
		t.Fatalf("unexpected context_fallback result (sawSnapshot=%v): %+v", fallbackSawSnapshot.Load(), fbRes)
	}
}

func TestMCPReadOnlyToolsV2(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "mcp", "ai", "product", "bots", "vitals", "seo", "revenue", "pulse")
	x.setup(t)
	x.addSite(t, "mcpv2.example")
	key := makeTestAPIKey(t, x, "mcpv2.example")

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='mcpv2.example'").Scan(&siteID)
	now := time.Now().Unix()
	seedEventV2(t, x, siteID, "mcpv2.example", now-200, "pageview", "/", "Home", "Direct", "mv1", "ms1")
	seedEventV2(t, x, siteID, "mcpv2.example", now-100, "pageview", "/pricing", "Pricing", "Direct", "mv1", "ms1")

	callMCP := func(method string, params any) map[string]any {
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		req, _ := http.NewRequest("POST", x.server.URL+"/api/v1/mcp", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode != 200 || out["error"] != nil {
			t.Fatalf("MCP %s failed (%d): %+v", method, resp.StatusCode, out)
		}
		return out
	}

	listed := callMCP("tools/list", nil)
	resObj, _ := listed["result"].(map[string]any)
	rawTools, _ := json.Marshal(resObj["tools"])
	for _, name := range []string{"plost_get_goals", "plost_get_journeys", "plost_get_anomalies", "plost_get_geo_fix"} {
		if !strings.Contains(string(rawTools), `"`+name+`"`) {
			t.Fatalf("expected read-only MCP tool %s in tools/list", name)
		}
	}

	for _, tool := range []string{"plost_get_goals", "plost_get_journeys", "plost_get_anomalies", "plost_get_geo_fix"} {
		res := callMCP("tools/call", map[string]any{"name": tool, "arguments": map[string]any{"period": "30d"}})
		rMap, _ := res["result"].(map[string]any)
		if rMap["isError"] != false {
			t.Fatalf("tool %s returned error: %+v", tool, res)
		}
	}
}

func TestAIConfigTestAndNormalizeEndpoint(t *testing.T) {
	if got := normalizeLLMEndpoint("https://api.openai.com/v1/"); got != "https://api.openai.com/v1/chat/completions" {
		t.Fatalf("unexpected normalized endpoint: %q", got)
	}
	if got := normalizeLLMEndpoint("https://relay.example/v1/chat/completions"); got != "https://relay.example/v1/chat/completions" {
		t.Fatalf("did not expect duplicate /chat/completions suffix: %q", got)
	}

	x := newTestApp(t)
	x.enablePlugins(t, "ai")
	x.setup(t)

	var sawRetry atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected test probe path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") == "Bearer bad-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"message":"Incorrect API key provided"}}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), `"max_tokens"`) && strings.Contains(r.Header.Get("Authorization"), "retry-model") {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model. Use 'max_completion_tokens' instead."}}`)
			return
		}
		if strings.Contains(string(body), `"max_completion_tokens"`) {
			sawRetry.Store(true)
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":[{"type":"text","text":"OK"}]}}]}`)
	}))
	defer srv.Close()
	x.app.aiSummaryHTTP = srv.Client()

	// 1. Standard probe succeeds even when endpoint already ends in /chat/completions.
	var okRes struct {
		OK       bool   `json:"ok"`
		Endpoint string `json:"endpoint"`
		Reply    string `json:"reply"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/ai-config/test", map[string]string{
		"baseUrl": srv.URL + "/v1/chat/completions",
		"model":   "gpt-4o-mini",
		"apiKey":  "sk-good",
	}, 200), &okRes)
	if !okRes.OK || okRes.Reply != "OK" || !strings.HasSuffix(okRes.Endpoint, "/v1/chat/completions") {
		t.Fatalf("unexpected test result: %+v", okRes)
	}

	// 2. Automatic retry with max_completion_tokens when upstream rejects max_tokens.
	x.call(t, "POST", "/api/ai-config/test", map[string]string{
		"baseUrl": srv.URL + "/v1",
		"model":   "gpt-5-mini",
		"apiKey":  "retry-model",
	}, 200)
	if !sawRetry.Load() {
		t.Fatal("expected callConfiguredLLM to retry with max_completion_tokens on HTTP 400 max_tokens error")
	}

	// 3. Upstream 401 returns clear formatted Chinese message.
	errRaw := x.call(t, "POST", "/api/ai-config/test", map[string]string{
		"baseUrl": srv.URL + "/v1",
		"model":   "gpt-4o-mini",
		"apiKey":  "bad-key",
	}, 502)
	if !strings.Contains(string(errRaw), "Incorrect API key provided") {
		t.Fatalf("expected upstream 401 message in response, got: %s", string(errRaw))
	}
}
