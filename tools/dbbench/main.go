// dbbench measures synthetic Plost event SQL in an explicitly isolated database.
package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	"math/rand"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Result struct {
	Engine  string    `json:"engine"`
	Rows    int       `json:"rows"`
	Metric  string    `json:"metric"`
	Unit    string    `json:"unit"`
	Samples []float64 `json:"samples"`
	Median  float64   `json:"median"`
	Details any       `json:"details,omitempty"`
}
type Bench struct {
	engine string
	db     *sql.DB
	writer *sql.DB
	file   *os.File
	ctx    context.Context
}

var onlyMetric string
var queryTimeout = 180 * time.Second
var duckdbStudyRunner func(string, string, string)
var duckdbLookupProbeRunner func(string, string)
var keepStudyInput bool
var annualStudyRunner func(string, int)
var annualReadProbeRunner func(string)

func must(err error) {
	if err != nil {
		panic(err)
	}
}
func (b *Bench) q(s string) string {
	if b.engine != "postgres" {
		return s
	}
	n := 0
	var out strings.Builder
	for _, c := range s {
		if c == '?' {
			n++
			out.WriteString("$" + strconv.Itoa(n))
		} else {
			out.WriteRune(c)
		}
	}
	return out.String()
}
func (b *Bench) emit(n int, key, unit string, s []float64, details any) {
	v := append([]float64(nil), s...)
	sort.Float64s(v)
	r := Result{b.engine, n, key, unit, s, v[len(v)/2], details}
	must(json.NewEncoder(b.file).Encode(r))
	fmt.Printf("%s n=%d %s %.2f %s\n", b.engine, n, key, r.Median, unit)
}
func (b *Bench) run(query string, args ...any) {
	ctx, cancel := context.WithTimeout(b.ctx, queryTimeout)
	defer cancel()
	rows, err := b.db.QueryContext(ctx, b.q(query), args...)
	must(err)
	defer rows.Close()
	cols, err := rows.Columns()
	must(err)
	dest := make([]any, len(cols))
	for i := range dest {
		dest[i] = new(any)
	}
	for rows.Next() {
		must(rows.Scan(dest...))
	}
	must(rows.Err())
}
func (b *Bench) size() int64 {
	var n int64
	switch b.engine {
	case "sqlite":
		must(b.db.QueryRow("PRAGMA page_count").Scan(&n))
		var p int64
		must(b.db.QueryRow("PRAGMA page_size").Scan(&p))
		n *= p
	case "postgres":
		must(b.db.QueryRow("SELECT pg_total_relation_size('events_v2')").Scan(&n))
	case "mysql":
		must(b.db.QueryRow("SELECT COALESCE(data_length+index_length,0) FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='events_v2'").Scan(&n))
	}
	return n
}

const cols = "site_id,timestamp,name,hostname,pathname,referrer_source,referrer,user_id,session_id,session_visitor_id,country_code,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,props,via"
const end int64 = 1794268800

