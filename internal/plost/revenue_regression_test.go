package plost

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestRevenueCurrencyAndLandingAttribution(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "revenue")
	x.setup(t)
	const domain = "currency.example"
	x.addSite(t, domain)
	key := makeTestAPIKey(t, x, domain)
	var site int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain=?", domain).Scan(&site); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	seedEventV2(t, x, site, domain, now-10*86400, "pageview", "/guide", "", "chatgpt.com", "visitor-1", "s1")
	if _, err := x.app.db.Exec("UPDATE events_v2 SET utm_campaign='launch' WHERE site_id=?", site); err != nil {
		t.Fatal(err)
	}
	seedEventV2(t, x, site, domain, now-120, "pageview", "/checkout", "", "Direct", "visitor-1", "s2")
	seedEventV2(t, x, site, domain, now-5, "pageview", "/after", "", "google.com", "visitor-1", "s3")
	post := func(payload string) {
		t.Helper()
		req, err := http.NewRequest("POST", x.server.URL+"/api/v1/revenue", bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("order status %d", resp.StatusCode)
		}
	}
	for _, id := range []string{"one", "two"} {
		b, _ := json.Marshal(map[string]any{"amount": 100, "currency": "usd", "visitor": "visitor-1", "order_id": id, "at": now - 60})
		post(string(b))
	}
	post(`{"type":"checkout.session.completed","data":{"object":{"id":"yen","amount_total":100,"currency":"jpy","metadata":{"visitor":"visitor-1"}}}}`)
	read := func(filter string) revenueReport {
		t.Helper()
		var rep revenueReport
		raw := x.call(t, "GET", "/api/sites/"+domain+"/revenue?period=7d"+filter, nil, 200)
		if err := json.Unmarshal(raw, &rep); err != nil {
			t.Fatal(err)
		}
		return rep
	}
	usd := read("")
	if len(usd.ByCurrency) != 2 || usd.ByCurrency[0] != (revenueCurrency{"USD", 200, 2}) || usd.ByCurrency[1] != (revenueCurrency{"JPY", 100, 1}) {
		t.Errorf("unexpected currency totals: %+v", usd.ByCurrency)
	}
	summary := buildBuiltinInsights(domain, "7d", "zh-CN", Overview{}, Overview{}, aiInsightsReport{}, aiBotReport{}, nil, vitalsReport{}, usd)
	raw, _ := json.Marshal(summary.Highlights)
	if !strings.Contains(string(raw), "200.00 USD") || !strings.Contains(string(raw), "100.00 JPY") {
		t.Error("AI summary must label amounts separately")
	}
	siteInfo, err := readSite(t.Context(), x.app.db, domain)
	if err != nil {
		t.Fatal(err)
	}
	tool, err := x.app.runMCPTool(&http.Request{}, siteInfo, "plost_get_revenue", map[string]any{"currency": "JPY", "period": "7d"})
	if err != nil || tool.(revenueReport).TotalRevenue != 100 {
		t.Error("MCP did not select JPY")
	}
	x.call(t, "GET", "/api/sites/"+domain+"/revenue?currency=BAD1", nil, 400)
	if usd.Currency != "USD" || usd.TotalRevenue != 200 || usd.Orders != 2 || usd.AOV != 100 || usd.AvgSpend != 200 || usd.RepeatCustomers != 1 {
		t.Errorf("USD totals: %v %s, %d orders", usd.TotalRevenue, usd.Currency, usd.Orders)
	}
	if len(usd.Customers) != 1 || usd.Customers[0].Source != "chatgpt.com" || usd.Customers[0].Visits != 2 || usd.Customers[0].Spent != 200 {
		t.Error("customer should match only visits preceding purchase, in selected currency")
	}
	for label, items := range map[string][]revenueBreakdown{"chatgpt.com": usd.BySource, "ai": usd.ByChannel, "/guide": usd.ByPage, "launch": usd.ByCampaign} {
		if len(items) != 1 || items[0].Name != label || items[0].Revenue != 200 || items[0].Orders != 2 {
			t.Errorf("expected 200 USD for %s", label)
		}
	}
	var sum float64
	for _, pt := range usd.Series {
		sum += pt.Revenue
	}
	if sum != 200 {
		t.Errorf("USD series total %v", sum)
	}
	if filtered := read("&source=chatgpt.com&channel=ai&page=/guide&utm_campaign=launch"); filtered.TotalRevenue != 200 {
		t.Error("filtered totals lost attributed orders")
	}
	if filtered := read("&page=/checkout"); filtered.Orders != 0 {
		t.Error("checkout is not the landing page")
	}
	yen := read("&currency=jpy")
	if yen.Currency != "JPY" || yen.TotalRevenue != 100 || yen.Orders != 1 || yen.RepeatCustomers != 0 || yen.AOV != 100 {
		t.Errorf("JPY totals: %v %s, %d orders", yen.TotalRevenue, yen.Currency, yen.Orders)
	}

	// No click before purchase: neither a later visit nor a synthetic checkout
	// pathname should be treated as evidence of acquisition.
	b, _ := json.Marshal(map[string]any{"amount": 7, "currency": "EUR", "visitor": "visitor-2", "order_id": "three", "at": now - 60})
	post(string(b))
	seedEventV2(t, x, site, domain, now-10, "pageview", "/late", "", "google.com", "visitor-2", "s4")
	eur := read("&currency=EUR")
	if eur.AttributedCustomers != 0 || len(eur.BySource) != 1 || eur.BySource[0].Name != "Unattributed" || len(eur.ByPage) != 1 || eur.ByPage[0].Name != "Unattributed" {
		t.Error("unexpected attribution from post-purchase visits")
	}

	// Exercise the actual tracker path, which stores a site-specific HMAC
	// instead of the visitorId() supplied by a checkout webhook.
	x.event(t, domain, "browser-real-42", "/pricing")
	post(`{"amount":15,"currency":"GBP","visitor":"browser-real-42","order_id":"from-browser"}`)
	gbp := read("&currency=GBP")
	if len(gbp.Customers) != 1 || gbp.Customers[0].Source != "google.com" || len(gbp.ByPage) != 1 || gbp.ByPage[0].Name != "/pricing" || len(gbp.BySource) != 1 || gbp.BySource[0].Name != "google.com" {
		t.Error("tracker and checkout visitor identifiers failed to match")
	}
}
