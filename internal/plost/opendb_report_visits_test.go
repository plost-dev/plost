package plost

import (
	"context"
	"errors"
	"github.com/plost-dev/plost/internal/opendb"
	"net/url"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenDBSharedVisitsAndUnorderedPageEndsPreserveTiesFiltersAndFallback(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "visits.example")
	query := "INSERT INTO events_v2(id,site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,country_code) VALUES(?,1,?,'pageview','visits.example',?,?,?,?,?)"
	for _, v := range []struct {
		id, at                             int
		path, user, session, hash, country string
	}{
		{9, 100, "/last", "u1", "s1", "", "US"}, {2, 90, "/first", "u1", "s1", "", "US"},
		{4, 90, "/tie-later", "u1", "s1", "", "US"}, {8, 100, "/tie-earlier", "u1", "s1", "", "US"},
		{3, 95, "/single", "u2", "s2", "hash-two", "CA"},
		{7, 99, "/empty-last", "u3", "", "", "US"}, {1, 89, "/empty-first", "u4", "", "", "US"},
	} {
		if _, err := x.app.db.Exec(query, v.id, v.at, v.path, v.user, v.session, v.hash, v.country); err != nil {
			t.Fatal(err)
		}
	}
	r := Range{From: time.Unix(0, 0), To: time.Unix(1000, 0), Period: "all"}
	for _, q := range []url.Values{nil, {"country": {"US"}}} {
		collectGroups := func(budget int64) ([]nativeVisitRecord, error) {
			var groups []nativeVisitRecord
			err := x.app.readNativeVisitGroupsWithBudget(t.Context(), 1, r, q, budget, func(n, first, last int64) error {
				groups = append(groups, nativeVisitRecord{n, first, last})
				return nil
			})
			sort.Slice(groups, func(i, j int) bool {
				if groups[i].first != groups[j].first {
					return groups[i].first < groups[j].first
				}
				if groups[i].last != groups[j].last {
					return groups[i].last < groups[j].last
				}
				return groups[i].count < groups[j].count
			})
			return groups, err
		}
		fallback, err := collectGroups(1)
		if err != nil {
			t.Fatal(err)
		}
		streamed, err := collectGroups(512 << 20)
		if err != nil || !reflect.DeepEqual(streamed, fallback) {
			t.Fatal("bounded session grouping changed exact min/max/count or empty session semantics", err)
		}
		stopped := errors.New("consumer stopped")
		if err := x.app.readNativeVisitGroupsWithBudget(t.Context(), 1, r, q, 512<<20, func(int64, int64, int64) error { return stopped }); !errors.Is(err, stopped) {
			t.Fatal("consumer error was lost", err)
		}
		wantEntry, wantExit, err := x.app.nativeSortedPageEnds(t.Context(), 1, r, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, budget := range []int64{1, 768 << 20} {
			entry, exit, err := x.app.nativePageEndsWithBudget(t.Context(), 1, r, q, budget)
			if err != nil || !reflect.DeepEqual(entry, wantEntry) || !reflect.DeepEqual(exit, wantExit) {
				t.Fatal("timestamp/id ordering or bounded fallback changed", err)
			}
		}
	}
	var queries atomic.Int64
	ctx := withNativeVisitCache(opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
		if strings.Contains(v.Caller, "readNativeVisitGroups") {
			queries.Add(1)
		}
	}))
	counts := make([]int64, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- x.app.nativeVisitGroups(ctx, 1, r, nil, func(n, _, _ int64) { counts[i] += n })
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if queries.Load() != 1 || counts[0] != 7 || counts[1] != 7 {
		t.Fatal("same report did not share exact groups", queries.Load(), counts)
	}
	var filtered int64
	if err := x.app.nativeVisitGroups(ctx, 1, r, url.Values{"country": {"US"}}, func(n, _, _ int64) { filtered += n }); err != nil || filtered != 6 || queries.Load() != 2 {
		t.Fatal("filter groups reused incorrectly", filtered, err)
	}
	maxID := int64(3)
	limited := r
	limited.maxEventID = &maxID
	var bounded int64
	if err := x.app.nativeVisitGroups(ctx, 1, limited, nil, func(n, _, _ int64) { bounded += n }); err != nil || bounded != 3 || queries.Load() != 3 {
		t.Fatal("event watermark reused incorrectly", bounded, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := x.app.nativeVisitGroups(cancelled, 1, r, nil, func(int64, int64, int64) {}); err == nil {
		t.Fatal("cancelled cached request accepted")
	}
	// Priming must share one exact result, join its producer, and release a
	// single-slot reader pool on both success and cancellation.
	x.app.rdb.SetMaxOpenConns(1)
	primed := withNativeVisitCache(t.Context())
	cleanup, err := x.app.primeNativeVisitCache(primed, 1, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	var primedCount int64
	err = x.app.nativeVisitGroups(primed, 1, r, nil, func(n, _, _ int64) { primedCount += n })
	cleanup()
	if err != nil || primedCount != 7 {
		t.Fatal("primed groups changed", err)
	}
	cancelledPrime, cancelPrime := context.WithCancel(withNativeVisitCache(t.Context()))
	cancelPrime()
	cleanup, err = x.app.primeNativeVisitCache(cancelledPrime, 1, r, nil)
	cleanup()
	if err == nil {
		t.Fatal("cancelled prime accepted")
	}
	if err := x.app.rdb.PingContext(t.Context()); err != nil {
		t.Fatal("priming retained reader", err)
	}

}
