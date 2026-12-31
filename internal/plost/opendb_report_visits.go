package plost

import (
	"context"
	"errors"
	"net/url"
	"sync"
)

type nativeVisitCacheKey struct{}
type nativeVisitReadyKey struct{}
type nativeVisitRecord struct{ count, first, last int64 }
type nativeVisitQuery struct {
	app                       *App
	site, from, to, watermark int64
	period, filters           string
}
type nativeVisitResult struct {
	done     chan struct{}
	rows     []nativeVisitRecord
	overflow bool
	err      error
}

var errVisitCacheOverflow = errors.New("native visit cache row budget exceeded")

func nativeVisitCacheLimit() int {
	return max(250_000, int(nativeQueryBudget()/24))
}

var readVisitCacheLimit = nativeVisitCacheLimit
type nativeVisitCache struct {
	mu      sync.Mutex
	results map[nativeVisitQuery]*nativeVisitResult
}

// This cache lives for one complete, watermarked report. It shares exact visit
// groups between overview and trend, without sharing results across requests.
func withNativeVisitCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, nativeVisitCacheKey{}, &nativeVisitCache{results: make(map[nativeVisitQuery]*nativeVisitResult)})
}
func (a *App) nativeVisitGroups(ctx context.Context, site int64, r Range, q url.Values, visit func(int64, int64, int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cache, _ := ctx.Value(nativeVisitCacheKey{}).(*nativeVisitCache)
	if cache == nil {
		if visit == nil {
			return nil
		}
		return a.readNativeVisitGroups(ctx, site, r, q, func(n, first, last int64) error { visit(n, first, last); return nil })
	}
	watermark := int64(-1)
	if r.maxEventID != nil {
		watermark = *r.maxEventID
	}
	key := nativeVisitQuery{a, site, r.From.Unix(), r.To.Unix(), watermark, r.Period, q.Encode()}
	cache.mu.Lock()
	result := cache.results[key]
	leader := result == nil
	if leader {
		result = &nativeVisitResult{done: make(chan struct{})}
		cache.results[key] = result
	}
	cache.mu.Unlock()
	if leader {
		maxRows := readVisitCacheLimit()
		err := a.readNativeVisitGroups(ctx, site, r, q, func(n, first, last int64) error {
			if len(result.rows) >= maxRows {
				return errVisitCacheOverflow
			}
			result.rows = append(result.rows, nativeVisitRecord{n, first, last})
			return nil
		})
		if errors.Is(err, errVisitCacheOverflow) {
			result.overflow = true
			result.rows = nil
			result.err = nil
		} else {
			result.err = err
			if result.err != nil {
				result.rows = nil
			}
		}
		close(result.done)
	} else {
		select {
		case <-result.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if result.err != nil {
		return result.err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.overflow {
		if visit == nil {
			return nil
		}
		return a.readNativeVisitGroups(ctx, site, r, q, func(n, first, last int64) error { visit(n, first, last); return nil })
	}
	if visit == nil {
		return nil
	}
	for i, row := range result.rows {
		if i%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		visit(row.count, row.first, row.last)
	}
	return nil
}

// Reserve one existing reader for the shared visit aggregation before the many
// independent UI queries queue. Its time remains inside the complete report's
// deadline; cancellation joins the producer before returning the report.
func (a *App) primeNativeVisitCache(ctx context.Context, site int64, r Range, q url.Values) (func(), error) {
	child, cancel := context.WithCancel(ctx)
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_ = a.nativeVisitGroups(context.WithValue(child, nativeVisitReadyKey{}, ready), site, r, q, nil)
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
