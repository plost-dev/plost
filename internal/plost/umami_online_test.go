package plost

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// fakeUmamiConn adds what the import page needs to the in-memory snapshot of import_umami_test.go.
type fakeUmamiConn struct {
	*fakeUmami
	onEvent func(UmamiEvent)
	closed  bool
}

func (f *fakeUmamiConn) Summaries(ctx context.Context) ([]UmamiWebsiteSummary, error) {
	var out []UmamiWebsiteSummary
	for _, w := range f.websites {
		s := UmamiWebsiteSummary{ID: w.ID, Name: w.Name, Domain: w.Domain}
		for _, e := range f.events[w.ID] {
			if e.Type == 1 || e.Type == 2 {
				s.Events++
			}
		}
		out = append(out, s)
	}
	return out, nil
}

func (f *fakeUmamiConn) Events(ctx context.Context, id string, w ImportWindow, fn func(UmamiEvent) error) error {
	return f.fakeUmami.Events(ctx, id, w, func(e UmamiEvent) error {
		if f.onEvent != nil {
			f.onEvent(e)
		}
		return fn(e)
	})
}

func (f *fakeUmamiConn) Close() { f.closed = true }

func onlineUmamiApp(t *testing.T, conn *fakeUmamiConn) *testApp {
	t.Helper()
	x := newTestApp(t)
	x.enablePlugins(t, "import")
	x.setup(t)
	x.app.openUmami = func(context.Context, string) (umamiConnection, error) { return conn, nil }
	return x
}

