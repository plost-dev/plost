package plost

import (
	"context"
	"testing"
	"time"
)

func TestAnomalyTop404Path(t *testing.T) {
	x := newTestApp(t)
	x.enablePlugins(t, "pulse")
	x.setup(t)
	x.addSite(t, "paths.example")
	ctx := context.Background()
	site, err := readSite(ctx, x.app.db, "paths.example")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	seed := func(path string, count int, age time.Duration) {
		for i := 0; i < count; i++ {
			seedEventV2(t, x, site.ID, site.Domain, now.Add(-age).Unix(), "404", path, "", "Direct", "visit", "session")
		}
	}
	seed("/old", 15, 48*time.Hour)
	seed("/z", 9, time.Hour)
	seed("/a", 7, time.Hour)
	check := func(want string) {
		t.Helper()
		report, err := x.app.detectSiteAnomalies(ctx, site, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range report.Anomalies {
			if item.Kind == "notfound_surge" && item.Sample == want {
				return
			}
		}
		t.Errorf("expected most frequent 404 path %s", want)
	}
	check("/z")
	seed("/a", 2, time.Hour)
	check("/a")
}
