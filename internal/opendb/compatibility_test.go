package opendb

import (
	"os"
	"strings"
	"testing"
)

// Explicitly opt into two real native libraries. This checks a rollback that
// retains the same current database, including writes made by the newer build.
func TestSameFormatNativeRollbackPreservesNewWrites(t *testing.T) {
	old := os.Getenv("OPENDB_PREVIOUS_TEST_LIBRARY")
	if old == "" {
		t.Skip("set OPENDB_PREVIOUS_TEST_LIBRARY for same-format rollback acceptance")
	}
	db, current, path := newDB(t)
	exec(t, db, "CREATE TABLE items(id INTEGER PRIMARY KEY AUTOINCREMENT,value TEXT NOT NULL)")
	exec(t, db, "INSERT INTO items(value) VALUES(?)", strings.Repeat("new-build-", 900))
	exec(t, db, "INSERT INTO items(value) VALUES('second')")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	previous, err := Open(old, path)
	if err != nil {
		t.Fatal(err)
	}
	defer previous.Close()
	if got := exec(t, previous, "SELECT count(*) FROM items").Rows[0][0]; got != int64(2) {
		t.Fatal("new writes lost on native rollback", got)
	}
	exec(t, previous, "INSERT INTO items(value) VALUES('rollback-write')")
	if err = previous.Check(); err != nil {
		t.Fatal(err)
	}
	if err = previous.Close(); err != nil {
		t.Fatal(err)
	}
	updated, err := Open(current, path)
	if err != nil {
		t.Fatal(err)
	}
	defer updated.Close()
	if got := exec(t, updated, "SELECT count(*),max(id) FROM items").Rows[0]; got[0] != int64(3) || got[1] != int64(3) {
		t.Fatal("rollback roundtrip changed rows or identity sequence")
	}
	if err = updated.Check(); err != nil {
		t.Fatal(err)
	}
}
