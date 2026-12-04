package plost

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func postgresTestURL(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("PLOST_TEST_POSTGRES_ADMIN")
	if admin == "" {
		t.Skip("set PLOST_TEST_POSTGRES_ADMIN to an isolated PostgreSQL test cluster")
	}
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal("invalid test database URL")
	}
	db, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatal("cannot open test PostgreSQL admin connection")
	}
	t.Cleanup(func() { db.Close() })
	name := "plost_test_" + randomHex(8)
	if _, err = db.Exec("CREATE DATABASE " + name + " TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	u.Path = "/" + name
	return u.String()
}
func newPostgresTestApp(t *testing.T) *testApp {
	t.Helper()
	return newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "test", DatabaseEngine: "postgres", DatabaseURL: postgresTestURL(t)})
}

func TestPostgresInstallationBoundaries(t *testing.T) {
	cfg := Config{DataDir: t.TempDir(), DatabaseEngine: "postgres", DatabaseURL: postgresTestURL(t)}
	a, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	if _, err = os.Stat(filepath.Join(cfg.DataDir, "plost.db")); !os.IsNotExist(err) {
		t.Fatal("unexpected local event database in PG mode")
	}
	second := cfg
	second.DataDir = t.TempDir()
	if b, err := Open(second); err == nil {
		b.Close()
		t.Fatal("two writers started on one database")
	}
	if _, err = a.rdb.Exec("INSERT INTO settings(key,value) VALUES('forbidden','write')"); err == nil {
		t.Fatal("report connection accepted a write")
	}
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	if b, err := Open(Config{DataDir: cfg.DataDir}); err == nil {
		b.Close()
		t.Fatal("PG directory silently opened as SQLite")
	}
	a, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Close()
	cfg.DataDir = t.TempDir()
	if err = os.WriteFile(filepath.Join(cfg.DataDir, "plost.db"), []byte("existing SQLite"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := Open(cfg); err == nil {
		b.Close()
		t.Fatal("existing SQLite directory silently switched")
	}
}

func TestPostgresRejectsUnrelatedDatabase(t *testing.T) {
	dsn := postgresTestURL(t)
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE sites(id INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if a, err := Open(Config{DataDir: t.TempDir(), DatabaseEngine: "postgres", DatabaseURL: dsn}); err == nil {
		a.Close()
		t.Fatal("unrelated database accepted")
	}
	var ok bool
	if err = db.QueryRowContext(context.Background(), "SELECT to_regclass('public.plost_schema_version') IS NULL").Scan(&ok); err != nil || !ok {
		t.Fatal("unrelated database was modified")
	}
}

func TestPostgresParameters(t *testing.T) {
	q := `SELECT '?' AS "?", 'it''s ?' FROM sites WHERE id=? AND name=?`
	want := `SELECT '?' AS "?", 'it''s ?' FROM sites WHERE id=$1 AND name=$2`
	if got := postgresParams(q); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestInstallerDatabaseSettingsPrecedence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plost.env")
	if err := os.WriteFile(file, []byte("# ignored\nPLOST_DATABASE_DRIVER=postgres\nPLOST_DATABASE_URL=\"postgresql://owner@localhost/plost\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := Config{EnvFile: file}
	if err := DatabaseEnv(&cfg); err != nil || cfg.DatabaseEngine != "postgres" || cfg.DatabaseURL != "postgresql://owner@localhost/plost" {
		t.Fatal("installer file did not select the configured database")
	}
	t.Setenv("PLOST_DATABASE_URL", "postgres://owner@localhost/override")
	cfg = Config{EnvFile: file}
	if err := DatabaseEnv(&cfg); err != nil || cfg.DatabaseURL != "postgres://owner@localhost/override" {
		t.Fatal("service environment should take precedence")
	}
	cfg = Config{EnvFile: file, DatabaseEngine: "sqlite"}
	if err := DatabaseEnv(&cfg); err == nil {
		t.Fatal("conflicting driver and URL were silently accepted")
	}
}
