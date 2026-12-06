package plost

import (
	"encoding/json"
	"testing"
	"time"
)

func draftForTest(t *testing.T, x *testApp, domain, replace string) string {
	t.Helper()
	var result struct {
		Draft string `json:"draft"`
	}
	data := map[string]string{"domain": domain, "name": "Draft site", "timezone": "UTC", "replace": replace}
	if err := json.Unmarshal(x.call(t, "POST", "/api/site-drafts", data, 200), &result); err != nil || result.Draft == "" {
		t.Fatal("draft missing")
	}
	return result.Draft
}

func TestSiteDraftPersistsOnlyOnFinalCommit(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	token := draftForTest(t, x, "draft.example.com", "")
	assertCounts := func(want int) {
		t.Helper()
		for _, table := range []string{"sites", "events_v2", "site_check_settings"} {
			var count int
			if err := x.app.db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
				t.Fatal(err)
			}
			expected := want
			if table == "events_v2" {
				expected = 0
			}
			if count != expected {
				t.Fatalf("%s count %d, want %d", table, count, expected)
			}
		}
	}
	assertCounts(0)
	x.event(t, "draft.example.com", "draftvisitor123", "/")
	assertCounts(0)
	var state struct {
		Ready bool `json:"ready"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/site-drafts/"+token, nil, 200), &state); err != nil || !state.Ready {
		t.Fatal("draft did not detect installation request")
	}
	x.call(t, "POST", "/api/site-drafts/"+token+"/commit", nil, 200)
	assertCounts(1)
	// A retried final click is idempotent and cannot create a second site.
	x.call(t, "POST", "/api/site-drafts/"+token+"/commit", nil, 200)
	assertCounts(1)
}

func TestSiteDraftBackEditCancelAndExpiryLeaveNoSites(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	first := draftForTest(t, x, "first.example.com", "")
	second := draftForTest(t, x, "second.example.com", first)
	x.call(t, "GET", "/api/site-drafts/"+first, nil, 410)
	x.call(t, "DELETE", "/api/site-drafts/"+second, nil, 200)
	x.call(t, "POST", "/api/site-drafts/"+second+"/commit", nil, 410)
	expired := draftForTest(t, x, "expired.example.com", "")
	x.app.draftsMu.Lock()
	x.app.siteDrafts[expired].Expires = time.Now().Add(-time.Second)
	x.app.draftsMu.Unlock()
	x.call(t, "POST", "/api/site-drafts/"+expired+"/commit", nil, 410)
	var count int
	if err := x.app.db.QueryRow("SELECT count(*) FROM sites").Scan(&count); err != nil || count != 0 {
		t.Fatal("draft/cancel/expiry created a site")
	}
	current := draftForTest(t, x, "edited.example.com", "")
	x.call(t, "POST", "/api/site-drafts/"+current+"/commit", nil, 200)
	var domain string
	if err := x.app.db.QueryRow("SELECT domain FROM sites").Scan(&domain); err != nil || domain != "edited.example.com" {
		t.Fatal("back edit not reflected in final commit")
	}
}

func TestSiteDraftValidatesBeforeAdvancing(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "existing.example.com")
	x.call(t, "POST", "/api/site-drafts", map[string]string{"domain": "existing.example.com", "timezone": "UTC"}, 409)
	x.call(t, "POST", "/api/site-drafts", map[string]string{"domain": "bad domain", "timezone": "UTC"}, 400)
	x.call(t, "POST", "/api/site-drafts", map[string]string{"domain": "new.example.com", "timezone": "not-a-timezone"}, 400)
	if len(x.app.siteDrafts) != 0 {
		t.Fatal("invalid input created a draft")
	}
}

func TestSiteDraftCanTurnTheCheckOff(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	for domain, check := range map[string]bool{"on.example.com": true, "off.example.com": false} {
		var result struct {
			Draft string `json:"draft"`
		}
		data := map[string]any{"domain": domain, "timezone": "UTC", "check": check}
		if err := json.Unmarshal(x.call(t, "POST", "/api/site-drafts", data, 200), &result); err != nil || result.Draft == "" {
			t.Fatal("draft missing")
		}
		x.call(t, "POST", "/api/site-drafts/"+result.Draft+"/commit", nil, 200)
		var enabled bool
		if err := x.app.db.QueryRow("SELECT c.enabled FROM site_check_settings c JOIN sites s ON s.id=c.site_id WHERE s.domain=?", domain).Scan(&enabled); err != nil {
			t.Fatal(err)
		}
		if enabled != check {
			t.Fatalf("%s check enabled %v, want %v", domain, enabled, check)
		}
	}
}
