package plost

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// Count every pageview and distinct normalized visitor in its actual calendar
// bucket in one scan. Bounds are the same explicit DST/week/month boundaries
// used by SQLite; hourly buckets use it too.
func (a *App) nativeCalendarCountsWithBudget(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time, budget int64) ([]int64, []int64, error) {
	pv, uv := make([]int64, len(bounds)-1), make([]int64, len(bounds)-1)
	seen := make([]map[string]struct{}, len(pv))
	w, args := where(site, r, q)
	var retained int64
	var at int64
	var hash, user string
	err := opendb.ScanProjection(ctx, a.rdb, "SELECT timestamp,session_visitor_id,user_id FROM events_v2 WHERE "+w+" AND name='pageview'", args, []any{&at, &hash, &user}, func() error {
		i := sort.Search(len(pv), func(i int) bool { return at < bounds[i+1].Unix() })
		if i == len(pv) || at < bounds[0].Unix() {
			return nil
		}
		pv[i]++
		visitor := hash
		if visitor == "" {
			visitor = user
		}
		if _, exists := seen[i][visitor]; !exists {
			retained += 96 + int64(len(visitor))
			if retained > budget {
				return errScanBudget
			}
			if seen[i] == nil {
				seen[i] = make(map[string]struct{})
			}
			seen[i][visitor] = struct{}{}
			uv[i]++
		}
		return nil
	})
	if errors.Is(err, errScanBudget) {
		seen = nil
		return a.nativeCalendarCountsSQL(ctx, site, r, q, bounds)
	}
	if err != nil {
		return nil, nil, err
	}
	return pv, uv, ctx.Err()
}

func (a *App) nativeCalendarCountsSQL(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time) ([]int64, []int64, error) {
	pv, uv := make([]int64, len(bounds)-1), make([]int64, len(bounds)-1)
	var tasks []func(context.Context) error
	for i := range pv {
		window := r
		window.From = maxTime(r.From, bounds[i])
		window.To = minTime(r.To, bounds[i+1])
		if !window.From.Before(window.To) {
			continue
		}
		tasks = append(tasks, func(ctx context.Context) error {
			w, args := where(site, window, q)
			return a.rdb.QueryRowContext(ctx, "SELECT count(*),count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w+" AND name='pageview'", args...).Scan(&pv[i], &uv[i])
		})
	}
	err := parallel(ctx, tasks...)
	return pv, uv, err
}
