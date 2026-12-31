package plost

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestMultiProviderRevenueAndCustomerAttribution(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "revenue")
	x.setup(t)
	x.addSite(t, "pay.example")
	key := makeTestAPIKey(t, x, "pay.example")

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='pay.example'").Scan(&siteID)
	now := time.Now().Unix()

	// Attributed customer Maya: first visited 3 days ago via linkedin.com, returned today directly.
	_, err := x.app.db.Exec(
		"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id,country_code) VALUES(?,?,'pageview','pay.example','/','linkedin.com','vis-maya','sess-m1','sv-maya','US')",
		siteID, now-3*86400,
	)
	if err != nil {
		t.Fatal(err)
	}
	_, err = x.app.db.Exec(
		"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id,country_code) VALUES(?,?,'pageview','pay.example','/pricing','','vis-maya','sess-m2','sv-maya','US')",
		siteID, now-600,
	)
	if err != nil {
		t.Fatal(err)
	}

	postWebhook := func(payload map[string]any) {
		b, _ := json.Marshal(payload)
		req, _ := http.NewRequest("POST", x.server.URL+"/api/v1/revenue", bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			raw, _ := io.ReadAll(resp.Body)
			t.Fatalf("revenue webhook failed %d: %s", resp.StatusCode, string(raw))
		}
	}

	// 1. Polar order webhook (Maya, attributed via metadata.visitor)
	postWebhook(map[string]any{
		"type": "order.created",
		"data": map[string]any{
			"id":       "pol_ord_1",
			"amount":   4900,
			"currency": "usd",
			"customer": map[string]any{
				"id":    "pol_cust_maya",
				"name":  "Maya Chen",
				"email": "maya@example.com",
				"billing_address": map[string]any{
					"country": "US",
				},
			},
			"product": map[string]any{"name": "Pro Plan"},
			"metadata": map[string]any{
				"visitor":  "vis-maya",
				"pathname": "/pricing",
			},
		},
	})

	// 2. Stripe repeat renewal for Maya
	postWebhook(map[string]any{
		"type": "checkout.session.completed",
		"data": map[string]any{
			"object": map[string]any{
				"id":           "cs_maya_2",
				"amount_total": 4900,
				"currency":     "usd",
				"customer":     "pol_cust_maya",
				"metadata": map[string]any{
					"visitor": "vis-maya",
					"product": "Pro Renewal",
				},
			},
		},
	})

	// 3. Lemon Squeezy unattributed order (no matching visitor pageview)
	postWebhook(map[string]any{
		"meta": map[string]any{
			"event_name": "order_created",
		},
		"data": map[string]any{
			"id": "ls_991",
			"attributes": map[string]any{
				"total":       9900,
				"currency":    "USD",
				"customer_id": 8842,
				"user_name":   "Priya Nair",
				"user_email":  "priya@example.com",
				"country":     "IN",
				"first_order_item": map[string]any{
					"product_name": "Team Yearly",
				},
			},
		},
	})

	var rep revenueReport
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/pay.example/revenue?period=7d", nil, 200), &rep)
	if rep.TotalRevenue != 197 || rep.Orders != 3 || rep.CustomersCount != 2 || rep.RepeatCustomers != 1 || rep.AttributedCustomers != 1 {
		t.Fatalf("unexpected multi-provider revenue summary: %+v", rep)
	}
	if len(rep.ByProvider) != 3 {
		t.Fatalf("expected 3 providers (polar/stripe/lemonsqueezy), got %+v", rep.ByProvider)
	}
	if len(rep.Series) == 0 {
		t.Fatalf("expected non-empty revenue series buckets")
	}
	if len(rep.Customers) != 2 {
		t.Fatalf("expected 2 customer rows, got %+v", rep.Customers)
	}

	var maya, priya *revenueCustomer
	for i := range rep.Customers {
		c := &rep.Customers[i]
		if c.Name == "Maya Chen" {
			maya = c
		} else if c.Name == "Priya Nair" {
			priya = c
		}
	}
	if maya == nil || !maya.Attributed || maya.Source != "linkedin.com" || maya.Visits != 2 || maya.Orders != 2 || maya.Spent != 98 || maya.TimeToBuySec < 2*86400 {
		t.Fatalf("unexpected attributed customer Maya: %+v", maya)
	}
	if priya == nil || priya.Attributed || priya.Source != "" || priya.Orders != 1 || priya.Spent != 99 || priya.TimeToBuySec != -1 {
		t.Fatalf("unexpected unattributed customer Priya: %+v", priya)
	}
}

