package plost

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/gob"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/plost-dev/plost/internal/opendb"
)

type NativeTableAudit struct {
	Table                           string `json:"table"`
	SourceRows, TargetRows, Changed int64
	SourceSHA256, TargetSHA256      string
}
type NativeDataAudit struct {
	Equal  bool               `json:"equal"`
	Tables []NativeTableAudit `json:"tables"`
}
type nativeDelta struct {
	Table         string
	Columns, Keys []string
	Values        []any
	Delete        bool
}

func readOnlyAuditDB(path string) (*sql.DB, error) {
	u := &url.URL{Scheme: "file", Path: path}
	q := u.Query()
	q.Set("mode", "ro")
	for _, pragma := range []string{"busy_timeout(5000)", "cache_size(-4096)", "temp_store(FILE)", "trusted_schema(OFF)"} {
		q.Add("_pragma", pragma)
	}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err = db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// AuditNativeData compares every public column, in primary-key order. Sync is
// allowed only while the source installation is stopped; writes affect only the
// explicitly selected unpublished native candidate. The original is read only.
func AuditNativeData(ctx context.Context, source, target, library string, syncData bool) (NativeDataAudit, error) {
	return auditNativeData(ctx, source, target, library, syncData, nil)
}

type nativeAuditScope struct {
	eventAfter    *int64
	skipFullCheck bool
	before        func(*sql.DB, *sql.DB) error
	verified      func(*sql.DB, *sql.DB, NativeDataAudit) error
}

func auditNativeData(ctx context.Context, source, target, library string, syncData bool, scope *nativeAuditScope) (NativeDataAudit, error) {
	if filepath.Clean(filepath.Dir(source)) == filepath.Clean(filepath.Dir(target)) {
		return NativeDataAudit{}, errors.New("source and candidate must use separate directories")
	}
	var lock *os.File
	var err error
	if syncData {
		lock, err = lockDirectory(filepath.Dir(source))
		if err != nil {
			return NativeDataAudit{}, errors.New("stop source service before final synchronization")
		}
		defer unlockDirectory(lock)
	}
	nativeLock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return NativeDataAudit{}, err
	}
	defer unlockDirectory(nativeLock)
	src, err := readOnlyAuditDB(source)
	if err != nil {
		return NativeDataAudit{}, err
	}
	defer src.Close()
	dst, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return NativeDataAudit{}, err
	}
	defer dst.Close()
	var after *int64
	if scope != nil {
		after = scope.eventAfter
		if scope.before != nil {
			if err = scope.before(src, dst); err != nil {
				return NativeDataAudit{}, err
			}
		}
	}
	if syncData {
		spool, err := os.CreateTemp(filepath.Dir(target), ".native-delta-*")
		if err != nil {
			return NativeDataAudit{}, err
		}
		defer os.Remove(spool.Name())
		defer spool.Close()
		_, err = compareNativeDataScope(ctx, src, dst, gob.NewEncoder(spool), after)
		if err != nil {
			return NativeDataAudit{}, err
		}
		if err = spool.Sync(); err != nil {
			return NativeDataAudit{}, err
		}
		if _, err = spool.Seek(0, io.SeekStart); err != nil {
			return NativeDataAudit{}, err
		}
		if err = applyNativeDeltas(ctx, dst, gob.NewDecoder(spool)); err != nil {
			return NativeDataAudit{}, err
		}
		for _, table := range portableIdentityTables {
			var watermark int64
			if err = src.QueryRowContext(ctx, "SELECT max(COALESCE((SELECT seq FROM sqlite_sequence WHERE name=?),0),COALESCE(max(id),0)) FROM "+table, table).Scan(&watermark); err != nil {
				return NativeDataAudit{}, err
			}
			var current int64
			if err = dst.QueryRowContext(ctx, "SELECT seq FROM opendb_sequences() WHERE name=?", table).Scan(&current); err != nil {
				return NativeDataAudit{}, err
			}
			if current == watermark {
				continue
			}
			if _, err = dst.ExecContext(ctx, "CALL opendb_set_sequence(?,?)", table, watermark); err != nil {
				return NativeDataAudit{}, err
			}
		}
	}
	audit, err := compareNativeDataScope(ctx, src, dst, nil, after)
	if err != nil {
		return audit, err
	}
	if scope == nil || !scope.skipFullCheck {
		if err = opendb.WithNative(ctx, dst, func(db *opendb.DB) error { return db.Check() }); err != nil {
			return audit, err
		}
	}
	if scope != nil && scope.verified != nil {
		if err = scope.verified(src, dst, audit); err != nil {
			return audit, err
		}
	}
	return audit, nil
}
func compareNativeData(ctx context.Context, src, dst *sql.DB, delta *gob.Encoder) (NativeDataAudit, error) {
	return compareNativeDataScope(ctx, src, dst, delta, nil)
}
func compareNativeDataScope(ctx context.Context, src, dst *sql.DB, delta *gob.Encoder, after *int64) (NativeDataAudit, error) {
	result := NativeDataAudit{Equal: true, Tables: []NativeTableAudit{}}
	tx, err := src.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if err = checkPortableCatalog(ctx, tx, false); err != nil {
		return result, err
	}
	if err = checkPortableEngineCatalog(ctx, dst, false, true); err != nil {
		return result, err
	}
	for _, table := range portableTables {
		columns, err := matchingPortableColumns(ctx, tx, dst, table)
		if err != nil {
			return result, err
		}
		keysRows, err := tx.QueryContext(ctx, "SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk", table)
		if err != nil {
			return result, err
		}
		var keys []string
		for keysRows.Next() {
			var key string
			if err = keysRows.Scan(&key); err != nil {
				keysRows.Close()
				return result, err
			}
			keys = append(keys, key)
		}
		err = keysRows.Err()
		keysRows.Close()
		if err != nil {
			return result, err
		}
		if len(keys) != 1 {
			return result, errors.New("audit requires a single canonical primary key")
		}
		names := make([]string, len(columns))
		keyIndex := -1
		for i, c := range columns {
			names[i] = quoteBackupIdentifier(c)
			if c == keys[0] {
				keyIndex = i
			}
		}
		if keyIndex < 0 {
			return result, errors.New("primary key absent from projection")
		}
		query := "SELECT " + strings.Join(names, ",") + " FROM " + table
		if table == "settings" {
			query += " WHERE key<>'opendb_schema_version'"
		}
		var queryArgs []any
		if table == "events_v2" && after != nil {
			query += " WHERE id>?"
			queryArgs = []any{*after}
		}
		query += " ORDER BY " + quoteBackupIdentifier(keys[0])
		left, err := tx.QueryContext(ctx, query, queryArgs...)
		if err != nil {
			return result, err
		}
		right, err := dst.QueryContext(ctx, query, queryArgs...)
		if err != nil {
			left.Close()
			return result, err
		}
		a := NativeTableAudit{Table: table}
		lh, rh := sha256.New(), sha256.New()
		le, re := gob.NewEncoder(lh), gob.NewEncoder(rh)
		next := func(rows *sql.Rows, enc *gob.Encoder, count *int64) ([]any, error) {
			if !rows.Next() {
				return nil, rows.Err()
			}
			values := make([]any, len(columns))
			ptrs := make([]any, len(values))
			for i := range ptrs {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				return nil, err
			}
			for i, v := range values {
				if b, ok := v.([]byte); ok {
					values[i] = append([]byte(nil), b...)
				}
			}
			*count++
			if err := enc.Encode(values); err != nil {
				return nil, err
			}
			return values, nil
		}
		l, err := next(left, le, &a.SourceRows)
		if err != nil {
			left.Close()
			right.Close()
			return result, err
		}
		r, err := next(right, re, &a.TargetRows)
		if err != nil {
			left.Close()
			right.Close()
			return result, err
		}
		emit := func(values []any, deleted bool) error {
			a.Changed++
			if delta == nil {
				return nil
			}
			return delta.Encode(nativeDelta{Table: table, Columns: columns, Keys: keys, Values: values, Delete: deleted})
		}
		for l != nil || r != nil {
			comparison := 0
			if l == nil {
				comparison = 1
			} else if r == nil {
				comparison = -1
			} else {
				switch key := l[keyIndex].(type) {
				case int64:
					v, ok := r[keyIndex].(int64)
					if !ok {
						err = errors.New("key type differs")
					} else if key < v {
						comparison = -1
					} else if key > v {
						comparison = 1
					}
				case string:
					v, ok := r[keyIndex].(string)
					if !ok {
						err = errors.New("key type differs")
					} else {
						comparison = strings.Compare(key, v)
					}
				default:
					err = errors.New("unsupported key type")
				}
			}
			if err != nil {
				break
			}
			if comparison < 0 {
				err = emit(l, false)
				if err == nil {
					l, err = next(left, le, &a.SourceRows)
				}
			} else if comparison > 0 {
				err = emit(r, true)
				if err == nil {
					r, err = next(right, re, &a.TargetRows)
				}
			} else {
				if !reflect.DeepEqual(l, r) {
					err = emit(l, false)
				}
				if err == nil {
					l, err = next(left, le, &a.SourceRows)
				}
				if err == nil {
					r, err = next(right, re, &a.TargetRows)
				}
			}
			if err != nil {
				break
			}
		}
		left.Close()
		right.Close()
		if err != nil {
			return result, fmt.Errorf("compare %s: %w", table, err)
		}
		a.SourceSHA256 = hex.EncodeToString(lh.Sum(nil))
		a.TargetSHA256 = hex.EncodeToString(rh.Sum(nil))
		if a.Changed != 0 || a.SourceSHA256 != a.TargetSHA256 {
			result.Equal = false
		}
		result.Tables = append(result.Tables, a)
	}
	return result, tx.Commit()
}

// ExportNativeSQLite builds an independently verified rollback database without
// replacing either installation. Callers must stop the native installation.
func ExportNativeSQLite(ctx context.Context, target, output, library string) error {
	if filepath.Clean(filepath.Dir(target)) == filepath.Clean(filepath.Dir(output)) {
		return errors.New("rollback output requires a separate directory")
	}
	lock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return errors.New("stop native installation before rollback export")
	}
	defer unlockDirectory(lock)
	db, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = portableSnapshot(ctx, db, output, true); err != nil {
		return err
	}
	verified := false
	defer func() {
		if !verified {
			for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
				_ = os.Remove(output + suffix)
			}
		}
	}()
	if err = validateDatabase(ctx, output); err != nil {
		return err
	}
	src, err := readOnlyAuditDB(output)
	if err != nil {
		return err
	}
	defer src.Close()
	report, err := compareNativeData(ctx, src, db, nil)
	if err != nil {
		return err
	}
	if !report.Equal {
		return errors.New("rollback export differs from native database")
	}
	f, err := os.OpenFile(output, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = syncOpenDBDir(filepath.Dir(output)); err != nil {
		return err
	}
	verified = true
	return nil
}
