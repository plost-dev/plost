package plost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"
)

func TestWebhookPlatformPayloads(t *testing.T) {
	discord := webhookPayload("https://discord.com/api/webhooks/123/token", "Alert", "Body")
	if discord["content"] != "**Alert**\nBody" {
		t.Fatalf("unexpected discord payload: %#v", discord)
	}
	canary := webhookPayload("https://canary.discord.com/api/webhooks/99/xyz", "Subj", "Text")
	if canary["content"] != "**Subj**\nText" {
		t.Fatalf("unexpected canary discord payload: %#v", canary)
	}
	feishu := webhookPayload("https://open.feishu.cn/open-apis/bot/v2/hook/abc", "Alert", "Body")
	if feishu["msg_type"] != "text" {
		t.Fatalf("unexpected feishu payload: %#v", feishu)
	}
	if content, _ := feishu["content"].(map[string]string); content["text"] != "Alert\n\nBody" {
		t.Fatalf("unexpected feishu text: %#v", feishu)
	}
	lark := webhookPayload("https://open.larksuite.com/open-apis/bot/v2/hook/abc", "Alert", "Body")
	if lark["msg_type"] != "text" {
		t.Fatalf("unexpected lark payload: %#v", lark)
	}
	ding := webhookPayload("https://oapi.dingtalk.com/robot/send?access_token=abc", "Alert", "Body")
	if ding["msgtype"] != "text" {
		t.Fatalf("unexpected dingtalk payload: %#v", ding)
	}
	if txt, _ := ding["text"].(map[string]string); txt["content"] != "Alert\n\nBody" {
		t.Fatalf("unexpected dingtalk text: %#v", ding)
	}
	bark := webhookPayload("https://api.day.app/devicekey", "Alert", "Body")
	if bark["title"] != "Alert" || bark["body"] != "Body" {
		t.Fatalf("unexpected bark payload: %#v", bark)
	}
	generic := webhookPayload("https://hooks.example.com/notify", "Alert", "Body")
	if generic["event"] != "Alert" || generic["subject"] != "Alert" || generic["body"] != "Body" || generic["sentAt"] == "" {
		t.Fatalf("unexpected generic webhook payload: %#v", generic)
	}
}

