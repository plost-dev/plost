package opendb

import (
	"context"
	"database/sql"
	"errors"
	"unsafe"
)

type projectionKey struct{}
type projection struct {
	dest  []any
	visit func() error
	cells []nativeValue
}

// ScanProjection scans integer and text projections without boxing each cell.
// The caller owns the destination pointers until this returns. The callback
// runs synchronously with the stream and must not query the same connection.
// Drivers without batch access use normal database/sql conversion.
func ScanProjection(ctx context.Context, db *sql.DB, query string, args, dest []any, visit func() error) error {
	p := &projection{dest: dest, visit: visit}
	rows, err := db.QueryContext(context.WithValue(ctx, projectionKey{}, p), query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		if err := visit(); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Acknowledge delivery to the SQL driver before applying side effects so
// it cannot retry a partially consumed query with spill enabled.
func (p *projection) receive(c *streamCall, result, rows, cols uintptr) error {
	if cols != uintptr(len(p.dest)) || rows > 65536/cols {
		return errors.New("invalid OpenDB projection shape")
	}
	if !c.accept(Result{}) {
		return c.ctx.Err()
	}
	n := int(rows * cols)
	if cap(p.cells) < n {
		p.cells = make([]nativeValue, n)
	}
	cells := p.cells[:n]
	defer clear(cells)
	if err := c.db.api.check(c.db.api.resultValues(result, 0, rows, &cells[0], uintptr(n))); err != nil {
		return err
	}
	for len(cells) > 0 {
		for j, dest := range p.dest {
			v := &cells[j]
			switch d := dest.(type) {
			case *int64:
				if v.Tag != 1 {
					return errors.New("expected OpenDB integer")
				}
				*d = v.Integer
			case *string:
				if v.Tag != 4 {
					return errors.New("expected OpenDB text")
				}
				b := unsafe.Slice(v.Data, v.Len)
				// Borrow only for comparison. Changed text always becomes a Go copy.
				if *d != string(b) {
					*d = string(b)
				}
			default:
				return errors.New("unsupported OpenDB projection destination")
			}
		}
		if err := p.visit(); err != nil {
			return err
		}
		cells = cells[cols:]
	}
	return nil
}