func TestAutoEventsAndEnhancedVisitorsProfile(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "events", "product")
	x.setup(t)
	x.addSite(t, "auto.example")

	var siteID int64
	_ = x.app.db.QueryRow("SELECT id FROM sites WHERE domain='auto.example'").Scan(&siteID)
	now := time.Now().Unix()

	for _, e := range []struct {
		ts     int64
		name   string
		path   string
		user   string
		sess   string
		br, os string
		props  string
	}{
		// Returning visitor across 2 distinct days with scroll depth + button + form
		{now - 2*86400, "pageview", "/", "v-ret", "s1", "Chrome", "macOS", "{}"},
		{now - 300, "pageview", "/pricing", "v-ret", "s2", "Chrome", "macOS", "{}"},
		{now - 240, "Button Click", "/pricing", "v-ret", "s2", "Chrome", "macOS", `{"label":"Get started","path":"/pricing"}`},
		{now - 180, "Form Submit", "/pricing", "v-ret", "s2", "Chrome", "macOS", `{"form":"newsletter","path":"/pricing"}`},
		{now - 120, "Scroll Depth", "/pricing", "v-ret", "s2", "Chrome", "macOS", `{"depth":84,"path":"/pricing"}`},
		// New visitor with empty UA signals (likelyBot) and high burst pageviews without scroll
		{now - 60, "pageview", "/docs", "v-bot", "s3", "", "", "{}"},
	} {
		_, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,browser,os,props) VALUES(?,?,?,'auto.example',?,?,?,?,?,?,?)",
			siteID, e.ts, e.name, e.path, e.user, e.sess, e.user, e.br, e.os, e.props,
		)
		if err != nil {
			t.Fatal(err)
		}
	}

	var partsResp struct {
		Details struct {
			Buttons     []Row `json:"buttons"`
			Forms       []Row `json:"forms"`
			EventCounts []Row `json:"eventCounts"`
			Properties  []Row `json:"properties"`
		} `json:"details"`
	}
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/auto.example/parts?period=7d&parts=buttons,forms,eventCounts,properties", nil, 200), &partsResp)
	if len(partsResp.Details.Buttons) != 1 || partsResp.Details.Buttons[0].Name != "Get started" || partsResp.Details.Buttons[0].Value != 1 {
		t.Fatalf("expected Button Click breakdown, got %+v", partsResp.Details.Buttons)
	}
	if len(partsResp.Details.Forms) != 1 || partsResp.Details.Forms[0].Name != "newsletter" || partsResp.Details.Forms[0].Value != 1 {
		t.Fatalf("expected Form Submit breakdown, got %+v", partsResp.Details.Forms)
	}
	for _, ev := range partsResp.Details.EventCounts {
		if ev.Name == "Scroll Depth" {
			t.Fatalf("Scroll Depth must be excluded from eventCounts: %+v", partsResp.Details.EventCounts)
		}
	}

	var visResp struct {
		Rows           []RecentVisitor `json:"rows"`
		Total          int             `json:"total"`
		Online         int             `json:"online"`
		ReturningCount int             `json:"returningCount"`
		NewCount       int             `json:"newCount"`
		ReturnRate     float64         `json:"returnRate"`
		AvgScroll      float64         `json:"avgScroll"`
	}
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/auto.example/visitors?window=7d", nil, 200), &visResp)
	if visResp.Total != 2 || visResp.ReturningCount != 1 || visResp.NewCount != 1 || visResp.ReturnRate != 50 || visResp.AvgScroll != 84 {
		t.Fatalf("unexpected enhanced visitors summary: %+v", visResp)
	}
	var retVis, botVis *RecentVisitor
	for i := range visResp.Rows {
		r := &visResp.Rows[i]
		if r.ID == "v-ret" {
			retVis = r
		} else if r.ID == "v-bot" {
			botVis = r
		}
	}
	if retVis == nil || !retVis.Returning || retVis.DaysVisited != 2 || retVis.Visits != 2 || retVis.MaxScroll != 84 || retVis.LikelyBot {
		t.Fatalf("unexpected returning visitor row: %+v", retVis)
	}
	if botVis == nil || botVis.Returning || !botVis.LikelyBot || botVis.MaxScroll != -1 {
		t.Fatalf("unexpected bot visitor row: %+v", botVis)
	}
}
