package plost

import (
	"bytes"
	"github.com/plost-dev/plost/internal/opendb"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newNativeTestApp(t *testing.T) *testApp {
	t.Helper()
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("set OPENDB_TEST_LIBRARY for real OpenDB application acceptance")
	}
	return newConfiguredTestApp(t, Config{DatabaseEngine: "opendb", OpenDBLibrary: lib, DataDir: t.TempDir(), Version: "test"})
}
func TestOpenDBApplicationBootstrapAndCollection(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "native.example")
	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain=?", "native.example").Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	if err := x.app.persistBatch([]*ingest{{epoch: x.app.epoch, event: Event{SiteID: siteID, At: 1733000000, Name: "pageview", Hostname: "native.example", Path: "/", UserID: "visitor-native-123", Props: "{}"}}}); err != nil {
		t.Fatal(err)
	}
	var users int
	if err := x.app.db.QueryRow("SELECT count(*) FROM users").Scan(&users); err != nil || users != 1 {
		t.Fatal(users, err)
	}
	var id int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain=?", "native.example").Scan(&id); err != nil {
		t.Fatal(err)
	}
	var events int
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=?", id).Scan(&events); err != nil || events != 1 {
		t.Fatal(events, err)
	}
	var sequence int64
	if err := x.app.db.QueryRow("SELECT seq FROM opendb_sequences() WHERE name='events_v2'").Scan(&sequence); err != nil || sequence != 1 {
		t.Fatal(sequence, err)
	}
	var version string
	if err := x.app.db.QueryRow("SELECT value FROM settings WHERE key='opendb_schema_version'").Scan(&version); err != nil || version != "1" {
		t.Fatal(version, err)
	}
}

func TestOpenDBPortableBackupRestore(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "native.example")
	x.event(t, "native.example", "visitor-native-123", "/saved")
	backup := backupForRestore(t, x)
	x.event(t, "native.example", "visitor-native-456", "/discard")
	restoreAndLogin(t, x, backup)
	var n int
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	x.event(t, "native.example", "visitor-native-789", "/after")
	if err := x.app.db.QueryRow("SELECT max(id) FROM events_v2").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}

func TestOpenDBMigrationAndLongEvents(t *testing.T) {
	source := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "test"})
	source.setup(t)
	source.addSite(t, "native.example")
	source.event(t, "native.example", "visitor-before-123", "/saved")
	// Deleted high IDs must not be reused following migration or restoration.
	if _, err := source.app.db.Exec("UPDATE sqlite_sequence SET seq=999 WHERE name='events_v2'"); err != nil {
		t.Fatal(err)
	}
	if err := source.app.Close(); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	cfg := Config{DataDir: t.TempDir(), DatabaseEngine: "opendb", OpenDBLibrary: os.Getenv("OPENDB_TEST_LIBRARY"), Version: "test"}
	if cfg.OpenDBLibrary == "" {
		t.Skip("set OPENDB_TEST_LIBRARY")
	}
	if err := ConvertSQLiteToOpenDB(ctx, filepath.Join(source.app.cfg.DataDir, "plost.db"), cfg); err != nil {
		t.Fatal(err)
	}
	x := newConfiguredTestApp(t, cfg)
	x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, 200)
	x.event(t, "native.example", "visitor-native-123", "/"+strings.Repeat("x", 3500))
	var id int
	if err := x.app.db.QueryRow("SELECT max(id) FROM events_v2").Scan(&id); err != nil || id != 1000 {
		t.Fatal(id, err)
	}
	var site int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='native.example'").Scan(&site); err != nil {
		t.Fatal(err)
	}
	if err := x.app.persistBatch([]*ingest{{epoch: x.app.epoch, event: Event{SiteID: site, At: unixNow(), Name: "long-property", Hostname: "native.example", Path: "/long", UserID: "visitor-long-123", Props: `{"detail":"` + strings.Repeat("属性", 6000) + `"}`}}}); err != nil {
		t.Fatal(err)
	}
	backup := backupForRestore(t, x)
	restoreAndLogin(t, x, backup)
	var n int
	if err := x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
	if err := ConvertSQLiteToOpenDB(ctx, filepath.Join(source.app.cfg.DataDir, "plost.db"), cfg); err == nil {
		t.Fatal("conversion overwrote occupied destination")
	}
}

