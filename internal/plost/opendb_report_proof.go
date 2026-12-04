package plost

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// CompleteNativeCutoverReportProof retries only the read-only report stage of a
// completed full-field/deep-index proof. Fixed-source bytes, library, UUID and
// generation must match; no data writes or partial report proof are permitted.
func CompleteNativeCutoverReportProof(ctx context.Context, snapshot, target, library, dataProofPath, proofPath string, at time.Time) (NativeCutoverProof, error) {
	var p NativeCutoverProof
	if at.IsZero() {
		return p, errors.New("fixed report cutoff required")
	}
	if _, err := os.Lstat(proofPath); err == nil {
		return p, os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return p, err
	}
	b, err := os.ReadFile(dataProofPath)
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p); err != nil {
		return p, err
	}
	if !validExactCheckpointAudit(p.FullAudit) || !p.AppendOnlyEvents || !p.Origin.BinaryLiteralEventMutationsAbsent || p.NativeUUID == "" || p.LibrarySHA256 == "" || !p.ReportsAt.IsZero() || len(p.Reports) != 0 || p.EventRows < 0 || p.EventMaxID < 0 {
		return p, errors.New("completed data/index stage proof required")
	}
	for _, t := range p.FullAudit.Tables {
		if t.Table == "events_v2" && t.SourceRows != p.EventRows {
			return p, errors.New("data proof event boundary differs")
		}
	}
	dev, ino, err := migrationFileIdentity(snapshot)
	if err != nil {
		return p, err
	}
	if dev == p.Origin.Device && ino == p.Origin.Inode {
		return p, errors.New("report completion requires a fixed snapshot, not the live source")
	}
	sourceLock, err := lockDirectory(filepath.Dir(snapshot))
	if err != nil {
		return p, err
	}
	defer unlockDirectory(sourceLock)
	targetLock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return p, err
	}
	defer unlockDirectory(targetLock)
	hash, err := migrationFileSHA(snapshot)
	if err != nil {
		return p, err
	}
	if hash != p.Origin.SnapshotSHA256 {
		return p, errors.New("fixed report source changed since data proof")
	}
	hash, err = migrationFileSHA(library)
	if err != nil {
		return p, err
	}
	if hash != p.LibrarySHA256 {
		return p, errors.New("report library changed since data proof")
	}
	src, err := readOnlyAuditDB(snapshot)
	if err != nil {
		return p, err
	}
	defer src.Close()
	dst, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return p, err
	}
	defer dst.Close()
	identity := func() error {
		return opendb.WithNative(ctx, dst, func(db *opendb.DB) error {
			id, gen, err := db.Identity()
			if err != nil {
				return err
			}
			if id != p.NativeUUID || gen != p.NativeGeneration {
				return errors.New("native candidate changed since data/index proof")
			}
			return nil
		})
	}
	if err = identity(); err != nil {
		return p, err
	}
	p.Reports, err = compareNativeReports(ctx, src, dst, at)
	if err != nil {
		return p, err
	}
	if err = identity(); err != nil {
		return p, err
	}
	p.ReportsAt = at.UTC()
	p.SQLiteReferenceTimeoutSeconds = int64(nativeReferenceTimeout(ctx) / time.Second)
	if err = writePrivateMigrationJSON(proofPath, p); err != nil {
		return p, err
	}
	return p, nil
}
