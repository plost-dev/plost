package plost

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestReportPageOnlyEmbedsAuthorizedRequestedSummary(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "bootstrap.test")
	const unsafeName = "</script><img src=x>"
	if _, err := x.app.db.Exec("UPDATE sites SET name=? WHERE domain=?", unsafeName, "bootstrap.test"); err != nil {
		t.Fatal(err)
	}
	const page = "/sites/bootstrap.test"
	const key = "/api" + page + "/summary?period=24h&interval=hour"
	x.call(t, "GET", key, nil, 200)
	read := func(client *http.Client, path string) map[string]json.RawMessage {
		t.Helper()
		resp, err := client.Get(x.server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "no-store") || bytes.Contains(b, []byte(unsafeName)) {
			t.Fatal("unexpected status, caching or unsafe HTML in report page")
		}
		_, rest, ok := strings.Cut(string(b), `<script id="plost-initial" type="application/json">`)
		raw, _, closed := strings.Cut(rest, "</script>")
		var initial map[string]json.RawMessage
		if !ok || !closed || json.Unmarshal([]byte(raw), &initial) != nil || initial["/api/auth"] == nil || initial["/api/preferences"] == nil {
			t.Fatal("missing page initialization")
		}
		return initial
	}
	assertSummary := func(initial map[string]json.RawMessage, key string, readonly bool) {
		t.Helper()
		var s Summary
		if err := json.Unmarshal(initial[key], &s); err != nil || s.Readonly != readonly || s.Site.Name != unsafeName || s.Site.Domain != "bootstrap.test" || s.AsOf == 0 {
			t.Fatal("wrong or missing embedded summary")
		}
	}
	anonymous := x.server.Client()
	assertSummary(read(x.client, page), key, false)
	if len(read(anonymous, page)) != 2 || len(read(x.client, page+"?page=%2Fabout")) != 2 {
		t.Fatal("private or filtered navigation received the default snapshot")
	}
	var share struct{ Token string }
	if err := json.Unmarshal(x.call(t, "POST", "/api/sites/bootstrap.test/shares", map[string]string{"name": "Report"}, 200), &share); err != nil {
		t.Fatal(err)
	}
	sharePage := "/share/" + share.Token
	assertSummary(read(anonymous, sharePage), "/api"+sharePage+"/summary?period=24h&interval=hour", true)
	x.call(t, "PUT", "/api/sites/bootstrap.test/share", map[string]bool{"enabled": false}, 200)
	if len(read(anonymous, sharePage)) != 2 {
		t.Fatal("revoked share received a snapshot")
	}
	if _, err := x.app.db.Exec("UPDATE sites SET public=1 WHERE domain=?", "bootstrap.test"); err != nil {
		t.Fatal(err)
	}
	public := read(anonymous, page)
	assertSummary(public, key, true)
	var auth struct{ User *User }
	if err := json.Unmarshal(public["/api/auth"], &auth); err != nil || auth.User != nil {
		t.Fatal("public page received an owner session")
	}
	var identities []map[string]json.RawMessage
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites?fields=identity", nil, 200), &identities); err != nil || len(identities) != 1 || len(identities[0]) != 2 || identities[0]["site"] == nil || identities[0]["iconVersion"] == nil {
		t.Fatal("unexpected site switcher response")
	}
}

func TestValidPagePathStaticRoutes(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")

	check := func(path string, want int) {
		t.Helper()
		resp, err := x.client.Get(x.server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s returned status %d, want %d", path, resp.StatusCode, want)
		}
	}

	for _, p := range []string{
		"/sites/example.com",
		"/sites/example.com/activity",
		"/sites/example.com/activity/30m",
		"/sites/example.com/activity/24h",
		"/sites/example.com/activity/7d",
		"/sites/example.com/settings",
		"/sites/example.com/settings/visibility",
		"/sites/example.com/settings/installation",
		"/sites/example.com/settings/seo",
		"/sites/example.com/settings/danger-zone",
		"/share/abc",
		"/docs/api",
	} {
		check(p, http.StatusOK)
	}

	for _, p := range []string{
		"/sites/example.com/activity/foo",
		"/sites/example.com/settings/invalid",
		"/sites/example.com/unknown",
		"/share/abc/extra",
		"/sites/new/extra",
	} {
		check(p, http.StatusNotFound)
	}
}
