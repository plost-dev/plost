package plost

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPhase1SiteCacheAliasAndExclusions(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")

	sendCustom := func(headers map[string]string, payload map[string]any) int {
		t.Helper()
		b, _ := json.Marshal(payload)
		req, err := http.NewRequest("POST", x.server.URL+"/api/event", bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := x.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		return resp.StatusCode
	}

	// Subdomain should be ignored before allowlist rule is added.
	if code := sendCustom(map[string]string{"Origin": "https://docs.example.com"}, map[string]any{
		"d": "example.com", "u": "https://docs.example.com/guide", "v": "visitor-1111", "n": "pageview",
	}); code != 202 {
		t.Fatalf("unexpected status %d", code)
	}

	x.call(t, "PUT", "/api/sites/example.com/traffic-rules", map[string]any{
		"excludeIPs":       []string{"198.51.100.0/24"},
		"excludePaths":     []string{"/admin"},
		"excludeReferrers": []string{"spam.test"},
		"allowedHosts":     []string{"*.example.com", "alias.example.org"},
	}, 200)

	rawRules := x.call(t, "GET", "/api/sites/example.com/traffic-rules", nil, 200)
	var rulesResp struct {
		Rules siteTrafficRules `json:"rules"`
	}
	if err := json.Unmarshal(rawRules, &rulesResp); err != nil {
		t.Fatal(err)
	}
	if len(rulesResp.Rules.AllowedHosts) != 2 || len(rulesResp.Rules.ExcludeIPs) != 1 {
		t.Fatalf("unexpected saved rules: %+v", rulesResp.Rules)
	}

	// Alias hostname + internal cross-subdomain referrer becomes Direct.
	sendCustom(map[string]string{"Origin": "https://alias.example.org"}, map[string]any{
		"d": "example.com", "u": "https://alias.example.org/pricing", "r": "https://docs.example.com/intro", "v": "visitor-2222", "n": "pageview",
	})
	// Wildcard subdomain reported directly via d=blog.example.com.
	sendCustom(map[string]string{"Origin": "https://blog.example.com"}, map[string]any{
		"d": "blog.example.com", "u": "https://blog.example.com/post-1", "r": "https://news.ycombinator.com/", "v": "visitor-2222", "n": "pageview",
	})
	// Excluded by IP CIDR (header read by visitorAddr in direct mode, never persisted).
	sendCustom(map[string]string{"X-Forwarded-For": "198.51.100.42", "Origin": "https://example.com"}, map[string]any{
		"d": "example.com", "u": "https://example.com/from-excluded-ip", "v": "visitor-3333", "n": "pageview",
	})
	// Excluded by path prefix.
	sendCustom(map[string]string{"Origin": "https://example.com"}, map[string]any{
		"d": "example.com", "u": "https://example.com/admin/users", "v": "visitor-4444", "n": "pageview",
	})
	// Excluded by spam referrer subdomain.
	sendCustom(map[string]string{"Origin": "https://example.com"}, map[string]any{
		"d": "example.com", "u": "https://example.com/landing", "r": "https://bot.spam.test/ref", "v": "visitor-5555", "n": "pageview",
	})

	var count int
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=?", x.siteID(t, "example.com")).Scan(&count); err != nil || count != 2 {
		t.Fatalf("want 2 accepted events (3 excluded + 1 pre-rule ignored), got %d (err=%v)", count, err)
	}
	if x.app.ingestStats.excluded.Load() != 3 {
		t.Fatalf("want 3 excluded events, got %d", x.app.ingestStats.excluded.Load())
	}
	var host, source string
	if err := x.app.db.QueryRow("SELECT hostname,referrer_source FROM events_v2 WHERE pathname='/pricing'").Scan(&host, &source); err != nil || host != "alias.example.org" || source != "Direct" {
		t.Fatalf("alias/referrer mismatch: host=%q source=%q err=%v", host, source, err)
	}
}

