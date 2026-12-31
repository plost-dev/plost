package plost

import "context"

// An unfiltered full report can also answer a concurrent summary. Keep
// only a calendar, never rankings, live fields, permissions or a DB reader.
// Like the checkpoint itself, there is at most one active slot per app.
type calendarFlight struct {
	bound historyCheckpoint
	done  chan struct{}
}

// Called after the filter checks in startHistory. A newer snapshot may
// advance the completed calendar, but must never serve it unchanged.
func (s *historyStore) beginCalendar(ctx context.Context, h *historyUpdate) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h.generation = s.generation
	if h.kind == historyParts {
		return nil, nil
	}
	if f := s.calendar; f != nil && f.bound.fits(&h.next) {
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			s.mu.Lock()
			return nil, ctx.Err()
		case <-f.done:
		}
		s.mu.Lock()
		if s.generation != h.generation {
			return nil, snapshotExpired()
		}
	}
	if s.calendar != nil {
		return nil, nil
	}
	f := &calendarFlight{bound: h.next, done: make(chan struct{})}
	s.calendar = f
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.calendar != f {
			return
		}
		if h.ready && len(h.next.points) > 0 && (s.summary == nil || *s.summary.rng.maxEventID <= *h.next.rng.maxEventID) {
			c := f.bound
			c.totals, c.points = h.next.totals, h.next.points
			s.summary = &c
		}
		close(f.done)
		s.calendar = nil
	}, nil
}
