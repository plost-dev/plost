package plost

import (
	"context"
	"net/url"
	"sort"
)

// Both indexes use binary text order. Merging the two streams preserves
// identity when the same ID occurs in both current and imported events.
func sqliteVisitorQueries(fields, w string) (string, string) {
	return "SELECT session_visitor_id," + fields + " FROM events_v2 INDEXED BY events_hash_time WHERE session_visitor_id<>'' AND " + w,
		"SELECT user_id," + fields + " FROM events_v2 INDEXED BY events_visitor_time WHERE session_visitor_id='' AND " + w
}

// sqliteCalendar walks sessions and visitors in index order. The first matching
// pageview owns a visit, but each pageview belongs to its own time bucket.
func (a *App) sqliteCalendar(ctx context.Context, site int64, r Range, q url.Values) (Overview, []Point, error) {
	if a.sqliteCalendarSlot != nil {
		select {
		case a.sqliteCalendarSlot <- struct{}{}:
			defer func() { <-a.sqliteCalendarSlot }()
		case <-ctx.Done():
			return Overview{}, nil, ctx.Err()
		}
	}
	bounds, err := a.reportBounds(ctx, site, r, q)
	if err != nil {
		return Overview{}, nil, err
	}
	points := make([]Point, max(0, len(bounds)-1))
	if len(points) == 0 {
		return Overview{}, points, nil
	}
	for i := range points {
		points[i].At = bounds[i].Unix()
	}
	bucket := func(at int64) int {
		return sort.Search(len(points), func(i int) bool { return at < bounds[i+1].Unix() })
	}
	var total Overview
	w, args := where(site, r, q)
	w += " AND name='pageview'"
	if r.maxEventID != nil && sqliteHasFilter(q) && len(points) <= 65536 {
		total, err = a.sqliteFilteredCalendar(ctx, q, w, args, points, *r.maxEventID)
		if err == nil {
			return total, points, nil
		}
		if err != errSummaryBudget {
			return Overview{}, nil, err
		}
		// Discard every partial count before retrying in index order.
		total = Overview{}
		for i := range points {
			points[i] = Point{At: points[i].At}
		}
	}
	// Count pageviews independently on the session side. If the hash
	// stream already covers every match, no legacy scan is needed.
	var counted int64
	sessions := func(ctx context.Context) error {
		rows, err := a.rdb.QueryContext(ctx, "SELECT min(timestamp),max(timestamp),count(*) FROM events_v2 INDEXED BY events_session WHERE "+w+" GROUP BY session_id", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var first, last, count int64
		for rows.Next() {
			if err = rows.Scan(&first, &last, &count); err != nil {
				return err
			}
			p := &points[bucket(first)]
			counted += count
			total.Visits++
			p.Visits++
			total.Duration += float64(last - first)
			p.Duration += float64(last - first)
			if count == 1 {
				total.BounceRate++
				p.BounceRate++
			}
		}
		return rows.Err()
	}
	hashed, legacy := sqliteVisitorQueries("timestamp", w)
	visitors := func(ctx context.Context, query string, args []any) error {
		rows, err := a.rdb.QueryContext(ctx, query+" ORDER BY 1,2 DESC", args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var prev, id string
		var at int64
		last := -1
		for rows.Next() {
			if err = rows.Scan(&id, &at); err != nil {
				return err
			}
			i := bucket(at)
			if total.Pageviews == 0 || prev != id {
				total.Visitors++
				prev = id
				last = -1
			}
			if i != last {
				points[i].Visitors++
				last = i
			}
			total.Pageviews++
			points[i].Pageviews++
		}
		return rows.Err()
	}
	err = parallel(ctx, sessions, func(ctx context.Context) error { return visitors(ctx, hashed, args) })
	if err == nil && counted > total.Pageviews {
		if total.Pageviews == 0 {
			err = visitors(ctx, legacy, args)
		} else {
			// Imported IDs can equal a current hash. Merge in key order
			// and recount so overlaps contribute just once.
			total.Pageviews, total.Visitors = 0, 0
			for i := range points {
				points[i].Visitors = 0
				points[i].Pageviews = 0
			}
			err = visitors(ctx, hashed+" UNION ALL "+legacy, append(args, args...))
		}
	}

	if err != nil {
		return Overview{}, nil, err
	}
	if total.Pageviews != counted {
		return Overview{}, nil, snapshotExpired()
	}
	averageVisits(&total, points)
	return total, points, nil
}
