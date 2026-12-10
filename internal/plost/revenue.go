package plost

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

func metaString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			s := strings.TrimSpace(fmt.Sprint(v))
			if s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}

func normalizeRevenueProvider(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stripe":
		return "stripe"
	case "polar":
		return "polar"
	case "lemonsqueezy", "lemon_squeezy", "lemon-squeezy", "lemon squeezy":
		return "lemonsqueezy"
	case "", "custom", "api":
		return "custom"
	default:
		return short(strings.ToLower(strings.TrimSpace(raw)), 40)
	}
}

func (a *App) revenueIngestAPI(w http.ResponseWriter, r *http.Request) error {
	a.mu.RLock()
	site, _, err := a.authenticateV1(w, r, "revenue", 120)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return failure(413, "请求过大")
	}

	var envelope struct {
		// Direct API fields
		Amount        *float64 `json:"amount"`
		Currency      string   `json:"currency"`
		Event         string   `json:"event"`
		Pathname      string   `json:"pathname"`
		Referrer      string   `json:"referrer"`
		UTMSource     string   `json:"utm_source"`
		UTMMedium     string   `json:"utm_medium"`
		UTMCampaign   string   `json:"utm_campaign"`
		Country       string   `json:"country"`
		Visitor       string   `json:"visitor"`
		OrderID       string   `json:"order_id"`
		Provider      string   `json:"provider"`
		Product       string   `json:"product"`
		CustomerID    string   `json:"customer_id"`
		CustomerName  string   `json:"customer_name"`
		CustomerEmail string   `json:"customer_email"`
		At            int64    `json:"at"`

		// Webhook envelopes (Stripe, Polar, Lemon Squeezy)
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
		Meta *struct {
			EventName  string         `json:"event_name"`
			CustomData map[string]any `json:"custom_data"`
		} `json:"meta"`
	}
	if json.Unmarshal(raw, &envelope) != nil {
		return failure(400, "请求格式无效")
	}

	var amount float64
	currency := strings.ToUpper(strings.TrimSpace(envelope.Currency))
	evName := strings.TrimSpace(envelope.Event)
	pathname := strings.TrimSpace(envelope.Pathname)
	ref := strings.TrimSpace(envelope.Referrer)
	uSrc := strings.TrimSpace(envelope.UTMSource)
	uMed := strings.TrimSpace(envelope.UTMMedium)
	uCmp := strings.TrimSpace(envelope.UTMCampaign)
	country := strings.ToUpper(strings.TrimSpace(envelope.Country))
	visitor := strings.TrimSpace(envelope.Visitor)
	orderID := strings.TrimSpace(envelope.OrderID)
	provider := strings.TrimSpace(envelope.Provider)
	product := strings.TrimSpace(envelope.Product)
	customerID := strings.TrimSpace(envelope.CustomerID)
	customerName := strings.TrimSpace(envelope.CustomerName)
	customerEmail := strings.TrimSpace(envelope.CustomerEmail)

	applyMeta := func(m map[string]any) {
		if m == nil {
			return
		}
		if pathname == "" {
			pathname = metaString(m, "pathname")
		}
		if ref == "" {
			ref = metaString(m, "referrer")
		}
		if uSrc == "" {
			uSrc = metaString(m, "utm_source")
		}
		if uMed == "" {
			uMed = metaString(m, "utm_medium")
		}
		if uCmp == "" {
			uCmp = metaString(m, "utm_campaign")
		}
		if visitor == "" {
			visitor = metaString(m, "visitor", "visitor_id", "plost_visitor")
		}
		if country == "" {
			country = strings.ToUpper(metaString(m, "country"))
		}
		if product == "" {
			product = metaString(m, "product", "plan")
		}
		if customerName == "" {
			customerName = metaString(m, "customer_name")
		}
		if customerEmail == "" {
			customerEmail = metaString(m, "customer_email")
		}
	}

	if envelope.Amount != nil {
		amount = *envelope.Amount
	} else if len(envelope.Data) > 0 && string(envelope.Data) != "null" {
		if envelope.Meta != nil && envelope.Meta.EventName != "" {
			// Lemon Squeezy webhook: { meta: { event_name, custom_data }, data: { id, attributes: { ... } } }
			var ls struct {
				ID         string `json:"id"`
				Attributes struct {
					Total          *int64 `json:"total"`
					Subtotal       *int64 `json:"subtotal"`
					Currency       string `json:"currency"`
					CustomerID     int64  `json:"customer_id"`
					UserName       string `json:"user_name"`
					UserEmail      string `json:"user_email"`
					Country        string `json:"country"`
					FirstOrderItem *struct {
						ProductName string `json:"product_name"`
						VariantName string `json:"variant_name"`
					} `json:"first_order_item"`
				} `json:"attributes"`
			}
			if json.Unmarshal(envelope.Data, &ls) == nil {
				if provider == "" {
					provider = "lemonsqueezy"
				}
				if ls.Attributes.Total != nil {
					amount = float64(*ls.Attributes.Total) / 100.0
				} else if ls.Attributes.Subtotal != nil {
					amount = float64(*ls.Attributes.Subtotal) / 100.0
				}
				if currency == "" {
					currency = strings.ToUpper(strings.TrimSpace(ls.Attributes.Currency))
				}
				if orderID == "" && ls.ID != "" {
					orderID = "ls:" + strings.TrimSpace(ls.ID)
				}
				if customerID == "" && ls.Attributes.CustomerID > 0 {
					customerID = "ls:" + strconv.FormatInt(ls.Attributes.CustomerID, 10)
				}
				if customerName == "" {
					customerName = strings.TrimSpace(ls.Attributes.UserName)
				}
				if customerEmail == "" {
					customerEmail = strings.TrimSpace(ls.Attributes.UserEmail)
				}
				if country == "" {
					country = strings.ToUpper(strings.TrimSpace(ls.Attributes.Country))
				}
				if product == "" && ls.Attributes.FirstOrderItem != nil {
					product = strings.TrimSpace(ls.Attributes.FirstOrderItem.ProductName)
					if product == "" {
						product = strings.TrimSpace(ls.Attributes.FirstOrderItem.VariantName)
					}
				}
				applyMeta(envelope.Meta.CustomData)
			}
		} else {
			// Check Stripe { data: { object: { ... } } } vs Polar { type: "order.*", data: { amount, customer, ... } }
			var stripeWrap struct {
				Object *struct {
					ID              string `json:"id"`
					AmountTotal     *int64 `json:"amount_total"`
					Amount          *int64 `json:"amount"`
					Currency        string `json:"currency"`
					Customer        string `json:"customer"`
					CustomerEmail   string `json:"customer_email"`
					CustomerDetails *struct {
						Name    string `json:"name"`
						Email   string `json:"email"`
						Address *struct {
							Country string `json:"country"`
						} `json:"address"`
					} `json:"customer_details"`
					Metadata map[string]any `json:"metadata"`
				} `json:"object"`
			}
			if json.Unmarshal(envelope.Data, &stripeWrap) == nil && stripeWrap.Object != nil {
				obj := stripeWrap.Object
				if provider == "" {
					provider = "stripe"
				}
				if obj.AmountTotal != nil {
					amount = float64(*obj.AmountTotal) / 100.0
				} else if obj.Amount != nil {
					amount = float64(*obj.Amount) / 100.0
				}
				if currency == "" {
					currency = strings.ToUpper(strings.TrimSpace(obj.Currency))
				}
				if orderID == "" {
					orderID = strings.TrimSpace(obj.ID)
				}
				if customerID == "" {
					customerID = strings.TrimSpace(obj.Customer)
				}
				if obj.CustomerDetails != nil {
					if customerName == "" {
						customerName = strings.TrimSpace(obj.CustomerDetails.Name)
					}
					if customerEmail == "" {
						customerEmail = strings.TrimSpace(obj.CustomerDetails.Email)
					}
					if country == "" && obj.CustomerDetails.Address != nil {
						country = strings.ToUpper(strings.TrimSpace(obj.CustomerDetails.Address.Country))
					}
				}
				if customerEmail == "" {
					customerEmail = strings.TrimSpace(obj.CustomerEmail)
				}
				applyMeta(obj.Metadata)
			} else {
				var polar struct {
					ID        string `json:"id"`
					Amount    *int64 `json:"amount"`
					NetAmount *int64 `json:"net_amount"`
					Currency  string `json:"currency"`
					Customer  *struct {
						ID             string `json:"id"`
						Name           string `json:"name"`
						Email          string `json:"email"`
						BillingAddress *struct {
							Country string `json:"country"`
						} `json:"billing_address"`
					} `json:"customer"`
					BillingAddress *struct {
						Country string `json:"country"`
					} `json:"billing_address"`
					Product *struct {
						Name string `json:"name"`
					} `json:"product"`
					Metadata map[string]any `json:"metadata"`
				}
				if json.Unmarshal(envelope.Data, &polar) == nil {
					if provider == "" {
						provider = "polar"
					}
					if polar.Amount != nil {
						amount = float64(*polar.Amount) / 100.0
					} else if polar.NetAmount != nil {
						amount = float64(*polar.NetAmount) / 100.0
					}
					if currency == "" {
						currency = strings.ToUpper(strings.TrimSpace(polar.Currency))
					}
					if orderID == "" && polar.ID != "" {
						orderID = "polar:" + strings.TrimSpace(polar.ID)
					}
					if polar.Customer != nil {
						if customerID == "" {
							customerID = strings.TrimSpace(polar.Customer.ID)
						}
						if customerName == "" {
							customerName = strings.TrimSpace(polar.Customer.Name)
						}
						if customerEmail == "" {
							customerEmail = strings.TrimSpace(polar.Customer.Email)
						}
						if country == "" && polar.Customer.BillingAddress != nil {
							country = strings.ToUpper(strings.TrimSpace(polar.Customer.BillingAddress.Country))
						}
					}
					if country == "" && polar.BillingAddress != nil {
						country = strings.ToUpper(strings.TrimSpace(polar.BillingAddress.Country))
					}
					if product == "" && polar.Product != nil {
						product = strings.TrimSpace(polar.Product.Name)
					}
					applyMeta(polar.Metadata)
				}
			}
		}
	}

	provider = normalizeRevenueProvider(provider)

	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount <= 0 || amount > 100_000_000 {
		return failure(400, "收入金额必须大于 0")
	}
	amount = math.Round(amount*100) / 100
	if len(currency) != 3 {
		currency = "USD"
	}
	if evName == "" || evName == "pageview" || len(evName) > 255 {
		evName = "Purchase"
	}
	if pathname == "" || !strings.HasPrefix(pathname, "/") {
		pathname = "/checkout"
	}
	source := "Direct"
	if ref != "" {
		if pu, perr := url.Parse(ref); perr == nil && pu.Hostname() != "" {
			source = canonicalHost(pu.Hostname())
			pu.User = nil
			pu.RawQuery = ""
			pu.Fragment = ""
			ref = pu.String()
		} else {
			source = short(canonicalHost(ref), 200)
			ref = ""
		}
	}
	source = sourceName(source, uSrc)
	if len(country) != 2 {
		country = ""
	}
	at := envelope.At
	if at > 1e12 {
		at /= 1000
	}
	if at <= 0 {
		at = time.Now().Unix()
	}

	sourceID := ""
	if orderID != "" {
		sourceID = "rev:" + short(orderID, 120)
	}
	if visitor == "" {
		if orderID != "" {
			visitor = "rev:" + short(orderID, 64)
		} else {
			visitor = "rev:" + randomHex(8)
		}
	}
	sesID := "rev:" + randomHex(8)
	if orderID != "" {
		sesID = sourceID
	}

	propsObj := map[string]any{
		"revenue":  amount,
		"currency": currency,
		"provider": provider,
	}
	if orderID != "" {
		propsObj["order_id"] = short(orderID, 120)
	}
	if product != "" {
		propsObj["product"] = short(product, 120)
	}
	if customerID != "" {
		propsObj["customer_id"] = short(customerID, 120)
	}
	if customerName != "" {
		propsObj["customer_name"] = short(customerName, 120)
	}
	if customerEmail != "" {
		propsObj["customer_email"] = short(customerEmail, 160)
	}
	propsJSON, _ := json.Marshal(propsObj)

	a.mu.RLock()
	epoch := a.epoch
	res, err := a.db.ExecContext(r.Context(),
		insertImportedCSV,
		site.ID, at, short(evName, 255), site.Domain, short(pathname, 2048),
		short(source, 500), short(ref, 2048), short(visitor, 128), short(sesID, 128),
		country, "", "", "", "", "", "", "", "", "",
		short(uSrc, 200), short(uMed, 200), short(uCmp, 200), string(propsJSON), sourceID,
	)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		a.importedHistoryChanged()
	}
	return jsonResponse(w, map[string]any{
		"ok":       true,
		"recorded": n == 1,
		"deduped":  sourceID != "" && n == 0,
		"epoch":    epoch,
	})
}

