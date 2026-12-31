package plost

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
	"time"
)

// Opt-in because opendb_table_stats scans pages and requires a recent native library.
// Only the new temporary database created by newNativeTestApp is used.
func TestOpenDBGrowthDiagnosis(t *testing.T) {
	if os.Getenv("PLOST_GROWTH_DIAGNOSIS") != "1" {
		t.Skip("set PLOST_GROWTH_DIAGNOSIS=1 and OPENDB_TEST_LIBRARY")
	}
	if os.Getenv("OPENDB_TEST_LIBRARY") == "" {
		t.Fatal("missing OPENDB_TEST_LIBRARY")
	}
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "growth.example")
	a := x.app
	var initialPK int64
	stats := func(stage string, expected int) int64 {
		t.Helper()
		var total, wal, free, heap, overflow, pk, analytics, idx, n int64
		if err := a.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&n); err != nil || n != int64(expected) {
			t.Fatalf("%s rows=%d expected=%d err=%v", stage, n, expected, err)
		}
		if err := a.db.QueryRow("SELECT total_bytes,wal_bytes,freelist_bytes FROM opendb_storage_stats()").Scan(&total, &wal, &free); err != nil {
			t.Fatal(err)
		}
		if err := a.db.QueryRow("SELECT heap_pages,overflow_pages,pk_pages,analytics_pages,secondary_index_pages FROM opendb_table_stats() WHERE name='events_v2'").Scan(&heap, &overflow, &pk, &analytics, &idx); err != nil {
			t.Fatal(err)
		}
		t.Logf("%s rows=%d bytes=%d wal=%d free=%d pages(heap/overflow/pk/analytics/index)=%d/%d/%d/%d/%d", stage, n, total, wal, free, heap, overflow, pk, analytics, idx)
		if stage == "with_scroll" {
			initialPK = pk
		}
		if stage == "refilled" && pk > initialPK+2 {
			t.Fatalf("primary index grew on equal refill: %d -> %d", initialPK, pk)
		}
		return heap
	}
	const count = 2048
	base := time.Now().UTC().Truncate(time.Hour).Add(-100 * 24 * time.Hour)
	write := func(at time.Time, scroll bool) {
		t.Helper()
		for start := 0; start < count; start += 64 {
			var batch []*ingest
			for i := start; i < start+64; i++ {
				e := Event{
					SiteID: 1, At: at.Unix() + int64(i), Name: "pageview",
					Hostname: "growth.example", Path: "/posts/123", Title: "A test article",
					Source: "google.com", Referrer: "https://google.com/",
					UserID:         fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint("u", i/2)))),
					SessionVisitor: fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint("v", i/2)))),
					Country:        "US", Browser: "Chrome", OS: "Mac OS", Device: "Desktop",
					Language: "en-US", Screen: "1920x1080", Props: "{}", Via: "send",
				}
				if scroll {
					e.Name = "Scroll Depth"
					e.Props = `{"depth":75,"path":"/posts/123"}`
				}
				batch = append(batch, &ingest{epoch: a.epoch, event: e})
			}
			if err := a.persistBatch(batch); err != nil {
				t.Fatal(err)
			}
		}
	}
	stats("empty", 0)
	write(base, false)
	stats("pageviews", count)
	write(base, true)
	initialHeap := stats("with_scroll", count*2)
	check := func(at time.Time) {
		t.Helper()
		r := Range{From: at, To: at.Add(time.Hour), Period: "custom"}
		o, err := a.rangeOverview(t.Context(), 1, r, nil)
		if err != nil || o.Pageviews != count || o.Visitors != count/2 || o.Visits != count/2 {
			t.Fatalf("overview=%+v err=%v", o, err)
		}
	}
	check(base)
	if err := a.setSetting(t.Context(), retentionSettingKey, "90"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	a.retentionAt.Store(0)
	a.runRetention(t.Context(), now)
	stats("first_prune", count*2-40*64)
	a.runRetention(t.Context(), now.Add(2*time.Minute))
	stats("pruned", 0)
	recent := now.Add(-2 * time.Hour)
	write(recent, false)
	write(recent, true)
	if heap := stats("refilled", count*2); heap > initialHeap+1 {
		t.Fatalf("same-size refill did not reuse heap pages: before=%d after=%d", initialHeap, heap)
	}
	check(recent)
	// Measure offline compaction on the disposable fixture only.
	if _, err := a.db.Exec("VACUUM"); err != nil {
		t.Fatal(err)
	}
	stats("compacted", count*2)
	check(recent)
	var seq int
	if err := a.db.QueryRow("SELECT seq FROM opendb_sequences() WHERE name='events_v2'").Scan(&seq); err != nil || seq != count*4 {
		t.Fatalf("sequence=%d err=%v", seq, err)
	}
}
