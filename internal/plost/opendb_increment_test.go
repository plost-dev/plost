package plost

import (
	"fmt"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestIncrementalHistoryMatchesRebuild(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "increment.example")
	a, ctx := x.app, t.Context()
	site := Site{ID: 1, Domain: "increment.example", Timezone: "America/New_York"}
	q := url.Values{"period": {"all"}, "ui": {"1"}, "interval": {"day"}}
	start := time.Date(2025, 3, 8, 23, 55, 0, 0, time.UTC)
	insert := func(offset int, session, visitor, name string) {
		t.Helper()
		_, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,country_code,props) VALUES(1,?,?,'increment.example',?,'legacy',?,?,'US',?)", start.Unix()+int64(offset), name, fmt.Sprintf("/%d", offset), session, visitor, `{"a":1,"b":true}`)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(0, "s0", "", "pageview")
	insert(86400, "s1", "A", "pageview")
	insert(86401, "s2", "B", "pageview")
	insert(4*86400, "s3", "A", "pageview") // already committed, still outside the cutoff
	get := func(day int, query url.Values) Report {
		t.Helper()
		r, err := parseRangeAt(query, site.Timezone, start.Add(time.Duration(day)*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		rep, err := a.computeReport(ctx, site, r, query)
		if err != nil {
			t.Fatal(err)
		}
		return rep
	}
	check := func(day int) {
		t.Helper()
		got := get(day, q)
		if a.history.full == nil {
			t.Fatal("missing checkpoint")
		}
		// Bypass the checkpoint without modifying any data or report options.
		a.history.clear()
		want := get(day, q)
		if !reflect.DeepEqual(got, want) {
			gv, wv := reflect.ValueOf(got), reflect.ValueOf(want)
			for i := 0; i < gv.NumField(); i++ {
				if !reflect.DeepEqual(gv.Field(i).Interface(), wv.Field(i).Interface()) {
					t.Errorf("%s mismatch: %v vs %v", gv.Type().Field(i).Name, gv.Field(i), wv.Field(i))
				}
			}
			t.FailNow()
		}
	}
	rep := get(2, q)
	rep.Series[0].Pageviews = 999
	rep.Countries[0].Value = 999
	delete(rep.Details, "properties")
	check(2)
	insert(20, "s1", "A", "pageview")         // moves a session to the previous day
	insert(86400, "s1", "A", "pageview")      // timestamp tie
	insert(86401, "s2", "B", "pageview")      // changes bounce count
	insert(86500, "s4", "legacy", "pageview") // visitor fallback
	insert(150, "e", "A", "custom")
	check(3)
	insert(151, "e", "A", "custom")
	insert(152, "e", "A", "404")
	check(3)
	check(5)
	check(1)
	if got := get(3, url.Values{"period": {"all"}, "ui": {"1"}, "country": {"CN"}}); got.Overview.Pageviews != 0 {
		t.Fatal("filtered checkpoint leak")
	}
	if _, err := a.deleteEventBatch(ctx, a.epoch, 64, "site_id=? AND timestamp<?", 1, start.Unix()+10); err != nil {
		t.Fatal(err)
	}
	if a.history.full != nil {
		t.Fatal("checkpoint survived deletion")
	}
	check(5)
}

func TestIncrementalPropertyBoundary(t *testing.T) {
	p := &propertyCounts{counts: map[string]int64{}, left: 1 << 20}
	for i := 0; i < 200; i++ {
		p.observe(Row{fmt.Sprint(i), 10})
	}
	p.observe(Row{"tail", 7})
	next, rows := p.advance(map[string]int64{"1": 3, "tail": 2})
	if next == nil || rows[0] != (Row{"1", 13}) || p.counts["1"] != 10 {
		t.Fatal("failed exact update")
	}
	if next, _ := next.advance(map[string]int64{"tail": 1}); next != nil {
		t.Fatal("unresolved tie must rebuild")
	}
}

func TestIncrementalSummaryWatermarks(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "summary.example")
	a, ctx := x.app, t.Context()
	q := url.Values{"period": {"all"}}
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','summary.example','/','fallback','one')", now.Unix()+int64(i)*100); err != nil {
			t.Fatal(err)
		}
	}
	r := Range{Period: "all", From: time.Unix(0, 0).UTC(), To: now.Add(time.Hour)}
	for _, step := range [][2]int64{{2, 200}, {2, 400}, {4, 400}, {5, 400}, {2, 100}, {5, 400}} {
		id := step[0]
		r.maxEventID = &id
		r.eventCutoff = now.Unix() + step[1]
		got, series, err := a.reportCalendar(ctx, 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		bounds, err := a.reportBounds(ctx, 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		want, points, err := a.boundedCalendar(ctx, 1, r, q, bounds)
		if err != nil || got != want || !reflect.DeepEqual(series, points) {
			t.Fatal(step, got, want, err)
		}
	}
}

func TestIncrementalParts(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "parts.example")
	a, ctx := x.app, t.Context()
	q := url.Values{"period": {"all"}}
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	r, _ := parseRangeAt(q, "UTC", now)
	site := Site{ID: 1, Timezone: "UTC"}
	read := func(selected map[string]bool) map[string]any {
		v, e := a.computeReportParts(ctx, site, r, q, selected, now, nil)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	add := func(name string) {
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,props) VALUES(1,?,?,'parts.example','/','legacy','s','{\"count\":1}')", now.Unix()-10, name); err != nil {
			t.Fatal(err)
		}
	}
	add("click")
	read(map[string]bool{"sources": true})
	add("click")
	if got := read(map[string]bool{"eventCounts": true})["details"].(map[string]any)["eventCounts"].([]Row); len(got) != 1 || got[0].Value != 2 {
		t.Fatal(got)
	}
	all := map[string]bool{"sources": true, "properties": true, "eventCounts": true, "pageVisitors": true}
	read(all)
	add("pageview")
	add("click")
	got := read(all)
	a.history.clear()
	if want := read(all); !reflect.DeepEqual(got, want) {
		t.Fatal(got, want)
	}
}