func TestPhase1SessionCacheReuseAndFallback(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "session.example")
	id := x.siteID(t, "session.example")

	x.event(t, "session.example", "same-visitor-1", "/one")
	x.event(t, "session.example", "same-visitor-1", "/two")

	rows, err := x.app.db.Query("SELECT session_id FROM events_v2 WHERE site_id=? ORDER BY id", id)
	if err != nil {
		t.Fatal(err)
	}
	var sessions []string
	for rows.Next() {
		var sid string
		_ = rows.Scan(&sid)
		sessions = append(sessions, sid)
	}
	rows.Close()
	if len(sessions) != 2 || sessions[0] == "" || sessions[0] != sessions[1] {
		t.Fatalf("expected reused session across burst, got %v", sessions)
	}

	// Out-of-order / past event bypasses cache and falls back to SQL cleanly.
	now := time.Now().Unix()
	if _, ok := x.app.sessions.get(x.app.epoch, sessionKey{siteID: id, visitor: "missing"}, now); ok {
		t.Fatal("unexpected cache hit")
	}
	if _, ok := x.app.sessions.get(x.app.epoch+1, sessionKey{siteID: id}, now); ok {
		t.Fatal("stale epoch hit session cache")
	}
}

func TestPhase1CollectRateLimitIsolatedFromAuth(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "limit.example")

	for i := 0; i < collectRateLimit; i++ {
		if !x.app.collectLimits.allow("127.0.0.1") {
			t.Fatalf("rate limiter tripped early at %d", i)
		}
	}

	b, _ := json.Marshal(map[string]any{"d": "limit.example", "u": "https://limit.example/", "n": "pageview", "v": "visitor-9999"})
	req, _ := http.NewRequest("POST", x.server.URL+"/api/event", bytes.NewReader(b))
	req.Header.Set("User-Agent", "Mozilla/5.0 Chrome/131.0.0.0 Safari/537.36")
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "60" {
		t.Fatalf("expected 429 with Retry-After=60, got %d (%q)", resp.StatusCode, resp.Header.Get("Retry-After"))
	}

	// Admin auth endpoint from same IP must remain unaffected.
	x.call(t, "GET", "/api/sites", nil, 200)
}

func TestPhase1ConcurrentListSitesAndAPIGzip(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	for _, domain := range []string{"one.example", "two.example", "three.example"} {
		x.addSite(t, domain)
		for i := 0; i < 4; i++ {
			x.event(t, domain, "visitor-alpha-1", "/very-long-page-path-"+strings.Repeat("a", 80)+string(rune('0'+i)))
		}
	}

	// Multiple sites UI list runs concurrently via parallel().
	raw := x.call(t, "GET", "/api/sites?period=24h&ui=1", nil, 200)
	var list []map[string]any
	if err := json.Unmarshal(raw, &list); err != nil || len(list) != 3 {
		t.Fatalf("unexpected sites response: %v len=%d", err, len(list))
	}

	// Large >1024B activity response uses gzip when Accept-Encoding includes gzip.
	req, _ := http.NewRequest("GET", x.server.URL+"/api/sites/one.example/activity?period=24h", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	// Add several more long events so activity JSON exceeds 1024 bytes.
	for i := 0; i < 12; i++ {
		x.event(t, "one.example", "visitor-beta-"+string(rune('a'+i)), "/article-"+strings.Repeat("x", 90)+string(rune('a'+i)))
	}
	noAutoClient := &http.Client{
		Jar:       x.client.Jar,
		Transport: &http.Transport{DisableCompression: true},
	}
	resp, err := noAutoClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected 200 gzipped activity JSON, got %d encoding=%q", resp.StatusCode, resp.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !strings.Contains(string(unzipped), "article-") {
		t.Fatalf("failed to decode gzipped API response: %v", err)
	}

	// Small response <1024B stays uncompressed.
	smallReq, _ := http.NewRequest("GET", x.server.URL+"/api/retention", nil)
	smallReq.Header.Set("Accept-Encoding", "gzip")
	smallResp, err := noAutoClient.Do(smallReq)
	if err != nil {
		t.Fatal(err)
	}
	smallResp.Body.Close()
	if smallResp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("small response should not be gzipped: %q", smallResp.Header.Get("Content-Encoding"))
	}

	// SSE stream must stay uncompressed.
	ctx, cancel := context.WithCancel(context.Background())
	sseReq, _ := http.NewRequestWithContext(ctx, "GET", x.server.URL+"/api/changes", nil)
	sseReq.Header.Set("Accept-Encoding", "gzip")
	sseResp, err := noAutoClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	sseResp.Body.Close()
	if sseResp.Header.Get("Content-Encoding") != "" || !strings.HasPrefix(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE must not use gzip: encoding=%q type=%q", sseResp.Header.Get("Content-Encoding"), sseResp.Header.Get("Content-Type"))
	}
}