func waitUmamiJob(t *testing.T, x *testApp) umamiJob {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var out struct {
			Job *umamiJob `json:"job"`
		}
		if err := json.Unmarshal(x.call(t, "GET", "/api/import/umami", nil, 200), &out); err != nil {
			t.Fatal(err)
		}
		if out.Job != nil && out.Job.State != "running" {
			return *out.Job
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the Umami job did not finish")
	return umamiJob{}
}

func countRows(t *testing.T, x *testApp, query string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := x.app.db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const umamiTestURL = "postgres://umami@127.0.0.1/umami"

func TestOnlineUmamiImportWritesAndVerifies(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	x := onlineUmamiApp(t, conn)
	x.addSite(t, "example.com")

	var listed struct {
		Websites []UmamiWebsiteSummary `json:"websites"`
	}
	if err := json.Unmarshal(x.call(t, "POST", "/api/import/umami/connect", map[string]any{"url": umamiTestURL}, 200), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Websites) != 3 || listed.Websites[0].Events == 0 || !conn.closed {
		t.Fatalf("websites = %+v, closed = %v", listed.Websites, conn.closed)
	}

	start := map[string]any{"url": umamiTestURL, "timezone": "America/New_York", "sites": []umamiTarget{
		{WebsiteID: fixA, Domain: "example.com"}, {WebsiteID: fixB, Domain: "nyc.example.com"},
	}}
	x.call(t, "POST", "/api/import/umami/start", start, 200)
	job := waitUmamiJob(t, x)
	if job.State != "done" || len(job.Sites) != 2 {
		t.Fatalf("job = %+v", job)
	}
	for _, s := range job.Sites {
		if len(s.Problems) > 0 || s.Inserted == 0 || s.Read != s.Total || s.Days == 0 {
			t.Fatalf("site = %+v", s)
		}
	}
	if !job.Sites[1].Created || job.Sites[0].Created {
		t.Fatalf("created = %v, %v", job.Sites[0].Created, job.Sites[1].Created)
	}
	if tz := countRows(t, x, "SELECT count(*) FROM sites WHERE domain='nyc.example.com' AND timezone='America/New_York' AND public=0"); tz != 1 {
		t.Fatal("the new site does not use the chosen time zone")
	}
	want := expectedTotals(conn.events[fixA], ImportWindow{})
	if got := countRows(t, x, "SELECT count(*) FROM events_v2 e JOIN sites s ON s.id=e.site_id WHERE s.domain='example.com' AND e.name='pageview'"); got != want.pageviews {
		t.Fatalf("pageviews = %d, want %d", got, want.pageviews)
	}

	// A second run finds everything in place and adds nothing.
	x.call(t, "POST", "/api/import/umami/start", start, 200)
	again := waitUmamiJob(t, x)
	if again.State != "done" || again.Sites[0].Inserted != 0 || again.Sites[0].AlreadyImported != job.Sites[0].Inserted {
		t.Fatalf("repeat = %+v", again.Sites[0])
	}

	var imported struct {
		Sites []struct {
			Domain string `json:"domain"`
			Events int64  `json:"events"`
		} `json:"sites"`
	}
	if err := json.Unmarshal(x.call(t, "GET", "/api/import/umami/sites", nil, 200), &imported); err != nil {
		t.Fatal(err)
	}
	if len(imported.Sites) != 2 || imported.Sites[0].Domain != "example.com" || imported.Sites[0].Events != job.Sites[0].Inserted {
		t.Fatalf("imported = %+v", imported.Sites)
	}
}

func TestOnlineUmamiImportStopsAtLiveData(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	x := onlineUmamiApp(t, conn)
	x.addSite(t, "example.com")
	cut := time.Date(2026, 10, 21, 12, 0, 0, 0, time.UTC)
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) SELECT id,?,'pageview','example.com','/live','live','live' FROM sites WHERE domain='example.com'", cut.Unix()); err != nil {
		t.Fatal(err)
	}
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL, "sites": []umamiTarget{{WebsiteID: fixA, Domain: "example.com"}}}, 200)
	job := waitUmamiJob(t, x)
	if job.State != "done" || job.Sites[0].Until != cut.Unix() {
		t.Fatalf("job = %+v", job.Sites[0])
	}
	want := expectedTotals(conn.events[fixA], ImportWindow{Until: cut})
	if got := countRows(t, x, "SELECT count(*) FROM events_v2 WHERE source_id<>'' AND name='pageview'"); got != want.pageviews {
		t.Fatalf("imported pageviews = %d, want %d", got, want.pageviews)
	}
	if late := countRows(t, x, "SELECT count(*) FROM events_v2 WHERE source_id<>'' AND timestamp>=?", cut.Unix()); late != 0 {
		t.Fatalf("%d imported events overlap live data", late)
	}

	// Removing the import keeps what Plost collected itself.
	x.call(t, "DELETE", "/api/import/umami/sites/example.com", nil, 200)
	removed := waitUmamiJob(t, x)
	if removed.State != "done" || removed.Removed != job.Sites[0].Inserted {
		t.Fatalf("removal = %+v", removed)
	}
	if n := countRows(t, x, "SELECT count(*) FROM events_v2"); n != 1 {
		t.Fatalf("%d events left, want the live one", n)
	}
}

func TestOnlineUmamiImportUndoesAMismatch(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	conn.tamperDays = func(website string, days []UmamiDay) []UmamiDay {
		if website == fixB {
			days[0].Visitors++
		}
		return days
	}
	x := onlineUmamiApp(t, conn)
	x.addSite(t, "example.com")
	umamiBatchSize = 5
	t.Cleanup(func() { umamiBatchSize = 1000 })
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL, "sites": []umamiTarget{
		{WebsiteID: fixA, Domain: "example.com"}, {WebsiteID: fixB, Domain: "nyc.example.com"},
	}}, 200)
	job := waitUmamiJob(t, x)
	if job.State != "failed" || len(job.Sites[1].Problems) == 0 || job.Error == "" {
		t.Fatalf("job = %+v", job)
	}
	if n := countRows(t, x, "SELECT count(*) FROM events_v2"); n != 0 {
		t.Fatalf("%d events left after the failed import", n)
	}
	if n := countRows(t, x, "SELECT count(*) FROM sites WHERE domain='nyc.example.com'"); n != 0 {
		t.Fatal("the site created by the failed import is still there")
	}
	if n := countRows(t, x, "SELECT count(*) FROM sites WHERE domain='example.com'"); n != 1 {
		t.Fatal("the existing site was removed")
	}
}

