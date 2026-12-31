package plost

import (
	"context"
	"maps"
	"net/url"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// Only append-only, unfiltered history can advance a checkpoint. Keep a
// separate calendar for summary-only traffic so it cannot evict the full
// dashboard on every refresh. Never retain a request, credentials or live data.
type historyStore struct {
	mu                   sync.Mutex
	generation           uint64
	full, summary, parts *historyCheckpoint
	calendar             *calendarFlight
}

func (s *historyStore) clear() {
	s.mu.Lock()
	s.generation++
	if s.calendar != nil {
		close(s.calendar.done)
		s.calendar = nil
	}
	s.full, s.summary, s.parts = nil, nil, nil
	s.mu.Unlock()
}

type historyCheckpoint struct {
	site           int64
	zone, interval string
	rng            Range
	// Unaveraged counts (including the bounce numerator and duration sum).
	totals     Overview
	points     []Point
	ends       *nativeEndpoints
	paths      *pathCounts
	panels     Report
	properties *propertyCounts
}

type historyKind uint8

const (
	historySummary historyKind = iota
	historyFull
	historyParts
)

type historyUpdate struct {
	coldQuery                                  nativeVisitQuery
	coldRows                                   map[string][]Row // only for this fixed-watermark computation
	kind                                       historyKind
	generation                                 uint64
	next                                       historyCheckpoint
	ready, reusePages, reuseEvents, changedGeo bool
	details                                    map[string][]Row
}
type historyUpdateKey struct{}

func historyWork(ctx context.Context) *historyUpdate {
	h, _ := ctx.Value(historyUpdateKey{}).(*historyUpdate)
	return h
}

func historyEnd(r Range) int64 {
	if r.eventCutoff != 0 {
		return min(r.To.Unix(), r.eventCutoff)
	}
	return r.To.Unix()
}

func (c *historyCheckpoint) fits(next *historyCheckpoint) bool {
	return c != nil && c.site == next.site && c.zone == next.zone && c.interval == next.interval &&
		c.rng.From.Equal(next.rng.From) && !next.rng.To.Before(c.rng.To) &&
		historyEnd(c.rng) <= historyEnd(next.rng) && *c.rng.maxEventID <= *next.rng.maxEventID
}

func (a *App) startHistory(ctx context.Context, site int64, r Range, q url.Values, kind historyKind) (context.Context, *historyUpdate, error) {
	if r.Period != "all" || r.maxEventID == nil || q.Has("channel") || len(q.Get("interval")) > 16 || ctx.Value(reportObserverKey{}) != nil {
		return ctx, nil, nil
	}
	for k := range filterColumns {
		if q.Has(k) {
			return ctx, nil, nil
		}
	}
	id := *r.maxEventID
	r.maxEventID = &id
	h := &historyUpdate{kind: kind, next: historyCheckpoint{site: site, zone: r.From.Location().String(), interval: q.Get("interval"), rng: r}}
	s := &a.history
	finish, err := s.beginCalendar(ctx, h)
	if err != nil {
		return ctx, nil, err
	}
	if finish != nil {
		defer finish()
	}
	s.mu.Lock()
	if s.generation != h.generation {
		s.mu.Unlock()
		return ctx, nil, snapshotExpired()
	}
	prev := s.full
	if kind == historyParts {
		prev = s.parts
	}
	if kind == historySummary && s.summary.fits(&h.next) && (!prev.fits(&h.next) || *s.summary.rng.maxEventID > *prev.rng.maxEventID || historyEnd(s.summary.rng) > historyEnd(prev.rng)) {
		prev = s.summary
	}
	s.mu.Unlock()
	if prev.fits(&h.next) {
		if kind == historyParts {
			d, err := a.readHistoryDelta(ctx, h, prev)
			if err == nil {
				h.updatePanels(prev, d)
			} else if err != errSummaryBudget {
				return ctx, nil, err
			}
		} else if kind == historySummary && *prev.rng.maxEventID == id && historyEnd(prev.rng) == historyEnd(r) && prev.rng.To.Equal(r.To) {
			h.next.totals, h.next.points, h.ready = prev.totals, prev.points, true
		} else if err := a.advanceHistory(ctx, h, prev, q); err != nil {
			return ctx, nil, err
		}
	}
	if err := a.tryCompactHistory(ctx, h, q); err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, historyUpdateKey{}, h), h, nil
}

