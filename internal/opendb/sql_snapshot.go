package opendb

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"runtime"
)

// OpenSQLReader owns no writer handle. Each query reserves the source connection
// only long enough to capture a committed native read view, then runs separately.
func OpenSQLReader(source *sql.DB) (*sql.DB, error) {
	if !IsSQL(source) {
		return nil, errors.New("snapshot source is not OpenDB")
	}
	db := sql.OpenDB(&snapshotConnector{source: source})
	// Use the available CPUs while reserving half of the engine's eight read
	// views for backup/maintenance. These are independent committed views;
	// the sole writing connection remains serialized.
	readers := min(max(runtime.NumCPU(), 2), 4)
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
		snapshot, err = c.db.ReadSnapshot()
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
