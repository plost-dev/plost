package plost

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifyOpenDBCopyByIDChunked(t *testing.T) {
	dir := t.TempDir()
	src, err := openDB(filepath.Join(dir, "src.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := openDB(filepath.Join(dir, "dst.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()

	const ddl = `CREATE TABLE items(id INTEGER PRIMARY KEY, label TEXT NOT NULL)`
	if _, err = src.Exec(ddl); err != nil {
		t.Fatal(err)
	}
	if _, err = dst.Exec(ddl); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// Empty table matches.
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err != nil {
		t.Fatalf("empty mismatch: %v", err)
	}
	// Extra row when src is empty is detected.
	if _, err = dst.Exec(`INSERT INTO items(id,label) VALUES(1,'extra')`); err != nil {
		t.Fatal(err)
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err == nil || !strings.Contains(err.Error(), "row count differs") {
		t.Fatalf("expected row count error for nonempty dst on empty src, got: %v", err)
	}
	if _, err = dst.Exec(`DELETE FROM items`); err != nil {
		t.Fatal(err)
	}

	// Sparse IDs spanning multiple chunks (chunkSize=3, 8 rows).
	ids := []int64{1, 3, 7, 10, 15, 22, 30, 40}
	for _, id := range ids {
		if _, err = src.Exec(`INSERT INTO items(id,label) VALUES(?,?)`, id, "v"); err != nil {
			t.Fatal(err)
		}
		if _, err = dst.Exec(`INSERT INTO items(id,label) VALUES(?,?)`, id, "v"); err != nil {
			t.Fatal(err)
		}
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err != nil {
		t.Fatalf("exact sparse match failed: %v", err)
	}

	// Extra row in a gap (id 12 appears where chunk expects 15).
	if _, err = dst.Exec(`INSERT INTO items(id,label) VALUES(12,'gap')`); err != nil {
		t.Fatal(err)
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err == nil {
		t.Fatal("expected error for extra row in gap")
	}
	if _, err = dst.Exec(`DELETE FROM items WHERE id=12`); err != nil {
		t.Fatal(err)
	}

	// Extra trailing row.
	if _, err = dst.Exec(`INSERT INTO items(id,label) VALUES(99,'tail')`); err != nil {
		t.Fatal(err)
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err == nil || !strings.Contains(err.Error(), "row count differs") {
		t.Fatalf("expected trailing extra error, got: %v", err)
	}
	if _, err = dst.Exec(`DELETE FROM items WHERE id=99`); err != nil {
		t.Fatal(err)
	}

	// Modified column value.
	if _, err = dst.Exec(`UPDATE items SET label='bad' WHERE id=15`); err != nil {
		t.Fatal(err)
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err == nil || !strings.Contains(err.Error(), "copied column differs") {
		t.Fatalf("expected column differs error, got: %v", err)
	}
	if _, err = dst.Exec(`UPDATE items SET label='v' WHERE id=15`); err != nil {
		t.Fatal(err)
	}

	// Missing row.
	if _, err = dst.Exec(`DELETE FROM items WHERE id=7`); err != nil {
		t.Fatal(err)
	}
	if err = verifyOpenDBCopyByIDChunked(ctx, src, dst, "items", `"id","label"`, 2, 0, 3); err == nil || !strings.Contains(err.Error(), "row count differs") {
		t.Fatalf("expected missing row error, got: %v", err)
	}
}
