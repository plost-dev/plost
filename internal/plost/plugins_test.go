package plost

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func (x *testApp) enablePlugins(t *testing.T, names ...string) {
	t.Helper()
	p := pluginConfig{Enabled: map[string]bool{}}
	for _, name := range names {
		if _, ok := pluginCatalog[name]; !ok {
			t.Fatal("unknown plugin", name)
		}
		p.Enabled[name] = true
	}
	raw, _ := json.Marshal(p)
	if err := x.app.setSetting(t.Context(), pluginSetting, string(raw)); err != nil {
		t.Fatal(err)
	}
	x.app.loadPlugins(t.Context())
}

func TestOptionalPlugins(t *testing.T) {
	x := newTestApp(t)
	x.call(t, "GET", "/api/plugins", nil, 401)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "ai", "enabled": true}, 401)
	x.setup(t)
	x.addSite(t, "a.example")
	x.addSite(t, "b.example")
	for name := range pluginCatalog {
		if x.app.plugin(name, 0) {
			t.Fatal(name)
		}
	}
	x.call(t, "GET", "/api/plugins", nil, 200)
	put := func(name, domain string, on bool, status int) {
		t.Helper()
		x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": name, "domain": domain, "enabled": on}, status)
	}
	put("unknown", "", true, 400)
	put("maps", "a.example", true, 400)
	put("product", "a.example", true, 409)
	for _, path := range []string{"goals", "annotations", "vitals", "ai-bots", "seo/overview", "revenue", "journeys", "anomalies", "ai-insights"} {
		x.call(t, "GET", "/api/sites/a.example/"+path, nil, 404)
	}
	x.call(t, "GET", "/api/sites/a.example/summary", nil, 200)
	put("product", "", true, 409)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "product", "action": "install"}, 200)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "product", "action": "install"}, 409)
	put("product", "a.example", false, 200)
	x.app.loadPlugins(t.Context())
	x.call(t, "GET", "/api/sites/a.example/goals", nil, 404)
	x.call(t, "GET", "/api/sites/b.example/goals", nil, 200)
	put("product", "", false, 200)
	x.call(t, "GET", "/api/sites/b.example/goals", nil, 404)
	put("product", "", true, 200)
	x.call(t, "GET", "/api/sites/a.example/goals", nil, 404)
	put("product", "a.example", true, 200)
	x.call(t, "GET", "/api/sites/a.example/goals", nil, 200)
	site, err := readSite(t.Context(), x.app.db, "a.example")
	if err != nil {
		t.Fatal(err)
	}
	if x.app.mcpToolEnabled(site.ID, "plost_get_revenue") {
		t.Fatal("disabled MCP tool")
	}
	x.call(t, "PUT", "/api/sites/a.example/share", map[string]bool{"enabled": true}, 200)
	var slug string
	if err = x.app.db.QueryRow("SELECT slug FROM shared_links WHERE site_id=?", site.ID).Scan(&slug); err != nil {
		t.Fatal(err)
	}
	put("product", "a.example", false, 200)
	x.call(t, "GET", "/api/share/"+slug+"/goals", nil, 404)
	x.call(t, "GET", "/api/share/"+slug+"/summary", nil, 200)
	x.call(t, "PUT", "/api/plugins", map[string]any{"plugin": "product", "action": "uninstall"}, 200)
	x.app.loadPlugins(t.Context())
	if _, ok := x.app.plugins.Load().Enabled["product"]; ok {
		t.Fatal("still installed")
	}
	x.call(t, "GET", "/api/sites/b.example/goals", nil, 404)
}

func TestOnlineStreak(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "one.example")
	s, err := readSite(t.Context(), x.app.db, "one.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, mins := range []int64{10, 9, 8, 7, 6, 2, 1, 0} {
		_, err = x.app.db.Exec("INSERT INTO site_check_results(site_id,target_url,checked_at,ok,status,duration_ms,error,check_version) VALUES(?,?,?,?,?,?,?,?)", s.ID, "https://one.example/", now.Unix()-60*mins, mins != 8, 200, 80, "", 1)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, offset := range []int64{0, 180} {
		u, err := x.app.siteUptime(t.Context(), s, "https://one.example/", now.Add(time.Duration(offset)*time.Second))
		if err != nil || (offset == 0 && u.OnlineSeconds != 120) || (offset != 0 && u.OnlineSeconds != 0) {
			t.Fatalf("streak %d %v", u.OnlineSeconds, err)
		}
	}
}

func TestPluginCollection(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	collect := func(name string, props map[string]any) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"type": "event", "payload": map[string]any{"website": "example.com", "hostname": "example.com", "url": "/docs", "name": name, "data": props}})
		r, _ := http.NewRequest("POST", x.server.URL+"/api/send", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", "https://example.com")
		r.Header.Set("User-Agent", testChrome)
		resp := mustDo(t, x.client, r)
		defer resp.Body.Close()
		if resp.StatusCode >= 300 {
			t.Fatalf("collection status %d", resp.StatusCode)
		}
		return resp.Header.Get("X-Plost-Collect")
	}
	if collect("", nil) != "" {
		t.Fatal("tracking enabled by default")
	}
	collect("Button Click", map[string]any{"label": "start"})
	collect("Signup", map[string]any{"plan": "free", "revenue": 29, "currency": "USD"})
	rows := storedEvents(t, x.app)
	if len(rows) != 2 || !strings.Contains(rows[1]["props"], "free") || strings.Contains(rows[1]["props"], "revenue") {
		t.Fatal("default collector did not retain just the custom event")
	}
	for _, name := range []string{"events", "vitals", "revenue"} {
		x.call(t, "PUT", "/api/plugins", map[string]any{"action": "install", "plugin": name}, 200)
	}
	if collect("", nil) != "ev" {
		t.Fatal("missing collector flags")
	}
	collect("Button Click", map[string]any{"label": "start"})
	collect("Purchase", map[string]any{"currency": "USD", "revenue": 29})
	for _, name := range []string{"events", "vitals", "revenue"} {
		x.call(t, "PUT", "/api/plugins", map[string]any{"enabled": false, "plugin": name, "domain": "example.com"}, 200)
	}
	if collect("", nil) != "" {
		t.Fatal("opt-out ignored")
	}
	collect("Button Click", map[string]any{"label": "ignored"})
	rows = storedEvents(t, x.app)
	if len(rows) != 6 || rows[3]["name"] != "Button Click" || !strings.Contains(rows[4]["props"], "revenue") {
		t.Fatal("enabled events lost or disabled events stored")
	}
}