func TestDailyDigestMultiChannelAndSpikeAlerts(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "notifications")
	x.setup(t)
	x.addSite(t, "digest.example")

	now := time.Now().UTC()
	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='digest.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := x.app.db.Exec("UPDATE sites SET created_at=? WHERE id=?", now.Add(-10*24*time.Hour).Unix(), siteID); err != nil {
		t.Fatal(err)
	}

	// Seed 60 baseline events spread across the past 7 days (~0.35/hr), then 55 events in the last hour.
	for i := 0; i < 60; i++ {
		at := now.Add(-time.Duration(2+i*2) * time.Hour).Unix()
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','digest.example','/',?,?,?)",
			siteID, at, fmt.Sprintf("base-v-%d", i), fmt.Sprintf("base-s-%d", i), fmt.Sprintf("base-v-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 55; i++ {
		at := now.Add(-time.Duration(i%45+1) * time.Minute).Unix()
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','digest.example','/launch',?,?,?)",
			siteID, at, fmt.Sprintf("spike-v-%d", i), fmt.Sprintf("spike-s-%d", i), fmt.Sprintf("spike-v-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}

	c, _ := decodeNotifications("")
	c.Daily = true
	c.DailyTelegram = true
	c.DailyWebhook = true
	c.Provider = "resend"
	c.ResendKey = "re_test"
	c.From = "from@example.org"
	c.To = "to@example.org"
	c.BotToken = "123:synthetic"
	c.ChatID = "-100"
	c.WebhookURL = "https://hooks.example.com/plost"
	c.Hour = 0
	c.Timezone = "UTC"
	c.SpikeMultiplier = 3
	if err := validateNotifications(c); err != nil {
		t.Fatalf("expected valid daily-only telegram/webhook config, got %v", err)
	}
	raw, _ := json.Marshal(c)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(raw)

	var delivered []string
	x.app.notificationSend = func(_ context.Context, _ notificationSettings, channel, subject, body string) error {
		delivered = append(delivered, channel+":"+subject)
		return nil
	}
	x.app.runNotifications()
	x.app.runNotifications()

	if len(delivered) != 5 {
		t.Fatalf("expected 3 daily digests + 2 spike alerts (webhook & email, deduplicated on 2nd run), got %d: %v", len(delivered), delivered)
	}

	// Enabling real-time Telegram & Webhook channels also sends spike alerts on those channels.
	c.Telegram = true
	c.Webhook = true
	raw, _ = json.Marshal(c)
	x.app.cfg.NotificationConfig = base64.StdEncoding.EncodeToString(raw)
	if _, err := x.app.db.Exec("DELETE FROM notification_delivery WHERE key LIKE 'spike:%'"); err != nil {
		t.Fatal(err)
	}
	delivered = nil
	x.app.runNotifications()
	if len(delivered) != 3 {
		t.Fatalf("expected spike alerts on email, telegram, and webhook, got %d: %v", len(delivered), delivered)
	}
}

func TestCSVImportRegionCityAndRawEventsExport(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "import")
	x.setup(t)
	x.addSite(t, "csv.example")

	csvData := strings.Join([]string{
		"timestamp,name,hostname,pathname,referrer,country,region,city,city_zh,browser,os,device,language,screen,title,utm_source,utm_medium,utm_campaign,visitor,session",
		"2026-12-01T10:00:00Z,pageview,csv.example,/docs,https://google.com,CN,Guangdong,Shenzhen,深圳,Chrome,macOS,Desktop,zh-CN,1440x900,Docs,docs_src,cpc,winter_campaign,vis-1,ses-1",
		"2026-12-01T10:05:00Z,=CMD(),csv.example,/pricing,,US,CA,San Jose,圣何塞,Safari,macOS,Desktop,en-US,1440x900,=TITLE,,,,vis-2,ses-2",
	}, "\n")

	upload := func() map[string]any {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("domain", "csv.example")
		fw, err := w.CreateFormFile("file", "events.csv")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(fw, csvData)
		_ = w.Close()
		req, _ := http.NewRequest("POST", x.server.URL+"/api/import/csv", &buf)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("X-Plost-Request", "1")
		req.Header.Set("Origin", x.server.URL)
		resp, err := x.client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("multipart import failed (%d): %s", resp.StatusCode, string(body))
		}
		var res map[string]any
		if err := json.Unmarshal(body, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	first := upload()
	if first["imported"] != float64(2) {
		t.Fatalf("expected 2 imported rows, got %v", first)
	}
	second := upload()
	if second["imported"] != float64(0) || second["alreadyImported"] != float64(2) {
		t.Fatalf("expected deduplication on re-upload, got %v", second)
	}

	body := x.call(t, "GET", "/api/sites/csv.example/events.csv?period=all", nil, 200)
	recs, err := csv.NewReader(bytes.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("expected header + 2 exported rows, got %d rows", len(recs))
	}
	header := recs[0]
	idx := map[string]int{}
	for i, col := range header {
		idx[col] = i
	}
	for _, col := range []string{"timestamp", "name", "pathname", "country", "region", "city", "city_zh", "utm_campaign"} {
		if _, ok := idx[col]; !ok {
			t.Fatalf("missing exported CSV column %q in %v", col, header)
		}
	}
	row1, row2 := recs[1], recs[2]
	if row1[idx["region"]] != "Guangdong" || row1[idx["city"]] != "Shenzhen" || row1[idx["city_zh"]] != "深圳" || row1[idx["utm_campaign"]] != "winter_campaign" {
		t.Fatalf("unexpected row1 values: %v", row1)
	}
	if row2[idx["name"]] != "'=CMD()" || row2[idx["title"]] != "'=TITLE" {
		t.Fatalf("expected formula injection escaping in row2, got name=%q title=%q", row2[idx["name"]], row2[idx["title"]])
	}
}

func TestGoalsAndFunnelsLifecycle(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "product")
	x.setup(t)
	x.addSite(t, "goals.example")
	x.call(t, "PUT", "/api/sites/goals.example/share", map[string]any{"enabled": true}, 200)

	var settingsRes struct {
		Shares []struct {
			Slug string `json:"slug"`
		} `json:"shares"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/goals.example/settings", nil, 200), &settingsRes); err != nil {
		t.Fatal(err)
	}
	if len(settingsRes.Shares) == 0 {
		t.Fatal("expected default share link on site")
	}
	shareSlug := settingsRes.Shares[0].Slug

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='goals.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	events := []struct {
		at                            int64
		name, path, vis, ses, country string
	}{
		// v1 (CN): full funnel /, /pricing, /docs/intro, Signup
		{now - 600, "pageview", "/", "v1", "s1", "CN"},
		{now - 540, "pageview", "/pricing", "v1", "s1", "CN"},
		{now - 480, "pageview", "/docs/intro", "v1", "s1", "CN"},
		{now - 420, "Signup", "/pricing", "v1", "s1", "CN"},
		// v2 (US): steps 1 and 2 only
		{now - 500, "pageview", "/", "v2", "s2", "US"},
		{now - 400, "pageview", "/pricing", "v2", "s2", "US"},
		// v3 (US): out-of-order events (Signup -> /pricing -> /) completes step 1 only
		{now - 520, "Signup", "/pricing", "v3", "s3", "US"},
		{now - 460, "pageview", "/pricing", "v3", "s3", "US"},
		{now - 390, "pageview", "/", "v3", "s3", "US"},
		// v4 (CN): step 1 only
		{now - 300, "pageview", "/", "v4", "s4", "CN"},
	}
	for _, ev := range events {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,country_code) VALUES(?,?,?,'goals.example',?,?,?,?,?)",
			siteID, ev.at, ev.name, ev.path, ev.vis, ev.ses, ev.vis, ev.country,
		); err != nil {
			t.Fatal(err)
		}
	}

	type goalResp struct {
		Goal SiteGoal `json:"goal"`
	}
	var g1, g2, g3 goalResp
	b1 := x.call(t, "POST", "/api/sites/goals.example/goals", map[string]any{"name": "Docs Prefix", "type": "page", "value": "/docs/*"}, 200)
	_ = json.Unmarshal(b1, &g1)
	b2 := x.call(t, "POST", "/api/sites/goals.example/goals", map[string]any{"name": "Signup Event", "type": "event", "value": "Signup"}, 200)
	_ = json.Unmarshal(b2, &g2)
	b3 := x.call(t, "POST", "/api/sites/goals.example/goals", map[string]any{
		"name": "Signup Funnel",
		"type": "funnel",
		"steps": []map[string]string{
			{"kind": "page", "value": "/"},
			{"kind": "page", "value": "/pricing"},
			{"kind": "event", "value": "Signup"},
		},
	}, 200)
	_ = json.Unmarshal(b3, &g3)

	var report struct {
		TotalVisitors int64        `json:"totalVisitors"`
		Goals         []GoalResult `json:"goals"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/goals.example/goals?period=today", nil, 200), &report); err != nil {
		t.Fatal(err)
	}
	if report.TotalVisitors != 4 || len(report.Goals) != 3 {
		t.Fatalf("unexpected goals summary: total=%d len=%d", report.TotalVisitors, len(report.Goals))
	}
	if report.Goals[0].Visitors != 1 || report.Goals[0].ConversionRate != 25 {
		t.Fatalf("unexpected docs prefix goal result: %+v", report.Goals[0])
	}
	if report.Goals[1].Visitors != 2 || report.Goals[1].ConversionRate != 50 {
		t.Fatalf("unexpected event goal result: %+v", report.Goals[1])
	}
	funnel := report.Goals[2]
	if funnel.Visitors != 1 || len(funnel.StepResults) != 3 ||
		funnel.StepResults[0].Visitors != 4 ||
		funnel.StepResults[1].Visitors != 2 ||
		funnel.StepResults[2].Visitors != 1 {
		t.Fatalf("unexpected funnel counts: %+v steps=%+v", funnel, funnel.StepResults)
	}

	// Filter propagation + unauthenticated share endpoint.
	anon := &http.Client{Timeout: 5 * time.Second}
	resp, err := anon.Get(x.server.URL + "/api/share/" + shareSlug + "/goals?period=today&country=US")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 from share goals, got %d", resp.StatusCode)
	}
	var filtered struct {
		TotalVisitors int64        `json:"totalVisitors"`
		Goals         []GoalResult `json:"goals"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&filtered); err != nil {
		t.Fatal(err)
	}
	if filtered.TotalVisitors != 2 || filtered.Goals[2].StepResults[1].Visitors != 1 || filtered.Goals[2].StepResults[2].Visitors != 0 {
		t.Fatalf("unexpected US-filtered share goals: %+v", filtered)
	}

	// Delete a single goal, then verify site deletion removes goal settings.
	x.call(t, "DELETE", "/api/sites/goals.example/goals/"+g1.Goal.ID, nil, 200)
	if len(x.app.loadSiteGoals(context.Background(), siteID)) != 2 {
		t.Fatal("expected 2 remaining goals after delete")
	}
	x.call(t, "DELETE", "/api/sites/goals.example", map[string]any{"confirmation": "goals.example"}, 200)
	if len(x.app.loadSiteGoals(context.Background(), siteID)) != 0 {
		t.Fatal("expected site deletion to remove site goals")
	}
}

func TestGoalsSessionEntryFilterAccuracy(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "product")
	x.setup(t)
	x.addSite(t, "goals-entry.example")

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='goals-entry.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	events := []struct {
		at                        int64
		name, path, src, vis, ses string
	}{
		// v1 enters from chatgpt.com; subsequent hops and conversion are Direct (normal browser behavior).
		{now - 600, "pageview", "/", "chatgpt.com", "ai-v1", "ai-s1"},
		{now - 540, "pageview", "/pricing", "Direct", "ai-v1", "ai-s1"},
		{now - 480, "Signup", "/pricing", "Direct", "ai-v1", "ai-s1"},
		// v2 enters from google.com and also converts.
		{now - 500, "pageview", "/", "google.com", "seo-v2", "seo-s2"},
		{now - 440, "pageview", "/pricing", "Direct", "seo-v2", "seo-s2"},
		{now - 400, "Signup", "/pricing", "Direct", "seo-v2", "seo-s2"},
		// v3 enters from chatgpt.com and drops after step 1.
		{now - 300, "pageview", "/", "chatgpt.com", "ai-v3", "ai-s3"},
		// v4 & v5 trigger orphan events without a pageview so rate clamping is also exercised.
		{now - 200, "Signup", "/pricing", "Direct", "orphan-v4", "orphan-s4"},
		{now - 180, "Signup", "/pricing", "Direct", "orphan-v5", "orphan-s5"},
	}
	for _, ev := range events {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,referrer_source,user_id,session_id,session_visitor_id) VALUES(?,?,?,'goals-entry.example',?,?,?,?,?)",
			siteID, ev.at, ev.name, ev.path, ev.src, ev.vis, ev.ses, ev.vis,
		); err != nil {
			t.Fatal(err)
		}
	}

	x.call(t, "POST", "/api/sites/goals-entry.example/goals", map[string]any{"name": "Signup Event", "type": "event", "value": "Signup"}, 200)
	x.call(t, "POST", "/api/sites/goals-entry.example/goals", map[string]any{
		"name": "AI Funnel",
		"type": "funnel",
		"steps": []map[string]string{
			{"kind": "page", "value": "/"},
			{"kind": "page", "value": "/pricing"},
			{"kind": "event", "value": "Signup"},
		},
	}, 200)

	var unfiltered struct {
		TotalVisitors int64        `json:"totalVisitors"`
		Goals         []GoalResult `json:"goals"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/sites/goals-entry.example/goals?period=today", nil, 200), &unfiltered); err != nil {
		t.Fatal(err)
	}
	if unfiltered.TotalVisitors != 3 || unfiltered.Goals[0].Visitors != 4 || unfiltered.Goals[0].ConversionRate != 100 {
		t.Fatalf("expected conversion rate clamped to 100%% when 4 converting visitors vs 3 pageview visitors, got total=%d goal=%+v", unfiltered.TotalVisitors, unfiltered.Goals[0])
	}

	for _, filter := range []string{"channel=ai", "source=chatgpt.com"} {
		var rep struct {
			TotalVisitors int64        `json:"totalVisitors"`
			Goals         []GoalResult `json:"goals"`
		}
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites/goals-entry.example/goals?period=today&"+filter, nil, 200), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.TotalVisitors != 2 {
			t.Fatalf("[%s] expected 2 total visitors, got %d", filter, rep.TotalVisitors)
		}
		if rep.Goals[0].Visitors != 1 || rep.Goals[0].Conversions != 1 || rep.Goals[0].ConversionRate != 50 {
			t.Fatalf("[%s] expected event goal 1 visitor (50%%), got %+v", filter, rep.Goals[0])
		}
		funnel := rep.Goals[1]
		if funnel.Visitors != 1 || funnel.ConversionRate != 50 ||
			len(funnel.StepResults) != 3 ||
			funnel.StepResults[0].Visitors != 2 ||
			funnel.StepResults[1].Visitors != 1 ||
			funnel.StepResults[2].Visitors != 1 {
			t.Fatalf("[%s] expected AI funnel 2->1->1, got visitors=%d steps=%+v", filter, funnel.Visitors, funnel.StepResults)
		}
	}
}

