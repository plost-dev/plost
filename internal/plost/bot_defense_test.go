package plost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

func TestClassifyGeneralBotAndScraperCapture(t *testing.T) {
	if b, ok := eventingest.ClassifyGeneralBot("Mozilla/5.0 (compatible; AhrefsBot/7.0; +http://ahrefs.com/robot/)"); !ok || b.Name != "AhrefsBot" || b.Category != "scraper" {
		t.Fatalf("expected AhrefsBot scraper classification, got %+v ok=%v", b, ok)
	}
	if _, ok := eventingest.ClassifyGeneralBot("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36"); ok {
		t.Fatalf("expected normal Chrome UA not to classify as bot")
	}

	x := newTestApp(t)
	x.enablePlugins(t, "bots")
	x.setup(t)
	x.addSite(t, "guard.example")

	payload := []byte(`{"n":"pageview","u":"https://guard.example/pricing","d":"guard.example"}`)
	req, _ := http.NewRequest("POST", x.server.URL+"/api/event", bytes.NewReader(payload))
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; AhrefsBot/7.0; +http://ahrefs.com/robot/)")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 202 {
		t.Fatalf("expected 202 for bot collect, got %d", resp.StatusCode)
	}

	var evCount int
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&evCount)
	if evCount != 0 {
		t.Fatalf("expected 0 human rows in events_v2, got %d", evCount)
	}

	var rep aiBotReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/guard.example/ai-bots?period=today", nil, 200), &rep)
	if rep.TotalHits != 1 || len(rep.ByBot) != 1 || rep.ByBot[0].Bot != "AhrefsBot" || rep.ByBot[0].Category != "scraper" {
		t.Fatalf("expected AhrefsBot scraper recorded in ai-bots report, got %+v", rep)
	}
}

func TestInlineAIConfigPreservesNotifications(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "ai", "notifications")
	x.setup(t)
	env := filepath.Join(t.TempDir(), "ai-inline.env")
	_ = os.WriteFile(env, []byte{}, 0o600)
	x.app.cfg.EnvFile = env

	c, _ := decodeNotifications("")
	c.Daily = true
	c.Provider = "smtp"
	c.SMTPHost = "smtp.example.com"
	c.SMTPPort = 587
	c.SMTPUser = "mailer"
	c.SMTPPassword = "smtp-keep-me-password"
	c.From = "noreply@example.com"
	c.To = "admin@example.com"
	x.call(t, "PUT", "/api/notifications", c, 200)

	var aiRes aiConfigView
	_ = json.Unmarshal(x.call(t, "PUT", "/api/ai-config", map[string]any{
		"enabled": true,
		"baseUrl": "https://llm.example.com/v1",
		"model":   "deepseek-chat",
		"apiKey":  "sk-inline-ai-secret",
	}, 200), &aiRes)
	if !aiRes.Enabled || !aiRes.HasKey || aiRes.Model != "deepseek-chat" || strings.Contains(aiRes.MaskedKey, "secret") {
		t.Fatalf("unexpected ai-config put result: %+v", aiRes)
	}

	rawGet := x.call(t, "GET", "/api/ai-config", nil, 200)
	if strings.Contains(string(rawGet), "sk-inline-ai-secret") {
		t.Fatalf("ai-config GET leaked plaintext key: %s", string(rawGet))
	}

	// Verify email notification settings remain intact alongside the new inline AI config.
	var notifRes struct {
		HasSMTPPassword bool                 `json:"hasSMTPPassword"`
		HasAIKey        bool                 `json:"hasAIKey"`
		Settings        notificationSettings `json:"settings"`
	}
	_ = json.Unmarshal(x.call(t, "GET", "/api/notifications", nil, 200), &notifRes)
	if !notifRes.HasSMTPPassword || !notifRes.HasAIKey || notifRes.Settings.SMTPHost != "smtp.example.com" || !notifRes.Settings.Daily {
		t.Fatalf("expected existing SMTP settings preserved, got %+v", notifRes)
	}
}

