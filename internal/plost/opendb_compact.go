package plost

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/maphash"
	"math/bits"
	"net/url"
	"sort"

	"github.com/plost-dev/plost/internal/opendb"
)

// The scratch index is private to a single read, never persisted. A slot
// stores a 32-bit byte offset. Every hit compares the complete key, including
// arbitrary imported identifiers. Full tables and long probe chains cause
// the whole attempt to be discarded before the normal external merge runs.
type coldIndex struct {
	slots []byte
	seed  maphash.Seed
	width int
}

var coldOrder = binary.LittleEndian

func (t *coldIndex) reset(slots []byte, width int) {
	clear(slots)
	*t = coldIndex{slots, maphash.MakeSeed(), width}
}

func (t *coldIndex) lookup(pool *[]byte, key string) (uint32, []byte, bool) {
	if len(key) > 65535 {
		return 0, nil, false
	}
	mask := uint64(len(t.slots)/4 - 1)
	h := maphash.String(t.seed, key)
	for i := uint64(0); i < 128; i++ {
		// An odd stride visits every slot in a power-of-two table and
		// avoids long runs of adjacent collisions on high-cardinality titles.
		slot := t.slots[4*((h+i*((h>>32)|1))&mask):]
		off := coldOrder.Uint32(slot)
		if off == 0 {
			n := 2 + len(key) + t.width
			if n > cap(*pool)-len(*pool) {
				return 0, nil, false
			}
			off = uint32(len(*pool))
			*pool = (*pool)[:int(off)+n]
			p := (*pool)[off:]
			coldOrder.PutUint16(p, uint16(len(key)))
			copy(p[2:], key)
			data := p[2+len(key):]
			clear(data)
			coldOrder.PutUint32(slot, off)
			return off, data, true
		}
		p := (*pool)[off:]
		n := int(coldOrder.Uint16(p))
		if n == len(key) && string(p[2:2+n]) == key {
			return off, p[2+n : 2+n+t.width], false
		}
	}
	return 0, nil, false
}

func (t *coldIndex) each(ctx context.Context, pool []byte, visit func([]byte, []byte)) error {
	for i := 0; i < len(t.slots); i += 4 {
		if i%16384 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		off := coldOrder.Uint32(t.slots[i:])
		if off == 0 {
			continue
		}
		p := pool[off:]
		n := int(coldOrder.Uint16(p))
		visit(p[2:2+n], p[2+n:2+n+t.width])
	}
	return ctx.Err()
}

type coldDimensions struct {
	index                           [13]map[string]int
	counts                          [64]int64
	n                               int
	lastSource, lastMedium, channel string
}

func (d *coldDimensions) add(v *[13]string, seen []byte) bool {
	if d.channel == "" || d.lastSource != v[0] || d.lastMedium != v[8] {
		d.lastSource, d.lastMedium = v[0], v[8]
		d.channel = nativeChannel(v[0], v[8])
	}
	v[11], v[12] = d.channel, ""
	if d.channel == "ai" {
		v[12] = v[0]
	}
	mask := coldOrder.Uint64(seen)
	for i, name := range v {
		if i >= 7 && name == "" {
			continue
		}
		m := d.index[i]
		bit, ok := m[name]
		if !ok {
			if d.n == 64 || len(name) > 2048 {
				return false
			}
			if m == nil {
				m = make(map[string]int)
				d.index[i] = m
			}
			bit = d.n
			d.n++
			m[name] = bit
		}
		flag := uint64(1) << bit
		if mask&flag == 0 {
			d.counts[bit]++
			mask |= flag
		}
	}
	coldOrder.PutUint64(seen, mask)
	return true
}
func (d *coldDimensions) finish(out map[string][]Row) {
	for i, index := range d.index {
		var col string
		if i < 7 {
			col = nativeVisitorDimensions[i]
		} else {
			col = rankDetails[i-7]
		}
		counts := make(map[string]int64, len(index))
		for k, n := range index {
			counts[k] = d.counts[n]
		}
		out[col] = nativeRankedRows(counts, rankLimit(i))
	}
}

type coldReport struct {
	totals Overview
	points []Point
	ends   *nativeEndpoints
	labels map[string][]Row
	paths  *pathCounts
}

