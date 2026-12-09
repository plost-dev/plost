package plost

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
)

func init() { geoFirstCheck = time.Hour }

// geoArchive builds a MaxMind-style .tar.gz holding one database of the given type that places 81.2.69.0/24.
func geoArchive(t *testing.T, dbType, folder, country string) []byte {
	t.Helper()
	w, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: dbType, Description: map[string]string{"en": "test"}, IPVersion: 6, RecordSize: 24})
	if err != nil {
		t.Fatal(err)
	}
	_, network, _ := net.ParseCIDR("81.2.69.0/24")
	rec := mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String(country)}, "location": mmdbtype.Map{"latitude": mmdbtype.Float64(51.5142), "longitude": mmdbtype.Float64(-0.0931)}}
	if err := w.Insert(network, rec); err != nil {
		t.Fatal(err)
	}
	var db bytes.Buffer
	if _, err := w.WriteTo(&db); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	gz := gzip.NewWriter(&out)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		body []byte
	}{{folder + "/COPYRIGHT.txt", []byte("test")}, {folder + "/" + folder[:strings.LastIndex(folder, "_")] + ".mmdb", db.Bytes()}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(f.body)
	}
	tw.Close()
	gz.Close()
	return out.Bytes()
}

// geoMirror serves archives the way ipdata.plost.io does, and counts the archive downloads.
type geoMirror struct {
	mu               sync.Mutex
	files            map[string][]byte     // edition -> archive
	sums             map[string]string     // edition -> published checksum, when it should differ from the archive's
	versions         map[string]geoRelease // the Plost mirror's version.json; empty: the mirror has none
	downloads        atomic.Int32
	versionHits      atomic.Int32
	lastArchiveQuery atomic.Value
	srv              *httptest.Server
}