type revenueBreakdown struct {
	Name     string  `json:"name"`
	Revenue  float64 `json:"revenue"`
	Orders   int64   `json:"orders"`
	Visitors int64   `json:"visitors"`
}

type revenuePoint struct {
	At      int64   `json:"at"`
	Revenue float64 `json:"revenue"`
	Orders  int64   `json:"orders"`
}

type revenueCustomer struct {
	ID           string  `json:"id"`
	Name         string  `json:"name"`
	Email        string  `json:"email"`
	Country      string  `json:"country"`
	Provider     string  `json:"provider"`
	Source       string  `json:"source"`
	Attributed   bool    `json:"attributed"`
	Visits       int64   `json:"visits"`
	TimeToBuySec int64   `json:"timeToBuySec"`
	Product      string  `json:"product"`
	Orders       int64   `json:"orders"`
	Spent        float64 `json:"spent"`
	LastPurchase int64   `json:"lastPurchase"`
}

type revenueReport struct {
	TotalRevenue        float64            `json:"totalRevenue"`
	Currency            string             `json:"currency"`
	Orders              int64              `json:"orders"`
	PayingVisitors      int64              `json:"payingVisitors"`
	TotalVisitors       int64              `json:"totalVisitors"`
	RPV                 float64            `json:"rpv"`
	AOV                 float64            `json:"aov"`
	CustomersCount      int64              `json:"customersCount"`
	RepeatCustomers     int64              `json:"repeatCustomers"`
	AttributedCustomers int64              `json:"attributedCustomers"`
	AvgSpend            float64            `json:"avgSpend"`
	ByChannel           []revenueBreakdown `json:"byChannel"`
	BySource            []revenueBreakdown `json:"bySource"`
	ByCampaign          []revenueBreakdown `json:"byCampaign"`
	ByPage              []revenueBreakdown `json:"byPage"`
	ByProvider          []revenueBreakdown `json:"byProvider"`
	Series              []revenuePoint     `json:"series"`
	Customers           []revenueCustomer  `json:"customers"`
}

