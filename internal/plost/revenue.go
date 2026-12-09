package plost

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

func (a *App) revenueIngestAPI(w http.ResponseWriter, r *http.Request) error {
	a.mu.RLock()
	site, _, err := a.authenticateV1(w, r, "revenue", 120)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return failure(413, "请求过大")
	}

	var envelope struct {
		// Direct API fields
		Amount      *float64 `json:"amount"`
		Currency    string   `json:"currency"`
		Event       string   `json:"event"`
		Pathname    string   `json:"pathname"`
		Referrer    string   `json:"referrer"`
		UTMSource   string   `json:"utm_source"`
		UTMMedium   string   `json:"utm_medium"`
		UTMCampaign string   `json:"utm_campaign"`
		Country     string   `json:"country"`
		Visitor     string   `json:"visitor"`
		OrderID     string   `json:"order_id"`
		At          int64    `json:"at"`

		// Stripe webhook compatibility
		Type string `json:"type"`
		Data *struct {
			Object struct {
				ID          string            `json:"id"`
				AmountTotal *int64            `json:"amount_total"`
				Amount      *int64            `json:"amount"`
				Currency    string            `json:"currency"`
				Metadata    map[string]string `json:"metadata"`
			} `json:"object"`
		} `json:"data"`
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

	if envelope.Amount != nil {
		amount = *envelope.Amount
	} else if envelope.Data != nil {
		obj := envelope.Data.Object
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
		if obj.Metadata != nil {
			if pathname == "" {
				pathname = obj.Metadata["pathname"]
			}
			if ref == "" {
				ref = obj.Metadata["referrer"]
			}
			if uSrc == "" {
				uSrc = obj.Metadata["utm_source"]
			}
			if uMed == "" {
				uMed = obj.Metadata["utm_medium"]
			}
			if uCmp == "" {
				uCmp = obj.Metadata["utm_campaign"]
			}
			if visitor == "" {
				visitor = obj.Metadata["visitor"]
			}
			if country == "" {
				country = strings.ToUpper(strings.TrimSpace(obj.Metadata["country"]))
			}
		}
	}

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
	}
	if orderID != "" {
		propsObj["order_id"] = short(orderID, 120)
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

type revenueReport struct {
	TotalRevenue   float64            `json:"totalRevenue"`
	Currency       string             `json:"currency"`
	Orders         int64              `json:"orders"`
	PayingVisitors int64              `json:"payingVisitors"`
	TotalVisitors  int64              `json:"totalVisitors"`
	RPV            float64            `json:"rpv"`
	AOV            float64            `json:"aov"`
	ByChannel      []revenueBreakdown `json:"byChannel"`
	BySource       []revenueBreakdown `json:"bySource"`
	ByCampaign     []revenueBreakdown `json:"byCampaign"`
	ByPage         []revenueBreakdown `json:"byPage"`
}

func extractEventRevenue(propsRaw string) (float64, string, bool) {
	if propsRaw == "" || propsRaw == "{}" {
		return 0, "", false
	}
	var m map[string]any
	if json.Unmarshal([]byte(propsRaw), &m) != nil {
		return 0, "", false
	}
	var val float64
	for _, key := range []string{"revenue", "amount", "value"} {
		if n, ok := m[key].(float64); ok && !math.IsNaN(n) && !math.IsInf(n, 0) && n > 0 {
			val = n
			break
		}
	}
	if val <= 0 {
		return 0, "", false
	}
	cur := "USD"
	if c, ok := m["currency"].(string); ok && len(strings.TrimSpace(c)) == 3 {
		cur = strings.ToUpper(strings.TrimSpace(c))
	}
	return val, cur, true
}

func (a *App) computeRevenue(ctx context.Context, site Site, rng Range, q url.Values) (revenueReport, error) {
	ov, err := a.rangeOverview(ctx, site.ID, rng, q)
	if err != nil {
		return revenueReport{}, err
	}

	w, args := where(site.ID, rng, q)
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT pathname,referrer_source,utm_medium,utm_campaign,props,"+visitorSQL+" FROM events_v2 WHERE "+w+" AND name<>'pageview' AND props<>'' AND props<>'{}' LIMIT 100000",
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

	chMap := map[string]*agg{}
	srcMap := map[string]*agg{}
	cmpMap := map[string]*agg{}
	pageMap := map[string]*agg{}
	payingVis := map[string]struct{}{}
	curCounts := map[string]int64{}

	var totalRev float64
	var orders int64
	for rows.Next() {
		var path, src, med, cmp, propsRaw, vis string
		if err := rows.Scan(&path, &src, &med, &cmp, &propsRaw, &vis); err != nil {
			return revenueReport{}, err
		}
		rev, cur, ok := extractEventRevenue(propsRaw)
		if !ok {
			continue
		}
		totalRev += rev
		orders++
		curCounts[cur]++
		if vis != "" {
			payingVis[vis] = struct{}{}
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
	}
	if err := rows.Err(); err != nil {
		return revenueReport{}, err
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

	rep := revenueReport{
		TotalRevenue:   math.Round(totalRev*100) / 100,
		Currency:       currency,
		Orders:         orders,
		PayingVisitors: int64(len(payingVis)),
		TotalVisitors:  ov.Visitors,
		ByChannel:      toList(chMap),
		BySource:       toList(srcMap),
		ByCampaign:     toList(cmpMap),
		ByPage:         toList(pageMap),
	}
	if ov.Visitors > 0 {
		rep.RPV = math.Round((totalRev/float64(ov.Visitors))*100) / 100
	}
	if orders > 0 {
		rep.AOV = math.Round((totalRev/float64(orders))*100) / 100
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
