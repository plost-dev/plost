package plost

import (
	"context"
	"net/url"
	"sort"
	"strings"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

type revenueTouch struct {
	source, path, campaign, medium, utmSource string
}

type revenueOrder struct {
	revenueTouch
	meta                               revenueEventMeta
	ts                                 int64
	callback                           bool
	country, userID, visitor, customer string
}

func (o revenueOrder) customerKey() string {
	switch {
	case o.meta.customerID != "":
		return "cid:" + o.meta.customerID
	case o.meta.customerEmail != "":
		return "em:" + strings.ToLower(o.meta.customerEmail)
	case o.userID != "":
		return "vis:" + o.userID
	default:
		return "vis:" + o.visitor
	}
}

type revenueJourney struct {
	revenueTouch
	firstAt, entryID int64
	orderTouch       revenueTouch
	sessions         map[string]int64
	matched          bool
}

// Use only visits available at purchase time. Sorting by event ID breaks ties
// between entry and checkout pageviews recorded in the same second.
func (a *App) revenueJourneys(ctx context.Context, siteID int64, orders []revenueOrder) (map[string]*revenueJourney, error) {
	journeys := make(map[string]*revenueJourney)
	owners := make(map[string]map[string]struct{})
	var ids []string
	var last int64
	addOwner := func(id, key string) {
		if owners[id] == nil {
			ids = append(ids, id)
			owners[id] = make(map[string]struct{})
		}
		owners[id][key] = struct{}{}
	}
	for _, o := range orders {
		if journeys[o.customer] == nil {
			journeys[o.customer] = &revenueJourney{orderTouch: o.revenueTouch, firstAt: o.ts, sessions: make(map[string]int64)}
		}
		if o.userID == "" || strings.HasPrefix(o.userID, "rev:") {
			continue
		}
		// Imported events and callbacks can already carry the stored ID.
		addOwner(o.userID, o.customer)
		if o.callback && visitorPattern.MatchString(o.userID) {
			addOwner(browserUserID(a.secret, siteID, o.userID), o.customer)
		}
		last = max(last, o.ts)
	}
	// Bound IN lists for SQLite and PostgreSQL as well as the native engine.
	for len(ids) > 0 {
		size := min(400, len(ids))
		args := []any{siteID, last}
		for _, id := range ids[:size] {
			args = append(args, id)
		}
		ids = ids[size:]
		rows, err := a.rdb.QueryContext(ctx,
			"SELECT user_id,timestamp,id,referrer_source,pathname,utm_campaign,utm_medium,utm_source,session_id FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp<=? AND user_id IN ("+strings.Repeat("?,", size-1)+"?) ORDER BY timestamp,id", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var uid, sid string
			var ts, id int64
			var entry revenueTouch
			if err := rows.Scan(&uid, &ts, &id, &entry.source, &entry.path, &entry.campaign, &entry.medium, &entry.utmSource, &sid); err != nil {
				rows.Close()
				return nil, err
			}
			for key := range owners[uid] {
				j := journeys[key]
				if sid != "" {
					if _, exists := j.sessions[sid]; !exists {
						j.sessions[sid] = ts
					}
				}
				if ts > j.firstAt || (j.matched && ts == j.firstAt && id >= j.entryID) {
					continue
				}
				j.firstAt, j.entryID, j.matched = ts, id, true
				j.revenueTouch = entry
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	for _, j := range journeys {
		o := j.orderTouch
		// Preserve explicitly reported acquisition metadata. Direct and /checkout
		// are also defaults for callbacks carrying only a visitor identifier.
		if o.source != "" && o.source != "Direct" {
			if o.source != j.source {
				j.medium, j.campaign, j.utmSource = "", "", ""
			}
			j.source = o.source
		}
		if o.medium != "" {
			j.medium = o.medium
		}
		if o.campaign != "" {
			j.campaign = o.campaign
		}
		if o.utmSource != "" {
			j.utmSource = o.utmSource
		}
		if j.source == "" {
			j.source = "Direct"
		}
		if !j.matched && j.source == "Direct" && j.medium == "" && j.campaign == "" {
			j.source = "Unattributed"
		}
		if j.path == "" {
			j.path = o.path
			if j.path == "/checkout" || j.path == "" {
				j.path = "Unattributed"
			}
		}
	}
	return journeys, nil
}

func (t revenueTouch) channel() string {
	if t.source == "Unattributed" {
		return "unattributed"
	}
	return eventingest.ClassifyChannel(t.source, t.medium)
}

func (a *App) revenueOrders(ctx context.Context, siteID int64, rng Range, q url.Values) ([]revenueOrder, map[string]*revenueJourney, error) {
	// Source, channel, UTM and landing page filters must run after attribution.
	base, _ := splitEntryFilters(q)
	base.Del("page")
	w, args := where(siteID, rng, base)
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT timestamp,pathname,referrer_source,utm_source,utm_medium,utm_campaign,country_code,props,user_id,session_id,"+visitorSQL+" FROM events_v2 WHERE "+w+" AND name<>'pageview' AND props<>'' AND props<>'{}' ORDER BY timestamp,id", args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var orders []revenueOrder
	for rows.Next() {
		var o revenueOrder
		var raw, session string
		if err := rows.Scan(&o.ts, &o.path, &o.source, &o.utmSource, &o.medium, &o.campaign, &o.country, &raw, &o.userID, &session, &o.visitor); err != nil {
			return nil, nil, err
		}
		meta, ok := extractRevenueMeta(raw)
		if !ok {
			continue
		}
		o.callback = strings.HasPrefix(session, "rev:")
		o.meta = meta
		o.customer = o.customerKey()
		orders = append(orders, o)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows.Close()
	journeys, err := a.revenueJourneys(ctx, siteID, orders)
	if err != nil {
		return nil, nil, err
	}
	filtered := orders[:0]
	for _, o := range orders {
		j := journeys[o.customer]
		if page := q.Get("page"); page != "" && j.path != page {
			continue
		}
		if !sessionMatchesEntryFilters(j.channel(), j.source, j.utmSource, j.medium, j.campaign, q) {
			continue
		}
		o.revenueTouch = j.revenueTouch
		filtered = append(filtered, o)
	}
	return filtered, journeys, nil
}

type revenueCurrency struct {
	Currency     string  `json:"currency"`
	TotalRevenue float64 `json:"totalRevenue"`
	Orders       int64   `json:"orders"`
}

func revenueCurrencies(orders []revenueOrder) []revenueCurrency {
	totals := map[string]revenueCurrency{}
	for _, o := range orders {
		c := totals[o.meta.currency]
		c.Currency = o.meta.currency
		c.TotalRevenue += o.meta.revenue
		c.Orders++
		totals[c.Currency] = c
	}
	out := make([]revenueCurrency, 0, len(totals))
	for _, c := range totals {
		c.TotalRevenue = roundRate(c.TotalRevenue)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Orders != out[j].Orders {
			return out[i].Orders > out[j].Orders
		}
		return out[i].Currency < out[j].Currency
	})
	return out
}
