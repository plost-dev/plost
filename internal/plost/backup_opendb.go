package plost

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/plost-dev/plost/internal/opendb"
)

// Copy a committed native image first. Portable conversion reads only that clone,
// so the live connection is released before the potentially long archive export.
func (a *App) openDBSnapshot(ctx context.Context, path string) error {
	size, err := a.backupDatabaseBytes(ctx)
	if err != nil {
		return err
	}
	if size > math.MaxInt64/2 {
		return errors.New("database size overflow")
	}
	if err = requireBackupSpace(a.cfg.DataDir, 2*size); err != nil {
		return err
	}
	clone, err := temporaryPath(a.cfg.DataDir, ".native-snapshot-*.odb")
	if err != nil {
		return err
	}
	defer os.Remove(clone)
	var snapshot *opendb.DB
	if err = opendb.WithNative(ctx, a.db, func(db *opendb.DB) error { var e error; snapshot, e = db.ReadSnapshot(); return e }); err != nil {
		return err
	}
	defer snapshot.Close()
	if err = snapshot.Backup(clone); err != nil {
		return err
	}
	if err = snapshot.Close(); err != nil {
		return err
	}
	db, err := opendb.OpenSQL(a.cfg.OpenDBLibrary, clone, false)
	if err != nil {
		return err
	}
	defer db.Close()
	return portableSnapshot(ctx, db, path, true)
}

// A restore is built and checked in a separate native database. Each import
// batch commits only to the unpublished stage, respecting the native WAL budget.
func stageOpenDB(ctx context.Context, cfg Config, incoming, stage string) (key []byte, err error) {
	in, err := openDB(incoming)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	if err = migrate(in); err != nil {
		return nil, err
	}
	if err = checkPortableCatalog(ctx, in, false); err != nil {
		return nil, err
	}
	out, err := opendb.OpenSQL(cfg.OpenDBLibrary, stage, true)
	if err != nil {
		return nil, err
	}
	defer func() {
		e := out.Close()
		if err == nil {
			err = e
		}
	}()
	if err = os.Chmod(stage, 0600); err != nil {
		return nil, err
	}
	if err = configureOpenDB(out); err != nil {
		return nil, err
	}
	if err = migrateOpenDB(out); err != nil {
		return nil, err
	}
	src, err := in.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer src.Rollback()
	for _, table := range []string{"settings", "backup_settings"} {
		if _, err = out.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return nil, err
		}
	}
	for _, table := range portableTables {
		columns, e := matchingPortableColumns(ctx, src, out, table)
		if e != nil {
			return nil, e
		}
		batch := &nativeImportBatch{db: out, width: len(columns), table: table, progress: cfg.MigrationProgress}
		err = copyPortableRows(ctx, src, batch, table, filepath.Dir(stage), min(128, 256/len(columns)))
		if err == nil {
			err = batch.finish()
		}
		batch.abort()
		if err != nil {
			return nil, fmt.Errorf("import %s: %w", table, err)
		}
		if cfg.MigrationProgress != nil {
			cfg.MigrationProgress(table, batch.rows)
		}
	}
	for _, table := range portableIdentityTables {
		var watermark int64
		if err = src.QueryRowContext(ctx, "SELECT max(COALESCE((SELECT seq FROM sqlite_sequence WHERE name=?),0),COALESCE(max(id),0)) FROM "+table, table).Scan(&watermark); err != nil {
			return nil, err
		}
		if watermark < 0 || watermark == math.MaxInt64 {
			return nil, errors.New("invalid backup sequence")
		}
		if _, err = out.ExecContext(ctx, "CALL opendb_set_sequence(?,?)", table, watermark); err != nil {
			return nil, err
		}
	}
	// Compare every column before intentionally invalidating session state.
	if err = verifyOpenDBCopy(ctx, src, out); err != nil {
		return nil, err
	}
	if _, err = out.ExecContext(ctx, "DELETE FROM sessions; UPDATE users SET totp_pending='' WHERE id=1; INSERT INTO settings(key,value) VALUES('opendb_schema_version','1') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
		return nil, err
	}
	var secret string
	if err = out.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='visitor_secret'").Scan(&secret); err != nil {
		return nil, err
	}
	key, err = hex.DecodeString(secret)
	if err != nil || len(key) != 32 {
		return nil, errors.New("invalid visitor secret")
	}
	if err = opendb.WithNative(ctx, out, func(db *opendb.DB) error { return db.Check() }); err != nil {
		return nil, err
	}
	return key, src.Commit()
}

