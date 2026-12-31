package plost

import (
	"context"
	"errors"
	"net/url"
	"testing"
	"testing/synctest"
	"time"
)

func flightUpdate(kind historyKind, site, id int64) *historyUpdate {
	return &historyUpdate{kind: kind, next: historyCheckpoint{site: site, zone: "UTC", rng: Range{From: time.Unix(0, 0).UTC(), To: time.Unix(300, 0).UTC(), Period: "all", maxEventID: &id}}}
}

func TestConcurrentHistoryCalendar(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := new(App)
		h := flightUpdate(historyFull, 1, 12)
		finish, err := a.history.beginCalendar(t.Context(), h)
		if err != nil || finish == nil {
			t.Fatal("missing leader", err)
		}
		canceled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, e := a.history.beginCalendar(canceled, flightUpdate(historySummary, 1, 12)); !errors.Is(e, context.Canceled) {
			t.Fatal(e)
		}
		for _, other := range []*historyUpdate{flightUpdate(historySummary, 2, 12), flightUpdate(historySummary, 1, 11), flightUpdate(historyParts, 1, 12)} {
			if f, err := a.history.beginCalendar(t.Context(), other); f != nil || err != nil {
				t.Fatal("different scope blocked", err)
			}
		}
		done := make(chan *historyUpdate, 1)
		go func() {
			_, s, e := a.startHistory(t.Context(), 1, h.next.rng, url.Values{"period": {"all"}}, historySummary)
			if e != nil {
				t.Error(e)
			}
			done <- s
		}()
		synctest.Wait()
		if len(done) != 0 {
			t.Fatal("duplicate scan instead of waiting")
		}
		h.ready = true
		h.next.totals = Overview{Pageviews: 6, Visits: 2, Duration: 30, BounceRate: 1}
		h.next.points = []Point{{Pageviews: 6, Visits: 2, Duration: 30, BounceRate: 1}}
		h.next.panels = Report{Pages: []Row{{Name: "private", Value: 6}}}
		finish()
		s := <-done
		if s == nil || !s.ready || s.next.totals != h.next.totals || len(s.next.panels.Pages) != 0 {
			t.Fatal("bad shared calendar")
		}
		_, points := s.calendar()
		points[0].Pageviews = 0
		if h.next.points[0].Pageviews != 6 || h.next.points[0].Duration != 30 {
			t.Fatal("raw counts mutated")
		}
	})
}
func TestCalendarInvalidatedWhileWaiting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := new(App)
		h := flightUpdate(historyFull, 1, 4)
		finish, _ := a.history.beginCalendar(t.Context(), h)
		done := make(chan error, 1)
		go func() {
			_, err := a.history.beginCalendar(t.Context(), flightUpdate(historySummary, 1, 5))
			done <- err
		}()
		synctest.Wait()
		a.clearHistorySnapshots()
		if err := <-done; err == nil {
			t.Fatal("stale calendar")
		}
		h.ready = true
		h.next.points = []Point{{Pageviews: 1}}
		finish()
		if a.history.summary != nil {
			t.Fatal("old worker republished its calendar")
		}
	})
}
func TestReportWorkerCannotReplaceNewGeneration(t *testing.T) {
	a := new(App)
	key := "report"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	old := &reportFlight{cancel: cancel, done: make(chan struct{}), report: Report{Overview: Overview{Pageviews: 42}}}
	a.reports.flights = map[string]*reportFlight{key: old}
	a.reports.entries = map[string]reportEntry{key: {report: old.report}}
	a.clearHistorySnapshots()
	if ctx.Err() == nil {
		t.Fatal("invalidated worker still running")
	}
	current := &reportFlight{done: make(chan struct{}), report: Report{Overview: Overview{Pageviews: 7}}}
	a.reports.flights[key] = current
	a.finishReport(key, old)
	<-old.done
	var conflict *apiError
	if !errors.As(old.err, &conflict) || conflict.status != 409 || old.report.Overview.Pageviews != 0 || a.reports.flights[key] != current || len(a.reports.entries) != 0 {
		t.Fatal("invalidated report was served or replaced new work")
	}
	a.finishReport(key, current)
	if a.reports.entries[key].report.Overview.Pageviews != 7 {
		t.Fatal("new report missing")
	}
}

func TestPruneInvalidatesRunningReport(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "example.com")
	a := x.app
	site, err := readSite(t.Context(), a.db, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	insertPageview(t, a, site.ID, "removed", now.Add(-2*time.Hour))
	insertPageview(t, a, site.ID, "kept", now.Add(-time.Minute))
	q := url.Values{"period": {"all"}, "ui": {"1"}}
	r, err := parseRangeAt(q, site.Timezone, now)
	if err != nil {
		t.Fatal(err)
	}
	// Hold the only reader so the job is definitely in flight when the writer commits.
	a.rdb.SetMaxOpenConns(1)
	reader, err := a.rdb.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	before := a.rdb.Stats().WaitCount
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		a.mu.RLock()
		defer a.mu.RUnlock()
		_, err := a.cachedReport(ctx, site, r, q)
		done <- err
	}()
	for a.rdb.Stats().WaitCount == before {
		select {
		case err := <-done:
			t.Fatal("report ended before pruning", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	if n, err := a.deleteEventBatch(ctx, a.epoch, 64, "timestamp<?", now.Add(-time.Hour).Unix()); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	select {
	case err := <-done:
		var conflict *apiError
		if !errors.As(err, &conflict) || conflict.status != 409 {
			t.Fatalf("invalidated report: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("pruned request was not canceled")
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	current, err := a.cachedReport(ctx, site, r, q)
	if err != nil || current.Overview.Pageviews != 1 || current.Overview.Visitors != 1 || current.Overview.Visits != 1 {
		t.Fatal(current.Overview, err)
	}
}
