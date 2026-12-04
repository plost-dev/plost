package plost

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// DiagnoseNativeReport measures one complete report on a stopped candidate.
// It is read-only validation, not an all-field audit or a cutover proof.
func DiagnoseNativeReport(ctx context.Context, target, library, domain, query string, at time.Time) (NativeReportAudit, error) {
	var out NativeReportAudit
	if at.IsZero() {
		return out, errors.New("fixed diagnostic cutoff required")
	}
	lock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return out, err
	}
	defer unlockDirectory(lock)
	db, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return out, err
	}
	defer db.Close()
	reader, err := opendb.OpenSQLReader(db)
	if err != nil {
		return out, err
	}
	defer reader.Close()
	site, err := readSite(ctx, db, domain)
	if err != nil {
		return out, err
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return out, err
	}
	rng, err := parseRangeAt(q, site.Timezone, at)
	if err != nil {
		return out, err
	}
	rng = rng.asOf(at)
	app := &App{db: db, rdb: reader, cfg: Config{DatabaseEngine: "opendb"}}
	reportCtx, cancel := context.WithTimeout(ctx, reportComputeMax)
	defer cancel()
	started := time.Now()
	r, err := app.computeReport(reportCtx, site, rng, q)
	if err != nil {
		return out, err
	}
	return NativeReportAudit{SiteID: site.ID, Query: query, Visitors: r.Overview.Visitors, Visits: r.Overview.Visits, Pageviews: r.Overview.Pageviews, OpenDBMilliseconds: time.Since(started).Milliseconds()}, nil
}
