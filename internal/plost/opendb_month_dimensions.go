package plost

import (
	"context"
	"net/url"
	"slices"
)

// Correlated values (e.g. browser, OS and device) share one small integer
// per event. A published view only reads dictionary entries that already exist.
type monthClient struct{ browser, os, device, language, screen string }
type monthPage struct{ path, title, host string }
type monthDictionary[T comparable] struct {
	ids    map[T]uint32
	labels []T
}

func (d *monthDictionary[T]) intern(label T, cost int, retained *int64) uint32 {
	if id, ok := d.ids[label]; ok {
		return id
	}
	if d.ids == nil {
		d.ids = make(map[T]uint32)
	}
	id := uint32(len(d.labels))
	d.ids[label] = id
	d.labels = append(d.labels, label)
	*retained += int64(cost)
	return id
}

type monthCondition struct{ column, value string }

func (v *monthView) conditions(q url.Values) ([]monthCondition, bool) {
	if len(q["channel"]) > 0 && q.Get("channel") != "" {
		return nil, false
	}
	var filters []monthCondition
	for k, col := range filterColumns {
		values := q[k]
		if len(values) == 0 {
			continue
		}
		switch col {
		case "country_code", "region":
		case "referrer_source", "pathname", "hostname", "browser", "os", "device", "language", "screen", "title":
			if !v.extended {
				return nil, false
			}
		default:
			return nil, false
		}
		filters = append(filters, monthCondition{col, short(values[0], 2048)})
	}
	return filters, true
}

func (v *monthView) value(e monthEvent, col string) string {
	switch col {
	case "country_code":
		return v.places[e.place].country
	case "region":
		return v.places[e.place].region
	case "referrer_source":
		return v.sources[e.source]
	case "pathname":
		return v.pages[e.page].path
	case "title":
		return v.pages[e.page].title
	case "hostname":
		return v.pages[e.page].host
	case "browser":
		return v.clients[e.client].browser
	case "os":
		return v.clients[e.client].os
	case "device":
		return v.clients[e.client].device
	case "language":
		return v.clients[e.client].language
	case "screen":
		return v.clients[e.client].screen
	}
	panic("unknown calendar index column")
}

func (v *monthView) matches(e monthEvent, filters []monthCondition) bool {
	for _, f := range filters {
		if v.value(e, f.column) != f.value {
			return false
		}
	}
	return true
}

var monthDetailColumns = map[string]string{"pageVisitors": "pathname", "titles": "title", "hostnames": "hostname"}

func (v *monthView) ranking(ctx context.Context, site int64, r Range, filters []monthCondition, column string, details bool) ([]Row, error) {
	groups := make(map[string][]uint32)
	err := v.each(ctx, site, r, filters, func(e monthEvent) {
		label := v.value(e, column)
		if !details || label != "" {
			groups[label] = append(groups[label], e.visitor)
		}
	})
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(groups))
	for label, ids := range groups {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slices.Sort(ids)
		counts[label] = int64(len(slices.Compact(ids)))
	}
	limit := 50
	if details {
		limit = 200
	}
	return nativeRankedRows(counts, limit), nil
}

func wantsMonthPanels(selected map[string]bool) bool {
	for key := range selected {
		if key == "regions" || reportPartColumns[key] != "" || monthDetailColumns[key] != "" {
			return true
		}
	}
	return false
}

// The caller owns remaining. Only remove a panel once its result is available;
// mixed requests still run the ordinary loaders for all other fields.
func (v *monthView) fillPanels(ctx context.Context, site int64, r Range, filters []monthCondition, remaining map[string]bool, top, details map[string]any) error {
	if remaining["countries"] || remaining["regions"] {
		countries, regions, err := v.geography(ctx, site, r, filters)
		if err != nil {
			return err
		}
		if remaining["countries"] {
			top["countries"] = countries
			delete(remaining, "countries")
		}
		if remaining["regions"] {
			top["regions"] = regions
			delete(remaining, "regions")
		}
	}
	if !v.extended {
		return nil
	}
	for key := range remaining {
		column, detail := monthDetailColumns[key]
		dst := details
		if !detail {
			column = reportPartColumns[key]
			dst = top
		}
		if column == "" {
			continue
		}
		rows, err := v.ranking(ctx, site, r, filters, column, detail)
		if err != nil {
			return err
		}
		dst[key] = rows
		delete(remaining, key)
	}
	return nil
}