// Capture exact numerators before division, never reconstruct them from
// rounded rates. This is called only by the calendar pass.
func finishCalendar(ctx context.Context, total *Overview, points []Point) {
	if h := historyWork(ctx); h != nil {
		h.next.totals = *total
		h.next.points = slices.Clone(points)
	}
	averageVisits(total, points)
}
func (h *historyUpdate) calendar() (Overview, []Point) {
	o, p := h.next.totals, slices.Clone(h.next.points)
	averageVisits(&o, p)
	return o, p
}

func clonePanels(r Report) Report {
	p := Report{Sources: slices.Clone(r.Sources), Pages: slices.Clone(r.Pages), Countries: slices.Clone(r.Countries),
		Regions: slices.Clone(r.Regions), Cities: slices.Clone(r.Cities), Browsers: slices.Clone(r.Browsers), OS: slices.Clone(r.OS), Devices: slices.Clone(r.Devices), Languages: slices.Clone(r.Languages), Screens: slices.Clone(r.Screens), Events: slices.Clone(r.Events), Details: map[string]any{}}
	for k, v := range r.Details {
		if rows, ok := v.([]Row); ok {
			p.Details[k] = slices.Clone(rows)
		}
	}
	return p
}

func (a *App) publishHistory(h *historyUpdate, r Report) {
	if h == nil || h.kind != historyParts && len(h.next.points) == 0 {
		return
	}
	if h.kind != historySummary {
		budget := 2 << 20
		cost := func(rows []Row) {
			for _, v := range rows {
				budget -= 32 + len(v.Name)
			}
		}
		for _, rows := range [][]Row{r.Sources, r.Pages, r.Countries, r.Browsers, r.OS, r.Devices, r.Languages, r.Screens, r.Events} {
			cost(rows)
		}
		for _, v := range r.Regions {
			budget -= 64 + len(v.Country) + len(v.Name)
		}
		for _, v := range r.Cities {
			budget -= 80 + len(v.Country) + len(v.Name) + len(v.Label)
		}
		for _, v := range r.Details {
			if rows, ok := v.([]Row); ok {
				cost(rows)
			}
		}
		if budget < 0 {
			return
		}
		h.next.panels = clonePanels(r)
	}
	s := &a.history
	s.mu.Lock()
	defer s.mu.Unlock()
	dest := &s.summary
	if h.kind == historyParts {
		dest = &s.parts
	} else if h.kind == historyFull {
		dest = &s.full
	}
	if s.generation != h.generation || (*dest) != nil && *(*dest).rng.maxEventID > *h.next.rng.maxEventID {
		return
	}
	c := h.next
	*dest = &c
}

type historyView struct {
	labels           *historyLabels
	at, id           int64
	visitor, session string
}
type historyDelta struct {
	views                       []historyView
	events, properties, missing map[string]int64
	geo                         bool
	remaining                   int
}