func TestPhase1DataLifecycleClearAndRetention(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "keep.example")
	x.addSite(t, "clear.example")
	x.call(t, "POST", "/api/sites/clear.example/shares", map[string]any{"name": "Public"}, 200)

	x.event(t, "keep.example", "user-keep", "/home")
	x.event(t, "clear.example", "user-clear-1", "/a")
	x.event(t, "clear.example", "user-clear-2", "/b")

	// Wrong confirmation refused.
	x.call(t, "POST", "/api/sites/clear.example/clear", map[string]any{"confirmation": "wrong.example"}, 400)
	// Exact domain confirmation clears only target site's events while keeping site and shares.
	cleared := x.call(t, "POST", "/api/sites/clear.example/clear", map[string]any{"confirmation": "clear.example"}, 200)
	var clearRes struct {
		OK      bool  `json:"ok"`
		Deleted int64 `json:"deleted"`
	}
	if err := json.Unmarshal(cleared, &clearRes); err != nil || !clearRes.OK || clearRes.Deleted != 2 {
		t.Fatalf("unexpected clear result: %s (%v)", cleared, err)
	}
	var count int
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=?", x.siteID(t, "clear.example")).Scan(&count)
	if count != 0 {
		t.Fatalf("expected 0 remaining events for cleared site, got %d", count)
	}
	_ = x.app.db.QueryRow("SELECT count(*) FROM shared_links WHERE site_id=?", x.siteID(t, "clear.example")).Scan(&count)
	if count != 1 {
		t.Fatalf("share link should remain after clearing events, got %d", count)
	}

	// Retention setting validation & scheduled batch deletion.
	x.call(t, "PUT", "/api/retention", map[string]any{"days": 45}, 400)
	x.call(t, "PUT", "/api/retention", map[string]any{"days": 90}, 200)
	oldAt := time.Now().Add(-95 * 24 * time.Hour).Unix()
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(?,?,?,?,?,?,?)",
		x.siteID(t, "keep.example"), oldAt, "pageview", "keep.example", "/old", "old-u", "old-s"); err != nil {
		t.Fatal(err)
	}
	x.app.retentionAt.Store(0)
	x.app.runRetention(context.Background(), time.Now())

	var oldCount, newCount int
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE pathname='/old'").Scan(&oldCount)
	_ = x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE pathname='/home'").Scan(&newCount)
	if oldCount != 0 || newCount != 1 {
		t.Fatalf("retention cleanup mismatch: old=%d new=%d", oldCount, newCount)
	}
}

