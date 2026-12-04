//go:build duckdb_bench

package main

// This isolated experiment reimplements analytical ideas, not TinyTraffic code.
// It never changes the application's storage engine, visitor rules or reports.
import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	duckdb "github.com/duckdb/duckdb-go/v2"
	"github.com/plost-dev/plost/internal/reportquery"
)

func init() { annualStudyRunner = runAnnualStudy; annualReadProbeRunner = runAnnualReadProbe }

var annualEnd = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
var annualCountries = strings.Fields("AD AE AF AG AI AL AM AO AQ AR AS AT AU AW AX AZ BA BB BD BE BF BG BH BI BJ BL BM BN BO BQ BR BS BT BV BW BY BZ CA CC CD CF CG CH CI CK CL CM CN CO CR CU CV CW CX CY CZ DE DJ DK DM DO DZ EC EE EG EH ER ES ET FI FJ FK FM FO FR GA GB GD GE GF GG GH GI GL GM GN GP GQ GR GS GT GU GW GY HK HM HN HR HT HU ID IE IL IM IN IO IQ IR IS IT JE JM JO JP KE KG KH KI KM KN KP KR KW KY KZ LA LB LC LI LK LR LS LT LU LV LY MA MC MD ME MF MG MH MK ML MM MN MO MP MQ MR MS MT MU MV MW MX MY MZ NA NC NE NF NG NI NL NO NP NR NU NZ OM PA PE PF PG PH PK PL PM PN PR PS PT PW PY QA RE RO RS RU RW SA SB SC SD SE SG SH SI SJ SK SL SM SN SO SR SS ST SV SX SY SZ TC TD TF TG TH TJ TK TL TM TN TO TR TT TV TW TZ UA UG UM US UY UZ VA VC VE VG VI VN VU WF WS YE YT ZA ZM ZW")[:200]

