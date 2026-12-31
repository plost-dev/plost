package plost

import (
	"github.com/plost-dev/plost/internal/opendb"
	"maps"
	"slices"
)

// A path outside this dictionary cannot have more than tail pageviews,
// so none of its three distinct counts can exceed tail either.
type pathCounts struct {
	labels map[string][4]int64
	tail   int64
	left   int
}

func (p *pathCounts) observe(path string, views, users, entry, exit int64) {
	if p == nil {
		return
	}
	if views < 8 || p.left < len(path)+128 {
		p.tail = max(p.tail, views)
		return
	}
	p.left -= len(path) + 128
	p.labels[path] = [4]int64{views, users, entry, exit}
}

type pathVisitor struct{ path, visitor string }
type pathMembership struct {
	seen         bool
	old, current [2]int
}
type pathAdjustment struct {
	members map[pathVisitor]*pathMembership
	oldEnds map[int64]*pathMembership
	changes map[string][4]int64
}

func (p *pathAdjustment) member(k pathVisitor, budget *int) *pathMembership {
	m := p.members[k]
	if m == nil {
		*budget -= 192 + len(k.path) + len(k.visitor)
		m = &pathMembership{}
		p.members[k] = m
	}
	return m
}

// A visitor may enter or leave at the same path in several sessions.
// Remove the old endpoints for touched sessions, then add their final
// endpoints. Count membership transitions only, never individual flags.
func (p *pathAdjustment) prior(k pathVisitor, id int64, flags byte, touchedSession bool, budget *int) {
	m := p.member(k, budget)
	m.seen = true
	for i := range m.old {
		if flags&(1<<i) != 0 {
			m.old[i]++
			if !touchedSession {
				m.current[i]++
			}
		}
	}
	if touchedSession && flags != 0 {
		p.oldEnds[id] = m
	}
}

func (p *pathAdjustment) finish(old *pathCounts, ends *nativeEndpoints, views []historyView, budget *int) (*pathCounts, [4][]Row) {
	var rows [4][]Row
	for id, m := range p.oldEnds {
		flags := ends.flags(id)
		for i := range m.current {
			if flags&(1<<i) != 0 {
				m.current[i]++
			}
		}
	}
	for _, v := range views {
		path := v.labels.path
		m := p.member(pathVisitor{path, v.visitor}, budget)
		flags := ends.flags(v.id)
		for i := range m.current {
			if flags&(1<<i) != 0 {
				m.current[i]++
			}
		}
		c := p.changes[path]
		c[0]++
		p.changes[path] = c
	}
	if *budget < 0 {
		return nil, rows
	}
	for k, m := range p.members {
		c := p.changes[k.path]
		if !m.seen {
			c[1]++
		}
		for i := range m.current {
			if m.old[i] == 0 && m.current[i] > 0 {
				c[2+i]++
			}
			if m.old[i] > 0 && m.current[i] == 0 {
				c[2+i]--
			}
		}
		p.changes[k.path] = c
	}
	next := &pathCounts{labels: maps.Clone(old.labels), tail: old.tail, left: old.left}
	for path, d := range p.changes {
		c, ok := next.labels[path]
		if !ok {
			if old.tail != 0 {
				next.tail = max(next.tail, old.tail+d[0])
				continue
			}
			next.left -= 128 + len(path)
			if next.left < 0 {
				return nil, rows
			}
		}
		for i := range c {
			c[i] += d[i]
		}
		next.labels[path] = c
	}
	for path, c := range next.labels {
		for i, n := range c {
			if n == 0 || i == 1 && path == "" {
				continue
			}
			rows[i] = insertNativeRank(rows[i], Row{Name: path, Value: n}, pathLimits[i])
		}
	}
	for i := range rows {
		if next.tail != 0 && (len(rows[i]) < pathLimits[i] || rows[i][pathLimits[i]-1].Value <= next.tail) {
			return nil, rows
		}
		if rows[i] == nil {
			rows[i] = []Row{}
		}
	}
	return next, rows
}

var pathLimits = [4]int{50, 200, 200, 200}

func (e *nativeEndpoints) flags(id int64) byte {
	return (e.bits[id/4] >> (2 * (id % 4))) & 3
}

const rankProjection = ",pathname,title,referrer_source,country_code,browser,os,device,language,screen,hostname,utm_medium,utm_source,utm_campaign"

type historyLabels struct {
	path, title string
	dims        [13]string
}

func (l *historyLabels) dest(args []any) []any {
	args = append(args, &l.path, &l.title)
	for i := range l.dims[:11] {
		args = append(args, &l.dims[i])
	}
	return args
}
func (l *historyLabels) complete() {
	l.dims[11] = nativeChannel(l.dims[0], l.dims[8])
	l.dims[12] = ""
	if l.dims[11] == "ai" {
		l.dims[12] = l.dims[0]
	}
}
func (l *historyLabels) size() int {
	n := len(l.path) + len(l.title) + 256
	for _, s := range l.dims[:11] {
		n += len(s)
	}
	return n
}

type rankMember struct {
	visitor, label string
	column         int
}

// Only old winners and labels in the batch can enter a monotone top K.
// A previously unlisted label needs its exact prior distinct count. Pool
// these lookups in the same scan as the calendar and session checks.
const titleIndex = 13

