package plost

import (
	"encoding/binary"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestHistoryPageAndDimensionRanks(t *testing.T) {
	x := newNativeTestApp(t)
	x.setup(t)
	x.addSite(t, "history.example")
	var ceiling int64
	for i, v := range []struct {
		at                                  int
		sid, path, visitor, source, country string
	}{
		{12, "one", "/prefix/b", "u", "chatgpt.com", "US"},
		{10, "one", "/prefix/a", "v", "example.com", "CA"},
		{12, "one", "/prefix/c", "w", "example.com", "CA"},
		{13, "two", "/prefix/a", "v", "chatgpt.com", "US"},
		{11, "", "/prefix/b", "", "", "US"},
		{14, "", "", "u", "", "US"},
		{18, "three", "/prefix/c", "u", "example.com", "US"},
		{19, "four", "/prefix/a", "v", "example.com", "US"},
		{20, "five", "/prefix/a", "v", "example.com", "US"},
	} {
		_, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id,referrer_source,country_code,utm_medium,utm_campaign,utm_source) VALUES(1,?,'pageview','history.example',?,'fallback',?,?,?,?,?,'spring','partner')", v.at, v.path, v.sid, v.visitor, v.source, v.country, []string{"", "social"}[i%2])
		if err != nil {
			t.Fatal(err)
		}
		ceiling++
	}
	r := Range{From: time.Unix(10, 0), To: time.Unix(22, 0), Period: "all", maxEventID: &ceiling}
	if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id) VALUES(1,11,'pageview','history.example','/late','v','late')"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []url.Values{{"ui": {"1"}}, {"ui": {"1"}, "country": {"US"}}} {
		ctx := t.Context()
		ends := &nativeEndpoints{maxID: ceiling, bits: make([]byte, ceiling/4+1)}
		bounds := []time.Time{r.From, time.Unix(13, 0), r.To}
		ov, points, e := x.app.mergeCalendarWithEnds(ctx, 1, r, q, bounds, ends)
		if e != nil {
			t.Fatal(e)
		}
		expected, series, e := x.app.nativeCalendarSummary(ctx, 1, r, q, bounds, 1<<20)
		if e != nil || ov != expected || !reflect.DeepEqual(points, series) {
			t.Fatal(ov, expected, e)
		}
		groups, e := x.app.historyPageRanks(ctx, 1, r, q, ends)
		if e != nil {
			t.Fatal(e)
		}
		entry, exit, e := x.app.nativePageEndsWithBudget(ctx, 1, r, q, 1)
		if e != nil || !reflect.DeepEqual(entry, groups["entryPages"]) || !reflect.DeepEqual(exit, groups["exitPages"]) {
			t.Fatal(entry, exit, groups, e)
		}
		dims, e := x.app.historyDimensions(ctx, 1, r, q, 2<<20)
		if e != nil {
			t.Fatal(e)
		}
		ref, e := x.app.readNativeDimensions(ctx, 1, r, q, 2<<20)
		if e != nil {
			t.Fatal(e)
		}
		for _, k := range []string{"pathname", "pageVisitors"} {
			if !reflect.DeepEqual(ref[k], groups[k]) {
				t.Fatal(k, ref[k], groups[k])
			}
		}
		for _, k := range append(append([]string{}, nativeVisitorDimensions...), "hostnames", "__overviewVisitors") {
			if !reflect.DeepEqual(ref[k], dims[k]) {
				t.Fatal(k, ref[k], dims[k])
			}
		}
		for key, col := range map[string]string{"utm": "utm_source", "utmMediums": "utm_medium", "campaigns": "utm_campaign"} {
			direct, e := x.app.nativeRanking(ctx, 1, r, q, col, " AND name='pageview' AND "+col+"<>''", true, 200)
			if e != nil || !reflect.DeepEqual(direct, dims[key]) {
				t.Fatal(key, direct, dims[key], e)
			}
		}
		ch, ai, e := x.app.nativeChannelsWithBudget(ctx, 1, r, q, 1)
		if e != nil || !reflect.DeepEqual(ch, dims["channels"]) || !reflect.DeepEqual(ai, dims["aiSources"]) {
			t.Fatal(ch, ai, dims, e)
		}
		if fallback, e := x.app.historyDimensions(ctx, 1, r, q, 1); e != nil || fallback != nil {
			t.Fatal("dictionary overflow did not fall back", e)
		}
	}
}

func TestHistoryPrefixSpillsAndChecksums(t *testing.T) {
	a := App{cfg: Config{DataDir: t.TempDir()}}
	for _, corrupt := range []bool{false, true} {
		r := a.newNativeRuns(t.Context())
		defer r.close()
		r.limit = 4096
		prefix := strings.Repeat("共同路径/", 8)
		for i := 0; i < 110; i++ {
			visitor := []string{"", "x", "x\x01", "x\x01\x02", "x\x01"}[i%5]
			data := binary.AppendUvarint(nil, uint64(len(visitor)))
			data = append(data, visitor...)
			data = append(data, byte(i%4))
			if e := r.add(prefix+string(rune('a'+i%7)), string(data)); e != nil {
				t.Fatal(e)
			}
		}
		if r.file == nil || len(r.offsets) < 2 {
			t.Fatal("expected multiple runs")
		}
		if corrupt {
			if _, err := r.file.WriteAt([]byte{255}, 12); err != nil {
				t.Fatal(err)
			}
		}
		out, err := r.historyRanks()
		if corrupt {
			if err == nil {
				t.Fatal("corruption missed")
			}
			continue
		}
		if err != nil || len(out["pageVisitors"]) != 7 || r.written >= int64(110*len(prefix)/2) {
			t.Fatal(err, r.written)
		}
		for _, row := range out["pageVisitors"] {
			if row.Value != 4 {
				t.Fatal(row)
			}
		}
	}
	e := nativeEndpoints{bits: make([]byte, 2), maxID: 7}
	e.mark(8, 1)
	if e.bits != nil {
		t.Fatal("unexpected ID should disable endpoint reuse")
	}
}
