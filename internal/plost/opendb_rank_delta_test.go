package plost

import (
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestHistoryImageReopen(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "checkpoint.example")
	a := x.app
	cfg := a.cfg
	q := url.Values{"period": {"all"}, "ui": {"1"}}
	r, _ := parseRangeAt(q, "Asia/Shanghai", time.Unix(1733001111, 0))
	site := Site{ID: 1, Domain: "checkpoint.example", Timezone: "Asia/Shanghai"}
	add := func(user string) {
		t.Helper()
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,1733000000,'pageview','checkpoint.example','/sensitive-label',?,?)", user, user); err != nil {
			t.Fatal(err)
		}
	}
	get := func() Report {
		t.Helper()
		rep, e := a.computeReport(t.Context(), site, r, q)
		if e != nil {
			t.Fatal(e)
		}
		return rep
	}
	add("user1")
	first := get()
	add("user2") // unreported before shutdown
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg.DataDir, historyImageName)
	data, e := os.ReadFile(path)
	if e != nil || len(data) == 0 || bytes.Contains(data, []byte("sensitive-label")) {
		t.Fatal("expected private checkpoint", e)
	}
	a = newConfiguredTestApp(t, cfg).app
	if a.history.full == nil || a.history.full.totals.Pageviews != first.Overview.Pageviews {
		t.Fatal("did not restore")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("checkpoint not consumed")
	}
	got := get()
	a.history.clear()
	if got.Overview.Pageviews != 2 || !reflect.DeepEqual(got, get()) {
		t.Fatal("reopen disagrees with recomputation")
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	data, e = os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	data[len(data)/2] ^= 1
	if e = os.WriteFile(path, data, 0600); e != nil {
		t.Fatal(e)
	}
	a = newConfiguredTestApp(t, cfg).app
	if a.history.full != nil {
		t.Fatal("accepted corrupt checkpoint")
	}
	_ = get()
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	db, reader, err := openStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("DELETE FROM events_v2 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	reader.Close()
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	a = newConfiguredTestApp(t, cfg).app
	if a.history.full != nil || get().Overview.Pageviews != 1 {
		t.Fatal("missed offline delete")
	}
}

func TestRankDeltaMatchesFullReport(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "ranks.example")
	a := x.app
	site := Site{ID: 1, Domain: "ranks.example", Timezone: "UTC"}
	q := url.Values{"period": {"all"}, "ui": {"1"}}
	r, _ := parseRangeAt(q, "UTC", time.Unix(100000, 0))
	add := func(at int, user, sid, path, title, src string) {
		t.Helper()
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,title,referrer_source,country_code,city,utm_source,browser) VALUES(1,?,'pageview','ranks.example',?,?,?,?,?,?,?,?,?)", at, path, user, sid, title, src, title, user, src, title); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 340; i++ {
		add(100+i, fmt.Sprint(i%8), fmt.Sprint(i), fmt.Sprintf("/%d", i%2), fmt.Sprintf("title-%03d", i), "google.com")
	}
	get := func() Report {
		t.Helper()
		rep, err := a.computeReport(t.Context(), site, r, q)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	get()
	// Exercise the external-sort path on a small fixture.
	old := a.history.full
	ends := &nativeEndpoints{bits: make([]byte, 86), maxID: 340}
	for i := int64(1); i <= 340; i++ {
		ends.mark(i, 3)
	}
	old.ends = ends
	old.paths = &pathCounts{labels: map[string][4]int64{"/0": {170, 4, 4, 4}, "/1": {170, 4, 4, 4}}, left: 1 << 20}
	add(50, "0", "0", "/1", "title-310", "chatgpt.com")
	add(100, "0", "0", "/1", "title-310", "chatgpt.com")
	add(102, "2", "2", "/1", "title-310", "chatgpt.com")
	add(104, "new", "new", "/new", "title-200", "")
	add(105, "new", "new", "/1", "title-200", "")
	got := get()
	if a.history.full.paths == nil || a.history.full.paths.labels["/new"][0] != 1 {
		t.Fatal("incremental path was bypassed")
	}
	if old.paths.labels["/0"][0] != 170 || old.ends.bits[0] != 252 {
		t.Fatal("input snapshot mutated")
	}
	a.history.clear()
	want := get()
	if !reflect.DeepEqual(got, want) {
		for k, v := range want.Details {
			if !reflect.DeepEqual(v, got.Details[k]) {
				t.Errorf("detail %s differs", k)
			}
		}
		t.Fatal("rank delta does not match full")
	}
}
func TestUncertainPathCutoff(t *testing.T) {
	old := &pathCounts{labels: map[string][4]int64{}, tail: 7}
	for i := range 200 {
		old.labels[fmt.Sprint(i)] = [4]int64{8, 8, 8, 8}
	}
	p := pathAdjustment{members: map[pathVisitor]*pathMembership{}, changes: map[string][4]int64{"unseen": {1, 1, 1, 1}}}
	left := 100
	if state, _ := p.finish(old, nil, nil, &left); state != nil {
		t.Fatal("accepted unresolved tie")
	}
}

func TestIncrementalNotFoundCutoff(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "missing.example")
	a := x.app
	site := Site{ID: 1, Domain: "missing.example", Timezone: "UTC"}
	q := url.Values{"period": {"all"}, "ui": {"1"}}
	r, _ := parseRangeAt(q, "UTC", time.Unix(1000, 0))
	add := func(i int) {
		t.Helper()
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,100,'404','missing.example',?,'u','s')", fmt.Sprintf("/page-%03d", i)); err != nil {
			t.Fatal(err)
		}
	}
	get := func() []Row {
		t.Helper()
		rep, err := a.computeReport(t.Context(), site, r, q)
		if err != nil {
			t.Fatal(err)
		}
		return rep.Details["notFoundPages"].([]Row)
	}
	for i := range 205 {
		add(i)
	}
	if rows := get(); len(rows) != 200 {
		t.Fatal("expected truncated ranking")
	}
	add(204)
	add(203)
	add(0)
	got := get()
	a.history.clear()
	if !reflect.DeepEqual(got, get()) || got[2] != (Row{"/page-204", 2}) {
		t.Fatal("incorrect old count outside top 200")
	}
}