func hash(i int) string { v := sha256.Sum256([]byte(strconv.Itoa(i))); return hex.EncodeToString(v[:]) }
func event(i, total int, r *rand.Rand) []any {
	visit := (i/10)*4 + [...]int{0, 1, 1, 2, 2, 2, 3, 3, 3, 3}[i%10]
	visitor := visit / 2
	site := 1
	if visitor%10 >= 7 {
		site = 2 + visitor%9
	}
	// Fixed seed prefixes span all 30 days; visits have 1, 2, 3 or 4 events.
	at := end - 30*86400 + int64((visit*104729)%1200000)*(30*86400-60)/1200000 + int64(i%4)*10
	source := []string{"Direct", "google.com", "bing.com", "chatgpt.com", "twitter.com", "example.test"}[r.Intn(6)]
	name := "pageview"
	props := "{}"
	if i%10 == 9 {
		name = "purchase"
		props = `{"product":"demo","quantity":2,"member":true}`
	}
	path := fmt.Sprintf("/page/%d", int(r.ExpFloat64()*100)%3000)
	country := []string{"US", "CN", "DE", "JP", "GB"}[r.Intn(5)]
	return []any{site, at, name, "bench.example", path, source, "", hash(visitor), hash(visit)[:32], hash(visitor), country, "region-1", "city-1", "", "Chrome", "macOS", "Desktop", "en-US", "1920x1080", "Synthetic page", "", "", "", props, "send"}
}
func (b *Bench) load(start, stop, total int, r *rand.Rand) {
	var dbtime time.Duration
	beg := time.Now()
	for lo := start; lo < stop; lo += 256 {
		hi := min(lo+256, stop)
		args := make([]any, 0, (hi-lo)*25)
		groups := make([]string, 0, hi-lo)
		for i := lo; i < hi; i++ {
			args = append(args, event(i, total, r)...)
			groups = append(groups, "("+strings.TrimSuffix(strings.Repeat("?,", 25), ",")+")")
		}
		t := time.Now()
		_, err := b.writer.ExecContext(b.ctx, b.q("INSERT INTO events_v2("+cols+") VALUES "+strings.Join(groups, ",")), args...)
		must(err)
		dbtime += time.Since(t)
	}
	b.emit(stop, "load_rows_per_sec", "rows/s", []float64{float64(stop-start) / dbtime.Seconds()}, map[string]any{"added_rows": stop - start, "batch": 256, "wall_seconds": time.Since(beg).Seconds(), "sql_seconds": dbtime.Seconds(), "note": "bulk seed with indexes present; excludes event generation, not HTTP throughput"})
}
func (b *Bench) write(count int, seed int, full bool) (float64, []float64) {
	beg := time.Now()
	batchTimes := []float64{}
	r := rand.New(rand.NewSource(int64(seed)))
	for lo := 0; lo < count; lo += 64 {
		t := time.Now()
		tx, err := b.writer.BeginTx(b.ctx, nil)
		must(err)
		stmt, err := tx.PrepareContext(b.ctx, b.q("INSERT INTO events_v2("+cols+") VALUES ("+strings.TrimSuffix(strings.Repeat("?,", 25), ",")+")"))
		must(err)
		for i := lo; i < min(lo+64, count); i++ {
			ev := event(seed+i, 5000000, r)
			ev[1] = end + int64(seed+i)
			ev[7] = hash(i % 400)
			ev[9] = hash(i % 400)
			var session string
			err = tx.QueryRowContext(b.ctx, b.q("SELECT session_id FROM events_v2 WHERE site_id=? AND session_visitor_id=? AND session_visitor_id<>'' AND timestamp>=? ORDER BY timestamp DESC,id DESC LIMIT 1"), ev[0], ev[9], ev[1].(int64)-1800).Scan(&session)
			if err != nil && err != sql.ErrNoRows {
				panic(err)
			}
			if session != "" {
				ev[8] = session
			}
			_, err = stmt.ExecContext(b.ctx, ev...)
			must(err)
		}
		must(stmt.Close())
		must(tx.Commit())
		batchTimes = append(batchTimes, float64(time.Since(t).Microseconds())/1000)
	}
	return float64(count) / time.Since(beg).Seconds(), batchTimes
}

// Probes must never be usable against a normal Plost installation.
const fixtureMarker = "plost-dbbench-v1-synthetic"
const fixtureAppID = 1347174990

