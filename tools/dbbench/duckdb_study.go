//go:build duckdb_bench

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
)

func init() { duckdbStudyRunner = runDuckdbStudy }

func duckOpen(path string) *sql.DB {
	c, err := duckdb.NewConnector(path+"?threads=6&memory_limit=4GiB", nil)
	must(err)
	db := sql.OpenDB(c)
	db.SetMaxOpenConns(7)
	must(db.Ping())
	return db
}
func duckExec(db *sql.DB, q string) { _, e := db.Exec(q); must(e) }
func duckSchema(db *sql.DB) {
	fields := []string{"id BIGINT PRIMARY KEY", "site_id BIGINT NOT NULL", "timestamp BIGINT NOT NULL"}
	for _, c := range strings.Split(cols, ",")[2:] {
		fields = append(fields, c+" VARCHAR NOT NULL")
	}
	fields = append(fields, "source_id VARCHAR NOT NULL DEFAULT ''")
	duckExec(db, "CREATE TABLE events_v2("+strings.Join(fields, ",")+")")
	duckExec(db, "COMMENT ON TABLE events_v2 IS '"+fixtureMarker+"'")
	for _, q := range []string{
		"CREATE INDEX events_site_time ON events_v2(site_id,timestamp)",
		"CREATE INDEX events_visitor_time ON events_v2(site_id,user_id,timestamp)",
		"CREATE INDEX events_session ON events_v2(site_id,session_id,timestamp)",
		"CREATE INDEX events_hash_time ON events_v2(site_id,session_visitor_id,timestamp)",
		"CREATE UNIQUE INDEX events_source ON events_v2(site_id,(NULLIF(source_id,'')))",
	} {
		duckExec(db, q)
	}
}
func duckValues(rows [][]any) [][]driver.Value {
	out := make([][]driver.Value, len(rows))
	for i, r := range rows {
		out[i] = make([]driver.Value, len(r))
		for j, v := range r {
			switch x := v.(type) {
			case int:
				out[i][j] = int64(x)
			case json.Number:
				z, e := x.Int64()
				must(e)
				out[i][j] = z
			default:
				out[i][j] = v
			}
		}
	}
	return out
}
func duckAppend(db *sql.DB, rows [][]driver.Value, batch int) {
	c, e := db.Conn(context.Background())
	must(e)
	defer c.Close()
	for lo := 0; lo < len(rows); lo += batch {
		_, e = c.ExecContext(context.Background(), "BEGIN")
		must(e)
		e = c.Raw(func(raw any) error {
			a, e := duckdb.NewAppenderFromConn(raw.(driver.Conn), "", "events_v2")
			if e != nil {
				return e
			}
			for _, r := range rows[lo:min(lo+batch, len(rows))] {
				if e = a.AppendRow(r...); e != nil {
					a.Close()
					return e
				}
			}
			return a.Close()
		})
		must(e)
		_, e = c.ExecContext(context.Background(), "COMMIT")
		must(e)
	}
}
func duckLoad(db *sql.DB, input string) {
	f, e := os.Open(input)
	must(e)
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 4096), 1024*1024)
	rows := [][]any{}
	for s.Scan() {
		var r []any
		d := json.NewDecoder(bytes.NewReader(s.Bytes()))
		d.UseNumber()
		must(d.Decode(&r))
		rows = append(rows, r)
		if len(rows) == 16384 {
			duckAppend(db, duckValues(rows), 16384)
			rows = nil
		}
	}
	must(s.Err())
	if len(rows) > 0 {
		duckAppend(db, duckValues(rows), 16384)
	}
	duckExec(db, "CHECKPOINT; ANALYZE")
}
func fixtureTotals(db *sql.DB, expected int) map[string]any {
	var n, sum int64
	must(db.QueryRow("SELECT count(*),CAST(sum(id) AS BIGINT) FROM events_v2").Scan(&n, &sum))
	if n != int64(expected) || sum != int64(expected)*(int64(expected)+1)/2 {
		panic("synthetic write row/ID checksum mismatch")
	}
	return map[string]any{"actual_rows": n, "sum_id": sum, "expected_rows": expected, "passed": true}
}
func duckQueries(db *sql.DB, n int, threads int, memory string, out *os.File, refs map[string]string, profile, dir string) {
	duckExec(db, fmt.Sprintf("SET threads=%d; SET memory_limit='%s'", threads, memory))
	for _, r := range studyReports(true) {
		rows := studyReportRows(db, r)
		canonical := studyCanonical(rows)
		if canonical != refs[r.name] {
			panic("DuckDB report differs: " + r.name)
		}
		sum := sha256.Sum256([]byte(canonical))
		samples := []float64{}
		for i := 0; i < 5; i++ {
			t := time.Now()
			studyReportRows(db, r)
			samples = append(samples, float64(time.Since(t).Microseconds())/1000)
		}
		// Profiling is a separate diagnostic execution, outside the timed samples.
		path := filepath.Join(dir, fmt.Sprintf("profile-%d-%s-%s.json", n, profile, r.name))
		duckExec(db, "SET enable_profiling='json'; SET profiling_output='"+strings.ReplaceAll(path, "'", "''")+"'")
		studyReportRows(db, r)
		duckExec(db, "PRAGMA disable_profiling")
		var diagnostic map[string]any
		b, e := os.ReadFile(path)
		must(e)
		must(json.Unmarshal(b, &diagnostic))
		studyEmit(out, n, profile, r.name, "ms", samples, map[string]any{"warmup": 1, "result_sha256": hex.EncodeToString(sum[:]), "threads": threads, "memory_limit": memory, "system_peak_buffer_memory": diagnostic["system_peak_buffer_memory"], "system_peak_temp_dir_size": diagnostic["system_peak_temp_dir_size"], "sql": r.sql, "args": r.args, "profiling": "separate untimed execution; engine buffer peak is not process RSS"})
	}
}
func sessionLookup(db *sql.DB, rows [][]any) []float64 {
	samples := []float64{}
	for rep := 0; rep < 5; rep++ {
		t := time.Now()
		for _, r := range rows {
			var session string
			e := db.QueryRow("SELECT session_id FROM events_v2 WHERE site_id=? AND session_visitor_id=? AND session_visitor_id<>'' AND timestamp>=? ORDER BY timestamp DESC,id DESC LIMIT 1", r[1], r[10], r[2].(int64)-1800).Scan(&session)
			if e != nil && e != sql.ErrNoRows {
				must(e)
			}
		}
		samples = append(samples, float64(time.Since(t).Microseconds())/1000/float64(len(rows)))
	}
	return samples
}
func embeddedIngest(writer *sql.DB, rows [][]any) float64 {
	t := time.Now()
	for lo := 0; lo < len(rows); lo += 64 {
		tx, e := writer.Begin()
		must(e)
		stmt, e := tx.Prepare("INSERT INTO events_v2(" + chAllCols + ") VALUES (" + strings.TrimSuffix(strings.Repeat("?,", 27), ",") + ")")
		must(e)
		for _, r := range rows[lo:min(lo+64, len(rows))] {
			var session string
			e = tx.QueryRow("SELECT session_id FROM events_v2 WHERE site_id=? AND session_visitor_id=? AND session_visitor_id<>'' AND timestamp>=? ORDER BY timestamp DESC,id DESC LIMIT 1", r[1], r[10], r[2].(int64)-1800).Scan(&session)
			if e != nil && e != sql.ErrNoRows {
				must(e)
			}
			if session != "" {
				r[9] = session
			}
			_, e = stmt.Exec(r...)
			must(e)
		}
		must(stmt.Close())
		must(tx.Commit())
	}
	return float64(len(rows)) / time.Since(t).Seconds()
}
func embeddedMixed(db, writer *sql.DB, engine string, n int) map[string]any {
	// Fixed finite workload: four full 30-day reports overlap one 8,192-event writer burst.
	ready := make(chan struct{})
	var wg sync.WaitGroup
	var mu sync.Mutex
	samples := []float64{}
	wg.Add(2)
	rows := chProbeRows(n, 8192, 0, "append")
	values := duckValues(rows)
	var rate float64
	go func() {
		defer wg.Done()
		<-ready
		for i := 0; i < 4; i++ {
			t := time.Now()
			studyReportRows(db, studyReports(true)[1])
			mu.Lock()
			samples = append(samples, float64(time.Since(t).Microseconds())/1000)
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		<-ready
		t := time.Now()
		if engine == "sqlite" {
			sqliteInsertPreparedRows(writer, rows, 256)
		} else {
			duckAppend(writer, values, 256)
		}
		rate = 8192 / time.Since(t).Seconds()
	}()
	close(ready)
	wg.Wait()
	return map[string]any{"read_ms": samples, "read_median_ms": studyMedian(samples), "write_rows_per_second": rate, "read_queries": 4, "read_workers": 1, "write_events": 8192, "write_batch": 256, "finite_burst": true, "totals": fixtureTotals(db, n+8192)}
}
func runDuckdbStudy(dir, out, levels string) {
	must(os.Mkdir(dir, 0700))
	f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	for _, s := range strings.Split(levels, ",") {
		n, e := strconv.Atoi(s)
		must(e)
		if n < 1000 {
			panic(">=1000 synthetic rows required")
		}
		sqlite, input, digest := chStudySeed(dir, n, f)
		r, w := studyOpen(sqlite)
		refs := map[string]string{}
		for _, report := range studyReports(true) {
			rows := studyReportRows(r, report)
			canonical := studyCanonical(rows)
			refs[report.name] = canonical
			sum := sha256.Sum256([]byte(canonical))
			samples := []float64{}
			for i := 0; i < 5; i++ {
				t := time.Now()
				studyReportRows(r, report)
				samples = append(samples, float64(time.Since(t).Microseconds())/1000)
			}
			studyEmit(f, n, "sqlite", report.name, "ms", samples, map[string]any{"warmup": 1, "result_sha256": hex.EncodeToString(sum[:]), "explain": studyPlan(r, report)})
		}
		var sv string
		must(r.QueryRow("SELECT sqlite_version()").Scan(&sv))
		sqliteBench := Bench{engine: "sqlite", db: r}
		studyEmit(f, n, "sqlite", "storage_before", "bytes", []float64{float64(sqliteBench.size())}, nil)
		lookup := [][]any{}
		for _, existing := range studyQuery(r, "SELECT site_id,timestamp,session_visitor_id FROM events_v2 ORDER BY id DESC LIMIT 32", nil) {
			site, e := strconv.ParseFloat(existing[0], 64)
			must(e)
			at, e := strconv.ParseFloat(existing[1], 64)
			must(e)
			r := make([]any, 11)
			r[1] = int64(site)
			r[2] = int64(at) + 1800
			r[10] = existing[2]
			lookup = append(lookup, r)
		}
		studyEmit(f, n, "sqlite", "session_lookup", "ms/query", sessionLookup(r, lookup), map[string]any{"queries_per_sample": 32, "samples": 5, "purpose": "current ingestion session lookup, matching synthetic visitors where present"})
		must(r.Close())
		must(w.Close())
		duckPath := filepath.Join(dir, fmt.Sprintf("duckdb-%d.db", n))
		db := duckOpen(duckPath)
		duckSchema(db)
		duckLoad(db, input)
		fixtureTotals(db, n)
		var dv string
		must(db.QueryRow("SELECT version()").Scan(&dv))
		studyEmit(f, n, "fixture", "input_sha256", "info", []float64{0}, map[string]any{"json_compact_each_row_sha256": digest, "sqlite_version": sv, "duckdb_version": dv, "rows": n})
		for _, threads := range []int{1, 6} {
			duckQueries(db, n, threads, "4GiB", f, refs, fmt.Sprintf("duckdb_%d", threads), dir)
		}
		duckExec(db, "SET threads=1")
		studyEmit(f, n, "duckdb_1", "session_lookup", "ms/query", sessionLookup(db, lookup), map[string]any{"queries_per_sample": 32, "samples": 5, "indexes": "four full secondary indexes + source expression unique index + id PK"})
		duckExec(db, "CHECKPOINT")
		must(db.Close())
		info, e := os.Stat(duckPath)
		must(e)
		studyEmit(f, n, "duckdb_6", "storage_before", "bytes", []float64{float64(info.Size())}, map[string]any{"checkpointed": true, "indexes": "same column sets as SQLite; full instead of partial indexes; unique source uses NULLIF expression"})
		for _, batch := range []int{64, 256, 16384} {
			for _, mode := range []string{"append", "shuffled"} {
				key := fmt.Sprintf("bulk_%s_%d", mode, batch)
				count := 8192
				if batch == 16384 {
					count = 32768
				}
				payload := [][][]any{}
				duckPayload := [][][]driver.Value{}
				for rep := 0; rep < 3; rep++ {
					rows := chProbeRows(n, count, rep, mode)
					payload = append(payload, rows)
					duckPayload = append(duckPayload, duckValues(rows))
				}
				for _, engine := range []string{"sqlite", "duckdb_6"} {
					path := filepath.Join(dir, fmt.Sprintf("write-%d-%s-%s.db", n, engine, key))
					src := sqlite
					if engine != "sqlite" {
						src = duckPath
					}
					studyCopy(src, path)
					var rd, wr *sql.DB
					if engine == "sqlite" {
						rd, wr = studyOpen(path)
					} else {
						rd = duckOpen(path)
						wr = rd
					}
					rates := []float64{}
					for rep := 0; rep < 3; rep++ {
						t := time.Now()
						if engine == "sqlite" {
							sqliteInsertPreparedRows(wr, payload[rep], batch)
						} else {
							duckAppend(wr, duckPayload[rep], batch)
						}
						rates = append(rates, float64(count)/time.Since(t).Seconds())
					}
					totals := fixtureTotals(rd, n+3*count)
					studyEmit(f, n, engine, key, "rows/s", rates, map[string]any{"batch": batch, "events_per_sample": count, "session_lookup_included": false, "payload_generation_included": false, "write_path": map[bool]string{true: "SQLite SQL argument packing inside timer", false: "DuckDB Appender; value conversion outside timer"}[engine == "sqlite"], "totals": totals})
					must(rd.Close())
					if wr != rd {
						must(wr.Close())
					}
					must(os.Remove(path))
				}
			}
		}
		for _, engine := range []string{"sqlite", "duckdb_6"} {
			path := filepath.Join(dir, fmt.Sprintf("ingest-%d-%s.db", n, engine))
			src := sqlite
			if engine != "sqlite" {
				src = duckPath
			}
			studyCopy(src, path)
			var rd, wr *sql.DB
			if engine == "sqlite" {
				rd, wr = studyOpen(path)
			} else {
				rd = duckOpen(path)
				wr = rd
			}
			rates := []float64{}
			for rep := 0; rep < 3; rep++ {
				rows := chProbeRows(n, 512, rep, "append")
				for i, r := range rows {
					r[8] = hash(i % 400)
					r[10] = hash(i % 400)
				}
				rates = append(rates, embeddedIngest(wr, rows))
			}
			studyEmit(f, n, engine, "app_ingest_64", "rows/s", rates, map[string]any{"batch": 64, "events_per_sample": 512, "session_lookup_included": true, "payload_generation_included": false, "finite_burst": true, "totals": fixtureTotals(rd, n+1536)})
			must(rd.Close())
			if wr != rd {
				must(wr.Close())
			}
			must(os.Remove(path))
		}
		for _, engine := range []string{"sqlite", "duckdb_6"} {
			path := filepath.Join(dir, fmt.Sprintf("mixed-%d-%s.db", n, engine))
			src := sqlite
			if engine != "sqlite" {
				src = duckPath
			}
			studyCopy(src, path)
			var rd, wr *sql.DB
			if engine == "sqlite" {
				rd, wr = studyOpen(path)
			} else {
				rd = duckOpen(path)
				wr = rd
			}
			mixed := embeddedMixed(rd, wr, engine, n)
			studyEmit(f, n, engine, "mixed_summary_30d", "ms", []float64{mixed["read_median_ms"].(float64)}, mixed)
			must(rd.Close())
			if wr != rd {
				must(wr.Close())
			}
			must(os.Remove(path))
		}
		// Remove only files created by this invocation after all probes close.
		must(os.Remove(sqlite))
		must(os.Remove(duckPath))
		if keepStudyInput && n == 3000000 {
			studyCopy(input, filepath.Join(filepath.Dir(dir), "shared-events-3000000.jsonl"))
		}
		must(os.Remove(input))
	}
}
