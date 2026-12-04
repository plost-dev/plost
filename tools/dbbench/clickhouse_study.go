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
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type chStudyClient struct {
	endpoint, database string
	client             *http.Client
	lastStats          any
}

func (c *chStudyClient) request(query string, body io.Reader, threads int, rows bool) []byte {
	u, err := url.Parse(c.endpoint)
	must(err)
	p := u.Query()
	p.Set("query", query)
	if c.database != "" {
		p.Set("database", c.database)
	}
	p.Set("max_threads", strconv.Itoa(threads))
	p.Set("max_insert_threads", "1")
	p.Set("max_memory_usage", "4294967296")
	p.Set("use_query_cache", "0")
	p.Set("use_uncompressed_cache", "0")
	p.Set("count_distinct_implementation", "uniqExact")
	p.Set("join_use_nulls", "1")
	p.Set("log_queries", "0")
	p.Set("output_format_json_quote_64bit_integers", "0")
	if rows {
		p.Set("query", query+" FORMAT JSONCompact")
	}
	u.RawQuery = p.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), body)
	must(err)
	response, err := c.client.Do(req)
	must(err)
	defer response.Body.Close()
	b, err := io.ReadAll(response.Body)
	must(err)
	if response.StatusCode != 200 {
		panic(fmt.Sprintf("isolated ClickHouse query failed (%d): %.2000s", response.StatusCode, b))
	}
	return b
}
func (c *chStudyClient) exec(query string) { c.request(query, nil, 1, false) }
func (c *chStudyClient) query(q string, threads int) [][]string {
	raw := c.request(q, nil, threads, true)
	var data struct {
		Data       [][]any `json:"data"`
		Statistics any     `json:"statistics"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	must(decoder.Decode(&data))
	c.lastStats = data.Statistics
	rows := make([][]string, len(data.Data))
	for i, row := range data.Data {
		rows[i] = make([]string, len(row))
		for j, v := range row {
			if v == nil {
				rows[i][j] = "<NULL>"
				continue
			}
			s := fmt.Sprint(v)
			if f, e := strconv.ParseFloat(s, 64); e == nil {
				s = strconv.FormatFloat(f, 'f', 6, 64)
			}
			rows[i][j] = s
		}
	}
	return rows
}
func chBind(query string, args []any) string {
	for _, arg := range args {
		var s string
		switch v := arg.(type) {
		case int:
			s = strconv.Itoa(v)
		case int64:
			s = strconv.FormatInt(v, 10)
		default:
			panic("ClickHouse study accepts only generated integer query parameters")
		}
		query = strings.Replace(query, "?", s, 1)
	}
	if strings.Contains(query, "?") {
		panic("unbound study query")
	}
	return query
}
func chReport(r studyReport, table string) studyReport {
	v := "COALESCE(NULLIF(session_visitor_id,''),user_id)"
	w := "site_id=? AND timestamp>=? AND timestamp<? AND name='pageview'"
	if strings.HasPrefix(r.name, "summary_") {
		q := "SELECT u.visitors,s.visits,s.pageviews,s.bounce,s.duration FROM (SELECT uniqExact(" + v + ") AS visitors FROM " + table + " WHERE " + w + ") AS u CROSS JOIN (SELECT count() AS visits,sum(pv) AS pageviews,if(count()=0,0.,100.*countIf(pv=1)/count()) AS bounce,if(count()=0,0.,avg(dur)) AS duration FROM (SELECT count() AS pv,max(timestamp)-min(timestamp) AS dur FROM " + table + " WHERE " + w + " GROUP BY session_id)) AS s"
		args := append(append([]any{}, r.args...), r.args...)
		r.sql = []string{chBind(q, args)}
		r.args = nil
		return r
	}
	for i, q := range r.sql {
		q = strings.ReplaceAll(q, "events_v2", table)
		q = strings.ReplaceAll(q, "count(DISTINCT "+v+")", "uniqExact("+v+")")
		q = strings.ReplaceAll(q, "count(DISTINCT visitor)", "uniqExact(visitor)")
		r.sql[i] = chBind(q, r.args)
	}
	r.args = nil
	return r
}
func chSchema(table string) string {
	fields := []string{"id UInt64", "site_id UInt64", "timestamp Int64"}
	low := map[string]bool{"name": true, "referrer_source": true, "country_code": true, "browser": true, "os": true, "device": true, "language": true, "screen": true, "utm_source": true, "utm_medium": true, "utm_campaign": true, "via": true}
	for _, col := range strings.Split(cols, ",")[2:] {
		kind := "String"
		if low[col] {
			kind = "LowCardinality(String)"
		}
		fields = append(fields, col+" "+kind)
	}
	fields = append(fields, "source_id String")
	return "CREATE TABLE " + table + " (" + strings.Join(fields, ",") + ") ENGINE=MergeTree PARTITION BY toYYYYMM(toDateTime(timestamp,'UTC')) ORDER BY (site_id,timestamp,id) SETTINGS index_granularity=8192"
}

const chAllCols = "id," + cols + ",source_id"

func chEncoded(rows [][]any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	for _, r := range rows {
		must(e.Encode(r))
	}
	return b.Bytes()
}
func chInsert(c *chStudyClient, table string, payload []byte) {
	c.request("INSERT INTO "+table+" ("+chAllCols+") FORMAT JSONCompactEachRow", bytes.NewReader(payload), 6, false)
}
func chQuiet(c *chStudyClient, table string) (float64, [][]string) {
	start := time.Now()
	quiet := 0
	for time.Since(start) < 90*time.Second {
		active := c.query("SELECT count() FROM system.merges WHERE database=currentDatabase() AND table='"+table+"'", 1)
		if active[0][0] == "0.000000" {
			quiet++
		} else {
			quiet = 0
		}
		if quiet >= 3 {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	return time.Since(start).Seconds(), c.query("SELECT count(),sum(rows),sum(bytes_on_disk) FROM system.parts WHERE database=currentDatabase() AND table='"+table+"' AND active", 1)
}
func chSpace(c *chStudyClient, table string) (float64, any) {
	rows := c.query("SELECT sumIf(bytes_on_disk,active),sum(bytes_on_disk),countIf(active),count() FROM system.parts WHERE database=currentDatabase() AND table='"+table+"'", 1)
	value, err := strconv.ParseFloat(rows[0][0], 64)
	must(err)
	return value, map[string]any{"active_bytes": rows[0][0], "all_parts_bytes": rows[0][1], "active_parts": rows[0][2], "all_parts": rows[0][3], "note": "active compressed MergeTree parts include data and indexes; obsolete parts awaiting cleanup can occupy additional disk; server/log overhead excluded"}
}
func chStudySeed(dir string, n int, f *os.File) (string, string, string) {
	path := filepath.Join(dir, fmt.Sprintf("sqlite-%d.db", n))
	db, w := studyOpen(path)
	defer db.Close()
	defer w.Close()
	b := Bench{"sqlite", db, w, f, context.Background()}
	b.schema()
	input := filepath.Join(dir, fmt.Sprintf("events-%d.jsonl", n))
	file, err := os.OpenFile(input, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	h := sha256.New()
	encoder := json.NewEncoder(io.MultiWriter(file, h))
	rng := rand.New(rand.NewSource(20261110))
	for start := 0; start < n; start += 256 {
		stop := min(start+256, n)
		args := []any{}
		groups := []string{}
		for i := start; i < stop; i++ {
			row := append([]any{i + 1}, event(i, 3000000, rng)...)
			row = append(row, "")
			must(encoder.Encode(row))
			args = append(args, row...)
			groups = append(groups, "("+strings.TrimSuffix(strings.Repeat("?,", 27), ",")+")")
		}
		_, err = w.Exec("INSERT INTO events_v2("+chAllCols+") VALUES "+strings.Join(groups, ","), args...)
		must(err)
	}
	must(file.Close())
	_, err = w.Exec("ANALYZE; PRAGMA wal_checkpoint(TRUNCATE)")
	must(err)
	return path, input, hex.EncodeToString(h.Sum(nil))
}
func chLoad(c *chStudyClient, table, file string) {
	f, err := os.Open(file)
	must(err)
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var b bytes.Buffer
	count := 0
	for scanner.Scan() {
		b.Write(scanner.Bytes())
		b.WriteByte('\n')
		count++
		if count == 16384 {
			chInsert(c, table, b.Bytes())
			b.Reset()
			count = 0
		}
	}
	must(scanner.Err())
	if count > 0 {
		chInsert(c, table, b.Bytes())
	}
}
func chProbeRows(n, count, rep int, mode string) [][]any {
	seed := 40000000 + n + rep*100000
	random := rand.New(rand.NewSource(int64(seed)))
	rows := make([][]any, count)
	for i := 0; i < count; i++ {
		e := event(seed+i, 3000000, random)
		if mode == "append" {
			e[1] = end + int64(rep)*100000 + int64(i)
		}
		row := append([]any{n + 1 + rep*count + i}, e...)
		rows[i] = append(row, "")
	}
	return rows
}
func sqliteInsertPreparedRows(w *sql.DB, rows [][]any, batch int) {
	for lo := 0; lo < len(rows); lo += batch {
		hi := min(lo+batch, len(rows))
		tx, err := w.Begin()
		must(err)
		for start := lo; start < hi; start += 512 {
			stop := min(start+512, hi)
			groups := []string{}
			args := []any{}
			for _, r := range rows[start:stop] {
				args = append(args, r...)
				groups = append(groups, "("+strings.TrimSuffix(strings.Repeat("?,", 27), ",")+")")
			}
			_, err = tx.Exec("INSERT INTO events_v2("+chAllCols+") VALUES "+strings.Join(groups, ","), args...)
			must(err)
		}
		must(tx.Commit())
	}
}
func runClickhouseStudy(dir, out, endpoint, levels string) {
	u, err := url.Parse(endpoint)
	must(err)
	if u.Scheme != "http" || u.Host != "127.0.0.1:58123" {
		panic("ClickHouse study only allows its private loopback test endpoint")
	}
	must(os.Mkdir(dir, 0700))
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	must(err)
	defer f.Close()
	c := &chStudyClient{endpoint: endpoint, client: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 8}, Timeout: 180 * time.Second}}
	setting := c.query("SELECT value FROM system.server_settings WHERE name='path'", 1)
	expected := filepath.Clean(filepath.Join(filepath.Dir(dir), "serverdata"))
	if len(setting) != 1 || filepath.Clean(strings.Split(setting[0][0], "\n")[0]) != expected {
		panic("refusing a ClickHouse server outside this task's new data path")
	}
	dbName := "plost_bench_" + strconv.FormatInt(time.Now().UnixNano(), 16)
	c.exec("CREATE DATABASE " + dbName)
	c.database = dbName
	version := c.query("SELECT version()", 1)
	studyEmit(f, 0, "clickhouse_6", "version", "info", []float64{0}, version[0][0])
	for _, s := range strings.Split(levels, ",") {
		n, err := strconv.Atoi(s)
		must(err)
		if n < 1000 {
			panic("expected >=1000 generated events")
		}
		sqlite, input, digest := chStudySeed(dir, n, f)
		db, w := studyOpen(sqlite)
		b := Bench{"sqlite", db, w, f, context.Background()}
		must(b.requireFixture())
		var sqliteVersion string
		must(db.QueryRow("SELECT sqlite_version()").Scan(&sqliteVersion))
		studyEmit(f, n, "fixture", "input_sha256", "info", []float64{0}, map[string]any{"json_compact_each_row_sha256": digest, "rows": n, "sqlite_version": sqliteVersion})
		refs := map[string]string{}
		for _, r := range studyReports(true) {
			rows := studyReportRows(db, r)
			canonical := studyCanonical(rows)
			refs[r.name] = canonical
			sum := sha256.Sum256([]byte(canonical))
			samples := []float64{}
			for i := 0; i < 5; i++ {
				t := time.Now()
				studyReportRows(db, r)
				samples = append(samples, float64(time.Since(t).Microseconds())/1000)
			}
			studyEmit(f, n, "sqlite", r.name, "ms", samples, map[string]any{"warmup": 1, "result_sha256": hex.EncodeToString(sum[:]), "explain": studyPlan(db, r)})
		}
		studyEmit(f, n, "sqlite", "storage_before", "bytes", []float64{float64(b.size())}, nil)
		must(db.Close())
		must(w.Close())
		table := fmt.Sprintf("events_%d", n)
		schema := chSchema(table)
		c.exec(schema)
		chLoad(c, table, input)
		seconds, parts := chQuiet(c, table)
		size, space := chSpace(c, table)
		studyEmit(f, n, "clickhouse_6", "storage_before", "bytes", []float64{size}, map[string]any{"parts": space, "merge_wait_seconds": seconds, "quiet_parts": parts, "schema": schema, "input_sha256": digest})
		for _, threads := range []int{1, 6} {
			profile := "clickhouse_" + strconv.Itoa(threads)
			for _, ref := range studyReports(false) {
				r := chReport(ref, table)
				q := r.sql[0]
				rows := c.query(q, threads)
				canonical := studyCanonical(rows)
				if canonical != refs[r.name] {
					panic("ClickHouse result differs: " + r.name + " size " + s)
				}
				sum := sha256.Sum256([]byte(canonical))
				samples := []float64{}
				for i := 0; i < 5; i++ {
					t := time.Now()
					c.query(q, threads)
					samples = append(samples, float64(time.Since(t).Microseconds())/1000)
				}
				studyEmit(f, n, profile, r.name, "ms", samples, map[string]any{"max_threads": threads, "warmup": 1, "result_sha256": hex.EncodeToString(sum[:]), "sql": q, "server_statistics_last": c.lastStats})
			}
		}
		// A direct bulk comparison with already assigned visitor/session IDs. This is
		// deliberately separate from SQLite's per-event session-lookup application path.
		for _, batch := range []int{64, 256, 16384} {
			count := 8192
			if batch == 16384 {
				count = 32768
			}
			for _, mode := range []string{"append", "shuffled"} {
				key := fmt.Sprintf("bulk_%s_%d", mode, batch)
				copyPath := filepath.Join(dir, fmt.Sprintf("write-%d-%s.db", n, key))
				studyCopy(sqlite, copyPath)
				rdb, writer := studyOpen(copyPath)
				dest := fmt.Sprintf("write_%d_%s", n, key)
				c.exec(chSchema(dest))
				c.exec("INSERT INTO " + dest + " SELECT * FROM " + table)
				chQuiet(c, dest)
				payloads := make([][][]any, 3)
				for rep := 0; rep < 3; rep++ {
					payloads[rep] = chProbeRows(n, count, rep, mode)
				}
				rates := []float64{}
				for _, rows := range payloads {
					t := time.Now()
					sqliteInsertPreparedRows(writer, rows, batch)
					rates = append(rates, float64(count)/time.Since(t).Seconds())
				}
				studyEmit(f, n, "sqlite", key, "rows/s", rates, map[string]any{"batch": batch, "events_per_sample": count, "samples": 3, "session_lookup_included": false, "payload_generation_included": false, "sqlite_large_batch": "one transaction; individual SQL statements capped at 512 rows to respect bind limits"})
				rates = nil
				for _, rows := range payloads {
					blocks := [][]byte{}
					for lo := 0; lo < len(rows); lo += batch {
						blocks = append(blocks, chEncoded(rows[lo:min(lo+batch, len(rows))]))
					}
					t := time.Now()
					for _, block := range blocks {
						chInsert(c, dest, block)
					}
					rates = append(rates, float64(count)/time.Since(t).Seconds())
				}
				wait, parts := chQuiet(c, dest)
				studyEmit(f, n, "clickhouse_6", key, "rows/s", rates, map[string]any{"batch": batch, "events_per_sample": count, "samples": 3, "session_lookup_included": false, "payload_generation_included": false, "async_insert": false, "wait_for_merge_after_samples_seconds": wait, "parts_after": parts, "durability": "default fsync_after_insert=0; acknowledged part write, not a power-loss guarantee"})
				must(rdb.Close())
				must(writer.Close())
				c.exec("DROP TABLE " + dest + " SYNC")
			}
		}
	}
	c.exec("DROP DATABASE " + dbName + " SYNC")
}