func (b *Bench) requireFixture() error {
	var tables int
	var marker string
	var err error
	switch b.engine {
	case "sqlite":
		err = b.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables)
		if err != nil {
			return err
		}
		var id int
		if err = b.db.QueryRow("PRAGMA application_id").Scan(&id); err != nil {
			return err
		}
		if id == fixtureAppID {
			marker = fixtureMarker
		}
	case "postgres":
		err = b.db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema='public'").Scan(&tables)
		if err != nil {
			return err
		}
		err = b.db.QueryRow("SELECT COALESCE(obj_description(to_regclass('public.events_v2'),'pg_class'),'')").Scan(&marker)
	case "mysql":
		err = b.db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&tables)
		if err != nil {
			return err
		}
		err = b.db.QueryRow("SELECT table_comment FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='events_v2'").Scan(&marker)
	}
	if err != nil {
		return err
	}
	if tables != 1 || marker != fixtureMarker {
		return fmt.Errorf("probe refused: expected the one-table synthetic benchmark marker")
	}
	return nil
}
func (b *Bench) schema() {
	var exists int
	switch b.engine {
	case "sqlite":
		must(b.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&exists))
	case "postgres":
		must(b.db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema='public'").Scan(&exists))
	case "mysql":
		must(b.db.QueryRow("SELECT count(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&exists))
	}
	if exists != 0 {
		panic("benchmark requires an EMPTY dedicated database")
	}
	id := "INTEGER PRIMARY KEY AUTOINCREMENT"
	txt := "TEXT"
	num := "INTEGER"
	suffix := ""
	if b.engine == "postgres" {
		id = "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY"
		num = "BIGINT"
	}
	if b.engine == "mysql" {
		id = "BIGINT PRIMARY KEY AUTO_INCREMENT"
		num = "BIGINT"
		txt = "VARCHAR(255)"
		suffix = " ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin"
	}
	fields := []string{"id " + id, "site_id " + num + " NOT NULL", "timestamp " + num + " NOT NULL"}
	for _, c := range strings.Split(cols, ",")[2:] {
		typ := txt
		if c == "props" || c == "referrer" || c == "title" || c == "pathname" {
			typ = "TEXT"
		}
		fields = append(fields, c+" "+typ+" NOT NULL")
	}
	if b.engine == "mysql" {
		fields = append(fields, "source_key VARCHAR(255) GENERATED ALWAYS AS (NULLIF(source_id,'')) VIRTUAL")
	}
	fields = append(fields, "source_id "+txt+" NOT NULL DEFAULT ''")
	_, err := b.writer.Exec("CREATE TABLE events_v2(" + strings.Join(fields, ",") + ")" + suffix)
	must(err)
	for _, s := range []string{"CREATE INDEX events_site_time ON events_v2(site_id,timestamp)", "CREATE INDEX events_visitor_time ON events_v2(site_id,user_id,timestamp DESC)", "CREATE INDEX events_session ON events_v2(site_id,session_id,timestamp)", "CREATE INDEX events_hash_time ON events_v2(site_id,session_visitor_id,timestamp DESC)"} {
		if strings.Contains(s, "events_hash_time") && b.engine != "mysql" {
			s += " WHERE session_visitor_id<>''"
		}
		_, err = b.writer.Exec(s)
		must(err)
	}
	s := "CREATE UNIQUE INDEX events_source ON events_v2(site_id,source_id) WHERE source_id<>''"
	if b.engine == "mysql" {
		s = "CREATE UNIQUE INDEX events_source ON events_v2(site_id,source_key)"
	}
	_, err = b.writer.Exec(s)
	must(err)
	switch b.engine {
	case "sqlite":
		_, err = b.writer.Exec(fmt.Sprintf("PRAGMA application_id=%d", fixtureAppID))
	case "postgres":
		_, err = b.writer.Exec("COMMENT ON TABLE events_v2 IS '" + fixtureMarker + "'")
	case "mysql":
		_, err = b.writer.Exec("ALTER TABLE events_v2 COMMENT='" + fixtureMarker + "'")
	}
	must(err)

}
func (b *Bench) reads(n int) {
	v := "COALESCE(NULLIF(session_visitor_id,''),user_id)"
	w := "site_id=? AND timestamp>=? AND timestamp<?"
	overview := "SELECT count(DISTINCT " + v + "),count(DISTINCT session_id),count(*) FROM events_v2 WHERE " + w + " AND name='pageview'"
	queries := []struct {
		name, sql string
		days      int
	}{
		{"overview_24h", overview, 1}, {"overview_30d", overview, 30},
		{"bounce_duration_30d", "SELECT COALESCE(100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*),0),COALESCE(avg(dur),0) FROM (SELECT count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM events_v2 WHERE " + w + " AND name='pageview' GROUP BY session_id) AS visits", 30},
		{"pages_rank_30d", "SELECT pathname,count(DISTINCT " + v + ") AS n FROM events_v2 WHERE " + w + " AND name='pageview' GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200", 30},
		{"entry_pages_30d", "SELECT pathname,count(DISTINCT visitor) AS n FROM (SELECT pathname," + v + " AS visitor,row_number() OVER (PARTITION BY session_id ORDER BY timestamp ASC,id ASC) AS rn FROM events_v2 WHERE " + w + " AND name='pageview') AS ordered_pages WHERE rn=1 GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200", 30},
	}
	bounds := "CASE"
	var args []any
	for i := 1; i <= 30; i++ {
		bounds += " WHEN timestamp<? THEN " + strconv.Itoa(i-1)
		args = append(args, end-30*86400+int64(i)*86400)
	}
	bounds += " ELSE -1 END"
	queries = append(queries, struct {
		name, sql string
		days      int
	}{"trend_30d", "WITH ev AS (SELECT " + bounds + " AS bucket," + v + " AS visitor,session_id AS visit,timestamp FROM events_v2 WHERE " + w + " AND name='pageview'), vi AS (SELECT min(bucket) AS bucket,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM ev GROUP BY visit), b AS (SELECT bucket,count(*) AS pv FROM ev GROUP BY bucket), va AS (SELECT bucket,count(*) AS n,100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*) AS bounce,avg(dur) AS dur FROM vi GROUP BY bucket), vu AS (SELECT bucket,count(DISTINCT visitor) AS n FROM ev GROUP BY bucket) SELECT b.bucket,COALESCE(vu.n,0),b.pv,COALESCE(va.n,0),COALESCE(va.bounce,0),COALESCE(va.dur,0) FROM b LEFT JOIN vu ON vu.bucket=b.bucket LEFT JOIN va ON va.bucket=b.bucket", 30})
	for _, days := range []int{1, 30} {
		var visitors, visits, pv int64
		must(b.db.QueryRow(b.q(overview), 1, end-int64(days)*86400, end).Scan(&visitors, &visits, &pv))
		b.emit(n, fmt.Sprintf("correctness_%dd", days), "counts", []float64{0}, map[string]int64{"visitors": visitors, "visits": visits, "pageviews": pv})
	}
	for _, q := range queries {
		if onlyMetric != "" && onlyMetric != q.name {
			continue
		}
		a := []any{1, end - int64(q.days)*86400, end}
		if q.name == "trend_30d" {
			a = append(append([]any{}, args...), a...)
		}
		b.run(q.sql, a...)
		samples := []float64{}
		for j := 0; j < 5; j++ {
			t := time.Now()
			b.run(q.sql, a...)
			samples = append(samples, float64(time.Since(t).Microseconds())/1000)
		}
		b.emit(n, q.name, "ms", samples, map[string]any{"sql": q.sql, "args": a, "warmup": 1, "cache": "warm, direct SQL, application result cache bypassed"})
		prefix := "EXPLAIN QUERY PLAN "
		if b.engine == "postgres" {
			prefix = "EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) "
		}
		if b.engine == "mysql" {
			prefix = "EXPLAIN ANALYZE "
		}
		rows, err := b.db.QueryContext(b.ctx, b.q(prefix+q.sql), a...)
		must(err)
		c, _ := rows.Columns()
		plan := [][]any{}
		for rows.Next() {
			vals := make([]any, len(c))
			p := make([]any, len(c))
			for i := range vals {
				p[i] = &vals[i]
			}
			must(rows.Scan(p...))
			for i, v := range vals {
				if x, ok := v.([]byte); ok {
					vals[i] = string(x)
				}
			}
			plan = append(plan, vals)
		}
		must(rows.Close())
		b.emit(n, "plan_"+q.name, "plan", []float64{0}, plan)
	}
}
func (b *Bench) mixed(n int) {
	ctx, cancel := context.WithCancel(b.ctx)
	defer cancel()
	_ = ctx
	var wg sync.WaitGroup
	lat := make([][]float64, 6)
	beg := time.Now()
	for k := 0; k < 6; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				t := time.Now()
				b.run("SELECT count(DISTINCT COALESCE(NULLIF(session_visitor_id,''),user_id)),count(*) FROM events_v2 WHERE site_id=? AND timestamp>=? AND timestamp<? AND name='pageview'", 1, end-86400, end)
				lat[k] = append(lat[k], float64(time.Since(t).Microseconds())/1000)
			}
		}(k)
	}
	rate, times := b.write(2048, 9000000+n, false)
	wg.Wait()
	all := []float64{}
	for _, v := range lat {
		all = append(all, v...)
	}
	b.emit(n, "mixed_read_latency", "ms", all, map[string]any{"reader_workers": 6, "queries": 30, "writer_rows": 2048, "wall_seconds": time.Since(beg).Seconds(), "note": "finite overlapping burst, not steady-state saturation"})
	b.emit(n, "mixed_write_rows_per_sec", "rows/s", []float64{rate}, map[string]any{"batch_ms": times})
}
func main() {
	engine := flag.String("engine", "sqlite", "")
	dsn := flag.String("dsn", os.Getenv("PLOST_BENCH_DSN"), "isolated test database; environment variable preferred")
	out := flag.String("out", "", "")
	levels := flag.String("levels", "100000,1000000,3000000", "")
	covering := flag.Bool("covering-probe", false, "only for the SQLite file created by this benchmark; add a test index and remeasure reads")
	readProbe := flag.Bool("read-probe", false, "repeat reads only on a benchmark-created 3m-row fixture")
	resume := flag.Int("resume-at", 0, "resume reads/writes after a completed seed stage, only on the harness fixture")
	flag.StringVar(&onlyMetric, "only-metric", "", "optional read-family filter; __none__ skips timed read families")
	flag.DurationVar(&queryTimeout, "query-timeout", 180*time.Second, "per-query timeout")
	flag.BoolVar(&keepStudyInput, "keep-study-input", false, "retain only the generated 3m input for sequential four-engine comparisons")
	studyDir := flag.String("sqlite-study-dir", "", "new, nonexistent directory for synthetic SQLite index/SQL tradeoff study")
	chDir := flag.String("clickhouse-study-dir", "", "new synthetic study directory; never takes an application DSN")
	chHTTP := flag.String("clickhouse-http", "http://127.0.0.1:58123", "isolated task server only")
	duckDir := flag.String("duckdb-study-dir", "", "new synthetic SQLite/DuckDB study directory; requires duckdb_bench build tag")
	pgStudy := flag.String("postgres-study-root", "", "private study root with pgdata and shared generated event input")
	duckLookup := flag.String("duckdb-lookup-probe-root", "", "native single-field lookup index probe on newly generated study input")
	annualDir := flag.String("annual-study-dir", "", "new synthetic annual dashboard comparison directory; requires duckdb_bench")
	annualRows := flag.Int("annual-rows", 2200000, "synthetic pageviews; multiple of 11")
	annualReadDir := flag.String("annual-read-probe-dir", "", "read-only query-plan experiment on validated synthetic annual specimen")
	flag.Parse()
	if *annualReadDir != "" {
		if *dsn != "" || annualReadProbeRunner == nil {
			panic("annual read probe forbids DSNs and requires duckdb_bench")
		}
		annualReadProbeRunner(*annualReadDir)
		return
	}
	if *annualDir != "" {
		if *dsn != "" || annualStudyRunner == nil {
			panic("annual study forbids DSNs and requires -tags duckdb_bench")
		}
		annualStudyRunner(*annualDir, *annualRows)
		return
	}
	if *duckLookup != "" {
		if *dsn != "" || *out == "" || duckdbLookupProbeRunner == nil {
			panic("native DuckDB lookup probe requires tagged build, output and no DSN")
		}
		duckdbLookupProbeRunner(*duckLookup, *out)
		return
	}
	if *pgStudy != "" {
		if *dsn != "" || *out == "" {
			panic("PostgreSQL study requires output and forbids DSNs")
		}
		runPostgresStudy(*pgStudy, *out, *levels)
		return
	}
	if *duckDir != "" {
		if *dsn != "" || *out == "" || duckdbStudyRunner == nil {
			panic("DuckDB study requires output, forbids DSNs and requires -tags duckdb_bench")
		}
		duckdbStudyRunner(*duckDir, *out, *levels)
		return
	}
	if *chDir != "" {
		if *dsn != "" || *out == "" {
			panic("ClickHouse study requires output and forbids DSNs")
		}
		runClickhouseStudy(*chDir, *out, *chHTTP, *levels)
		return
	}
	if *studyDir != "" {
		if *dsn != "" {
			panic("study does not accept a DSN")
		}
		if *out == "" {
			panic("study requires explicit output")
		}
		runSQLiteStudy(*studyDir, *out, *levels)
		return
	}
	if *out == "" || *dsn == "" {
		panic("explicit -out and -dsn required; only use a new disposable database")
	}
	driver := *engine
	if driver == "postgres" {
		driver = "pgx"
	}
	db, err := sql.Open(driver, *dsn)
	must(err)
	defer db.Close()
	db.SetMaxOpenConns(6)
	writer, err := sql.Open(driver, *dsn)
	must(err)
	defer writer.Close()
	writer.SetMaxOpenConns(1)
	must(os.MkdirAll(filepath.Dir(*out), 0700))
	f, err := os.OpenFile(*out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	defer f.Close()
	b := Bench{*engine, db, writer, f, context.Background()}
	if *engine == "sqlite" {
		_, err = writer.Exec("PRAGMA journal_mode=WAL; PRAGMA synchronous=NORMAL; PRAGMA cache_size=-4096; PRAGMA temp_store=FILE;")
		must(err)
	}
	if *resume > 0 {
		must(b.requireFixture())
		var n int
		must(db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n))
		if n != *resume {
			panic("resume fixture row count mismatch")
		}
		b.reads(n)
		rate, times := b.write(2048, 6000000+n, false)
		b.emit(n, "ingest_rows_per_sec", "rows/s", []float64{rate}, map[string]any{"batch_ms": times, "batch_size": 64, "row_count": 2048, "session_lookup_per_row": true, "recovery": "same-config retry after an isolated server restart"})
		b.mixed(n)
		_, err = writer.Exec(b.q("DELETE FROM events_v2 WHERE timestamp>=?"), end)
		must(err)
		return
	}
	if *readProbe {
		must(b.requireFixture())
		var n int
		must(db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n))
		if n != 3000000 {
			panic("read probe requires the completed 3m-row benchmark fixture")
		}
		b.reads(n)
		return
	}
	if *covering {
		must(b.requireFixture())
		if *engine != "sqlite" {
			panic("covering probe is SQLite only")
		}
		var tables, n int
		must(db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").Scan(&tables))
		must(db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n))
		if tables != 1 || n != 3000000 {
			panic("covering probe expects the benchmark's one-table 3m-row fixture")
		}
		t := time.Now()
		_, err = writer.Exec("CREATE INDEX bench_pageview_cover ON events_v2(site_id,timestamp,session_visitor_id,user_id,session_id,pathname) WHERE name='pageview'")
		must(err)
		b.emit(n, "covering_index_build_seconds", "seconds", []float64{time.Since(t).Seconds()}, nil)
		b.emit(n, "table_and_indexes_bytes", "bytes", []float64{float64(b.size())}, nil)
		b.reads(n)
		return
	}
	b.schema()
	var version string
	switch *engine {
	case "sqlite":
		must(db.QueryRow("SELECT sqlite_version()").Scan(&version))
	case "postgres":
		must(db.QueryRow("SELECT version()").Scan(&version))
	case "mysql":
		must(db.QueryRow("SELECT version()").Scan(&version))
	}
	b.emit(0, "version", "info", []float64{0}, version)
	r := rand.New(rand.NewSource(20261110))
	loaded := 0
	for _, s := range strings.Split(*levels, ",") {
		n, err := strconv.Atoi(s)
		must(err)
		b.load(loaded, n, 3000000, r)
		loaded = n
		switch *engine {
		case "sqlite":
			_, err = db.Exec("ANALYZE")
		case "postgres":
			_, err = db.Exec("ANALYZE events_v2")
		case "mysql":
			b.run("ANALYZE TABLE events_v2")
		}
		must(err)
		b.emit(n, "table_and_indexes_bytes", "bytes", []float64{float64(b.size())}, nil)
		b.reads(n)
		rate, times := b.write(2048, 6000000+n, false)
		b.emit(n, "ingest_rows_per_sec", "rows/s", []float64{rate}, map[string]any{"batch_ms": times, "batch_size": 64, "row_count": 2048, "session_lookup_per_row": true, "includes": "client generation + session SELECT + row INSERT + commit; excludes HTTP and 4ms queue collection"})
		if *engine == "sqlite" {
			_, err = writer.Exec("PRAGMA synchronous=FULL")
			must(err)
			rate, times = b.write(2048, 7000000+n, true)
			b.emit(n, "ingest_full_sync_rows_per_sec", "rows/s", []float64{rate}, map[string]any{"batch_ms": times})
			_, err = writer.Exec("PRAGMA synchronous=NORMAL")
			must(err)
		}
		b.mixed(n)
		// Remove only synthetic writes made by this harness; next seed level remains exact.
		_, err = writer.Exec(b.q("DELETE FROM events_v2 WHERE timestamp>=?"), end)
		must(err)
	}
}
