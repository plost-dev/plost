package plost

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sort"
	"sync"

	"github.com/plost-dev/plost/internal/opendb"
)

type nativeDimensionsKey struct{}
type nativeDimensionsReadyKey struct{}
type nativeDimensionsResult struct {
	mu      sync.Mutex
	started bool
	key     nativeVisitQuery
	done    chan struct{}
	rows    map[string][]Row
	err     error
	budget  int64
}

var nativeVisitorDimensions = []string{"referrer_source", "country_code", "browser", "os", "device", "language", "screen"}

// A full report always needs all nine top-level rankings. Share their native
// scan only within this fixed-watermark request; partial dashboard requests do
// not opt in. Every dimension still deduplicates visitors independently.
func nativeDimensionQuery(a *App, site int64, r Range, q url.Values) nativeVisitQuery {
	watermark := int64(-1)
	if r.maxEventID != nil {
		watermark = *r.maxEventID
	}
	return nativeVisitQuery{a, site, r.From.Unix(), r.To.Unix(), watermark, r.Period, q.Encode()}
}
func (a *App) withNativeDimensions(ctx context.Context, site int64, r Range, q url.Values, budget int64) context.Context {
	return context.WithValue(ctx, nativeDimensionsKey{}, &nativeDimensionsResult{done: make(chan struct{}), budget: budget, key: nativeDimensionQuery(a, site, r, q)})
}
func (a *App) nativeDimensionRows(ctx context.Context, site int64, r Range, q url.Values, column string) ([]Row, bool, error) {
	if h := historyWork(ctx); h != nil && h.coldRows != nil && h.coldQuery == nativeDimensionQuery(a, site, r, q) {
		if rows, ok := h.coldRows[column]; ok {
			return rows, true, nil
		}
	}
	cache, _ := ctx.Value(nativeDimensionsKey{}).(*nativeDimensionsResult)
	if cache == nil {
		return nil, false, nil
	}
	if cache.key != nativeDimensionQuery(a, site, r, q) {
		return nil, false, nil
	}
	if column == "pathname" || column == "pageVisitors" {
		pages, err := a.historyPages(ctx, site, r, q)
		if err != nil || pages != nil {
			return pages[column], true, err
		}
	}
	cache.mu.Lock()
	leader := !cache.started
	if leader {
		cache.started = true
	}
	cache.mu.Unlock()
	if leader {
		cache.rows, cache.err = a.readNativeDimensions(ctx, site, r, q, cache.budget)
		if cache.err == nil && cache.rows == nil && r.Period == "all" && cache.budget >= 1<<20 {
			cache.rows, cache.err = a.historyDimensions(ctx, site, r, q, cache.budget)
		}
		close(cache.done)
	}
	select {
	case <-cache.done:
	case <-ctx.Done():
		return nil, true, ctx.Err()
	}
	if cache.err != nil {
		return nil, true, cache.err
	}
	if err := ctx.Err(); err != nil {
		return nil, true, err
	}
	if cache.rows == nil {
		return nil, false, nil
	} // bounded fallback to original SQL
	rows, ok := cache.rows[column]
	return rows, ok, nil
}
func (a *App) primeNativeDimensions(ctx context.Context, site int64, r Range, q url.Values) (func(), error) {
	if err := ctx.Err(); err != nil {
		return func() {}, err
	}
	child, cancel := context.WithCancel(ctx)
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = a.nativeDimensionRows(context.WithValue(child, nativeDimensionsReadyKey{}, ready), site, r, q, "country_code")
	}()
	cleanup := func() { cancel(); <-done }
	select {
	case <-ready:
		return cleanup, nil
	case <-done:
		return cleanup, ctx.Err()
	case <-ctx.Done():
		cleanup()
		return func() {}, ctx.Err()
	}
}

func (a *App) readNativeDimensions(ctx context.Context, site int64, r Range, q url.Values, budget int64) (map[string][]Row, error) {
	w, args := where(site, r, q)
	var onReady func()
	if ready, ok := ctx.Value(nativeDimensionsReadyKey{}).(chan struct{}); ok {
		onReady = func() { close(ready) }
	}
	type group struct{ ids []uint32 }
	dimensions := append([]string{}, nativeVisitorDimensions...)
	if q.Get("ui") == "1" {
		dimensions = append(dimensions, "pageVisitors", "titles", "hostnames")
	}
	groups := make([]map[string]*group, len(dimensions))
	for i := range groups {
		groups[i] = make(map[string]*group)
	}
	visitors := make(map[string]uint32)
	pages, events := make(map[string]int64), make(map[string]int64)
	var retained int64
	var name, hash, user, path, title, hostname string
	var dims [10]string
	dest := []any{&name, &hash, &user, &dims[0], &dims[1], &dims[2], &dims[3], &dims[4], &dims[5], &dims[6], &path, &title, &hostname}
	err := opendb.ScanProjectionReady(ctx, a.rdb, "SELECT name,session_visitor_id,user_id,referrer_source,country_code,browser,os,device,language,screen,pathname,title,hostname FROM events_v2 WHERE "+w, args, dest, onReady, func() error {
		if name != "pageview" {
			if _, ok := events[name]; !ok {
				retained += 96 + int64(len(name))
			}
			events[name]++
		} else {
			visitor := hash
			if visitor == "" {
				visitor = user
			}
			id, ok := visitors[visitor]
			if !ok {
				if len(visitors) >= 8_000_000 {
					return errScanBudget
				}
				id = uint32(len(visitors)) + 1
				visitors[visitor] = id
				retained += 96 + int64(len(visitor))
			}
			if _, ok := pages[path]; !ok {
				retained += 96 + int64(len(path))
			}
			pages[path]++
			dims[7], dims[8], dims[9] = path, title, hostname
			for i, key := range dims[:len(groups)] {
				if i >= len(nativeVisitorDimensions) && key == "" {
					continue
				}
				g := groups[i][key]
				if g == nil {
					g = &group{}
					groups[i][key] = g
					retained += 128 + int64(len(key))
				}
				old := cap(g.ids)
				g.ids = append(g.ids, id)
				retained += int64(cap(g.ids)-old) * 4
			}
		}
		if retained > budget {
			return errScanBudget
		}
		return nil
	})
	if errors.Is(err, errScanBudget) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	result := make(map[string][]Row, len(groups)+2)
	rank := func(counts map[string]int64, limit int) []Row {
		out := make([]Row, 0, len(counts))
		for k, n := range counts {
			out = append(out, Row{Name: k, Value: n})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Value != out[j].Value {
				return out[i].Value > out[j].Value
			}
			return out[i].Name < out[j].Name
		})
		if len(out) > limit {
			out = slices.Clone(out[:limit])
		}
		return out
	}
	for i, dimension := range dimensions {
		counts := make(map[string]int64, len(groups[i]))
		for key, g := range groups[i] {
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			slices.Sort(g.ids)
			var n int64
			for j, id := range g.ids {
				if j == 0 || id != g.ids[j-1] {
					n++
				}
			}
			counts[key] = n
		}
		limit := 50
		if i >= len(nativeVisitorDimensions) {
			limit = 200
		}
		if dimension == "country_code" {
			limit = 300
		}
		result[dimension] = rank(counts, limit)
	}
	result["pathname"], result["name"] = rank(pages, 50), rank(events, 50)
	result["__overviewVisitors"] = []Row{{Value: int64(len(visitors))}}
	return result, ctx.Err()
}
