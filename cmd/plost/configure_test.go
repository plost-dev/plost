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
		{"unknown small instance", "\n\n\n\n\n", "opendb"},
		{"small instance preferring SQLite", "\n\n\nsqlite\n", "sqlite"},
		{"seventy five GB a year", "75\n\n\n", "postgres"},
		{"annual page views estimate", "\n100000000\nn\n\n", "postgres"},
		{"writer concurrency", "1\ny\n\n", "postgres"},
		{"explicit override", "75\nn\nsqlite\n", "sqlite"},
		{"invalid numeric retry", "NaN\n-2\n+Inf\n1\nno\n\n\n", "opendb"},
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
		{"existing SQLite", "postgres://localhost/example", "75\ny\npostgres\n", "", true},
		{"existing SQLite to OpenDB", "", "1\nn\nopendb\n\n", "", true},
		{"missing OpenDB library", "", "1\nn\nopendb\n/nonexistent/libopendb_ffi.so\n", "", false},
		{"relative OpenDB library", "", "1\nn\nopendb\nlibopendb_ffi.so\n", "", false},
		{"URI with newline", "postgres://u:private@localhost/example\nX=1", "75\ny\n\n", "", false},
		{"unfinished setup", "", "", "", false},
		{"conflicting driver", "", "1\nn\nsqlite\n", "postgres", false},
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
	w := setupWizard{input: bufio.NewReader(strings.NewReader("\n\n\n\n" + library + "\n")), output: &bytes.Buffer{}}
	if err := w.configure(env, filepath.Join(dir, "data"), ""); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(env)
	if err != nil || string(content) != driverKey+"=opendb\n"+libraryKey+"=\""+library+"\"\n" {
		t.Fatalf("OpenDB choice or library path not saved: %q", content)
	}
	if err = w.configure(env, filepath.Join(dir, "data"), ""); err == nil {
		t.Fatal("existing OpenDB configuration replaced")
	}
}
