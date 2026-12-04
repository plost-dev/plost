package plost

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"github.com/plost-dev/plost/internal/opendb"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Parent tables precede children, so the portable archive and PostgreSQL always
// enforce their normal foreign-key constraints throughout a restore.
var portableTables = []string{
	"settings", "users", "recovery_codes", "sites", "backup_settings",
	"sessions", "shared_links", "api_keys", "events_v2", "site_check_settings",
	"site_check_results", "site_icons", "passkeys", "notification_delivery",
}

var portableIdentityTables = []string{"sites", "shared_links", "api_keys", "events_v2", "site_check_results", "passkeys"}

type backupQueryable interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func checkPortableCatalog(ctx context.Context, db backupQueryable, postgres bool) error {
	return checkPortableEngineCatalog(ctx, db, postgres, false)
}
func checkPortableEngineCatalog(ctx context.Context, db backupQueryable, postgres, native bool) error {
	query := "SELECT name FROM sqlite_master WHERE type='table' AND substr(name,1,7)<>'sqlite_'"
	if postgres {
		query = "SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE' AND table_name<>'plost_schema_version'"
	}
	if native {
		query = "SELECT name FROM opendb_tables()"
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		if !slices.Contains(portableTables, name) {
			return errors.New("数据库包含无法跨引擎完整复制的额外表")
		}
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count != len(portableTables) {
		return errors.New("数据库表结构不兼容")
	}
	return nil
}

func portableColumns(ctx context.Context, db backupQueryable, table string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT * FROM "+table+" LIMIT 0")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return rows.Columns()
}

func matchingPortableColumns(ctx context.Context, src, dst backupQueryable, table string) ([]string, error) {
	// Output identifiers come from the engine's live schema or the clean schema created
	// by migrate. An uploaded archive cannot supply SQL, table names or destination columns.
	want, err := portableColumns(ctx, dst, table)
	if err != nil {
		return nil, err
	}
	got, err := portableColumns(ctx, src, table)
	if err != nil {
		return nil, err
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		return nil, errors.New("数据库列不兼容，无法完整复制")
	}
	return want, nil
}

func quoteBackupIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

type backupExecutor interface {
	backupQueryable
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func copyPortableTable(ctx context.Context, src, dst *sql.Tx, table, snapshotDir string) error {
	return copyPortableRows(ctx, src, dst, table, snapshotDir, 128)
}
func copyPortableRows(ctx context.Context, src backupQueryable, dst backupExecutor, table, snapshotDir string, maxRows int) error {
	columns, err := matchingPortableColumns(ctx, src, dst, table)
	if err != nil {
		return err
	}
	for i, n := range columns {
		columns[i] = quoteBackupIdentifier(n)
	}
	list := strings.Join(columns, ",")
	rows, err := src.QueryContext(ctx, "SELECT "+list+" FROM "+table)
	if err != nil {
		return err
	}
	defer rows.Close()

	const maxBytes = 1 << 20
	width := len(columns)
	rowParams := "(" + strings.TrimSuffix(strings.Repeat("?,", width), ",") + ")"
	prefix := "INSERT INTO " + table + "(" + list + ") VALUES "
	values := make([]any, width)
	ptrs := make([]any, width)
	for i := range values {
		ptrs[i] = &values[i]
	}
	args := make([]any, 0, maxRows*width)
	used := 0
	flush := func() error {
		if len(args) == 0 {
			return nil
		}
		if snapshotDir != "" {
			if err := requireBackupSpace(snapshotDir, int64(used)); err != nil {
				return err
			}
		}
		sqlText := prefix + strings.TrimSuffix(strings.Repeat(rowParams+",", len(args)/width), ",")
		if _, err := dst.ExecContext(ctx, sqlText, args...); err != nil {
			return err
		}
		clear(args)
		args = args[:0]
		used = 0
		return nil
	}
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return err
		}
		for _, v := range values {
			switch v := v.(type) {
			case []byte:
				used += len(v)
			case string:
				used += len(v)
			default:
				used += 8
			}
		}
		for i, v := range values {
			if b, ok := v.([]byte); ok {
				values[i] = append([]byte(nil), b...)
			}
		}
		args = append(args, values...)
		if len(args) == maxRows*width || used >= maxBytes {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return flush()
}

// Sequence state can be larger than MAX(id) when recent rows have been deleted.
// A reset sequence that has not yet issued its next ID has is_called=false.
func postgresHighWater(ctx context.Context, tx *sql.Tx, table string) (int64, error) {
	var schema, seq string
	if err := tx.QueryRowContext(ctx, "SELECT n.nspname,c.relname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.oid=pg_get_serial_sequence(?, 'id')::regclass", "public."+table).Scan(&schema, &seq); err != nil {
		return 0, err
	}
	var last int64
	var called bool
	if err := tx.QueryRowContext(ctx, "SELECT last_value,is_called FROM "+quoteBackupIdentifier(schema)+"."+quoteBackupIdentifier(seq)).Scan(&last, &called); err != nil {
		return 0, err
	}
	if !called {
		last--
	}
	return last, nil
}

// postgresSnapshot writes the same SQLite payload used in every encrypted Go archive.
// One repeatable-read transaction supplies all tables; the local file uses a rollback
// journal so a database-sized WAL does not double the temporary disk requirement.
func postgresSnapshot(ctx context.Context, db *sql.DB, path string) error {
	return portableSnapshot(ctx, db, path, false)
}
func portableSnapshot(ctx context.Context, db *sql.DB, path string, native bool) (err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			os.Remove(path)
			os.Remove(path + "-wal")
			os.Remove(path + "-shm")
			os.Remove(path + "-journal")
		}
	}()
	if err = f.Close(); err != nil {
		return err
	}
	out, err := openDB(path)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err = out.ExecContext(ctx, "PRAGMA journal_mode=DELETE"); err != nil {
		return err
	}
	if err = migrate(out); err != nil {
		return err
	}
	src, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return err
	}
	defer src.Rollback()
	if err = checkPortableEngineCatalog(ctx, src, !native, native); err != nil {
		return err
	}
	dst, err := out.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer dst.Rollback()
	// migrate initializes these two tables. The archive must contain exactly the source rows.
	for _, table := range []string{"settings", "backup_settings"} {
		if _, err = dst.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return err
		}
	}
	for _, table := range portableTables {
		if err = copyPortableTable(ctx, src, dst, table, filepath.Dir(path)); err != nil {
			return err
		}
	}
	for _, table := range portableIdentityTables {
		var last int64
		var e error
		if native {
			e = src.QueryRowContext(ctx, "SELECT seq FROM opendb_sequences() WHERE name=?", table).Scan(&last)
		} else {
			last, e = postgresHighWater(ctx, src, table)
		}
		if e != nil {
			return e
		}
		if last <= 0 {
			continue
		}
		if _, err = dst.ExecContext(ctx, "INSERT INTO sqlite_sequence(name,seq) SELECT ?,? WHERE NOT EXISTS(SELECT 1 FROM sqlite_sequence WHERE name=?)", table, last, table); err != nil {
			return err
		}
		if _, err = dst.ExecContext(ctx, "UPDATE sqlite_sequence SET seq=? WHERE name=? AND seq<?", last, table, last); err != nil {
			return err
		}
	}
	if err = src.Commit(); err != nil {
		return err
	}
	return dst.Commit()
}

