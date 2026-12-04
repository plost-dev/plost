package plost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

func TestOpenDBHeatmapCalendarCellsHaveStableDateAndHourOrder(t *testing.T) {
	lib := os.Getenv("OPENDB_TEST_LIBRARY")
	if lib == "" {
		t.Skip("native library required")
	}
	x := newConfiguredTestApp(t, Config{DataDir: t.TempDir(), DatabaseEngine: "sqlite", Version: "test"})
	x.setup(t)
	x.addSite(t, "calendar.example")
	if _, err := x.app.db.Exec("UPDATE sites SET timezone='Asia/Shanghai'"); err != nil {
		t.Fatal(err)
	}
	loc, _ := time.LoadLocation("Asia/Shanghai")
	for _, v := range []struct{ at, user, hash string }{
		{"2026-12-02T01:00:00", "u4", ""}, {"2026-12-01T23:59:00", "same", ""},
		{"2026-11-26T00:15:00", "u1", ""}, {"2026-11-30T05:00:00", "u2", ""},
		{"2026-12-01T23:59:00", "same", "salted"}, {"2026-11-25T23:59:00", "excluded", ""},
		{"2026-12-01T23:58:00", "same", ""},
	} {
		at, err := time.ParseInLocation("2006-01-02T15:04:05", v.at, loc)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(1,?,'pageview','calendar.example','/',?,?,?)", at.Unix(), v.user, v.user, v.hash); err != nil {
			t.Fatal(err)
		}
	}
	firstDay := time.Date(2026, 11, 26, 0, 0, 0, 0, loc)
	for i := 152; i >= 0; i-- {
		at := firstDay.Add(time.Duration(i) * time.Hour)
		if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,?,'pageview','calendar.example','/',?,?)", at.Unix(), fmt.Sprintf("calendar-%d", i), fmt.Sprintf("calendar-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	source := filepath.Join(x.app.cfg.DataDir, "plost.db")
	if err := x.app.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := Config{DataDir: t.TempDir(), OpenDBLibrary: lib}
	if err := ConvertSQLiteToOpenDB(t.Context(), source, cfg); err != nil {
		t.Fatal(err)
	}
	src, err := readOnlyAuditDB(source)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := opendb.OpenSQL(lib, filepath.Join(cfg.DataDir, "plost.odb"), false)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	reader, err := opendb.OpenSQLReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	site, err := readSite(t.Context(), src, "calendar.example")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 8, 53, 0, 0, loc)
	q := url.Values{"period": {"all"}}
	r, err := parseRangeAt(q, site.Timezone, at)
	if err != nil {
		t.Fatal(err)
	}
	sourceApp := &App{rdb: src, cfg: Config{DatabaseEngine: "sqlite"}}
	nativeApp := &App{db: dst, rdb: reader, cfg: Config{DatabaseEngine: "opendb"}}
	reference, err := sourceApp.selectedReportDetails(t.Context(), site, r, q, map[string]bool{"heatmap": true}, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.Marshal(reference)
	for i := 0; i < 3; i++ {
		got, err := nativeApp.selectedReportDetails(t.Context(), site, r, q, map[string]bool{"heatmap": true}, at, nil)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(got)
		if !bytes.Equal(data, want) {
			t.Fatal("calendar cell order or visitor counts differ")
		}
		cells := got["heatmap"].([]map[string]any)
		if len(cells) != 153 {
			t.Fatal("calendar bounds changed")
		}
		for j, c := range cells {
			at := firstDay.Add(time.Duration(j) * time.Hour)
			count := int64(1)
			if j == 0 || j == 101 || j == 145 {
				count = 2
			}
			if j == 143 {
				count = 3
			}
			if c["date"] != at.Format("2006-01-02") || c["hour"] != int64(at.Hour()) || c["value"] != count {
				t.Fatal("calendar cell order or semantics changed")
			}
		}

	}
}
