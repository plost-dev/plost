package plost

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

func TestOpenDBHistorySnapshotHTTP(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "late.example")
	x.addSite(t, "other.example")
	a := x.app
	at := time.Now().Add(-2 * time.Minute).Unix()
	insert := func(n int) {
		t.Helper()
		u := fmt.Sprintf("visitor-number-%d", n)
		if err := a.persistBatch([]*ingest{{epoch: a.epoch, event: Event{SiteID: 1, At: at, Name: "pageview", Hostname: "late.example", Path: "/", UserID: u, SessionID: u, SessionVisitor: u, Country: "US", Device: "Desktop", Props: "{}"}}}); err != nil {
			t.Fatal(err)
		}
	}
	const base = "/api/sites/late.example"
	const query = "period=all&interval=day"
	summary := func() Summary {
		t.Helper()
		var s Summary
		if e := json.Unmarshal(x.call(t, "GET", base+"/summary?"+query, nil, 200), &s); e != nil {
			t.Fatal(e)
		}
		if s.Snapshot == "" {
			t.Fatal("missing event boundary")
		}
		return s
	}
	url := func(s Summary) string {
		return fmt.Sprintf("/parts?%s&asOf=%d&parts=devices,countries,pageVisitors,heatmap", query, s.AsOf)
	}
	check := func(path string, want int64) {
		t.Helper()
		var p struct {
			Devices, Countries []Row
			Details            struct {
				PageVisitors []Row
				Heatmap      []Row
			}
		}
		if e := json.Unmarshal(x.call(t, "GET", path, nil, 200), &p); e != nil {
			t.Fatal(e)
		}
		for _, rows := range [][]Row{p.Devices, p.Countries, p.Details.PageVisitors, p.Details.Heatmap} {
			if len(rows) != 1 || rows[0].Value != want {
				t.Fatalf("wrong generation: %v, want %d", rows, want)
			}
		}
	}
	insert(1)
	first := summary()
	if first.Overview.Visitors != 1 {
		t.Fatal("baseline")
	}
	insert(2)
	firstURL := url(first) + "&snapshot=" + first.Snapshot
	check(base+url(first), 1)
	check(base+firstURL, 1)
	x.call(t, "GET", "/api/sites/other.example"+firstURL, nil, 409)
	x.call(t, "GET", base+firstURL+"&country=US", nil, 409)
	x.call(t, "GET", base+firstURL+"&snapshot="+first.Snapshot, nil, 409)
	x.call(t, "GET", base+url(first)+"&snapshot="+randomHex(16), nil, 409)
	var share struct{ Token string }
	if e := json.Unmarshal(x.call(t, "POST", base+"/shares", map[string]string{"name": "Test"}, 200), &share); e != nil {
		t.Fatal(e)
	}
	shared := "/api/share/" + share.Token + firstURL
	check(shared, 1)
	x.call(t, "PUT", base+"/share", map[string]bool{"enabled": false}, 200)
	x.call(t, "GET", shared, nil, 404)
	a.summaries.mu.Lock()
	clear(a.summaries.entries)
	a.summaries.mu.Unlock()
	check(base+firstURL, 1)
	next := summary()
	if next.Snapshot == first.Snapshot || next.Overview.Visitors != 2 {
		t.Fatal("new summary missed late arrival")
	}
	check(base+url(next)+"&snapshot="+next.Snapshot, 2)
	check(base+firstURL, 1)
	if _, e := a.deleteEventBatch(t.Context(), a.epoch, 64, "site_id=?", 1); e != nil {
		t.Fatal(e)
	}
	x.call(t, "GET", base+firstURL, nil, 409)
	if got := summary().Overview.Visitors; got != 0 {
		t.Fatalf("after delete: %d", got)
	}
}

func TestHistorySnapshotSameSecondAndEviction(t *testing.T) {
	var s historySnapshots
	var id int64 = 2
	v := Summary{AsOf: 120, Range: Range{maxEventID: &id}}
	s.remember("key", &v)
	old := v.Snapshot
	id++
	s.remember("key", &v)
	if _, err := s.find("key", 120, ""); err == nil {
		t.Fatal("ambiguous second accepted")
	}
	if got, err := s.find("key", 120, old); err != nil || got == nil || *got != 2 {
		t.Fatal("original watermark lost")
	}
	if _, err := s.find("key", 121, old); err == nil {
		t.Fatal("wrong cutoff accepted")
	}
	for range len(s.entries) {
		s.remember("key", &v)
	}
	if _, err := s.find("key", 120, old); err == nil {
		t.Fatal("evicted watermark accepted")
	}
	var restarted historySnapshots
	if _, err := restarted.find("key", 120, v.Snapshot); err == nil {
		t.Fatal("watermark survived restart")
	}
}