// The temporary SQLite archive is a portable transport, never the OpenDB SQL
// executor. Key-ordered streams compare all values without buffering the tables.
func verifyOpenDBCopy(ctx context.Context, src backupQueryable, dst *sql.DB) error {
	for _, table := range portableTables {
		columns, err := matchingPortableColumns(ctx, src, dst, table)
		if err != nil {
			return err
		}
		var names string
		for i, c := range columns {
			if i > 0 {
				names += ","
			}
			names += quoteBackupIdentifier(c)
		}
		// Every application table has one deterministic primary key.
		keys, err := src.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk", table)
		if err != nil {
			return err
		}
		order := ""
		for keys.Next() {
			var n string
			if err = keys.Scan(&n); err != nil {
				keys.Close()
				return err
			}
			if order != "" {
				order += ","
			}
			order += quoteBackupIdentifier(n)
		}
		err = keys.Err()
		keys.Close()
		if err != nil {
			return err
		}
		if order == "" {
			return errors.New("portable table has no primary key")
		}
		if idCol := slices.Index(columns, "id"); slices.Contains(portableIdentityTables, table) && order == `"id"` && idCol >= 0 {
			if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, table, names, len(columns), idCol, 8192); err != nil {
				return fmt.Errorf("verify %s: %w", table, err)
			}
			continue
		}
		query := "SELECT " + names + " FROM " + table + " ORDER BY " + order
		left, err := src.QueryContext(ctx, query)
		if err != nil {
			return err
		}
		right, err := dst.QueryContext(ctx, query)
		if err != nil {
			left.Close()
			return err
		}
		err = comparePortableRows(left, right, len(columns))
		left.Close()
		right.Close()
		if err != nil {
			return fmt.Errorf("verify %s: %w", table, err)
		}
	}
	return nil
}

func verifyOpenDBCopyByIDChunked(ctx context.Context, src backupQueryable, dst *sql.DB, table, names string, width, idCol, chunkSize int) error {
	left, err := src.QueryContext(ctx, "SELECT "+names+" FROM "+table+" ORDER BY \"id\"")
	if err != nil {
		return err
	}
	defer left.Close()
	chunk := make([][]any, 0, chunkSize)
	y := make([]any, width)
	yp := make([]any, width)
	for i := range y {
		yp[i] = &y[i]
	}
	var prevMaxID, maxID int64
	havePrev := false
	flush := func() error {
		if len(chunk) == 0 {
			return nil
		}
		var right *sql.Rows
		if !havePrev {
			right, err = dst.QueryContext(ctx, "SELECT "+names+" FROM "+table+" WHERE id<=? ORDER BY id", maxID)
		} else {
			right, err = dst.QueryContext(ctx, "SELECT "+names+" FROM "+table+" WHERE id>? AND id<=? ORDER BY id", prevMaxID, maxID)
		}
		if err != nil {
			return err
		}
		defer right.Close()
		for _, want := range chunk {
			if !right.Next() {
				if e := right.Err(); e != nil {
					return e
				}
				return errors.New("row count differs")
			}
			if e := right.Scan(yp...); e != nil {
				return e
			}
			for i := range want {
				if !portableValueEqual(want[i], y[i]) {
					return errors.New("copied column differs")
				}
			}
		}
		if right.Next() {
			return errors.New("row count differs")
		}
		if e := right.Err(); e != nil {
			return e
		}
		prevMaxID = maxID
		havePrev = true
		chunk = chunk[:0]
		return nil
	}
	for left.Next() {
		vals := make([]any, width)
		ptrs := make([]any, width)
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err = left.Scan(ptrs...); err != nil {
			return err
		}
		id, ok := vals[idCol].(int64)
		if !ok {
			return errors.New("invalid portable id column")
		}
		maxID = id
		chunk = append(chunk, vals)
		if len(chunk) == chunkSize {
			if err = flush(); err != nil {
				return err
			}
		}
	}
	if err = left.Err(); err != nil {
		return err
	}
	if err = flush(); err != nil {
		return err
	}
	var extra int64
	if havePrev {
		err = dst.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE id>?", prevMaxID).Scan(&extra)
	} else {
		err = dst.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&extra)
	}
	if err != nil {
		return err
	}
	if extra != 0 {
		return errors.New("row count differs")
	}
	return nil
}

