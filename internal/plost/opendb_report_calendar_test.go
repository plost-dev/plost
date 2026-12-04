package plost

import (
	"context"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestOpenDBCalendarStreamingKeepsDSTDistinctVisitorsAndFallback(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "calendar-stream.example")
	loc, _ := time.LoadLocation("America/New_York")
	start := time.Date(2026, 3, 7, 0, 0, 0, 0, loc)
	bounds := []time.Time{start, start.AddDate(0, 0, 1), start.AddDate(0, 0, 2), start.AddDate(0, 0, 3)}
	if bounds[2].Sub(bounds[1]) != 23*time.Hour {
		t.Fatal("fixture must span DST")
	}
	for i, v := range []struct {
		at                        time.Time
		user, hash, name, country string
	}{
		{start.Add(-time.Second), "outside", "", "pageview", "US"},
		{start, "a", "", "pageview", "US"},
		{bounds[1].Add(-time.Second), "a", "", "pageview", "US"},
		{bounds[1], "a", "", "pageview", "US"},
		{bounds[1].Add(time.Hour), "raw1", "shared", "pageview", "US"},
		{bounds[1].Add(2 * time.Hour), "raw2", "shared", "pageview", "CA"},
		{bounds[2], "a", "", "pageview", "US"},
		{bounds[2].Add(time.Hour), "event", "", "Download", "US"},
		{bounds[3], "outside", "", "pageview", "US"},
		{bounds[2].Add(time.Hour), "later-watermark", "", "pageview", "US"},
	} {
		if _, err := x.app.db.Exec("INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,country_code) VALUES(?,1,?,?,'calendar-stream.example','/',?,'s',?,?)", i+1, v.at.Unix(), v.name, v.user, v.hash, v.country); err != nil {
			t.Fatal(err)
		}
	}
	maxID := int64(9)
	r := Range{From: start, To: bounds[3], Period: "28d", maxEventID: &maxID}
	for _, q := range []url.Values{nil, {"country": {"US"}}} {
		wantPV := []int64{2, 3, 1}
		wantUV := []int64{1, 2, 1}
		if q != nil {
			wantPV[1] = 2
		}
		for _, budget := range []int64{1, 512 << 20} {
			pv, uv, err := x.app.nativeCalendarCountsWithBudget(t.Context(), 1, r, q, bounds, budget)
			if err != nil || !reflect.DeepEqual(pv, wantPV) || !reflect.DeepEqual(uv, wantUV) {
				t.Fatal("DST boundary, normalized per-day UV, filter, watermark or fallback changed", pv, uv, err)
			}
		}
	}
	// Only the first calendar bucket is clipped; r.From remains a real instant.
	r.From = start.Add(time.Hour)
	pv, uv, err := x.app.nativeCalendarCountsWithBudget(t.Context(), 1, r, nil, bounds, 512<<20)
	if err != nil || !reflect.DeepEqual(pv, []int64{1, 3, 1}) || !reflect.DeepEqual(uv, []int64{1, 2, 1}) {
		t.Fatal("partial first bucket changed", pv, uv, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := x.app.nativeCalendarCountsWithBudget(cancelled, 1, r, nil, bounds, 512<<20); err == nil {
		t.Fatal("cancelled calendar request accepted")
	}
}
