package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/plost-dev/plost/internal/plost"
)

func freshInstallConfig(t *testing.T) plost.Config {
	t.Helper()
	for _, k := range []string{driverKey, urlKey} {
		t.Setenv(k, "")
		if err := os.Unsetenv(k); err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	return plost.Config{DataDir: filepath.Join(root, "data"), EnvFile: filepath.Join(root, "plost.env")}
}

const localAddr = "127.0.0.1:3101"

func installRequest(s *localInstaller, method, path, origin, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "http://"+localAddr+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Plost-Request", "1")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestLocalInstall(t *testing.T) {
	cfg := freshInstallConfig(t)
	s, err := newLocalInstaller(localAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	w := installRequest(s, "GET", "/install", "", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `name="plost-install" content="10000"`) || !strings.Contains(w.Body.String(), `name="plost-install-opendb" content="`) {
		t.Fatal("missing installer")
	}
	const origin = "http://" + localAddr
	const sqlite = `{"driver":"sqlite"}`
	for _, tc := range []struct {
		origin, body string
		want         int
	}{
		{"https://example.org", sqlite, 403},
		{origin, `{"driver":"unknown"}`, 400},
		{origin, `{"driver":"opendb","library":"bad"}`, 400},
		{origin, `{"driver":"postgres","url":"invalid"}`, 400},
		{origin, `{"driver":"postgres","url":"postgres://u@localhost/test?service=another"}`, 400},
		{origin, sqlite, 204},
		{origin, sqlite, 409},
	} {
		w := installRequest(s, "POST", "/api/install", tc.origin, tc.body)
		if w.Code != tc.want {
			t.Fatalf("got %d want %d", w.Code, tc.want)
		}
	}
	info, err := os.Stat(cfg.EnvFile)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("expected private configuration")
	}
	if plost.DatabaseEnv(&cfg) != nil || cfg.DatabaseEngine != "sqlite" {
		t.Fatal("selection not persisted")
	}
	if installRequest(s, "GET", "/setup", "", "").Code != 200 {
		t.Fatal("administrator setup unavailable")
	}
}

func TestInstallGuards(t *testing.T) {
	cfg := freshInstallConfig(t)
	if _, err := newLocalInstaller("0.0.0.0:3101", cfg); err == nil {
		t.Fatal("accepted public bind")
	}
	s, err := newLocalInstaller(localAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if err := os.WriteFile(cfg.EnvFile, []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newLocalInstaller(localAddr, cfg); err == nil {
		t.Fatal("accepted existing config")
	}
	w := installRequest(s, "POST", "/api/install", "http://"+localAddr, `{"driver":"sqlite"}`)
	if b, err := os.ReadFile(cfg.EnvFile); w.Code != 409 || err != nil || string(b) != "occupied" {
		t.Fatal("overwrote config")
	}
	cfg.EnvFile += ".new"
	if err := os.Mkdir(cfg.DataDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.DataDir, "plost.odb"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := newLocalInstaller(localAddr, cfg); err == nil {
		t.Fatal("accepted existing data")
	}
}

func TestInstallRollback(t *testing.T) {
	cfg := freshInstallConfig(t)
	cfg.GeoIPPath = filepath.Join(t.TempDir(), "absent.mmdb")
	s, err := newLocalInstaller(localAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	w := installRequest(s, "POST", "/api/install", "http://"+localAddr, `{"driver":"sqlite"}`)
	if w.Code != 422 || strings.Contains(w.Body.String(), cfg.GeoIPPath) {
		t.Fatal("expected safe startup error")
	}
	if _, err := os.Lstat(cfg.EnvFile); !os.IsNotExist(err) {
		t.Fatal("failed initialization left a configuration file")
	}
}

func TestInstallConcurrentChoice(t *testing.T) {
	cfg := freshInstallConfig(t)
	s, err := newLocalInstaller(localAddr, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	codes := make(chan int, 2)
	for range 2 {
		go func() {
			codes <- installRequest(s, "POST", "/api/install", "http://"+localAddr, `{"driver":"sqlite"}`).Code
		}()
	}
	a, b := <-codes, <-codes
	if !((a == 204 && b == 409) || (a == 409 && b == 204)) {
		t.Fatalf("expected one accepted choice, got %d and %d", a, b)
	}
}
