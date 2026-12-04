package opendblab

import (
	"context"
	"errors"
	"sort"
	"time"
)

type Filter struct {
	Site     uint32
	From, To int64
	Country  *uint16
}

// Summary uses integer sufficient statistics, so parity does not depend on float
// summation order. Rate/duration averages can be derived from these exact values.
type Summary struct{ Visitors, Visits, Pageviews, Bounces, DurationSum int64 }
type Count struct {
	Key      uint16
	Visitors int64
}
type Month struct {
	At      int64
	Summary Summary
}
type Result struct {
	Summary   Summary
	Countries []Count
	Months    []Month
}
type countryVisitor struct {
	country uint16
	visitor uint64
}
type monthVisitor struct {
	month   int64
	visitor uint64
}
type visit struct {
	min, max int64
	n        int64
	month    int64
}

func (s *Store) Query(ctx context.Context, f Filter) (Result, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := Result{Countries: []Count{}, Months: []Month{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if s.closed {
		return result, errors.New("closed store")
	}
	if f.To <= f.From {
		return result, errors.New("invalid range")
	}
	visitors := map[uint64]struct{}{}
	sessions := map[uint64]visit{}
	countries := map[countryVisitor]struct{}{}
	monthlyVisitors := map[monthVisitor]struct{}{}
	months := map[int64]*Summary{}
	countryCounts := map[uint16]int64{}
	// Precompute UTC calendar bounds once, not a time conversion per event.
	first := time.Unix(f.From, 0).UTC()
	first = time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, time.UTC)
	starts := []int64{}
	for at := first; at.Unix() < f.To; at = at.AddDate(0, 1, 0) {
		if len(starts) >= 1200 {
			return result, errors.New("range too long")
		}
		starts = append(starts, at.Unix())
	}
	if len(starts) > 1200 {
		return result, errors.New("range too long")
	}
	monthOf := func(at int64) int64 {
		i := sort.Search(len(starts), func(i int) bool { return starts[i] > at })
		return starts[max(0, i-1)]
	}
	for _, b := range s.blocks {
		if b.max < f.From || b.min >= f.To {
			continue
		}
		for i := 0; i < b.n; i++ {
			if i%4096 == 0 {
				if e := ctx.Err(); e != nil {
					return Result{}, e
				}
			}
			e := b.event(i)
			if e.Site != f.Site || e.At < f.From || e.At >= f.To || (f.Country != nil && e.Country != *f.Country) {
				continue
			}
			bucket := monthOf(e.At)
			m := months[bucket]
			if m == nil {
				m = &Summary{}
				months[bucket] = m
			}
			m.Pageviews++
			result.Summary.Pageviews++
			visitors[e.Visitor] = struct{}{}
			cv := countryVisitor{e.Country, e.Visitor}
			if _, ok := countries[cv]; !ok {
				countries[cv] = struct{}{}
				countryCounts[e.Country]++
			}
			mv := monthVisitor{bucket, e.Visitor}
			if _, ok := monthlyVisitors[mv]; !ok {
				monthlyVisitors[mv] = struct{}{}
				m.Visitors++
			}
			v, ok := sessions[e.Session]
			if !ok {
				v = visit{e.At, e.At, 0, bucket}
			}
			v.n++
			if e.At < v.min {
				v.min = e.At
				v.month = bucket
			}
			if e.At > v.max {
				v.max = e.At
			}
			sessions[e.Session] = v
		}
	}
	result.Summary.Visitors = int64(len(visitors))
	result.Summary.Visits = int64(len(sessions))
	for _, v := range sessions {
		dur := v.max - v.min
		result.Summary.DurationSum += dur
		m := months[v.month]
		m.Visits++
		m.DurationSum += dur
		if v.n == 1 {
			result.Summary.Bounces++
			m.Bounces++
		}
	}
	for c, n := range countryCounts {
		result.Countries = append(result.Countries, Count{c, n})
	}
	sort.Slice(result.Countries, func(i, j int) bool { return result.Countries[i].Key < result.Countries[j].Key })
	for at, m := range months {
		result.Months = append(result.Months, Month{at, *m})
	}
	sort.Slice(result.Months, func(i, j int) bool { return result.Months[i].At < result.Months[j].At })
	return result, nil
}
