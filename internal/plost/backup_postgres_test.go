package plost

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPostgresPortableWebAndScheduledBackup(t *testing.T) {
	pg := newPostgresTestApp(t)
	pg.setup(t)
	lite := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "test", DatabaseEngine: "sqlite"})
	lite.setup(t)
	lite.addSite(t, "portable.example")
	icon := []byte{0, 0xff, 1, 0, 42}
	if _, err := lite.app.db.Exec("INSERT INTO site_icons(site_id,type,data,updated_at) VALUES(1,'image/png',?,1)", icon); err != nil {
		t.Fatal(err)
	}
	_, err := lite.app.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<303)
INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id)
SELECT 1, strftime('%s','now')-30,'pageview','portable.example','/a?b=''c','user-'||i,'visit-'||i FROM n`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = lite.app.db.Exec("UPDATE sqlite_sequence SET seq=527 WHERE name='events_v2'"); err != nil {
		t.Fatal(err)
	}
	aVerify := func(x *testApp) {
		t.Helper()
		var got []byte
		if err := x.app.db.QueryRow("SELECT data FROM site_icons WHERE site_id=1").Scan(&got); err != nil || !bytes.Equal(got, icon) {
			t.Fatal("backup lost binary data")
		}
		var events int
		if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE pathname=?", "/a?b='c").Scan(&events); err != nil || events != 303 {
			t.Fatal("backup lost batched events or text")
		}
		if !bytes.Equal(x.app.secret, lite.app.secret) {
			t.Fatal("visitor hashing secret changed")
		}
	}
	restore := func(x *testApp, archive []byte) {
		t.Helper()
		var token struct{ ValidationToken string }
		if err := json.Unmarshal(x.upload(t, "/api/backup/validate", archive, "", 200), &token); err != nil || token.ValidationToken == "" {
			t.Fatal("validation ticket missing")
		}
		postTicketRestore(t, x, token.ValidationToken, testPassword, 200)
		x.call(t, "GET", "/api/sites?fields=identity", nil, 401)
		x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, 200)
	}
	path, _ := prepareTicketBackup(t, lite)
	_, archive := getTicketBackup(t, lite, path, 200)
	restore(pg, archive)
	aVerify(pg)
	var next int64
	query := "INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,1,'event','portable.example','/','next','next') RETURNING id"
	if err = pg.app.db.QueryRow(query).Scan(&next); err != nil || next != 528 {
		t.Fatalf("wrong next id after PostgreSQL restore: %d, %v", next, err)
	}
	if _, err = pg.app.db.Exec("DELETE FROM events_v2 WHERE id=?", next); err != nil {
		t.Fatal(err)
	}
	safety, err := filepath.Glob(filepath.Join(pg.app.cfg.DataDir, "backups", "before-restore-*.db"))
	if err != nil || len(safety) != 1 || validateDatabase(t.Context(), safety[0]) != nil {
		t.Fatal("missing valid safety snapshot")
	}
	// Test the scheduled writer separately; it uses the environment's encryption password.
	pg.app.mu.Lock()
	pg.app.cfg.BackupPassword = testBackupPassword
	pg.app.mu.Unlock()
	if _, err = pg.app.db.Exec("UPDATE backup_settings SET keep=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	name, err := pg.app.writeBackup(t.Context(), "manual")
	if err != nil {
		t.Fatal(err)
	}
	scheduled, err := os.ReadFile(filepath.Join(pg.app.scheduledDir(), name))
	if err != nil || !bytes.HasPrefix(scheduled, []byte(backupMagic)) {
		t.Fatal("invalid scheduled PostgreSQL archive")
	}
	path, _ = prepareTicketBackup(t, pg)
	_, pgArchive := getTicketBackup(t, pg, path, 200)
	restore(lite, pgArchive)
	aVerify(lite)
	if err = lite.app.db.QueryRow(query).Scan(&next); err != nil || next != 529 {
		t.Fatalf("wrong next id after SQLite restore: %d, %v", next, err)
	}
	restore(pg, scheduled)
	aVerify(pg)
}

func TestPostgresFailedRestoreRollsBackAllTables(t *testing.T) {
	pg := newPostgresTestApp(t)
	pg.setup(t)
	pg.addSite(t, "keep.test")
	lite := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "test", DatabaseEngine: "sqlite"})
	lite.setup(t)
	lite.addSite(t, "incoming.test")
	// SQLite permits a TEXT value in an INTEGER column. A PG constraint error can
	// occur after the tables have been cleared and multiple tables have been copied.
	if _, err := lite.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,'invalid-time','event','incoming.test','/','x','x')"); err != nil {
		t.Fatal(err)
	}
	original := append([]byte(nil), pg.app.secret...)
	_, err := restorePostgres(t.Context(), pg.app.db, filepath.Join(lite.app.cfg.DataDir, "plost.db"))
	if err == nil {
		t.Fatal("incompatible event unexpectedly accepted")
	}
	var name string
	if err := pg.app.db.QueryRow("SELECT domain FROM sites").Scan(&name); err != nil || name != "keep.test" || !bytes.Equal(original, pg.app.secret) {
		t.Fatal("failed restore changed existing data")
	}
	var session int
	if err := pg.app.db.QueryRow("SELECT count(*) FROM sessions").Scan(&session); err != nil || session == 0 {
		t.Fatal("failed restore revoked the current session")
	}
	if _, err = lite.app.db.Exec("CREATE TABLE custom_notes(body TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err = preparePostgresRestore(t.Context(), pg.app.db, filepath.Join(lite.app.cfg.DataDir, "plost.db")); err == nil {
		t.Fatal("archive with an unsupported table would silently lose data")
	}
}

func TestPostgresSnapshotKeepsOneViewDuringCollection(t *testing.T) {
	pg := newPostgresTestApp(t)
	pg.setup(t)
	pg.addSite(t, "consistent.test")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	db := pg.app.db
	if _, err := db.Exec("INSERT INTO settings(key,value) VALUES('portable-fixture','before')"); err != nil {
		t.Fatal(err)
	}
	writer, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	if _, err = writer.Exec("LOCK TABLE events_v2 IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "snapshot.db")
	done := make(chan error, 1)
	go func() { done <- postgresSnapshot(ctx, pg.app.rdb, archive) }()
	// Let the archive read settings, then stop its event-table scan until a writer
	// commits both an event and a settings update. Both must be absent in the archive.
	for {
		var waiting bool
		err = writer.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND pid<>pg_backend_pid() AND wait_event_type='Lock'
			AND query='SELECT * FROM events_v2 LIMIT 0')`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		// Refresh PostgreSQL's transaction-local snapshot of the stats view.
		if _, err = writer.Exec("SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatalf("snapshot finished before event transaction: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if _, err = writer.Exec("UPDATE settings SET value='after' WHERE key='portable-fixture'"); err != nil {
		t.Fatal(err)
	}
	if _, err = writer.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,1,'event','consistent.test','/','x','x')"); err != nil {
		t.Fatal(err)
	}
	if err = writer.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	out, err := openDB(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	var marker string
	var events int
	if err = out.QueryRow("SELECT value FROM settings WHERE key='portable-fixture'").Scan(&marker); err != nil {
		t.Fatal(err)
	}
	if err = out.QueryRow("SELECT count(*) FROM events_v2").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if marker != "before" || events != 0 {
		t.Fatal("archive copied tables from different generations")
	}
}
