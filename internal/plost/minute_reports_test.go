package plost

import (
	"encoding/json"
	"fmt"
	"net/url"
	"testing"
	"time"
)

func TestMinuteReportsKeepIdleSitesReadyWithBoundedWork(t *testing.T) {
	x := newTestApp(t)
	a := x.app
	now := time.Now().Truncate(time.Minute)
	for i := 0; i <= minuteReportSiteLimit; i++ {
		name := fmt.Sprintf("minute-%02d.test", i)
		_, err := a.db.Exec("INSERT INTO sites(domain,name,created_at) VALUES(?,?,?)", name, name, now.Unix())
		if err != nil {
			t.Fatal(err)
		}
	}
	all, err := a.minuteReportSites(t.Context())
	if err != nil || len(all) != minuteReportSiteLimit {
		t.Fatalf("startup candidates %d: %v", len(all), err)
	}
	last, err := readSite(t.Context(), a.db, fmt.Sprintf("minute-%02d.test", minuteReportSiteLimit))
	if err != nil {
		t.Fatal(err)
	}
	insertPageview(t, a, last.ID, "warm", now.Add(-time.Hour))
	all, err = a.minuteReportSites(t.Context())
	if err != nil || all[0].ID != last.ID {
		t.Fatalf("startup traffic order: %v", err)
	}
	first := all[1]
	q := url.Values{"period": {"24h"}, "interval": {"hour"}}
	a.mu.RLock()
	a.lookupSummary(first, q)
	a.mu.RUnlock()
	sites, err := a.minuteReportSites(t.Context())
	if err != nil || sites[0].ID != first.ID {
		t.Fatalf("view priority: %v", err)
	}

	jobs := make(chan minuteReportWork, minuteReportSiteLimit)
	a.precomputeMinute(t.Context(), now, jobs)
	if len(jobs) != minuteReportSiteLimit {
		t.Fatalf("got %d ranking tasks", len(jobs))
	}
	for len(jobs) > 0 {
		<-jobs
	}
	insertPageview(t, a, last.ID, "new", now.Add(10*time.Second))
	next := now.Add(time.Minute)
	a.precomputeMinute(t.Context(), next, jobs)
	found := false
	for len(jobs) > 0 {
		work := <-jobs
		if work.summary.AsOf != next.Unix() {
			t.Fatal("next generation did not advance for an idle site")
		}
		if work.site.ID == last.ID {
			found = true
			if work.summary.Overview.Pageviews != 2 {
				t.Fatal("next generation did not include the new event")
			}
		}
	}
	if !found {
		t.Fatal("idle site was dropped")
	}
	a.summaries.mu.Lock()
	defer a.summaries.mu.Unlock()
	if len(a.summaries.viewed) != 1 || a.summaries.viewed[0] != first.ID {
		t.Fatal("background work changed the viewed sites")
	}
}

func TestMinuteSnapshotsFreezeIntervalAndLateArrivals(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "boundary.test")
	a := x.app
	site, err := readSite(t.Context(), a.db, "boundary.test")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Truncate(time.Minute)
	insertPageview(t, a, site.ID, "inside", at.Add(-time.Second))
	insertPageview(t, a, site.ID, "boundary", at)
	var s Summary
	if err = json.Unmarshal(x.call(t, "GET", "/api/sites/boundary.test/summary?period=24h&interval=hour", nil, 200), &s); err != nil {
		t.Fatal(err)
	}
	if s.AsOf != at.Unix() || s.Range.To.Unix() != at.Unix() || s.Range.From.Unix() != at.Add(-24*time.Hour).Unix() || s.Overview.Pageviews != 1 {
		t.Fatalf("incorrect minute interval: %+v", s)
	}
	insertPageview(t, a, site.ID, "late", at.Add(-time.Second))
	path := fmt.Sprintf("/api/sites/boundary.test/parts?period=24h&interval=hour&asOf=%d&parts=devices,titles,heatmap,properties", s.AsOf)
	var result struct{ Devices []Row }
	if err = json.Unmarshal(x.call(t, "GET", path, nil, 200), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Devices) != 1 || result.Devices[0].Value != 1 {
		t.Fatalf("late arrival changed a published snapshot: %+v", result.Devices)
	}
}