func TestBotAnalyzeBuiltinAndLLMAndPrompt(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "bots", "ai")
	x.setup(t)
	x.addSite(t, "defense.example")
	env := filepath.Join(t.TempDir(), "defense.env")
	_ = os.WriteFile(env, []byte{}, 0o600)
	x.app.cfg.EnvFile = env

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='defense.example'").Scan(&siteID)
	now := time.Now().Unix()

	// Record verified OAI-SearchBot, spoofed GPTBot, and AhrefsBot scraper hits.
	err := x.app.recordAIBotHits(t.Context(), siteID, []aiBotHitInput{
		{At: now - 120, Bot: "OAI-SearchBot", Vendor: "OpenAI", Category: "search", Path: "/docs", Verification: "verified"},
		{At: now - 90, Bot: "GPTBot", Vendor: "OpenAI", Category: "training", Path: "/pricing", Verification: "spoof_suspected"},
		{At: now - 60, Bot: "AhrefsBot", Vendor: "Ahrefs", Category: "scraper", Path: "/", Verification: "unverified"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Seed repeated 404 probes in events_v2.
	for i := 0; i < 4; i++ {
		path := "/wp-login.php"
		if i >= 2 {
			path = "/.env"
		}
		_, _ = x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'404','defense.example',?,?,?,?)",
			siteID, now-300+int64(i), path, fmt.Sprintf("probe-%d", i), fmt.Sprintf("ps-%d", i), fmt.Sprintf("probe-%d", i),
		)
	}

	// 1. Built-in analyzer without external LLM configured; explicit mode="llm" returns 400.
	var builtin botAnalysisResponse
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/defense.example/ai-bots/analyze", map[string]string{
		"period": "today",
		"target": "cloudflare",
		"locale": "zh-CN",
	}, 200), &builtin)
	if builtin.Mode != "builtin" || len(builtin.Verdicts) != 3 {
		t.Fatalf("unexpected builtin bot analysis: %+v", builtin)
	}
	errBody := x.call(t, "POST", "/api/sites/defense.example/ai-bots/analyze", map[string]string{
		"period": "today",
		"target": "cloudflare",
		"locale": "zh-CN",
		"mode":   "llm",
	}, 400)
	if !strings.Contains(string(errBody), "AI 模型") {
		t.Fatalf("expected AI model config hint on 400, got: %s", string(errBody))
	}
	if !slices.Contains(builtin.RecommendedBlock, "AhrefsBot") || !slices.Contains(builtin.RecommendedBlock, "GPTBot") || !slices.Contains(builtin.RecommendedAllow, "OAI-SearchBot") {
		t.Fatalf("unexpected block/allow lists: block=%v allow=%v", builtin.RecommendedBlock, builtin.RecommendedAllow)
	}
	if !strings.Contains(builtin.AgentPrompt, "AhrefsBot") || !strings.Contains(builtin.AgentPrompt, "/wp-login.php") || !strings.Contains(builtin.Snippets.CloudflareWaf, "ahrefsbot") {
		t.Fatalf("expected block bots & scan paths in prompt/snippets; prompt=%q waf=%q", builtin.AgentPrompt, builtin.Snippets.CloudflareWaf)
	}

	// 2. Enable mock OpenAI-compatible LLM and verify upgraded analysis.
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer sk-bot-llm" {
			w.WriteHeader(401)
			return
		}
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"`+"```json\\n"+`{\"summary\":\"检测到伪装 GPTBot 与 AhrefsBot 高频抓取，同时存在 404 漏洞探测，建议拦截并保留 OAI-SearchBot。\",\"verdicts\":[{\"bot\":\"AhrefsBot\",\"risk\":\"high\",\"action\":\"block\",\"reason\":\"商业爬虫持续抓取且无自然推荐回报。\"}],\"extraAdvice\":\"在 Cloudflare WAF 优先启用自定义表达式拦截。\"}`+"\\n```"+`"}}]}`)
	}))
	defer llmSrv.Close()
	x.app.aiSummaryHTTP = llmSrv.Client()

	x.call(t, "PUT", "/api/ai-config", map[string]any{
		"enabled": true,
		"baseUrl": llmSrv.URL + "/v1",
		"model":   "gpt-4o-mini",
		"apiKey":  "sk-bot-llm",
	}, 200)

	var forcedBuiltin botAnalysisResponse
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/defense.example/ai-bots/analyze", map[string]string{
		"period": "today",
		"target": "cloudflare",
		"locale": "zh-CN",
		"mode":   "builtin",
	}, 200), &forcedBuiltin)
	if forcedBuiltin.Mode != "builtin" {
		t.Fatalf("expected explicit mode=builtin to stay builtin, got %+v", forcedBuiltin)
	}

	var llmRes botAnalysisResponse
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/defense.example/ai-bots/analyze", map[string]string{
		"period": "today",
		"target": "nginx",
		"locale": "zh-CN",
		"mode":   "llm",
	}, 200), &llmRes)
	if llmRes.Mode != "llm" || llmRes.Model != "gpt-4o-mini" || llmRes.ExtraAdvice == "" {
		t.Fatalf("expected LLM upgrade in bot analysis, got %+v", llmRes)
	}
	if !strings.Contains(llmRes.AgentPrompt, "Nginx") || !strings.Contains(llmRes.Snippets.Nginx, "return 403") {
		t.Fatalf("expected nginx prompt/snippet, got prompt=%q nginx=%q", llmRes.AgentPrompt, llmRes.Snippets.Nginx)
	}
}
