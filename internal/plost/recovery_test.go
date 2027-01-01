package plost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOfflineAdminRecovery(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{DatabaseEngine: "sqlite", DataDir: dir, Version: "test"}

	// Refuse empty directories instead of silently creating a replacement database.
	if _, err := ResetAdminPassword(cfg, "new-strong-pass"); err == nil {
		t.Fatal("expected missing database error")
	}

	app, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(app.Handler())
	jar, _ := cookiejar.New(nil)
	x := &testApp{app: app, server: srv, client: &http.Client{Jar: jar, Timeout: 15 * time.Second}}
	x.setup(t)
	if _, err := app.db.Exec("UPDATE users SET totp_secret='JBSWY3DPEHPK3PXP', totp_pending='PENDING' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err := app.db.Exec("INSERT INTO recovery_codes(hash) VALUES(?)", digest("code-1")); err != nil {
		t.Fatal(err)
	}
	// Running instance holds plost.lock, so offline recovery must refuse.
	if _, err := ResetAdminPassword(cfg, "new-strong-pass"); err == nil {
		t.Fatal("expected lock conflict while app is running")
	}
	srv.Close()
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}

	if _, err := ResetAdminPassword(cfg, "short"); err == nil {
		t.Fatal("accepted too-short password")
	}
	email, err := ResetAdminPassword(cfg, "new-strong-pass")
	if err != nil || email != "owner@example.test" {
		t.Fatalf("ResetAdminPassword = (%q, %v)", email, err)
	}
	email, err = DisableAdmin2FA(cfg)
	if err != nil || email != "owner@example.test" {
		t.Fatalf("DisableAdmin2FA = (%q, %v)", email, err)
	}

	x2 := newConfiguredTestApp(t, cfg)
	var sessions, recovery int
	var secret string
	_ = x2.app.db.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions)
	_ = x2.app.db.QueryRow("SELECT count(*) FROM recovery_codes").Scan(&recovery)
	_ = x2.app.db.QueryRow("SELECT totp_secret FROM users WHERE id=1").Scan(&secret)
	if sessions != 0 || recovery != 0 || secret != "" {
		t.Fatalf("unexpected post-recovery state: sessions=%d recovery=%d secret=%q", sessions, recovery, secret)
	}
	events := readSecurityAuditDB(context.Background(), x2.app.db)
	if len(events) < 2 || events[0].Action != "cli_2fa_disabled" || events[1].Action != "cli_password_reset" {
		raw, _ := json.Marshal(events)
		t.Fatalf("unexpected audit log: %s", raw)
	}
	if events[0].Client != "CLI" {
		t.Fatalf("expected CLI client tag, got %q", events[0].Client)
	}
	x2.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, 401)
	var loginRes struct {
		OK           bool `json:"ok"`
		RequiresTOTP bool `json:"requiresTOTP"`
	}
	if err := json.Unmarshal(x2.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": "new-strong-pass"}, 200), &loginRes); err != nil {
		t.Fatal(err)
	}
	if !loginRes.OK || loginRes.RequiresTOTP {
		t.Fatalf("unexpected login response after recovery: %+v", loginRes)
	}
}
