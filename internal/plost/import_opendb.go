package plost

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/plost-dev/plost/internal/opendb"
)

type importTransaction interface {
	queryer
	PrepareContext(context.Context, string) (*sql.Stmt, error)
	Commit() error
	Rollback() error
}

// Only used on an unpublished native clone. Each event is statement-atomic and
// durably committed there; the whole reconciled clone is published once.
type nativeImportTransaction struct{ *sql.DB }

func (*nativeImportTransaction) Commit() error   { return nil }
func (*nativeImportTransaction) Rollback() error { return nil }
func openNativeImporter(cfg Config, write bool) (*Importer, error) {
	dir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.DataDir = dir
	if _, err = os.Stat(filepath.Join(dir, ".plost-opendb")); err != nil {
		return nil, errors.New("select an initialized OpenDB installation")
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		return nil, err
	}
	db, err := opendb.OpenSQL(cfg.OpenDBLibrary, filepath.Join(dir, "plost.odb"), false)
	if err != nil {
		unlockDirectory(lock)
		return nil, err
	}
	imp := &Importer{dir: dir, db: db, lock: lock, write: write, native: true, cfg: cfg}
	var version string
	if err = db.QueryRow("SELECT value FROM settings WHERE key='opendb_schema_version'").Scan(&version); err != nil || version != "1" {
		imp.Close()
		return nil, errors.New("unsupported native Plost schema")
	}
	return imp, nil
}
func (imp *Importer) runNativeStaged(ctx context.Context, source UmamiSource, opts ImportOptions) (ImportReport, error) {
	if !imp.write {
		return ImportReport{}, errors.New("native import requires write mode")
	}
	stage, err := temporaryPath(imp.dir, ".umami-import-*.odb")
	if err != nil {
		return ImportReport{}, err
	}
	defer os.Remove(stage)
	if err = opendb.WithNative(ctx, imp.db, func(db *opendb.DB) error { return db.Backup(stage) }); err != nil {
		return ImportReport{}, err
	}
	db, err := opendb.OpenSQL(imp.cfg.OpenDBLibrary, stage, false)
	if err != nil {
		return ImportReport{}, err
	}
	defer db.Close()
	clone := *imp
	clone.db = db
	clone.staged = true
	clone.lock = nil
	report, err := clone.Run(ctx, source, opts)
	if err != nil {
		return report, err
	}
	changed := false
	for _, s := range report.Sites {
		changed = changed || s.Inserted > 0 || s.CreatedSite
	}
	if !changed {
		return report, nil
	}
	if err = opendb.WithNative(ctx, db, func(db *opendb.DB) error { return db.Check() }); err != nil {
		return report, err
	}
	if err = db.Close(); err != nil {
		return report, err
	}
	a := &App{cfg: imp.cfg, db: imp.db, rdb: imp.db}
	err = a.publishOpenDB(ctx, stage)
	imp.db = a.db
	if a.rdb != nil && a.rdb != a.db {
		a.rdb.Close()
	}
	return report, err
}

func (imp *Importer) rollbackNativeStaged(ctx context.Context, domain string) (RollbackReport, error) {
	if !imp.write {
		return RollbackReport{}, errors.New("native rollback requires write mode")
	}
	stage, err := temporaryPath(imp.dir, ".umami-rollback-*.odb")
	if err != nil {
		return RollbackReport{}, err
	}
	defer os.Remove(stage)
	if err = opendb.WithNative(ctx, imp.db, func(db *opendb.DB) error { return db.Backup(stage) }); err != nil {
		return RollbackReport{}, err
	}
	db, err := opendb.OpenSQL(imp.cfg.OpenDBLibrary, stage, false)
	if err != nil {
		return RollbackReport{}, err
	}
	defer db.Close()
	clone := *imp
	clone.db = db
	clone.staged = true
	clone.lock = nil
	report, err := clone.RollbackUmami(ctx, domain, true)
	if err != nil || report.Removed == 0 {
		return report, err
	}
	if err = opendb.WithNative(ctx, db, func(db *opendb.DB) error { return db.Check() }); err != nil {
		return report, err
	}
	if err = db.Close(); err != nil {
		return report, err
	}
	a := &App{cfg: imp.cfg, db: imp.db, rdb: imp.db}
	err = a.publishOpenDB(ctx, stage)
	imp.db = a.db
	if a.rdb != nil && a.rdb != a.db {
		a.rdb.Close()
	}
	return report, err
}
