package plost

import (
	"context"
	"slices"
	"sort"
	"time"
)

// Mark a dense visitor ID once. A visitor is independent in every calendar
// bucket, while the overview deduplicates across the entire requested range.
type monthVisitors []uint64

func (v monthVisitors) add(id uint32) bool {
	i, bit := id/64, uint64(1)<<(id%64)
	if v[i]&bit != 0 {
		return false
	}
	v[i] |= bit
	return true
}
func (v *monthView) summary(ctx context.Context, site int64, r Range, bounds []time.Time, filters []monthCondition) (Overview, []Point, error) {
	var out Overview
	points := make([]Point, max(0, len(bounds)-1))
	ends := make([]int64, len(points))
	for i := range points {
		points[i].At = bounds[i].Unix()
		ends[i] = bounds[i+1].Unix()
	}
	idx := func(at int64) int { return sort.Search(len(ends), func(i int) bool { return at < ends[i] }) }
	words := (v.visitors + 63) / 64
	seen := make(monthVisitors, words)
	daily := make([]monthVisitors, len(points))
	sessions := make(map[uint32]nativeVisitRecord)
	err := v.each(ctx, site, r, filters, func(e monthEvent) {
		out.Pageviews++
		if seen.add(e.visitor) {
			out.Visitors++
		}
		if len(points) > 0 {
			i := idx(e.at)
			points[i].Pageviews++
			if daily[i] == nil {
				daily[i] = make(monthVisitors, words)
			}
			if daily[i].add(e.visitor) {
				points[i].Visitors++
			}
		}
		g := sessions[e.session]
		if g.count == 0 {
			g.first = e.at
			g.last = e.at
		} else {
			g.first = min(g.first, e.at)
			g.last = max(g.last, e.at)
		}
		g.count++
		sessions[e.session] = g
	})
	if err != nil {
		return Overview{}, nil, err
	}
	var n int
	for _, g := range sessions {
		if n%8192 == 0 && ctx.Err() != nil {
			return Overview{}, nil, ctx.Err()
		}
		n++
		duration := float64(g.last - g.first)
		out.Duration += duration
		if g.count == 1 {
			out.BounceRate++
		}
		if len(points) > 0 {
			p := &points[idx(g.first)]
			p.Visits++
			p.Duration += duration
			if g.count == 1 {
				p.BounceRate++
			}
		}
	}
	out.Visits = int64(len(sessions))
	if out.Visits > 0 {
		out.Duration /= float64(out.Visits)
		out.BounceRate = 100 * out.BounceRate / float64(out.Visits)
	}
	for i := range points {
		p := &points[i]
		if p.Visits > 0 {
			p.Duration /= float64(p.Visits)
			p.BounceRate = 100 * p.BounceRate / float64(p.Visits)
		}
	}
	return out, points, nil
}

func (v *monthView) geography(ctx context.Context, site int64, r Range, filters []monthCondition) ([]Row, []RegionRow, error) {
	byCountry := make(map[string][]uint32)
	byPlace := make(map[uint32][]uint32)
	err := v.each(ctx, site, r, filters, func(e monthEvent) {
		place := v.places[e.place]
		byCountry[place.country] = append(byCountry[place.country], e.visitor)
		if place.country != "" && place.region != "" {
			byPlace[e.place] = append(byPlace[e.place], e.visitor)
		}
	})
	if err != nil {
		return nil, nil, err
	}
	distinct := func(ids []uint32) int64 { slices.Sort(ids); return int64(len(slices.Compact(ids))) }
	counts := make(map[string]int64, len(byCountry))
	for name, ids := range byCountry {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		counts[name] = distinct(ids)
	}
	regions := make([]RegionRow, 0, len(byPlace))
	for id, ids := range byPlace {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		p := v.places[id]
		regions = append(regions, RegionRow{Country: p.country, Name: p.region, Value: distinct(ids)})
	}
	sort.Slice(regions, func(i, j int) bool {
		a, b := regions[i], regions[j]
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if a.Country != b.Country {
			return a.Country < b.Country
		}
		return a.Name < b.Name
	})
	return nativeRankedRows(counts, 300), regions[:min(len(regions), 1000)], ctx.Err()
}