// Two disjoint slices: later commits (including backfills), and previously
// committed events which have only now crossed the time cutoff.
func (a *App) readHistoryDelta(ctx context.Context, h *historyUpdate, prev *historyCheckpoint) (*historyDelta, error) {
	d := &historyDelta{missing: map[string]int64{}, remaining: 2 << 20, events: map[string]int64{}, properties: map[string]int64{}}
	r := h.next.rng
	var count int
	read := func(part Range, after int64) error {
		w, args := where(prev.site, part, nil)
		if after >= 0 {
			w += " AND id>?"
			args = append(args, after)
		}
		fields := "id,timestamp,session_visitor_id,user_id," + visitSQL
		if h.kind != historySummary {
			fields += ",name,props,region,city"
			if h.kind == historyFull && prev.paths != nil {
				fields += rankProjection
			} else {
				fields += ",pathname"
			}
		} else {
			w += " AND name='pageview'"
		}
		rows, err := a.rdb.QueryContext(ctx, "SELECT "+fields+" FROM events_v2 WHERE "+w, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		var v historyView
		var user, raw, region, city, path string
		name := "pageview"
		dest := []any{&v.id, &v.at, &v.visitor, &user, &v.session}
		if h.kind != historySummary {
			dest = append(dest, &name, &raw, &region, &city)
			if h.kind == historyFull && prev.paths != nil {
				v.labels = &historyLabels{}
				dest = v.labels.dest(dest)
			} else {
				dest = append(dest, &path)
			}
		}
		for rows.Next() {
			count++
			if count > 4096 {
				return errSummaryBudget
			}
			if err = rows.Scan(dest...); err != nil {
				return err
			}
			if v.visitor == "" {
				v.visitor = user
			}
			d.remaining -= 192 + len(v.visitor) + len(v.session) + len(name) + len(raw)
			if d.remaining < 0 {
				return errSummaryBudget
			}
			if name == "pageview" {
				d.geo = d.geo || region != "" || city != ""
				row := v
				if v.labels != nil {
					l := *v.labels
					d.remaining -= l.size()
					if d.remaining < 0 {
						return errSummaryBudget
					}
					row.labels = &l
				}
				d.views = append(d.views, row)
				continue
			}
			d.events[name]++
			if name == "404" {
				if v.labels != nil {
					path = v.labels.path
				}
				d.remaining -= len(path)
				if d.remaining < 0 {
					return errSummaryBudget
				}
				d.missing[path]++
			}
			if name != "404" && name != "Scroll Depth" && prev.panels.Details["properties"] != nil {
				if err = eachProperty(name, raw, func(k string) error {
					d.remaining -= 96 + len(k)
					if d.remaining < 0 {
						return errSummaryBudget
					}
					d.properties[k]++
					return nil
				}); err != nil {
					return errSummaryBudget // defer malformed properties to the requested panel
				}
			}
		}
		return rows.Err()
	}
	old := *prev.rng.maxEventID
	if old < *r.maxEventID {
		if err := read(r, old); err != nil {
			return nil, err
		}
	}
	if historyEnd(prev.rng) < historyEnd(r) {
		r.From = time.Unix(historyEnd(prev.rng), 0)
		r.maxEventID = &old
		if err := read(r, -1); err != nil {
			return nil, err
		}
	}
	if len(d.missing) > 0 {
		if oldRows, ok := prev.panels.Details["notFoundPages"].([]Row); ok && len(oldRows) == 200 {
			if err := a.countOldMissing(ctx, prev, oldRows, d.missing); err != nil {
				return nil, err
			}
		}
	}
	return d, nil
}

// Counts only increase, so the old winners plus the changed paths are
// sufficient. Look up any off-list path before comparing it to the cutoff.
func (a *App) countOldMissing(ctx context.Context, c *historyCheckpoint, winners []Row, add map[string]int64) error {
	need := map[string]bool{}
	for path := range add {
		need[path] = true
	}
	for _, row := range winners {
		delete(need, row.Name)
	}
	if len(need) == 0 {
		return nil
	}
	w, args := where(c.site, c.rng, nil)
	rows, err := opendb.QueryTextCandidates(ctx, a.rdb, "SELECT pathname FROM events_v2 WHERE "+w+" AND name='404'", args, opendb.TextCandidate{Column: 0, Keys: need})
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var path string
		if e := rows.Scan(&path); e != nil {
			return e
		}
		if need[path] {
			add[path]++
		}
	}
	return rows.Err()
}

func (a *App) advanceHistory(ctx context.Context, h *historyUpdate, prev *historyCheckpoint, q url.Values) error {
	r := h.next.rng
	bounds, err := a.reportBounds(ctx, prev.site, r, q)
	if err != nil {
		return err
	}
	if len(bounds) <= len(prev.points) {
		return nil
	}
	for i, p := range prev.points {
		if p.At != bounds[i].Unix() {
			return nil
		}
	}
	d, err := a.readHistoryDelta(ctx, h, prev)
	if err == errSummaryBudget {
		return nil
	}
	if err != nil {
		return err
	}
	points := make([]Point, len(bounds)-1)
	copy(points, prev.points)
	for i := len(prev.points); i < len(points); i++ {
		points[i].At = bounds[i].Unix()
	}
	h.next.totals, h.next.points = prev.totals, points
	if h.kind != historySummary {
		h.next.ends = prev.ends
		if len(d.views) == 0 {
			h.next.paths = prev.paths
		}
	}
	if len(d.views) > 0 {
		if err = a.applyHistoryViews(ctx, h, prev, d.views, bounds); err != nil {
			return err
		}
	}
	h.ready = true
	if h.kind != historySummary {
		h.updatePanels(prev, d)
	}
	return nil
}

type historySession struct {
	first, last, firstID, lastID, count int64
}

