package plost

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCompactHistoryMatchesExternalMerge(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "cold.example")
	a := x.app
	ctx := t.Context()
	tx, e := a.db.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	for i := 0; i < 800; i++ {
		v := fmt.Sprintf("%064x", i%111)
		u := fmt.Sprintf("guest%d", i%23)
		if i%7 == 0 {
			v = ""
		}
		if i%11 == 0 {
			v = "A" + v
		}
		if i%13 == 0 {
			v = "a"
		}
		sid := fmt.Sprintf("%032x", i%239)
		path := fmt.Sprintf("/%d", i%257)
		if i%17 == 0 {
			path = ""
		}
		title := fmt.Sprintf("title%03d", i%278)
		if i%19 == 0 {
			title = ""
		}
		at := 100 + ((i*73)%81)*86400
		if i%3 == 0 {
			at = 102
		}
		if _, e := tx.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,title,user_id,session_id,session_visitor_id,country_code,referrer_source,utm_medium,device) VALUES(1,?,'pageview','cold.example',?,?,?,?,?,?,?,?,?)", at, path, title, u, sid, v, []string{"US", "UK", ""}[i%3], []string{"chatgpt.com", "google.com", ""}[i%3], []string{"social", "", "paid"}[i%3], fmt.Sprint(i%2)); e != nil {
			t.Fatal(e)
		}
	}
	if e := tx.Commit(); e != nil {
		t.Fatal(e)
	}
	ceiling := int64(797)
	r := Range{From: time.Unix(0, 0).UTC(), To: time.Unix(85*86400, 0).UTC(), Period: "all", maxEventID: &ceiling}
	for _, q := range []url.Values{{"ui": {"1"}}, {"ui": {"1"}, "country": {"US"}}} {
		bounds, err := a.reportBounds(ctx, 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		ends := &nativeEndpoints{bits: make([]byte, ceiling/4+1), maxID: ceiling}
		want, series, err := a.mergeCalendarWithEnds(ctx, 1, r, q, bounds, ends)
		if err != nil {
			t.Fatal(err)
		}
		pages, err := a.historyPageRanks(ctx, 1, r, q, ends)
		if err != nil {
			t.Fatal(err)
		}
		dims, err := a.historyDimensions(ctx, 1, r, q, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		titles, err := a.nativeRanking(ctx, 1, r, q, "title", " AND name='pageview' AND title<>''", true, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, full := range []bool{false, true} {
			scratch := make([]byte, 1<<20)
			c, err := a.compactHistory(ctx, 1, r, q, full, scratch)
			if err != nil {
				t.Fatal(err)
			}
			clear(scratch)
			averageVisits(&c.totals, c.points)
			if c.totals != want || !reflect.DeepEqual(c.points, series) {
				t.Fatal("calendar mismatch", full)
			}
			if !full {
				continue
			}
			if !reflect.DeepEqual(c.ends, ends) {
				t.Error("incorrect endpoints")
			}
			if !reflect.DeepEqual(c.labels["titles"], titles) {
				t.Error("incorrect title ties")
			}
			for _, expected := range []map[string][]Row{pages, dims} {
				for k, v := range expected {
					if k != "__overviewVisitors" && !reflect.DeepEqual(c.labels[k], v) {
						t.Errorf("different %s", k)
					}
				}
			}
		}
		if _, err := a.compactHistory(ctx, 1, r, q, true, make([]byte, 12<<10)); !errors.Is(err, errSummaryBudget) {
			t.Fatal("missing bounded fallback", err)
		}
	}
	if _, err := a.db.Exec("UPDATE events_v2 SET country_code=pathname WHERE site_id=1"); err != nil {
		t.Fatal(err)
	}
	c, err := a.compactHistory(ctx, 1, r, nil, true, make([]byte, 1<<20))
	if err != nil || c.labels["country_code"] != nil || c.labels["titles"] == nil {
		t.Fatal("expected independent dimension fallback", err)
	}
}
func TestCompactColdIndexCollision(t *testing.T) {
	var index coldIndex
	index.reset(make([]byte, 8), 4)
	pool := make([]byte, 1, 256)
	a, x, ok := index.lookup(&pool, "")
	if !ok {
		t.Fatal()
	}
	x[0] = 19
	b, _, ok := index.lookup(&pool, "\x00")
	if !ok || a == b {
		t.Fatal()
	}
	if _, v, _ := index.lookup(&pool, "third"); v != nil {
		t.Fatal("full table")
	}
	if off, v, created := index.lookup(&pool, ""); off != a || v[0] != 19 || created {
		t.Fatal("collision")
	}
	if _, v, _ := index.lookup(&pool, strings.Repeat("b", 65536)); v != nil {
		t.Fatal("oversized")
	}
}
func TestHistoryBlockDigest(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "plost.odb")
	data := bytes.Repeat([]byte("hash"), historyBlockSize+9)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	old := sha256.Sum256(data)
	if !bytes.Equal(checkedHistoryDigest(dir, false), old[:]) {
		t.Fatal("legacy digest")
	}
	want := historyDigest(dir)
	if len(want) != 32 || bytes.Equal(want, old[:]) {
		t.Fatal("block digest")
	}
	prev := runtime.GOMAXPROCS(1)
	got := historyDigest(dir)
	runtime.GOMAXPROCS(prev)
	if !bytes.Equal(want, got) {
		t.Fatal("worker order")
	}
	for _, i := range []int{0, historyBlockSize + 1, len(data) - 1} {
		data[i] ^= 1
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(historyDigest(dir), want) {
			t.Fatal("modified block", i)
		}
		data[i] ^= 1
	}
	if err := os.WriteFile(p+"-wal", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if historyDigest(dir) != nil {
		t.Fatal("uncheckpointed WAL accepted")
	}
}