func TestSummaryComparePreviousSeries(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.call(t, "POST", "/api/sites", map[string]any{"domain": "cmp.example", "name": "Compare", "timezone": "Etc/UTC"}, 200)

	var siteID int64
	if err := x.app.db.QueryRow("SELECT id FROM sites WHERE domain='cmp.example'").Scan(&siteID); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	prevAt := now.Add(-10 * 24 * time.Hour).Unix()
	currAt := now.Add(-2 * 24 * time.Hour).Unix()

	for i := 0; i < 3; i++ {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','cmp.example','/',?,?,?)",
			siteID, prevAt+int64(i*60), fmt.Sprintf("p-%d", i), fmt.Sprintf("ps-%d", i), fmt.Sprintf("p-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := x.app.db.Exec(
			"INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,'pageview','cmp.example','/',?,?,?)",
			siteID, currAt+int64(i*60), fmt.Sprintf("c-%d", i), fmt.Sprintf("cs-%d", i), fmt.Sprintf("c-%d", i),
		); err != nil {
			t.Fatal(err)
		}
	}

	var plain Summary
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/cmp.example/summary?period=7d&interval=day", nil, 200), &plain)
	if len(plain.PreviousSeries) != 0 {
		t.Fatalf("expected omitted previousSeries when compare!=1, got %d points", len(plain.PreviousSeries))
	}

	var withCompare Summary
	_ = json.Unmarshal(x.call(t, "GET", "/api/sites/cmp.example/summary?period=7d&interval=day&compare=1", nil, 200), &withCompare)
	if len(withCompare.PreviousSeries) == 0 {
		t.Fatal("expected populated previousSeries when compare=1")
	}
	var prevSum int64
	for _, pt := range withCompare.PreviousSeries {
		prevSum += pt.Visitors
	}
	if prevSum != 3 || withCompare.Overview.Visitors != 5 {
		t.Fatalf("unexpected compare series sum (%d) or current overview (%d)", prevSum, withCompare.Overview.Visitors)
	}
}

