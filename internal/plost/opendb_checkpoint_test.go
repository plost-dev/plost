package plost

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/plost-dev/plost/internal/opendb"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func reportCheckpointFixture(t *testing.T) cutoverFixture {
	t.Helper()
	f := prepareCutoverFixture(t)
	f.proof = filepath.Join(t.TempDir(), "full-report-proof.json")
	if _, err := ProveNativeCutoverWithReports(t.Context(), f.snapshot, f.target, f.lib, f.proof, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	return f
}
func checkpointAppend(t *testing.T, f cutoverFixture, n int) {
	t.Helper()
	db, err := openDB(f.source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := 0; i < n; i++ {
		if _, err = db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','cutover.example','/new','new-user',?)", time.Now().Unix(), i); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.Exec("UPDATE sites SET name=?; INSERT INTO settings(key,value) VALUES('checkpoint-mutable',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", n, n); err != nil {
		t.Fatal(err)
	}
}
func checkpointCapture(t *testing.T, f cutoverFixture) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "plost.db")
	if _, err := CaptureNativeMigrationSource(t.Context(), f.source, p, f.binary); err != nil {
		t.Fatal(err)
	}
	return p
}
func TestOpenDBOnlineCheckpointRetainsFullProofAndVerifiesLastTail(t *testing.T) {
	f := reportCheckpointFixture(t)
	original, err := os.ReadFile(f.proof)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := lockDirectory(filepath.Dir(f.source))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if lock != nil {
			unlockDirectory(lock)
		}
	}()
	checkpointAppend(t, f, 10)
	snapshot := checkpointCapture(t, f)
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	sourceBefore, err := migrationFileSHA(f.source)
	if err != nil {
		t.Fatal(err)
	}
	c, err := AdvanceNativeCutoverCheckpoint(t.Context(), snapshot, f.target, f.lib, f.proof, path)
	if err != nil || c.EventRows != 11 || !c.SuffixAndMutableTables.Equal {
		t.Fatal("online checkpoint", err)
	}
	sourceAfter, err := migrationFileSHA(f.source)
	if err != nil || sourceBefore != sourceAfter {
		t.Fatal("online advance modified live SQLite", err)
	}
	saved, _ := os.ReadFile(f.proof)
	if !bytes.Equal(original, saved) {
		t.Fatal("full proof was rewritten")
	}
	audit, err := AuditNativeData(t.Context(), snapshot, f.target, f.lib, false)
	if err != nil || !audit.Equal {
		t.Fatal("independent snapshot whole-field audit", err)
	}
	before := nativeGenerationForTest(t, f)
	if _, err = AdvanceNativeCutoverCheckpoint(t.Context(), snapshot, f.target, f.lib, f.proof, filepath.Join(t.TempDir(), "reused.json")); err == nil {
		t.Fatal("accepted stale base generation")
	}
	if nativeGenerationForTest(t, f) != before {
		t.Fatal("rejected advance wrote candidate")
	}
	checkpointAppend(t, f, 5)
	if _, err = FinalizeNativeCutoverWithCheckpoint(t.Context(), f.source, f.target, f.lib, f.proof, path); err == nil {
		t.Fatal("finalized while source lock held")
	}
	unlockDirectory(lock)
	lock = nil
	result, err := FinalizeNativeCutoverWithCheckpoint(t.Context(), f.source, f.target, f.lib, f.proof, path)
	if err != nil || !result.Equal || result.PrefixRows != 11 {
		t.Fatal("last stopped tail", err)
	}
	audit, err = AuditNativeData(t.Context(), f.source, f.target, f.lib, false)
	if err != nil || !audit.Equal {
		t.Fatal("independent final whole-field audit", err)
	}
}

