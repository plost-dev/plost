package plost

import (
	"context"
	"net/url"
	"sort"
	"time"
)

// Count every pageview and distinct normalized visitor in its actual calendar
// bucket in one scan. Bounds are the same explicit DST/week/month boundaries
// used by SQLite; hourly buckets use it too.
func (a *App) nativeCalendarCountsWithBudget(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time, budget int64) ([]int64, []int64, error) {
	pv, uv := make([]int64, len(bounds)-1), make([]int64, len(bounds)-1)
	seen := make([]map[string]struct{}, len(pv))
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT timestamp,session_visitor_id,user_id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var retained int64
	var at int64
	var hash, user string
	for rows.Next() {
		if err = rows.Scan(&at, &hash, &user); err != nil {
			return nil, nil, err
		}
		i := sort.Search(len(pv), func(i int) bool { return at < bounds[i+1].Unix() })
		if i == len(pv) || at < bounds[0].Unix() {
			continue
		}
		pv[i]++
		if hash == "" {
			hash = user
		}
		if _, exists := seen[i][hash]; !exists {
			retained += 96 + int64(len(hash))
			if retained > budget {
				seen = nil
				if err = rows.Close(); err != nil {
					return nil, nil, err
				}
				return a.nativeCalendarCountsSQL(ctx, site, r, q, bounds)
			}
			if seen[i] == nil {
				seen[i] = make(map[string]struct{})
			}
			seen[i][hash] = struct{}{}
			uv[i]++
		}
	}
	if err = rows.Err(); err != nil {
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