func TestAccountSessionsAndRevokeOthers(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)

	jar, _ := cookiejar.New(nil)
	client2 := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	loginBody, _ := json.Marshal(map[string]any{"email": "owner@example.test", "password": testPassword})
	req, _ := http.NewRequest("POST", x.server.URL+"/api/login", bytes.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Plost-Request", "1")
	req.Header.Set("Origin", x.server.URL)
	resp, err := client2.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("second client login returned %d", resp.StatusCode)
	}

	var state struct {
		Total  int `json:"total"`
		Others int `json:"others"`
	}
	_ = json.Unmarshal(x.call(t, "GET", "/api/account/sessions", nil, 200), &state)
	if state.Total != 2 || state.Others != 1 {
		t.Fatalf("expected 2 total / 1 other session, got %+v", state)
	}

	var revoked struct {
		OK      bool  `json:"ok"`
		Revoked int64 `json:"revoked"`
	}
	_ = json.Unmarshal(x.call(t, "POST", "/api/account/sessions/revoke-others", nil, 200), &revoked)
	if !revoked.OK || revoked.Revoked != 1 {
		t.Fatalf("expected 1 revoked session, got %+v", revoked)
	}

	_ = json.Unmarshal(x.call(t, "GET", "/api/account/sessions", nil, 200), &state)
	if state.Total != 1 || state.Others != 0 {
		t.Fatalf("expected 1 remaining session, got %+v", state)
	}

	req2, _ := http.NewRequest("GET", x.server.URL+"/api/account/sessions", nil)
	req2.Header.Set("X-Plost-Request", "1")
	req2.Header.Set("Origin", x.server.URL)
	resp2, err := client2.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("expected revoked second client to receive 401, got %d", resp2.StatusCode)
	}
}
