package plost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAuditFixesFaviconSaveDoesNotDeadlock(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "deadlock-test.com")
	x.app.favicons = newFaviconFixture(t)
	x.app.favicons.saved = x.app.faviconSaved

	img, err := validateFaviconImage([]byte(faviconTestSVG))
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 5 {
					x.app.mu.RLock()
					x.app.forgetSiteIcon("deadlock-test.com")
					x.app.mu.RUnlock()
				}
			}()
		}
		_, saveErr := x.app.favicons.save("deadlock-test.com", img, "favicon.la-matched")
		wg.Wait()
		done <- saveErr
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("favicon save failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("faviconCache.save deadlocked with forgetSiteIcon")
	}
}

func TestAuditFixesBackupSettingsDestinationChangeRequiresKeys(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "cloud")
	x.setup(t)
	x.app.allowPrivateCloud = true
	envPath := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(envPath, []byte{}, 0600); err != nil {
		t.Fatal(err)
	}
	x.app.cfg.EnvFile = envPath

	// Fresh configuration must accept keys cleanly.
	x.call(t, "PUT", "/api/backup/settings", map[string]any{
		"provider":        "s3",
		"endpoint":        "https://s3.first.example.com",
		"region":          "us-east-1",
		"bucket":          "first-bucket",
		"accessKey":       "AKIAFIRSTKEY1234",
		"secretKey":       "secret-first-key-1234",
		"currentPassword": testPassword,
		"cloudEnabled":    true,
		"schedule":        "off",
		"hour":            3,
		"minute":          0,
		"weekday":         0,
		"keep":            3,
	}, 200)

	// Changing destination (endpoint or bucket) with blank keys must NOT reuse previous credentials.
	raw := x.call(t, "PUT", "/api/backup/settings", map[string]any{
		"provider":        "s3",
		"endpoint":        "https://s3.second.example.com",
		"region":          "us-east-1",
		"bucket":          "first-bucket",
		"accessKey":       "",
		"secretKey":       "",
		"currentPassword": testPassword,
		"cloudEnabled":    true,
		"schedule":        "off",
		"hour":            3,
		"minute":          0,
		"weekday":         0,
		"keep":            3,
	}, 400)
	if !strings.Contains(string(raw), "重新填写") {
		t.Fatalf("expected re-enter credentials error, got %s", string(raw))
	}
}

func TestAuditFixesPersistBatchResultsIsolatesEpoch(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "batch.example")
	s, err := readSite(context.Background(), x.app.db, "batch.example")
	if err != nil {
		t.Fatal(err)
	}

	curEpoch := x.app.epoch
	batch := []*ingest{
		{
			epoch: curEpoch,
			event: Event{
				SiteID: s.ID, At: unixNow(), Name: "pageview",
				Hostname: "batch.example", Path: "/ok", UserID: "visitor-ok-1", Props: "{}",
			},
		},
		{
			epoch: curEpoch - 1,
			event: Event{
				SiteID: s.ID, At: unixNow(), Name: "pageview",
				Hostname: "batch.example", Path: "/stale", UserID: "visitor-stale-2", Props: "{}",
			},
		},
	}

	errs := x.app.persistBatchResults(batch)
	if errs[0] != nil {
		t.Fatalf("expected valid item to succeed, got %v", errs[0])
	}
	var apiErr *apiError
	if errs[1] == nil || !errorAs(errs[1], &apiErr) || apiErr.status != 503 {
		t.Fatalf("expected 503 apiError for stale item, got %v", errs[1])
	}

	var count int
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=? AND pathname='/ok'", s.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected 1 persisted valid event, got count=%d err=%v", count, err)
	}
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=? AND pathname='/stale'", s.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("expected 0 stale events persisted, got count=%d err=%v", count, err)
	}
}

