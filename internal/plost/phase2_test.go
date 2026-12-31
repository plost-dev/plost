package plost

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
)

func createTestAPIKey(t *testing.T, x *testApp, domain, name string) string {
	t.Helper()
	raw := x.call(t, "POST", "/api/api-keys", map[string]any{
		"domain": domain,
		"name":   name,
	}, 200)
	var resp struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Key == "" {
		t.Fatalf("failed to create API key: %s (%v)", string(raw), err)
	}
	return resp.Key
}

func doBearer(t *testing.T, method, url, token string, body []byte, contentType string) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, b
}

func TestPhase2V1PagesTopBadgeAndOpenAPI(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	x.event(t, "example.com", "visitor-1111", "/docs")
	x.event(t, "example.com", "visitor-2222", "/docs")
	x.event(t, "example.com", "visitor-3333", "/pricing")

	key := createTestAPIKey(t, x, "example.com", "reader")

	// /api/v1/pages single path counter
	code, _, body := doBearer(t, "GET", x.server.URL+"/api/v1/pages?path=/docs&period=today", key, nil, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/pages?path=/docs status %d: %s", code, string(body))
	}
	var pageResp struct {
		Path      string `json:"path"`
		Pageviews int64  `json:"pageviews"`
		Visitors  int64  `json:"visitors"`
		Visits    int64  `json:"visits"`
	}
	if err := json.Unmarshal(body, &pageResp); err != nil {
		t.Fatal(err)
	}
	if pageResp.Path != "/docs" || pageResp.Pageviews != 2 || pageResp.Visitors != 2 {
		t.Fatalf("unexpected single page stats: %+v", pageResp)
	}

	// /api/v1/pages list + limit
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/pages?period=today&limit=1", key, nil, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/pages status %d: %s", code, string(body))
	}
	var listResp struct {
		Rows []Row `json:"rows"`
	}
	if err := json.Unmarshal(body, &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Rows) != 1 || listResp.Rows[0].Name != "/docs" || listResp.Rows[0].Value != 2 {
		t.Fatalf("unexpected pages list: %+v", listResp.Rows)
	}

	// /api/v1/top
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/top?dimension=pages&period=30d&limit=5", key, nil, "")
	if code != 200 {
		t.Fatalf("GET /api/v1/top status %d: %s", code, string(body))
	}
	if err := json.Unmarshal(body, &listResp); err != nil || len(listResp.Rows) != 2 {
		t.Fatalf("unexpected top rows: %+v (%v)", listResp.Rows, err)
	}
	code, _, _ = doBearer(t, "GET", x.server.URL+"/api/v1/top?dimension=bogus", key, nil, "")
	if code != 400 {
		t.Fatalf("expected 400 for invalid dimension, got %d", code)
	}

	// /api/v1/badge.svg on private site must not leak without Bearer token
	code, _, _ = doBearer(t, "GET", x.server.URL+"/api/v1/badge.svg?site=example.com", "", nil, "")
	if code != 404 {
		t.Fatalf("expected 404 for private site badge without Bearer, got %d", code)
	}

	// Private site badge with Bearer + label XSS escaping check
	code, hdr, body := doBearer(t, "GET", x.server.URL+"/api/v1/badge.svg?metric=visitors&period=today&label=%3Cscript%3Ealert(1)%3C/script%3E", key, nil, "")
	if code != 200 {
		t.Fatalf("expected 200 for Bearer badge, got %d: %s", code, string(body))
	}
	if ct := hdr.Get("Content-Type"); !strings.Contains(ct, "image/svg+xml") {
		t.Fatalf("unexpected Content-Type: %s", ct)
	}
	svg := string(body)
	if strings.Contains(svg, "<script>") || !strings.Contains(svg, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("badge SVG did not escape label cleanly: %s", svg)
	}

	// Make site public and fetch public badge without token
	x.call(t, "PUT", "/api/sites/example.com/settings", map[string]any{
		"name":     "Example",
		"domain":   "example.com",
		"timezone": "Etc/UTC",
		"public":   true,
	}, 200)
	code, hdr, body = doBearer(t, "GET", x.server.URL+"/api/v1/badge.svg?site=example.com&metric=pageviews&period=today", "", nil, "")
	if code != 200 || !strings.Contains(string(body), ">3<") {
		t.Fatalf("unexpected public badge (%d, %s): %s", code, hdr.Get("Cache-Control"), string(body))
	}

	// /api/v1/openapi.json documents all new v1 paths
	code, _, body = doBearer(t, "GET", x.server.URL+"/api/v1/openapi.json", "", nil, "")
	if code != 200 {
		t.Fatalf("openapi status %d", code)
	}
	var spec struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/api/v1/stats", "/api/v1/metrics", "/api/v1/pages", "/api/v1/top", "/api/v1/badge.svg", "/api/v1/mcp"} {
		if _, ok := spec.Paths[p]; !ok {
			t.Errorf("openapi missing path %s", p)
		}
	}
}