func comparePortableRows(a, b *sql.Rows, width int) error {
	x, y := make([]any, width), make([]any, width)
	xp, yp := make([]any, width), make([]any, width)
	for i := range x {
		xp[i] = &x[i]
		yp[i] = &y[i]
	}
	for a.Next() {
		if !b.Next() {
			if err := b.Err(); err != nil {
				return err
			}
			return errors.New("row count differs")
		}
		if err := a.Scan(xp...); err != nil {
			return err
		}
		if err := b.Scan(yp...); err != nil {
			return err
		}
		for i := range x {
			if !portableValueEqual(x[i], y[i]) {
				return errors.New("copied column differs")
			}
		}
	}
	if err := a.Err(); err != nil {
		return err
	}
	if b.Next() {
		return errors.New("row count differs")
	}
	return b.Err()
}

func syncOpenDBDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
func (a *App) replaceOpenDB(ctx context.Context, incoming string) error {
	stage, err := temporaryPath(a.cfg.DataDir, ".restore-*.odb")
	if err != nil {
		return err
	}
	defer os.Remove(stage)
	key, err := stageOpenDB(ctx, a.cfg, incoming, stage)
	if err != nil {
		return err
	}
	if err = a.publishOpenDB(ctx, stage); err != nil {
		return err
	}
	a.secret = key
	return nil
}
func (a *App) publishOpenDB(ctx context.Context, stage string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(a.cfg.DataDir, "plost.odb")
	rollback, err := temporaryPath(a.cfg.DataDir, ".rollback-*.odb")
	if err != nil {
		return err
	}
	if a.rdb != nil && a.rdb != a.db {
		if err = a.rdb.Close(); err != nil {
			return err
		}
	}
	if err = a.db.Close(); err != nil {
		return err
	}
	reopen := func() error {
		db, e := opendb.OpenSQL(a.cfg.OpenDBLibrary, path, false)
		if e == nil {
			if cfgErr := configureOpenDB(db); cfgErr != nil {
				db.Close()
				return cfgErr
			}
			reader, readerErr := opendb.OpenSQLReader(db)
			if readerErr != nil {
				db.Close()
				return readerErr
			}
			a.db = db
			a.rdb = reader
		}
		return e
	}
	if err = os.Link(path, rollback); err != nil {
		return errors.Join(err, reopen())
	}
	// rename is the single publication point; the old file remains a durable link.
	if err = syncOpenDBDir(a.cfg.DataDir); err != nil {
		return errors.Join(err, reopen())
	}
	if err = os.Rename(stage, path); err != nil {
		os.Remove(rollback)
		return errors.Join(err, reopen())
	}
	err = syncOpenDBDir(a.cfg.DataDir)
	if err == nil {
		err = reopen()
	}
	if err != nil {
		restoreErr := os.Rename(rollback, path)
		if restoreErr == nil {
			restoreErr = syncOpenDBDir(a.cfg.DataDir)
		}
		if restoreErr == nil {
			restoreErr = reopen()
		}
		return errors.Join(err, restoreErr)
	}
	if err = os.Remove(rollback); err != nil {
		return err
	}
	return syncOpenDBDir(a.cfg.DataDir)
}

func portableValueEqual(a, b any) bool {
	if x, ok := a.([]byte); ok {
		y, ok := b.([]byte)
		return ok && bytes.Equal(x, y)
	}
	return reflect.DeepEqual(a, b)
}