func TestAuditFixesExpiryStageAndHostFilter(t *testing.T) {
	cases := []struct {
		daysLeft, warnDays int
		want               string
	}{
		{30, 7, ""},
		{15, 14, ""},
		{14, 14, "14d"},
		{10, 30, "14d"},
		{7, 7, "7d"},
		{3, 7, "3d"},
		{1, 7, "1d"},
		{0, 7, "expired"},
		{-2, 30, "expired"},
	}
	for _, tc := range cases {
		if got := expiryStage(tc.daysLeft, tc.warnDays); got != tc.want {
			t.Fatalf("expiryStage(%d, %d) = %q, want %q", tc.daysLeft, tc.warnDays, got, tc.want)
		}
	}

	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "expiry-host.example")
	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='expiry-host.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}

	cfg := notificationSettings{
		Provider:       "smtp",
		Timezone:       "UTC",
		DownMinutes:    3,
		Webhook:        true,
		WebhookURL:     "https://hooks.example.test/plost",
		ExpiryAlerts:   true,
		CertWarnDays:   14,
		DomainWarnDays: 30,
	}
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	snap := ExpirySnapshot{
		CheckedAt:   now.Format(time.RFC3339),
		Domain:      DomainExpiry{Domain: "expiry-host.example", ExpiresAt: "2026-12-10"}, // date-only format
		Certificate: CertificateResult{ExpiresAt: "2026-12-11T00:00:00Z", Valid: true},
	}
	snapJSON, _ := json.Marshal(snap)

	var sent int
	x.app.notificationSend = func(context.Context, notificationSettings, string, string, string) error {
		sent++
		return nil
	}

	// Mismatched expiry_host must be ignored.
	if _, err := x.app.db.Exec("UPDATE site_check_settings SET enabled=1,expiry_host='other.example',expiry=? WHERE site_id=?", string(snapJSON), siteID); err != nil {
		t.Fatal(err)
	}
	x.app.runExpiryAlerts(context.Background(), cfg, now)
	if sent != 0 {
		t.Fatalf("expected 0 alerts for mismatched expiry_host, got %d", sent)
	}

	// Matching expiry_host triggers alerts including date-only domain expiry.
	if _, err := x.app.db.Exec("UPDATE site_check_settings SET expiry_host='expiry-host.example' WHERE site_id=?", siteID); err != nil {
		t.Fatal(err)
	}
	x.app.runExpiryAlerts(context.Background(), cfg, now)
	if sent != 2 {
		t.Fatalf("expected 2 alerts (cert + date-only domain), got %d", sent)
	}
}

func TestAuditFixesMCPValidationAndErrorSanitization(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "mcp")
	x.setup(t)
	x.addSite(t, "mcp.example")
	key := createTestAPIKey(t, x, "mcp.example", "mcp")

	callMCP := func(payload map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(payload)
		code, _, body := doBearer(t, "POST", x.server.URL+"/api/v1/mcp", key, b, "application/json")
		var doc map[string]any
		_ = json.Unmarshal(body, &doc)
		return code, doc
	}

	badCalls := []map[string]any{
		{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "plost_get_summary", "arguments": map[string]any{"period": 123}},
		},
		{
			"jsonrpc": "2.0", "id": 2, "method": "tools/call",
			"params": map[string]any{"name": "plost_get_top", "arguments": map[string]any{"dimension": "pages", "limit": "ten"}},
		},
		{
			"jsonrpc": "2.0", "id": 3, "method": "tools/call",
			"params": map[string]any{"name": "plost_get_summary", "arguments": map[string]any{"domain": 999}},
		},
	}
	for i, req := range badCalls {
		code, doc := callMCP(req)
		if code != 200 {
			t.Fatalf("case %d: expected HTTP 200 JSON-RPC error, got %d: %v", i, code, doc)
		}
		errObj, _ := doc["error"].(map[string]any)
		if errObj == nil || errObj["code"] != float64(-32602) {
			t.Fatalf("case %d: expected -32602 error, got %v", i, doc)
		}
	}

	// Simulate internal query error and ensure SQLite error text is not leaked.
	if err := x.app.rdb.Close(); err != nil {
		t.Fatal(err)
	}
	code, doc := callMCP(map[string]any{
		"jsonrpc": "2.0", "id": 4, "method": "tools/call",
		"params": map[string]any{"name": "plost_get_summary", "arguments": map[string]any{"period": "today"}},
	})
	if code != 200 {
		t.Fatalf("expected HTTP 200 JSON-RPC error on internal failure, got %d", code)
	}
	errObj, _ := doc["error"].(map[string]any)
	if errObj == nil || errObj["code"] != float64(-32603) || errObj["message"] != "Internal error" {
		t.Fatalf("expected sanitized Internal error (-32603), got %v", doc)
	}
}

func TestAuditFixesPage404AndHeadNoGzip(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)

	// 404 SPA fallback must return text/html Content-Type.
	req, _ := http.NewRequest("GET", x.server.URL+"/does-not-exist-anywhere", nil)
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("expected 404, got %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Fatalf("expected text/html Content-Type on 404, got %q", ct)
	}

	// HEAD API request with Accept-Encoding: gzip must not set Content-Encoding: gzip.
	headReq, _ := http.NewRequest("HEAD", x.server.URL+"/api/sites", nil)
	headReq.Header.Set("Accept-Encoding", "gzip")
	headResp, err := x.client.Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, headResp.Body)
	headResp.Body.Close()
	if ce := headResp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("expected empty Content-Encoding for HEAD, got %q", ce)
	}
}

