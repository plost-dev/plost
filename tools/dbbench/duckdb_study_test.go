//go:build duckdb_bench

package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestDuckDBExactReportAndSourceConstraintParity(t *testing.T) {
	dir := t.TempDir()
	r, w := studyOpen(filepath.Join(dir, "sqlite.db"))
	defer r.Close()
	defer w.Close()
	b := Bench{engine: "sqlite", db: r, writer: w, ctx: context.Background()}
	b.schema()
	d := duckOpen(filepath.Join(dir, "duck.db"))
	defer d.Close()
	duckSchema(d)
	rows := chProbeRows(0, 16, 0, "shuffled")
	for i, row := range rows {
		row[1] = 1
		row[2] = end - 3600 + int64(i)
		row[9] = "same-visit"
		row[10] = "visitor-a"
		if i%2 == 0 {
			row[10] = "visitor-b"
		}
		if i%3 == 0 {
			row[10] = ""
			row[8] = "fallback-visitor"
		}
	}
	sqliteInsertPreparedRows(w, rows, 64)
	duckAppend(d, duckValues(rows), 64)
	check := func(label string) {
		t.Helper()
		for _, q := range studyReports(true) {
			a := studyCanonical(studyReportRows(r, q))
			z := studyCanonical(studyReportRows(d, q))
			if a != z {
				t.Fatalf("%s/%s mismatch:\n%s\n%s", label, q.name, a, z)
			}
		}
	}
	check("multiple visitors per visit and fallback IDs")
	for _, db := range []*sql.DB{w, d} {
		_, e := db.Exec("UPDATE events_v2 SET timestamp=?", end+1)
		if e != nil {
			t.Fatal(e)
		}
	}
	check("empty report windows")
	for _, db := range []*sql.DB{w, d} {
		if _, e := db.Exec("UPDATE events_v2 SET source_id='same-source' WHERE id=1"); e != nil {
			t.Fatal(e)
		}
		if _, e := db.Exec("UPDATE events_v2 SET source_id='same-source' WHERE id=2"); e == nil {
			t.Fatal("non-empty source uniqueness not enforced")
		}
	}
}
