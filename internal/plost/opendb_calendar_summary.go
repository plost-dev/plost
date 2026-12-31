package plost

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"time"
)

var errSummaryBudget = errors.New("calendar summary exceeded its in-memory budget")

// Collect overview and calendar series from the same watermarked pageview stream.
// A session belongs to the bucket of its earliest pageview even if rows arrive out of order.
// An empty bounds slice requests only the overview for the comparison period.
func (a *App) nativeCalendarSummary(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time, budget int64) (Overview, []Point, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT timestamp,session_visitor_id,user_id,session_id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return Overview{}, nil, err
	}
	defer rows.Close()
	points := make([]Point, max(0, len(bounds)-1))
	daily := make([]map[int]struct{}, len(points))
	for i := range points {
		points[i].At = bounds[i].Unix()
	}
	bucket := func(at int64) int {
		return sort.Search(len(points), func(i int) bool { return at < bounds[i+1].Unix() })
	}
	visitors := make(map[string]int)
	visits := make(map[string]nativeVisitRecord)
	var retained, at int64
	var hash, user, session string
	var total Overview
	for rows.Next() {
		if err = rows.Scan(&at, &hash, &user, &session); err != nil {
			return Overview{}, nil, err
		}
		if hash == "" {
			hash = user
		}
		id, ok := visitors[hash]
		if !ok {
			id = len(visitors)
			visitors[hash] = id
			retained += 96 + int64(len(hash))
		}
		if len(points) > 0 {
			i := bucket(at)
			points[i].Pageviews++
			if daily[i] == nil {
				daily[i] = make(map[int]struct{})
			}
			if _, ok := daily[i][id]; !ok {
				daily[i][id] = struct{}{}
				points[i].Visitors++
				retained += 32
			}
		}
		g, ok := visits[session]
		if !ok {
			g.first = at
			g.last = at
			retained += 128 + int64(len(session))
		} else {
			g.first = min(g.first, at)
			g.last = max(g.last, at)
		}
		g.count++
		visits[session] = g
		if retained > budget {
			return Overview{}, nil, errSummaryBudget
		}
		total.Pageviews++
	}
	if err = rows.Err(); err != nil {
		return Overview{}, nil, err
	}
	total.Visitors = int64(len(visitors))
	total.Visits = int64(len(visits))
	var seen int
	for _, g := range visits {
		if seen%1024 == 0 && ctx.Err() != nil {
			return Overview{}, nil, ctx.Err()
		}
		seen++
		duration := float64(g.last - g.first)
		total.Duration += duration
		if g.count == 1 {
			total.BounceRate++
		}
		if len(points) > 0 {
			i := bucket(g.first)
			point := &points[i]
			point.Visits++
			point.Duration += duration
			if g.count == 1 {
				point.BounceRate++
			}
		}
	}
	finishCalendar(ctx, &total, points)
	return total, points, ctx.Err()
}

func averageVisits(total *Overview, points []Point) {
	if total.Visits > 0 {
		total.Duration /= float64(total.Visits)
		total.BounceRate = 100 * total.BounceRate / float64(total.Visits)
	}
	for i := range points {
		p := &points[i]
		if p.Visits > 0 {
			p.Duration /= float64(p.Visits)
			p.BounceRate = 100 * p.BounceRate / float64(p.Visits)
		}
	}
}