func TestIncrementalHistoryEndpoints(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "ends.example")
	a, ctx := x.app, t.Context()
	first, second := int64(2), int64(5)
	r := Range{Period: "all", From: time.Unix(0, 0).UTC(), To: time.Unix(600, 0).UTC(), maxEventID: &first}
	bounds := []time.Time{r.From, r.To}
	for _, ts := range []int{100, 200, 200, 50, 50} {
		if _, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','ends.example','/','v','s')", ts); err != nil {
			t.Fatal(err)
		}
	}
	ends := &nativeEndpoints{bits: make([]byte, 1), maxID: first}
	ends.mark(1, 1)
	ends.mark(2, 2)
	prev := &historyCheckpoint{rng: r, site: 1, ends: ends, totals: Overview{Visitors: 1, Visits: 1, Pageviews: 2, Duration: 100}, points: []Point{{Visitors: 1, Visits: 1, Pageviews: 2, Duration: 100}}}
	r.maxEventID = &second
	h := &historyUpdate{kind: historyFull, next: *prev}
	h.next.rng = r
	h.next.points = append([]Point(nil), prev.points...)
	delta, err := a.readHistoryDelta(ctx, h, prev)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.applyHistoryViews(ctx, h, prev, delta.views, bounds); err != nil {
		t.Fatal(err)
	}
	want := &nativeEndpoints{bits: make([]byte, 2), maxID: second}
	o, p, err := a.mergeCalendarWithEnds(ctx, 1, r, nil, bounds, want)
	got, points := h.calendar()
	if err != nil || got != o || !reflect.DeepEqual(points, p) || !reflect.DeepEqual(h.next.ends, want) || ends.bits[0] != 36 {
		t.Fatal(err, h.next.ends, want, got, o)
	}
	a.history.clear()
	a.publishHistory(h, Report{})
	if a.history.full != nil {
		t.Fatal("published across invalidation")
	}
}
