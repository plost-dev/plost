package plost

import (
	"context"
	"encoding/binary"
	"errors"
	"net/url"
	"sync"
)

// Two bits per event record the session endpoints found while computing the
// calendar. Sparse or imported IDs outside the budget use the regular sorter.
type nativeEndpoints struct {
	bits  []byte
	maxID int64
}

func (e *nativeEndpoints) mark(id int64, flag byte) {
	if e.bits == nil {
		return
	}
	if id < 1 || id > e.maxID {
		e.bits = nil
		return
	}
	e.bits[id/4] |= flag << (2 * (id % 4))
}

type nativeHistoryKey struct{}
type nativeHistory struct {
	query nativeVisitQuery
	load  func() (map[string][]Row, error)
}

func (a *App) historyPages(ctx context.Context, site int64, r Range, q url.Values) (map[string][]Row, error) {
	if work := historyWork(ctx); work != nil && work.coldRows != nil && work.coldQuery == nativeDimensionQuery(a, site, r, q) {
		return work.coldRows, nil
	}
	h, _ := ctx.Value(nativeHistoryKey{}).(*nativeHistory)
	if h == nil || h.query != nativeDimensionQuery(a, site, r, q) {
		return nil, nil
	}
	return h.load()
}

// A full report already scans all sessions. Retain only the endpoint flags
// for a second narrow page scan, never a second copy of the session payload.
func (a *App) historyCalendar(ctx context.Context, site int64, r Range, q url.Values) (context.Context, Overview, []Point, error) {
	bounds, err := a.reportBounds(ctx, site, r, q)
	if err != nil {
		return ctx, Overview{}, nil, err
	}
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return ctx, Overview{}, nil, err
	}
	defer release()
	budget := nativeQueryBudget() / 2
	o, p, err := a.nativeCalendarSummary(ctx, site, r, q, bounds, budget)
	if !errors.Is(err, errSummaryBudget) {
		return ctx, o, p, err
	}
	ends := &nativeEndpoints{maxID: *r.maxEventID, bits: make([]byte, *r.maxEventID/4+1)}
	o, p, err = a.mergeCalendarWithEnds(ctx, site, r, q, bounds, ends)
	if err != nil || ends.bits == nil {
		return ctx, o, p, err
	}
	if work := historyWork(ctx); work != nil {
		work.next.ends = ends
	}
	return a.withHistoryEnds(ctx, site, r, q, ends), o, p, nil
}
func (a *App) withHistoryEnds(ctx context.Context, site int64, r Range, q url.Values, ends *nativeEndpoints) context.Context {
	h := &nativeHistory{query: nativeDimensionQuery(a, site, r, q)}
	h.load = sync.OnceValues(func() (map[string][]Row, error) {
		return a.historyPageRanks(ctx, site, r, q, ends)
	})
	return context.WithValue(ctx, nativeHistoryKey{}, h)
}

func (a *App) historyPageRanks(ctx context.Context, site int64, r Range, q url.Values, ends *nativeEndpoints) (map[string][]Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runs := a.newNativeRuns(ctx)
	defer runs.close()
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT id,pathname,session_visitor_id,user_id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var path, hash, user string
	var id int64
	var buf []byte
	for rows.Next() {
		if err = rows.Scan(&id, &path, &hash, &user); err != nil {
			return nil, err
		}
		if id < 1 || id > ends.maxID {
			return nil, errors.New("invalid history event ID")
		}
		flag := ends.flags(id)
		if hash == "" {
			hash = user
		}
		visitor := nativeKey(hash)
		buf = binary.AppendUvarint(buf[:0], uint64(len(visitor)))
		buf = append(buf, visitor...)
		buf = append(buf, flag)
		if err = runs.add(path, string(buf)); err != nil {
			return nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	return runs.historyRanks()
}

// Records sort by path and then by visitor with a one-byte suffix. A
// length prefix keeps arbitrary imported visitor IDs grouped even when
// one ID is a prefix of another.
func (r *nativeRuns) historyRanks() (map[string][]Row, error) {
	out := map[string][]Row{"pathname": {}, "pageVisitors": {}, "entryPages": {}, "exitPages": {}}
	var observed *pathCounts
	if work := historyWork(r.ctx); work != nil && work.kind == historyFull {
		observed = &pathCounts{labels: map[string][4]int64{}, left: 1 << 20}
		work.next.paths = observed
	}
	var path, prev string
	var flags byte
	var views, users, entry, exit int64
	finishVisitor := func() {
		if flags&1 != 0 {
			entry++
		}
		if flags&2 != 0 {
			exit++
		}
		flags = 0
	}
	finishPath := func() {
		if views == 0 {
			return
		}
		finishVisitor()
		observed.observe(path, views, users, entry, exit)
		out["pathname"] = insertNativeRank(out["pathname"], Row{Name: path, Value: views}, 50)
		if path != "" {
			out["pageVisitors"] = insertNativeRank(out["pageVisitors"], Row{Name: path, Value: users}, 200)
		}
		if entry > 0 {
			out["entryPages"] = insertNativeRank(out["entryPages"], Row{Name: path, Value: entry}, 200)
		}
		if exit > 0 {
			out["exitPages"] = insertNativeRank(out["exitPages"], Row{Name: path, Value: exit}, 200)
		}
	}
	err := r.each(func(item runItem) error {
		n := len(item.value) - 1
		if n < 0 || item.value[n] > 3 {
			return errors.New("invalid history page flags")
		}
		visitor := item.value[:n]
		if views == 0 || path != item.key {
			finishPath()
			path = item.key
			views, users, entry, exit = 0, 0, 0, 0
		}
		if users == 0 || prev != visitor {
			finishVisitor()
			users++
			prev = visitor
		}
		views += item.n
		flags |= item.value[n]
		return nil
	})
	if err != nil {
		return nil, err
	}
	finishPath()
	return out, nil
}
