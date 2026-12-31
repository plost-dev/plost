package plost

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

func backupForRestore(t *testing.T, x *testApp) []byte {
	t.Helper()
	return x.call(t, "POST", "/api/backup", map[string]string{"password": testBackupPassword, "currentPassword": testPassword}, 200)
}

func restoreAndLogin(t *testing.T, x *testApp, backup []byte) {
	t.Helper()
	x.upload(t, "/api/backup/restore", backup, "RESTORE", 200)
	x.call(t, "GET", "/api/sites", nil, 401)
	x.call(t, "POST", "/api/login", map[string]string{"email": "owner@example.test", "password": testPassword}, 200)
}

func waitRestoreGeo(t *testing.T, a *App) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); a.geoUpdating.Load(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("GeoIP did not finish applying the restored settings")
		}
	}
}

func TestRestoreReloadsGoogleMapsWithoutRestoringEnvKeys(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(map[bool]string{true: "enabled", false: "disabled"}[enabled], func(t *testing.T) {
			x := newTestApp(t)
			x.enablePlugins(t, "maps")
			x.setup(t)
			a := x.app
			env := filepath.Join(t.TempDir(), "plost.env")
			if err := os.WriteFile(env, []byte("# environment belongs to this installation\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			a.cfg.EnvFile = env
			x.call(t, "PUT", "/api/google-maps", map[string]any{"enabled": enabled, "key": "AIza" + strings.Repeat("A", 35)}, 200)
			backup := backupForRestore(t, x)

			currentKey := "AIza" + strings.Repeat("B", 35)
			x.call(t, "PUT", "/api/google-maps", map[string]any{"enabled": !enabled, "key": currentKey}, 200)
			a.keysMu.Lock()
			a.cfg.MapboxToken = "pk.current-installation"
			a.cfg.BackupAccessKey, a.cfg.BackupSecretKey, a.cfg.BackupPassword = "current-access", "current-secret", "current-backup-password"
			a.keysMu.Unlock()
			before, err := os.ReadFile(env)
			if err != nil {
				t.Fatal(err)
			}
			restoreAndLogin(t, x, backup)

			var state struct{ Enabled bool }
			if err := json.Unmarshal(x.call(t, "GET", "/api/google-maps", nil, 200), &state); err != nil || state.Enabled != enabled {
				t.Fatalf("Google Maps did not follow the restored switch: enabled=%v, error=%v", state.Enabled, err)
			}
			if allowed := strings.Contains(a.contentSecurityPolicy(), "https://maps.googleapis.com"); allowed != enabled {
				t.Fatal("the page policy still follows the old Google Maps switch")
			}
			a.mu.RLock()
			service, _ := a.mapService(t.Context())
			a.mu.RUnlock()
			if (service == "google") != enabled {
				t.Fatal("the map selected for reports still follows the old switch")
			}
			a.keysMu.RLock()
			keysKept := a.cfg.GoogleMapsKey == currentKey && a.cfg.MapboxToken == "pk.current-installation" &&
				a.cfg.BackupAccessKey == "current-access" && a.cfg.BackupSecretKey == "current-secret" && a.cfg.BackupPassword == "current-backup-password"
			a.keysMu.RUnlock()
			after, err := os.ReadFile(env)
			if !keysKept || err != nil || !bytes.Equal(before, after) {
				t.Fatal("restore changed the running installation's keys or env file")
			}
		})
	}
}

func TestRestoreDropsOldStatisticsCachesAndReloadsCounters(t *testing.T) {
	x := newTestApp(t)
	x.useProbes(&probeFakes{})
	x.setup(t)
	x.addSite(t, "example.com")
	x.event(t, "example.com", "saved-visitor-001", "/saved")
	a := x.app
	a.cnipStats.record(onlinePlace{city: "Saved city"}, true)
	a.mu.RLock()
	a.flushCNIPStats(t.Context())
	a.mu.RUnlock()
	backup := backupForRestore(t, x)

	// These data and the remembered delivery all belong to the database that will be replaced.
	track(t, x, "POST", "/api/event", pageview("evt-after-backup", ""), testChrome)
	a.cnipStats.record(onlinePlace{city: "Removed city"}, true)
	site, err := readSite(t.Context(), a.db, "example.com")
	if err != nil {
		t.Fatal(err)
	}
	trendTotal := func() int64 {
		t.Helper()
		a.mu.RLock()
		points, err := a.dailyTrend(t.Context(), site)
		a.mu.RUnlock()
		if err != nil {
			t.Fatal(err)
		}
		var total int64
		for _, p := range points {
			total += p.Pageviews
		}
		return total
	}
	reportTotal := func() int64 {
		t.Helper()
		var report Report
		if err := json.Unmarshal(x.call(t, "GET", "/api/sites/example.com/report?period=28d", nil, 200), &report); err != nil {
			t.Fatal(err)
		}
		return report.Overview.Pageviews
	}
	if trendTotal() != 2 || reportTotal() != 2 {
		t.Fatal("the pre-restore cache fixture must contain both events")
	}
	a.live.record(site.ID, "removed-visitor", livePlace{at: time.Now().Unix(), country: "GB", lat: 51.5, lon: -0.1})
	ceremonyResponse := httptest.NewRecorder()
	ceremonyRequest := httptest.NewRequest("POST", x.server.URL+"/api/passkeys/register/begin", nil)
	if err := a.saveCeremony(ceremonyResponse, ceremonyRequest, "register", &webauthn.SessionData{}); err != nil {
		t.Fatal(err)
	}
	challengeCookie := ceremonyResponse.Result().Cookies()[0]

	restoreAndLogin(t, x, backup)
	if trendTotal() != 1 || reportTotal() != 1 {
		t.Fatal("statistics from the replaced database leaked through a cache")
	}
	if len(a.live.points(site.ID, time.Now(), "")) != 0 {
		t.Fatal("the restored database kept live locations from the replaced database")
	}
	if got := a.cnipStats.view(); got.Calls != 1 || got.Located != 1 || got.Cities != 1 {
		t.Fatalf("CNIP counters were not restored: %+v", got)
	}
	// The client must still update the restored counter object, and the next flush must not resurrect old counts.
	a.cnip.stats.record(onlinePlace{city: "New city"}, true)
	a.mu.RLock()
	a.flushCNIPStats(t.Context())
	persisted := a.loadCNIPStats().view()
	a.mu.RUnlock()
	if persisted.Calls != 2 || persisted.Cities != 2 {
		t.Fatalf("the next counter flush overwrote the restored values: %+v", persisted)
	}
	ceremonyRequest.AddCookie(challengeCookie)
	if _, ok := a.takeCeremony(httptest.NewRecorder(), ceremonyRequest, "register"); ok {
		t.Fatal("a passkey ceremony from before restore remained usable")
	}
	track(t, x, "POST", "/api/event", pageview("evt-after-backup", "img"), testChrome)
	var count int
	if err := a.db.QueryRow("SELECT count(*) FROM events_v2").Scan(&count); err != nil || count != 2 {
		t.Fatalf("the removed event could not be sent again after restore: count=%d, error=%v", count, err)
	}
}

func TestRestoreReloadsOnlineGeoIPSource(t *testing.T) {
	for _, source := range []string{"online", "off"} {
		t.Run(source, func(t *testing.T) {
			x := newTestApp(t)
			x.setup(t)
			a := x.app
			srv, asked := fakeGeoService(t, map[string]string{
				"203.0.113.5": `{"country_code":"TW","region":"TW-TPE","city":"Taipei"}`,
			})
			a.online = newOnlineGeo(srv.URL+"/v1/", srv.Client())
			x.call(t, "PUT", "/api/geoip", map[string]any{"source": source}, 200)
			waitRestoreGeo(t, a)
			backup := backupForRestore(t, x)
			other := "online"
			if source == "online" {
				other = "off"
			}
			x.call(t, "PUT", "/api/geoip", map[string]any{"source": other}, 200)
			waitRestoreGeo(t, a)
			restoreAndLogin(t, x, backup)
			waitRestoreGeo(t, a)
			r := httptest.NewRequest("POST", "https://stats.example.test/api/event", nil)
			r.Header.Set("X-Forwarded-For", "203.0.113.5")
			got := a.requestCountry(r, time.Now())
			if source == "online" && (got != "TW" || asked.Load() != 1) {
				t.Fatalf("restored online source was not used: country=%q, lookups=%d", got, asked.Load())
			}
			if source == "off" && (got != "" || asked.Load() != 0) {
				t.Fatal("a restored disabled source still sent the visitor's address outside the instance")
			}
		})
	}
}

func TestRestoreDiscardsGeoIPDownloadStartedBeforeRestore(t *testing.T) {
	for _, manual := range []bool{false, true} {
		t.Run(map[bool]string{false: "background", true: "manual"}[manual], func(t *testing.T) {
			archive := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261103", "GB")
			sum := sha256.Sum256(archive)
			started, release := make(chan struct{}), make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version.json" {
					_ = json.NewEncoder(w).Encode(map[string]geoRelease{"GeoLite2-City": {Version: "20261103", SHA256: hex.EncodeToString(sum[:])}})
					return
				}
				if r.URL.Path != "/GeoLite2-City.tar.gz" {
					http.NotFound(w, r)
					return
				}
				close(started)
				<-release
				_, _ = w.Write(archive)
			}))
			t.Cleanup(srv.Close)
			x := newTestApp(t)
			x.setup(t)
			a := x.app
			a.geoHTTP, a.geoMirrorURL = srv.Client(), srv.URL+"/"
			x.call(t, "PUT", "/api/geoip", map[string]any{"source": "off"}, 200)
			waitRestoreGeo(t, a)
			backup := backupForRestore(t, x)
			done := make(chan struct{})
			if manual {
				if _, err := a.db.Exec("UPDATE settings SET value='plost' WHERE key='geoip_source'"); err != nil {
					t.Fatal(err)
				}
				go func() { _, _ = a.updateGeoIP(context.Background()); close(done) }()
			} else {
				x.call(t, "PUT", "/api/geoip", map[string]any{"source": "plost"}, 200)
				close(done)
			}
			// Ensure a failed assertion can still shut the local server and worker down.
			released := false
			defer func() {
				if !released {
					close(release)
				}
			}()
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("the old GeoIP download did not start")
			}
			restoreAndLogin(t, x, backup)
			close(release)
			released = true
			<-done
			waitRestoreGeo(t, a)
			if a.geo.ready() || a.geoOnline.Load() {
				t.Fatal("the pre-restore download re-enabled geolocation after restoring the off setting")
			}
			if _, err := os.Stat(a.geoFile()); !os.IsNotExist(err) {
				t.Fatal("the pre-restore download installed a database after restore")
			}
			a.mu.RLock()
			source, _, state := a.geoSettings(t.Context())
			a.mu.RUnlock()
			if source != "off" || state.Source != "" || state.Error != "" {
				t.Fatalf("the old job overwrote restored GeoIP state: source=%q state=%+v", source, state)
			}
		})
	}
}

func TestRestoreGeoIPUnloadWinsOverPendingFileRefresh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "country.mmdb")
	now := time.Now()
	writeGeoDB(t, path, geoRecords, now.Add(-time.Hour))
	g, err := openGeoIP(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		changed := now.Add(time.Duration(i) * time.Second)
		if err := os.Chtimes(path, changed, changed); err != nil {
			t.Fatal(err)
		}
		g.ResetCheck()
		g.Refresh(now)
		// Restoring the off/online source unloads this mapping while the file refresh may still be reading it.
		g.unload()
		for deadline := time.Now().Add(5 * time.Second); g.Reloading(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the pending GeoIP file refresh did not finish")
			}
		}
		if g.ready() {
			t.Fatal("the pending file refresh undid the restored source's unload")
		}
		if err := g.load(); err != nil {
			t.Fatal(err)
		}
	}
}
