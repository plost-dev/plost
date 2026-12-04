package plost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestMinuteRankingsUsePublishedGenerationAndCurrentPermissions(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "rank.test")
	a := x.app
	site, err := readSite(t.Context(), a.db, "rank.test")
	if err != nil {
		t.Fatal(err)
	}
	// An actual completed minute with a stable cutoff, independent of the test's wall clock.
	at := time.Date(2023, time.January, 12, 8, 17, 0, 0, time.UTC)
	query := url.Values{"period": {"24h"}, "interval": {"hour"}}
	publish := func(end time.Time) Summary {
		t.Helper()
		rng, err := parseRangeAt(query, site.Timezone, end)
		if err != nil {
			t.Fatal(err)
		}
		a.mu.RLock()
		defer a.mu.RUnlock()
		s, err := a.computeSummary(t.Context(), site, rng, query, end)
		if err != nil {
			t.Fatal(err)
		}
		a.prepareDefaultReportParts(site, s)
		return s
	}
	add := func(country, visitor string) {
		t.Helper()
		_, err := a.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,referrer_source,country_code,browser) VALUES(?,?,'pageview','rank.test','/rank',?,?,'search',?,'Chrome')", site.ID, at.Add(-time.Minute).Unix(), visitor, visitor, country)
		if err != nil {
			t.Fatal(err)
		}
	}
	add("US", "first")
	s := publish(at)
	a.mu.RLock()
	a.warmDefaultReportParts(t.Context(), site, s)
	ready := a.defaultReportParts(site, s.AsOf)
	a.mu.RUnlock()
	ready.mu.Lock()
	for _, name := range minuteRankingNames {
		if f := ready.fields[name]; f == nil || f.err != nil {
			ready.mu.Unlock()
			t.Fatalf("published generation failed to warm %s", name)
		}
	}
	ready.mu.Unlock()
	// A late import allows a cached answer to be distinguished from a new scan.
	add("CA", "second")
	next := publish(at.Add(time.Minute))
	publish(at.Add(2 * time.Minute))
	base := "/api/sites/rank.test/parts"
	q := fmt.Sprintf("?period=24h&interval=hour&asOf=%d&parts=", s.AsOf)
	raw := decodePartFields(t, x.call(t, "GET", base+q+"map,sources,pageVisitors,browsers", nil, 200))
	details := decodePartFields(t, raw["details"])
	for key, v := range map[string]json.RawMessage{"countries": raw["countries"], "sources": raw["sources"], "browsers": raw["browsers"], "pageVisitors": details["pageVisitors"]} {
		var rows []Row
		if json.Unmarshal(v, &rows) != nil || len(rows) != 1 || rows[0].Value != 1 {
			t.Fatalf("%s did not use its published generation, got %s", key, string(v))
		}
	}
	filtered := decodePartFields(t, x.call(t, "GET", base+q+"countries&country=CA", nil, 200))
	if string(filtered["countries"]) != `[{"name":"CA","value":1}]` {
		t.Fatal("filtered list reused the default rankings")
	}
	later := decodePartFields(t, x.call(t, "GET", fmt.Sprintf("%s?period=24h&asOf=%d&parts=countries", base, next.AsOf), nil, 200))
	var countries []Row
	if json.Unmarshal(later["countries"], &countries) != nil || len(countries) != 2 {
		t.Fatal("a new generation received previous data")
	}
	x.call(t, "POST", "/api/logout", nil, 200)
	x.call(t, "GET", base+q+"countries", nil, 401)
	a.mu.Lock()
	a.epoch++
	prior := a.defaultReportParts(site, s.AsOf)
	a.mu.Unlock()
	if prior != nil {
		t.Fatal("restore epoch reused a prior database's results")
	}
}

func TestMinuteRankingSharesForegroundWorkAndRetries(t *testing.T) {
	s := &minuteRankings{fields: make(map[string]*minuteRankingField)}
	var calls atomic.Int32
	loadCtx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := s.load(loadCtx, "sources", func(ctx context.Context) (any, error) {
			calls.Add(1)
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		done <- err
	}()
	<-started
	result := make(chan any, 1)
	go func() {
		v, _ := s.load(t.Context(), "sources", func(context.Context) (any, error) { calls.Add(1); return 17, nil })
		result <- v
	}()
	cancel()
	if <-done != context.Canceled || <-result != 17 {
		t.Fatal("a canceled request prevented another consumer from finishing")
	}
	v, err := s.load(t.Context(), "sources", func(context.Context) (any, error) { calls.Add(1); return 23, nil })
	if err != nil || v != 17 || calls.Load() != 2 {
		t.Fatal("a completed field was recomputed")
	}
}
