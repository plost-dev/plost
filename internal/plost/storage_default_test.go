package plost

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A new data directory gets OpenDB; a directory that already holds an installation keeps its engine.
func TestDefaultStorageEngineFollowsTheDataDirectory(t *testing.T) {
	unsetForTest(t, "PLOST_DATABASE_DRIVER")
	unsetForTest(t, "PLOST_DATABASE_URL")
	for _, tc := range []struct{ name, file, chosen, want string }{
		{"new installation", "", "", "opendb"},
		{"existing SQLite", "plost.db", "", "sqlite"},
		{"existing OpenDB", "plost.odb", "", "opendb"},
		{"OpenDB marker without its file", ".plost-opendb", "", "opendb"},
		{"explicit SQLite for a new installation", "", "sqlite", "sqlite"},
		{"explicit OpenDB", "", "opendb", "opendb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.file != "" {
				if err := os.WriteFile(filepath.Join(dir, tc.file), []byte("synthetic"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cfg := Config{DataDir: dir, DatabaseEngine: tc.chosen}
			if err := DatabaseEnv(&cfg); err != nil || cfg.DatabaseEngine != tc.want {
				t.Fatalf("engine %q, error %v; want %q", cfg.DatabaseEngine, err, tc.want)
			}
		})
	}
}

// Without the native library a new installation stops with directions and creates no database of another engine.
func TestNewInstallationWithoutOpenDBLibraryExplainsItself(t *testing.T) {
	unsetForTest(t, "PLOST_DATABASE_DRIVER")
	unsetForTest(t, "PLOST_DATABASE_URL")
	unsetForTest(t, "PLOST_OPENDB_LIBRARY")
	dir := t.TempDir()
	cfg := Config{DataDir: dir}
	if err := DatabaseEnv(&cfg); err != nil {
		t.Fatal(err)
	}
	cfg.OpenDBLibrary = "" // whatever sits beside the test binary is not part of this case
	app, err := Open(cfg)
	if err == nil {
		app.Close()
		t.Fatal("opened without a native library")
	}
	for _, part := range []string{OpenDBSource, "-opendb-library", "-database sqlite"} {
		if !strings.Contains(err.Error(), part) {
			t.Fatalf("error does not mention %s: %v", part, err)
		}
	}
	for _, name := range []string{"plost.db", "plost.odb", ".plost-opendb"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was created", name)
		}
	}
}

func unsetForTest(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "") // restores the caller's value afterwards
	os.Unsetenv(key)
}