// Resolve each visitor once. A stable offset serves as their exact ID
// for the subsequent path and title projections. No mapped bytes escape.
func (a *App) compactHistory(ctx context.Context, site int64, r Range, q url.Values, full bool, scratch []byte) (*coldReport, error) {
	bounds, err := a.reportBounds(ctx, site, r, q)
	if err != nil {
		return nil, err
	}
	if len(bounds) < 2 || len(bounds) > 129 || r.maxEventID == nil || *r.maxEventID <= 0 || *r.maxEventID > 32<<20 {
		return nil, errSummaryBudget
	}
	maxID := int(*r.maxEventID)
	slots := 1 << min(22, bits.Len(uint(maxID)))
	var ids []byte
	c := &coldReport{points: make([]Point, len(bounds)-1)}
	if full {
		if len(scratch) <= 4*(maxID+1) {
			return nil, errSummaryBudget
		}
		ids = scratch[:4*(maxID+1)]
		scratch = scratch[len(ids):]
		c.ends = &nativeEndpoints{bits: make([]byte, maxID/4+1), maxID: int64(maxID)}
		c.labels = make(map[string][]Row)
	}
	if len(scratch) <= 8*slots {
		return nil, errSummaryBudget
	}
	for i := range c.points {
		c.points[i].At = bounds[i].Unix()
	}
	bucket := func(ts int64) int {
		return sort.Search(len(c.points), func(i int) bool { return ts < bounds[i+1].Unix() })
	}
	var visitors, sessions coldIndex
	visitors.reset(scratch[:4*slots], 24)        // two bucket masks, one dimension mask
	sessions.reset(scratch[4*slots:8*slots], 24) // first and last (timestamp, ID)
	pool := scratch[8*slots:][:1]
	w, args := where(site, r, q)
	fields := "id,timestamp,session_visitor_id,user_id,session_id"
	var id, at int64
	var visitor, user, session string
	var labels [13]string
	dest := []any{&id, &at, &visitor, &user, &session}
	if full {
		fields += ",referrer_source,country_code,browser,os,device,language,screen,hostname,utm_medium,utm_source,utm_campaign"
		for i := range labels[:11] {
			dest = append(dest, &labels[i])
		}
	}
	dims := coldDimensions{}
	withDims := full
	err = opendb.ScanProjection(ctx, a.rdb, "SELECT "+fields+" FROM events_v2 WHERE "+w+" AND name='pageview'", args, dest, func() error {
		if id < 1 || id > *r.maxEventID {
			return errSummaryBudget
		}
		if visitor == "" {
			visitor = user
		}
		key, seen, fresh := visitors.lookup(&pool, nativeKey(visitor))
		if seen == nil {
			return errSummaryBudget
		}
		if fresh {
			c.totals.Visitors++
		}
		if full {
			coldOrder.PutUint32(ids[4*id:], key)
		}
		if withDims {
			withDims = dims.add(&labels, seen[16:])
		}
		b := bucket(at)
		if b >= len(c.points) {
			return errSummaryBudget
		}
		c.totals.Pageviews++
		p := &c.points[b]
		p.Pageviews++
		flag := byte(1) << (b % 8)
		if seen[b/8]&flag == 0 {
			p.Visitors++
			seen[b/8] |= flag
		}
		_, span, first := sessions.lookup(&pool, nativeKey(session))
		if span == nil {
			return errSummaryBudget
		}
		lo, hi := int64(coldOrder.Uint64(span)), int64(coldOrder.Uint64(span[8:]))
		if first || at < lo || at == lo && uint32(id) < coldOrder.Uint32(span[16:]) {
			coldOrder.PutUint64(span, uint64(at))
			coldOrder.PutUint32(span[16:], uint32(id))
		}
		if first || at > hi || at == hi && uint32(id) > coldOrder.Uint32(span[20:]) {
			coldOrder.PutUint64(span[8:], uint64(at))
			coldOrder.PutUint32(span[20:], uint32(id))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	err = sessions.each(ctx, pool, func(_ []byte, s []byte) {
		first, last := int64(coldOrder.Uint64(s)), int64(coldOrder.Uint64(s[8:]))
		start, end := int64(coldOrder.Uint32(s[16:])), int64(coldOrder.Uint32(s[20:]))
		p := &c.points[bucket(first)]
		p.Visits++
		c.totals.Visits++
		p.Duration += float64(last - first)
		c.totals.Duration += float64(last - first)
		if start == end {
			p.BounceRate++
			c.totals.BounceRate++
		}
		if full {
			c.ends.mark(start, 1)
			c.ends.mark(end, 2)
		}
	})
	if err != nil {
		return nil, err
	}
	if !full {
		return c, nil
	}
	if withDims {
		dims.finish(c.labels)
	}
	for _, column := range []string{"pathname", "title"} {
		if err := a.compactRanks(ctx, c, w, args, ids, scratch, slots, column); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Both offsets are smaller than 2^30. Store the two endpoint flags in
// the high bits and compare the complete pair on every hash collision.
func coldMembership(table []byte, seed maphash.Seed, pair uint64, flags byte) (byte, bool, bool) {
	const keyMask = uint64(1<<62) - 1
	hash := maphash.Comparable(seed, pair)
	mask := uint64(len(table)/8 - 1)
	for i := uint64(0); i < 128; i++ {
		slot := table[8*((hash+i*((hash>>32)|1))&mask):]
		old := coldOrder.Uint64(slot)
		if old != 0 && old&keyMask != pair {
			continue
		}
		coldOrder.PutUint64(slot, old|pair|uint64(flags)<<62)
		return flags &^ byte(old>>62), old == 0, true
	}
	return 0, false, false
}

func (a *App) compactRanks(ctx context.Context, c *coldReport, w string, args []any, ids, scratch []byte, slots int, column string) error {
	titles := column == "title"
	var index coldIndex
	width, labelBytes := 16, 4*slots
	if titles {
		// Imported titles may be unique per view. Repartition the same
		// workspace, keeping the pair index independent of label count.
		width, labelBytes = 4, 8*slots
	}
	end := labelBytes + 16*slots
	if len(scratch) <= end {
		return errSummaryBudget
	}
	index.reset(scratch[:labelBytes], width)
	pairs := scratch[labelBytes:end]
	clear(pairs)
	seed := maphash.MakeSeed()
	pool := scratch[end:][:1]
	var id int64
	var label string
	err := opendb.ScanProjection(ctx, a.rdb, "SELECT id,"+column+" FROM events_v2 WHERE "+w+" AND name='pageview'", args, []any{&id, &label}, func() error {
		if titles && label == "" {
			return nil
		}
		if id < 1 || id > c.ends.maxID {
			return errSummaryBudget
		}
		visitor := coldOrder.Uint32(ids[id*4:])
		if visitor == 0 {
			return errSummaryBudget
		}
		offset, data, _ := index.lookup(&pool, label)
		if data == nil {
			return errSummaryBudget
		}
		flags, fresh, ok := coldMembership(pairs, seed, uint64(offset)<<32|uint64(visitor), c.ends.flags(id))
		if !ok {
			return errSummaryBudget
		}
		increment := func(b []byte) { coldOrder.PutUint32(b, coldOrder.Uint32(b)+1) }
		if fresh {
			increment(data)
		}
		if !titles {
			increment(data[4:])
			if flags&1 != 0 {
				increment(data[8:])
			}
			if flags&2 != 0 {
				increment(data[12:])
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var top [4][]Row
	for i := range top {
		top[i] = make([]Row, 0, pathLimits[i])
	}
	if !titles {
		c.paths = &pathCounts{labels: map[string][4]int64{}, left: 1 << 20}
	}
	err = index.each(ctx, pool, func(key, data []byte) {
		users := int64(coldOrder.Uint32(data))
		if titles {
			// For most unique titles the last ranked row already wins.
			// Compare in place and only copy keys that enter the result.
			if len(top[1]) == 200 {
				last := top[1][199]
				if users < last.Value || users == last.Value && string(key) >= last.Name {
					return
				}
			}
			top[1] = insertNativeRank(top[1], Row{Name: string(key), Value: users}, 200)
			return
		}
		name := string(key)
		counts := [4]int64{int64(coldOrder.Uint32(data[4:])), users, int64(coldOrder.Uint32(data[8:])), int64(coldOrder.Uint32(data[12:]))}
		c.paths.observe(name, counts[0], users, counts[2], counts[3])
		for i, n := range counts {
			if n > 0 && (i != 1 || name != "") {
				top[i] = insertNativeRank(top[i], Row{Name: name, Value: n}, pathLimits[i])
			}
		}
	})
	if err != nil {
		return err
	}
	if titles {
		c.labels["titles"] = top[1]
	} else {
		for i, col := range []string{"pathname", "pageVisitors", "entryPages", "exitPages"} {
			c.labels[col] = top[i]
		}
	}
	return nil
}

func (a *App) tryCompactHistory(ctx context.Context, h *historyUpdate, q url.Values) error {
	if h.ready || h.kind == historyParts || h.next.rng.maxEventID == nil || *h.next.rng.maxEventID < 250000 || *h.next.rng.maxEventID > 32<<20 {
		return nil
	}
	scratch, closeWorkspace := coldWorkspace()
	if scratch == nil {
		return nil
	}
	defer closeWorkspace()
	release, err := nativeMergeSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	c, err := a.compactHistory(ctx, h.next.site, h.next.rng, q, h.kind == historyFull, scratch)
	if errors.Is(err, errSummaryBudget) {
		return nil
	}
	if err != nil {
		return err
	}
	h.next.totals, h.next.points = c.totals, c.points
	h.next.paths, h.next.ends = c.paths, c.ends
	h.coldRows = c.labels
	if c.labels != nil {
		h.coldQuery = nativeDimensionQuery(a, h.next.site, h.next.rng, q)
	}
	h.ready = true
	return nil
}