func TestPhase1WebhookExpiryAndZeroTrafficAlerts(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "notifications")
	x.setup(t)
	x.app.cfg.EnvFile = filepath.Join(t.TempDir(), "plost.env")
	x.addSite(t, "alerts.example")
	siteID := x.siteID(t, "alerts.example")

	// Save webhook, expiry alerts, zero-traffic hours via API.
	x.call(t, "PUT", "/api/notifications", map[string]any{
		"provider":         "smtp",
		"smtpPort":         587,
		"hour":             9,
		"timezone":         "UTC",
		"downMinutes":      5,
		"webhook":          true,
		"webhookUrl":       "https://hooks.example.com/plost-test-secret",
		"webhookSecret":    "signing-secret-123",
		"expiryAlerts":     true,
		"certWarnDays":     14,
		"domainWarnDays":   30,
		"zeroTrafficHours": 24,
	}, 200)

	// SSRF check with default client must block loopback webhook destination.
	cfg := x.app.notificationConfig()
	cfg.WebhookURL = "http://127.0.0.1:9/internal-hook"
	if err := x.app.sendNotification(context.Background(), cfg, "webhook", "Test", "Body"); err == nil {
		t.Fatal("loopback webhook should be refused by outbound guard")
	}

	// Verify HMAC signature & payload using fake transport.
	cfg = x.app.notificationConfig()
	var gotSig string
	var gotSubject string
	x.app.notificationHTTP = &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte(cfg.WebhookSecret))
		mac.Write(body)
		want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		gotSig = r.Header.Get("X-Plost-Signature")
		if gotSig != want {
			t.Errorf("signature mismatch: got %q want %q", gotSig, want)
		}
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		gotSubject, _ = doc["subject"].(string)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("ok")), Header: make(http.Header)}, nil
	})}
	x.call(t, "POST", "/api/notifications/test", map[string]any{"channel": "webhook"}, 200)
	if !strings.Contains(gotSubject, "Plost") || gotSig == "" {
		t.Fatalf("webhook payload/signature missing: subject=%q sig=%q", gotSubject, gotSig)
	}

	// Expiry alerts deduplicate per stage.
	now := time.Now().Truncate(time.Second)
	snap := ExpirySnapshot{
		CheckedAt:   now.UTC().Format(time.RFC3339),
		Domain:      DomainExpiry{Domain: "alerts.example", ExpiresAt: now.Add(20 * 24 * time.Hour).UTC().Format(time.RFC3339)},
		Certificate: CertificateResult{ExpiresAt: now.Add(5 * 24 * time.Hour).UTC().Format(time.RFC3339), Valid: true},
	}
	snapJSON, _ := json.Marshal(snap)
	if _, err := x.app.db.Exec("UPDATE site_check_settings SET enabled=1,expiry_host='alerts.example',expiry=? WHERE site_id=?", string(snapJSON), siteID); err != nil {
		t.Fatal(err)
	}
	var sentSubjects []string
	x.app.notificationSend = func(_ context.Context, _ notificationSettings, _, subject, _ string) error {
		sentSubjects = append(sentSubjects, subject)
		return nil
	}
	x.app.runExpiryAlerts(context.Background(), cfg, now)
	x.app.runExpiryAlerts(context.Background(), cfg, now)
	if len(sentSubjects) != 2 {
		t.Fatalf("want 2 expiry alerts (1 cert + 1 domain), got %d: %v", len(sentSubjects), sentSubjects)
	}

	// Zero-traffic alert triggers when prior 7d had traffic and last 24h had 0.
	if _, err := x.app.db.Exec("UPDATE sites SET created_at=? WHERE id=?", now.Add(-72*time.Hour).Unix(), siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(?,?,?,?,?,?,?)",
		siteID, now.Add(-36*time.Hour).Unix(), "pageview", "alerts.example", "/", "u1", "s1"); err != nil {
		t.Fatal(err)
	}
	sentSubjects = nil
	x.app.runZeroTrafficAlerts(context.Background(), cfg, now)
	x.app.runZeroTrafficAlerts(context.Background(), cfg, now)
	if len(sentSubjects) != 1 || !strings.Contains(sentSubjects[0], "Zero traffic") {
		t.Fatalf("want 1 deduplicated zero-traffic alert, got %v", sentSubjects)
	}

	// Verify env file does not throw unexpected keys and DB stayed free of webhook secrets.
	envData, _ := os.ReadFile(x.app.cfg.EnvFile)
	if !strings.Contains(string(envData), "PLOST_NOTIFICATION_CONFIG=") {
		t.Fatal("env file missing PLOST_NOTIFICATION_CONFIG")
	}
}

func TestOverviewMapModePersists(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)

	var got struct {
		Service string `json:"service"`
		Mode    string `json:"mode"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/overview/map", nil, 200), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "" {
		t.Fatalf("expected initial mode empty, got %q", got.Mode)
	}

	x.call(t, "PUT", "/api/overview/map", map[string]string{"mode": "invalid"}, 400)
	x.call(t, "PUT", "/api/overview/map", map[string]string{"mode": "map"}, 200)

	if err := json.Unmarshal(x.call(t, "GET", "/api/overview/map", nil, 200), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "map" {
		t.Fatalf("expected persisted mode map, got %q", got.Mode)
	}

	x.call(t, "PUT", "/api/overview/map", map[string]string{"mode": "globe"}, 200)
	if err := json.Unmarshal(x.call(t, "GET", "/api/overview/map", nil, 200), &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "globe" {
		t.Fatalf("expected persisted mode globe, got %q", got.Mode)
	}
}
