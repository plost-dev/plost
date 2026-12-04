package plost

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

type NativeReportAudit struct {
	FrozenHeatmapVerified       bool   `json:"frozenHeatmapVerified,omitempty"`
	FrozenHeatmapCutoffUnix     int64  `json:"frozenHeatmapCutoffUnix,omitempty"`
	SiteID                      int64  `json:"siteId"`
	Query                       string `json:"query"`
	Visitors                    int64  `json:"visitors"`
	Visits                      int64  `json:"visits"`
	Pageviews                   int64  `json:"pageviews"`
	Online                      int64  `json:"fixedCutoffOnline"`
	SQLiteReferenceMilliseconds int64  `json:"sqliteReferenceMilliseconds"`
	OpenDBMilliseconds          int64  `json:"opendbMilliseconds"`
}

type nativeReferenceTimeoutKey struct{}

// WithNativeReferenceTimeout changes only the offline, read-only SQLite
// correctness calculation. Candidate reports retain the fixed online limit.
func WithNativeReferenceTimeout(ctx context.Context, timeout time.Duration) (context.Context, error) {
	if timeout <= 0 || timeout > 30*time.Minute {
		return nil, fmt.Errorf("offline reference timeout must be between zero and 30 minutes")
	}
	return context.WithValue(ctx, nativeReferenceTimeoutKey{}, timeout), nil
}
func nativeReferenceTimeout(ctx context.Context) time.Duration {
	if timeout, ok := ctx.Value(nativeReferenceTimeoutKey{}).(time.Duration); ok {
		return timeout
	}
	return reportComputeMax
}

// AuditNativeReports starts no background workers and writes neither database.
// The source must be a fixed migration snapshot or a stopped installation.
func AuditNativeReports(ctx context.Context, source, target, library string, at time.Time) ([]NativeReportAudit, error) {
	sourceLock, err := lockDirectory(filepath.Dir(source))
	if err != nil {
		return nil, fmt.Errorf("report audit requires a fixed snapshot or stopped source: %w", err)
	}
	defer unlockDirectory(sourceLock)
	lock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		return nil, err
	}
	defer unlockDirectory(lock)
	src, err := readOnlyAuditDB(source)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	dst, err := opendb.OpenSQL(library, target, false)
	if err != nil {
		return nil, err
	}
	defer dst.Close()
	return compareNativeReports(ctx, src, dst, at)
}

