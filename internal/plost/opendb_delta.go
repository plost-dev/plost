package plost

import (
	"context"
	"database/sql"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// Apply only to a private candidate. Group consecutive upserts in primary-key
// order without exceeding the native parameter/transaction/input-byte budgets.
func applyNativeDeltas(ctx context.Context, db *sql.DB, decoder *gob.Decoder) error {
	batch := &nativeImportBatch{db: db}
	defer batch.abort()
	var group nativeDelta
	var values []any
	bytes := 0
	flush := func() error {
		if len(values) == 0 {
			return nil
		}
		names := make([]string, len(group.Columns))
		var updates []string
		for i, c := range group.Columns {
			n := quoteBackupIdentifier(c)
			names[i] = n
			if !slices.Contains(group.Keys, c) {
				updates = append(updates, n+"=excluded."+n)
			}
		}
		keys := make([]string, len(group.Keys))
		for i, k := range group.Keys {
			keys[i] = quoteBackupIdentifier(k)
		}
		conflict := "DO NOTHING"
		if len(updates) > 0 {
			conflict = "DO UPDATE SET " + strings.Join(updates, ",")
		}
		tuple := "(" + strings.TrimSuffix(strings.Repeat("?,", len(names)), ",") + ")"
		placeholders := strings.TrimSuffix(strings.Repeat(tuple+",", len(values)/len(names)), ",")
		q := "INSERT INTO " + group.Table + "(" + strings.Join(names, ",") + ") VALUES" + placeholders + " ON CONFLICT(" + strings.Join(keys, ",") + ") " + conflict
		if _, err := batch.ExecContext(ctx, q, values...); err != nil {
			return fmt.Errorf("upsert %s: %w", group.Table, err)
		}
		values = nil
		bytes = 0
		return nil
	}
	for {
		var op nativeDelta
		if err := decoder.Decode(&op); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		if len(op.Columns) == 0 || len(op.Values) != len(op.Columns) || len(op.Keys) != 1 {
			return errors.New("invalid private migration delta")
		}
		size := 0
		for _, v := range op.Values {
			switch v := v.(type) {
			case string:
				size += len(v)
			case []byte:
				size += len(v)
			default:
				size += 8
			}
		}
		if len(values) > 0 && (op.Delete || op.Table != group.Table || !slices.Equal(op.Columns, group.Columns) || !slices.Equal(op.Keys, group.Keys) || len(values)+len(op.Values) > 256 || bytes+size > 1<<20) {
			if err := flush(); err != nil {
				return err
			}
		}
		if op.Delete {
			var where []string
			var args []any
			for _, k := range op.Keys {
				for i, c := range op.Columns {
					if c == k {
						where = append(where, quoteBackupIdentifier(k)+"=?")
						args = append(args, op.Values[i])
						break
					}
				}
			}
			if len(where) != len(op.Keys) {
				return errors.New("missing delta primary key")
			}
			if _, err := batch.ExecContext(ctx, "DELETE FROM "+op.Table+" WHERE "+strings.Join(where, " AND "), args...); err != nil {
				return fmt.Errorf("delete %s: %w", op.Table, err)
			}
		} else {
			if len(values) == 0 {
				group = op
			}
			values = append(values, op.Values...)
			bytes += size
		}
	}
	if err := flush(); err != nil {
		return err
	}
	return batch.finish()
}
