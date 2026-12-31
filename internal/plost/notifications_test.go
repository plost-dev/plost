package plost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotificationConfiguration(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "notifications")
	for _, method := range []string{"GET", "PUT", "POST"} {
		path := "/api/notifications"
		if method == "POST" {
			path += "/test"
		}
		x.call(t, method, path, nil, 401)
	}
	x.setup(t)
	c, _ := decodeNotifications("")
	c.Daily, c.Telegram, c.Provider = true, true, "resend"
	c.From, c.To = "from@example.org", "to@example.org"
	c.ResendKey, c.BotToken, c.ChatID = "re_test-only-secret", "123:test-only-token", "123456"
	x.call(t, "PUT", "/api/notifications", c, 400)
	x.app.cfg.EnvFile = filepath.Join(t.TempDir(), "plost.env")
	x.call(t, "PUT", "/api/notifications", c, 200)
	got := string(x.call(t, "GET", "/api/notifications", nil, 200))
	if strings.Contains(got, c.ResendKey) || strings.Contains(got, c.BotToken) {
		t.Fatal("GET leaked credentials")
	}
	c.ResendKey, c.BotToken = "", ""
	x.call(t, "PUT", "/api/notifications", c, 200)
	saved := x.app.notificationConfig()
	if saved.ResendKey == "" || saved.BotToken == "" {
		t.Fatal("blank secrets must retain saved values")
	}
	raw, err := os.ReadFile(x.app.cfg.EnvFile)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeNotifications(strings.TrimSpace(strings.TrimPrefix(string(raw), "PLOST_NOTIFICATION_CONFIG=")))
	if err != nil || decoded.ResendKey != saved.ResendKey {
		t.Fatal("env config did not round trip")
	}
	c.Timezone = "invalid"
	x.call(t, "PUT", "/api/notifications", c, 400)
	if x.app.notificationConfig().Timezone != "UTC" {
		t.Fatal("invalid save modified configuration")
	}
}
func TestProbeContentWithHTTP200(t *testing.T) {
	for _, tc := range []struct {
		body, keyword string
		ok            bool
	}{{"<title>Welcome</title>", "Welcome", true}, {"<title>Maintenance</title>", "Welcome", false}, {"", "Welcome", false}, {strings.Repeat("x", (2<<20)+1), "x", false}, {"", "", true}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(tc.body)) }))
		u, _ := url.Parse(server.URL)
		check := probeHTTP(context.WithValue(context.Background(), contentCheckKey{}, tc.keyword), server.Client(), u, time.Now)
		server.Close()
		if check.Status == nil || *check.Status != 200 || check.OK != tc.ok {
			t.Fatalf("unexpected content result: %+v", check)
		}
	}
}
func TestUptimeNotificationTransitions(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "notifications")
	x.useProbes(&probeFakes{})
	x.setup(t)
	x.addSite(t, "example.com")
	id := x.siteID(t, "example.com")
	if _, err := x.app.db.Exec("UPDATE site_check_settings SET enabled=1 WHERE site_id=?", id); err != nil {
		t.Fatal(err)
	}
	var version int64
	_ = x.app.db.QueryRow("SELECT version FROM site_check_settings WHERE site_id=?", id).Scan(&version)
	c, _ := decodeNotifications("")
	c.Telegram, c.BotToken, c.ChatID = true, "123:test", "123"
	c.DownMinutes = 2
	calls := 0
	fail := false
	x.app.notificationSend = func(context.Context, notificationSettings, string, string, string) error {
		calls++
		if fail {
			return errors.New("failed")
		}
		return nil
	}
	now := time.Now().Truncate(time.Second)
	insert := func(at time.Time, ok bool) {
		t.Helper()
		if _, err := x.app.db.Exec("INSERT INTO site_check_results(site_id,target_url,checked_at,ok,error,check_version) VALUES(?,?,?,?,?,?)", id, "https://example.com/", at.Unix(), ok, "HTTP 503", version); err != nil {
			t.Fatal(err)
		}
	}
	insert(now.Add(-2*time.Minute), false)
	insert(now.Add(-time.Minute), false)
	x.app.runUptimeAlerts(context.Background(), c, now)
	if calls != 0 {
		t.Fatal("alert before threshold")
	}
	insert(now, false)
	x.app.runUptimeAlerts(context.Background(), c, now)
	x.app.runUptimeAlerts(context.Background(), c, now)
	if calls != 1 {
		t.Fatalf("want one down alert, got %d", calls)
	}
	insert(now.Add(time.Minute), true)
	x.app.runUptimeAlerts(context.Background(), c, now.Add(time.Minute))
	if calls != 2 {
		t.Fatal("recovery should notify immediately")
	}
	x.app.runUptimeAlerts(context.Background(), c, now.Add(time.Minute))
	if calls != 2 {
		t.Fatal("duplicate recovery")
	}
	// A gap in observations cannot establish continuous downtime.
	insert(now.Add(10*time.Minute), false)
	x.app.runUptimeAlerts(context.Background(), c, now.Add(10*time.Minute))
	if calls != 2 {
		t.Fatal("observation gap triggered alert")
	}
	insert(now.Add(11*time.Minute), false)
	insert(now.Add(12*time.Minute), false)
	fail = true
	x.app.runUptimeAlerts(context.Background(), c, now.Add(12*time.Minute))
	if calls != 3 {
		t.Fatal("second outage should send")
	}
	x.app.runUptimeAlerts(context.Background(), c, now.Add(12*time.Minute))
	if calls != 3 {
		t.Fatal("failed send retried too soon")
	}
	fail = false
	for i := 13; i <= 17; i++ {
		insert(now.Add(time.Duration(i)*time.Minute), false)
	}
	x.app.runUptimeAlerts(context.Background(), c, now.Add(17*time.Minute))
	if calls != 4 {
		t.Fatal("failed send was not retried")
	}
	// Stale failures cannot start another alert after a long monitoring gap.
	x.app.runUptimeAlerts(context.Background(), c, now.Add(time.Hour))
	if calls != 4 {
		t.Fatal("stale checks sent alert")
	}
}
func TestDailyNotificationIsDurable(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "notifications")
	x.setup(t)
	x.addSite(t, "example.com")
	c, _ := decodeNotifications("")
	c.Daily = true
	c.Provider = "resend"
	c.ResendKey = "re_test"
	c.From = "from@example.org"
	c.To = "to@example.org"
	c.Hour = 0
	b, _ := json.Marshal(c)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(b)
	count := 0
	x.app.notificationSend = func(_ context.Context, _ notificationSettings, channel, subject, body string) error {
		count++
		if channel != "email" || !strings.Contains(body, "example.com") || !strings.Contains(subject, time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02")) {
			t.Error("incorrect digest")
		}
		return nil
	}
	x.app.runNotifications()
	x.app.runNotifications()
	if count != 1 {
		t.Fatalf("digest sent %d times", count)
	}
}

