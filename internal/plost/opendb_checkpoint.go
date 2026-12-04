package plost

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"github.com/plost-dev/plost/internal/opendb"
)

// A checkpoint extends an immutable full proof by an independently verified
// append-only suffix and ALL mutable fields. It does not replace the full audit
// hashes or claim its old fixed-cutoff reports include newer traffic.
// The source stays online: synchronization reads only a newly captured, fixed
// snapshot. The final stopped-source synchronization verifies the remaining tail.
type NativeTailCheckpoint struct {
	BaseProofSHA256           string
	Origin                    NativeSnapshotOrigin
	LibrarySHA256, NativeUUID string
	NativeGeneration          uint64
	EventMaxID, EventRows     int64
	SuffixAndMutableTables    NativeDataAudit
}

func loadCheckpointBase(path string) (NativeCutoverProof, []byte, error) {
	var p NativeCutoverProof
	b, err := os.ReadFile(path)
	if err != nil {
		return p, nil, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, nil, err
	}
	if !p.FullAudit.Equal || len(p.FullAudit.Tables) != 14 || !p.AppendOnlyEvents || p.ReportsAt.IsZero() || len(p.Reports) == 0 || !p.Origin.BinaryLiteralEventMutationsAbsent || p.NativeUUID == "" || p.LibrarySHA256 == "" {
		return p, nil, errors.New("checkpoint requires a full row/integrity/report proof")
	}
	if !validExactCheckpointAudit(p.FullAudit) || p.EventRows < 0 || p.EventMaxID < 0 {
		return p, nil, errors.New("invalid full row proof")
	}
	for _, t := range p.FullAudit.Tables {
		if t.Table == "events_v2" && t.SourceRows != p.EventRows {
			return p, nil, errors.New("full proof event boundary differs")
		}
	}
	for _, r := range p.Reports {
		if r.OpenDBMilliseconds < 0 || r.OpenDBMilliseconds > 180000 {
			return p, nil, errors.New("native report proof exceeds deadline")
		}
	}
	return p, b, nil
}

func validExactCheckpointAudit(a NativeDataAudit) bool {
	if !a.Equal || len(a.Tables) != len(portableTables) {
		return false
	}
	for i, t := range a.Tables {
		if t.Table != portableTables[i] || t.SourceRows < 0 || t.SourceRows != t.TargetRows || t.SourceSHA256 != t.TargetSHA256 || len(t.SourceSHA256) != 64 {
			return false
		}
		if _, err := hex.DecodeString(t.SourceSHA256); err != nil {
			return false
		}
	}
	return true
}

func sameCheckpointOrigin(a, b NativeSnapshotOrigin) bool {
	return a.Source == b.Source && a.Binary == b.Binary && a.BinarySHA256 == b.BinarySHA256 && a.Device == b.Device && a.Inode == b.Inode && a.SchemaVersion == b.SchemaVersion && a.BinaryLiteralEventMutationsAbsent && b.BinaryLiteralEventMutationsAbsent
}

func checkpointPrefix(ctx context.Context, src *sql.DB, p NativeCutoverProof) error {
	var objects, total, tail int64
	if err := src.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type IN ('trigger','view')").Scan(&objects); err != nil {
		return err
	}
	if objects != 0 {
		return errors.New("checkpoint source schema changed")
	}
	if err := src.QueryRowContext(ctx, "SELECT count(*) FROM events_v2").Scan(&total); err != nil {
		return err
	}
	if err := src.QueryRowContext(ctx, "SELECT count(*) FROM events_v2 WHERE id>?", p.EventMaxID).Scan(&tail); err != nil {
		return err
	}
	if total-tail != p.EventRows {
		return errors.New("checkpoint source prefix changed")
	}
	return nil
}

