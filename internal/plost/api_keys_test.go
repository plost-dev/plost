package plost

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestAPIKeys(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	x.addSite(t, "other.com")
	x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "example.com", "name": " "}, 400)
	x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "missing.com", "name": "Blog"}, 404)
	var created struct {
		Key string `json:"key"`
	}
	json.Unmarshal(x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "example.com", "name": "Blog"}, 200), &created)
	if !strings.HasPrefix(created.Key, "plst_") || len(created.Key) != 53 {
		t.Fatalf("key format: %q", created.Key)
	}
	stats := func(key, query string) int {
		req, _ := http.NewRequest("GET", x.server.URL+"/api/v1/stats"+query, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp := mustDo(t, x.client, req)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := stats(created.Key, "?period=live"); code != 200 {
		t.Fatalf("key read: %d", code)
	}
	if code := stats(created.Key, "?domain=other.com"); code != 403 {
		t.Fatalf("key scope: %d", code)
	}
	var list struct {
		Keys []struct {
			ID         int64  `json:"id"`
			Domain     string `json:"domain"`
			Hint       string `json:"hint"`
			LastUsedAt int64  `json:"lastUsedAt"`
		} `json:"keys"`
	}
	body := x.call(t, "GET", "/api/api-keys", nil, 200)
	json.Unmarshal(body, &list)
	if len(list.Keys) != 1 || list.Keys[0].Domain != "example.com" || list.Keys[0].Hint != created.Key[49:] || list.Keys[0].LastUsedAt == 0 {
		t.Fatalf("list: %s", body)
	}
	if strings.Contains(string(body), created.Key) {
		t.Fatal("list returned the full key")
	}
	x.call(t, "DELETE", "/api/api-keys/"+strconv.FormatInt(list.Keys[0].ID, 10), nil, 200)
	if code := stats(created.Key, ""); code != 401 {
		t.Fatalf("deleted key still works: %d", code)
	}

	// Verify read / ingest / invalid scopes.
	x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "example.com", "name": "Bad", "scope": "admin"}, 400)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "revenue", "action": "install"}, 200)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "bots", "action": "install"}, 200)

	var readKey, ingestKey struct {
		Key   string `json:"key"`
		Scope string `json:"scope"`
	}
	json.Unmarshal(x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "example.com", "name": "Reader", "scope": "read"}, 200), &readKey)
	json.Unmarshal(x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "example.com", "name": "Worker", "scope": "ingest"}, 200), &ingestKey)
	if readKey.Scope != "read" || ingestKey.Scope != "ingest" {
		t.Fatalf("unexpected scopes: read=%q ingest=%q", readKey.Scope, ingestKey.Scope)
	}
	postIngest := func(key, path, payload string) int {
		req, _ := http.NewRequest("POST", x.server.URL+path, strings.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp := mustDo(t, x.client, req)
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := stats(readKey.Key, "?period=live"); code != 200 {
		t.Fatalf("read key rejected on stats: %d", code)
	}
	if code := postIngest(readKey.Key, "/api/v1/bot-hit", `{"ua":"GPTBot/1.0","path":"/"}`); code != 403 {
		t.Fatalf("read key allowed on bot-hit: %d", code)
	}
	if code := postIngest(readKey.Key, "/api/v1/revenue", `{"amount":10,"currency":"USD"}`); code != 403 {
		t.Fatalf("read key allowed on revenue: %d", code)
	}
	if code := stats(ingestKey.Key, "?period=live"); code != 403 {
		t.Fatalf("ingest key allowed on stats: %d", code)
	}
	if code := postIngest(ingestKey.Key, "/api/v1/bot-hit", `{"ua":"GPTBot/1.0","path":"/"}`); code != 200 {
		t.Fatalf("ingest key rejected on bot-hit: %d", code)
	}
	if code := postIngest(ingestKey.Key, "/api/v1/revenue", `{"amount":10,"currency":"USD"}`); code != 200 {
		t.Fatalf("ingest key rejected on revenue: %d", code)
	}
	reqBadge, _ := http.NewRequest("GET", x.server.URL+"/api/v1/badge.svg", nil)
	reqBadge.Header.Set("Authorization", "Bearer "+ingestKey.Key)
	respBadge := mustDo(t, x.client, reqBadge)
	respBadge.Body.Close()
	if respBadge.StatusCode != 403 {
		t.Fatalf("ingest key allowed on badge: %d", respBadge.StatusCode)
	}
	reqMetrics, _ := http.NewRequest("GET", x.server.URL+"/api/v1/metrics?from=0&to=100", nil)
	reqMetrics.Header.Set("Authorization", "Bearer "+ingestKey.Key)
	respMetrics := mustDo(t, x.client, reqMetrics)
	respMetrics.Body.Close()
	if respMetrics.StatusCode != 403 {
		t.Fatalf("ingest key allowed on metrics: %d", respMetrics.StatusCode)
	}

	x.call(t, "POST", "/api/logout", nil, 200)
	x.call(t, "GET", "/api/api-keys", nil, 401)
}
