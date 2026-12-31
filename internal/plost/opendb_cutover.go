package plost

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// Fast cutover relies on the audited Plost event log being append-only while the
// source is running. All old event fields are independently checked beforehand;
// stop/lock the source for the final suffix and all mutable-table reconciliation.
// Any source replacement, schema/binary change, prefix deletion or candidate
// mutation invalidates the proof. This is never a generic mutable-table shortcut.
type NativeSnapshotOrigin struct {
	BinaryLiteralEventMutationsAbsent bool
	Source, Binary, BinarySHA256      string
	Device, Inode                     uint64
	SchemaVersion                     int64
	SchemaSHA256                      string
	SnapshotSHA256                    string
	CreatedUTC                        time.Time
}

func migrationSchemaSHA(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, "SELECT type,name,tbl_name,COALESCE(sql,'') FROM sqlite_master WHERE name NOT LIKE 'sqlite_stat%' ORDER BY type,name,tbl_name")
	if err != nil {
		return "", err
	}
	defer rows.Close()
	h := sha256.New()
	for rows.Next() {
		var typ, name, tbl, sqlText string
		if err = rows.Scan(&typ, &name, &tbl, &sqlText); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", typ, name, tbl, sqlText)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
type NativeCutoverProof struct {
	LibrarySHA256                 string
	AppendOnlyEvents              bool
	Origin                        NativeSnapshotOrigin
	NativeUUID                    string
	NativeGeneration              uint64
	EventMaxID, EventRows         int64
	FullAudit                     NativeDataAudit
	ReportsAt                     time.Time
	Reports                       []NativeReportAudit
	SQLiteReferenceTimeoutSeconds int64
}
type NativeCutoverResult struct {
	Equal                  bool
	PrefixRows             int64
	PrefixProofSHA256      string
	SuffixAndMutableTables NativeDataAudit
}

func migrationFileSHA(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func migrationFileIdentity(path string) (uint64, uint64, error) {
	f, err := os.Lstat(path)
	if err != nil {
		return 0, 0, err
	}
	if !f.Mode().IsRegular() {
		return 0, 0, errors.New("migration source must be a regular file")
	}
	st, ok := f.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, errors.New("file identity unavailable")
	}
	return uint64(st.Dev), uint64(st.Ino), nil
}
func writePrivateMigrationJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	good := false
	defer func() {
		f.Close()
		if !good {
			os.Remove(path)
		}
	}()
	if _, err = f.Write(append(b, '\n')); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = syncOpenDBDir(filepath.Dir(path)); err != nil {
		return err
	}
	good = true
	return nil
}

