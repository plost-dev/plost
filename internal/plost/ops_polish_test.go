package plost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestActivityPagedSearchAndCursor(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	site, err := readSite(context.Background(), x.app.db, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix() - 120
	for i := 0; i < 5; i++ {
		name := "pageview"
		path := "/docs/guide"
		if i%2 == 1 {
			name = "Signup"
			path = "/pricing"
		}
		if _, err := x.app.db.Exec(
			`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,country_code,browser,os,device)
			 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			site.ID, now+int64(i), name, "example.com", path, "google.com", "u1", "s1", "US", "Chrome", "macOS", "Desktop",
		); err != nil {
			t.Fatal(err)
		}
	}

	var first struct {
		Rows []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			Page string `json:"page"`
		} `json:"rows"`
		HasMore    bool   `json:"hasMore"`
		NextBefore string `json:"nextBefore"`
	}
	body := x.call(t, "GET", "/api/sites/example.com/activity?period=24h&paged=1&limit=2", nil, 200)
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatal(err)
	}
	if len(first.Rows) != 2 || !first.HasMore || first.NextBefore == "" {
		t.Fatalf("unexpected first page: %s", body)
	}
	var second struct {
		Rows []struct {
			ID int64 `json:"id"`
		} `json:"rows"`
		HasMore bool `json:"hasMore"`
	}
	body = x.call(t, "GET", "/api/sites/example.com/activity?period=24h&paged=1&limit=2&before="+first.NextBefore, nil, 200)
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatal(err)
	}
	if len(second.Rows) != 2 || !second.HasMore || second.Rows[0].ID >= first.Rows[1].ID {
		t.Fatalf("unexpected second page: %s", body)
	}
	var custom struct {
		Rows []struct {
			Name string `json:"name"`
		} `json:"rows"`
	}
	body = x.call(t, "GET", "/api/sites/example.com/activity?period=24h&paged=1&kind=custom&q=pric", nil, 200)
	if err := json.Unmarshal(body, &custom); err != nil {
		t.Fatal(err)
	}
	if len(custom.Rows) != 2 || custom.Rows[0].Name != "Signup" {
		t.Fatalf("unexpected filtered page: %s", body)
	}
	// Legacy array response stays intact when paged=1 is omitted.
	var legacy []map[string]any
	body = x.call(t, "GET", "/api/sites/example.com/activity?period=24h", nil, 200)
	if err := json.Unmarshal(body, &legacy); err != nil || len(legacy) != 5 {
		t.Fatalf("unexpected legacy response: err=%v body=%s", err, body)
	}
	// Malformed cursor and LIKE wildcards are handled safely.
	x.call(t, "GET", "/api/sites/example.com/activity?period=24h&paged=1&before=bad", nil, 400)
	var wild struct {
		Rows []map[string]any `json:"rows"`
	}
	body = x.call(t, "GET", "/api/sites/example.com/activity?period=24h&paged=1&q=%25_nope", nil, 200)
	if err := json.Unmarshal(body, &wild); err != nil || len(wild.Rows) != 0 {
		t.Fatalf("LIKE wildcard was not escaped: %s", body)
	}
}

func TestSecurityAuditAndNotificationLog(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": "wrong-password"}, 401)
	x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, 200)
	var audit struct {
		Events []securityAuditEvent `json:"events"`
	}
	body := x.call(t, "GET", "/api/account/audit", nil, 200)
	if err := json.Unmarshal(body, &audit); err != nil {
		t.Fatal(err)
	}
	if len(audit.Events) < 2 || audit.Events[0].Action != "login_ok" || audit.Events[1].Action != "login_failed" {
		t.Fatalf("unexpected audit events: %s", body)
	}
	if strings.Contains(string(body), "127.0.0.1") || strings.Contains(string(body), "wrong-password") {
		t.Fatalf("audit leaked sensitive data: %s", body)
	}

	x.app.recordNotificationLog(context.Background(), "daily", "telegram", "Daily report", true, "")
	x.app.recordNotificationLog(context.Background(), "uptime", "webhook", "example.com down", false, errors.New("secret-upstream").Error())
	recent := x.app.readNotificationLog(context.Background())
	if len(recent) != 2 || recent[0].Kind != "uptime" || recent[0].OK || recent[1].Kind != "daily" || !recent[1].OK {
		t.Fatalf("unexpected notification log: %+v", recent)
	}
}

func TestServeInstallPageOpenDBMeta(t *testing.T) {
	for _, tc := range []struct {
		ready bool
		want  string
	}{
		{true, `name="plost-install-opendb" content="ready"`},
		{false, `name="plost-install-opendb" content="missing"`},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/install", nil)
		ServeInstallPage(rec, req, 10000, tc.ready)
		body := rec.Body.String()
		if !strings.Contains(body, `name="plost-install" content="10000"`) || !strings.Contains(body, tc.want) {
			t.Fatalf("missing installer meta for ready=%v: %s", tc.ready, body)
		}
	}
}
