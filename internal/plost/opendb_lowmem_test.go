package plost

import (
	"crypto/sha256"
	"fmt"
	"math"
	"net/url"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

func TestAdaptiveNativeAndMonthIndexBudgets(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	cases := []struct {
		limit      int64
		wantQuery  int64
		wantMIndex int64
	}{
		{math.MaxInt64, 64 << 20, 32 << 20},
		{64 << 20, 16 << 20, 16 << 20},
		{128 << 20, 16 << 20, 32 << 20},
		{256 << 20, 32 << 20, 64 << 20},
		{512 << 20, 64 << 20, 128 << 20},
		{1024 << 20, 64 << 20, 128 << 20},
	}

	for _, tc := range cases {
		debug.SetMemoryLimit(tc.limit)
		if got := nativeQueryBudget(); got != tc.wantQuery {
			t.Fatalf("limit=%d nativeQueryBudget=%d, want %d", tc.limit, got, tc.wantQuery)
		}
		if got := monthIndexBudget(); got != tc.wantMIndex {
			t.Fatalf("limit=%d monthIndexBudget=%d, want %d", tc.limit, got, tc.wantMIndex)
		}
	}
}

func TestNativeChannelsBudgetFallbackMatchesInMemory(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "channels.example")

	insert := "INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,referrer_source,utm_medium,user_id,session_id,session_visitor_id) VALUES(?,1,100,'pageview','channels.example','/',?,?,?,?,?)"
	rows := []struct {
		id                     int
		source, medium         string
		user, session, visitor string
	}{
		{1, "", "", "u1", "s1", "v1"},
		{2, "", "", "u1", "s1", "v1"},
		{3, "chatgpt.com", "", "u-ai-1", "s2", ""},
		{4, "chatgpt.com", "", "u-ai-1", "s2", ""},
		{5, "perplexity.ai", "", "u2", "s3", "v2"},
		{6, "newsletter", "email", "u3", "s4", "v3"},
	}
	for _, row := range rows {
		if _, err := x.app.db.Exec(insert, row.id, row.source, row.medium, row.user, row.session, row.visitor); err != nil {
			t.Fatal(err)
		}
	}

	r := Range{From: time.Unix(0, 0), To: time.Unix(1000, 0), Period: "all"}
	inMemCh, inMemAI, err := x.app.nativeChannelsWithBudget(t.Context(), 1, r, nil, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	sqlCh, sqlAI, err := x.app.nativeChannelsWithBudget(t.Context(), 1, r, nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(inMemCh, sqlCh) {
		t.Fatalf("channels mismatch: inMem=%+v sql=%+v", inMemCh, sqlCh)
	}
	if !reflect.DeepEqual(inMemAI, sqlAI) {
		t.Fatalf("aiSources mismatch: inMem=%+v sql=%+v", inMemAI, sqlAI)
	}
	if len(sqlCh) < 3 || len(sqlAI) != 2 {
		t.Fatalf("unexpected row counts: channels=%+v ai=%+v", sqlCh, sqlAI)
	}
}

func TestNativeVisitCacheOverflowFallbackAvoidsPrimeRescan(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "visits.example")

	insert := "INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,1,?,'pageview','visits.example','/',?,?,?)"
	for _, row := range []struct {
		id, at  int
		session string
	}{
		{1, 10, "s1"}, {2, 20, "s1"},
		{3, 15, "s2"},
		{4, 30, "s3"}, {5, 40, "s3"}, {6, 35, "s3"},
		{7, 50, "s4"},
		{8, 60, "s5"},
	} {
		if _, err := x.app.db.Exec(insert, row.id, row.at, "u-"+row.session, row.session, "v-"+row.session); err != nil {
			t.Fatal(err)
		}
	}

	prevLimit := readVisitCacheLimit
	readVisitCacheLimit = func() int { return 3 }
	defer func() { readVisitCacheLimit = prevLimit }()

	var queries atomic.Int64
	ctx := withNativeVisitCache(opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "readNativeVisitGroups") {
			queries.Add(1)
		}
	}))
	r := Range{From: time.Unix(0, 0), To: time.Unix(1000, 0), Period: "all"}

	cleanup, err := x.app.primeNativeVisitCache(ctx, 1, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []nativeVisitRecord
	if err := x.app.nativeVisitGroups(ctx, 1, r, nil, func(n, first, last int64) {
		got = append(got, nativeVisitRecord{n, first, last})
	}); err != nil {
		cleanup()
		t.Fatal(err)
	}
	cleanup()
	if qCount := queries.Load(); qCount != 2 {
		t.Fatalf("expected 1 prime scan + 1 consumer fallback scan, got %d queries", qCount)
	}
	var want []nativeVisitRecord
	if err := x.app.readNativeVisitGroups(t.Context(), 1, r, nil, func(n, first, last int64) error {
		want = append(want, nativeVisitRecord{n, first, last})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	sortRecs := func(recs []nativeVisitRecord) {
		sort.Slice(recs, func(i, j int) bool {
			if recs[i].first != recs[j].first {
				return recs[i].first < recs[j].first
			}
			return recs[i].last < recs[j].last
		})
	}
	sortRecs(got)
	sortRecs(want)
	if len(got) != 5 || !reflect.DeepEqual(got, want) {
		t.Fatalf("overflow fallback mismatch: got=%+v want=%+v", got, want)
	}
}

func TestHandlerDoesNotPrewarmMonthIndex(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "lazy.example")
	x.event(t, "lazy.example", "visitor-lazy-123", "/home")

	_ = x.app.Handler()

	startDidNotRun := false
	x.app.monthIndex.start.Do(func() { startDidNotRun = true })
	if !startDidNotRun {
		t.Fatal("expected Handler() not to start maintainMonthIndex")
	}
	if x.app.monthIndex.view.Load() != nil {
		t.Fatal("expected monthIndex view to remain nil after Handler()")
	}
}

func TestMinuteReportSitesOpenDBAvoidsCorrelatedSubquery(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "single.example")

	var singleObs []opendb.QueryObservation
	obsSingle := opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "minuteReportSites") {
			singleObs = append(singleObs, v)
		}
	})
	sites, err := x.app.minuteReportSites(obsSingle)
	if err != nil || len(sites) != 1 || sites[0].Domain != "single.example" {
		t.Fatalf("single site got %+v err=%v", sites, err)
	}
	sitesHash := fmt.Sprintf("%x", sha256.Sum256([]byte("SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY id")))
	if len(singleObs) != 1 || singleObs[0].SHA256 != sitesHash || singleObs[0].Failed {
		t.Fatalf("expected only sites query for single-site OpenDB, got %+v", singleObs)
	}

	now := time.Now().Truncate(time.Minute)
	for i := 0; i <= minuteReportSiteLimit; i++ {
		name := fmt.Sprintf("multi-%02d.example", i)
		if _, err := x.app.db.Exec("INSERT INTO sites(domain,name,created_at) VALUES(?,?,?)", name, name, now.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	target, err := readSite(t.Context(), x.app.db, fmt.Sprintf("multi-%02d.example", minuteReportSiteLimit))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x.app.db.Exec("INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,?,'pageview',?,'/','u1','s1')", target.ID, now.Unix(), target.Domain); err != nil {
		t.Fatal(err)
	}

	groupByHash := fmt.Sprintf("%x", sha256.Sum256([]byte("SELECT site_id,max(timestamp) FROM events_v2 GROUP BY site_id")))
	var multiObs []opendb.QueryObservation
	sawGroupBy := false
	obsMulti := opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "minuteReportSites") {
			multiObs = append(multiObs, v)
			if v.SHA256 == groupByHash && !v.Failed {
				sawGroupBy = true
			}
		}
	})
	sites, err = x.app.minuteReportSites(obsMulti)
	if err != nil || len(sites) != minuteReportSiteLimit {
		t.Fatalf("multi sites len=%d err=%v", len(sites), err)
	}
	if !sawGroupBy || len(multiObs) != 2 {
		t.Fatalf("expected sites + GROUP BY site_id queries, got %+v", multiObs)
	}
	if sites[0].ID != target.ID {
		t.Fatalf("expected active site %d first, got %d", target.ID, sites[0].ID)
	}

	firstIdle := sites[1]
	x.app.mu.RLock()
	x.app.lookupSummary(firstIdle, url.Values{"period": {"24h"}, "interval": {"hour"}})
	x.app.mu.RUnlock()
	sites, err = x.app.minuteReportSites(obsMulti)
	if err != nil || sites[0].ID != firstIdle.ID || sites[1].ID != target.ID {
		t.Fatalf("expected viewed site %d first then active %d, got %+v err=%v", firstIdle.ID, target.ID, sites, err)
	}
}