type revenueEventMeta struct {
	revenue       float64
	currency      string
	provider      string
	product       string
	customerID    string
	customerName  string
	customerEmail string
}

func extractRevenueMeta(propsRaw string) (revenueEventMeta, bool) {
	if propsRaw == "" || propsRaw == "{}" {
		return revenueEventMeta{}, false
	}
	var m map[string]any
	if json.Unmarshal([]byte(propsRaw), &m) != nil {
		return revenueEventMeta{}, false
	}
	var val float64
	for _, key := range []string{"revenue", "amount", "value"} {
		if n, ok := m[key].(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 {
			val = n
			break
		}
	}
	if val <= 0 {
		return revenueEventMeta{}, false
	}
	cur := "USD"
	if c := metaString(m, "currency"); len(c) == 3 {
		cur = strings.ToUpper(c)
	}
	return revenueEventMeta{
		revenue:       val,
		currency:      cur,
		provider:      normalizeRevenueProvider(metaString(m, "provider")),
		product:       metaString(m, "product", "plan"),
		customerID:    metaString(m, "customer_id"),
		customerName:  metaString(m, "customer_name"),
		customerEmail: metaString(m, "customer_email"),
	}, true
}

func extractEventRevenue(propsRaw string) (float64, string, bool) {
	meta, ok := extractRevenueMeta(propsRaw)
	return meta.revenue, meta.currency, ok
}

func (a *App) computeRevenue(ctx context.Context, site Site, rng Range, q url.Values) (revenueReport, error) {
	ov, err := a.rangeOverview(ctx, site.ID, rng, q)
	if err != nil {
		return revenueReport{}, err
	}

	start := rng.From
	if rng.Period == "all" {
		var earliest sql.NullInt64
		_ = a.rdb.QueryRowContext(ctx, "SELECT min(timestamp) FROM events_v2 WHERE site_id=?", site.ID).Scan(&earliest)
		if earliest.Valid {
			t := time.Unix(earliest.Int64, 0).In(start.Location())
			start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
		}
	}
	seriesPts := []revenuePoint{}
	var bounds []time.Time
	if b, _, berr := seriesBounds(start, rng.To, q.Get("interval")); berr == nil && len(b) > 1 {
		bounds = b
		seriesPts = make([]revenuePoint, len(bounds)-1)
		for i, pt := range bounds[:len(bounds)-1] {
			seriesPts[i].At = pt.Unix()
		}
	}

	w, args := where(site.ID, rng, q)
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT timestamp,pathname,referrer_source,utm_medium,utm_campaign,country_code,props,user_id,"+visitorSQL+" FROM events_v2 WHERE "+w+" AND name<>'pageview' AND props<>'' AND props<>'{}' LIMIT 100000",
		args...,
	)
	if err != nil {
		return revenueReport{}, err
	}
	defer rows.Close()

	type agg struct {
		revenue  float64
		orders   int64
		visitors map[string]struct{}
	}
	addAgg := func(m map[string]*agg, key string, rev float64, vis string) {
		if key == "" {
			return
		}
		b := m[key]
		if b == nil {
			b = &agg{visitors: map[string]struct{}{}}
			m[key] = b
		}
		b.revenue += rev
		b.orders++
		if vis != "" {
			b.visitors[vis] = struct{}{}
		}
	}

	type custAgg struct {
		id         string
		name       string
		email      string
		country    string
		provider   string
		product    string
		orders     int64
		spent      float64
		firstAt    int64
		lastAt     int64
		rawUserIDs map[string]struct{}
	}

	chMap := map[string]*agg{}
	srcMap := map[string]*agg{}
	cmpMap := map[string]*agg{}
	pageMap := map[string]*agg{}
	provMap := map[string]*agg{}
	custMap := map[string]*custAgg{}
	payingVis := map[string]struct{}{}
	curCounts := map[string]int64{}

	var totalRev float64
	var orders int64
	for rows.Next() {
		var ts int64
		var path, src, med, cmp, country, propsRaw, userID, vis string
		if err := rows.Scan(&ts, &path, &src, &med, &cmp, &country, &propsRaw, &userID, &vis); err != nil {
			return revenueReport{}, err
		}
		meta, ok := extractRevenueMeta(propsRaw)
		if !ok {
			continue
		}
		rev := meta.revenue
		totalRev += rev
		orders++
		curCounts[meta.currency]++
		if vis != "" {
			payingVis[vis] = struct{}{}
		}
		if len(seriesPts) > 0 && len(bounds) > 1 {
			idx := sort.Search(len(bounds), func(i int) bool { return bounds[i].Unix() > ts }) - 1
			if idx >= 0 && idx < len(seriesPts) {
				seriesPts[idx].Revenue += rev
				seriesPts[idx].Orders++
			}
		}

		ch := eventingest.ClassifyChannel(src, med)
		addAgg(chMap, ch, rev, vis)
		if src == "" {
			addAgg(srcMap, "Direct", rev, vis)
		} else {
			addAgg(srcMap, src, rev, vis)
		}
		if cmp != "" {
			addAgg(cmpMap, cmp, rev, vis)
		}
		addAgg(pageMap, path, rev, vis)
		addAgg(provMap, meta.provider, rev, vis)

		custKey := "vis:" + userID
		if meta.customerID != "" {
			custKey = "cid:" + meta.customerID
		} else if meta.customerEmail != "" {
			custKey = "em:" + strings.ToLower(meta.customerEmail)
		} else if userID == "" {
			custKey = "vis:" + vis
		}
		c := custMap[custKey]
		if c == nil {
			c = &custAgg{
				id:         custKey,
				name:       meta.customerName,
				email:      meta.customerEmail,
				country:    country,
				provider:   meta.provider,
				product:    meta.product,
				firstAt:    ts,
				lastAt:     ts,
				rawUserIDs: map[string]struct{}{},
			}
			custMap[custKey] = c
		} else {
			if c.name == "" {
				c.name = meta.customerName
			}
			if c.email == "" {
				c.email = meta.customerEmail
			}
			if c.country == "" {
				c.country = country
			}
			if ts >= c.lastAt && meta.product != "" {
				c.product = meta.product
			}
			if ts >= c.lastAt && meta.provider != "" {
				c.provider = meta.provider
			}
			if ts < c.firstAt {
				c.firstAt = ts
			}
			if ts > c.lastAt {
				c.lastAt = ts
			}
		}
		c.orders++
		c.spent += rev
		if userID != "" && !strings.HasPrefix(userID, "rev:") {
			c.rawUserIDs[userID] = struct{}{}
		}
	}
	if err := rows.Err(); err != nil {
		return revenueReport{}, err
	}
	rows.Close()

	for i := range seriesPts {
		seriesPts[i].Revenue = math.Round(seriesPts[i].Revenue*100) / 100
	}

	currency := "USD"
	var bestCur int64
	for cur, n := range curCounts {
		if n > bestCur || (n == bestCur && cur < currency) {
			bestCur = n
			currency = cur
		}
	}

	toList := func(m map[string]*agg) []revenueBreakdown {
		list := make([]revenueBreakdown, 0, len(m))
		for name, b := range m {
			list = append(list, revenueBreakdown{
				Name:     name,
				Revenue:  math.Round(b.revenue*100) / 100,
				Orders:   b.orders,
				Visitors: int64(len(b.visitors)),
			})
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Revenue != list[j].Revenue {
				return list[i].Revenue > list[j].Revenue
			}
			return list[i].Name < list[j].Name
		})
		if len(list) > 20 {
			list = list[:20]
		}
		return list
	}

	// Sort all customer aggregations to compute accurate totals, repeat counts, and attribution for the top 50.
	custSlice := make([]*custAgg, 0, len(custMap))
	lookupSet := map[string]struct{}{}
	var repeatCustomers int64
	for _, c := range custMap {
		if c.orders >= 2 {
			repeatCustomers++
		}
		for uid := range c.rawUserIDs {
			lookupSet[uid] = struct{}{}
		}
		custSlice = append(custSlice, c)
	}
	sort.Slice(custSlice, func(i, j int) bool {
		if custSlice[i].spent != custSlice[j].spent {
			return custSlice[i].spent > custSlice[j].spent
		}
		if custSlice[i].lastAt != custSlice[j].lastAt {
			return custSlice[i].lastAt > custSlice[j].lastAt
		}
		return custSlice[i].id < custSlice[j].id
	})

	type journeyInfo struct {
		firstAt  int64
		source   string
		sessions map[string]struct{}
	}
	journeys := map[string]*journeyInfo{}
	if len(lookupSet) > 0 {
		ids := make([]any, 0, len(lookupSet)+1)
		ids = append(ids, site.ID)
		for uid := range lookupSet {
			ids = append(ids, uid)
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(lookupSet)), ",")
		jRows, jErr := a.rdb.QueryContext(ctx,
			"SELECT user_id,timestamp,referrer_source,session_id FROM events_v2 WHERE site_id=? AND name='pageview' AND user_id IN ("+placeholders+") ORDER BY timestamp ASC,id ASC",
			ids...,
		)
		if jErr == nil {
			for jRows.Next() {
				var uid, src, sid string
				var ts int64
				if jRows.Scan(&uid, &ts, &src, &sid) == nil {
					j := journeys[uid]
					if j == nil {
						j = &journeyInfo{firstAt: ts, source: src, sessions: map[string]struct{}{}}
						journeys[uid] = j
					} else if j.source == "" && src != "" {
						j.source = src
					}
					if sid != "" {
						j.sessions[sid] = struct{}{}
					}
				}
			}
			jRows.Close()
		}
	}

	var attributedCount int64
	customers := make([]revenueCustomer, 0, min(50, len(custSlice)))
	for _, c := range custSlice {
		var matchedFirst int64
		var matchedSource string
		matchedSessions := map[string]struct{}{}
		attributed := false
		for uid := range c.rawUserIDs {
			if j := journeys[uid]; j != nil {
				if !attributed || j.firstAt < matchedFirst {
					matchedFirst = j.firstAt
				}
				if matchedSource == "" && j.source != "" {
					matchedSource = j.source
				}
				for sid := range j.sessions {
					matchedSessions[sid] = struct{}{}
				}
				attributed = true
			}
		}
		if attributed {
			attributedCount++
		}
		if len(customers) < 50 {
			displayName := c.name
			if displayName == "" && c.email != "" {
				displayName = c.email
			}
			if displayName == "" {
				shortID := strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(c.id, "cid:"), "em:"), "vis:")
				if len(shortID) > 8 {
					shortID = shortID[len(shortID)-8:]
				}
				displayName = shortID
			}
			ttb := int64(-1)
			src := ""
			var visits int64
			if attributed {
				src = matchedSource
				if src == "" {
					src = "Direct"
				}
				visits = int64(len(matchedSessions))
				if c.firstAt >= matchedFirst {
					ttb = c.firstAt - matchedFirst
				} else {
					ttb = 0
				}
			}
			customers = append(customers, revenueCustomer{
				ID:           c.id,
				Name:         displayName,
				Email:        c.email,
				Country:      c.country,
				Provider:     c.provider,
				Source:       src,
				Attributed:   attributed,
				Visits:       visits,
				TimeToBuySec: ttb,
				Product:      c.product,
				Orders:       c.orders,
				Spent:        math.Round(c.spent*100) / 100,
				LastPurchase: c.lastAt,
			})
		}
	}

	rep := revenueReport{
		TotalRevenue:        math.Round(totalRev*100) / 100,
		Currency:            currency,
		Orders:              orders,
		PayingVisitors:      int64(len(payingVis)),
		TotalVisitors:       ov.Visitors,
		CustomersCount:      int64(len(custSlice)),
		RepeatCustomers:     repeatCustomers,
		AttributedCustomers: attributedCount,
		ByChannel:           toList(chMap),
		BySource:            toList(srcMap),
		ByCampaign:          toList(cmpMap),
		ByPage:              toList(pageMap),
		ByProvider:          toList(provMap),
		Series:              seriesPts,
		Customers:           customers,
	}
	if ov.Visitors > 0 {
		rep.RPV = math.Round((totalRev/float64(ov.Visitors))*100) / 100
	}
	if orders > 0 {
		rep.AOV = math.Round((totalRev/float64(orders))*100) / 100
	}
	if len(custSlice) > 0 {
		rep.AvgSpend = math.Round((totalRev/float64(len(custSlice)))*100) / 100
	}
	return rep, nil
}

func (a *App) siteRevenueGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	rep, err := a.computeRevenue(r.Context(), s, rng.asOf(time.Now()), q)
	if err != nil {
		return err
	}
	return jsonResponse(w, rep)
}
