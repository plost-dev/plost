package plost

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sync"
	"time"
)

// Geographic rows also serve the default map. Its keys, display settings and live visitors
// are always read at request time, including on a cache hit for every geographic row.
var minuteRankingNames = []string{"sources", "pageVisitors", "countries", "regions", "browsers"}

type minuteRankingKey struct {
	epoch               uint64
	site, created, asOf int64
	timezone            string
}

type minuteRankingsCache struct {
	mu          sync.Mutex
	generations map[minuteRankingKey]*minuteRankings
}

type minuteRankings struct {
	rangeAt Range
	mu      sync.Mutex
	fields  map[string]*minuteRankingField
}

type minuteRankingField struct {
	done  chan struct{}
	value any
	err   error
}

func (a *App) minuteRankingKey(site Site, at int64) minuteRankingKey {
	return minuteRankingKey{epoch: a.epoch, site: site.ID, created: site.CreatedAt, timezone: site.Timezone, asOf: at}
}

// Only the summary publisher registers generations. An arbitrary asOf supplied by a client
// cannot fill this cache. Recent older generations remain available across a minute boundary.
func (a *App) prepareDefaultReportParts(site Site, s Summary) {
	c := &a.minuteRankings
	key := a.minuteRankingKey(site, s.AsOf)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generations == nil {
		c.generations = make(map[minuteRankingKey]*minuteRankings)
	}
	if c.generations[key] != nil {
		return
	}
	c.generations[key] = &minuteRankings{rangeAt: s.Range, fields: make(map[string]*minuteRankingField)}
	if len(c.generations) > reportCacheSize {
		oldest := key
		for k := range c.generations {
			if k.asOf < oldest.asOf {
				oldest = k
			}
		}
		delete(c.generations, oldest)
	}
}

func (a *App) defaultReportParts(site Site, at int64) *minuteRankings {
	c := &a.minuteRankings
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.generations[a.minuteRankingKey(site, at)]
}

func (a *App) warmDefaultReportParts(ctx context.Context, site Site, s Summary) {
	cache := a.defaultReportParts(site, s.AsOf)
	if cache == nil {
		return
	}
	at := time.Unix(s.AsOf, 0)
	rng := s.Range.asOf(at)
	q := url.Values{"period": {"24h"}, "interval": {"hour"}}
	// Serialize this background work so collecting events and foreground reports have a
	// reader available on small instances. The foreground shares each in-flight field.
	for _, name := range minuteRankingNames {
		if ctx.Err() != nil {
			return
		}
		_, _ = a.computeReportParts(ctx, site, rng, q, map[string]bool{name: true}, at, cache)
	}
}

func (s *minuteRankings) load(ctx context.Context, name string, load func(context.Context) (any, error)) (any, error) {
	if s == nil || !slices.Contains(minuteRankingNames, name) {
		return load(ctx)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.mu.Lock()
		f := s.fields[name]
		if f == nil {
			f = &minuteRankingField{done: make(chan struct{})}
			s.fields[name] = f
			s.mu.Unlock()
			f.value, f.err = load(ctx)
			s.mu.Lock()
			if f.err != nil {
				delete(s.fields, name)
			}
			close(f.done)
			s.mu.Unlock()
			return f.value, f.err
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-f.done:
			// If the foreground initiated the query and navigated away, a background
			// waiter with its own valid context can still finish the field.
			if errors.Is(f.err, context.Canceled) || errors.Is(f.err, context.DeadlineExceeded) {
				continue
			}
			return f.value, f.err
		}
	}
}