func TestVisitorsOpenDBMatchesSemanticsWithoutCorrelatedSubqueries(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "visitors.example")

	now := time.Now().Unix()
	insert := "INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,referrer_source,country_code,browser,os,device,screen,language,user_id,session_id) VALUES(?,1,?,?, 'visitors.example', ?,?,?,?,?,?,?,?,?,?)"
	rows := []struct {
		id, at                                                    int64
		name, path, src, country, browser, osName, dev, scr, lang string
		uid, sid                                                  string
	}{
		// u1: older event + two equal-timestamp latest events (id=20 must win tie over id=10) + non-pageview event
		{5, now - 120, "pageview", "/start", "google.com", "US", "Chrome", "macOS", "Desktop", "1920x1080", "en", "u1", "s1"},
		{10, now - 30, "pageview", "/old-tie", "bing.com", "CA", "Firefox", "Linux", "Desktop", "1280x720", "fr", "u1", "s1"},
		{20, now - 30, "Outbound Link: Click", "/winner-tie", "chatgpt.com", "JP", "Safari", "iOS", "Mobile", "390x844", "ja", "u1", "s2"},
		// u2: newer user, single pageview
		{30, now - 10, "pageview", "/pricing", "direct", "DE", "Edge", "Windows", "Desktop", "2560x1440", "de", "u2", "s3"},
		// Outside window: must not be included in 1800s window
		{1, now - 7200, "pageview", "/expired", "direct", "FR", "Chrome", "Linux", "Desktop", "1920x1080", "fr", "u3", "s0"},
	}
	for _, r := range rows {
		if _, err := x.app.db.Exec(insert, r.id, r.at, r.name, r.path, r.src, r.country, r.browser, r.osName, r.dev, r.scr, r.lang, r.uid, r.sid); err != nil {
			t.Fatal(err)
		}
	}

	groupHash := fmt.Sprintf("%x", sha256.Sum256([]byte("SELECT user_id,min(timestamp),max(timestamp),count(*),count(DISTINCT session_id) FROM events_v2 WHERE site_id=? AND timestamp>=? GROUP BY user_id ORDER BY 3 DESC,1 LIMIT 200")))
	detailPrefixHash := fmt.Sprintf("%x", sha256.Sum256([]byte("SELECT user_id,timestamp,id,name,pathname,referrer_source,country_code,browser,os,device,screen,language FROM events_v2 WHERE site_id=? AND timestamp>=? AND user_id IN (?,?)")))
	var obs []opendb.QueryObservation
	ctx := opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "recentVisitorsOpenDB") {
			obs = append(obs, v)
		}
	})

	list, err := x.app.recentVisitorsOpenDB(ctx, 1, now-1800, now-300)
	if err != nil {
		t.Fatal(err)
	}
	if len(obs) != 2 || obs[0].SHA256 != groupHash || obs[1].SHA256 != detailPrefixHash || obs[0].Failed || obs[1].Failed {
		t.Fatalf("expected exactly 2 fast-path queries, got %+v", obs)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 visitors, got %+v", list)
	}
	if list[0].ID != "u2" || list[1].ID != "u1" {
		t.Fatalf("unexpected visitor order: %+v", list)
	}
	u1 := list[1]
	if u1.Pageviews != 2 || u1.Events != 3 || u1.Visits != 2 || u1.DurationSec != 90 || !u1.Active {
		t.Fatalf("u1 metrics mismatch: %+v", u1)
	}
	if u1.Pathname != "/winner-tie" || u1.Source != "chatgpt.com" || u1.Country != "JP" || u1.Browser != "Safari" || u1.OS != "iOS" || u1.Device != "Mobile" || u1.Screen != "390x844" || u1.Language != "ja" {
		t.Fatalf("u1 latest tie-break mismatch: %+v", u1)
	}
	wantPages := []string{"/old-tie", "/start", "/winner-tie"}
	if !reflect.DeepEqual(u1.Pages, wantPages) {
		t.Fatalf("u1 pages=%+v, want %+v", u1.Pages, wantPages)
	}
}

