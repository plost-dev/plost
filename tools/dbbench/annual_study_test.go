//go:build duckdb_bench

package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestAnnualAnalyticalRewriteExactParity(t *testing.T) {
	dir := t.TempDir()
	r, w := studyOpen(filepath.Join(dir, "base.db"))
	defer r.Close()
	defer w.Close()
	b := Bench{engine: "sqlite", db: r, writer: w, ctx: context.Background()}
	b.schema()
	d := duckOpen(filepath.Join(dir, "analysis.db"))
	defer d.Close()
	duckSchema(d)
	// Use the complete generator at small scale, then deliberately violate
	// one-visitor-per-session, create ties, empty hashes and custom events.
	annualInput(2200, func(rows [][]any) { sqliteInsertPreparedRows(w, rows, 256); duckAppend(d, duckValues(rows), 256) })
	for _, db := range []*sql.DB{w, d} {
		_, e := db.Exec("UPDATE events_v2 SET session_id='same',timestamp=?,session_visitor_id=CASE WHEN id%2=0 THEN '' ELSE 'other' END,user_id='fallback' WHERE id<=12", annualEnd.AddDate(0, 0, -1).Unix())
		if e != nil {
			t.Fatal(e)
		}
		_, e = db.Exec("UPDATE events_v2 SET name='custom' WHERE id=13")
		if e != nil {
			t.Fatal(e)
		}
	}
	allRefs := map[int]map[string]string{}
	for _, days := range []int{365, 30} {
		_, _, refs := annualSuite(r, annualReports(days, false), nil, 1)
		allRefs[days] = refs
		annualSuite(r, annualSequential(annualReports(days, false)), refs, 1)
		annualSuite(d, annualReports(days, false), refs, 1)
		annualSuite(d, annualReports(days, true), refs, 1)
	}
	f, e := os.Create(filepath.Join(dir, "snapshot-test-results.jsonl"))
	if e != nil {
		t.Fatal(e)
	}
	annualSnapshots(r, dir, 2200, f, allRefs)
	f.Close()
	for _, db := range []*sql.DB{w, d} {
		if _, e := db.Exec("DELETE FROM events_v2"); e != nil {
			t.Fatal(e)
		}
	}
	_, _, refs := annualSuite(r, annualReports(365, false), nil, 1)
	annualSuite(d, annualReports(365, true), refs, 1)
}