func TestPhase2MCPEndpoint(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "mcp")
	x.setup(t)
	x.addSite(t, "alpha.example")
	x.addSite(t, "beta.example")
	x.event(t, "alpha.example", "alpha-user-1", "/alpha-home")
	x.event(t, "beta.example", "beta-user-1", "/secret-beta")

	key := createTestAPIKey(t, x, "alpha.example", "mcp-client")

	// Missing Bearer must return 401
	code, _, _ := doBearer(t, "POST", x.server.URL+"/api/v1/mcp", "", []byte(`{"jsonrpc":"2.0","id":1,"method":"ping"}`), "application/json")
	if code != 401 {
		t.Fatalf("expected 401 without Bearer, got %d", code)
	}

	// Verify initialize without X-Plost-Request or Origin (CSRF exemption for external Bearer MCP clients)
	callMCP := func(payload string) (int, map[string]any) {
		t.Helper()
		status, _, body := doBearer(t, "POST", x.server.URL+"/api/v1/mcp", key, []byte(payload), "application/json")
		if status != 200 {
			return status, nil
		}
		var out map[string]any
		if len(body) > 0 {
			if err := json.Unmarshal(body, &out); err != nil {
				t.Fatalf("invalid JSON-RPC response: %s (%v)", string(body), err)
			}
		}
		return status, out
	}

	code, res := callMCP(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if code != 200 || res["result"] == nil {
		t.Fatalf("initialize failed: %d %+v", code, res)
	}

	code, _ = callMCP(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	if code != 202 {
		t.Fatalf("expected 202 for notification, got %d", code)
	}

	code, res = callMCP(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if code != 200 {
		t.Fatalf("tools/list failed: %d", code)
	}
	toolsJSON, _ := json.Marshal(res["result"])
	for _, toolName := range []string{"plost_get_summary", "plost_get_top", "plost_get_health"} {
		if !strings.Contains(string(toolsJSON), toolName) {
			t.Errorf("tools/list missing %s", toolName)
		}
	}

	// Tool call returns alpha.example summary, never beta.example
	code, res = callMCP(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"plost_get_summary","arguments":{"period":"today"}}}`)
	if code != 200 || res["error"] != nil {
		t.Fatalf("plost_get_summary failed: %+v", res)
	}
	summaryBytes, _ := json.Marshal(res["result"])
	if !strings.Contains(string(summaryBytes), "alpha.example") || strings.Contains(string(summaryBytes), "beta.example") {
		t.Fatalf("unexpected summary payload: %s", string(summaryBytes))
	}

	// Attempting to pass another site's domain in tool arguments must be rejected
	code, res = callMCP(`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"plost_get_top","arguments":{"dimension":"pages","domain":"beta.example"}}}`)
	if code != 200 || res["error"] == nil {
		t.Fatalf("expected cross-site JSON-RPC error, got: %+v", res)
	}

	// Health tool returns site check structure cleanly
	code, res = callMCP(`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"plost_get_health","arguments":{}}}`)
	if code != 200 || res["error"] != nil {
		t.Fatalf("plost_get_health failed: %+v", res)
	}
}

func TestPhase2SystemStatusAndPageServing(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "status.example")
	x.event(t, "status.example", "v-11111111", "/")
	x.event(t, "status.example", "v-22222222", "/about")

	// Unauthenticated request to /api/system/status must fail with 401
	code, _, _ := doBearer(t, "GET", x.server.URL+"/api/system/status", "", nil, "")
	if code != 401 {
		t.Fatalf("expected 401 for unauthenticated /api/system/status, got %d", code)
	}

	raw := x.call(t, "GET", "/api/system/status", nil, 200)
	var status struct {
		Version          string `json:"version"`
		Engine           string `json:"engine"`
		GoVersion        string `json:"goVersion"`
		UptimeSeconds    int64  `json:"uptimeSeconds"`
		MemoryAllocBytes int64  `json:"memoryAllocBytes"`
		Goroutines       int    `json:"goroutines"`
		DBSizeBytes      int64  `json:"dbSizeBytes"`
		SiteCount        int64  `json:"siteCount"`
		EventCount       int64  `json:"eventCount"`
		QueueCapacity    int    `json:"queueCapacity"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	if status.Engine == "" || status.GoVersion == "" || status.Goroutines <= 0 || status.MemoryAllocBytes <= 0 || status.SiteCount != 1 || status.EventCount != 2 || status.QueueCapacity != 1024 {
		t.Fatalf("unexpected system status payload: %+v", status)
	}

	// Page whitelist check
	resp, err := x.client.Get(x.server.URL + "/settings/system")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 for /settings/system, got %d", resp.StatusCode)
	}
}

