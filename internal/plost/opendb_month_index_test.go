package plost

import (
	"reflect"
	"testing"
	"time"
)

func TestMonthIndexWavesMatchNativeSummaryAndGeography(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "projection.test")
	x.addSite(t, "other.test")
	a := x.app
	ctx := t.Context()
	start := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -25)
	day := int64(86400)
	insert := func(site int, offset int64, name, user, hash, session, country, region string) {
		t.Helper()
		_, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_visitor_id,session_id,country_code,region) VALUES(?,?,?,'example.test','/',?,?,?,?,?)", site, start.Unix()+offset, name, user, hash, session, country, region)
		if err != nil {
			t.Fatal(err)
		}
	}
	insert(1, 2*day, "pageview", "a", "hash", "same", "US", "A")
	insert(1, day, "pageview", "b", "hash", "same", "US", "B")
	insert(1, day+123, "pageview", "b", "hash", "different", "US", "B")
	insert(1, day+321, "pageview", "none", "", "bounce", "", "")
	insert(2, day, "pageview", "foreign", "", "ss", "US", "A")
	insert(1, day, "Click", "ignored", "", "hidden", "US", "B")
	getRange := func() Range {
		r, e := a.nativeFrozenRange(ctx, Range{From: start, To: start.AddDate(0, 0, 28)})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	first := getRange()
	m := &a.monthIndex
	m.mu.Lock()
	_, err := a.extendMonthIndex(ctx, nil, start.Unix(), *first.maxEventID)
	m.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	insert(1, 60, "pageview", "a", "hash", "same", "CN", "A")
	insert(1, 100, "pageview", "new", "", "new", "US", "A")
	insert(1, day*28, "pageview", "end", "", "outside", "CN", "A")
	next := getRange()
	view := a.monthViewAt(ctx, next)
	if view == nil || view.watermark != *next.maxEventID {
		t.Fatal("missing committed tail")
	}
	for _, r := range []Range{first, next, next.asOf(start.Add(2 * time.Hour))} {
		bounds, _, e := seriesBounds(r.From, r.To, "day")
		if e != nil {
			t.Fatal(e)
		}
		got, series, e := view.summary(ctx, 1, r, bounds, nil)
		if e != nil {
			t.Fatal(e)
		}
		want, wseries, e := a.nativeCalendarSummary(ctx, 1, r, nil, bounds, 768<<20)
		if e != nil {
			t.Fatal(e)
		}
		if got != want || !reflect.DeepEqual(series, wseries) {
			t.Fatal("indexed summary differs")
		}
		cg, rg, e := view.geography(ctx, 1, r, nil)
		if e != nil {
			t.Fatal(e)
		}
		cw, e := a.rows(ctx, 1, r, nil, "country_code", false, false)
		if e != nil {
			t.Fatal(e)
		}
		rw, e := a.regions(ctx, 1, r, nil)
		if e != nil {
			t.Fatal(e)
		}
		if !reflect.DeepEqual(cg, cw) || !reflect.DeepEqual(rg, rw) {
			t.Fatal("indexed map differs")
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.epoch++
	if a.monthViewAt(ctx, next) != nil {
		t.Fatal("stale index used after restore")
	}
}
