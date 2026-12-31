package plost

import (
	"context"
	"net/url"
	"sort"
	"strings"
)

// The visitor indexes put all pageviews for one identity next to each
// other. Each label needs only its count and its last visitor ordinal.
// Keep the country separate: names can coincide or contain delimiters.
type sqliteRankKey struct{ country, name string }
type sqliteRankValue struct {
	last, count int64
	label       string
}
type sqliteRank struct {
	key      string
	retained int
	values   map[sqliteRankKey]sqliteRankValue
}

// Filtered scans arrive in time order. Give each distinct dimension/value
// a bit in every visitor's mask. If all bits are taken, the affected panel
// falls back to SQL. Pages count events and never need a bit.
type sqliteRankMask struct {
	used    int
	current []byte
}

func (d *sqliteRank) add(budget *int, ordinal int64, key sqliteRankKey, label string, mask *sqliteRankMask) {
	if d.values == nil {
		return
	}
	v, exists := d.values[key]
	cost := 0
	if !exists {
		cost = 144 + len(key.name) + len(key.country)
	}
	if label > v.label {
		cost += len(label) - len(v.label)
		v.label = label
	}
	if cost > *budget || (mask != nil && !exists && mask.used == 64) {
		// Only this dimension falls back to the original SQL. Never return
		// truncated counts or an approximate top list.
		*budget += d.retained
		d.values = nil
		return
	}
	*budget -= cost
	d.retained += cost
	if mask != nil {
		if !exists {
			mask.used++
			v.last = int64(mask.used)
		}
		flag := uint64(1) << (v.last - 1)
		seen := coldOrder.Uint64(mask.current)
		if seen&flag == 0 {
			coldOrder.PutUint64(mask.current, seen|flag)
			v.count++
		}
	} else if v.last != ordinal {
		v.last = ordinal
		v.count++
	}
	d.values[key] = v
}

func (d *sqliteRank) result() any {
	if d.key != "cities" && d.key != "regions" {
		counts := make(map[string]int64, len(d.values))
		for k, v := range d.values {
			counts[k.name] = v.count
		}
		limit := 50
		if d.key == "countries" {
			limit = 300
		}
		return nativeRankedRows(counts, limit)
	}
	places := make([]CityRow, 0, len(d.values))
	for k, v := range d.values {
		places = append(places, CityRow{Country: k.country, Name: k.name, Label: v.label, Value: v.count})
	}
	sort.Slice(places, func(i, j int) bool {
		a, b := places[i], places[j]
		if a.Value != b.Value {
			return a.Value > b.Value
		}
		if a.Country != b.Country {
			return a.Country < b.Country
		}
		return a.Name < b.Name
	})
	places = places[:min(1000, len(places))]
	if d.key == "cities" {
		return places
	}
	regions := make([]RegionRow, len(places))
	for i, p := range places {
		regions[i] = RegionRow{Country: p.Country, Name: p.Name, Value: p.Value}
	}
	return regions
}

// sqliteRankings shares one ordered scan across the requested standard panels.
// A full report (nil selection) looks up results by SQL column. Partial
// reports look them up by public field name.
// Only known column names enter the projection. The caller runs ordinary SQL
// for any field omitted here, including high-cardinality dimensions.
func (a *App) sqliteRankings(ctx context.Context, site int64, r Range, q url.Values, selected map[string]bool) (map[string]any, error) {
	var dimensions []sqliteRank
	var fields []string
	var dest []any
	var visitor, country, cityLabel string
	dest = append(dest, &visitor)
	values := make([]string, len(reportPartColumns)+3)
	add := func(key, column string) {
		dimensions = append(dimensions, sqliteRank{key: key, values: make(map[sqliteRankKey]sqliteRankValue)})
		dest = append(dest, &values[len(fields)])
		fields = append(fields, column)
	}
	for key, col := range reportPartColumns {
		if selected == nil || selected[key] {
			add(key, col)
		}
	}
	if selected == nil {
		add("pages", "pathname")
	}
	regions, cities := selected == nil || selected["regions"], selected == nil || selected["cities"]
	if regions {
		add("regions", "region")
	}
	if cities {
		add("cities", "city")
	}
	if len(dimensions) == 0 {
		return nil, nil
	}
	if regions || cities {
		fields = append(fields, "country_code")
		dest = append(dest, &country)
	}
	if cities {
		fields = append(fields, "city_zh")
		dest = append(dest, &cityLabel)
	}
	w, args := where(site, r, q)
	var mask *sqliteRankMask
	var visitors coldIndex
	var pool []byte
	var query string
	if r.maxEventID != nil && sqliteHasFilter(q) {
		// Share the calendar slot so concurrent panels cannot multiply the
		// scratch budget. Acquire before opening any reader connection.
		if a.sqliteCalendarSlot != nil {
			select {
			case a.sqliteCalendarSlot <- struct{}{}:
				defer func() { <-a.sqliteCalendarSlot }()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		mask = &sqliteRankMask{}
		query = "SELECT " + visitorSQL + "," + strings.Join(fields, ",") + " FROM " + sqliteFilterTable(q) + " WHERE " + w + " AND name='pageview'"
	} else {
		hashed, legacy := sqliteVisitorQueries(strings.Join(fields, ","), w+" AND name='pageview'")
		query = hashed + " UNION ALL " + legacy + " ORDER BY 1"
		args = append(args, args...)
	}
	rows, err := a.rdb.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var last string
	var ordinal, events int64
	budget := 8 << 20
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if mask != nil {
			if pool == nil {
				slots := sqliteFilterSlots(*r.maxEventID)
				visitors.reset(make([]byte, 4*slots), 8)
				pool = make([]byte, 1, min(32<<20, slots*48))
			}
			_, mask.current, _ = visitors.lookup(&pool, nativeKey(visitor))
			if mask.current == nil {
				// No partial results. Callers query each missing field exactly.
				return nil, ctx.Err()
			}
		} else if ordinal == 0 || visitor != last {
			last = visitor
			ordinal++
		}
		events++
		for i := range dimensions {
			d := &dimensions[i]
			k := sqliteRankKey{name: values[i]}
			switch d.key {
			case "pages":
				d.add(&budget, events, k, "", nil)
			case "regions", "cities":
				if country != "" && k.name != "" {
					k.country = country
					label := ""
					if d.key == "cities" {
						label = cityLabel
					}
					d.add(&budget, ordinal, k, label, mask)
				}
			default:
				d.add(&budget, ordinal, k, "", mask)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]any, len(dimensions))
	for i := range dimensions {
		d := &dimensions[i]
		if d.values != nil {
			key := d.key
			if selected == nil {
				key = fields[i]
			}
			out[key] = d.result()
		}
	}
	return out, ctx.Err()
}
