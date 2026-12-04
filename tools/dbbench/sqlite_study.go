package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/reportquery"
)

type studyRecord struct {
	Rows    int       `json:"initial_rows"`
	Profile string    `json:"profile"`
	Metric  string    `json:"metric"`
	Unit    string    `json:"unit"`
	Samples []float64 `json:"samples"`
	Median  float64   `json:"median"`
	Details any       `json:"details,omitempty"`
}

func studyMedian(samples []float64) float64 {
	if len(samples) == 0 {
		panic("median requires at least one sample")
	}
	values := append([]float64(nil), samples...)
	sort.Float64s(values)
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return (values[middle-1] + values[middle]) / 2
	}
	return values[middle]
}
func studyEmit(f *os.File, n int, profile, key, unit string, samples []float64, details any) {
	d := studyRecord{n, profile, key, unit, samples, studyMedian(samples), details}
	must(json.NewEncoder(f).Encode(d))
	must(f.Sync())
	fmt.Printf("%s n=%d %s %.2f %s\n", profile, n, key, d.Median, unit)
}
func studyOpen(path string) (*sql.DB, *sql.DB) {
	dsn := "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-4096)&_pragma=temp_store(FILE)"
	r, err := sql.Open("sqlite", dsn)
	must(err)
	r.SetMaxOpenConns(6)
	w, err := sql.Open("sqlite", dsn)
	must(err)
	w.SetMaxOpenConns(1)
	must(w.Ping())
	return r, w
}
func studyCopy(src, dst string) {
	in, err := os.Open(src)
	must(err)
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	_, err = io.Copy(out, in)
	must(err)
	must(out.Close())
}

// Canonicalized rows let us assert every measured report agrees across variants,
// including ranking and trend values, independently of output row order.
func studyQuery(db *sql.DB, q string, args []any) [][]string {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, q, args...)
	must(err)
	defer rows.Close()
	cols, err := rows.Columns()
	must(err)
	result := [][]string{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(vals))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		must(rows.Scan(ptr...))
		row := make([]string, len(vals))
		for i, v := range vals {
			if v == nil {
				row[i] = "<NULL>"
				continue
			}
			s := fmt.Sprint(v)
			if raw, ok := v.([]byte); ok {
				s = string(raw)
			}
			if f, e := strconv.ParseFloat(s, 64); e == nil {
				s = strconv.FormatFloat(f, 'f', 6, 64)
			}
			row[i] = s
		}
		result = append(result, row)
	}
	must(rows.Err())
	return result
}
func studyCanonical(rows [][]string) string {
	v := make([]string, len(rows))
	for i, r := range rows {
		b, err := json.Marshal(r)
		must(err)
		v[i] = string(b)
	}
	sort.Strings(v)
	return strings.Join(v, "\n")
}

type studyReport struct {
	name string
	sql  []string
	args []any
}