// Session sizes 3,2,2,2,1,1 give exactly 2.2m pageviews / 1.2m visits.
// Every stored visitor belongs to one UTC month, including repeat visits.
func annualInput(n int, consume func([][]any)) string {
	visitors := n * 808 / 2200
	digest := sha256.New()
	batch := make([][]any, 0, 16384)
	pages := []int{3, 2, 2, 2, 1, 1}
	id := 0
	for v := 0; v < n/11*6; v++ {
		person := v % visitors
		month := time.Date(2026, time.Month(5+person%6), 1, 0, 0, 0, 0, time.UTC)
		span := month.AddDate(0, 1, 0).Unix() - month.Unix() - 1800
		at := month.Unix() + int64((uint64(v)*104729+20261111)%uint64(span))
		visitor := hash(person)
		session := hash(v)[:32]
		country := annualCountries[person%200]
		for page := 0; page < pages[v%6]; page++ {
			id++
			path := fmt.Sprintf("/page/%d", (person*31+page*97)%3000)
			source := []string{"", "google.com", "bing.com", "chatgpt.com", "x.com", "example.test"}[person%6]
			e := []any{int64(id), int64(1), at + int64(page*12), "pageview", "annual.example.test", path, source, "", visitor, session, visitor, country, fmt.Sprintf("region-%d", person%1000), fmt.Sprintf("city-%d", person%10000), "", []string{"Chrome", "Safari", "Firefox", "Edge"}[person%4], []string{"Windows", "macOS", "Android", "iOS"}[person%4], []string{"Desktop", "Mobile", "Tablet"}[person%3], []string{"zh-CN", "en-US", "ja-JP", "ru-RU"}[person%4], "1920x1080", "Synthetic " + path, "", "", "", "{}", "send", ""}
			encoded, err := json.Marshal(e)
			must(err)
			digest.Write(encoded)
			digest.Write([]byte{'\n'})
			batch = append(batch, e)
			if len(batch) == cap(batch) {
				consume(batch)
				batch = make([][]any, 0, 16384)
			}
		}
	}
	if len(batch) > 0 {
		consume(batch)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func annualReports(days int, optimized bool) []studyReport {
	start := annualEnd.AddDate(-1, 0, 0)
	if days != 365 {
		start = annualEnd.AddDate(0, 0, -days)
	}
	w := "site_id=? AND timestamp>=? AND timestamp<?"
	visitor := "COALESCE(NULLIF(session_visitor_id,''),user_id)"
	args := []any{1, start.Unix(), annualEnd.Unix()}
	summary := reportquery.SQLiteOverview(w, visitor, "session_id")
	if optimized {
		// Group independently by visitor and visit in one filtered scan; never
		// assume each session has exactly one visitor (imports can violate that).
		summary = "WITH g AS (SELECT " + visitor + " AS visitor,session_id,GROUPING(session_id) AS is_visitor,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM events_v2 WHERE " + w + " AND name='pageview' GROUP BY GROUPING SETS ((" + visitor + "),(session_id))) SELECT count(*) FILTER (WHERE is_visitor=1),count(*) FILTER (WHERE is_visitor=0),COALESCE(sum(pv) FILTER (WHERE is_visitor=0),0),COALESCE(100.0*count(*) FILTER (WHERE is_visitor=0 AND pv=1)/NULLIF(count(*) FILTER (WHERE is_visitor=0),0),0),COALESCE(avg(dur) FILTER (WHERE is_visitor=0),0) FROM g"
	}
	out := []studyReport{{"summary", []string{summary}, args}}
	// The calendar CASE matches Plost's monthly/daily boundaries, including
	// an empty first half-year. SQL is shared with the baseline for parity.
	bounds := "CASE"
	ba := []any{}
	monthly := days > 93
	bucketStart := start
	if monthly {
		bucketStart = time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	}
	for i, b := 0, bucketStart; b.Before(annualEnd); i++ {
		next := b.AddDate(0, 0, 1)
		if monthly {
			next = b.AddDate(0, 1, 0)
		}
		bounds += fmt.Sprintf(" WHEN timestamp<? THEN %d", i)
		ba = append(ba, next.Unix())
		b = next
	}
	bounds += " ELSE -1 END"
	trend := "WITH ev AS MATERIALIZED (SELECT " + bounds + " AS bucket," + visitor + " AS visitor,session_id AS visit,timestamp FROM events_v2 WHERE " + w + " AND name='pageview'), vi AS (SELECT min(bucket) AS bucket,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM ev GROUP BY visit), b AS (SELECT bucket,count(*) AS pv FROM ev GROUP BY bucket), va AS (SELECT bucket,count(*) AS n,100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*) AS bounce,avg(dur) AS dur FROM vi GROUP BY bucket), vu AS (SELECT bucket,count(DISTINCT visitor) AS n FROM ev GROUP BY bucket) SELECT b.bucket,COALESCE(vu.n,0),b.pv,COALESCE(va.n,0),COALESCE(va.bounce,0),COALESCE(va.dur,0) FROM b LEFT JOIN vu ON vu.bucket=b.bucket LEFT JOIN va ON va.bucket=b.bucket"
	out = append(out, studyReport{"trend", []string{trend}, append(ba, args...)})
	for _, dim := range []struct {
		name, col string
		limit     int
		pv        bool
	}{
		{"countries", "country_code", 300, false}, {"pages", "pathname", 50, true}, {"sources", "referrer_source", 50, false},
		{"browsers", "browser", 50, false}, {"os", "os", 50, false}, {"devices", "device", 50, false}, {"languages", "language", 50, false}, {"screens", "screen", 50, false},
		{"page_visitors", "pathname", 200, false},
	} {
		metric := "count(DISTINCT " + visitor + ")"
		if dim.pv {
			metric = "count(*)"
		}
		out = append(out, studyReport{dim.name, []string{fmt.Sprintf("SELECT %s,%s AS n FROM events_v2 WHERE %s AND name='pageview' GROUP BY %s ORDER BY n DESC,%s LIMIT %d", dim.col, metric, w, dim.col, dim.col, dim.limit)}, args})
	}
	for _, d := range []struct{ name, col string }{{"regions", "region"}, {"cities", "city"}} {
		projection := "country_code," + d.col
		group := "1,2"
		if d.name == "cities" {
			projection += ",max(city_zh)"
		}
		out = append(out, studyReport{d.name, []string{"SELECT " + projection + ",count(DISTINCT " + visitor + ") AS n FROM events_v2 WHERE " + w + " AND name='pageview' AND " + d.col + "<>'' AND country_code<>'' GROUP BY " + group + " ORDER BY n DESC,1,2 LIMIT 1000"}, args})
	}
	for _, order := range []struct{ name, sql, fn string }{{"entry_pages", "ASC", "arg_min"}, {"exit_pages", "DESC", "arg_max"}} {
		query := "SELECT pathname,count(DISTINCT visitor) AS n FROM (SELECT pathname," + visitor + " AS visitor,row_number() OVER (PARTITION BY session_id ORDER BY timestamp " + order.sql + ",id " + order.sql + ") AS rn FROM events_v2 WHERE " + w + " AND name='pageview') AS ordered_pages WHERE rn=1 GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200"
		if optimized {
			query = "SELECT pathname,count(DISTINCT visitor) AS n FROM (SELECT " + order.fn + "(pathname,struct_pack(ts := timestamp, id := id)) AS pathname," + order.fn + "(" + visitor + ",struct_pack(ts := timestamp, id := id)) AS visitor FROM events_v2 WHERE " + w + " AND name='pageview' GROUP BY session_id) AS first_pages GROUP BY pathname ORDER BY n DESC,pathname LIMIT 200"
		}
		out = append(out, studyReport{order.name, []string{query}, args})
	}
	return out
}

func annualSuite(db *sql.DB, reports []studyReport, refs map[string]string, concurrency int) (float64, map[string]float64, map[string]string) {
	begin := time.Now()
	var mu sync.Mutex
	var wg sync.WaitGroup
	timings := map[string]float64{}
	hashes := map[string]string{}
	sem := make(chan struct{}, concurrency)
	for _, r := range reports {
		wg.Add(1)
		go func(r studyReport) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			at := time.Now()
			rows := studyReportRows(db, r)
			ms := float64(time.Since(at).Microseconds()) / 1000
			canonical := studyCanonical(rows)
			sum := sha256.Sum256([]byte(canonical))
			h := hex.EncodeToString(sum[:])
			mu.Lock()
			defer mu.Unlock()
			if refs != nil && refs[r.name] != h {
				panic("annual report mismatch: " + r.name)
			}
			timings[r.name] = ms
			hashes[r.name] = h
		}(r)
	}
	wg.Wait()
	return float64(time.Since(begin).Microseconds()) / 1000, timings, hashes
}

func runAnnualStudy(dir string, n int) {
	if n < 2200 || n%2200 != 0 {
		panic("annual rows must be a positive multiple of 2200")
	}
	must(os.Mkdir(dir, 0700))
	f, e := os.OpenFile(filepath.Join(dir, "results.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()
	fixture := map[string]any{"fixture": "plost-annual-synthetic-v1", "pageviews": n, "visits": n / 11 * 6, "visitors": n * 808 / 2200, "countries": 200, "active_months": 6, "from": annualEnd.AddDate(-1, 0, 0), "to": annualEnd, "seed": 20261111, "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "cpus": runtime.NumCPU(), "scope": "15 SQL report families, not HTTP/browser or Umami; no application result cache"}
	writeJSON := func(name string, v any) {
		b, e := json.MarshalIndent(v, "", "  ")
		must(e)
		must(os.WriteFile(filepath.Join(dir, name), b, 0600))
	}
	writeJSON("fixture.json", fixture)
	sqlitePath := filepath.Join(dir, "specimen.sqlite")
	r, w := studyOpen(sqlitePath)
	b := Bench{engine: "sqlite", db: r, writer: w, ctx: context.Background()}
	b.schema()
	fmt.Println("annual: loading SQLite specimen", n)
	at := time.Now()
	inputHash := annualInput(n, func(rows [][]any) { sqliteInsertPreparedRows(w, rows, 256) })
	_, e = w.Exec("ANALYZE; PRAGMA wal_checkpoint(TRUNCATE)")
	must(e)
	fmt.Println("annual: SQLite load", time.Since(at))
	d := duckOpen(filepath.Join(dir, "analysis.duckdb"))
	defer d.Close()
	// Analytical replica: append-only raw events, no point-lookup indexes.
	duckExec(d, "SET memory_limit='1GiB'")
	fields := []string{"id BIGINT", "site_id BIGINT", "timestamp BIGINT"}
	for _, c := range strings.Split(cols, ",")[2:] {
		fields = append(fields, c+" VARCHAR")
	}
	fields = append(fields, "source_id VARCHAR")
	duckExec(d, "CREATE TABLE events_v2("+strings.Join(fields, ",")+")")
	fmt.Println("annual: loading DuckDB analytical replica")
	dh := annualInput(n, func(rows [][]any) { duckAppend(d, duckValues(rows), 16384) })
	if dh != inputHash {
		panic("input hash mismatch")
	}
	duckExec(d, "CHECKPOINT; ANALYZE")
	fixture["input_sha256"] = inputHash
	var version string
	must(r.QueryRow("SELECT sqlite_version()").Scan(&version))
	fixture["sqlite_version"] = version
	must(d.QueryRow("SELECT version()").Scan(&version))
	fixture["duckdb_version"] = version
	for _, db := range []*sql.DB{r, d} {
		var pv, uv, visits, countries int
		must(db.QueryRow("SELECT count(*),count(DISTINCT session_visitor_id),count(DISTINCT session_id),count(DISTINCT country_code) FROM events_v2").Scan(&pv, &uv, &visits, &countries))
		if pv != n || uv != n*808/2200 || visits != n/11*6 || countries != 200 {
			panic("fixture cardinality mismatch")
		}
	}
	fixture["validated"] = true
	writeJSON("fixture.json", fixture)
	allRefs := map[int]map[string]string{}
	for _, days := range []int{365, 30} {
		reports := annualReports(days, false)
		fmt.Println("annual: baseline first calculation", days)
		ms, times, refs := annualSuite(r, reports, nil, 6)
		allRefs[days] = refs
		studyEmit(f, n, "sqlite_current", fmt.Sprintf("dashboard_%dd_first", days), "ms", []float64{ms}, map[string]any{"per_query_ms": times, "result_hashes": refs, "application_cache": false, "os_cache": "not flushed"})
		writeJSON(fmt.Sprintf("queries-%dd-baseline.json", days), reportsForJSON(reports))
		// Balanced per-round order avoids always giving the last variant warm files.
		variants := []struct {
			name      string
			db        *sql.DB
			optimized bool
			threads   int
		}{{"sqlite_current", r, false, 0}, {"duckdb_same_sql", d, false, 6}, {"duckdb_reworked", d, true, 6}}
		samples := map[string][]float64{}
		for round := 0; round < 3; round++ {
			for j := range variants {
				v := variants[(j+round)%len(variants)]
				if v.threads > 0 {
					duckExec(v.db, fmt.Sprintf("SET threads=%d", v.threads))
				}
				wall, qt, _ := annualSuite(v.db, annualReports(days, v.optimized), refs, 6)
				samples[v.name] = append(samples[v.name], wall)
				studyEmit(f, n, v.name, fmt.Sprintf("dashboard_%dd_round_%d", days, round+1), "ms", []float64{wall}, map[string]any{"per_query_ms": qt, "exact_parity": true, "concurrent_queries": 6, "duckdb_threads_per_query": v.threads})
			}
		}
		for _, v := range variants {
			studyEmit(f, n, v.name, fmt.Sprintf("dashboard_%dd", days), "ms", samples[v.name], map[string]any{"exact_parity": true, "rounds": 3, "sql_families": len(reports)})
		}
		writeJSON(fmt.Sprintf("queries-%dd-reworked.json", days), reportsForJSON(annualReports(days, true)))

	}
	annualSnapshots(r, dir, n, f, allRefs)
	must(r.Close())
	must(w.Close())
	fmt.Println("annual study complete; synthetic specimen retained:", sqlitePath)
}
func reportsForJSON(rs []studyReport) []map[string]any {
	out := []map[string]any{}
	for _, r := range rs {
		out = append(out, map[string]any{"name": r.name, "sql": r.sql, "args": r.args})
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]["name"]) < fmt.Sprint(out[j]["name"]) })
	return out
}

// Persist complete exact report rows, not summed daily UV or approximate sets.
// This is an experiment for immutable fixtures: a production version also needs
// maintained revisions for imports, deletes, restores and late-arriving events.
func annualSnapshots(source *sql.DB, dir string, n int, out *os.File, refs map[int]map[string]string) {
	path := filepath.Join(dir, "exact-report-snapshots.sqlite")
	db, e := sql.Open("sqlite", path)
	must(e)
	_, e = db.Exec("CREATE TABLE report_snapshots(key TEXT PRIMARY KEY,payload BLOB NOT NULL)")
	must(e)
	key := func(days int, revision int) string {
		return fmt.Sprintf("v1|site=1|zone=UTC|filter=none|days=%d|to=%d|revision=%d", days, annualEnd.Unix(), revision)
	}
	for _, days := range []int{365, 30} {
		started := time.Now()
		payload := map[string][][]string{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 6)
		for _, report := range annualReports(days, false) {
			wg.Add(1)
			go func(r studyReport) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				rows := studyReportRows(source, r)
				sum := sha256.Sum256([]byte(studyCanonical(rows)))
				if hex.EncodeToString(sum[:]) != refs[days][r.name] {
					panic("snapshot parity failure")
				}
				mu.Lock()
				payload[r.name] = rows
				mu.Unlock()
			}(report)
		}
		wg.Wait()
		encoded, e := json.Marshal(payload)
		must(e)
		_, e = db.Exec("INSERT INTO report_snapshots VALUES(?,?)", key(days, n), encoded)
		must(e)
		studyEmit(out, n, "sqlite_persistent_exact_snapshot", fmt.Sprintf("build_%dd", days), "ms", []float64{float64(time.Since(started).Microseconds()) / 1000}, map[string]any{"payload_bytes": len(encoded), "exact_parity": true, "includes_queries_serialization_and_persistence": true})
	}
	must(db.Close())
	db, e = sql.Open("sqlite", path)
	must(e)
	defer db.Close()
	samples := map[int][]float64{}
	for _, days := range []int{365, 30, 365, 30, 365} {
		started := time.Now()
		var encoded []byte
		must(db.QueryRow("SELECT payload FROM report_snapshots WHERE key=?", key(days, n)).Scan(&encoded))
		payload := map[string][][]string{}
		must(json.Unmarshal(encoded, &payload))
		ms := float64(time.Since(started).Nanoseconds()) / 1e6
		if len(payload) != len(refs[days]) {
			panic("missing snapshot reports")
		}
		for name, rows := range payload {
			sum := sha256.Sum256([]byte(studyCanonical(rows)))
			if hex.EncodeToString(sum[:]) != refs[days][name] {
				panic("stored snapshot parity failure")
			}
		}
		samples[days] = append(samples[days], ms)
	}
	for days, s := range samples {
		studyEmit(out, n, "sqlite_persistent_exact_snapshot", fmt.Sprintf("switch_back_%dd", days), "ms", s, map[string]any{"exact_parity": true, "reopened_database": true, "includes_decode": true, "network_and_browser": false})
	}
	var ignored []byte
	if err := db.QueryRow("SELECT payload FROM report_snapshots WHERE key=?", key(365, n+1)).Scan(&ignored); err != sql.ErrNoRows {
		panic("changed data revision must miss cache")
	}
	fmt.Println("annual: persistent snapshot parity and revision-miss checks passed")
}

