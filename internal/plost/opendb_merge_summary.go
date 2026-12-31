package plost

import (
	"context"
	"encoding/binary"
	"errors"
	"net/url"
	"sort"
	"time"
)

// Use the existing small-range fast path. A budget miss closes its cursor
// before the bounded merge starts, with the same filters and ID watermark.
func (a *App) boundedCalendar(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time) (Overview, []Point, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return Overview{}, nil, err
	}
	defer release()
	o, p, err := a.nativeCalendarSummary(ctx, site, r, q, bounds, nativeQueryBudget()/2)
	if !errors.Is(err, errSummaryBudget) {
		return o, p, err
	}
	return a.mergeCalendar(ctx, site, r, q, bounds)
}
func (a *App) reportCalendar(ctx context.Context, site int64, r Range, q url.Values) (Overview, []Point, error) {
	if a.isSQLite() {
		return a.sqliteCalendar(ctx, site, r, q)
	}
	ctx, h, err := a.startHistory(ctx, site, r, q, historySummary)
	if err != nil {
		return Overview{}, nil, err
	}
	if h != nil && h.ready {
		o, p := h.calendar()
		a.publishHistory(h, Report{})
		return o, p, nil
	}
	bounds, err := a.reportBounds(ctx, site, r, q)
	if err != nil {
		return Overview{}, nil, err
	}
	o, p, err := a.boundedCalendar(ctx, site, r, q, bounds)
	if err == nil {
		a.publishHistory(h, Report{})
	}
	return o, p, err
}

func (a *App) mergeCalendar(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time) (Overview, []Point, error) {
	return a.mergeCalendarWithEnds(ctx, site, r, q, bounds, nil)
}
func (a *App) mergeCalendarWithEnds(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time, ends *nativeEndpoints) (Overview, []Point, error) {
	visitors, sessions := a.newNativeRuns(ctx), a.newNativeRuns(ctx)
	defer visitors.close()
	defer sessions.close()
	w, args := where(site, r, q)
	fields := "timestamp,session_visitor_id,user_id," + visitSQL
	if ends != nil {
		fields += ",id"
	}
	rows, err := a.rdb.QueryContext(ctx, "SELECT "+fields+" FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return Overview{}, nil, err
	}
	defer rows.Close()
	var total Overview
	points := make([]Point, max(0, len(bounds)-1))
	labels := make([]string, len(points)+1)
	for i := range points {
		points[i].At = bounds[i].Unix()
		labels[i] = string(binary.BigEndian.AppendUint32(nil, uint32(i)))
	}
	bucket := func(at int64) int {
		return sort.Search(len(points), func(i int) bool { return at < bounds[i+1].Unix() })
	}
	var at, id int64
	var hash, user, sid string
	dest := []any{&at, &hash, &user, &sid}
	if ends != nil {
		dest = append(dest, &id)
	}
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return Overview{}, nil, err
		}
		if hash == "" {
			hash = user
		}
		b := bucket(at)
		if b < len(points) {
			points[b].Pageviews++
		}
		total.Pageviews++
		if err = visitors.add(nativeKey(hash), labels[b]); err != nil {
			return Overview{}, nil, err
		}
		var data [16]byte
		record := binary.BigEndian.AppendUint64(data[:0], uint64(at)^(1<<63))
		if ends != nil {
			record = binary.BigEndian.AppendUint64(record, uint64(id)^(1<<63))
		}
		if err = sessions.add(nativeKey(sid), string(record)); err != nil {
			return Overview{}, nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return Overview{}, nil, err
	}
	if err = rows.Close(); err != nil {
		return Overview{}, nil, err
	}
	var prev string
	err = visitors.each(func(v runItem) error {
		if total.Visitors == 0 || prev != v.key {
			total.Visitors++
			prev = v.key
		}
		if len(points) > 0 {
			if len(v.value) != 4 || int(binary.BigEndian.Uint32([]byte(v.value))) >= len(points) {
				return errors.New("invalid visitor bucket")
			}
			points[binary.BigEndian.Uint32([]byte(v.value))].Visitors++
		}
		return nil
	})
	if err != nil {
		return Overview{}, nil, err
	}
	var g nativeVisitRecord
	var firstID, lastID int64
	finish := func() {
		if g.count == 0 {
			return
		}
		if ends != nil {
			ends.mark(firstID, 1)
			ends.mark(lastID, 2)
		}
		duration := float64(g.last - g.first)
		total.Visits++
		total.Duration += duration
		if g.count == 1 {
			total.BounceRate++
		}
		if i := bucket(g.first); i < len(points) {
			p := &points[i]
			p.Visits++
			p.Duration += duration
			if g.count == 1 {
				p.BounceRate++
			}
		}
	}
	err = sessions.each(func(v runItem) error {
		if ends == nil && len(v.value) != 8 || ends != nil && len(v.value) != 16 {
			return errors.New("invalid visit timestamp")
		}
		ts := int64(binary.BigEndian.Uint64([]byte(v.value)) ^ (1 << 63))
		if ends != nil {
			id = int64(binary.BigEndian.Uint64([]byte(v.value[8:])) ^ (1 << 63))
		}
		if g.count == 0 || v.key != prev {
			finish()
			prev = v.key
			firstID = id
			g = nativeVisitRecord{first: ts, last: ts}
		}
		lastID = id
		g.first = min(g.first, ts)
		g.last = max(g.last, ts)
		g.count += v.n
		return nil
	})
	if err != nil {
		return Overview{}, nil, err
	}
	finish()
	finishCalendar(ctx, &total, points)
	return total, points, ctx.Err()
}
