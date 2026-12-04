package plost

import (
	"encoding/json"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestSummaryMatchesCompleteReportWithSameRange(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "metrics.test")
	site, err := readSite(t.Context(), x.app.db, "metrics.test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	for _, event := range []struct {
		hours                  int
		visitor, session, page string
	}{
		{-24 * 105, "prior", "prior-session", "/a"}, {-36, "returning", "first", "/a"}, {-30, "returning", "old", "/a"}, {-27, "other", "yesterday", "/b"},
		{-19, "returning", "first", "/a"}, {-18, "returning", "first", "/b"},
		{-12, "returning", "second", "/a"}, {-11, "new", "third", "/b"},
	} {
		_, err := x.app.db.Exec(`INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(?,?,'pageview','metrics.test',?,?,?)`, site.ID, now.Add(time.Duration(event.hours)*time.Hour).Unix(), event.page, event.visitor, event.session)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{"period=24h&interval=hour", "period=24h&interval=hour&page=%2Fa", "period=7d&interval=day", "period=91d&interval=day", "period=91d&interval=day&page=%2Fa", "period=all&interval=month"} {
		t.Run(raw, func(t *testing.T) {
			var s Summary
			if err := json.Unmarshal(x.call(t, "GET", "/api/sites/metrics.test/summary?"+raw, nil, 200), &s); err != nil {
				t.Fatal(err)
			}
			q, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			rng, err := parseRangeAt(q, site.Timezone, time.Unix(s.AsOf, 0))
			if err != nil {
				t.Fatal(err)
			}
			if isMinuteReport(q) {
				rng.To = time.Unix(s.AsOf, 0).In(rng.From.Location())
			}
			full, err := x.app.computeReport(t.Context(), site, rng, q)
			if err != nil {
				t.Fatal(err)
			}
			if !s.Range.From.Equal(rng.From) || !s.Range.To.Equal(rng.To) || s.Overview != full.Overview || s.Previous != full.Previous || !reflect.DeepEqual(s.Series, full.Series) {
				t.Fatal("summary changed a headline metric, comparison, date range or trend")
			}
		})
	}
}

func TestHotSummaryRequiresCurrentAccess(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "private.test")
	const path = "/api/sites/private.test/summary?period=24h"
	var owner, shared Summary
	if err := json.Unmarshal(x.call(t, "GET", path, nil, 200), &owner); err != nil {
		t.Fatal(err)
	}
	var share struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(x.call(t, "POST", "/api/sites/private.test/shares", map[string]string{"name": "Private report"}, 200), &share); err != nil {
		t.Fatal(err)
	}
	sharePath := "/api/share/" + share.Token + "/summary?period=24h&interval=hour&from=last24h&to=last24h"
	if err := json.Unmarshal(x.call(t, "GET", sharePath, nil, 200), &shared); err != nil {
		t.Fatal(err)
	}
	if owner.Readonly || !shared.Readonly || !owner.ComputedAt.Equal(shared.ComputedAt) {
		t.Fatal("summary must reuse statistics but resolve each viewer separately")
	}
	x.call(t, "PUT", "/api/sites/private.test/share", map[string]bool{"enabled": false}, 200)
	x.call(t, "GET", sharePath, nil, 404)
	x.call(t, "POST", "/api/logout", nil, 200)
	x.call(t, "GET", path, nil, 401)
}

func TestSummaryRefreshCoalescesWhileReadersBusy(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "samples.test")
	a := x.app
	site, err := readSite(t.Context(), a.db, "samples.test")
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"period": {"24h"}, "page": {"/"}}
	path := "/api/sites/samples.test/summary?" + q.Encode()
	x.call(t, "GET", path, nil, 200)
	insertPageview(t, a, site.ID, "fresh", time.Now().Add(-time.Minute))
	c := &a.summaries
	c.mu.Lock()
	for k, e := range c.entries {
		e.value.ComputedAt = time.Now().Add(-summaryFresh - time.Second)
		c.entries[k] = e
	}
	c.mu.Unlock()
	// Reserve the only read connection. Returning a still-usable value must not wait for a query.
	a.rdb.SetMaxOpenConns(1)
	conn, err := a.rdb.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	a.mu.RLock()
	s, warm := a.warmSummary(site, q, false)
	a.mu.RUnlock()
	if !warm || s.Overview.Pageviews != 0 {
		t.Fatal("previous result was not immediately available during refresh")
	}
	c.mu.Lock()
	var f *summaryFlight
	for _, v := range c.flights {
		f = v
	}
	c.mu.Unlock()
	if f == nil {
		t.Fatal("stale entry did not start a new computation")
	}
	a.mu.RLock()
	_, again := a.warmSummary(site, q, false)
	a.mu.RUnlock()
	if !again {
		t.Fatal("hot concurrent request missed the cache")
	}
	c.mu.Lock()
	for _, v := range c.flights {
		if v != f {
			c.mu.Unlock()
			t.Fatal("same summary started a duplicate calculation")
		}
	}
	c.mu.Unlock()
	conn.Close()
	select {
	case <-f.done:
	case <-time.After(3 * time.Second):
		t.Fatal("summary refresh did not finish")
	}
	var updated Summary
	if err := json.Unmarshal(x.call(t, "GET", path, nil, 200), &updated); err != nil || updated.Overview.Pageviews != 1 {
		t.Fatalf("refresh lost the newly committed event: %v", err)
	}
	// As during restore, a new epoch must never expose a result from the previous database.
	a.mu.Lock()
	a.epoch++
	a.mu.Unlock()
	a.mu.RLock()
	_, warm = a.warmSummary(site, q, false)
	a.mu.RUnlock()
	if warm {
		t.Fatal("summary crossed database epochs")
	}
}

func TestSummaryKeyChangesAtSiteMidnight(t *testing.T) {
	site := Site{ID: 1, Timezone: "Asia/Tashkent"}
	q := url.Values{"period": {"today"}}
	before := time.Date(2026, 11, 6, 18, 59, 59, 0, time.UTC)
	first, _ := parseRangeAt(q, site.Timezone, before)
	next, _ := parseRangeAt(q, site.Timezone, before.Add(2*time.Second))
	if summaryKey(1, site, q, first) == summaryKey(1, site, q, next) {
		t.Fatal("yesterday's summary would be served after local midnight")
	}
}
