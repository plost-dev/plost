package plost

import (
	"context"
	"encoding/json"
	"github.com/plost-dev/plost/internal/opendb"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Opt-in only to retained synthetic data. In particular, the empty-window
// liveness call must stay bounded even when the site has a million events.
func TestOpenDBSyntheticMetricsLivenessAndFullWindow(t *testing.T) {
	root := os.Getenv("PLOST_OPENDB_SYNTHETIC_DIAGNOSIS")
	if root == "" {
		t.Skip("requires retained synthetic fixture")
	}
	if !strings.HasPrefix(filepath.Base(root), "plost-synthetic-scale-") {
		t.Fatal("synthetic fixture required")
	}
	var meta struct {
		SyntheticOnly            bool
		Source, Native, ReportAt string
		Rows                     int
	}
	b, err := os.ReadFile(filepath.Join(root, "synthetic-only.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &meta); err != nil || !meta.SyntheticOnly || meta.Rows != 1_000_000 || meta.Source != filepath.Join(root, "source", "plost.db") || meta.Native != filepath.Join(root, "native", "plost.odb") {
		t.Fatal("exact synthetic million-row fixture required")
	}
	lock, err := lockDirectory(filepath.Dir(meta.Native))
	if err != nil {
		t.Fatal(err)
	}
	defer unlockDirectory(lock)
	probe, err := readOnlyAuditDB(meta.Source)
	if err != nil {
		t.Fatal(err)
	}
	var fixtureLatest int64
	err = probe.QueryRow("SELECT max(timestamp) FROM events_v2 WHERE site_id=1").Scan(&fixtureLatest)
	if closeErr := probe.Close(); err != nil || closeErr != nil {
		t.Fatal("synthetic fixture liveness reference failed", err, closeErr)
	}
	if os.Getenv("PLOST_OPENDB_COLD_SYNTHETIC_HEAP") == "1" {
		coldSyntheticHeap(t, meta.Native)
	}
	db, err := opendb.OpenSQL(os.Getenv("OPENDB_TEST_LIBRARY"), meta.Native, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reader, err := opendb.OpenSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	app := &App{db: db, rdb: reader, cfg: Config{DatabaseEngine: "opendb"}}
	var uuid string
	var generation uint64
	if err = opendb.WithNative(t.Context(), db, func(d *opendb.DB) error { var e error; uuid, generation, e = d.Identity(); return e }); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, meta.ReportAt)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	start := time.Now()
	last, err := app.latestMetricEventAt(ctx, 1, time.Unix(fixtureLatest+1, 0))
	elapsed := time.Since(start)
	cancel()
	if err != nil || last == 0 || elapsed > 5*time.Second {
		t.Fatal("million-row liveness exceeded bounded index lookup", err, elapsed)
	}
	t.Logf("PASS cold million-row active-site liveness under five seconds: %s", elapsed)
	ctx, cancel = context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	var sequenceReads int
	ctx = opendb.ObserveSQLQueries(ctx, func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "nativeFrozenRange") {
			sequenceReads++
		}
	})
	empty, _, err := app.exactWindowMetrics(ctx, 1, 0, 0)
	if err != nil || empty != (windowMetrics{}) {
		t.Fatal("empty-window metrics changed", err)
	}
	counts, latest, err := app.exactWindowMetrics(ctx, 1, 0, at.Unix()+1)
	if err != nil || sequenceReads != 1 {
		t.Fatal("window did not use native sequence metadata exactly once", err, sequenceReads)
	}
	src, err := readOnlyAuditDB(meta.Source)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	source := &App{db: src, rdb: src, cfg: Config{DatabaseEngine: "sqlite"}}
	expected, wantLatest, err := source.exactWindowMetrics(ctx, 1, 0, at.Unix()+1)
	if err != nil || counts != expected || latest != wantLatest {
		t.Fatal("million-row five metrics or liveness differs from fixed SQLite", err)
	}
	if err = opendb.WithNative(t.Context(), db, func(d *opendb.DB) error {
		id, gen, e := d.Identity()
		if e == nil && (id != uuid || gen != generation) {
			t.Fatal("read-only metrics mutated synthetic data")
		}
		return e
	}); err != nil {
		t.Fatal(err)
	}
	t.Log("PASS million-row five-metric exact comparison and unchanged native generation")
}