// AdvanceNativeCutoverCheckpoint is deliberately a single advance from a full
// proof. Candidate changes invalidate reuse through the generation pin.
func AdvanceNativeCutoverCheckpoint(ctx context.Context, snapshot, target, library, proofPath, checkpointPath string) (NativeTailCheckpoint, error) {
	var c NativeTailCheckpoint
	p, b, err := loadCheckpointBase(proofPath)
	if err != nil {
		return c, err
	}
	if _, err = os.Lstat(checkpointPath); err == nil {
		return c, os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	origin, err := os.ReadFile(snapshot + ".origin.json")
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(origin, &c.Origin); err != nil {
		return c, err
	}
	if !sameCheckpointOrigin(p.Origin, c.Origin) || c.Origin.CreatedUTC.Before(p.Origin.CreatedUTC) {
		return c, errors.New("checkpoint belongs to another source or older capture")
	}
	snapshotDev, snapshotIno, err := migrationFileIdentity(snapshot)
	if err != nil {
		return c, err
	}
	if snapshotDev == c.Origin.Device && snapshotIno == c.Origin.Inode {
		return c, errors.New("checkpoint requires a separate fixed snapshot, not the live source")
	}
	hash, err := migrationFileSHA(snapshot)
	if err != nil {
		return c, err
	}
	if hash != c.Origin.SnapshotSHA256 {
		return c, errors.New("checkpoint snapshot changed")
	}
	c.LibrarySHA256, err = migrationFileSHA(library)
	if err != nil {
		return c, err
	}
	if c.LibrarySHA256 != p.LibrarySHA256 {
		return c, errors.New("checkpoint native library changed")
	}
	sum := sha256.Sum256(b)
	c.BaseProofSHA256 = hex.EncodeToString(sum[:])
	scope := &nativeAuditScope{eventAfter: &p.EventMaxID, skipFullCheck: true}
	scope.before = func(src, dst *sql.DB) error {
		dev, ino, err := migrationFileIdentity(p.Origin.Source)
		if err != nil {
			return err
		}
		binary, err := migrationFileSHA(p.Origin.Binary)
		if err != nil {
			return err
		}
		if dev != p.Origin.Device || ino != p.Origin.Inode || binary != p.Origin.BinarySHA256 {
			return errors.New("live source identity or binary changed")
		}
		// VACUUM INTO creates a new schema_version in the captured file.
		// Pin the live installation's schema cookie, not that new file's cookie.
		live, err := readOnlyAuditDB(p.Origin.Source)
		if err != nil {
			return err
		}
		var schema, objects int64
		err = live.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&schema)
		if err == nil {
			err = live.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type IN ('trigger','view')").Scan(&objects)
		}
		closeErr := live.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if schema != p.Origin.SchemaVersion || objects != 0 {
			return errors.New("live source schema changed")
		}
		if err = checkpointPrefix(ctx, src, p); err != nil {
			return err
		}
		return opendb.WithNative(ctx, dst, func(db *opendb.DB) error {
			id, gen, err := db.Identity()
			if err != nil {
				return err
			}
			if id != p.NativeUUID || gen != p.NativeGeneration {
				return errors.New("checkpoint candidate changed since full proof")
			}
			return nil
		})
	}
	scope.verified = func(src, dst *sql.DB, a NativeDataAudit) error {
		if !a.Equal {
			return errors.New("checkpoint suffix or mutable fields differ")
		}
		c.SuffixAndMutableTables = a
		if err := src.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0),count(*) FROM events_v2").Scan(&c.EventMaxID, &c.EventRows); err != nil {
			return err
		}
		return opendb.WithNative(ctx, dst, func(db *opendb.DB) error {
			var err error
			c.NativeUUID, c.NativeGeneration, err = db.Identity()
			return err
		})
	}
	if _, err = auditNativeData(ctx, snapshot, target, library, true, scope); err != nil {
		return c, err
	}
	if err = writePrivateMigrationJSON(checkpointPath, c); err != nil {
		return c, err
	}
	return c, nil
}

func FinalizeNativeCutoverWithCheckpoint(ctx context.Context, source, target, library, proofPath, checkpointPath string) (NativeCutoverResult, error) {
	var result NativeCutoverResult
	p, b, err := loadCheckpointBase(proofPath)
	if err != nil {
		return result, err
	}
	raw, err := os.ReadFile(checkpointPath)
	if err != nil {
		return result, err
	}
	var c NativeTailCheckpoint
	if err = json.Unmarshal(raw, &c); err != nil {
		return result, err
	}
	sum := sha256.Sum256(b)
	if c.BaseProofSHA256 != hex.EncodeToString(sum[:]) || !sameCheckpointOrigin(p.Origin, c.Origin) || c.Origin.CreatedUTC.Before(p.Origin.CreatedUTC) || c.NativeUUID != p.NativeUUID || c.LibrarySHA256 != p.LibrarySHA256 || c.NativeGeneration < p.NativeGeneration || c.EventMaxID < p.EventMaxID || c.EventRows < p.EventRows || !validExactCheckpointAudit(c.SuffixAndMutableTables) {
		return result, errors.New("invalid append-only checkpoint chain")
	}
	foundEvents := false
	for _, t := range c.SuffixAndMutableTables.Tables {
		if t.SourceRows != t.TargetRows || t.SourceSHA256 != t.TargetSHA256 {
			return result, errors.New("invalid checkpoint row audit")
		}
		if t.Table == "events_v2" {
			foundEvents = true
			if t.SourceRows != c.EventRows-p.EventRows {
				return result, errors.New("checkpoint event count chain differs")
			}
		}
	}
	if !foundEvents {
		return result, errors.New("checkpoint lacks event suffix audit")
	}
	// Keep the original full proof on disk unchanged. Only this in-memory boundary
	// advances; the final result hashes both receipts in their exact order.
	p.NativeGeneration = c.NativeGeneration
	p.EventMaxID = c.EventMaxID
	p.EventRows = c.EventRows
	p.Origin = c.Origin
	chain := append(append([]byte{}, b...), raw...)
	return finalizeNativeCutoverProof(ctx, source, target, library, p, chain)
}
