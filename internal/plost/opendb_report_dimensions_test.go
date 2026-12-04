package plost

import (
	"context"
	"fmt"
	"github.com/plost-dev/plost/internal/opendb"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOpenDBSharedDimensionsMatchIndependentRankingsAndBoundedFallback(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "dimensions.example")
	x.addSite(t, "other.example")
	for i := range 330 {
		name := "pageview"
		if i%9 == 0 {
			name = "Download"
		}
		if i%27 == 0 {
			name = "404"
		}
		hash := ""
		if i%3 != 0 {
			hash = fmt.Sprintf("normalized-%d", i%7)
		}
		_, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code,browser,os,device,language,screen,title) VALUES(1,?,?,'dimensions.example',?,?,'s',?,?,?,?,?,?,?,?,?)", 100+i%11, name, fmt.Sprintf("/p%d", i%80), fmt.Sprintf("u%d", i%11), hash, fmt.Sprintf("source%d", i%70), fmt.Sprintf("C%03d", i), fmt.Sprintf("B%d", i%70), fmt.Sprintf("OS%d", i%4), fmt.Sprintf("D%d", i%3), []string{"", "en"}[i%2], "1440", fmt.Sprintf("Title%03d", i%270))
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(2,101,'pageview','other.example','/','other','other')"); err != nil {
		t.Fatal(err)
	}
	maxID := int64(330)
	r := Range{From: time.Unix(100, 0), To: time.Unix(111, 0), Period: "all", maxEventID: &maxID}
	columns := append(append([]string{}, nativeVisitorDimensions...), "pathname", "name", "pageVisitors", "titles", "hostnames")
	load := func(ctx context.Context, q url.Values, column string) ([]Row, error) {
		detail := map[string]string{"pageVisitors": "pathname", "titles": "title", "hostnames": "hostname"}[column]
		if detail != "" {
			if rows, used, err := x.app.nativeDimensionRows(ctx, 1, r, q, column); used {
				return rows, err
			}
			return x.app.groupRows(ctx, 1, r, q, detail, " AND name='pageview' AND "+detail+"<>''", true)
		}
		return x.app.rows(ctx, 1, r, q, column, column == "pathname", column == "name")
	}
	for _, q := range []url.Values{{"ui": {"1"}}, {"country": {"C001"}, "ui": {"1"}}} {
		expected := make(map[string][]Row)
		for _, column := range columns {
			rows, err := load(t.Context(), q, column)
			if err != nil {
				t.Fatal(err)
			}
			expected[column] = rows
		}
		for _, budget := range []int64{1, 768 << 20} {
			var scans atomic.Int64
			ctx := x.app.withNativeDimensions(opendb.ObserveSQLQueries(t.Context(), func(v opendb.QueryObservation) {
				if strings.Contains(v.Caller, "readNativeDimensions") {
					scans.Add(1)
				}
			}), 1, r, q, budget)
			cleanup, err := x.app.primeNativeDimensions(ctx, 1, r, q)
			if err != nil {
				t.Fatal(err)
			}
			tasks := make([]func(context.Context) error, 0, len(columns))
			for _, column := range columns {
				tasks = append(tasks, func(ctx context.Context) error {
					rows, err := load(ctx, q, column)
					if err != nil {
						return err
					}
					if !reflect.DeepEqual(rows, expected[column]) {
						return fmt.Errorf("ranking %s changed its independent visitor set, ties, limits, empty labels or event count", column)
					}
					return nil
				})
			}
			wantOverview, overviewErr := x.app.nativeRangeOverview(t.Context(), 1, r, q)
			if overviewErr != nil {
				t.Fatal(overviewErr)
			}
			tasks = append(tasks, func(ctx context.Context) error {
				got, err := x.app.nativeRangeOverview(ctx, 1, r, q)
				if err != nil {
					return err
				}
				if got != wantOverview {
					return fmt.Errorf("shared overview visitor count changed")
				}
				return nil
			})
			err = parallel(ctx, tasks...)
			cleanup()
			if err != nil {
				t.Fatal(err)
			}
			if scans.Load() != 1 {
				t.Fatal("full report repeated the shared scan", scans.Load())
			}
			// A different site/range/filter must use its own SQL, never cached rows.
			if _, used, err := x.app.nativeDimensionRows(ctx, 2, r, q, "country_code"); used || err != nil {
				t.Fatal("cross-site result reused")
			}
			changed := r
			changed.To = changed.To.Add(time.Second)
			if _, used, _ := x.app.nativeDimensionRows(ctx, 1, changed, q, "country_code"); used {
				t.Fatal("different watermark/range reused")
			}
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	cleanup, err := x.app.primeNativeDimensions(x.app.withNativeDimensions(cancelled, 1, r, nil, 768<<20), 1, r, nil)
	cleanup()
	if err == nil {
		t.Fatal("cancelled primer accepted")
	}
}