// Caller owns the fixed source and candidate locks for the complete audit.
func compareNativeReports(ctx context.Context, src, dst *sql.DB, at time.Time) ([]NativeReportAudit, error) {
	// The fixed read-only source must use the same concurrency/cache policy as
	// the real SQLite report reader, rather than the serialized row-audit pool.
	src.SetMaxOpenConns(readerConns())
	src.SetMaxIdleConns(readerConns())
	defer src.SetMaxOpenConns(1)
	defer src.SetMaxIdleConns(1)
	reader, err := opendb.OpenSQLReader(dst)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	rows, err := src.QueryContext(ctx, "SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY id")
	if err != nil {
		return nil, err
	}
	var sites []Site
	for rows.Next() {
		var s Site
		if err = rows.Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		sites = append(sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var maxID int64
	if err = src.QueryRowContext(ctx, "SELECT COALESCE(MAX(id),0) FROM events_v2").Scan(&maxID); err != nil {
		return nil, err
	}
	lite := &App{db: src, rdb: src, cfg: Config{DatabaseEngine: "sqlite"}}
	native := &App{db: dst, rdb: reader, cfg: Config{DatabaseEngine: "opendb"}}
	var out []NativeReportAudit
	fixedOnline := func(db *sql.DB, site int64) (int64, error) {
		live := Range{From: at.Add(-5 * time.Minute), To: at.Add(time.Second), maxEventID: &maxID}
		w, args := where(site, live, nil)
		var n int64
		e := db.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w, args...).Scan(&n)
		return n, e
	}
	for _, site := range sites {
		online, e := fixedOnline(src, site.ID)
		if e != nil {
			return nil, e
		}
		nativeOnline, e := fixedOnline(reader, site.ID)
		if e != nil {
			return nil, e
		}
		if online != nativeOnline {
			return nil, fmt.Errorf("site %d fixed-cutoff online count differs", site.ID)
		}
		for _, query := range []string{"period=all&ui=1", "period=28d&ui=1", "period=24h&interval=hour&ui=1", "period=24h&country=US&ui=1"} {
			q, _ := url.ParseQuery(query)
			rng, e := parseRangeAt(q, site.Timezone, at)
			if e != nil {
				return nil, e
			}
			rng = rng.asOf(at)
			rng.maxEventID = &maxID
			referenceStarted := time.Now()
			reportCtx, cancel := context.WithTimeout(ctx, nativeReferenceTimeout(ctx))
			a, e := lite.computeReport(reportCtx, site, rng, q)
			cancel()
			if e != nil {
				return nil, fmt.Errorf("SQLite site %d %s: %w", site.ID, query, e)
			}
			referenceElapsed := time.Since(referenceStarted)
			nativeStarted := time.Now()
			reportCtx, cancel = context.WithTimeout(ctx, reportComputeMax)
			b, e := native.computeReport(reportCtx, site, rng, q)
			cancel()
			if e != nil {
				return nil, fmt.Errorf("OpenDB site %d %s: %w", site.ID, query, e)
			}
			nativeElapsed := time.Since(nativeStarted)
			delete(a.Details, "heatmapHour")
			delete(b.Details, "heatmapHour")
			// Online is a separate live metric based on wall-clock time, audited separately.
			a.Overview.Online = 0
			b.Overview.Online = 0
			a.Previous.Online = 0
			b.Previous.Online = 0
			x, e := json.Marshal(a)
			if e != nil {
				return nil, e
			}
			y, e := json.Marshal(b)
			if e != nil {
				return nil, e
			}
			var ax, bx any
			if e = json.Unmarshal(x, &ax); e != nil {
				return nil, e
			}
			if e = json.Unmarshal(y, &bx); e != nil {
				return nil, e
			}
			if e = compareReportValues("report", ax, bx); e != nil {
				return nil, fmt.Errorf("site %d %s: %w", site.ID, query, e)
			}
			out = append(out, NativeReportAudit{SiteID: site.ID, Query: query, Visitors: b.Overview.Visitors, Visits: b.Overview.Visits, Pageviews: b.Overview.Pageviews, Online: online, SQLiteReferenceMilliseconds: referenceElapsed.Milliseconds(), OpenDBMilliseconds: nativeElapsed.Milliseconds()})
		}
	}
	return out, nil
}

func compareReportValues(path string, a, b any) error {
	switch a := a.(type) {
	case map[string]any:
		bb, ok := b.(map[string]any)
		if !ok || len(a) != len(bb) {
			return fmt.Errorf("%s object differs", path)
		}
		for k, v := range a {
			if err := compareReportValues(path+"."+k, v, bb[k]); err != nil {
				return err
			}
		}
	case []any:
		bb, ok := b.([]any)
		if !ok || len(a) != len(bb) {
			return fmt.Errorf("%s array differs", path)
		}
		for i, v := range a {
			if err := compareReportValues(fmt.Sprintf("%s[%d]", path, i), v, bb[i]); err != nil {
				return err
			}
		}
	case float64:
		bb, ok := b.(float64)
		if !ok {
			return fmt.Errorf("%s type differs", path)
		}
		difference := a - bb
		if difference < 0 {
			difference = -difference
		}
		if difference > 1e-9 {
			return fmt.Errorf("%s numeric value differs", path)
		}
	default:
		if fmt.Sprint(a) != fmt.Sprint(b) || fmt.Sprintf("%T", a) != fmt.Sprintf("%T", b) {
			return fmt.Errorf("%s value differs", path)
		}
	}
	return nil
}