func studyReports(optimized bool) []studyReport {
	visitor := "COALESCE(NULLIF(session_visitor_id,''),user_id)"
	where := "site_id=? AND timestamp>=? AND timestamp<?"
	out := []studyReport{}
	for _, days := range []int{1, 30} {
		queries := []string{"SELECT count(DISTINCT " + visitor + "),count(DISTINCT session_id),count(*) FROM events_v2 WHERE " + where + " AND name='pageview'", "SELECT COALESCE(100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*),0),COALESCE(avg(dur),0) FROM (SELECT count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM events_v2 WHERE " + where + " AND name='pageview' GROUP BY session_id) AS visits"}
		if optimized {
			queries = []string{reportquery.SQLiteOverview(where, visitor, "session_id")}
		}
		out = append(out, studyReport{fmt.Sprintf("summary_%dd", days), queries, []any{1, end - int64(days)*86400, end}})
	}
	out = append(out, studyReport{"page_visitors_30d", []string{"SELECT pathname,count(DISTINCT " + visitor + ") AS n FROM events_v2 WHERE " + where + " AND name='pageview' GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200"}, []any{1, end - 30*86400, end}}, studyReport{"entry_pages_30d", []string{"SELECT pathname,count(DISTINCT visitor) AS n FROM (SELECT pathname," + visitor + " AS visitor,row_number() OVER (PARTITION BY session_id ORDER BY timestamp ASC,id ASC) AS rn FROM events_v2 WHERE " + where + " AND name='pageview') AS ordered_pages WHERE rn=1 GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200"}, []any{1, end - 30*86400, end}})
	bounds := "CASE"
	args := []any{}
	for i := 1; i <= 30; i++ {
		bounds += " WHEN timestamp<? THEN " + strconv.Itoa(i-1)
		args = append(args, end-30*86400+int64(i)*86400)
	}
	bounds += " ELSE -1 END"
	query := "WITH ev AS (SELECT " + bounds + " AS bucket," + visitor + " AS visitor,session_id AS visit,timestamp FROM events_v2 WHERE " + where + " AND name='pageview'), vi AS (SELECT min(bucket) AS bucket,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM ev GROUP BY visit), b AS (SELECT bucket,count(*) AS pv FROM ev GROUP BY bucket), va AS (SELECT bucket,count(*) AS n,100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*) AS bounce,avg(dur) AS dur FROM vi GROUP BY bucket), vu AS (SELECT bucket,count(DISTINCT visitor) AS n FROM ev GROUP BY bucket) SELECT b.bucket,COALESCE(vu.n,0),b.pv,COALESCE(va.n,0),COALESCE(va.bounce,0),COALESCE(va.dur,0) FROM b LEFT JOIN vu ON vu.bucket=b.bucket LEFT JOIN va ON va.bucket=b.bucket"
	if optimized {
		query = reportquery.MaterializeEvents(query)
	}
	args = append(args, 1, end-30*86400, end)
	out = append(out, studyReport{"trend_30d", []string{query}, args})
	return out
}
func studyReportRows(db *sql.DB, r studyReport) [][]string {
	result := [][]string{}
	for _, q := range r.sql {
		v := studyQuery(db, q, r.args)
		if strings.HasPrefix(r.name, "summary_") && len(v) == 1 {
			if len(result) == 0 {
				result = v
			} else {
				result[0] = append(result[0], v[0]...)
			}
		} else {
			result = append(result, v...)
		}
	}
	return result
}
func studyPlan(db *sql.DB, r studyReport) any {
	plans := []any{}
	for _, q := range r.sql {
		plans = append(plans, map[string]any{"sql": q, "args": r.args, "plan": studyQuery(db, "EXPLAIN QUERY PLAN "+q, r.args)})
	}
	return plans
}
func studyBulk(b *Bench, count, seed int) (float64, float64) {
	r := rand.New(rand.NewSource(int64(seed)))
	var total time.Duration
	wall := time.Now()
	for lo := 0; lo < count; lo += 256 {
		hi := min(lo+256, count)
		a := []any{}
		groups := []string{}
		for i := lo; i < hi; i++ {
			a = append(a, event(seed+i, 3000000, r)...)
			groups = append(groups, "("+strings.TrimSuffix(strings.Repeat("?,", 25), ",")+")")
		}
		t := time.Now()
		_, err := b.writer.Exec("INSERT INTO events_v2("+cols+") VALUES "+strings.Join(groups, ","), a...)
		must(err)
		total += time.Since(t)
	}
	return float64(count) / total.Seconds(), time.Since(wall).Seconds()
}
func studyWal(path string) (int64, int64) {
	var main, wal int64
	if s, e := os.Stat(path); e == nil {
		main = s.Size()
	}
	if s, e := os.Stat(path + "-wal"); e == nil {
		wal = s.Size()
	}
	return main, wal
}
func runSQLiteStudy(dir, out, levels string) {
	// A study cannot take a DSN and cannot reuse any directory. Every fixture below
	// is generated by this invocation; neither app instances nor old DBs are opened.
	must(os.Mkdir(dir, 0700))
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	defer f.Close()
	profiles := []struct {
		name, index string
		optimized   bool
	}{
		{"baseline", "", false}, {"sql_only", "", true},
		{"sql_narrow", "CREATE INDEX bench_pageview_narrow ON events_v2(site_id,timestamp,session_id,COALESCE(NULLIF(session_visitor_id,''),user_id)) WHERE name='pageview'", true},
		{"sql_wide", "CREATE INDEX bench_pageview_wide ON events_v2(site_id,timestamp,session_visitor_id,user_id,session_id,pathname) WHERE name='pageview'", true},
	}
	for _, level := range strings.Split(levels, ",") {
		n, err := strconv.Atoi(level)
		must(err)
		if n < 1000 {
			panic("study requires at least 1000 synthetic rows")
		}
		base := filepath.Join(dir, fmt.Sprintf("base-%d.db", n))
		db, w := studyOpen(base)
		seedLog, err := os.Create(filepath.Join(dir, fmt.Sprintf("seed-%d.jsonl", n)))
		must(err)
		b := Bench{"sqlite", db, w, seedLog, context.Background()}
		b.schema()
		b.load(0, n, 3000000, rand.New(rand.NewSource(20261110)))
		_, err = w.Exec("ANALYZE; PRAGMA wal_checkpoint(TRUNCATE)")
		must(err)
		var version string
		must(db.QueryRow("SELECT sqlite_version()").Scan(&version))
		studyEmit(f, n, "fixture", "sqlite_version", "info", []float64{0}, version)
		must(db.Close())
		must(w.Close())
		must(seedLog.Close())
		expected := map[string]string{}
		// Rotate variant order with scale so a single fixed order does not favor every size.
		order := []int{0, 1, 2, 3}
		if n == 1000000 {
			order = []int{0, 3, 1, 2}
		}
		if n >= 3000000 {
			order = []int{0, 2, 3, 1}
		}
		for _, pi := range order {
			p := profiles[pi]
			path := filepath.Join(dir, fmt.Sprintf("%s-%d.db", p.name, n))
			studyCopy(base, path)
			db, w = studyOpen(path)
			b = Bench{"sqlite", db, w, seedLog, context.Background()}
			must(b.requireFixture())
			indexSeconds := 0.0
			if p.index != "" {
				t := time.Now()
				_, err = w.Exec(p.index)
				must(err)
				indexSeconds = time.Since(t).Seconds()
			}
			_, err = w.Exec("ANALYZE; PRAGMA wal_checkpoint(TRUNCATE)")
			must(err)
			before := b.size()
			disk, wal := studyWal(path)
			studyEmit(f, n, p.name, "storage_before", "bytes", []float64{float64(before)}, map[string]any{"main_bytes": disk, "wal_bytes": wal, "index_sql": p.index, "index_build_seconds": indexSeconds})
			for _, r := range studyReports(p.optimized) {
				rows := studyReportRows(db, r)
				canonical := studyCanonical(rows)
				if pi == 0 {
					expected[r.name] = canonical
				} else if expected[r.name] != canonical {
					panic("report mismatch: " + p.name + " " + r.name)
				}
				sum := sha256.Sum256([]byte(canonical))
				samples := []float64{}
				for j := 0; j < 5; j++ {
					t := time.Now()
					studyReportRows(db, r)
					samples = append(samples, float64(time.Since(t).Microseconds())/1000)
				}
				studyEmit(f, n, p.name, r.name, "ms", samples, map[string]any{"warmup": 1, "result_sha256": hex.EncodeToString(sum[:]), "row_count": len(rows), "query_count": len(r.sql), "explain": studyPlan(db, r)})
			}
			_, err = w.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
			must(err)
			count := max(2048, min(16384, (n/32/64)*64))
			rates := []float64{}
			batchTimes := []float64{}
			for rep := 0; rep < 5; rep++ {
				rate, times := b.write(count, 6000000+n+rep*100000, false)
				rates = append(rates, rate)
				batchTimes = append(batchTimes, times...)
			}
			studyEmit(f, n, p.name, "ingest", "rows/s", rates, map[string]any{"repetitions": 5, "events_per_repetition": count, "batch_size": 64, "batch_ms": batchTimes, "includes": "fixture generation + session SELECT per row + INSERT per row + commit; excludes HTTP/GeoIP/4ms queue wait"})
			// Equal finite read/write bursts; not a steady-state saturation benchmark.
			report := studyReports(p.optimized)[0]
			var wg sync.WaitGroup
			lat := make([][]float64, 6)
			for worker := 0; worker < 6; worker++ {
				wg.Add(1)
				go func(k int) {
					defer wg.Done()
					for i := 0; i < 5; i++ {
						t := time.Now()
						studyReportRows(db, report)
						lat[k] = append(lat[k], float64(time.Since(t).Microseconds())/1000)
					}
				}(worker)
			}
			rate, times := b.write(count, 12000000+n, false)
			wg.Wait()
			all := []float64{}
			for _, v := range lat {
				all = append(all, v...)
			}
			studyEmit(f, n, p.name, "mixed_read", "ms", all, map[string]any{"readers": 6, "queries_per_reader": 5, "summary_fields": 5, "finite_burst": true})
			studyEmit(f, n, p.name, "mixed_ingest", "rows/s", []float64{rate}, map[string]any{"events": count, "batch_ms": times})
			bulk := []float64{}
			for rep := 0; rep < 3; rep++ {
				rate, _ := studyBulk(&b, count, 20000000+n+rep*100000)
				bulk = append(bulk, rate)
			}
			studyEmit(f, n, p.name, "bulk_ingest", "rows/s", bulk, map[string]any{"events_per_repetition": count, "batch_size": 256, "includes": "SQL execution only; event generation excluded"})
			mainBefore, walBefore := studyWal(path)
			_, err = w.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
			must(err)
			var rowsAfter int
			must(db.QueryRow("SELECT count(*) FROM events_v2").Scan(&rowsAfter))
			studyEmit(f, n, p.name, "storage_after", "bytes", []float64{float64(b.size())}, map[string]any{"rows_after_probes": rowsAfter, "main_before_checkpoint": mainBefore, "wal_before_checkpoint": walBefore})
			must(db.Close())
			must(w.Close())
		}
	}
}
