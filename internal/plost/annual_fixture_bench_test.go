//go:build annual_bench

package plost

// Opt-in verification of actual application report/cache functions against the
// isolated annual specimen. Never opens an application instance or normal data.
import (
	"context"
	"encoding/json"
	"github.com/plost-dev/plost/internal/reportquery"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAnnualSyntheticApplicationReport(t *testing.T) {
	root := os.Getenv("PLOST_ANNUAL_SYNTHETIC_DIR")
	if root == "" {
		t.Skip("explicit new annual synthetic fixture required")
	}
	root = filepath.Clean(root)
	if !strings.HasPrefix(root, "/tmp/plost-annual-") {
		t.Fatal("only task-created temporary specimen directories are accepted")
	}
	data, e := os.ReadFile(filepath.Join(root, "fixture.json"))
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Fixture   string `json:"fixture"`
		Validated bool   `json:"validated"`
		Pageviews int64  `json:"pageviews"`
		Visitors  int64  `json:"visitors"`
		Visits    int64  `json:"visits"`
	}
	if json.Unmarshal(data, &fixture) != nil || fixture.Fixture != "plost-annual-synthetic-v1" || !fixture.Validated {
		t.Fatal("invalid synthetic marker")
	}
	db, e := openReader(filepath.Join(root, "specimen.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var appID int
	if e = db.QueryRow("PRAGMA application_id").Scan(&appID); e != nil || appID != 1347174990 {
		t.Fatal("not a benchmark database")
	}
	a := &App{cfg: Config{DatabaseEngine: "sqlite"}, rdb: db, jobCtx: context.Background()}
	site := Site{ID: 1, Domain: "annual.example.test", Timezone: "UTC", CreatedAt: 1}
	to := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ranges := map[string]Range{"12mo": {From: to.AddDate(-1, 0, 0), To: to, Period: "12mo"}, "30d": {From: to.AddDate(0, 0, -30), To: to, Period: "30d"}}
	results := []map[string]any{}
	for _, period := range []string{"12mo", "30d", "12mo", "30d", "12mo"} {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		report, err := a.cachedReport(ctx, site, ranges[period], url.Values{"period": {period}})
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		elapsed := float64(time.Since(start).Microseconds()) / 1000
		if period == "12mo" && (report.Overview.Visitors != fixture.Visitors || report.Overview.Visits != fixture.Visits || report.Overview.Pageviews != fixture.Pageviews || len(report.Countries) != 200) {
			t.Fatalf("annual cardinality mismatch: %+v / %d countries", report.Overview, len(report.Countries))
		}
		results = append(results, map[string]any{"period": period, "elapsed_ms": elapsed, "overview": report.Overview, "countries": len(report.Countries), "scope": "actual cachedReport/computeReport, core report; no ui details, HTTP or browser"})
		t.Logf("actual application %s: %.3f ms", period, elapsed)
	}

	// Capture the real SQLite planner without using another SQLite build.
	plans := map[string][][]any{}
	for name, query := range map[string]string{
		"countries": "SELECT country_code,count(DISTINCT " + visitorSQL + ") FROM events_v2 WHERE site_id=? AND timestamp>=? AND timestamp<? AND name='pageview' GROUP BY country_code",
		"summary":   reportquery.SQLiteOverview("site_id=? AND timestamp>=? AND timestamp<?", visitorSQL, visitSQL),
	} {
		rows, err := db.Query("EXPLAIN QUERY PLAN "+query, 1, ranges["12mo"].From.Unix(), to.Unix())
		if err != nil {
			t.Fatal(err)
		}
		plan := [][]any{}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err = rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, []any{id, parent, detail})
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
		plans[name] = plan
	}
	planJSON, err := json.MarshalIndent(plans, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "application-plans.json"), planJSON, 0600); err != nil {
		t.Fatal(err)
	}
	encoded, e := json.MarshalIndent(results, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "application-results.json"), encoded, 0600); e != nil {
		t.Fatal(e)
	}
}
