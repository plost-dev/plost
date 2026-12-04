package opendb

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func sqlDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := OpenSQL(library(t), filepath.Join(t.TempDir(), "native.odb"), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestExplicitColumnMaintenanceRetainsCommittedTailAndReadView(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE metrics(id INTEGER PRIMARY KEY,n INTEGER NOT NULL); INSERT INTO metrics VALUES(1,10),(2,20)"); err != nil {
		t.Fatal(err)
	}
	if err := WithNative(t.Context(), db, func(d *DB) error { return d.RefreshColumnSnapshot("metrics") }); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	tx, err := reader.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = db.Exec("INSERT INTO metrics VALUES(3,30); UPDATE metrics SET n=40 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	var n int64
	if err = tx.QueryRow("SELECT sum(n) FROM metrics").Scan(&n); err != nil || n != 30 {
		t.Fatal(n, err)
	}
	if err = reader.QueryRow("SELECT sum(n) FROM metrics").Scan(&n); err != nil || n != 90 {
		t.Fatal(n, err)
	}
	if err = WithNative(t.Context(), db, func(d *DB) error { return d.Check() }); err != nil {
		t.Fatal(err)
	}
}

func TestReaderPoolCommittedViewsStayIndependentWhileWriterAdvances(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE concurrent_views(id INTEGER PRIMARY KEY); INSERT INTO concurrent_views VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	var views []*sql.Tx
	for range reader.Stats().MaxOpenConnections {
		tx, e := reader.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
		if e != nil {
			t.Fatal(e)
		}
		views = append(views, tx)
		defer tx.Rollback()
	}
	if _, err = db.Exec("INSERT INTO concurrent_views VALUES(2)"); err != nil {
		t.Fatal(err)
	}
	for _, view := range views {
		var n int
		if err = view.QueryRow("SELECT count(*) FROM concurrent_views").Scan(&n); err != nil || n != 1 {
			t.Fatal("committed view changed", n, err)
		}
	}
	if err = views[0].Rollback(); err != nil {
		t.Fatal(err)
	}
	var current int
	if err = reader.QueryRow("SELECT count(*) FROM concurrent_views").Scan(&current); err != nil || current != 2 {
		t.Fatal("fresh view missed committed row", current, err)
	}
}
func TestSQLDriverRealNativeTransactionsStreamingAndCancellation(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE records(id INTEGER PRIMARY KEY AUTOINCREMENT,value TEXT NOT NULL UNIQUE,flag INTEGER NOT NULL DEFAULT 0)"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if _, err := tx.Exec("INSERT INTO records(value,flag) VALUES(?,?)", fmt.Sprintf("row-%d", i), i%2 == 0); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query("SELECT id,value,flag FROM records ORDER BY id LIMIT 3")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var id int64
		var value string
		var flag bool
		if err = rows.Scan(&id, &value, &flag); err != nil {
			t.Fatal(err)
		}
		n++
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	if n != 3 {
		t.Fatal(n)
	}
	ctx, cancel := context.WithCancel(context.Background())
	rows, err = db.QueryContext(ctx, "SELECT * FROM records")
	if err != nil {
		t.Fatal(err)
	}
	if !rows.Next() {
		t.Fatal(rows.Err())
	}
	cancel()
	rows.Close()
	var count int
	if err = db.QueryRow("SELECT count(*) FROM records").Scan(&count); err != nil || count != 300 {
		t.Fatal(count, err)
	}
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("UPDATE records SET flag=flag+1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO records(value) VALUES('new'),('row-0')"); err == nil {
		t.Fatal("expected late conflict")
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	var value int
	if err = db.QueryRow("SELECT flag FROM records WHERE id=1").Scan(&value); err != nil || value != 2 {
		t.Fatal(value, err)
	}
	ro, err := db.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ro.Exec("DELETE FROM records"); err == nil {
		t.Fatal("read-only mutation")
	}
	if err = ro.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CALL opendb_set_sequence('records',500)"); err != nil {
		t.Fatal(err)
	}
	var next int64
	if err = db.QueryRow("INSERT INTO records(value) VALUES('next') RETURNING id").Scan(&next); err != nil || next != 501 {
		t.Fatal(next, err)
	}
	columns, err := db.Query("SELECT name FROM opendb_columns(?) WHERE name=?", "records", "flag")
	if err != nil {
		t.Fatal(err)
	}
	if !columns.Next() {
		t.Fatal("missing native catalog column", columns.Err())
	}
	columns.Close()
	zero, err := db.Query("SELECT value FROM records WHERE id<0")
	if err != nil {
		t.Fatal(err)
	}
	names, _ := zero.Columns()
	if len(names) != 1 || names[0] != "value" {
		t.Fatal(names)
	}
	zero.Close()
	rows, err = db.Query("SELECT * FROM records")
	if err != nil {
		t.Fatal(err)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err = db.PingContext(ctx); err != nil {
		t.Fatal("early close held connection", err)
	}
}
func TestSQLScriptSplittingPreservesLiteralsAndBinding(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE values_test(id INTEGER PRIMARY KEY,label TEXT); INSERT INTO values_test VALUES(1,'a;? -- /* x */'); -- trailing\n"); err != nil {
		t.Fatal(err)
	}
	var value string
	if err := db.QueryRow("SELECT label FROM values_test WHERE id=?", 1).Scan(&value); err != nil || value != "a;? -- /* x */" {
		t.Fatal(value, err)
	}
	if _, err := db.Exec("INSERT INTO values_test VALUES(?,?); DELETE FROM values_test", 2, "x"); err == nil {
		t.Fatal("ambiguous batch parameters")
	}
	if _, err := db.Exec("INSERT INTO values_test VALUES(2,'unterminated)"); err == nil {
		t.Fatal("unterminated literal")
	}
	if _, err := db.Exec("INSERT INTO values_test VALUES(2,?)", "value; DELETE FROM values_test"); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT label FROM values_test WHERE id=2").Scan(&value); err != nil || value != "value; DELETE FROM values_test" {
		t.Fatal(value, err)
	}
}

