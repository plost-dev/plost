package opendb

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"unsafe"
)

func library(t *testing.T) string {
	t.Helper()
	p := os.Getenv("OPENDB_TEST_LIBRARY")
	if p == "" {
		t.Skip("set OPENDB_TEST_LIBRARY to test the real native OpenDB library")
	}
	return p
}
func newDB(t *testing.T) (*DB, string, string) {
	t.Helper()
	lib := library(t)
	path := filepath.Join(t.TempDir(), "test.odb")
	d, err := Create(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Error(err)
		}
	})
	return d, lib, path
}
func exec(t *testing.T, d *DB, q string, args ...any) Result {
	t.Helper()
	r, e := d.Execute(q, args...)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestNativeABIAndOwnedValues(t *testing.T) {
	if unsafe.Sizeof(nativeValue{}) != 40 || unsafe.Offsetof(nativeValue{}.Integer) != 8 || unsafe.Offsetof(nativeValue{}.Len) != 32 || unsafe.Sizeof(nativeColumn{}) != 24 || unsafe.Sizeof(nativeInfo{}) != 56 {
		t.Fatal("C ABI layout mismatch")
	}
	d, lib, path := newDB(t)
	exec(t, d, "CREATE TABLE values_test(id BIGINT PRIMARY KEY, label TEXT, flag BOOLEAN, score DOUBLE, payload BLOB, missing TEXT)")
	want := []any{int64(1), "中文\x00text", true, 1.25, []byte{0, 255}, nil}
	exec(t, d, "INSERT INTO values_test VALUES(?,?,?,?,?,?)", want...)
	r := exec(t, d, "SELECT * FROM values_test WHERE id=?", int64(1))
	if !reflect.DeepEqual(r.Rows, [][]any{want}) {
		t.Fatalf("values did not survive the ABI: %#v", r.Rows)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	// Results are Go-owned after native row/result/database handles are freed.
	if !reflect.DeepEqual(r.Rows[0], want) {
		t.Fatal("result retained foreign memory")
	}
	d, err := Open(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if got := exec(t, d, "SELECT label FROM values_test WHERE id=?", 1).Rows[0][0]; got != want[1] {
		t.Fatalf("reopen lost data: %q", got)
	}
	if _, err := Create(lib, path); err == nil {
		t.Fatal("create overwrote existing database")
	}
	if _, err := Open(lib, path); err == nil {
		t.Fatal("a second handle bypassed the database file lock")
	}
}
func TestTransactionAtomicityAndStatementFailure(t *testing.T) {
	d, _, _ := newDB(t)
	exec(t, d, "CREATE TABLE events(id BIGINT PRIMARY KEY, visitor TEXT)")
	rollback := errors.New("cancel import")
	if err := d.Transaction(func(tx *Tx) error {
		_, err := tx.Execute("INSERT INTO events VALUES(?,?)", 1, "not committed")
		if err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if got := exec(t, d, "SELECT COUNT(*) FROM events").Rows[0][0]; got != int64(0) {
		t.Fatal("rollback retained a row")
	}
	var finished *Tx
	err := d.Transaction(func(tx *Tx) error {
		finished = tx
		if _, err := tx.Execute("INSERT INTO events VALUES(?,?)", 1, "first"); err != nil {
			return err
		}
		if _, err := tx.Execute("INSERT INTO events VALUES(?,?)", 1, "duplicate"); err == nil {
			return errors.New("duplicate key accepted")
		}
		_, err := tx.Execute("INSERT INTO events VALUES(?,?)", 2, "second")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := exec(t, d, "SELECT COUNT(DISTINCT visitor) FROM events").Rows[0][0]; got != int64(2) {
		t.Fatal("statement failure discarded valid transaction work")
	}
	if _, err := finished.Execute("SELECT * FROM events"); err == nil {
		t.Fatal("ended transaction was reusable")
	}
}
func TestRollbackAfterPanicAndConcurrentCalls(t *testing.T) {
	d, _, _ := newDB(t)
	exec(t, d, "CREATE TABLE events(id BIGINT PRIMARY KEY, visitor TEXT)")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic was suppressed")
			}
		}()
		_ = d.Transaction(func(tx *Tx) error {
			if _, err := tx.Execute("INSERT INTO events VALUES(?,?)", 1, "uncommitted"); err != nil {
				t.Fatal(err)
			}
			panic("abort")
		})
	}()
	if got := exec(t, d, "SELECT COUNT(*) FROM events").Rows[0][0]; got != int64(0) {
		t.Fatal("panic committed data")
	}
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := d.Execute("INSERT INTO events VALUES(?,?)", i, "visitor")
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if got := exec(t, d, "SELECT COUNT(*) FROM events").Rows[0][0]; got != int64(20) {
		t.Fatal("concurrent calls lost writes")
	}
}
func TestRejectedInputsAndSQLAreNotSilentlyEmulated(t *testing.T) {
	d, _, _ := newDB(t)
	exec(t, d, "CREATE TABLE events(id BIGINT PRIMARY KEY)")
	for _, args := range [][]any{{math.NaN()}, {uint64(math.MaxUint64)}} {
		if _, err := d.Execute("INSERT INTO events VALUES(?)", args...); err == nil {
			t.Fatal("invalid parameter accepted")
		}
	}
	if _, err := d.Execute("CREATE TRIGGER t_ins AFTER INSERT ON events BEGIN SELECT 1; END"); err == nil {
		t.Fatal("unsupported SQL was silently emulated")
	}
	if _, err := d.Execute("SELECT * FROM events\x00ignored"); err == nil {
		t.Fatal("SQL was truncated at NUL")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute("SELECT * FROM events"); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

func TestNativeStatisticsAndNullAwareFilters(t *testing.T) {
	d, _, _ := newDB(t)
	exec(t, d, "CREATE TABLE events(id BIGINT PRIMARY KEY, metric INTEGER)")
	exec(t, d, "INSERT INTO events VALUES(1,10),(2,NULL),(3,30),(4,50)")
	r := exec(t, d, "SELECT MIN(metric),MAX(metric),AVG(metric) FROM events WHERE id BETWEEN ? AND ? AND id NOT IN (?)", 1, 4, 4)
	want := [][]any{{int64(10), int64(30), float64(20)}}
	if !reflect.DeepEqual(r.Rows, want) {
		t.Fatalf("native statistics mismatch: %#v", r.Rows)
	}
	r = exec(t, d, "SELECT COUNT(*) FROM events WHERE metric NOT IN (?,?)", 10, nil)
	if !reflect.DeepEqual(r.Rows, [][]any{{int64(0)}}) {
		t.Fatal("NOT IN lost UNKNOWN semantics")
	}
}

func TestNativeRelationalReportAndUpsert(t *testing.T) {
	d, _, _ := newDB(t)
	exec(t, d, "CREATE TABLE events(id INTEGER PRIMARY KEY,session_id TEXT,timestamp INTEGER,session_visitor_id TEXT,user_id TEXT,props TEXT)")
	exec(t, d, `INSERT INTO events VALUES(1,'a',100,'v1','u1','{}'),(2,'a',150,'v1','u1','{}'),(3,'b',200,'','u2','{"url":"https://example.test"}')`)
	report := exec(t, d, `WITH visits AS (SELECT session_id,count(*) AS pv,max(timestamp)-min(timestamp) AS dur FROM events WHERE timestamp>=? GROUP BY session_id) SELECT count(*),100.0*sum(CASE WHEN pv=1 THEN 1 ELSE 0 END)/count(*),avg(dur) FROM visits`, 0)
	if !reflect.DeepEqual(report.Rows, [][]any{{int64(2), float64(50), float64(25)}}) {
		t.Fatalf("report: %#v", report.Rows)
	}
	visitors := exec(t, d, "SELECT count(DISTINCT COALESCE(NULLIF(session_visitor_id,''),user_id)),json_extract(props,'$.url') FROM events WHERE id=3")
	if !reflect.DeepEqual(visitors.Rows, [][]any{{int64(1), "https://example.test"}}) {
		t.Fatalf("visitor/JSON: %#v", visitors.Rows)
	}
	joined := exec(t, d, "SELECT a.id,b.id FROM events a JOIN events b ON a.id=b.id WHERE a.id=1")
	if !reflect.DeepEqual(joined.Rows, [][]any{{int64(1), int64(1)}}) {
		t.Fatalf("join: %#v", joined.Rows)
	}
	exec(t, d, "CREATE TABLE counters(id INTEGER PRIMARY KEY,n INTEGER)")
	exec(t, d, "INSERT INTO counters VALUES(1,3)")
	got := exec(t, d, "INSERT INTO counters VALUES(?,?) ON CONFLICT(id) DO UPDATE SET n=counters.n+excluded.n RETURNING id,n", 1, 7)
	if !reflect.DeepEqual(got.Rows, [][]any{{int64(1), int64(10)}}) {
		t.Fatalf("upsert: %#v", got.Rows)
	}
	if err := d.Transaction(func(tx *Tx) error {
		if _, err := tx.Execute("UPDATE counters SET n=n+1 WHERE id=1"); err != nil {
			return err
		}
		if _, err := tx.Execute("INSERT INTO counters VALUES(2,1),(1,999) RETURNING id"); err == nil {
			return errors.New("expected conflict")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := exec(t, d, "SELECT id,n FROM counters ORDER BY id"); !reflect.DeepEqual(got.Rows, [][]any{{int64(1), int64(11)}}) {
		t.Fatalf("statement rollback: %#v", got.Rows)
	}
}

func TestNativeSchemaDefaultsCascadeMigrationAndReopen(t *testing.T) {
	d, lib, path := newDB(t)
	exec(t, d, "CREATE TABLE sites(id INTEGER PRIMARY KEY AUTOINCREMENT,domain TEXT NOT NULL UNIQUE)")
	exec(t, d, "CREATE TABLE events(id INTEGER PRIMARY KEY AUTOINCREMENT,site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,name TEXT NOT NULL DEFAULT 'pageview')")
	if got := exec(t, d, "INSERT INTO sites(domain) VALUES('test') RETURNING id"); !reflect.DeepEqual(got.Rows, [][]any{{int64(1)}}) {
		t.Fatal(got.Rows)
	}
	exec(t, d, "INSERT INTO events(site_id) VALUES(1)")
	exec(t, d, "ALTER TABLE events ADD COLUMN source_id TEXT NOT NULL DEFAULT ''")
	if got := exec(t, d, "SELECT name,source_id FROM events"); !reflect.DeepEqual(got.Rows, [][]any{{"pageview", ""}}) {
		t.Fatal(got.Rows)
	}
	if _, err := d.Execute("INSERT INTO events(site_id) VALUES(99)"); err == nil {
		t.Fatal("foreign key accepted")
	}
	if _, err := d.Execute("INSERT INTO sites(domain) VALUES('test')"); err == nil {
		t.Fatal("text uniqueness accepted duplicate")
	}
	if err := d.Transaction(func(tx *Tx) error {
		if _, err := tx.Execute("DELETE FROM sites WHERE id=1"); err != nil {
			return err
		}
		return errors.New("rollback cascade")
	}); err == nil {
		t.Fatal("expected rollback")
	}
	if got := exec(t, d, "SELECT count(*) FROM events"); !reflect.DeepEqual(got.Rows, [][]any{{int64(1)}}) {
		t.Fatal("cascade rollback", got.Rows)
	}
	exec(t, d, "DELETE FROM sites WHERE id=1")
	if got := exec(t, d, "SELECT count(*) FROM events"); !reflect.DeepEqual(got.Rows, [][]any{{int64(0)}}) {
		t.Fatal("cascade", got.Rows)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got := exec(t, reopened, "INSERT INTO sites(domain) VALUES('after') RETURNING id"); !reflect.DeepEqual(got.Rows, [][]any{{int64(2)}}) {
		t.Fatal("watermark", got.Rows)
	}
}