func (s *historySession) add(at, id int64) {
	if s.count == 0 || at < s.first || at == s.first && id < s.firstID {
		s.first, s.firstID = at, id
	}
	if s.count == 0 || at > s.last || at == s.last && id > s.lastID {
		s.last, s.lastID = at, id
	}
	s.count++
}

// Stream the previous slice once, copying candidate rows without sorting or spilling.
// State scales with the batch, never with the number of historic visitors.
func (a *App) applyHistoryViews(ctx context.Context, h *historyUpdate, prev *historyCheckpoint, views []historyView, bounds []time.Time) error {
	type visitorBucket struct {
		visitor string
		bucket  int
	}
	bucket := func(at int64) int {
		return sort.Search(len(bounds)-1, func(i int) bool { return at < bounds[i+1].Unix() })
	}
	visitors := map[string]bool{}
	buckets := map[visitorBucket]bool{}
	visits := map[string]*historySession{}
	for _, v := range views {
		visitors[v.visitor] = true
		buckets[visitorBucket{v.visitor, bucket(v.at)}] = true
		visits[v.session] = &historySession{}
	}
	w, args := where(prev.site, prev.rng, nil)
	var ranks *rankDelta
	fields := "id,timestamp,session_visitor_id,user_id," + visitSQL
	var oldLabels historyLabels
	if h.kind == historyFull {
		ranks = newRankDelta(prev, views)
		if ranks != nil {
			fields += rankProjection
		}
	}
	sessions := make(map[string]bool, len(visits))
	for session := range visits {
		sessions[session] = true
	}
	// Projected order: id, time, visitor, fallback, session, then path and title.
	candidates := []opendb.TextCandidate{{Column: 2, Keys: visitors}, {Column: 3, Keys: visitors}, {Column: 4, Keys: sessions}}
	if ranks != nil {
		candidates = ranks.candidates(candidates)
	}
	rows, err := opendb.QueryTextCandidates(ctx, a.rdb, "SELECT "+fields+" FROM events_v2 WHERE "+w+" AND name='pageview'", args, candidates...)
	if err != nil {
		return err
	}
	defer rows.Close()
	var v historyView
	var user string
	dest := []any{&v.id, &v.at, &v.visitor, &user, &v.session}
	if ranks != nil {
		dest = oldLabels.dest(dest)
	}
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		if v.visitor == "" {
			v.visitor = user
		}
		_, touched := visitors[v.visitor]
		if ranks != nil && ranks.left >= 0 {
			ranks.prior(prev, v, &oldLabels, touched, visits[v.session] != nil)
		}
		if touched {
			visitors[v.visitor] = false
			delete(buckets, visitorBucket{v.visitor, bucket(v.at)})
		}
		if s := visits[v.session]; s != nil {
			s.add(v.at, v.id)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	c := &h.next
	if c.ends != nil {
		id := *c.rng.maxEventID
		c.ends = &nativeEndpoints{bits: make([]byte, id/4+1), maxID: id}
		copy(c.ends.bits, prev.ends.bits)
	}
	for _, fresh := range visitors {
		if fresh {
			c.totals.Visitors++
		}
	}
	for key := range buckets {
		c.points[key.bucket].Visitors++
	}
	adjust := func(s *historySession, sign int64) {
		if s.count == 0 {
			return
		}
		if c.ends != nil {
			if sign < 0 {
				c.ends.bits[s.firstID/4] &^= 1 << (2 * (s.firstID % 4))
				c.ends.bits[s.lastID/4] &^= 2 << (2 * (s.lastID % 4))
			} else {
				c.ends.mark(s.firstID, 1)
				c.ends.mark(s.lastID, 2)
			}
		}
		p := &c.points[bucket(s.first)]
		p.Visits += sign
		c.totals.Visits += sign
		duration := float64((s.last - s.first) * sign)
		p.Duration += duration
		c.totals.Duration += duration
		if s.count == 1 {
			p.BounceRate += float64(sign)
			c.totals.BounceRate += float64(sign)
		}
	}
	for _, s := range visits {
		adjust(s, -1)
	}
	for _, v := range views {
		c.totals.Pageviews++
		c.points[bucket(v.at)].Pageviews++
		visits[v.session].add(v.at, v.id)
	}
	for _, s := range visits {
		adjust(s, 1)
	}
	h.reusePages = ranks.finish(h, prev, views)
	return ctx.Err()
}

// A full top-K list alone cannot tell whether a new label had earlier
// occurrences. For properties keep every frequent label, plus a certified
// upper bound on every omitted count. Never publish a tie at the boundary.
type propertyCounts struct {
	counts map[string]int64
	tail   int64
	left   int
}

func (p *propertyCounts) observe(row Row) {
	if p == nil {
		return
	}
	if row.Value < 8 || p.left < 96+len(row.Name) {
		p.tail = max(p.tail, row.Value)
		return
	}
	p.left -= 96 + len(row.Name)
	p.counts[row.Name] = row.Value
}
func (p *propertyCounts) advance(changes map[string]int64) (*propertyCounts, []Row) {
	if p == nil {
		return nil, nil
	}
	next := &propertyCounts{counts: maps.Clone(p.counts), tail: p.tail, left: p.left}
	for k, n := range changes {
		if _, ok := next.counts[k]; ok {
			next.counts[k] += n
		} else {
			next.tail = max(next.tail, p.tail+n)
		}
	}
	rows := nativeRankedRows(next.counts, 200)
	if len(rows) < 200 || rows[199].Value <= next.tail {
		return nil, nil
	}
	return next, slices.Clone(rows)
}

func addEventCounts(rows []Row, events map[string]int64, limit int) ([]Row, bool) {
	if len(events) == 0 {
		return rows, true
	}
	counts := map[string]int64{}
	for _, row := range rows {
		counts[row.Name] = row.Value
	}
	for k, n := range events {
		if _, ok := counts[k]; !ok && len(rows) >= limit {
			return nil, false
		}
		counts[k] += n
	}
	return slices.Clone(nativeRankedRows(counts, limit)), true
}
func (h *historyUpdate) updatePanels(prev *historyCheckpoint, d *historyDelta) {
	p := h.next.panels
	if !h.reusePages {
		p = clonePanels(prev.panels)
	}
	h.details = make(map[string][]Row)
	for k, v := range p.Details {
		h.details[k] = v.([]Row)
	}
	h.changedGeo = d.geo
	h.reusePages = h.reusePages || len(d.views) == 0
	if !h.reusePages {
		for key := range reportPartColumns {
			delete(h.details, key)
		}
		for _, k := range []string{"pageVisitors", "titles", "hostnames", "entryPages", "exitPages", "utm", "utmMediums", "campaigns", "channels", "aiSources"} {
			delete(h.details, k)
		}
	}
	p.Events, h.reuseEvents = addEventCounts(p.Events, d.events, 50)
	if old, ok := h.details["notFoundPages"]; ok && len(d.missing) > 0 {
		for _, row := range old {
			d.missing[row.Name] += row.Value
		}
		h.details["notFoundPages"] = slices.Clone(nativeRankedRows(d.missing, 200))
	}
	for name, panel := range map[string]string{"File Download": "downloads", "Outbound Link: Click": "outbound", "Button Click": "buttons", "Form Submit": "forms"} {
		if d.events[name] != 0 {
			delete(h.details, panel)
		}
	}
	delete(d.events, "404")
	delete(d.events, "Scroll Depth")
	if rows, ok := addEventCounts(h.details["eventCounts"], d.events, 200); ok && h.details["eventCounts"] != nil {
		h.details["eventCounts"] = rows
	} else {
		delete(h.details, "eventCounts")
	}
	if len(d.properties) == 0 {
		h.next.properties = prev.properties
	} else if counts, rows := prev.properties.advance(d.properties); counts != nil {
		h.next.properties = counts
		h.details["properties"] = rows
	} else {
		delete(h.details, "properties")
	}
	h.next.panels = p
}

// Partial dashboard requests have independent cutoffs. Save only static
// rankings, never map settings, plugin permissions, live rows or heatmaps.
func (a *App) publishHistoryParts(h *historyUpdate, result map[string]any) {
	if h == nil {
		return
	}
	rows := map[string]any{}
	for k, v := range h.details {
		rows[k] = v
	}
	for k, v := range result {
		if reportPartColumns[k] != "" {
			rows[k] = v
		}
	}
	if details, ok := result["details"].(map[string]any); ok {
		for k, v := range details {
			if _, ok := v.([]Row); ok {
				rows[k] = v
			}
		}
	}
	a.publishHistory(h, Report{Details: rows})
}