func TestTelemetryCacheDebouncesSettingsWritesAndPersistsOnFlush(t *testing.T) {
	x := newNativeTestApp(t)
	x.enablePlugins(t, "vitals", "bots")
	x.setup(t)
	x.addSite(t, "cache-flush.example")

	site, err := readSite(t.Context(), x.app.db, "cache-flush.example")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	lcp := 1234.5
	ttfb := 210.0
	for i := 0; i < 3; i++ {
		if err := x.app.recordVitalSample(t.Context(), site.ID, vitalSample{
			At:      now - int64(i),
			Path:    fmt.Sprintf("/page-%d", i),
			Country: "US",
			Device:  "Desktop",
			LCP:     &lcp,
			TTFB:    &ttfb,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.app.recordAIBotHits(t.Context(), site.ID, []aiBotHitInput{
		{
			At:           now - 5,
			Bot:          "GPTBot",
			Vendor:       "OpenAI",
			Category:     "training",
			Path:         "/docs",
			Status:       200,
			Verification: "verified",
		},
		{
			At:           now,
			Bot:          "ClaudeBot",
			Vendor:       "Anthropic",
			Category:     "search",
			Path:         "/pricing",
			Status:       200,
			Verification: "unverified",
		},
	}); err != nil {
		t.Fatal(err)
	}

	if samples := x.app.loadVitalsSamples(t.Context(), site.ID); len(samples) != 3 {
		t.Fatalf("expected 3 cached vital samples immediately, got %d", len(samples))
	}
	if st := x.app.loadAIBotState(t.Context(), site.ID); len(st.Buckets) != 2 || len(st.Recent) != 2 {
		t.Fatalf("expected 2 cached AI bot buckets and 2 recent samples immediately, got %+v", st)
	}

	if raw := x.app.setting(t.Context(), siteVitalsKey(site.ID), ""); raw != "" {
		t.Fatalf("expected site_vitals not written to DB before flush, got %q", raw)
	}
	if raw := x.app.setting(t.Context(), siteAIBotsKey(site.ID), ""); raw != "" {
		t.Fatalf("expected site_ai_bots not written to DB before flush, got %q", raw)
	}

	x.app.flushVitals(t.Context())
	x.app.flushAIBots(t.Context())

	if raw := x.app.setting(t.Context(), siteVitalsKey(site.ID), ""); raw == "" {
		t.Fatal("expected site_vitals persisted to DB after flushVitals")
	}
	if raw := x.app.setting(t.Context(), siteAIBotsKey(site.ID), ""); raw == "" {
		t.Fatal("expected site_ai_bots persisted to DB after flushAIBots")
	}

	x.app.vitalsMu.Lock()
	clear(x.app.vitalsCache)
	x.app.vitalsMu.Unlock()
	x.app.aiBotsMu.Lock()
	clear(x.app.aiBotsCache)
	x.app.aiBotsMu.Unlock()

	if samples := x.app.loadVitalsSamples(t.Context(), site.ID); len(samples) != 3 {
		t.Fatalf("expected 3 reloaded vital samples after clearing cache, got %d", len(samples))
	}
	if st := x.app.loadAIBotState(t.Context(), site.ID); len(st.Buckets) != 2 || len(st.Recent) != 2 {
		t.Fatalf("expected 2 reloaded AI bot buckets and 2 recent samples after clearing cache, got %+v", st)
	}

	x.app.deleteSiteVitals(t.Context(), site.ID)
	x.app.deleteSiteAIBots(t.Context(), site.ID)
	if samples := x.app.loadVitalsSamples(t.Context(), site.ID); len(samples) != 0 {
		t.Fatalf("expected 0 vital samples after delete, got %d", len(samples))
	}
	if st := x.app.loadAIBotState(t.Context(), site.ID); len(st.Buckets) != 0 || len(st.Recent) != 0 {
		t.Fatalf("expected empty AI bot state after delete, got %+v", st)
	}
	if raw := x.app.setting(t.Context(), siteVitalsKey(site.ID), ""); raw != "" {
		t.Fatalf("expected site_vitals row removed after delete, got %q", raw)
	}
	if raw := x.app.setting(t.Context(), siteAIBotsKey(site.ID), ""); raw != "" {
		t.Fatalf("expected site_ai_bots row removed after delete, got %q", raw)
	}
}

func TestOpenDBReadSnapshotConcurrentWithActiveWAL(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "wal-snap.example")

	site, err := readSite(t.Context(), x.app.db, "wal-snap.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	const initialRows = 40
	for i := 1; i <= initialRows; i++ {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(?,?,?,'pageview',?,'/',?,?)",
			i, site.ID, now-int64(i), site.Domain, fmt.Sprintf("u-%d", i), fmt.Sprintf("s-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				var cnt int
				if err := x.app.rdb.QueryRowContext(
					t.Context(),
					"SELECT count(*) FROM events_v2 WHERE site_id=?",
					site.ID,
				).Scan(&cnt); err != nil {
					errCh <- err
					return
				}
				if cnt < initialRows {
					errCh <- fmt.Errorf("expected at least %d rows from rdb snapshot, got %d", initialRows, cnt)
					return
				}
			}
		}()
	}
	for i := initialRows + 1; i <= initialRows+30; i++ {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(?,?,?,'pageview',?,'/',?,?)",
			i, site.ID, now, site.Domain, fmt.Sprintf("u-%d", i), fmt.Sprintf("s-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	var finalCount int
	if err := x.app.rdb.QueryRowContext(
		t.Context(),
		"SELECT count(*) FROM events_v2 WHERE site_id=?",
		site.ID,
	).Scan(&finalCount); err != nil {
		t.Fatal(err)
	}
	if finalCount != initialRows+30 {
		t.Fatalf("expected %d total rows in rdb after active WAL writes, got %d", initialRows+30, finalCount)
	}
}

func TestOpenDBConfigureSetsNormalSyncAndBoundedWAL(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)

	var syncVal, autoCheckpoint int
	if err := x.app.db.QueryRowContext(t.Context(), "PRAGMA synchronous").Scan(&syncVal); err != nil {
		t.Fatal(err)
	}
	if syncVal != 1 {
		t.Fatalf("expected PRAGMA synchronous=1 (NORMAL), got %d", syncVal)
	}
	if err := x.app.db.QueryRowContext(t.Context(), "PRAGMA wal_autocheckpoint").Scan(&autoCheckpoint); err != nil {
		t.Fatal(err)
	}
	if autoCheckpoint != 4096 {
		t.Fatalf("expected PRAGMA wal_autocheckpoint=4096 (16 MiB), got %d", autoCheckpoint)
	}
}