func TestAuditFixesDeleteSiteAndBeginShutdown(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "alpha.example")
	x.addSite(t, "beta.example")

	sAlpha, err := readSite(context.Background(), x.app.db, "alpha.example")
	if err != nil {
		t.Fatal(err)
	}
	sBeta, err := readSite(context.Background(), x.app.db, "beta.example")
	if err != nil {
		t.Fatal(err)
	}

	x.call(t, "PUT", "/api/site-order", map[string]any{"ids": []int64{sAlpha.ID, sBeta.ID}}, 200)
	if _, err := x.app.db.Exec("INSERT INTO notification_delivery(key,sent,attempt) VALUES(?,?,1),(?,?,1)",
		"uptime:"+strconvFormat(sAlpha.ID)+":1:alpha.example", "down",
		"uptime:"+strconvFormat(sBeta.ID)+":1:beta.example", "up"); err != nil {
		t.Fatal(err)
	}
	x.call(t, "DELETE", "/api/sites/alpha.example", map[string]any{"confirmation": "alpha.example"}, 200)

	var alphaNotifs, betaNotifs int
	_ = x.app.db.QueryRow("SELECT count(*) FROM notification_delivery WHERE key LIKE ?", "uptime:"+strconvFormat(sAlpha.ID)+":%").Scan(&alphaNotifs)
	_ = x.app.db.QueryRow("SELECT count(*) FROM notification_delivery WHERE key LIKE ?", "uptime:"+strconvFormat(sBeta.ID)+":%").Scan(&betaNotifs)
	if alphaNotifs != 0 || betaNotifs != 1 {
		t.Fatalf("expected alpha notifications deleted and beta kept: alpha=%d beta=%d", alphaNotifs, betaNotifs)
	}
	if raw := x.app.setting(context.Background(), "site_order", "[]"); !strings.Contains(raw, strconvFormat(sBeta.ID)) || strings.Contains(raw, strconvFormat(sAlpha.ID)) {
		t.Fatalf("expected site_order pruned of deleted site %d, got %s", sAlpha.ID, raw)
	}

	// Verify BeginShutdown unblocks active /api/changes SSE connection cleanly.
	rec := httptest.NewRecorder()
	sseReq := httptest.NewRequest("GET", "/api/changes", nil)
	// Authenticate via cookie from x.client if needed; call changeStream directly after auth check.
	sseDone := make(chan struct{})
	go func() {
		defer close(sseDone)
		x.app.changeStream(rec, sseReq)
	}()
	time.Sleep(30 * time.Millisecond)
	x.app.BeginShutdown()
	select {
	case <-sseDone:
	case <-time.After(2 * time.Second):
		t.Fatal("BeginShutdown did not unblock changeStream SSE handler")
	}
}

func errorAs(err error, target **apiError) bool {
	if err == nil {
		return false
	}
	e, ok := err.(*apiError)
	if ok {
		*target = e
	}
	return ok
}

func strconvFormat(v int64) string {
	return json.Number(strings.TrimSpace(mustMarshalInt(v))).String()
}

func mustMarshalInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAuditFixesServeAssetETagAndCompression(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	// Disable auto-decompression on Transport so we inspect raw Content-Encoding.
	rawClient := &http.Client{Transport: &http.Transport{DisableCompression: true}}

	// Pre-compressed woff2 must NOT be gzipped even with Accept-Encoding: gzip, and must send ETag.
	req, _ := http.NewRequest("GET", x.server.URL+"/icons/fa-regular-400.woff2", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("woff2 status = %d", resp.StatusCode)
	}
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		t.Fatalf("expected woff2 not to be gzipped, got Content-Encoding=%q", ce)
	}
	if etag := resp.Header.Get("ETag"); etag == "" {
		t.Fatal("expected ETag header on woff2")
	}

	// Text/JS asset MUST be gzipped when Accept-Encoding: gzip, and support 304 via If-None-Match.
	reqJS, _ := http.NewRequest("GET", x.server.URL+"/script.js", nil)
	reqJS.Header.Set("Accept-Encoding", "gzip")
	respJS, err := rawClient.Do(reqJS)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, respJS.Body)
	respJS.Body.Close()
	if respJS.StatusCode != 200 {
		t.Fatalf("script.js status = %d", respJS.StatusCode)
	}
	if ce := respJS.Header.Get("Content-Encoding"); ce != "gzip" {
		t.Fatalf("expected Content-Encoding=gzip on script.js, got %q", ce)
	}
	etag := respJS.Header.Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header on script.js")
	}

	req304, _ := http.NewRequest("GET", x.server.URL+"/script.js", nil)
	req304.Header.Set("Accept-Encoding", "gzip")
	req304.Header.Set("If-None-Match", etag)
	resp304, err := rawClient.Do(req304)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp304.Body)
	resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified on If-None-Match %s, got %d", etag, resp304.StatusCode)
	}
}