func TestReadSnapshotPoolPreservesViewWithoutBlockingWriter(t *testing.T) {
	lib := library(t)
	db, err := OpenSQL(lib, filepath.Join(t.TempDir(), "db.odb"), true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE t(id INTEGER PRIMARY KEY,value TEXT NOT NULL);INSERT INTO t VALUES(1,'before')"); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	rows, err := reader.Query("SELECT id,value FROM t ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, "UPDATE t SET value='after' WHERE id=1;INSERT INTO t VALUES(2,'new')"); err != nil {
		rows.Close()
		t.Fatal("writer blocked by held reader", err)
	}
	if !rows.Next() {
		t.Fatal(rows.Err())
	}
	var id int64
	var value string
	if err = rows.Scan(&id, &value); err != nil || id != 1 || value != "before" {
		t.Fatal(id, value, err)
	}
	if rows.Next() {
		t.Fatal("old view saw new commit")
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	tx, err := reader.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err = tx.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err = db.Exec("INSERT INTO t VALUES(3,'third')"); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 2 {
		t.Fatal("read transaction was not stable", n, err)
	}
	if _, err = tx.Exec("DELETE FROM t"); err == nil {
		t.Fatal("reader accepted mutation")
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = reader.QueryRow("SELECT count(*) FROM t").Scan(&n); err != nil || n != 3 {
		t.Fatal(n, err)
	}
}

func TestCanceledTransactionKeepsWriterAndReaderPoolsUsable(t *testing.T) {
	db := sqlDB(t)
	if _, err := db.Exec("CREATE TABLE t(id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO t VALUES(1)"); err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = tx.Rollback()
	check, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	var n int
	if err = db.QueryRowContext(check, "SELECT count(*) FROM t").Scan(&n); err != nil || n != 0 {
		t.Fatal("writer unusable after canceled transaction", n, err)
	}
	if _, err = db.ExecContext(check, "INSERT INTO t VALUES(2)"); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenSQLReader(db)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	ctx, cancel = context.WithCancel(t.Context())
	rtx, err := reader.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	_ = rtx.Rollback()
	if err = reader.QueryRowContext(check, "SELECT count(*) FROM t").Scan(&n); err != nil || n != 1 {
		t.Fatal("reader unusable after canceled transaction", n, err)
	}
}