func TestOpenDBCheckpointRejectsBrokenChainBeforeMutation(t *testing.T) {
	f := reportCheckpointFixture(t)
	checkpointAppend(t, f, 3)
	snapshot := checkpointCapture(t, f)
	path := filepath.Join(t.TempDir(), "checkpoint.json")
	c, err := AdvanceNativeCutoverCheckpoint(t.Context(), snapshot, f.target, f.lib, f.proof, path)
	if err != nil {
		t.Fatal(err)
	}
	before := nativeGenerationForTest(t, f)
	for _, kind := range []string{"base-hash", "source", "library", "uuid", "generation", "rows", "table-hash", "duplicate-table"} {
		t.Run(kind, func(t *testing.T) {
			raw, _ := json.Marshal(c)
			var bad NativeTailCheckpoint
			json.Unmarshal(raw, &bad)
			switch kind {
			case "base-hash":
				bad.BaseProofSHA256 = "changed"
			case "source":
				bad.Origin.Inode++
			case "library":
				bad.LibrarySHA256 = "changed"
			case "uuid":
				bad.NativeUUID = "changed"
			case "generation":
				bad.NativeGeneration++
			case "rows":
				bad.EventRows++
			case "table-hash":
				bad.SuffixAndMutableTables.Tables[0].SourceSHA256 = "changed"
			case "duplicate-table":
				bad.SuffixAndMutableTables.Tables[1] = bad.SuffixAndMutableTables.Tables[0]
			}
			p := filepath.Join(t.TempDir(), "bad.json")
			b, _ := json.Marshal(bad)
			os.WriteFile(p, b, 0600)
			if _, err := FinalizeNativeCutoverWithCheckpoint(t.Context(), f.source, f.target, f.lib, f.proof, p); err == nil {
				t.Fatal("broken chain accepted")
			}
			if nativeGenerationForTest(t, f) != before {
				t.Fatal("rejection wrote candidate")
			}
		})
	}
}
func TestOpenDBCheckpointRejectsChangedSnapshotPrefixAndCandidate(t *testing.T) {
	for _, kind := range []string{"snapshot-hash", "deleted-prefix", "candidate", "origin", "live-schema", "cancelled", "source-hardlink"} {
		t.Run(kind, func(t *testing.T) {
			f := reportCheckpointFixture(t)
			checkpointAppend(t, f, 2)
			if kind == "deleted-prefix" {
				db, _ := openDB(f.source)
				_, err := db.Exec("DELETE FROM events_v2 WHERE id=1")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			snapshot := checkpointCapture(t, f)
			switch kind {
			case "snapshot-hash":
				db, _ := openDB(snapshot)
				_, err := db.Exec("UPDATE sites SET name='changed snapshot'")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "candidate":
				db, err := opendb.OpenSQL(f.lib, f.target, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("INSERT INTO settings VALUES('unexpected','yes')")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "origin":
				b, _ := os.ReadFile(snapshot + ".origin.json")
				var o NativeSnapshotOrigin
				json.Unmarshal(b, &o)
				o.Inode++
				b, _ = json.Marshal(o)
				os.WriteFile(snapshot+".origin.json", b, 0600)
			}
			if kind == "live-schema" {
				db, _ := openDB(f.source)
				_, err := db.Exec("CREATE TABLE unexpected_checkpoint(id INTEGER)")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if kind == "source-hardlink" {
				next := filepath.Join(t.TempDir(), "plost.db")
				if err := os.Link(f.source, next); err != nil {
					t.Fatal(err)
				}
				b, _ := os.ReadFile(snapshot + ".origin.json")
				var o NativeSnapshotOrigin
				json.Unmarshal(b, &o)
				o.SnapshotSHA256, _ = migrationFileSHA(next)
				b, _ = json.Marshal(o)
				os.WriteFile(next+".origin.json", b, 0600)
				snapshot = next
			}
			ctx := t.Context()
			if kind == "cancelled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			before := nativeGenerationForTest(t, f)
			path := filepath.Join(t.TempDir(), "checkpoint.json")
			if _, err := AdvanceNativeCutoverCheckpoint(ctx, snapshot, f.target, f.lib, f.proof, path); err == nil {
				t.Fatal("changed input accepted")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("failed checkpoint published")
			}
			if nativeGenerationForTest(t, f) != before {
				t.Fatal("rejected input wrote candidate")
			}
		})
	}
}