func TestOnlineUmamiImportCanBeCancelled(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	x := onlineUmamiApp(t, conn)
	x.addSite(t, "example.com")
	umamiBatchSize = 5
	t.Cleanup(func() { umamiBatchSize = 1000 })
	seen := 0
	conn.onEvent = func(UmamiEvent) {
		if seen++; seen == 20 {
			x.app.umamiMu.Lock()
			x.app.umamiJob.cancel()
			x.app.umamiMu.Unlock()
		}
	}
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL, "sites": []umamiTarget{{WebsiteID: fixA, Domain: "example.com"}}}, 200)
	job := waitUmamiJob(t, x)
	if job.State != "cancelled" {
		t.Fatalf("job = %+v", job)
	}
	if n := countRows(t, x, "SELECT count(*) FROM events_v2"); n != 0 {
		t.Fatalf("%d events left after cancelling", n)
	}
}

func TestOnlineUmamiImportRejectsBadInput(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	x := onlineUmamiApp(t, conn)
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL}, 400)
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL, "timezone": "Mars/Base", "sites": []umamiTarget{{WebsiteID: fixA, Domain: "example.com"}}}, 400)
	x.call(t, "POST", "/api/import/umami/start", map[string]any{"url": umamiTestURL, "sites": []umamiTarget{{WebsiteID: fixA, Domain: "a.example.com"}, {WebsiteID: fixB, Domain: "a.example.com"}}}, 200)
	if job := waitUmamiJob(t, x); job.State != "failed" {
		t.Fatalf("job = %+v", job)
	}
	x.app.openUmami = nil
	x.call(t, "POST", "/api/import/umami/connect", map[string]any{"url": "mysql://root@localhost/umami"}, 400)
	// Signed-out requests see nothing.
	y := newTestApp(t)
	y.enablePlugins(t, "import")
	y.call(t, "GET", "/api/import/umami", nil, 401)
}

func TestCancellingARepeatKeepsTheEarlierImport(t *testing.T) {
	conn := &fakeUmamiConn{fakeUmami: umamiFixture()}
	x := onlineUmamiApp(t, conn)
	x.addSite(t, "example.com")
	start := map[string]any{"url": umamiTestURL, "sites": []umamiTarget{{WebsiteID: fixA, Domain: "example.com"}}}
	// The first run only reaches the first day.
	cut := time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC)
	full := conn.events[fixA]
	var early []UmamiEvent
	for _, e := range full {
		if e.CreatedAt.Before(cut) {
			early = append(early, e)
		}
	}
	conn.events[fixA] = early
	x.call(t, "POST", "/api/import/umami/start", start, 200)
	if job := waitUmamiJob(t, x); job.State != "done" {
		t.Fatalf("first run = %+v", job)
	}
	before := countRows(t, x, "SELECT count(*) FROM events_v2")

	conn.events[fixA] = full
	umamiBatchSize = 5
	t.Cleanup(func() { umamiBatchSize = 1000 })
	seen := 0
	conn.onEvent = func(UmamiEvent) {
		if seen++; seen == len(full)-3 {
			x.app.umamiMu.Lock()
			x.app.umamiJob.cancel()
			x.app.umamiMu.Unlock()
		}
	}
	x.call(t, "POST", "/api/import/umami/start", start, 200)
	if job := waitUmamiJob(t, x); job.State != "cancelled" {
		t.Fatalf("second run = %+v", job)
	}
	if after := countRows(t, x, "SELECT count(*) FROM events_v2"); after != before {
		t.Fatalf("%d events after cancelling the repeat, want the %d of the first run", after, before)
	}
}
