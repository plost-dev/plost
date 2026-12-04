package plost

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"
)

func TestExactWindowMetricsAPIUsesSiteScopedReadOnlyKey(t *testing.T) {
	for _, engine := range []string{"sqlite", "opendb"} {
		t.Run(engine, func(t *testing.T) {
			cfg := Config{DataDir: t.TempDir(), DatabaseEngine: engine, OpenDBLibrary: os.Getenv("OPENDB_TEST_LIBRARY")}
			if engine == "opendb" && cfg.OpenDBLibrary == "" {
				t.Skip("native library required")
			}
			x := newConfiguredTestApp(t, cfg)
			x.setup(t)
			x.addSite(t, "metrics.example")
			x.addSite(t, "other.example")
			x.addSite(t, "empty.example")
			for _, v := range []struct {
				site, at                  int
				name, user, session, hash string
			}{
				{1, 10, "pageview", "a", "a", ""}, {1, 11, "pageview", "a", "a", ""},
				{1, 12, "pageview", "a", "b", ""}, {1, 13, "pageview", "browser-b", "c", "hash-b"},
				{1, 14, "Download", "a", "a", ""}, {1, 20, "pageview", "boundary", "end", ""},
				{2, 15, "pageview", "other", "other", ""},
			} {
				if _, err := x.app.db.Exec("INSERT INTO events_v2(site_id,timestamp,name,hostname,pathname,user_id,session_id,session_visitor_id) VALUES(?,?,?,'metrics.example','/',?,?,?)", v.site, v.at, v.name, v.user, v.session, v.hash); err != nil {
					t.Fatal(err)
				}
			}
			var created struct {
				Key string `json:"key"`
			}
			if err := json.Unmarshal(x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "metrics.example", "name": "Window metrics"}, 200), &created); err != nil {
				t.Fatal(err)
			}
			call := func(key, query string) (int, struct {
				Counts windowMetrics `json:"counts"`
				Last   int64         `json:"lastEventAt"`
			}) {
				t.Helper()
				var out struct {
					Counts windowMetrics `json:"counts"`
					Last   int64         `json:"lastEventAt"`
				}
				req, _ := http.NewRequest("GET", x.server.URL+"/api/v1/metrics"+query, nil)
				if key != "" {
					req.Header.Set("Authorization", "Bearer "+key)
				}
				res := mustDo(t, x.client, req)
				defer res.Body.Close()
				if res.StatusCode == 200 {
					if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
						t.Fatal(err)
					}
				}
				return res.StatusCode, out
			}
			code, out := call(created.Key, "?from=10&to=20")
			want := windowMetrics{Pageviews: 4, Visitors: 2, Visits: 3, Bounces: 2, Events: 1}
			if code != 200 || out.Counts != want || out.Last != 20 {
				t.Fatal("window metrics, half-open boundary or site scope changed", code, out)
			}
			for _, query := range []string{"?from=10&to=10", "?from=0&to=1"} {
				code, out := call(created.Key, query)
				if code != 200 || out.Counts != (windowMetrics{}) {
					t.Fatal("empty window changed", code, out)
				}
			}
			for _, query := range []string{"?from=-1&to=20", "?from=20&to=10", "?from=no&to=20", "?from=1&from=2&to=20", "?from=10&to=20&extra=x", fmt.Sprintf("?from=0&to=%s", strconv.FormatInt(1<<62, 10))} {
				if code, _ := call(created.Key, query); code != 400 {
					t.Fatal("invalid range accepted", code)
				}
			}
			if code, _ := call(created.Key, "?from=10&to=20&domain=other.example"); code != 403 {
				t.Fatal("cross-site key accepted", code)
			}
			if code, _ := call("", "?from=10&to=20"); code != 401 {
				t.Fatal("owner cookie bypassed API key", code)
			}
			if code, _ := call("plst_invalid", "?from=10&to=20"); code != 401 {
				t.Fatal("invalid key accepted", code)
			}
			var emptyKey struct {
				Key string `json:"key"`
			}
			if err := json.Unmarshal(x.call(t, "POST", "/api/api-keys", map[string]string{"domain": "empty.example", "name": "Empty metrics"}, 200), &emptyKey); err != nil {
				t.Fatal(err)
			}
			if code, out := call(emptyKey.Key, "?from=0&to=0"); code != 200 || out.Counts != (windowMetrics{}) || out.Last != 0 {
				t.Fatal("empty-site liveness changed", code, out)
			}
			if engine == "opendb" {
				got, err := x.app.nativeWindowMetrics(t.Context(), 1, Range{From: time.Unix(10, 0), To: time.Unix(20, 0)}, 1)
				if err == nil || got != (windowMetrics{}) {
					t.Fatal("bounded metrics returned partial results", got, err)
				}
				if err := x.app.rdb.PingContext(t.Context()); err != nil {
					t.Fatal("budget failure retained reader", err)
				}
			}
			var keys struct {
				Keys []struct {
					ID     int64  `json:"id"`
					Domain string `json:"domain"`
				} `json:"keys"`
			}
			json.Unmarshal(x.call(t, "GET", "/api/api-keys", nil, 200), &keys)
			for _, key := range keys.Keys {
				if key.Domain == "metrics.example" {
					x.call(t, "DELETE", "/api/api-keys/"+strconv.FormatInt(key.ID, 10), nil, 200)
				}
			}
			if code, _ := call(created.Key, "?from=10&to=20"); code != 401 {
				t.Fatal("revoked key accepted", code)
			}
		})
	}
}
