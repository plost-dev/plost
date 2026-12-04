//go:build duckdb_bench

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func init() { duckdbLookupProbeRunner = runDuckdbLookupProbe }
func runDuckdbLookupProbe(root, out string) {
	if !strings.HasPrefix(filepath.Base(root), "plost-duckdb-study.") {
		panic("new synthetic study root required")
	}
	dir := filepath.Join(root, "lookup-native")
	must(os.Mkdir(dir, 0700))
	f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	path := filepath.Join(dir, "duck.db")
	db := duckOpen(path)
	duckSchema(db)
	duckLoad(db, filepath.Join(root, "shared-events-3000000.jsonl"))
	fixtureTotals(db, 3000000)
	lookup := [][]any{}
	for _, v := range studyQuery(db, "SELECT site_id,timestamp,session_visitor_id FROM events_v2 ORDER BY id DESC LIMIT 32", nil) {
		site, e := strconv.ParseFloat(v[0], 64)
		must(e)
		at, e := strconv.ParseFloat(v[1], 64)
		must(e)
		r := make([]any, 11)
		r[1] = int64(site)
		r[2] = int64(at) + 1800
		r[10] = v[2]
		lookup = append(lookup, r)
	}
	for _, profile := range []string{"duckdb_existing_column_sets", "duckdb_native_lookup_index"} {
		if profile == "duckdb_native_lookup_index" {
			t := time.Now()
			duckExec(db, "CREATE INDEX events_native_visitor_lookup ON events_v2(session_visitor_id)")
			studyEmit(f, 3000000, profile, "index_build_ms", "ms", []float64{float64(time.Since(t).Microseconds()) / 1000}, nil)
		}
		duckExec(db, "SET threads=1")
		studyEmit(f, 3000000, profile, "session_lookup", "ms/query", sessionLookup(db, lookup), map[string]any{"queries_per_sample": 32, "samples": 5})
		plan := studyQuery(db, "EXPLAIN SELECT session_id FROM events_v2 WHERE site_id=? AND session_visitor_id=? AND session_visitor_id<>'' AND timestamp>=? ORDER BY timestamp DESC,id DESC LIMIT 1", []any{lookup[0][1], lookup[0][10], lookup[0][2].(int64) - 1800})
		studyEmit(f, 3000000, profile, "lookup_plan", "info", []float64{0}, plan)
		duckExec(db, "SET threads=6; CHECKPOINT")
		must(db.Close())
		s, e := os.Stat(path)
		must(e)
		studyEmit(f, 3000000, profile, "storage_before", "bytes", []float64{float64(s.Size())}, map[string]any{"initial_rows": 3000000})
		copy := filepath.Join(dir, profile+".db")
		studyCopy(path, copy)
		writer := duckOpen(copy)
		rates := []float64{}
		for rep := 0; rep < 3; rep++ {
			rows := chProbeRows(3000000, 512, rep, "append")
			for i, r := range rows {
				r[8] = hash(i % 400)
				r[10] = hash(i % 400)
			}
			rates = append(rates, embeddedIngest(writer, rows))
		}
		studyEmit(f, 3000000, profile, "app_ingest_64", "rows/s", rates, map[string]any{"batch": 64, "events_per_sample": 512, "totals": fixtureTotals(writer, 3001536)})
		must(writer.Close())
		must(os.Remove(copy))
		db = duckOpen(path)
	}
	must(db.Close())
	must(os.Remove(path))
}
