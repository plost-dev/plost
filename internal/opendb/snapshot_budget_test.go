package opendb

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestReaderLimitsAndSnapshotBudget(t *testing.T) {
	for _, tc := range []struct {
		limit   int64
		readers int
		budget  uintptr
	}{
		{64 << 20, 2, 32 << 20}, {128 << 20, 2, 32 << 20}, {256 << 20, 3, 64 << 20}, {512 << 20, 4, 128 << 20},
	} {
		if readers, budget := readerLimits(tc.limit); readers != tc.readers || budget != tc.budget {
			t.Fatalf("limit=%d readers=%d budget=%d", tc.limit, readers, budget)
		}
	}
	db, err := Create(library(t), filepath.Join(t.TempDir(), "budget.odb"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.api.snapshotWithBudget == nil {
		t.Skip("native library predates retained-page limits")
	}
	exec(t, db, "CREATE TABLE items(id INTEGER PRIMARY KEY, payload TEXT NOT NULL)")
	exec(t, db, "INSERT INTO items VALUES(1,'before')")
	if r, err := db.readSnapshot(4096); err == nil || !strings.Contains(err.Error(), "retention budget") {
		if r != nil {
			r.Close()
		}
		t.Fatalf("one-page budget should fail, got %v", err)
	}
	r, err := db.readSnapshot(32 << 20)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	exec(t, db, "INSERT INTO items VALUES(2,'after')")
	got, err := r.Execute("SELECT count(*) FROM items")
	if err != nil || got.Rows[0][0] != int64(1) {
		t.Fatalf("snapshot drifted: %v %v", got, err)
	}
	if err = db.Check(); err != nil {
		t.Fatal(err)
	}
}