func TestSQLiteMonthIndexParityAndInvalidation(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "monthidx.test")
	site, err := readSite(t.Context(), x.app.db, "monthidx.test")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -4)
	for _, ev := range []struct {
		off                                                 int64
		visitor, session, source, path, title, host, br, cc string
	}{
		{3600, "v1", "s1", "google.com", "/home", "Home", "monthidx.test", "Chrome", "US"},
		{7200, "v1", "s1", "google.com", "/docs", "Docs", "monthidx.test", "Chrome", "US"},
		{86400, "v2", "s2", "Direct", "/home", "Home", "docs.monthidx.test", "Firefox", "CN"},
		{172800, "v3", "s3", "github.com", "/pricing", "Pricing", "monthidx.test", "Safari", "DE"},
	} {
		if _, err := x.app.db.Exec(
			`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,title,referrer_source,user_id,session_visitor_id,session_id,browser,os,device,language,screen,country_code,region) VALUES(?,?,'pageview',?,?,?,?,?,?,?,?,'Linux','Desktop','en','1920x1080',?,'CA')`,
			site.ID, base.Unix()+ev.off, ev.host, ev.path, ev.title, ev.source, ev.visitor, ev.visitor, ev.session, ev.br, ev.cc,
		); err != nil {
			t.Fatal(err)
		}
	}

	rng, err := x.app.frozenRange(t.Context(), Range{From: base, To: base.AddDate(0, 0, 6)})
	if err != nil {
		t.Fatal(err)
	}
	x.app.monthIndex.mu.Lock()
	view, err := x.app.extendMonthIndex(t.Context(), nil, base.AddDate(0, 0, -10).Unix(), *rng.maxEventID)
	x.app.monthIndex.mu.Unlock()
	if err != nil || view == nil {
		t.Fatalf("extendMonthIndex failed: %v", err)
	}

	// Verify SQLite summary and parts served with populated monthIndex match SQLite SQL exactly.
	for _, rawQuery := range []string{"period=7d&interval=day", "period=7d&interval=day&country=US", "period=7d&interval=day&browser=Firefox"} {
		var s Summary
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites/monthidx.test/summary?"+rawQuery, nil, 200), &s); err != nil {
			t.Fatal(err)
		}
		q, _ := url.ParseQuery(rawQuery)
		rAt, err := parseRangeAt(q, site.Timezone, time.Unix(s.AsOf, 0))
		if err != nil {
			t.Fatal(err)
		}
		sqlOverview, err := x.app.rangeOverview(t.Context(), site.ID, rAt.asOf(time.Unix(s.AsOf, 0)), q)
		if err != nil {
			t.Fatal(err)
		}
		if s.Overview.Visitors != sqlOverview.Visitors || s.Overview.Visits != sqlOverview.Visits || s.Overview.Pageviews != sqlOverview.Pageviews {
			t.Fatalf("%s: monthIndex summary %+v != SQL %+v", rawQuery, s.Overview, sqlOverview)
		}

		partsRaw := x.call(t, "GET", "/api/sites/monthidx.test/parts?"+rawQuery+"&parts=countries,regions,sources,browsers,pageVisitors,titles,hostnames", nil, 200)
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(partsRaw, &parts); err != nil {
			t.Fatal(err)
		}
		var countries []Row
		_ = json.Unmarshal(parts["countries"], &countries)
		wantCountries, err := x.app.rows(t.Context(), site.ID, rAt, q, "country_code", false, false)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(countries, wantCountries) {
			t.Fatalf("%s: countries %+v != SQL %+v", rawQuery, countries, wantCountries)
		}
	}

	// Clearing site events must invalidate monthIndex immediately and drop old counts.
	x.call(t, "POST", "/api/sites/monthidx.test/clear", map[string]string{"confirmation": "monthidx.test"}, 200)
	if v := x.app.monthIndex.view.Load(); v != nil {
		t.Fatal("expected monthIndex view to be cleared on clearSiteEvents")
	}
	var afterClear Summary
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/monthidx.test/summary?period=7d&interval=day", nil, 200), &afterClear); err != nil {
		t.Fatal(err)
	}
	if afterClear.Overview.Pageviews != 0 || afterClear.Overview.Visitors != 0 {
		t.Fatalf("expected zero metrics after clear, got %+v", afterClear.Overview)
	}
}

func TestShardedRecentEventsConcurrency(t *testing.T) {
	re := newRecentEvents()
	var wg sync.WaitGroup
	now := int64(1700000000)
	for g := range 8 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 200 {
				key := strconvFormat(int64(worker)) + ":" + strconvFormat(int64(i))
				if !re.claim(key, now) {
					t.Errorf("first claim failed for %s", key)
				}
				if re.claim(key, now) {
					t.Errorf("duplicate claim succeeded for %s", key)
				}
				re.release(key)
				if !re.claim(key, now) {
					t.Errorf("re-claim after release failed for %s", key)
				}
			}
		}(g)
	}
	wg.Wait()
	re.clear()
	if !re.claim("0:0", now) {
		t.Fatal("expected claim to succeed after clear")
	}
}