func preparePostgresRestore(ctx context.Context, db *sql.DB, path string) error {
	src, err := openDB(path)
	if err != nil {
		return err
	}
	defer src.Close()
	// Older Go SQLite archives acquire the same new columns/defaults as a normal upgrade.
	if err = migrate(src); err != nil {
		return err
	}
	if err = checkPortableCatalog(ctx, src, false); err != nil {
		return err
	}
	if err = checkPortableEngineCatalog(ctx, db, !opendb.IsSQL(db), opendb.IsSQL(db)); err != nil {
		return err
	}
	for _, t := range portableTables {
		if _, err = matchingPortableColumns(ctx, src, db, t); err != nil {
			return err
		}
	}
	return nil
}

func restorePostgres(ctx context.Context, db *sql.DB, incoming string) ([]byte, error) {
	in, err := openDB(incoming)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	src, err := in.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer src.Rollback()
	dst, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer dst.Rollback()
	// No CASCADE: external foreign keys must never cause another table to be erased.
	if _, err = dst.ExecContext(ctx, "TRUNCATE TABLE "+strings.Join(portableTables, ",")); err != nil {
		return nil, err
	}
	for _, table := range portableTables {
		if err = copyPortableTable(ctx, src, dst, table, ""); err != nil {
			return nil, err
		}
	}
	for _, table := range portableIdentityTables {
		var watermark int64
		if err = src.QueryRowContext(ctx, "SELECT max(COALESCE((SELECT seq FROM sqlite_sequence WHERE name=?),0),COALESCE(max(id),0)) FROM "+table, table).Scan(&watermark); err != nil {
			return nil, err
		}
		if watermark < 0 || watermark == math.MaxInt64 {
			return nil, errors.New("备份的记录编号超出可恢复范围")
		}
		// Unlike setval, ALTER ... RESTART rolls back with the rest of this transaction.
		if _, err = dst.ExecContext(ctx, "ALTER TABLE "+table+" ALTER COLUMN id RESTART WITH "+strconv.FormatInt(watermark+1, 10)); err != nil {
			return nil, err
		}
	}
	if _, err = dst.ExecContext(ctx, "DELETE FROM sessions"); err != nil {
		return nil, err
	}
	if _, err = dst.ExecContext(ctx, "UPDATE users SET totp_pending='' WHERE id=1"); err != nil {
		return nil, err
	}
	var secret string
	if err = dst.QueryRowContext(ctx, "SELECT value FROM settings WHERE key='visitor_secret'").Scan(&secret); err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(secret)
	if err != nil || len(key) != 32 {
		return nil, errors.New("备份中的访客密钥无效")
	}
	if err = dst.Commit(); err != nil {
		return nil, err
	}
	return key, nil
}
