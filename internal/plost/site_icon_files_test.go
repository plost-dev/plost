package plost

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A site's icon is also a file named after its domain, which follows uploads, fetches and renames and goes with the site.
func TestSiteIconFileFollowsTheSite(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "unit-cache.com")
	x.app.favicons = newFaviconFixture(t)
	x.app.favicons.saved = x.app.faviconSaved
	dir := filepath.Join(x.app.cfg.DataDir, "site-icons")
	files := func() []string {
		entries, _ := os.ReadDir(dir)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	expect := func(step string, want ...string) {
		t.Helper()
		got := files()
		if len(got) != len(want) {
			t.Fatalf("%s: files %v, want %v", step, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: files %v, want %v", step, got, want)
			}
		}
	}

	x.call(t, "POST", "/api/sites/unit-cache.com/icon/refresh", nil, 200)
	expect("fetched", "unit-cache.com.svg")

	icon := faviconPNG(t, 8, 8, false, false)
	r, _ := http.NewRequest("PUT", x.server.URL+"/api/sites/unit-cache.com/icon", bytes.NewReader(icon))
	r.Header.Set("X-Plost-Request", "1")
	r.Header.Set("Origin", x.server.URL)
	resp, err := x.client.Do(r)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("upload: %v %v", resp, err)
	}
	resp.Body.Close()
	expect("uploaded", "unit-cache.com.png")
	if data, _ := os.ReadFile(filepath.Join(dir, "unit-cache.com.png")); !bytes.Equal(data, icon) {
		t.Fatal("the file is not the uploaded icon")
	}

	x.call(t, "PUT", "/api/sites/unit-cache.com/settings", map[string]any{"domain": "unit-renamed.com", "name": "", "timezone": "UTC"}, 200)
	expect("renamed", "unit-renamed.com.png")
	if x.app.favicons.load("unit-cache.com") != nil {
		t.Fatal("the old domain's fetched icon was kept")
	}

	x.call(t, "DELETE", "/api/sites/unit-renamed.com/icon", nil, 200)
	expect("restored default with nothing fetched yet")

	x.call(t, "POST", "/api/sites/unit-renamed.com/icon/refresh", nil, 200)
	expect("fetched again", "unit-renamed.com.svg")
	x.call(t, "DELETE", "/api/sites/unit-renamed.com", map[string]string{"confirmation": "unit-renamed.com"}, 200)
	expect("site deleted")
	if x.app.favicons.load("unit-renamed.com") != nil {
		t.Fatal("the deleted site's fetched icon was kept")
	}
}
