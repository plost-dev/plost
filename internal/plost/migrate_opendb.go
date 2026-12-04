package plost

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
)

// ConvertSQLiteToOpenDB reads an explicitly selected, stopped SQLite installation
// and publishes a verified native database in a new empty directory. It never
// upgrades, overwrites or removes the source. All schema upgrades affect its copy.
func ConvertSQLiteToOpenDB(ctx context.Context, source string, cfg Config) error {
	source, err := filepath.Abs(source)
	if err != nil {
		return err
	}
	info, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("source must be a regular SQLite file")
	}
	sourceLock, err := lockDirectory(filepath.Dir(source))
	if err != nil {
		return errors.New("stop the source Plost installation before converting")
	}
	defer unlockDirectory(sourceLock)
	if cfg.OpenDBLibrary == "" {
		return errors.New("native OpenDB library is required")
	}
	if err = os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return err
	}
	entries, err := os.ReadDir(cfg.DataDir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return errors.New("destination directory must be empty")
	}
	lock, err := lockDirectory(cfg.DataDir)
	if err != nil {
		return err
	}
	defer unlockDirectory(lock)
	// Read-only source, including its committed WAL. VACUUM INTO creates an
	// independent consistent SQLite archive without modifying source contents.
	u := &url.URL{Scheme: "file", Path: source}
	q := u.Query()
	q.Set("mode", "ro")
	u.RawQuery = q.Encode()
	in, err := sql.Open("sqlite", u.String())
	if err != nil {
		return err
	}
	defer in.Close()
	in.SetMaxOpenConns(1)
	archive, err := temporaryPath(cfg.DataDir, ".source-*.db")
	if err != nil {
		return err
	}
	defer os.Remove(archive)
	if _, err = in.ExecContext(ctx, "VACUUM INTO ?", archive); err != nil {
		return err
	}
	if err = os.Chmod(archive, 0600); err != nil {
		return err
	}
	if err = validateDatabase(ctx, archive); err != nil {
		return err
	}
	stage, err := temporaryPath(cfg.DataDir, ".convert-*.odb")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	if _, err = stageOpenDB(ctx, cfg, archive, stage); err != nil {
		return err
	}
	// Hardlink fails if anything appeared at the destination; no overwrite window.
	path := filepath.Join(cfg.DataDir, "plost.odb")
	if err = os.Link(stage, path); err != nil {
		return err
	}
	if err = syncOpenDBDir(cfg.DataDir); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(cfg.DataDir, ".plost-opendb"), []byte("opendb\n"), 0600); err != nil {
		return err
	}
	return syncOpenDBDir(cfg.DataDir)
}