func TestOpenDBDetailedReports(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	x.addSite(t, "other.com")
	x.event(t, "example.com", "ui-visitor-one", "/one")
	x.event(t, "example.com", "ui-visitor-one", "/two")
	x.event(t, "example.com", "ui-visitor-two", "/one")
	rng, err := parseRange(url.Values{"period": {"7d"}}, "Asia/Tashkent")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = x.app.reportDetails(t.Context(), Site{ID: 1, Timezone: "Asia/Tashkent"}, rng, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = x.app.series(t.Context(), 1, rng, nil); err != nil {
		t.Fatal(err)
	}
}

func TestOpenDBNativeUmamiImport(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	cfg := x.app.cfg
	if err := x.app.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.DatabaseEngine = "OpenDB"
	imp, err := OpenConfiguredImporter(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	defer imp.Close()
	opts := ImportOptions{Sites: map[string]string{fixA: "example.com", fixB: "nyc.example.com"}, CreateSites: true, Timezone: "America/New_York", Apply: true}
	report, err := imp.Run(t.Context(), umamiFixture(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Sites) != 2 || report.Sites[0].Inserted == 0 {
		t.Fatal("import did not publish rows")
	}
	repeated, err := imp.Run(t.Context(), umamiFixture(), opts)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range repeated.Sites {
		if s.Inserted != 0 {
			t.Fatal("import duplicated source events")
		}
	}
	rollback, err := imp.RollbackUmami(t.Context(), "example.com", true)
	if err != nil || rollback.Removed == 0 {
		t.Fatal(rollback, err)
	}
	var remaining int
	if err = imp.db.QueryRow("SELECT count(*) FROM events_v2 WHERE site_id=(SELECT id FROM sites WHERE domain='nyc.example.com')").Scan(&remaining); err != nil || remaining == 0 {
		t.Fatal("rollback affected another site", remaining, err)
	}
}

func TestOpenDBFailedRestoreKeepsLiveDatabase(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "native.example")
	x.event(t, "native.example", "visitor-original-123", "/saved")
	archive := filepath.Join(t.TempDir(), "invalid-secret.db")
	if err := x.app.snapshot(t.Context(), archive); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(archive)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("UPDATE settings SET value='invalid' WHERE key='visitor_secret'")
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	x.app.mu.Lock()
	err = x.app.replaceDatabase(t.Context(), archive, "")
	x.app.mu.Unlock()
	if err == nil {
		t.Fatal("accepted invalid visitor secret")
	}
	x.event(t, "native.example", "visitor-after-123", "/after")
	var n int
	if err = x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
}
func TestOpenDBMissingDatabaseDoesNotInitializeEmpty(t *testing.T) {
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("set OPENDB_TEST_LIBRARY")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".plost-opendb"), []byte("opendb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a, err := Open(Config{DataDir: dir, DatabaseEngine: "opendb", OpenDBLibrary: lib})
	if err == nil {
		a.Close()
		t.Fatal("recreated missing installation database")
	}
	if _, err = os.Stat(filepath.Join(dir, "plost.odb")); !os.IsNotExist(err) {
		t.Fatal("unexpected native file", err)
	}
}

func TestOpenDBFinalSynchronizationAndIndependentAudit(t *testing.T) {
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("set OPENDB_TEST_LIBRARY")
	}
	x := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "test"})
	x.setup(t)
	x.addSite(t, "first.example")
	x.addSite(t, "second.example")
	x.event(t, "first.example", "browser-first-123", "/first")
	x.event(t, "second.example", "browser-second-123", "/second")
	cfg := Config{DataDir: t.TempDir(), DatabaseEngine: "opendb", OpenDBLibrary: lib}
	source := filepath.Join(x.app.cfg.DataDir, "plost.db")
	if err := x.app.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ConvertSQLiteToOpenDB(t.Context(), source, cfg); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(cfg.DataDir, "plost.odb")
	audit, err := AuditNativeData(t.Context(), source, target, lib, true)
	if err != nil || !audit.Equal {
		t.Fatal("initial exact synchronization", audit, err)
	}
	db, err := openDB(source)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE sites SET name='Changed name' WHERE id=2; INSERT INTO settings VALUES('cutover-proof','updated'); DELETE FROM sites WHERE id=1; INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(2,100,'pageview','second.example','/tail','tail-user','tail-visit')"); err != nil {
		db.Close()
		t.Fatal(err)
	}
	db.Close()
	before, err := AuditNativeData(t.Context(), source, target, lib, false)
	if err != nil || before.Equal {
		t.Fatal("read-only audit missed changes", before, err)
	}
	after, err := AuditNativeData(t.Context(), source, target, lib, true)
	if err != nil || !after.Equal {
		t.Fatal("final synchronization failed", after, err)
	}
	for _, table := range after.Tables {
		if table.Changed != 0 || table.SourceSHA256 != table.TargetSHA256 || table.SourceRows != table.TargetRows {
			t.Fatal("table mismatch", table.Table)
		}
	}
	results, err := AuditNativeReports(t.Context(), source, target, lib, time.Now())
	if err != nil || len(results) != 4 {
		t.Fatal("independent full report matrix", len(results), err)
	}
	// Simulate new committed traffic after cutover; rollback must retain it.
	native, err := opendb.OpenSQL(lib, target, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = native.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(2,200,'pageview','second.example','/post-cutover','new-user','new-visit')")
	native.Close()
	if err != nil {
		t.Fatal(err)
	}
	rollback := filepath.Join(t.TempDir(), "plost.db")
	if err = ExportNativeSQLite(t.Context(), target, rollback, lib); err != nil {
		t.Fatal("rollback export", err)
	}
	beforeBytes, err := os.ReadFile(rollback)
	if err != nil {
		t.Fatal(err)
	}
	if err = ExportNativeSQLite(t.Context(), target, rollback, lib); err == nil {
		t.Fatal("rollback export overwrote existing file")
	}
	afterBytes, err := os.ReadFile(rollback)
	if err != nil || !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatal("existing rollback file changed", err)
	}
	verified, err := AuditNativeData(t.Context(), rollback, target, lib, false)
	if err != nil || !verified.Equal {
		t.Fatal("rollback lost committed data", err)
	}
}

func TestOpenDBHeldReportReaderDoesNotDropCollection(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "native.example")
	x.event(t, "native.example", "first-browser-123", "/first")
	rows, err := x.app.rdb.Query("SELECT id,pathname FROM events_v2 ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	started := time.Now()
	x.event(t, "native.example", "second-browser-123", "/second")
	if time.Since(started) > 2*time.Second {
		t.Fatal("collection waited for historical reader")
	}
	var count int
	if err = x.app.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&count); err != nil || count != 2 {
		t.Fatal("collection was lost", count, err)
	}
	var seen int
	for rows.Next() {
		var id int64
		var path string
		if err = rows.Scan(&id, &path); err != nil {
			t.Fatal(err)
		}
		seen++
	}
	if err = rows.Err(); err != nil || seen != 1 {
		t.Fatal("reader snapshot changed", seen, err)
	}
}
