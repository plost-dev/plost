package plost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

func TestOpenDBReportStageKeepsDataProofWhenReportTimesOut(t *testing.T) {
	f := prepareCutoverFixture(t)
	path := filepath.Join(t.TempDir(), "complete.json")
	ctx, err := WithNativeReferenceTimeout(t.Context(), time.Nanosecond)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	if _, err = ProveNativeCutoverWithReports(ctx, f.snapshot, f.target, f.lib, path, at); err == nil {
		t.Fatal("timed-out reference accepted")
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("failed final proof published")
	}
	stage := path + ".data-verified.json"
	raw, err := os.ReadFile(stage)
	if err != nil {
		t.Fatal("completed data stage lost", err)
	}
	var data NativeCutoverProof
	if err = json.Unmarshal(raw, &data); err != nil || !validExactCheckpointAudit(data.FullAudit) || data.NativeUUID == "" || !data.ReportsAt.IsZero() || len(data.Reports) != 0 {
		t.Fatal("invalid separate data stage", err)
	}
	p, err := CompleteNativeCutoverReportProof(t.Context(), f.snapshot, f.target, f.lib, stage, path, at)
	if err != nil || len(p.Reports) != 4 || p.NativeGeneration != data.NativeGeneration || !p.ReportsAt.Equal(at) {
		t.Fatal("read-only report retry", err)
	}
	after, _ := os.ReadFile(stage)
	if string(raw) != string(after) {
		t.Fatal("data proof rewritten")
	}
	gen := nativeGenerationForTest(t, f)
	if _, err = CompleteNativeCutoverReportProof(t.Context(), f.snapshot, f.target, f.lib, stage, path, at); !os.IsExist(err) {
		t.Fatal("completed proof overwritten", err)
	}
	if nativeGenerationForTest(t, f) != gen {
		t.Fatal("report verification mutated candidate")
	}
}

func TestOpenDBReportStageRejectsChangedInputs(t *testing.T) {
	for _, kind := range []string{"candidate", "snapshot", "library", "data-proof", "live-source"} {
		t.Run(kind, func(t *testing.T) {
			f := prepareCutoverFixture(t)
			before := nativeGenerationForTest(t, f)
			source, library := f.snapshot, f.lib
			switch kind {
			case "candidate":
				db, err := opendb.OpenSQL(f.lib, f.target, false)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("INSERT INTO settings VALUES('report-stage-change','yes')")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
				before = nativeGenerationForTest(t, f)
			case "snapshot":
				db, err := openDB(f.snapshot)
				if err != nil {
					t.Fatal(err)
				}
				_, err = db.Exec("UPDATE sites SET name='changed snapshot'")
				db.Close()
				if err != nil {
					t.Fatal(err)
				}
			case "library":
				library = filepath.Join(t.TempDir(), "different-library")
				if err := os.WriteFile(library, []byte("different"), 0600); err != nil {
					t.Fatal(err)
				}
			case "data-proof":
				b, _ := os.ReadFile(f.proof)
				var p NativeCutoverProof
				json.Unmarshal(b, &p)
				p.FullAudit.Tables[0].SourceSHA256 = "changed"
				b, _ = json.Marshal(p)
				os.WriteFile(f.proof, b, 0600)
			case "live-source":
				source = f.source
			}
			path := filepath.Join(t.TempDir(), "rejected.json")
			if _, err := CompleteNativeCutoverReportProof(t.Context(), source, f.target, library, f.proof, path, time.Now().UTC()); err == nil {
				t.Fatal("changed input accepted")
			}
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal("rejected final proof published")
			}
			if nativeGenerationForTest(t, f) != before {
				t.Fatal("rejected report completion wrote candidate")
			}
		})
	}
}
