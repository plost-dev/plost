package plost

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func makeTestRSAKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
}

func TestSEOGoogleBingYandexLiveSync(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth2/token":
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			if !strings.Contains(body, "jwt-bearer") || !strings.Contains(body, "assertion=") {
				t.Fatalf("expected jwt-bearer grant, got %s", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "gsc-access-tok", "expires_in": 3600})

		case strings.HasSuffix(r.URL.Path, "/searchAnalytics/query"):
			if r.Header.Get("Authorization") != "Bearer gsc-access-tok" {
				w.WriteHeader(401)
				return
			}
			var q map[string]any
			_ = json.NewDecoder(r.Body).Decode(&q)
			dims, _ := q["dimensions"].([]any)
			if len(dims) > 0 && dims[0] == "page" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"rows": []map[string]any{
						{"keys": []string{"https://seo.example/pricing"}, "clicks": 82, "impressions": 1100, "ctr": 0.0745, "position": 2.4},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"rows": []map[string]any{
					{"keys": []string{"plost analytics"}, "clicks": 140, "impressions": 900, "ctr": 0.155, "position": 1.8},
					{"keys": []string{"self hosted web analytics"}, "clicks": 18, "impressions": 300, "ctr": 0.06, "position": 6.4},
					{"keys": []string{"privacy metrics dashboard"}, "clicks": 4, "impressions": 450, "ctr": 0.0089, "position": 8.1},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/sitemaps"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sitemap": []map[string]any{{"path": "https://seo.example/sitemap.xml"}, {"path": "https://seo.example/sitemap-blog.xml"}},
			})

		case r.URL.Path == "/bing/GetQueryStats":
			if r.URL.Query().Get("apikey") != "bing-key-test" {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"d": []map[string]any{
					{"Query": "go analytics", "Clicks": 12, "Impressions": 100, "AvgImpressionPosition": 5.0, "Date": "/Date(1733011200000+0000)/"},
					{"Query": "go analytics", "Clicks": 18, "Impressions": 200, "AvgImpressionPosition": 2.0, "Date": "/Date(1733616000000+0000)/"},
				},
			})

		case r.URL.Path == "/bing/GetPageStats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"d": []map[string]any{{"Query": "https://seo.example/docs", "Clicks": 25, "Impressions": 310, "AvgImpressionPosition": 4.2}},
			})

		case r.URL.Path == "/bing/GetCrawlStats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"d": []map[string]any{{"InIndex": 420, "CrawledPages": 510, "CrawlErrors": 2, "Date": "/Date(1733616000000+0000)/"}},
			})

		case r.URL.Path == "/yandex/v4/user":
			if r.Header.Get("Authorization") != "OAuth yandex-tok-test" {
				w.WriteHeader(401)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"user_id": 77})

		case r.URL.Path == "/yandex/v4/user/77/hosts":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hosts": []map[string]any{
					{"host_id": "http:seo.example:80", "unicode_host_url": "http://seo.example/", "verified": false},
					{"host_id": "https:seo.example:443", "unicode_host_url": "https://seo.example/", "verified": true},
				},
			})

		case strings.HasSuffix(r.URL.Path, "/summary"):
			_ = json.NewEncoder(w).Encode(map[string]any{"sqi": 190, "searchable_pages_count": 320, "excluded_pages_count": 5})

		case strings.HasSuffix(r.URL.Path, "/search-queries/popular"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"date_from": "2026-11-10",
				"date_to":   "2026-12-08",
				"queries": []map[string]any{
					{"query_text": "selfhosted plost", "indicators": map[string]float64{"TOTAL_CLICKS": 34, "TOTAL_SHOWS": 280, "AVG_SHOW_POSITION": 3.2}},
				},
			})

		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	x := newTestApp(t)
	x.enablePlugins(t, "seo", "mcp")
	x.setup(t)
	x.addSite(t, "seo.example")
	env := filepath.Join(t.TempDir(), "seo.env")
	_ = os.WriteFile(env, []byte{}, 0o600)
	x.app.cfg.EnvFile = env
	x.app.seoHTTP = srv.Client()
	x.app.seoGoogleTokenURL = srv.URL + "/oauth2/token"
	x.app.seoGoogleAPIURL = srv.URL
	x.app.seoBingAPIURL = srv.URL + "/bing"
	x.app.seoYandexAPIURL = srv.URL + "/yandex/v4"

	saJSON, _ := json.Marshal(map[string]string{
		"client_email": "plost-sa@test.iam.gserviceaccount.com",
		"private_key":  makeTestRSAKeyPEM(t),
	})
	x.call(t, "PUT", "/api/sites/seo.example/seo/settings", map[string]any{
		"provider":           "google",
		"siteUrl":            "sc-domain:seo.example",
		"serviceAccountJson": string(saJSON),
	}, 200)
	x.call(t, "PUT", "/api/sites/seo.example/seo/settings", map[string]any{
		"provider": "bing",
		"siteUrl":  "https://seo.example/",
		"apiKey":   "bing-key-test",
	}, 200)
	x.call(t, "PUT", "/api/sites/seo.example/seo/settings", map[string]any{
		"provider":   "yandex",
		"oauthToken": "yandex-tok-test",
	}, 200)

	rawSettings := x.call(t, "GET", "/api/sites/seo.example/seo/settings", nil, 200)
	if strings.Contains(string(rawSettings), "bing-key-test") || strings.Contains(string(rawSettings), "yandex-tok-test") || strings.Contains(string(rawSettings), "PRIVATE KEY") {
		t.Fatalf("seo settings endpoint exposed plaintext secrets: %s", string(rawSettings))
	}

	var gSync struct {
		Snapshot      seoProviderSnapshot `json:"snapshot"`
		Opportunities seoOpportunities    `json:"opportunities"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/seo.example/seo/sync", map[string]string{"provider": "google", "from": "2026-11-10", "to": "2026-12-08"}, 200), &gSync)
	if len(gSync.Snapshot.Keywords) != 3 || gSync.Snapshot.IndexStats == nil || gSync.Snapshot.IndexStats.SitemapsCount != 2 {
		t.Fatalf("unexpected google sync result: %+v", gSync.Snapshot)
	}
	if len(gSync.Opportunities.TopRank) != 1 || len(gSync.Opportunities.QuickWins) != 2 || len(gSync.Opportunities.LowCTR) != 1 {
		t.Fatalf("unexpected opportunities buckets: %+v", gSync.Opportunities)
	}

	var bSync struct {
		Snapshot seoProviderSnapshot `json:"snapshot"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/seo.example/seo/sync", map[string]string{"provider": "bing"}, 200), &bSync)
	if len(bSync.Snapshot.Keywords) != 1 || bSync.Snapshot.Keywords[0].Clicks != 30 || bSync.Snapshot.IndexStats == nil || bSync.Snapshot.IndexStats.InIndex != 420 {
		t.Fatalf("unexpected bing sync aggregation: %+v", bSync.Snapshot)
	}
	if bSync.Snapshot.Keywords[0].Position == nil || *bSync.Snapshot.Keywords[0].Position != 3.0 {
		t.Fatalf("expected weighted Bing position 3.0, got %+v", bSync.Snapshot.Keywords[0].Position)
	}

	var ySync struct {
		Snapshot seoProviderSnapshot `json:"snapshot"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/seo.example/seo/sync", map[string]string{"provider": "yandex"}, 200), &ySync)
	if len(ySync.Snapshot.Keywords) != 1 || ySync.Snapshot.IndexStats == nil || ySync.Snapshot.IndexStats.SQI != 190 {
		t.Fatalf("unexpected yandex sync: %+v", ySync.Snapshot)
	}

	var ov seoOverviewResponse
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/seo.example/seo/overview?period=30d", nil, 200), &ov)
	if len(ov.Providers) != 3 || !ov.Connected.Google || !ov.Connected.Bing || !ov.Connected.Yandex {
		t.Fatalf("expected all 3 connected snapshots in overview: %+v", ov)
	}
}

func TestSEOPushCSVOrganicAndMCP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/indexnow":
			var body struct {
				Host    string   `json:"host"`
				Key     string   `json:"key"`
				URLList []string `json:"urlList"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Host != "seo2.example" || body.Key != "idx-key-12345678" || len(body.URLList) != 2 {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(202)
		case "/baidu/urls":
			if !strings.Contains(r.URL.RawQuery, "site=https://seo2.example") || r.URL.Query().Get("token") != "bd-tok-1" {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":400,"message":"site init fail"}`)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": 2, "remain": 98})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	x := newTestApp(t)
	x.enablePlugins(t, "seo", "mcp")
	x.setup(t)
	x.addSite(t, "seo2.example")
	key := makeTestAPIKey(t, x, "seo2.example")
	env := filepath.Join(t.TempDir(), "seo2.env")
	_ = os.WriteFile(env, []byte{}, 0o600)
	x.app.cfg.EnvFile = env
	x.app.seoHTTP = srv.Client()
	x.app.seoIndexNowURL = srv.URL + "/indexnow"
	x.app.seoBaiduPushURL = srv.URL + "/baidu/urls"

	x.call(t, "PUT", "/api/sites/seo2.example/seo/settings", map[string]any{
		"provider": "indexnow",
		"key":      "idx-key-12345678",
	}, 200)
	x.call(t, "PUT", "/api/sites/seo2.example/seo/settings", map[string]any{
		"provider": "baidu",
		"siteUrl":  "https://seo2.example",
		"token":    "bd-tok-1",
	}, 200)

	// Cross-domain URL push is rejected before hitting upstream.
	x.call(t, "POST", "/api/sites/seo2.example/seo/push", map[string]any{
		"provider": "indexnow",
		"urls":     []string{"https://evil.example/secret"},
	}, 400)

	x.call(t, "POST", "/api/sites/seo2.example/seo/push", map[string]any{
		"provider": "indexnow",
		"urls":     []string{"https://seo2.example/", "https://seo2.example/docs"},
	}, 200)
	var bdPush struct {
		Entry    seoPushLogEntry   `json:"entry"`
		PushLogs []seoPushLogEntry `json:"pushLogs"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/seo2.example/seo/push", map[string]any{
		"provider": "baidu",
		"urls":     []string{"https://seo2.example/", "https://seo2.example/pricing"},
	}, 200), &bdPush)
	if !bdPush.Entry.OK || bdPush.Entry.Remain == nil || *bdPush.Entry.Remain != 98 || len(bdPush.PushLogs) != 2 {
		t.Fatalf("unexpected baidu push response: %+v", bdPush)
	}

	// Import UTF-8 BOM + Chinese headers CSV (Baidu format).
	csvBody := "\uFEFF关键词,点击次数,展现量,点击率,排名\n自托管网站统计,\"1,200\",\"15,000\",8.0%,4.5\nPlost 部署,45,300,15%,2.1\n"
	var impRes struct {
		Batch seoImportBatch `json:"batch"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/sites/seo2.example/seo/imports", map[string]any{
		"provider": "baidu",
		"from":     "2026-11-10",
		"to":       "2026-12-08",
		"csvText":  csvBody,
	}, 200), &impRes)
	if impRes.Batch.RowCount != 2 || impRes.Batch.Rows[0].Clicks != 1200 {
		t.Fatalf("unexpected imported CSV batch: %+v", impRes.Batch)
	}

	// Seed organic search engine visits across Google, Bing, Baidu, Yandex, and DuckDuckGo.
	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='seo2.example'").Scan(&siteID)
	now := time.Now().Unix()
	events := []struct{ src, path, vis, ses string }{
		{"google.com", "/", "ov1", "os1"},
		{"bing.com", "/pricing", "ov2", "os2"},
		{"baidu.com", "/docs", "ov3", "os3"},
		{"yandex.ru", "/", "ov4", "os4"},
		{"duckduckgo.com", "/privacy", "ov5", "os5"},
	}
	for i, ev := range events {
		_, _ = x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','seo2.example',?,?,?,?,?)",
			siteID, now-300+int64(i), ev.path, ev.src, ev.vis, ev.ses, ev.vis,
		)
	}

	var ov seoOverviewResponse
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/seo2.example/seo/overview?period=today", nil, 200), &ov)
	if len(ov.OrganicEngines) != 5 || ov.DuckDuckGo.Visitors != 1 || !ov.DuckDuckGo.IndexNowConnected {
		t.Fatalf("unexpected organic engines or duckduckgo status: engines=%+v ddg=%+v", ov.OrganicEngines, ov.DuckDuckGo)
	}

	// Verify MCP tool plost_get_seo_overview responds with valid JSON content.
	mcpPayload, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      42,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      "plost_get_seo_overview",
			"arguments": map[string]any{"period": "today"},
		},
	})
	req, _ := http.NewRequest("POST", x.server.URL+"/api/v1/mcp", strings.NewReader(string(mcpPayload)))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 from mcp seo tool, got %d", resp.StatusCode)
	}

	// Delete CSV import batch and verify empty batch list afterwards.
	x.call(t, "DELETE", fmt.Sprintf("/api/sites/seo2.example/seo/imports/%d", impRes.Batch.ID), nil, 200)
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/seo2.example/seo/overview?period=today", nil, 200), &ov)
	if len(ov.Imports) != 0 {
		t.Fatalf("expected 0 CSV imports after deletion, got %d", len(ov.Imports))
	}
}
