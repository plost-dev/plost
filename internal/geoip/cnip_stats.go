package geoip

import (
	"encoding/json"
	"sync"
	"time"
)

// CNIPStatsFlush is the background persistence cadence for cnip.io aggregate usage counts.
const CNIPStatsFlush = 5 * time.Minute

// CNIPStats tracks aggregate cnip.io query counters and distinct city coverage without storing IPs.
type CNIPStats struct {
	mu      sync.Mutex
	Calls   int64           `json:"calls"`
	Located int64           `json:"located"`
	Cities  map[string]bool `json:"cities"`
	Since   int64           `json:"since"`
	dirty   bool
}

// CNIPStatsView summarizes persisted cnip.io metrics for the settings API.
type CNIPStatsView struct {
	Calls   int64 `json:"calls"`
	Located int64 `json:"located"`
	Cities  int   `json:"cities"`
	Since   int64 `json:"since"`
}

// LoadCNIPStatsFromJSON restores aggregate cnip.io statistics from a JSON setting payload.
func LoadCNIPStatsFromJSON(raw string, now time.Time) *CNIPStats {
	s := &CNIPStats{}
	_ = json.Unmarshal([]byte(raw), s)
	if s.Cities == nil {
		s.Cities = map[string]bool{}
	}
	if s.Since == 0 {
		s.Since, s.dirty = now.Unix(), true
	}
	return s
}

// ReplaceFrom overwrites counters in place during backup restore so existing client pointers stay valid.
func (s *CNIPStats) ReplaceFrom(src *CNIPStats) {
	src.mu.Lock()
	calls, located, cities, since, dirty := src.Calls, src.Located, src.Cities, src.Since, src.dirty
	src.mu.Unlock()
	s.mu.Lock()
	s.Calls, s.Located, s.Cities, s.Since, s.dirty = calls, located, cities, since, dirty
	s.mu.Unlock()
}

// Record increments call counts and records located city coverage.
func (s *CNIPStats) Record(p OnlinePlace, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Calls++
	if ok && p.City != "" {
		s.Located++
		if len(s.Cities) < 5000 {
			s.Cities[p.City] = true
		}
	}
	s.dirty = true
}

// View returns a thread-safe snapshot of current counts for API rendering.
func (s *CNIPStats) View() CNIPStatsView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return CNIPStatsView{Calls: s.Calls, Located: s.Located, Cities: len(s.Cities), Since: s.Since}
}

// TakeDirtyJSON atomically marshals and clears the dirty flag if changes are pending.
func (s *CNIPStats) TakeDirtyJSON() (string, bool) {
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return "", false
	}
	body, err := json.Marshal(s)
	s.dirty = false
	s.mu.Unlock()
	if err != nil {
		return "", false
	}
	return string(body), true
}

// RestoreDirty restores the dirty flag if a persistence attempt fails.
func (s *CNIPStats) RestoreDirty() {
	s.mu.Lock()
	s.dirty = true
	s.mu.Unlock()
}
