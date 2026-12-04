package plost

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/plost-dev/plost/internal/opendb"
)

// Explicit read-only diagnosis of an already captured migration snapshot.
// Never accepts the online source or dumps report/event values.
func TestOpenDBFixedHeatmapOrderingDiagnosis(t *testing.T) {
	source, target := os.Getenv("PLOST_OPENDB_FIXED_SOURCE"), os.Getenv("PLOST_OPENDB_FIXED_TARGET")
	if source == "" || target == "" {
		t.Skip("explicit fixed migration snapshot and stopped candidate required")
	}
	var origin NativeSnapshotOrigin
	b, err := os.ReadFile(source + ".origin.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &origin); err != nil {
		t.Fatal(err)
	}
	dev, ino, err := migrationFileIdentity(source)
	if err != nil || (dev == origin.Device && ino == origin.Inode) {
		t.Fatal("fixed snapshot required", err)
	}
	srcLock, err := lockDirectory(filepath.Dir(source))
	if err != nil {
		t.Fatal(err)
	}
	defer unlockDirectory(srcLock)
	dstLock, err := lockDirectory(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	defer unlockDirectory(dstLock)
	src, err := readOnlyAuditDB(source)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := opendb.OpenSQL(os.Getenv("OPENDB_TEST_LIBRARY"), target, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	reader, err := opendb.OpenSQLReader(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	site, err := readSite(t.Context(), src, os.Getenv("PLOST_OPENDB_FIXED_SITE"))
	if err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339, os.Getenv("PLOST_OPENDB_FIXED_AT"))
	if err != nil {
		t.Fatal(err)
	}
	q := url.Values{"period": {"all"}}
	r, err := parseRangeAt(q, site.Timezone, at)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{rdb: src, cfg: Config{DatabaseEngine: "sqlite"}}
	n := &App{db: dst, rdb: reader, cfg: Config{DatabaseEngine: "opendb"}}
	x, err := a.selectedReportDetails(t.Context(), site, r, q, map[string]bool{"heatmap": true}, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	y, err := n.selectedReportDetails(t.Context(), site, r, q, map[string]bool{"heatmap": true}, at, nil)
	if err != nil {
		t.Fatal(err)
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	rawEqual := bytes.Equal(xb, yb)
	for _, v := range []map[string]any{x, y} {
		cells := v["heatmap"].([]map[string]any)
		sort.Slice(cells, func(i, j int) bool {
			a, b := cells[i], cells[j]
			if a["date"] != b["date"] {
				return a["date"].(string) < b["date"].(string)
			}
			return a["hour"].(int64) < b["hour"].(int64)
		})
	}
	xb, _ = json.Marshal(x)
	yb, _ = json.Marshal(y)
	normalizedEqual := bytes.Equal(xb, yb)
	t.Logf("DIAGNOSTIC ONLY: rawOrderEqual=%v sortedCellsAndCountsEqual=%v sqliteCells=%d nativeCells=%d", rawEqual, normalizedEqual, len(x["heatmap"].([]map[string]any)), len(y["heatmap"].([]map[string]any)))
	if !normalizedEqual {
		t.Fatal("heatmap values differ beyond ordering")
	}
}