// A broad range can make SQLite's timestamp index read almost every wide row
// in random order. This probe tests a sequential scan without changing indexes,
// and checks a selective country filter too so a narrow-range regression is visible.
func annualSequential(rs []studyReport) []studyReport {
	out := make([]studyReport, len(rs))
	copy(out, rs)
	for i, r := range out {
		out[i].sql = make([]string, len(r.sql))
		for j, q := range r.sql {
			out[i].sql[j] = strings.ReplaceAll(q, "FROM events_v2 WHERE", "FROM events_v2 NOT INDEXED WHERE")
		}
	}
	return out
}
func runAnnualReadProbe(dir string) {
	dir = filepath.Clean(dir)
	if !strings.HasPrefix(dir, "/tmp/plost-annual-") {
		panic("only synthetic task directories")
	}
	data, e := os.ReadFile(filepath.Join(dir, "fixture.json"))
	must(e)
	var manifest struct {
		Fixture   string `json:"fixture"`
		Validated bool   `json:"validated"`
		Rows      int    `json:"pageviews"`
	}
	must(json.Unmarshal(data, &manifest))
	if manifest.Fixture != "plost-annual-synthetic-v1" || !manifest.Validated {
		panic("unvalidated fixture")
	}
	db, e := sql.Open("sqlite", "file:"+filepath.Join(dir, "specimen.sqlite")+"?mode=ro&_pragma=cache_size(-4096)&_pragma=temp_store(FILE)")
	must(e)
	defer db.Close()
	db.SetMaxOpenConns(6)
	var id int
	must(db.QueryRow("PRAGMA application_id").Scan(&id))
	if id != fixtureAppID {
		panic("invalid fixture application id")
	}
	f, e := os.OpenFile(filepath.Join(dir, "read-probe.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(e)
	defer f.Close()

	connector, e := duckdb.NewConnector(filepath.Join(dir, "analysis.duckdb")+"?access_mode=read_only&threads=1&memory_limit=1GiB", nil)
	must(e)
	analytical := sql.OpenDB(connector)
	defer analytical.Close()
	analytical.SetMaxOpenConns(6)
	for _, days := range []int{365, 30} {
		rs := annualReports(days, false)
		_, _, refs := annualSuite(db, rs, nil, 6)
		all := map[string][]float64{}
		for round := 0; round < 3; round++ {
			names := []string{"sqlite_current", "sqlite_sequential_scan"}
			if round%2 == 1 {
				names[0], names[1] = names[1], names[0]
			}
			for _, name := range names {
				queries := rs
				if name == "sqlite_sequential_scan" {
					queries = annualSequential(rs)
				}
				ms, qt, _ := annualSuite(db, queries, refs, 6)
				all[name] = append(all[name], ms)
				studyEmit(f, manifest.Rows, name, fmt.Sprintf("dashboard_%dd_round_%d", days, round+1), "ms", []float64{ms}, map[string]any{"per_query_ms": qt, "exact_parity": true})
			}
		}
		for name, s := range all {
			studyEmit(f, manifest.Rows, name, fmt.Sprintf("dashboard_%dd", days), "ms", s, map[string]any{"exact_parity": true, "rounds": 3})
		}

		oneThread := []float64{}
		for i := 0; i < 3; i++ {
			ms, qt, _ := annualSuite(analytical, rs, refs, 6)
			oneThread = append(oneThread, ms)
			studyEmit(f, manifest.Rows, "duckdb_same_sql_1thread", fmt.Sprintf("dashboard_%dd_round_%d", days, i+1), "ms", []float64{ms}, map[string]any{"per_query_ms": qt, "exact_parity": true, "threads_per_query": 1, "max_concurrent_queries": 6})
		}
		studyEmit(f, manifest.Rows, "duckdb_same_sql_1thread", fmt.Sprintf("dashboard_%dd", days), "ms", oneThread, map[string]any{"exact_parity": true, "threads_per_query": 1, "max_concurrent_queries": 6})
		// A single-dimension selective query illustrates why a blanket NOT INDEXED
		// policy is unsuitable. Both paths retain exactly the same country filter.
		narrow := rs[0]
		narrow.name = "summary_country_AD"
		narrow.sql = []string{strings.ReplaceAll(narrow.sql[0], "AND name='pageview'", "AND name='pageview' AND country_code='AD'")}
		_, _, ref := annualSuite(db, []studyReport{narrow}, nil, 1)
		for _, v := range []struct {
			name    string
			reports []studyReport
		}{{"sqlite_current", []studyReport{narrow}}, {"sqlite_sequential_scan", annualSequential([]studyReport{narrow})}} {
			s := []float64{}
			for i := 0; i < 3; i++ {
				ms, _, _ := annualSuite(db, v.reports, ref, 1)
				s = append(s, ms)
			}
			studyEmit(f, manifest.Rows, v.name, fmt.Sprintf("summary_country_AD_%dd", days), "ms", s, map[string]any{"exact_parity": true, "filters": "country=AD"})
		}
	}
}