var rankDetails = [...]string{"hostnames", "utmMediums", "utm", "campaigns", "channels", "aiSources", "titles"}

type rankDelta struct {
	left        int
	fresh, seen map[rankMember]bool
	counts      [titleIndex + 1]map[string]int64
	unknown     [titleIndex + 1]map[string]bool
	lookup      []int
	paths       pathAdjustment
}

func rankLimit(i int) int {
	if i == 1 {
		return 300
	}
	if i < 7 {
		return 50
	}
	return 200
}
func rankFields(p *Report) []*[]Row {
	return []*[]Row{&p.Sources, &p.Countries, &p.Browsers, &p.OS, &p.Devices, &p.Languages, &p.Screens}
}

func newRankDelta(prev *historyCheckpoint, views []historyView) *rankDelta {
	if prev.paths == nil || prev.ends == nil {
		return nil
	}
	d := &rankDelta{left: int(nativeQueryBudget() / 2), fresh: map[rankMember]bool{}, seen: map[rankMember]bool{},
		paths: pathAdjustment{members: map[pathVisitor]*pathMembership{}, oldEnds: map[int64]*pathMembership{}, changes: map[string][4]int64{}}}
	fields := rankFields(&prev.panels)
	for i := range d.counts {
		var rows []Row
		if i < len(fields) {
			rows = *fields[i]
		} else {
			var ok bool
			rows, ok = prev.panels.Details[rankDetails[i-len(fields)]].([]Row)
			if !ok {
				return nil
			}
		}
		d.counts[i] = make(map[string]int64, len(rows))
		for _, row := range rows {
			d.counts[i][row.Name] = row.Value
		}
	}
	for _, v := range views {
		l := v.labels
		l.complete()
		for i, val := range l.dims {
			if i >= 7 && i <= 10 && val == "" || i == 12 && l.dims[11] != "ai" {
				continue
			}
			d.fresh[rankMember{v.visitor, val, i}] = true
		}
		if l.title != "" {
			d.fresh[rankMember{v.visitor, l.title, titleIndex}] = true
		}
		d.left -= 14 * 128
		if d.left < 0 {
			return nil
		}
	}
	for k := range d.fresh {
		i := k.column
		if _, known := d.counts[i][k.label]; known || len(d.counts[i]) < rankLimit(i) {
			continue
		}
		if i == 11 {
			return nil
		} // A channel depends on both source and medium.
		if d.unknown[i] == nil {
			d.unknown[i] = map[string]bool{}
			d.lookup = append(d.lookup, i)
		}
		d.unknown[i][k.label] = true
	}
	return d
}

func (d *rankDelta) candidates(in []opendb.TextCandidate) []opendb.TextCandidate {
	// rankProjection follows five calendar columns. AI labels are sources.
	for _, i := range d.lookup {
		column := 7 + i
		if i == titleIndex {
			column = 6
		}
		if i == 12 {
			column = 7
		}
		in = append(in, opendb.TextCandidate{Column: column, Keys: d.unknown[i]})
	}
	return in
}

func (d *rankDelta) prior(prev *historyCheckpoint, v historyView, l *historyLabels, touchedVisitor, touchedSession bool) {
	l.complete()
	for _, i := range d.lookup {
		label := l.title
		if i != titleIndex {
			label = l.dims[i]
		}
		if !d.unknown[i][label] || i == 12 && l.dims[11] != "ai" {
			continue
		}
		key := rankMember{v.visitor, label, i}
		if !d.seen[key] {
			d.left -= 144 + len(v.visitor) + len(label)
			d.seen[key] = true
			d.counts[i][label]++
		}
	}
	if !touchedVisitor {
		if touchedSession {
			d.left = -1
		} // imported session with a different visitor
		return
	}
	for i, val := range l.dims {
		if i == 12 && l.dims[11] != "ai" {
			continue
		}
		delete(d.fresh, rankMember{v.visitor, val, i})
	}
	delete(d.fresh, rankMember{v.visitor, l.title, titleIndex})
	d.paths.prior(pathVisitor{l.path, v.visitor}, v.id, prev.ends.flags(v.id), touchedSession, &d.left)
}

func (d *rankDelta) finish(h *historyUpdate, prev *historyCheckpoint, views []historyView) bool {
	if d == nil || d.left < 0 || h.next.ends == nil || h.next.ends.bits == nil {
		return false
	}
	paths, rows := d.paths.finish(prev.paths, h.next.ends, views, &d.left)
	if paths == nil {
		return false
	}
	p := clonePanels(prev.panels)
	for k := range d.fresh {
		d.counts[k.column][k.label]++
	}
	fields := rankFields(&p)
	for i, counts := range d.counts {
		winners := slices.Clone(nativeRankedRows(counts, rankLimit(i)))
		if i < len(fields) {
			*fields[i] = winners
		} else {
			p.Details[rankDetails[i-len(fields)]] = winners
		}
	}
	h.next.paths = paths
	p.Pages = rows[0]
	for i, key := range []string{"pageVisitors", "entryPages", "exitPages"} {
		p.Details[key] = rows[i+1]
	}
	h.next.panels = p
	return true
}
