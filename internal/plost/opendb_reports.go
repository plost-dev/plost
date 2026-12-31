package plost

import (
	"context"
	"net/url"
	"runtime/debug"
	"sort"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

func nativeQueryBudget() int64 {
	limit := debug.SetMemoryLimit(-1)
	switch {
	case limit > 0 && limit <= 128<<20:
		return 16 << 20
	case limit > 0 && limit < 512<<20:
		return 32 << 20
	default:
		return 64 << 20
	}
}

// Stream the two necessary fields once rather than externally sorting a wide
// multi-million-row grouping. The bounded map keeps exact session semantics;
// histories exceeding its budget retain the native external aggregation path.
func (a *App) readNativeVisitGroups(ctx context.Context, site int64, r Range, q url.Values, visit func(int64, int64, int64) error) error {
	return a.readNativeVisitGroupsWithBudget(ctx, site, r, q, nativeQueryBudget(), visit)
}
func (a *App) readNativeVisitGroupsWithBudget(ctx context.Context, site int64, r Range, q url.Values, budget int64, visit func(int64, int64, int64) error) error {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_id,timestamp FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if ready, ok := ctx.Value(nativeVisitReadyKey{}).(chan struct{}); ok {
		close(ready)
	}
	if err != nil {
		return err
	}
	defer rows.Close()
	groups := make(map[string]nativeVisitRecord)
	var retained int64
	var session string
	var at int64
	for rows.Next() {
		if err = rows.Scan(&session, &at); err != nil {
			return err
		}
		group, exists := groups[session]
		if !exists {
			retained += 128 + int64(len(session))
			if retained > budget {
				// Nothing has been delivered yet, so fallback cannot duplicate groups.
				groups = nil
				if err = rows.Close(); err != nil {
					return err
				}
				return a.readNativeVisitGroupsSQL(ctx, site, r, q, visit)
			}
			group = nativeVisitRecord{count: 1, first: at, last: at}
		} else {
			group.count++
			if at < group.first {
				group.first = at
			}
			if at > group.last {
				group.last = at
			}
		}
		groups[session] = group
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if err = rows.Close(); err != nil {
		return err
	}
	i := 0
	for _, group := range groups {
		if i%1024 == 0 {
			if err = ctx.Err(); err != nil {
				return err
			}
		}
		if err = visit(group.count, group.first, group.last); err != nil {
			return err
		}
		i++
	}
	return ctx.Err()
}
func (a *App) readNativeVisitGroupsSQL(ctx context.Context, site int64, r Range, q url.Values, visit func(int64, int64, int64) error) error {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT count(*),min(timestamp),max(timestamp) FROM events_v2 WHERE "+w+" AND name='pageview' GROUP BY session_id", args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var n, first, last int64
		if err = rows.Scan(&n, &first, &last); err != nil {
			return err
		}
		if err = visit(n, first, last); err != nil {
			return err
		}
	}
	return rows.Err()
}
func (a *App) nativeRangeOverview(ctx context.Context, site int64, r Range, q url.Values) (Overview, error) {
	var out Overview
	cached, used, err := a.nativeDimensionRows(ctx, site, r, q, "__overviewVisitors")
	if err != nil {
		return out, err
	}
	if used {
		out.Visitors = cached[0].Value
	} else {
		w, args := where(site, r, q)
		if err := a.rdb.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w+" AND name='pageview'", args...).Scan(&out.Visitors); err != nil {
			return out, err
		}
	}
	var bounces, duration int64
	err = a.nativeVisitGroups(ctx, site, r, q, func(n, first, last int64) {
		out.Visits++
		out.Pageviews += n
		duration += last - first
		if n == 1 {
			bounces++
		}
	})
	if out.Visits > 0 {
		out.BounceRate = 100 * float64(bounces) / float64(out.Visits)
		out.Duration = float64(duration) / float64(out.Visits)
	}
	return out, err
}
func (a *App) nativeSeries(ctx context.Context, site int64, r Range, q url.Values, bounds []time.Time) ([]Point, error) {
	points := make([]Point, len(bounds)-1)
	bounces, duration := make([]int64, len(points)), make([]int64, len(points))
	for i := range points {
		points[i].At = bounds[i].Unix()
	}
	bucket := func(at int64) int {
		return sort.Search(len(points), func(i int) bool { return at < bounds[i+1].Unix() })
	}
	// Exact calendar counts do not depend on the full-range visit aggregation.
	// Start them together through the same bounded native reader pool.
	tasks := []func(context.Context) error{func(ctx context.Context) error {
		return a.nativeVisitGroups(ctx, site, r, q, func(n, first, last int64) {
			if i := bucket(first); i < len(points) {
				points[i].Visits++
				duration[i] += last - first
				if n == 1 {
					bounces[i]++
				}
			}
		})
	}}
	// Pageviews and distinct visitors per bucket, hourly ones included (visitors are distinct within each bucket).
	tasks = append(tasks, func(ctx context.Context) error {
		pv, uv, err := a.nativeCalendarCountsWithBudget(ctx, site, r, q, bounds, nativeQueryBudget())
		if err != nil {
			return err
		}
		for i := range points {
			points[i].Pageviews, points[i].Visitors = pv[i], uv[i]
		}
		return nil
	})

	if err := parallel(ctx, tasks...); err != nil {
		return nil, err
	}
	for i := range points {
		if points[i].Visits > 0 {
			points[i].BounceRate = 100 * float64(bounces[i]) / float64(points[i].Visits)
			points[i].Duration = float64(duration[i]) / float64(points[i].Visits)
		}
	}
	return points, nil
}
func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}
func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// One unordered scan chooses each visit's exact first/last timestamp and id.
// Large session state falls back to the existing native external-sort path.
func (a *App) nativePageEnds(ctx context.Context, site int64, r Range, q url.Values) ([]Row, []Row, error) {
	if pages, err := a.historyPages(ctx, site, r, q); pages != nil || err != nil {
		return pages["entryPages"], pages["exitPages"], err
	}
	return a.nativePageEndsWithBudget(ctx, site, r, q, nativeQueryBudget())
}
func (a *App) nativePageEndsWithBudget(ctx context.Context, site int64, r Range, q url.Values, budget int64) ([]Row, []Row, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_id,pathname,session_visitor_id,user_id,timestamp,id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type point struct {
		at, id        int64
		path, visitor string
	}
	type ends struct{ first, last point }
	state := make(map[string]ends)
	bytes := func(e ends) int64 {
		n := len(e.first.path) + len(e.first.visitor)
		if e.last.path != e.first.path {
			n += len(e.last.path)
		}
		if e.last.visitor != e.first.visitor {
			n += len(e.last.visitor)
		}
		return int64(n)
	}
	var retained int64
	var session, path, hash, user string
	var at, id int64
	for rows.Next() {
		if err = rows.Scan(&session, &path, &hash, &user, &at, &id); err != nil {
			return nil, nil, err
		}
		if hash == "" {
			hash = user
		}
		e, exists := state[session]
		p := point{at, id, path, hash}
		if !exists {
			e = ends{p, p}
			retained += 192 + int64(len(session))
		} else {
			retained -= bytes(e)
			// Reuse owned strings within a visit rather than retaining repeated
			// copies returned by separate native batches.
			if p.path == e.first.path {
				p.path = e.first.path
			}
			if p.visitor == e.first.visitor {
				p.visitor = e.first.visitor
			}
			if at < e.first.at || at == e.first.at && id < e.first.id {
				e.first = p
			}
			if at > e.last.at || at == e.last.at && id > e.last.id {
				e.last = p
			}
		}
		if e.last.path == e.first.path {
			e.last.path = e.first.path
		}
		if e.last.visitor == e.first.visitor {
			e.last.visitor = e.first.visitor
		}
		retained += bytes(e)
		state[session] = e
		if retained > budget {
			if err = rows.Close(); err != nil {
				return nil, nil, err
			}
			state = nil
			return a.mergePageEnds(ctx, site, r, q)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	type pair struct{ path, visitor string }
	entrySet, exitSet := make(map[pair]struct{}), make(map[pair]struct{})
	entryCounts, exitCounts := make(map[string]int64), make(map[string]int64)
	i := 0
	for session, e := range state {
		if i%1024 == 0 {
			if err = ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		i++
		first, last := pair{e.first.path, e.first.visitor}, pair{e.last.path, e.last.visitor}
		if _, ok := entrySet[first]; !ok {
			entrySet[first] = struct{}{}
			entryCounts[first.path]++
		}
		if _, ok := exitSet[last]; !ok {
			exitSet[last] = struct{}{}
			exitCounts[last.path]++
		}
		delete(state, session)
	}
	return nativeRankedRows(entryCounts, 200), nativeRankedRows(exitCounts, 200), nil
}

// External sort preserves exact membership when the bounded in-memory session
// selection is too large; timestamp/id ties use the same ordering.
func (a *App) nativeSortedPageEnds(ctx context.Context, site int64, r Range, q url.Values) ([]Row, []Row, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_id,pathname,session_visitor_id,user_id,timestamp,id FROM events_v2 WHERE "+w+" AND name='pageview' ORDER BY session_id,timestamp,id", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type pair struct{ path, visitor string }
	entrySet, exitSet := map[pair]struct{}{}, map[pair]struct{}{}
	entryCounts, exitCounts := map[string]int64{}, map[string]int64{}
	var current string
	var first, last pair
	have := false
	add := func(set map[pair]struct{}, counts map[string]int64, p pair) {
		if _, ok := set[p]; !ok {
			set[p] = struct{}{}
			counts[p.path]++
		}
	}
	flush := func() {
		if have {
			add(entrySet, entryCounts, first)
			add(exitSet, exitCounts, last)
		}
	}
	for rows.Next() {
		var session, path, hash, user string
		var at, id int64
		if err = rows.Scan(&session, &path, &hash, &user, &at, &id); err != nil {
			return nil, nil, err
		}
		if hash == "" {
			hash = user
		}
		p := pair{path, hash}
		if !have || session != current {
			flush()
			current = session
			first = p
			have = true
		}
		last = p
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	flush()
	return nativeRankedRows(entryCounts, 200), nativeRankedRows(exitCounts, 200), nil
}
func nativeRankedRows(counts map[string]int64, limit int) []Row {
	out := make([]Row, 0, len(counts))
	for name, value := range counts {
		out = append(out, Row{Name: name, Value: value})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Value != out[j].Value {
			return out[i].Value > out[j].Value
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
func nativeChannel(source, utmMedium string) string {
	return eventingest.ClassifyChannel(source, utmMedium)
}
func (a *App) nativeChannels(ctx context.Context, site int64, r Range, q url.Values) ([]Row, []Row, error) {
	if ch, used, err := a.nativeDimensionRows(ctx, site, r, q, "channels"); used {
		if err != nil {
			return nil, nil, err
		}
		ai, _, err := a.nativeDimensionRows(ctx, site, r, q, "aiSources")
		return ch, ai, err
	}
	return a.nativeChannelsWithBudget(ctx, site, r, q, nativeQueryBudget())
}
func (a *App) nativeChannelsWithBudget(ctx context.Context, site int64, r Range, q url.Values, budget int64) ([]Row, []Row, error) {
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT referrer_source,utm_medium,session_visitor_id,user_id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	type pair struct{ name, visitor string }
	type key struct{ source, medium string }
	channels, ai := map[pair]struct{}{}, map[pair]struct{}{}
	counts, sources := map[string]int64{}, map[string]int64{}
	classified := map[key]string{}
	var retained int64
	for rows.Next() {
		var source, medium, hash, user string
		if err = rows.Scan(&source, &medium, &hash, &user); err != nil {
			return nil, nil, err
		}
		if hash == "" {
			hash = user
		}
		k := key{source, medium}
		channel, ok := classified[k]
		if !ok {
			channel = nativeChannel(source, medium)
			classified[k] = channel
			retained += 64 + int64(len(source)+len(medium))
		}
		p := pair{channel, hash}
		if _, ok := channels[p]; !ok {
			channels[p] = struct{}{}
			if _, exists := counts[channel]; !exists {
				retained += 64 + int64(len(channel))
			}
			counts[channel]++
			retained += 96 + int64(len(channel)+len(hash))
		}
		if channel == "ai" {
			p = pair{source, hash}
			if _, ok := ai[p]; !ok {
				ai[p] = struct{}{}
				if _, exists := sources[source]; !exists {
					retained += 64 + int64(len(source))
				}
				sources[source]++
				retained += 96 + int64(len(source)+len(hash))
			}
		}
		if retained > budget {
			channels, ai, counts, sources, classified = nil, nil, nil, nil, nil
			if err = rows.Close(); err != nil {
				return nil, nil, err
			}
			return a.nativeChannelsSQL(ctx, site, r, q)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	return nativeRankedRows(counts, len(counts)), nativeRankedRows(sources, 200), nil
}
func (a *App) nativeChannelsSQL(ctx context.Context, site int64, r Range, q url.Values) ([]Row, []Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	channels, sources := a.newNativeRuns(ctx), a.newNativeRuns(ctx)
	defer channels.close()
	defer sources.close()
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_visitor_id,user_id,referrer_source,utm_medium FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var visitor, user, source, medium string
	var lastSource, lastMedium, channel string
	for rows.Next() {
		if err = rows.Scan(&visitor, &user, &source, &medium); err != nil {
			return nil, nil, err
		}
		if visitor == "" {
			visitor = user
		}
		visitor = nativeKey(visitor)
		if channel == "" || source != lastSource || medium != lastMedium {
			channel = nativeChannel(source, medium)
			lastSource, lastMedium = source, medium
		}
		if err = channels.add(channel, visitor); err != nil {
			return nil, nil, err
		}
		if channel == "ai" {
			if err = sources.add(source, visitor); err != nil {
				return nil, nil, err
			}
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	ch, err := channels.rank(true, 200)
	if err != nil {
		return nil, nil, err
	}
	src, err := sources.rank(true, 200)
	return ch, src, err
}

func (a *App) nativeFrozenRange(ctx context.Context, r Range) (Range, error) {
	if r.maxEventID == nil {
		var sequence int64
		if err := a.rdb.QueryRowContext(ctx, "SELECT seq FROM opendb_sequences() WHERE name='events_v2'").Scan(&sequence); err != nil {
			return r, err
		}
		r.maxEventID = &sequence
	}
	return r, nil
}
