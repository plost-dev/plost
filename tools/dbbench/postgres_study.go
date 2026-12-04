package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func postgresReport(r studyReport) studyReport {
	r.sql = append([]string{}, r.sql...)
	for i, q := range r.sql {
		r.sql[i] = (&Bench{engine: "postgres"}).q(q)
	}
	return r
}
func postgresInsertPreparedRows(db *sql.DB, rows [][]any, batch int) {
	for lo := 0; lo < len(rows); lo += batch {
		tx, e := db.Begin()
		must(e)
		for start := lo; start < min(lo+batch, len(rows)); start += 512 {
			hi := min(start+512, min(lo+batch, len(rows)))
			values := []any{}
			groups := []string{}
			for _, r := range rows[start:hi] {
				values = append(values, r...)
				groups = append(groups, "("+strings.TrimSuffix(strings.Repeat("?,", 27), ",")+")")
			}
			q := (&Bench{engine: "postgres"}).q("INSERT INTO events_v2(" + chAllCols + ") VALUES " + strings.Join(groups, ","))
			_, e = tx.Exec(q, values...)
			must(e)
		}
		must(tx.Commit())
	}
}
func pgFixtureTotals(db *sql.DB, expected int) any {
	var n, sum int64
	must(db.QueryRow("SELECT count(*),sum(id) FROM events_v2").Scan(&n, &sum))
	if n != int64(expected) || sum != int64(expected)*(int64(expected)+1)/2 {
		panic("PostgreSQL row/ID checksum mismatch")
	}
	return map[string]any{"actual_rows": n, "sum_id": sum, "expected_rows": expected, "passed": true}
}
func runPostgresStudy(root, out, levels string) {
	if !strings.HasPrefix(filepath.Base(root), "plost-duckdb-study.") {
		panic("private generated study root required")
	}
	dsn := "postgres://postgres@127.0.0.1:55467/postgres?sslmode=disable"
	admin, e := sql.Open("pgx", dsn)
	must(e)
	defer admin.Close()
	var actual string
	must(admin.QueryRow("SHOW data_directory").Scan(&actual))
	expected, e := filepath.EvalSymlinks(filepath.Join(root, "pgdata"))
	must(e)
	actual, e = filepath.EvalSymlinks(actual)
	must(e)
	if actual != expected {
		panic("refusing PostgreSQL outside private task root")
	}
	name := "plost_bench_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	_, e = admin.Exec("CREATE DATABASE " + name)
	must(e)
	dsn = "postgres://postgres@127.0.0.1:55467/" + name + "?sslmode=disable"
	db, e := sql.Open("pgx", dsn)
	must(e)
	db.SetMaxOpenConns(6)
	w, e := sql.Open("pgx", dsn)
	must(e)
	w.SetMaxOpenConns(1)
	f, e := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	defer func() { db.Close(); w.Close(); _, e := admin.Exec("DROP DATABASE " + name + " WITH (FORCE)"); must(e) }()
	var version string
	must(db.QueryRow("SELECT version()").Scan(&version))
	settings := studyQuery(db, "SELECT name,setting,unit FROM pg_settings WHERE name IN ('shared_buffers','work_mem','max_parallel_workers_per_gather','max_parallel_workers','fsync','synchronous_commit') ORDER BY name", nil)
	studyEmit(f, 0, "postgres", "version", "info", []float64{0}, map[string]any{"version": version, "settings": settings})
	for _, s := range strings.Split(levels, ",") {
		n, e := strconv.Atoi(s)
		must(e)
		if n < 1000 {
			panic("at least 1000 generated rows required")
		}
		_, e = w.Exec("DROP TABLE IF EXISTS events_v2")
		must(e)
		b := Bench{engine: "postgres", db: db, writer: w, file: f, ctx: context.Background()}
		b.schema()
		conn, e := pgx.Connect(context.Background(), dsn)
		must(e)
		input, e := os.Open(filepath.Join(root, "shared-events-3000000.jsonl"))
		must(e)
		h := sha256.New()
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 1024*1024)
		count := 0
		rows := [][]any{}
		flush := func() {
			if len(rows) == 0 {
				return
			}
			_, e = conn.CopyFrom(context.Background(), pgx.Identifier{"events_v2"}, strings.Split(chAllCols, ","), pgx.CopyFromRows(rows))
			must(e)
			rows = nil
		}
		for count < n && scanner.Scan() {
			h.Write(scanner.Bytes())
			h.Write([]byte{'\n'})
			var row []any
			decoder := json.NewDecoder(bytes.NewReader(scanner.Bytes()))
			decoder.UseNumber()
			must(decoder.Decode(&row))
			for i, v := range row {
				if x, ok := v.(json.Number); ok {
					row[i], e = x.Int64()
					must(e)
				}
			}
			rows = append(rows, row)
			count++
			if len(rows) == 16384 {
				flush()
			}
		}
		must(scanner.Err())
		must(input.Close())
		flush()
		must(conn.Close(context.Background()))
		if count != n {
			panic("synthetic input too short")
		}
		_, e = w.Exec("VACUUM (ANALYZE) events_v2")
		must(e)
		studyEmit(f, n, "postgres", "input_sha256", "info", []float64{0}, map[string]any{"json_compact_each_row_sha256": hex.EncodeToString(h.Sum(nil)), "totals": pgFixtureTotals(db, n)})
		studyEmit(f, n, "postgres", "storage_before", "bytes", []float64{float64(b.size())}, nil)
		for _, original := range studyReports(true) {
			r := postgresReport(original)
			rows := studyReportRows(db, r)
			sum := sha256.Sum256([]byte(studyCanonical(rows)))
			samples := []float64{}
			for i := 0; i < 5; i++ {
				t := time.Now()
				studyReportRows(db, r)
				samples = append(samples, float64(time.Since(t).Microseconds())/1000)
			}
			plans := []any{}
			for _, q := range r.sql {
				plans = append(plans, studyQuery(db, "EXPLAIN (FORMAT JSON) "+q, r.args))
			}
			studyEmit(f, n, "postgres", r.name, "ms", samples, map[string]any{"result_sha256": hex.EncodeToString(sum[:]), "warmup": 1, "sql": r.sql, "args": r.args, "explain": plans})
		}
		for _, batch := range []int{64, 256, 16384} {
			for _, mode := range []string{"append", "shuffled"} {
				// Keep the read fixture unchanged: a separate generated table per write case.
				_, e = w.Exec("ALTER TABLE events_v2 RENAME TO baseline_events; CREATE TABLE events_v2 (LIKE baseline_events INCLUDING ALL); INSERT INTO events_v2 SELECT * FROM baseline_events")
				must(e)
				count := 8192
				if batch == 16384 {
					count = 32768
				}
				rates := []float64{}
				for rep := 0; rep < 3; rep++ {
					rows := chProbeRows(n, count, rep, mode)
					t := time.Now()
					postgresInsertPreparedRows(w, rows, batch)
					rates = append(rates, float64(count)/time.Since(t).Seconds())
				}
				studyEmit(f, n, "postgres", fmt.Sprintf("bulk_%s_%d", mode, batch), "rows/s", rates, map[string]any{"batch": batch, "events_per_sample": count, "session_lookup_included": false, "payload_generation_included": false, "totals": pgFixtureTotals(db, n+3*count), "write_path": "one logical transaction; SQL statements up to 512 rows; argument packing timed; synchronous_commit=on"})
				_, e = w.Exec("DROP TABLE events_v2; ALTER TABLE baseline_events RENAME TO events_v2")
				must(e)
			}
		}
	}
}
