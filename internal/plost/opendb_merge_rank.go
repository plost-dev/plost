package plost

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

func insertNativeRank(out []Row, group Row, limit int) []Row {
	i := sort.Search(len(out), func(i int) bool {
		return out[i].Value < group.Value || out[i].Value == group.Value && out[i].Name > group.Name
	})
	if i >= limit {
		return out
	}
	if len(out) < limit {
		out = append(out, Row{})
	}
	copy(out[i+1:], out[i:])
	out[i] = group
	return out
}

// Items are already ordered by label and then visitor. Keep only the
// requested winners even when almost every pathname or title is unique.
func (r *nativeRuns) rank(distinct bool, limit int) ([]Row, error) {
	return r.rankObserved(distinct, limit, nil)
}
func (r *nativeRuns) rankObserved(distinct bool, limit int, observed *propertyCounts) ([]Row, error) {
	out := []Row{}
	var group Row
	finish := func() {
		if group.Value == 0 {
			return
		}
		observed.observe(group)
		out = insertNativeRank(out, group, limit)
	}
	err := r.each(func(x runItem) error {
		if group.Name != x.key {
			finish()
			group = Row{Name: x.key}
		}
		if distinct {
			group.Value++
		} else {
			group.Value += x.n
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	finish()
	return out, nil
}

func (a *App) nativeRanking(ctx context.Context, site int64, r Range, q url.Values, column, extra string, distinct bool, limit int) ([]Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runs := a.newNativeRuns(ctx)
	defer runs.close()
	w, args := where(site, r, q)
	fields := column
	if distinct {
		fields += ",session_visitor_id,user_id"
	}
	rows, err := a.rdb.QueryContext(ctx, "SELECT "+fields+" FROM events_v2 WHERE "+w+extra, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var label, visitor, user string
	for rows.Next() {
		if distinct {
			if err = rows.Scan(&label, &visitor, &user); err != nil {
				return nil, err
			}
			if visitor == "" {
				visitor = user
			}
			visitor = nativeKey(visitor)
		} else if err = rows.Scan(&label); err != nil {
			return nil, err
		}
		if err = runs.add(label, visitor); err != nil {
			return nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	return runs.rank(distinct, limit)
}

// Match OpenDB json_each + CAST(... AS TEXT) for scalar event properties.
func propertyScalar(v any) (string, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return "1", true
		}
		return "0", true
	case string:
		return x, true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return strconv.FormatInt(n, 10), true
		}
		if f, err := x.Float64(); err == nil {
			return strconv.FormatFloat(f, 'f', -1, 64), true
		}
	}
	return "", false
}

func (a *App) nativeProperties(ctx context.Context, site int64, r Range, q url.Values) ([]Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	runs := a.newNativeRuns(ctx)
	defer runs.close()
	w, args := where(site, r, q)
	var compact *coldProperties
	if h := historyWork(ctx); h != nil && h.coldRows != nil && r.maxEventID != nil {
		if scratch, release := coldWorkspace(); scratch != nil {
			defer release()
			compact = newColdProperties(scratch, *r.maxEventID)
		}
	}
	// Consecutive identical payloads can be decoded once. Preserve the full
	// multiplicity for every scalar, including duplicate array values.
	var name, raw, prevName, prevRaw string
	var repeats int64
	flush := func() error {
		if repeats == 0 {
			return nil
		}
		add := func(key string) error {
			if compact != nil {
				if compact.add(key, repeats) {
					return nil
				}
				if err := compact.drain(ctx, runs); err != nil {
					return err
				}
				compact = nil
			}
			return runs.addCount(key, "", repeats)
		}
		if compact != nil {
			if ok, err := plainProperties(prevName, prevRaw, add); ok {
				return err
			}
		}
		return eachProperty(prevName, prevRaw, add)
	}
	err = opendb.ScanProjection(ctx, a.rdb, "SELECT name,props FROM events_v2 WHERE "+w+" AND name<>'pageview' AND name<>'404' AND name<>'Scroll Depth'", args, []any{&name, &raw}, func() error {
		if repeats > 0 && (name != prevName || raw != prevRaw) {
			if err := flush(); err != nil {
				return err
			}
			repeats = 0
		}
		prevName, prevRaw = name, raw
		repeats++
		return nil
	})
	if err != nil {
		return nil, err
	}
	if err = flush(); err != nil {
		return nil, err
	}
	var observed *propertyCounts
	if h := historyWork(ctx); h != nil && h.kind != historySummary {
		observed = &propertyCounts{counts: map[string]int64{}, left: 1 << 20}
		h.next.properties = observed
	}
	if compact != nil {
		return compact.rank(ctx, observed)
	}
	return runs.rankObserved(false, 200, observed)
}

func eachProperty(name, raw string, add func(string) error) error {
	var err error
	if raw == "{}" {
		return nil
	}
	var props any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err = dec.Decode(&props); err != nil {
		return err
	}
	if _, err = dec.Token(); err != io.EOF {
		return errors.New("invalid event properties")
	}
	emit := func(k string, v any) error {
		if value, ok := propertyScalar(v); ok {
			return add(name + " · " + k + " · " + value)
		}
		return nil
	}
	switch data := props.(type) {
	case map[string]any:
		for k, v := range data {
			if err = emit(k, v); err != nil {
				return err
			}
		}
	case []any:
		for i, v := range data {
			if err = emit(strconv.Itoa(i), v); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *App) nativeHeatmap(ctx context.Context, site int64, week Range, q url.Values, loc *time.Location) ([]map[string]any, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	week, err = a.nativeFrozenRange(ctx, week)
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for i := 0; i < 7; i++ {
		day := week
		day.From = week.From.AddDate(0, 0, i)
		day.To = minTime(week.From.AddDate(0, 0, i+1), week.To)
		if !day.From.Before(day.To) {
			continue
		}
		counts, err := a.nativeHourCounts(ctx, site, day, q, loc)
		if err != nil {
			return nil, err
		}
		for h, n := range counts {
			if n > 0 {
				out = append(out, map[string]any{"date": day.From.Format("2006-01-02"), "dow": (int(day.From.Weekday())+6)%7 + 1, "hour": int64(h), "value": n})
			}
		}
	}
	return out, nil
}
func (a *App) nativeHourCounts(ctx context.Context, site int64, r Range, q url.Values, loc *time.Location) ([24]int64, error) {
	var counts [24]int64
	runs := a.newNativeRuns(ctx)
	defer runs.close()
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT timestamp,session_visitor_id,user_id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return counts, err
	}
	defer rows.Close()
	var at int64
	var hash, user string
	for rows.Next() {
		if err = rows.Scan(&at, &hash, &user); err != nil {
			return counts, err
		}
		if hash == "" {
			hash = user
		}
		if err = runs.add(string(rune(time.Unix(at, 0).In(loc).Hour())), nativeKey(hash)); err != nil {
			return counts, err
		}
	}
	if err = rows.Err(); err != nil {
		return counts, err
	}
	err = runs.each(func(x runItem) error {
		if len(x.key) != 1 || x.key[0] >= 24 {
			return errors.New("invalid hour")
		}
		counts[x.key[0]]++
		return nil
	})
	return counts, err
}

// Select the endpoints in timestamp, id order for each session before
// deduplicating visitors per path. Ties and empty session IDs are significant.
func (a *App) mergePageEnds(ctx context.Context, site int64, r Range, q url.Values) ([]Row, []Row, error) {
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	sessions, entry, exit := a.newNativeRuns(ctx), a.newNativeRuns(ctx), a.newNativeRuns(ctx)
	defer sessions.close()
	defer entry.close()
	defer exit.close()
	w, args := where(site, r, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT session_id,pathname,session_visitor_id,user_id,timestamp,id FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var sid, path, hash, user string
	var at, id int64
	var buf []byte
	for rows.Next() {
		if err = rows.Scan(&sid, &path, &hash, &user, &at, &id); err != nil {
			return nil, nil, err
		}
		if hash == "" {
			hash = user
		}
		hash = nativeKey(hash)
		buf = binary.BigEndian.AppendUint64(buf[:0], uint64(at)^(1<<63))
		buf = binary.BigEndian.AppendUint64(buf, uint64(id)^(1<<63))
		buf = binary.AppendUvarint(buf, uint64(len(hash)))
		buf = append(buf, hash...)
		buf = append(buf, path...)
		if err = sessions.add(nativeKey(sid), string(buf)); err != nil {
			return nil, nil, err
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	add := func(dst *nativeRuns, data string) error {
		if len(data) < 17 {
			return errors.New("invalid page endpoint")
		}
		size, n := binary.Uvarint([]byte(data[16:]))
		if n <= 0 || size > uint64(len(data)-16-n) {
			return errors.New("invalid endpoint visitor")
		}
		data = data[16+n:]
		return dst.add(data[size:], data[:size])
	}
	var prev runItem
	err = sessions.each(func(x runItem) error {
		if prev.n == 0 || x.key != prev.key {
			if prev.n > 0 {
				if e := add(exit, prev.value); e != nil {
					return e
				}
			}
			if e := add(entry, x.value); e != nil {
				return e
			}
		}
		prev = x
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if prev.n > 0 {
		if err = add(exit, prev.value); err != nil {
			return nil, nil, err
		}
	}
	first, err := entry.rank(true, 200)
	if err != nil {
		return nil, nil, err
	}
	last, err := exit.rank(true, 200)
	return first, last, err
}
