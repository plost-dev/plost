package opendb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"runtime"
	"runtime/debug"
)

// A Go heap limit does not constrain native page images or SQL workspaces.
// Allow room for the 16 MiB WAL window and writes during a report. Always
// leave a second reader for queries that need a result while holding a view.
func readerLimits(limit int64) (int, uintptr) {
	switch {
	case limit > 0 && limit <= 128<<20:
		return 2, 32 << 20
	case limit > 0 && limit < 512<<20:
		return 3, 64 << 20
	default:
		return 4, 128 << 20
	}
}

// OpenSQLReader owns no writer handle. Each query reserves the source connection
// only long enough to capture a committed native read view, then runs separately.
func OpenSQLReader(source *sql.DB) (*sql.DB, error) {
	if !IsSQL(source) {
		return nil, errors.New("snapshot source is not OpenDB")
	}
	db := sql.OpenDB(&snapshotConnector{source: source})
	capReaders, _ := readerLimits(debug.SetMemoryLimit(-1))
	readers := min(max(runtime.NumCPU(), 2), capReaders)
	db.SetMaxOpenConns(readers)
	db.SetMaxIdleConns(readers)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

type snapshotConnector struct{ source *sql.DB }

func (c *snapshotConnector) Driver() driver.Driver { return &sqlDriver{} }
func (c *snapshotConnector) Connect(ctx context.Context) (driver.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &sqlConn{source: c.source}, nil
}
func captureSQLSnapshot(ctx context.Context, source *sql.DB) (*DB, error) {
	conn, err := source.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var snapshot *DB
	err = conn.Raw(func(raw any) error {
		c, ok := raw.(*sqlConn)
		if !ok || c.source != nil || c.inTx {
			return errors.New("committed OpenDB writer required")
		}
		var err error
		_, budget := readerLimits(debug.SetMemoryLimit(-1))
		snapshot, err = c.db.readSnapshot(budget)
		return err
	})
	return snapshot, err
}

type snapshotRows struct {
	driver.Rows
	db     *DB
	closed bool
}

func (r *snapshotRows) Close() error {
	if r.closed {
		return nil
	}
	r.closed = true
	return errors.Join(r.Rows.Close(), r.db.Close())
}
