package plost

import (
	"crypto/sha256"
	"net/http"
	"time"
)

// Keep only an event boundary, never a database handle or the user's filters.
// Old panels may still be in flight after the summary cache has refreshed.
type historySnapshot struct {
	key        [32]byte
	token      string
	asOf, last int64
}

type historySnapshots struct {
	entries    [4 * reportCacheSize]historySnapshot
	next       int
	generation uint64
}

// Caller holds summaries.mu. A timestamp alone cannot distinguish two
// computations made in the same second on opposite sides of a late insert.
func (s *historySnapshots) remember(key string, v *Summary) {
	v.Snapshot = randomHex(16)
	s.entries[s.next] = historySnapshot{sha256.Sum256([]byte(key)), v.Snapshot, v.AsOf, *v.Range.maxEventID}
	s.next = (s.next + 1) % len(s.entries)
}

func (s *historySnapshots) find(key string, at int64, token string) (*int64, error) {
	digest := sha256.Sum256([]byte(key))
	var id int64
	found := false
	for i := range s.entries {
		e := &s.entries[i]
		if e.asOf != at || e.key != digest || (token != "" && token != e.token) {
			continue
		}
		// A legacy client can use asOf only if the boundary is unambiguous.
		if found && id != e.last {
			return nil, snapshotExpired()
		}
		id, found = e.last, true
	}
	if found {
		return &id, nil
	}
	// Standalone time-based API requests may have no preceding summary.
	// An explicit snapshot must never silently move to a newer boundary.
	if token == "" {
		return nil, nil
	}
	return nil, snapshotExpired()
}

func snapshotExpired() error {
	return failure(http.StatusConflict, "报表已更新，请刷新后重试")
}

func (a *App) historyBoundary(key string, at time.Time, token string) (*int64, uint64, error) {
	c := &a.summaries
	c.mu.Lock()
	defer c.mu.Unlock()
	id, err := c.snapshots.find(key, at.Unix(), token)
	return id, c.snapshots.generation, err
}

// Deletion changes the meaning of a previously published ID boundary.
// Invalidate in-flight computations too, even during a multi-batch cleanup.
func (a *App) clearHistorySnapshots() {
	a.history.clear()
	a.reports.mu.Lock()
	clear(a.reports.entries)
	for _, f := range a.reports.flights {
		f.cancel()
	}
	clear(a.reports.flights)
	a.reports.mu.Unlock()
	c := &a.summaries
	c.mu.Lock()
	c.snapshots = historySnapshots{generation: c.snapshots.generation + 1}
	for k, e := range c.entries {
		if e.value.Snapshot != "" {
			delete(c.entries, k)
		}
	}
	c.mu.Unlock()
}