// Exercise the real API request builder without sending messages outside the test.
type notificationTransport func(*http.Request) (*http.Response, error)

func (f notificationTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestNotificationAPIRequests(t *testing.T) {
	x := newTestApp(t)
	c, _ := decodeNotifications("")
	c.Provider = "resend"
	c.ResendKey = "re_synthetic"
	c.BotToken = "123:synthetic"
	c.ChatID = "-123"
	c.From = "sender@example.org"
	c.To = "reader@example.org"
	for _, channel := range []string{"email", "telegram"} {
		x.app.notificationHTTP = &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
				t.Error("invalid request")
			}
			var payload map[string]any
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Fatal(err)
			}
			if channel == "email" {
				if r.URL.String() != "https://api.resend.com/emails" || r.Header.Get("Authorization") != "Bearer re_synthetic" || payload["text"] != "report" {
					t.Error("invalid Resend request")
				}
			}
			if channel == "telegram" {
				if r.URL.Path != "/bot123:synthetic/sendMessage" || payload["chat_id"] != "-123" || payload["text"] != "Subject\n\nreport" {
					t.Error("invalid Telegram request")
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true,"id":"fake"}`)), Header: make(http.Header)}, nil
		})}
		if err := x.app.sendNotification(context.Background(), c, channel, "Subject", "report"); err != nil {
			t.Fatal(err)
		}
	}
	x.app.notificationHTTP = &http.Client{Transport: notificationTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":false}`)), Header: make(http.Header)}, nil
	})}
	if x.app.sendNotification(context.Background(), c, "telegram", "Subject", "report") == nil {
		t.Fatal("Telegram ok=false accepted")
	}
}