func newGeoMirror(t *testing.T) *geoMirror {
	m := &geoMirror{files: map[string][]byte{}, sums: map[string]string{}, versions: map[string]geoRelease{}}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "version.json" {
			m.versionHits.Add(1)
			if len(m.versions) == 0 {
				http.NotFound(w, r)
				return
			}
			json.NewEncoder(w).Encode(m.versions)
			return
		}
		edition, isSum := strings.TrimSuffix(strings.TrimSuffix(name, ".sha256"), ".tar.gz"), strings.HasSuffix(name, ".sha256")
		body, ok := m.files[edition]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if isSum {
			sum := m.sums[edition]
			if sum == "" {
				h := sha256.Sum256(body)
				sum = hex.EncodeToString(h[:])
			}
			w.Write([]byte(sum + "  " + edition + "_20261103.tar.gz\n"))
			return
		}
		m.downloads.Add(1)
		m.lastArchiveQuery.Store(r.URL.RawQuery)
		w.Write(body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *geoMirror) set(edition string, archive []byte, sum string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.files[edition], m.sums[edition] = archive, sum
}

func geoTestApp(t *testing.T, m *geoMirror) *testApp {
	x := newTestApp(t)
	x.app.geoHTTP = m.srv.Client()
	x.app.geoMirrorURL = m.srv.URL + "/"
	return x
}

func geoDirFiles(t *testing.T, a *App) []string {
	t.Helper()
	entries, err := os.ReadDir(a.geoDir())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var geoTestAddr = netip.MustParseAddr("81.2.69.160")

func TestGeoIPDownloadsVerifiesAndReplacesOldVersion(t *testing.T) {
	m := newGeoMirror(t)
	m.set("GeoLite2-City", geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261001", "GB"), "")
	x := geoTestApp(t, m)
	a := x.app
	if a.geo.ready() {
		t.Fatal("a new instance should start without a database")
	}
	// A download cut off earlier leaves a temporary file behind; the next run clears it.
	os.MkdirAll(a.geoDir(), 0o700)
	os.WriteFile(filepath.Join(a.geoDir(), ".download-stale.tmp"), []byte("partial"), 0o600)

	state, err := a.updateGeoIP(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// Without version.json the version comes from the archive's name in the checksum line.
	if state.Edition != "GeoLite2-City" || state.Source != "plost" || state.Error != "" || state.Size == 0 || state.Version != "20261103" || state.Latest != "20261103" {
		t.Fatalf("state = %+v", state)
	}
	if got := a.geo.country(geoTestAddr, time.Now()); got != "GB" {
		t.Fatalf("country = %q, want GB", got)
	}
	if _, _, ok := a.geo.location(geoTestAddr, time.Now()); !ok {
		t.Fatal("the City database should place the address")
	}
	if files := geoDirFiles(t, a); len(files) != 1 || files[0] != "GeoLite2.mmdb" {
		t.Fatalf("geoip directory holds %v, want only GeoLite2.mmdb", files)
	}

	// The same published version is not downloaded again.
	if _, err := a.updateGeoIP(t.Context()); err != nil || m.downloads.Load() != 1 {
		t.Fatalf("downloads = %d, err = %v; an unchanged version should not be fetched", m.downloads.Load(), err)
	}

	// A new version replaces the old one, which leaves the directory.
	m.set("GeoLite2-City", geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261101", "IE"), "")
	if _, err := a.updateGeoIP(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := a.geo.country(geoTestAddr, time.Now()); got != "IE" {
		t.Fatalf("country after update = %q, want IE", got)
	}
	if files := geoDirFiles(t, a); len(files) != 1 {
		t.Fatalf("geoip directory holds %v after an update, want one database", files)
	}
}

func TestGeoIPRejectsBadDownloadsAndKeepsTheOldDatabase(t *testing.T) {
	m := newGeoMirror(t)
	m.set("GeoLite2-City", geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261001", "GB"), "")
	x := geoTestApp(t, m)
	a := x.app
	if _, err := a.updateGeoIP(t.Context()); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		archive []byte
		sum     string
		want    string
	}{
		"checksum":  {geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261101", "IE"), strings.Repeat("0", 64), "SHA-256"},
		"edition":   {geoArchive(t, "GeoLite2-Country", "GeoLite2-City_20261101", "IE"), "", "GeoLite2-Country"},
		"not gzip":  {[]byte("not an archive"), "", "压缩包"},
		"no sum":    {geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261101", "IE"), "nonsense", "SHA-256"},
		"no member": {geoArchive(t, "GeoLite2-City", "Other_20261101", "IE"), "", "GeoLite2-City.mmdb"},
	}
	for name, c := range cases {
		m.set("GeoLite2-City", c.archive, c.sum)
		state, err := a.updateGeoIP(t.Context())
		if err == nil || !strings.Contains(state.Error, c.want) {
			t.Fatalf("%s: err = %v, state error %q, want one naming %q", name, err, state.Error, c.want)
		}
		if got := a.geo.country(geoTestAddr, time.Now()); got != "GB" {
			t.Fatalf("%s: a failed update replaced the database in use (country %q)", name, got)
		}
		if files := geoDirFiles(t, a); len(files) != 1 {
			t.Fatalf("%s: a failed update left %v", name, files)
		}
	}
}

func TestGeoIPSettingsFallBackToCityAndMirrorAndTurnOff(t *testing.T) {
	m := newGeoMirror(t)
	m.set("GeoLite2-City", geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261001", "GB"), "")
	x := geoTestApp(t, m)
	x.setup(t)
	a := x.app
	env := filepath.Join(t.TempDir(), "plost.env")
	a.cfg.EnvFile = env

	wait := func() {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); a.geoUpdating.Load(); {
			if time.Now().After(deadline) {
				t.Fatal("the background update did not finish")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// Only GeoLite2-City is offered; an instance that chose Country before uses City.
	x.call(t, "PUT", "/api/geoip", map[string]any{"edition": "GeoLite2-Country"}, 400)
	if _, err := a.db.Exec("INSERT INTO settings(key,value) VALUES('geoip_edition','GeoLite2-Country') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
		t.Fatal(err)
	}
	if _, edition, _ := a.geoSettings(t.Context()); edition != "GeoLite2-City" {
		t.Fatalf("edition = %q", edition)
	}

	// Downloads come only from the mirror: MaxMind keys are no longer taken, and an instance that chose its own
	// MaxMind account before falls back to the mirror.
	x.call(t, "PUT", "/api/geoip", map[string]any{"source": "maxmind"}, 400)
	x.call(t, "PUT", "/api/geoip", map[string]any{"account": "123456", "key": "abcdefghijklmnop_mmk"}, 400)
	if b, _ := os.ReadFile(env); strings.Contains(string(b), "MAXMIND") {
		t.Fatalf("env file: %q", b)
	}
	if _, err := a.db.Exec("INSERT INTO settings(key,value) VALUES('geoip_source','maxmind') ON CONFLICT(key) DO UPDATE SET value=excluded.value"); err != nil {
		t.Fatal(err)
	}
	x.call(t, "PUT", "/api/geoip", map[string]any{"edition": "GeoLite2-City"}, 200)
	wait()
	var view geoView
	json.Unmarshal(x.call(t, "POST", "/api/geoip/update", nil, 200), &view)
	if view.Source != "plost" || view.State.Source != "plost" || view.State.Error != "" || a.geo.country(geoTestAddr, time.Now()) != "GB" {
		t.Fatalf("after the fallback to the mirror: %+v", view)
	}

	// Off removes the database.
	x.call(t, "PUT", "/api/geoip", map[string]any{"source": "off"}, 200)
	wait()
	if a.geo.ready() || len(geoDirFiles(t, a)) != 0 {
		t.Fatal("turning GeoIP off should unload and delete the database")
	}
}

func TestGeoIPFlagDatabaseIsLeftAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "GeoLite2-Country.mmdb")
	writeGeoDB(t, path, map[string]any{"81.2.69.0/24": "GB"}, time.Now())
	a, err := Open(Config{DataDir: t.TempDir(), Version: "test", GeoIPPath: path})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.geoManaged() {
		t.Fatal("-geoip-db should turn off the downloads")
	}
	if _, err := os.Stat(a.geoDir()); !os.IsNotExist(err) {
		t.Fatal("no download directory should be made")
	}
}

func TestGeoDue(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	ok := geoState{Source: "plost", Edition: "GeoLite2-City", CheckedAt: now.Add(-time.Hour).Unix()}
	failed := ok
	failed.Error = "x"
	cases := []struct {
		name            string
		source, edition string
		state           geoState
		loaded          bool
		want            bool
	}{
		{"fresh install", "plost", "GeoLite2-City", geoState{}, false, true},
		{"checked an hour ago", "plost", "GeoLite2-City", ok, true, false},
		{"a day later", "plost", "GeoLite2-City", geoState{Source: "plost", Edition: "GeoLite2-City", CheckedAt: now.Add(-25 * time.Hour).Unix()}, true, true},
		{"edition changed", "plost", "GeoLite2-Country", ok, true, true},
		{"failed an hour ago", "plost", "GeoLite2-City", failed, true, true},
		{"failed just now", "plost", "GeoLite2-City", geoState{Source: "plost", Edition: "GeoLite2-City", CheckedAt: now.Unix(), Error: "x"}, true, false},
		{"off and empty", "off", "GeoLite2-City", geoState{}, false, false},
		{"off with a database", "off", "GeoLite2-City", ok, true, true},
	}
	for _, c := range cases {
		if got := geoDue(c.source, c.edition, c.state, c.loaded, now); got != c.want {
			t.Errorf("%s: due = %v, want %v", c.name, got, c.want)
		}
	}
}

// The Plost mirror's version.json says which version is newest: the same version is not fetched again, and a
// new one is downloaded and recorded as the version in use.
func TestGeoIPFollowsMirrorVersion(t *testing.T) {
	m := newGeoMirror(t)
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	first := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261110", "GB")
	m.set("GeoLite2-City", first, "")
	m.versions["GeoLite2-City"] = geoRelease{Version: "20261110", SHA256: sum(first), PublishedAt: 1700000000}
	a := geoTestApp(t, m).app
	state, err := a.updateGeoIP(t.Context())
	if err != nil || state.Version != "20261110" || state.Latest != "20261110" || state.LatestAt != 1700000000 || m.downloads.Load() != 1 {
		t.Fatalf("state = %+v, downloads = %d, err = %v", state, m.downloads.Load(), err)
	}
	if state, err = a.updateGeoIP(t.Context()); err != nil || m.downloads.Load() != 1 || state.Version != "20261110" {
		t.Fatalf("an unchanged version was fetched again: %+v, downloads = %d, err = %v", state, m.downloads.Load(), err)
	}
	next := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261113", "IE")
	m.mu.Lock()
	m.files["GeoLite2-City"] = next
	m.versions["GeoLite2-City"] = geoRelease{Version: "20261113", SHA256: sum(next), PublishedAt: 1700300000}
	m.mu.Unlock()
	if state, err = a.updateGeoIP(t.Context()); err != nil || state.Version != "20261113" || m.downloads.Load() != 2 {
		t.Fatalf("state = %+v, downloads = %d, err = %v", state, m.downloads.Load(), err)
	}
	if got := a.geo.country(geoTestAddr, time.Now()); got != "IE" {
		t.Fatalf("country after the new version = %q, want IE", got)
	}
}

func TestGeoIPGetChecksMirrorForNewerVersion(t *testing.T) {
	m := newGeoMirror(t)
	sum := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	first := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261110", "GB")
	m.set("GeoLite2-City", first, "")
	m.versions["GeoLite2-City"] = geoRelease{Version: "20261110", SHA256: sum(first), PublishedAt: 1700000000}

	x := geoTestApp(t, m)
	x.setup(t)
	a := x.app
	if _, err := a.updateGeoIP(t.Context()); err != nil {
		t.Fatal(err)
	}

	var view geoView
	json.Unmarshal(x.call(t, "GET", "/api/geoip", nil, 200), &view)
	if view.State.Version != "20261110" || view.State.Latest != "20261110" {
		t.Fatalf("initial view = %+v", view.State)
	}

	// Publish a newer version on the mirror and expire the in-memory cache so GET /api/geoip notices it without downloading.
	next := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261113", "IE")
	m.mu.Lock()
	m.files["GeoLite2-City"] = next
	m.versions["GeoLite2-City"] = geoRelease{Version: "20261113", SHA256: sum(next), PublishedAt: 1700300000}
	m.mu.Unlock()
	a.geoRelease.mu.Lock()
	a.geoRelease.until = time.Time{}
	a.geoRelease.mu.Unlock()

	hitsBefore := m.versionHits.Load()
	json.Unmarshal(x.call(t, "GET", "/api/geoip", nil, 200), &view)
	if view.State.Version != "20261110" || view.State.Latest != "20261113" || view.State.LatestAt != 1700300000 || m.downloads.Load() != 1 {
		t.Fatalf("after publish: state = %+v, downloads = %d", view.State, m.downloads.Load())
	}
	hitsAfterFirst := m.versionHits.Load()
	if hitsAfterFirst != hitsBefore+1 {
		t.Fatalf("version.json hits = %d, want %d", hitsAfterFirst, hitsBefore+1)
	}

	// A second GET reuses the cached version.json answer.
	json.Unmarshal(x.call(t, "GET", "/api/geoip", nil, 200), &view)
	if m.versionHits.Load() != hitsAfterFirst {
		t.Fatalf("version.json hits after repeat GET = %d, want %d", m.versionHits.Load(), hitsAfterFirst)
	}

	// Clicking update downloads the new version with ?v=<version> cache-busting and applies it.
	json.Unmarshal(x.call(t, "POST", "/api/geoip/update", nil, 200), &view)
	if q, _ := m.lastArchiveQuery.Load().(string); q != "v=20261113" {
		t.Fatalf("archive query = %q, want v=20261113", q)
	}
	if view.State.Version != "20261113" || view.State.Latest != "20261113" || !view.Loaded || view.State.Error != "" {
		t.Fatalf("after manual update: view = %+v", view)
	}
	if got := a.geo.country(geoTestAddr, time.Now()); got != "IE" {
		t.Fatalf("country after manual update = %q, want IE", got)
	}

	// A failed download after discovering a newer release keeps State.Latest alongside the error and old database.
	bad := geoArchive(t, "GeoLite2-City", "GeoLite2-City_20261120", "FR")
	m.mu.Lock()
	m.files["GeoLite2-City"] = bad
	m.versions["GeoLite2-City"] = geoRelease{Version: "20261120", SHA256: strings.Repeat("0", 64), PublishedAt: 1700600000}
	m.mu.Unlock()
	x.call(t, "POST", "/api/geoip/update", nil, 502)

	json.Unmarshal(x.call(t, "GET", "/api/geoip", nil, 200), &view)
	if view.State.Version != "20261113" || view.State.Latest != "20261120" || view.State.Error == "" {
		t.Fatalf("after failed update: state = %+v", view.State)
	}
	if got := a.geo.country(geoTestAddr, time.Now()); got != "IE" {
		t.Fatalf("country after failed update = %q, want IE", got)
	}
}