// CaptureNativeMigrationSource copies a consistent online SQLite view. It never
// locks or writes the active installation, and never overwrites a destination.
func CaptureNativeMigrationSource(ctx context.Context, source, snapshot, binary string) (NativeSnapshotOrigin, error) {
	var o NativeSnapshotOrigin
	var err error
	o.Source, err = filepath.Abs(source)
	if err != nil {
		return o, err
	}
	o.Binary, err = filepath.Abs(binary)
	if err != nil {
		return o, err
	}
	if filepath.Clean(filepath.Dir(o.Source)) == filepath.Clean(filepath.Dir(snapshot)) {
		return o, errors.New("snapshot requires a separate private directory")
	}
	o.Device, o.Inode, err = migrationFileIdentity(o.Source)
	if err != nil {
		return o, err
	}
	binaryBytes, e := os.ReadFile(o.Binary)
	if e != nil {
		return o, e
	}
	// A conservative binary check supplements the operator's application audit.
	// Generic dynamic SQL still requires that audit; this is not a SQL firewall.
	if regexp.MustCompile("(?i)(update|delete\\s+from)\\s+[\\x22\\x60]?events_v2\\b").Match(binaryBytes) {
		return o, errors.New("source binary contains event mutation SQL; use full reconciliation")
	}
	binaryHash := sha256.Sum256(binaryBytes)
	o.BinarySHA256 = hex.EncodeToString(binaryHash[:])
	o.BinaryLiteralEventMutationsAbsent = true
	db, err := readOnlyAuditDB(o.Source)
	if err != nil {
		return o, err
	}
	defer db.Close()
	if err = db.QueryRowContext(ctx, "PRAGMA schema_version").Scan(&o.SchemaVersion); err != nil {
		return o, err
	}
	if o.SchemaSHA256, err = migrationSchemaSHA(ctx, db); err != nil {
		return o, err
	}
	if _, e := os.Lstat(snapshot); e == nil {
		return o, os.ErrExist
	} else if !errors.Is(e, os.ErrNotExist) {
		return o, e
	}
	info, e := os.Stat(o.Source)
	if e != nil {
		return o, e
	}
	if e = requireBackupSpace(filepath.Dir(snapshot), info.Size()); e != nil {
		return o, e
	}
	archive, e := temporaryPath(filepath.Dir(snapshot), ".source-view-*.db")
	if e != nil {
		return o, e
	}
	defer func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			os.Remove(archive + suffix)
		}
	}()
	// Build privately, then publish without replacing an existing destination.
	if _, err = db.ExecContext(ctx, "VACUUM INTO ?", archive); err != nil {
		return o, err
	}
	good := false
	published := false
	defer func() {
		if !good && published {
			for _, s := range []string{"", "-wal", "-shm"} {
				os.Remove(snapshot + s)
			}
		}
	}()
	if err = os.Chmod(archive, 0600); err != nil {
		return o, err
	}
	if err = validateDatabase(ctx, archive); err != nil {
		return o, err
	}
	schemaHash, err := migrationSchemaSHA(ctx, db)
	if err != nil {
		return o, err
	}
	dev, ino, err := migrationFileIdentity(o.Source)
	if err != nil {
		return o, err
	}
	bin, err := migrationFileSHA(o.Binary)
	if err != nil {
		return o, err
	}
	if dev != o.Device || ino != o.Inode || schemaHash != o.SchemaSHA256 || bin != o.BinarySHA256 {
		return o, errors.New("source changed identity/schema/binary during capture")
	}
	o.SnapshotSHA256, err = migrationFileSHA(archive)
	if err != nil {
		return o, err
	}
	o.CreatedUTC = time.Now().UTC()
	if err = os.Link(archive, snapshot); err != nil {
		return o, err
	}
	published = true
	if err = writePrivateMigrationJSON(snapshot+".origin.json", o); err != nil {
		return o, err
	}
	good = true
	return o, nil
}

// ProveNativeCutover synchronizes a private candidate from the fixed snapshot,
// checks every field and native index, and pins the resulting generation.
func ProveNativeCutover(ctx context.Context, snapshot, target, library, proofPath string) (NativeCutoverProof, error) {
	return proveNativeCutover(ctx, snapshot, target, library, proofPath, time.Time{})
}

// ProveNativeCutoverWithReports publishes a proof only after the full row,
// integrity and report matrix checks succeed under the same candidate lock.
func ProveNativeCutoverWithReports(ctx context.Context, snapshot, target, library, proofPath string, at time.Time) (NativeCutoverProof, error) {
	if at.IsZero() {
		return NativeCutoverProof{}, errors.New("fixed report cutoff required")
	}
	return proveNativeCutover(ctx, snapshot, target, library, proofPath, at)
}

func proveNativeCutover(ctx context.Context, snapshot, target, library, proofPath string, at time.Time) (NativeCutoverProof, error) {
	var p NativeCutoverProof
	p.AppendOnlyEvents = true
	var err error
	p.LibrarySHA256, err = migrationFileSHA(library)
	if err != nil {
		return p, err
	}
	b, err := os.ReadFile(snapshot + ".origin.json")
	if err != nil {
		return p, err
	}
	if err = json.Unmarshal(b, &p.Origin); err != nil {
		return p, err
	}
	hash, err := migrationFileSHA(snapshot)
	if err != nil {
		return p, err
	}
	if !p.Origin.BinaryLiteralEventMutationsAbsent {
		return p, errors.New("source event writer audit is missing")
	}
	if hash != p.Origin.SnapshotSHA256 {
		return p, errors.New("fixed SQLite snapshot changed")
	}
	scope := &nativeAuditScope{verified: func(src, dst *sql.DB, a NativeDataAudit) error {
		if !a.Equal {
			return errors.New("full candidate audit differs")
		}
		p.FullAudit = a
		if err := src.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM events_v2").Scan(&p.EventMaxID); err != nil {
			return err
		}
		for _, t := range a.Tables {
			if t.Table == "events_v2" {
				p.EventRows = t.SourceRows
			}
		}

		if err := opendb.WithNative(ctx, dst, func(db *opendb.DB) error { var e error; p.NativeUUID, p.NativeGeneration, e = db.Identity(); return e }); err != nil {
			return err
		}
		if !at.IsZero() {
			// Preserve the completed data/index stage independently. A failed
			// report comparison must never publish the final cutover proof.
			if err := writePrivateMigrationJSON(proofPath+".data-verified.json", p); err != nil {
				return err
			}
			var err error
			p.Reports, err = compareNativeReports(ctx, src, dst, at)
			if err != nil {
				return err
			}
			p.ReportsAt = at.UTC()
			p.SQLiteReferenceTimeoutSeconds = int64(nativeReferenceTimeout(ctx) / time.Second)
		}
		return opendb.WithNative(ctx, dst, func(db *opendb.DB) error { var e error; p.NativeUUID, p.NativeGeneration, e = db.Identity(); return e })
	}}
	if _, err = auditNativeData(ctx, snapshot, target, library, true, scope); err != nil {
		return p, err
	}
	if err = writePrivateMigrationJSON(proofPath, p); err != nil {
		return p, err
	}
	return p, nil
}

