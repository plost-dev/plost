package plost

import (
	"context"
	"database/sql"
)

// Only for unpublished restore/conversion files. Bound WAL staging across small
// parameter batches without syncing once per six-column-wide imported rows.
type nativeImportBatch struct {
	db         *sql.DB
	tx         *sql.Tx
	statements int
	rows       int64
	bytes      int
	width      int
	table      string
	progress   func(string, int64)
}

func (b *nativeImportBatch) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	if b.tx != nil {
		return b.tx.QueryContext(ctx, q, args...)
	}
	return b.db.QueryContext(ctx, q, args...)
}
func (b *nativeImportBatch) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	inputBytes := 0
	for _, v := range args {
		switch v := v.(type) {
		case string:
			inputBytes += len(v)
		case []byte:
			inputBytes += len(v)
		default:
			inputBytes += 8
		}
	}
	if b.tx != nil && b.bytes+inputBytes > 1<<20 {
		if err := b.finish(); err != nil {
			return nil, err
		}
	}
	if b.tx == nil {
		tx, err := b.db.BeginTx(ctx, nil)
		if err != nil {
			return nil, err
		}
		b.tx = tx
	}
	result, err := b.tx.ExecContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	b.statements++
	b.bytes += inputBytes
	if b.width > 0 {
		before := b.rows
		b.rows += int64(len(args) / b.width)
		if b.progress != nil && b.rows/10000 != before/10000 {
			b.progress(b.table, b.rows)
		}
	}
	if b.statements >= 16 || b.bytes >= 1<<20 {
		err = b.finish()
	}
	return result, err
}
func (b *nativeImportBatch) finish() error {
	if b.tx == nil {
		return nil
	}
	err := b.tx.Commit()
	b.tx = nil
	b.statements = 0
	b.bytes = 0
	return err
}
func (b *nativeImportBatch) abort() {
	if b.tx != nil {
		b.tx.Rollback()
		b.tx = nil
	}
}
