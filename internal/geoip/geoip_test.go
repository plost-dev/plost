package geoip

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestChinaRegionCodeAndCNIPStats(t *testing.T) {
	for name, want := range map[string]string{
		"江苏": "CN-JS", "江苏省": "CN-JS", "广西壮族自治区": "CN-GX",
		"北京市": "CN-BJ", "新疆维吾尔自治区": "CN-XJ", "未知": "未知",
	} {
		if got := ChinaRegionCode(name); got != want {
			t.Fatalf("ChinaRegionCode(%q) = %q, want %q", name, got, want)
		}
	}

	stats := LoadCNIPStatsFromJSON("{}", time.Unix(1700000000, 0))
	stats.Record(OnlinePlace{Country: "CN", City: "南京"}, true)
	view := stats.View()
	if view.Calls != 1 || view.Located != 1 || view.Cities != 1 {
		t.Fatalf("unexpected view: %+v", view)
	}
	raw, dirty := stats.TakeDirtyJSON()
	if !dirty || raw == "" {
		t.Fatal("expected dirty JSON payload")
	}
	if _, stillDirty := stats.TakeDirtyJSON(); stillDirty {
		t.Fatal("expected dirty flag cleared")
	}
}

func TestOnlineCacheAndCNIPVersion(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/v1/203.0.113.5":
			_, _ = w.Write([]byte(`{"country_code":"CN","region":"浙江","city":"杭州","latitude":"30.29","longitude":"120.153"}`))
		case "/version.json":
			_, _ = w.Write([]byte(`{"version":"2026-11-01","updatedAt":1700000100}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	o := NewOnline(srv.URL+"/v1/", srv.Client())
	now := time.Now()
	p := o.Place(netip.MustParseAddr("203.0.113.5"), now)
	if p.Country != "CN" || p.City != "杭州" || !p.Placed {
		t.Fatalf("unexpected online place: %+v", p)
	}
	_ = o.Place(netip.MustParseAddr("203.0.113.5"), now.Add(time.Minute))
	_ = o.Place(netip.MustParseAddr("127.0.0.1"), now)
	if hits.Load() != 1 {
		t.Fatalf("expected 1 lookup hit, got %d", hits.Load())
	}

	v := NewCNIPVersion(srv.URL+"/version.json", srv.Client())
	rel := v.Get(context.Background())
	if rel == nil || rel.Version != "2026-11-01" {
		t.Fatalf("unexpected release: %+v", rel)
	}
}
