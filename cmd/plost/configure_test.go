package main

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallationDatabaseRecommendation(t *testing.T) {
	const secret = "postgresql://report:a%40private@db.example.test/analytics?sslmode=require"
	for _, tc := range []struct {
		name, answers, driver string
	}{
		{"unknown daily PV", "\n\n\n", "opendb"},
		{"no traffic", "0\n\n\n", "opendb"},
		{"below threshold", "9999\n\n\n", "opendb"},
		{"boundary", "10000\n\n\n", "opendb"},
		{"grouped PV", "10,001\n\n", "postgres"},
		{"above threshold", "10001\n\n", "postgres"},
		{"manual postgres", "1\n2\n", "postgres"},
		{"manual OpenDB", "90000\n1\n\n", "opendb"},
		{"manual SQLite", "50000\n3\n", "sqlite"},
		{"name override", "15000\nOpenDB\n\n", "opendb"},
		{"postgres alias", "1\nPostgreSQL\n", "postgres"},
		{"invalid numeric retry", "NaN\n-2\n+Inf\n3.1\n10001\ninvalid\n\n", "postgres"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			env := filepath.Join(base, "app.env")
			const other = "# keep me\nPLOST_EXISTING=\"this stays exactly here\""
			if err := os.WriteFile(env, []byte(other), 0644); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			requestedURL := false
			w := setupWizard{input: bufio.NewReader(strings.NewReader(tc.answers)), output: &out, connectionURL: func() (string, error) { requestedURL = true; return secret, nil }}
			if err := w.configure(env, base, ""); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(env)
			if err != nil {
				t.Fatal(err)
			}
			expected := other + "\n" + driverKey + "=" + tc.driver + "\n"
			if tc.driver == "postgres" {
				expected += urlKey + "=\"" + secret + "\"\n"
			}
			if string(content) != expected || requestedURL != (tc.driver == "postgres") {
				t.Fatal("wrong database, previous content or URL")
			}
			info, err := os.Stat(env)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatal("insecure config permissions")
			}
			for _, label := range []string{"日均 PV", "10,000", "OpenDB（自研）", "PostgreSQL", "SQLite", "推荐", "第 3 步"} {
				if !strings.Contains(out.String(), label) {
					t.Fatalf("missing %s", label)
				}
			}
			if strings.Contains(out.String(), secret) || strings.Contains(out.String(), "private@") {
				t.Fatal("connection URL was disclosed")
			}
			if err = w.configure(env, base, ""); err == nil {
				t.Fatal("existing configuration replaced")
			}
			if _, err = os.Stat(filepath.Join(base, "plost.db")); !os.IsNotExist(err) {
				t.Fatal("wizard initialized a database")
			}
		})
	}
}

func TestInstallationWizardLeavesOldStateOnError(t *testing.T) {
	for _, tc := range []struct {
		name, secret, input, envDriver string
		oldDB                          bool
	}{
		{"existing SQLite", "postgres://localhost/example", "postgres\n", "", true},
		{"existing SQLite to OpenDB", "", "opendb\n\n", "", true},
		{"missing OpenDB library", "", "1\nopendb\n/nonexistent/libopendb_ffi.so\n", "", false},
		{"relative OpenDB library", "", "1\nopendb\nlibopendb_ffi.so\n", "", false},
		{"URI with newline", "postgres://u:private@localhost/example\nX=1", "10001\n\n", "", false},
		{"unfinished setup", "", "", "", false},
		{"conflicting driver", "", "1\nsqlite\n", "postgres", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			name := filepath.Join(dir, "plost.env")
			if tc.oldDB {
				if err := os.WriteFile(filepath.Join(dir, "plost.db"), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			w := setupWizard{input: bufio.NewReader(strings.NewReader(tc.input)), output: &bytes.Buffer{}, connectionURL: func() (string, error) { return tc.secret, nil }}
			err := w.configure(name, dir, tc.envDriver)
			if err == nil || strings.Contains(err.Error(), "private@") {
				t.Fatal("expected safe configuration error")
			}
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Fatal("configuration was written on failure")
			}
		})
	}
}

func TestInstallationWizardSavesOpenDBLibrary(t *testing.T) {
	dir := t.TempDir()
	library := filepath.Join(dir, "libopendb_ffi.so")
	if err := os.WriteFile(library, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(dir, "plost.env")
	w := setupWizard{input: bufio.NewReader(strings.NewReader("\n\n" + library + "\n")), output: &bytes.Buffer{}}
	if err := w.configure(env, filepath.Join(dir, "data"), ""); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(env)
	if err != nil || string(content) != driverKey+"=opendb\n"+libraryKey+"=\""+library+"\"\n" {
		t.Fatal("OpenDB choice or library path not saved")
	}
	if err = w.configure(env, filepath.Join(dir, "data"), ""); err == nil {
		t.Fatal("existing OpenDB configuration replaced")
	}
}