// FinalizeNativeCutover is only for the current append-only Plost event writer.
// The proof covers all prefix fields; this verifies the new suffix plus every
// field in all mutable tables, without rescanning millions of immutable events
// while collection is stopped. Run the full report audit before publication.
func FinalizeNativeCutover(ctx context.Context, source, target, library, proofPath string) (NativeCutoverResult, error) {
	var result NativeCutoverResult
	b, err := os.ReadFile(proofPath)
	if err != nil {
		return result, err
	}
	var p NativeCutoverProof
	if err = json.Unmarshal(b, &p); err != nil {
		return result, err
	}
	return finalizeNativeCutoverProof(ctx, source, target, library, p, b)
}

func finalizeNativeCutoverProof(ctx context.Context, source, target, library string, p NativeCutoverProof, proofBytes []byte) (NativeCutoverResult, error) {
	var result NativeCutoverResult
	var err error
	if !p.FullAudit.Equal || !p.AppendOnlyEvents || p.LibrarySHA256 == "" || p.NativeUUID == "" || p.EventRows < 0 {
		return result, errors.New("invalid full audit proof")
	}
	libHash, err := migrationFileSHA(library)
	if err != nil {
		return result, err
	}
	if libHash != p.LibrarySHA256 {
		return result, errors.New("native library changed since full audit")
	}
	abs, err := filepath.Abs(source)
	if err != nil {
		return result, err
	}
	if abs != p.Origin.Source {
		return result, errors.New("proof belongs to another source installation")
	}
	sum := sha256.Sum256(proofBytes)
	result.PrefixProofSHA256 = hex.EncodeToString(sum[:])
	result.PrefixRows = p.EventRows
	scope := &nativeAuditScope{eventAfter: &p.EventMaxID, skipFullCheck: true}
	scope.before = func(src, dst *sql.DB) error {
		dev, ino, e := migrationFileIdentity(source)
		if e != nil {
			return e
		}
		if dev != p.Origin.Device || ino != p.Origin.Inode {
			return errors.New("source replacement invalidates full audit")
		}
		binary, e := migrationFileSHA(p.Origin.Binary)
		if e != nil {
			return e
		}
		if binary != p.Origin.BinarySHA256 {
			return errors.New("source binary changed; repeat full audit")
		}
		var objects, total, tail int64
		schemaHash, e := migrationSchemaSHA(ctx, src)
		if e != nil {
			return e
		}
		if e = src.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type IN ('trigger','view')").Scan(&objects); e != nil {
			return e
		}
		if schemaHash != p.Origin.SchemaSHA256 || objects != 0 {
			return errors.New("source schema changed; repeat full audit")
		}
		if e = src.QueryRowContext(ctx, "SELECT count(*) FROM events_v2").Scan(&total); e != nil {
			return e
		}
		if e = src.QueryRowContext(ctx, "SELECT count(*) FROM events_v2 WHERE id> ?", p.EventMaxID).Scan(&tail); e != nil {
			return e
		}
		if total-tail != p.EventRows {
			return errors.New("source event prefix changed; repeat full audit")
		}
		return opendb.WithNative(ctx, dst, func(db *opendb.DB) error {
			id, generation, e := db.Identity()
			if e != nil {
				return e
			}
			if id != p.NativeUUID || generation != p.NativeGeneration {
				return errors.New("native candidate changed since full audit")
			}
			return nil
		})
	}
	scope.verified = func(_, _ *sql.DB, a NativeDataAudit) error {
		if !a.Equal {
			return fmt.Errorf("final suffix/mutable tables differ")
		}
		result.Equal = true
		result.SuffixAndMutableTables = a
		return nil
	}
	_, err = auditNativeData(ctx, source, target, library, true, scope)
	return result, err
}
