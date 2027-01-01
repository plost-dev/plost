package plost

import (
	"database/sql"
	"errors"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/plost-dev/plost/internal/opendb"
)

// This is an actual native OpenDB schema transaction. SQLite is neither opened
// nor used to evaluate the application's OpenDB statements.
func migrateOpenDB(db *sql.DB) error {
	var existing int
	if err := db.QueryRow("SELECT count(*) FROM opendb_tables() WHERE name='settings'").Scan(&existing); err != nil {
		return err
	}
	if existing == 0 {
		var tables int
		if err := db.QueryRow("SELECT count(*) FROM opendb_tables()").Scan(&tables); err != nil {
			return err
		}
		if tables != 0 {
			return errors.New("OpenDB file contains another application's tables")
		}
	}
	if existing != 0 {
		var version string
		err := db.QueryRow("SELECT value FROM settings WHERE key='opendb_schema_version'").Scan(&version)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("existing OpenDB file has no Plost schema identity")
		}
		if err != nil {
			return err
		}
		n, e := strconv.Atoi(version)
		if e != nil || n > 1 || n < 0 {
			return errors.New("OpenDB database was created by an unsupported Plost schema version")
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(schema); err != nil {
		return err
	}
	for _, column := range additionalColumns {
		var n int
		if err = tx.QueryRow("SELECT count(*) FROM opendb_columns(?) WHERE name=?", column.table, column.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err = tx.Exec("ALTER TABLE " + column.table + " ADD COLUMN " + column.name + " " + column.kind); err != nil {
				return err
			}
		}
	}
	if _, err = tx.Exec("CREATE INDEX IF NOT EXISTS events_hash_time ON events_v2(site_id,session_visitor_id,timestamp DESC) WHERE session_visitor_id<>''; CREATE UNIQUE INDEX IF NOT EXISTS events_source ON events_v2(site_id,source_id) WHERE source_id<>''"); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO settings(key,value) VALUES('visitor_secret',?) ON CONFLICT(key) DO NOTHING", randomHex(32)); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO settings VALUES('opendb_schema_version','1') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
		return err
	}
	return tx.Commit()
}

func openDBThreadLimit() int {
	limit := debug.SetMemoryLimit(-1)
	switch {
	case limit > 0 && limit <= 128<<20:
		return 2
	case limit > 0 && limit < 512<<20:
		return 4
	default:
		return 0
	}
}

func configureOpenDB(db *sql.DB) error {
	if _, err := db.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		return err
	}
	if _, err := db.Exec("PRAGMA wal_autocheckpoint = 4096"); err != nil {
		return err
	}
	if _, err := db.Exec("PRAGMA threads = " + strconv.Itoa(openDBThreadLimit())); err != nil {
		var native *opendb.Error
		if !errors.As(err, &native) || native.Code != 5 || !strings.Contains(native.Message, "unsupported PRAGMA: threads") {
			return err
		}
	}
	return nil
}