func TestPhase2TrendAnnotations(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "pulse")
	x.setup(t)
	x.addSite(t, "notes.example")

	// Validation checks
	x.call(t, "POST", "/api/sites/notes.example/annotations", map[string]any{"date": "2026-99-99", "note": "bad"}, 400)
	x.call(t, "POST", "/api/sites/notes.example/annotations", map[string]any{"date": "2026-12-01", "note": strings.Repeat("a", 141)}, 400)

	raw := x.call(t, "POST", "/api/sites/notes.example/annotations", map[string]any{
		"date": "2026-12-01",
		"note": "v2.0 launch",
	}, 200)
	var createResp struct {
		Annotation struct {
			ID   string `json:"id"`
			Date string `json:"date"`
			Note string `json:"note"`
		} `json:"annotation"`
		Annotations []siteAnnotation `json:"annotations"`
	}
	if err := json.Unmarshal(raw, &createResp); err != nil || createResp.Annotation.ID == "" || len(createResp.Annotations) != 1 {
		t.Fatalf("unexpected create annotation response: %s (%v)", string(raw), err)
	}

	// Private site blocks unauthenticated annotation reads
	code, _, _ := doBearer(t, "GET", x.server.URL+"/api/sites/notes.example/annotations", "", nil, "")
	if code != 401 {
		t.Fatalf("expected 401 on private site annotations, got %d", code)
	}

	// Enable share link -> unauthenticated read succeeds on /api/share/{token}/annotations
	rawShare := x.call(t, "POST", "/api/sites/notes.example/shares", map[string]any{"name": "public"}, 200)
	var share struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rawShare, &share)
	code, _, shareBody := doBearer(t, "GET", x.server.URL+"/api/share/"+share.Token+"/annotations", "", nil, "")
	if code != 200 || !strings.Contains(string(shareBody), "v2.0 launch") {
		t.Fatalf("unexpected shared annotations (%d): %s", code, string(shareBody))
	}

	// Delete annotation
	x.call(t, "DELETE", "/api/sites/notes.example/annotations/"+createResp.Annotation.ID, nil, 200)
	// Add another and verify deleteSite cleans settings key
	x.call(t, "POST", "/api/sites/notes.example/annotations", map[string]any{"date": "2026-12-02", "note": "cleanup check"}, 200)
	siteID := x.siteID(t, "notes.example")
	x.call(t, "DELETE", "/api/sites/notes.example", map[string]any{"confirmation": "notes.example"}, 200)
	var leftover int
	_ = x.app.db.QueryRow("SELECT count(*) FROM settings WHERE key=?", siteAnnotationsKey(siteID)).Scan(&leftover)
	if leftover != 0 {
		t.Fatalf("expected site_annotations setting cleaned up on site delete, found %d", leftover)
	}
}

func TestPhase2CSVImport(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "import")
	x.setup(t)
	x.addSite(t, "csv.example")

	csvPayload := strings.Join([]string{
		"timestamp,pathname,referrer,country,browser,os,device,visitor",
		"2026-12-01T10:00:00Z,/hello,https://google.com/search?q=plost,US,Chrome,macOS,Desktop,vis-aaaa1111",
		"2026-12-01T10:05:00Z,https://csv.example/pricing,https://news.ycombinator.com/,DE,Firefox,Linux,Desktop,vis-bbbb2222",
		"not-a-timestamp,/ignored,,,,,Desktop,vis-cccc3333",
	}, "\n")

	// Import via JSON endpoint
	raw := x.call(t, "POST", "/api/import/csv", map[string]any{
		"domain": "csv.example",
		"csv":    csvPayload,
	}, 200)
	var res struct {
		Imported        int64 `json:"imported"`
		AlreadyImported int64 `json:"alreadyImported"`
		Skipped         int64 `json:"skipped"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.AlreadyImported != 0 || res.Skipped != 1 {
		t.Fatalf("unexpected CSV import result: %+v", res)
	}

	// Re-importing via multipart/form-data must be 100% idempotent
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("domain", "csv.example")
	part, err := mw.CreateFormFile("file", "export.csv")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte("\xef\xbb\xbf" + csvPayload))
	_ = mw.Close()

	req, err := http.NewRequest("POST", x.server.URL+"/api/import/csv", &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Plost-Request", "1")
	req.Header.Set("Origin", x.server.URL)
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	rawAgain, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("multipart CSV upload status %d: %s", resp.StatusCode, string(rawAgain))
	}
	if err := json.Unmarshal(rawAgain, &res); err != nil {
		t.Fatal(err)
	}
	if res.Imported != 0 || res.AlreadyImported != 2 || res.Skipped != 1 {
		t.Fatalf("expected idempotent re-import, got: %+v", res)
	}

	// Verify report shows imported events
	repRaw := x.call(t, "GET", "/api/sites/csv.example/report?period=all", nil, 200)
	var rep Report
	if err := json.Unmarshal(repRaw, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Overview.Pageviews != 2 || rep.Overview.Visitors != 2 {
		t.Fatalf("unexpected report totals after CSV import: %+v", rep.Overview)
	}
}
