package plost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

func TestOpenDBCutoverProofIncludesReportsBeforePublication(t *testing.T) {
	f := prepareCutoverFixture(t)
	path := filepath.Join(t.TempDir(), "report-proof.json")
	at := time.Now().UTC().Truncate(time.Second)
	ctx, err := WithNativeReferenceTimeout(t.Context(), 15*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ProveNativeCutoverWithReports(ctx, f.snapshot, f.target, f.lib, path, at)
	if err != nil {
		t.Fatal(err)
	}
	if !p.FullAudit.Equal || len(p.Reports) != 4 || !p.ReportsAt.Equal(at) || p.SQLiteReferenceTimeoutSeconds != 900 {
		t.Fatal("missing fixed report audit")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var saved NativeCutoverProof
	if err = json.Unmarshal(b, &saved); err != nil || len(saved.Reports) != 4 || saved.NativeGeneration != p.NativeGeneration || saved.SQLiteReferenceTimeoutSeconds != 900 {
		t.Fatal("incomplete published receipt", err)
	}
	if _, err = FinalizeNativeCutover(t.Context(), f.source, f.target, f.lib, path); err != nil {
		t.Fatal(err)
	}
}

type cutoverFixture struct{ source, target, snapshot, binary, proof, lib string }

func prepareCutoverFixture(t *testing.T) cutoverFixture {
	t.Helper()
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("native library required")
	}
	x := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), Version: "synthetic"})
	x.setup(t)
	x.addSite(t, "cutover.example")
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','cutover.example','/old','old-user','old-session')", time.Now().Add(-24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	f := cutoverFixture{source: filepath.Join(x.app.cfg.DataDir, "plost.db"), binary: filepath.Join(t.TempDir(), "synthetic-binary"), snapshot: filepath.Join(t.TempDir(), "plost.db"), proof: filepath.Join(t.TempDir(), "proof.json"), lib: lib}
	if err := os.WriteFile(f.binary, []byte("synthetic-build-only"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := CaptureNativeMigrationSource(t.Context(), f.source, f.snapshot, f.binary); err != nil {
		t.Fatal(err)
	}
	before, err := migrationFileSHA(f.snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = CaptureNativeMigrationSource(t.Context(), f.source, f.snapshot, f.binary); err == nil {
		t.Fatal("capture overwrote fixed snapshot")
	}
	after, err := migrationFileSHA(f.snapshot)
	if err != nil || before != after {
		t.Fatal("existing snapshot changed", err)
	}
	cfg := Config{DataDir: t.TempDir(), OpenDBLibrary: lib}
	if err = ConvertSQLiteToOpenDB(t.Context(), f.snapshot, cfg); err != nil {
		t.Fatal(err)
	}
	f.target = filepath.Join(cfg.DataDir, "plost.odb")
	p, err := ProveNativeCutover(t.Context(), f.snapshot, f.target, lib, f.proof)
	if err != nil || !p.FullAudit.Equal || p.EventRows != 1 {
		t.Fatal("full proof", err)
	}
	if err = x.app.Close(); err != nil {
		t.Fatal(err)
	}
	return f
}
func nativeGenerationForTest(t *testing.T, f cutoverFixture) uint64 {
	t.Helper()
	db, err := opendb.OpenSQL(f.lib, f.target, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var generation uint64
	if err = opendb.WithNative(t.Context(), db, func(d *opendb.DB) error { _, g, e := d.Identity(); generation = g; return e }); err != nil {
		t.Fatal(err)
	}
	return generation
}
func TestOpenDBProvenCutoverPreservesTailAndMutableFields(t *testing.T) {
	f := prepareCutoverFixture(t)
	src, err := openDB(f.source)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err = src.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','cutover.example','/tail','new-user',?)", 200+i, i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = src.Exec("UPDATE sites SET name='Changed during online audit'; INSERT INTO settings VALUES('proof-tail','preserved')"); err != nil {
		t.Fatal(err)
	}
	src.Close()
	got, err := FinalizeNativeCutover(t.Context(), f.source, f.target, f.lib, f.proof)
	if err != nil || !got.Equal || got.PrefixRows != 1 {
		t.Fatal("final cutover", err)
	}
	full, err := AuditNativeData(t.Context(), f.source, f.target, f.lib, false)
	if err != nil || !full.Equal {
		t.Fatal("independent complete check after composed proof", err)
	}
	generation := nativeGenerationForTest(t, f)
	if _, err = FinalizeNativeCutover(t.Context(), f.source, f.target, f.lib, f.proof); err == nil {
		t.Fatal("reused a stale candidate proof")
	}
	if nativeGenerationForTest(t, f) != generation {
		t.Fatal("rejected proof mutated candidate")
	}
}
func TestOpenDBProvenCutoverRejectsChangedInputsBeforeWriting(t *testing.T) {
	for _, change := range []string{"deleted-prefix", "schema", "binary", "replaced-source", "candidate", "native-library"} {
		t.Run(change, func(t *testing.T) {
			f := prepareCutoverFixture(t)
			originalLibrary := f.lib
			switch change {
			case "deleted-prefix", "schema":
				db, err := openDB(f.source)
				if err != nil {
					t.Fatal(err)
				}
				q := "DELETE FROM events_v2"
				if change == "schema" {
					q = "CREATE TABLE unexpected(id INTEGER)"
				}
				_, err = db.Exec(q)
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "binary":
				if err := os.WriteFile(f.binary, []byte("changed-build"), 0600); err != nil {
					t.Fatal(err)
				}
			case "replaced-source":
				b, err := os.ReadFile(f.source)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.Rename(f.source, f.source+".old"); err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(f.source, b, 0600); err != nil {
					t.Fatal(err)
				}
			case "native-library":
				f.lib = filepath.Join(t.TempDir(), "wrong-library")
				if err := os.WriteFile(f.lib, []byte("different build"), 0600); err != nil {
					t.Fatal(err)
				}
			case "candidate":
				db, err := opendb.OpenSQL(f.lib, f.target, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("INSERT INTO settings VALUES('changed-candidate','yes')")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			probe := f
			probe.lib = originalLibrary
			before := nativeGenerationForTest(t, probe)
			if _, err := FinalizeNativeCutover(t.Context(), f.source, f.target, f.lib, f.proof); err == nil {
				t.Fatal("accepted changed", change)
			}
			if nativeGenerationForTest(t, probe) != before {
				t.Fatal("rejected input changed candidate")
			}
		})
	}
}

func TestOpenDBCutoverRejectsMutableEventWriter(t *testing.T) {
	f := prepareCutoverFixture(t)
	if err := os.WriteFile(f.binary, []byte("compiled SQL: UPDATE events_v2 SET pathname='changed'"), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "rejected.db")
	if _, err := CaptureNativeMigrationSource(t.Context(), f.source, snapshot, f.binary); err == nil {
		t.Fatal("accepted executable containing event updates")
	}
	if _, err := os.Stat(snapshot); !os.IsNotExist(err) {
		t.Fatal("rejected capture published output", err)
	}
}

func TestOpenDBServedCutoverReportMatchesSQLite(t *testing.T) {
	f := prepareCutoverFixture(t)
	cookie := filepath.Join(t.TempDir(), "verify-cookie.json")
	if err := os.Chmod(filepath.Dir(cookie), 0700); err != nil {
		t.Fatal(err)
	}
	if err := CreateNativeVerificationSession(t.Context(), f.target, f.lib, "ops.example", cookie); err != nil {
		t.Fatal(err)
	}
	x := newConfiguredTestApp(t, Config{DataDir: filepath.Dir(f.target), DatabaseEngine: "opendb", OpenDBLibrary: f.lib, Version: "test", MapboxToken: "pk.synthetic-http-verification"})
	// Normal traffic after the switch belongs in today's live heatmap but
	// must not change the frozen closed-period/cutover verification.
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','cutover.example','/new-live','new-live','new-live')", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	result, err := VerifyServedNativeReport(t.Context(), f.source, x.server.URL, "cutover.example", cookie, "period=yesterday&ui=1")
	if err != nil || result.Pageviews != 1 || !result.FrozenHeatmapVerified {
		t.Fatal("served report differs", result.Pageviews, err)
	}
}

func TestOpenDBServedCutoverReportWaitsForWarmupAndRejectsAuthenticationErrors(t *testing.T) {
	f := prepareCutoverFixture(t)
	cookie := filepath.Join(t.TempDir(), "verify-cookie.json")
	if err := os.Chmod(filepath.Dir(cookie), 0700); err != nil {
		t.Fatal(err)
	}
	if err := CreateNativeVerificationSession(t.Context(), f.target, f.lib, "ops.example", cookie); err != nil {
		t.Fatal(err)
	}
	x := newConfiguredTestApp(t, Config{DataDir: filepath.Dir(f.target), DatabaseEngine: "opendb", OpenDBLibrary: f.lib, Version: "test", MapboxToken: "pk.synthetic-http-verification"})
	for _, denied := range []bool{false, true} {
		var requests atomic.Int64
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			n := requests.Add(1)
			if denied {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if n == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			x.app.Handler().ServeHTTP(w, r)
		}))
		result, err := VerifyServedNativeReport(t.Context(), f.source, server.URL, "cutover.example", cookie, "period=yesterday&ui=1")
		server.Close()
		if denied {
			if err == nil || requests.Load() != 1 {
				t.Fatal("authentication error retried or accepted", requests.Load(), err)
			}
		} else if err != nil || result.Pageviews != 1 || requests.Load() != 3 {
			t.Fatal("warm historical report was not verified", requests.Load(), result.Pageviews, err)
		}
	}
}

func TestOpenDBServedCutoverReportRejectsWrongFrozenHeatmap(t *testing.T) {
	f := prepareCutoverFixture(t)
	cookie := filepath.Join(t.TempDir(), "verify-cookie.json")
	if err := os.Chmod(filepath.Dir(cookie), 0700); err != nil {
		t.Fatal(err)
	}
	if err := CreateNativeVerificationSession(t.Context(), f.target, f.lib, "ops.example", cookie); err != nil {
		t.Fatal(err)
	}
	x := newConfiguredTestApp(t, Config{DataDir: filepath.Dir(f.target), DatabaseEngine: "opendb", OpenDBLibrary: f.lib, Version: "test"})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/sites/cutover.example/parts" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"details":{"heatmap":[],"heatmapDays":[],"heatmapHour":0}}`))
			return
		}
		x.app.Handler().ServeHTTP(w, r)
	}))
	defer server.Close()
	result, err := VerifyServedNativeReport(t.Context(), f.source, server.URL, "cutover.example", cookie, "period=yesterday&ui=1")
	if err == nil || result.FrozenHeatmapVerified {
		t.Fatal("incorrect frozen heatmap accepted")
	}
}
