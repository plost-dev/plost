package plost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// Explicit production-scale gate. Always generates disposable synthetic data;
// it never accepts an existing installation path.
func TestOpenDBScaleGate(t *testing.T) {
	raw := os.Getenv("PLOST_OPENDB_SCALE_ROWS")
	if raw == "" {
		t.Skip("set PLOST_OPENDB_SCALE_ROWS for synthetic scale gate")
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1000 || n > 5000000 {
		t.Fatal("scale rows must be 1000..5000000")
	}
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Fatal("OPENDB_TEST_LIBRARY required")
	}
	sourceDir := t.TempDir()
	nativeDir := t.TempDir()
	if os.Getenv("PLOST_OPENDB_KEEP_SCALE_ARTIFACTS") == "1" {
		root, e := os.MkdirTemp("", "plost-synthetic-scale-")
		if e != nil {
			t.Fatal(e)
		}
		sourceDir = filepath.Join(root, "source")
		nativeDir = filepath.Join(root, "native")
		if e = os.Mkdir(sourceDir, 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.Mkdir(nativeDir, 0700); e != nil {
			t.Fatal(e)
		}
		end := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n/3)*time.Minute + time.Hour)
		b, _ := json.Marshal(map[string]any{"syntheticOnly": true, "rows": n, "reportAt": end.Format(time.RFC3339), "source": filepath.Join(sourceDir, "plost.db"), "native": filepath.Join(nativeDir, "plost.odb")})
		if e = os.WriteFile(filepath.Join(root, "synthetic-only.json"), b, 0600); e != nil {
			t.Fatal(e)
		}
		t.Logf("new synthetic-only fixture retained for independent diagnosis: %s", root)
	}
	sourcePath := filepath.Join(sourceDir, "plost.db")
	src, err := openDB(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrate(src); err != nil {
		t.Fatal(err)
	}
	if _, err = src.Exec("INSERT INTO users(id,email,name,password_hash,created_at) VALUES(1,'synthetic@example.test','Synthetic','synthetic-only-hash',0); INSERT INTO sites(id,domain,name,timezone,created_at) VALUES(1,'scale.example','Scale','Asia/Shanghai',0),(2,'other.example','Other','America/New_York',0)"); err != nil {
		t.Fatal(err)
	}
	tx, err := src.Begin()
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.Prepare("INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,country_code,region,city,city_zh,browser,os,device,language,screen,title,referrer_source,props,source_id) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Unix()
	refs := []string{"Direct", "chatgpt.com", "google.com", "google.com/a", "BING.COM", "CN.BING.COM", "x.com"}
	for i := 0; i < n; i++ {
		site := 1
		if i%101 == 0 {
			site = 2
		}
		visitorID := i / 2
		// Repeated visitors across days test whole-range deduplication independently
		// of daily bucket totals, while retaining high-cardinality traffic overall.
		if i%113 == 0 {
			visitorID = i % 17
		}
		visitor := fmt.Sprintf("%064x", visitorID)
		user := visitor
		if i%7 != 0 {
			user = fmt.Sprintf("browser-%d", i)
		}
		hash := visitor
		if i%7 == 0 {
			hash = ""
		}
		session := fmt.Sprintf("%032x", i/3)
		if i%997 == 0 {
			session = ""
		}
		name := "pageview"
		if i%31 == 0 {
			name = "File Download"
		}
		if i%37 == 0 {
			name = "404"
		}
		at := start + int64(i/3)*60 + int64(i%3)*15
		if i%17 == 0 {
			at = start + int64(i/3)*60
		} // retain equal-time/id tie coverage
		_, err = stmt.Exec(i+1, site, at, name, "scale.example", fmt.Sprintf("/page/%d", i%37), user, session, hash, "US", "US-CA", "San Jose", "圣何塞", "Chrome", "Linux", "desktop", "en", "1920x1080", "Test", refs[i%len(refs)], `{"url":"/download","ok":true,"amount":3}`, fmt.Sprintf("umami:synthetic:%d", i))
		if err != nil {
			t.Fatal(err)
		}
	}
	stmt.Close()
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	src.Close()
	cfg := Config{DataDir: nativeDir, DatabaseEngine: "opendb", OpenDBLibrary: lib, MigrationProgress: func(table string, rows int64) {
		if table == "events_v2" && rows%100000 < 10 {
			t.Logf("synthetic staged %d rows", rows)
		}
	}}
	if err = ConvertSQLiteToOpenDB(t.Context(), sourcePath, cfg); err != nil {
		t.Fatal(err)
	}
	runNativeScaleReports(t, sourcePath, nativeDir, n, lib)
}

func runNativeScaleReports(t *testing.T, sourcePath, nativeDir string, n int, lib string) {
	t.Helper()
	nativeContext := t.Context()
	if os.Getenv("PLOST_OPENDB_DIAGNOSIS_QUERY_TIMING") == "1" {
		nativeContext = opendb.ObserveSQLQueries(nativeContext, func(e opendb.QueryObservation) {
			t.Logf("query hash=%s caller=%s elapsed=%s streamFailed=%v", e.SHA256, e.Caller, e.Elapsed, e.Failed)
		})
		nativeContext = ObserveReportTasks(nativeContext, func(e ReportTaskObservation) {
			t.Logf("report task engine=%s caller=%s task=%d started=%v elapsed=%s failed=%v", e.Engine, e.Caller, e.Task, e.Started, e.Elapsed, e.Failed)
		})
	}
	cfg := Config{DataDir: nativeDir, DatabaseEngine: "opendb", OpenDBLibrary: lib}
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC).Unix()
	src, err := openDB(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	sqliteReader, err := readOnlyAuditDB(sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	defer sqliteReader.Close()
	sqliteReader.SetMaxOpenConns(readerConns())
	sqliteReader.SetMaxIdleConns(readerConns())
	dst, err := opendb.OpenSQL(lib, filepath.Join(cfg.DataDir, "plost.odb"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	lite := &App{db: src, rdb: sqliteReader, cfg: Config{DatabaseEngine: "sqlite"}}
	reader, err := opendb.OpenSQLReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	native := &App{db: dst, rdb: reader, cfg: cfg}
	type reference struct {
		query  string
		q      url.Values
		rng    Range
		report Report
	}
	var references []reference
	end := time.Unix(start+int64(n/3)*60+3600, 0).UTC()
	site := Site{ID: 1, Domain: "scale.example", Timezone: "Asia/Shanghai"}
	// The independent SQLite reference is validation work, not production
	// OpenDB load. Calculate it first; then measure real writes throughout the
	// complete native report matrix without another engine consuming this
	// process's Go memory budget and scheduler at the same time.
	for _, query := range []string{"period=all&ui=1", "period=28d&ui=1", "period=24h&interval=hour&ui=1", "period=24h&country=US&page=%2Fpage%2F1&ui=1"} {
		q, _ := url.ParseQuery(query)
		rng, e := parseRangeAt(q, "Asia/Shanghai", end)
		if e != nil {
			t.Fatal(e)
		}
		ctx, cancel := context.WithTimeout(t.Context(), reportComputeMax)
		report, e := lite.computeReport(ctx, site, rng, q)
		cancel()
		if e != nil {
			t.Fatal("SQLite", query, e)
		}
		references = append(references, reference{query, q, rng, report})
	}
	nativeContext, cancelReports := context.WithCancelCause(nativeContext)
	defer cancelReports(nil)
	// Keep ingesting another site's traffic while every native report runs.
	// A short per-write deadline catches a reader that holds the writer connection.
	var ingested atomic.Int64
	var maxWriteLatency time.Duration
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(250 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- nil
				return
			case <-ticker.C:
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			writeStarted := time.Now()
			_, e := dst.ExecContext(ctx, "INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(2,?,'pageview','other.example','/concurrent','concurrent-user',?)", start, fmt.Sprintf("concurrent-%d", ingested.Load()))
			elapsed := time.Since(writeStarted)
			cancel()
			if elapsed > maxWriteLatency {
				maxWriteLatency = elapsed
			}
			if e == nil && elapsed > 5*time.Second {
				e = fmt.Errorf("durable synthetic collection exceeded five seconds: %s", elapsed)
			}
			if e != nil {
				cancelReports(e)
				done <- e
				return
			}
			ingested.Add(1)
		}
	}()
	stopped := false
	defer func() {
		if !stopped {
			close(stop)
			<-done
		}
	}()
	for _, ref := range references {
		query, q, rng, a := ref.query, ref.q, ref.rng, ref.report
		ctx, cancel := context.WithTimeout(nativeContext, reportComputeMax)
		b, e := native.computeReport(ctx, site, rng, q)
		cancel()
		if e != nil {
			t.Fatal("OpenDB", query, e, "collection cause", context.Cause(nativeContext))
		}
		// Heatmap presentation's current hour is wall-clock metadata; underlying
		// counts, dates, bucket boundaries and all exact report values are compared.
		delete(a.Details, "heatmapHour")
		delete(b.Details, "heatmapHour")
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		if !bytes.Equal(x, y) {
			// Only float aggregation order may change a last bit. A separate structural
			// comparator reports the field path without dumping event values.
			var ax, bx any
			json.Unmarshal(x, &ax)
			json.Unmarshal(y, &bx)
			if e = compareReportValues("report", ax, bx); e != nil {
				t.Fatalf("%s: %v", query, e)
			}
		}
		t.Logf("PASS %s: visitors=%d visits=%d pageviews=%d", query, b.Overview.Visitors, b.Overview.Visits, b.Overview.Pageviews)
	}
	close(stop)
	writeErr := <-done
	stopped = true
	if writeErr != nil || ingested.Load() == 0 {
		t.Fatalf("concurrent collection failed: writes=%d error=%v", ingested.Load(), writeErr)
	}
	t.Logf("PASS concurrent collection: %d durable writes while reports ran; max write latency=%s", ingested.Load(), maxWriteLatency)
	var total int64
	if err = dst.QueryRow("SELECT count(*) FROM events_v2").Scan(&total); err != nil || total != int64(n)+ingested.Load() {
		t.Fatal(total, err)
	}
	if err = reader.Close(); err != nil {
		t.Fatal(err)
	}
	if err = dst.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopen the large database between variable-size writes. Warm in-memory
	// hints cannot hide an expensive first collection after a service restart.
	var restartedWrites int64
	for restart := 0; restart < 3; restart++ {
		if os.Getenv("PLOST_OPENDB_COLD_SYNTHETIC_HEAP") == "1" {
			coldSyntheticHeap(t, filepath.Join(cfg.DataDir, "plost.odb"))
		}
		reopened, e := opendb.OpenSQL(lib, filepath.Join(cfg.DataDir, "plost.odb"), false)
		if e != nil {
			t.Fatal(e)
		}
		for _, size := range []int{17, 8000, 32, 18000, 1} {
			props := `{"payload":"` + strings.Repeat("x", size) + `"}`
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			started := time.Now()
			_, e = reopened.ExecContext(ctx, "INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,props) VALUES(2,?,'pageview','other.example','/restart','restart-user',?,?)", start, fmt.Sprintf("restart-%d", restartedWrites), props)
			elapsed := time.Since(started)
			cancel()
			if e != nil || elapsed > 5*time.Second {
				reopened.Close()
				t.Fatalf("reopened durable variable-size collection: latency=%s error=%v", elapsed, e)
			}
			restartedWrites++
		}
		if err = reopened.Close(); err != nil {
			t.Fatal(err)
		}
	}
	reopened, err := opendb.OpenSQL(lib, filepath.Join(cfg.DataDir, "plost.odb"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err = reopened.QueryRow("SELECT count(*) FROM events_v2").Scan(&total); err != nil || total != int64(n)+ingested.Load()+restartedWrites {
		t.Fatal(total, err)
	}
	if err = opendb.WithNative(t.Context(), reopened, func(db *opendb.DB) error { return db.Check() }); err != nil {
		t.Fatal(err)
	}
	t.Logf("PASS restart collection: %d durable variable-size writes across three cold reopens", restartedWrites)
	t.Logf("PASS synthetic rows=%d; native bytes retained in temporary files only", n)
}
