package plost

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// The settings page can keep a GeoLite2 database up to date by itself, so a deployer need not run geoipupdate:
// it downloads from the Plost mirror (ipdata.plost.io, no account needed). A download is checked against its published SHA-256, unpacked, opened and verified
// before it is renamed over the database in use; the previous version and every leftover download are then
// deleted, so the data directory holds one database at a time. -geoip-db turns all of this off: the file it
// names is the deployer's to update.

const (
	geoMirrorBase = "https://ipdata.plost.io/"

	geoCheckDaily    = 24 * time.Hour   // how often a working database is checked for a new version
	geoRetryAfter    = time.Hour        // how soon a failed check is tried again
	geoLatestKeep    = 15 * time.Minute // how long a mirror version.json answer is reused on GET /api/geoip
	geoLatestMiss    = 2 * time.Minute  // how soon a failed version.json look is tried again
	geoLatestTimeout = 3 * time.Second  // cap GET /api/geoip latency when the mirror is slow
	geoDownloadMax   = 256 << 20        // the City archive is about 28 MB
	geoUnpackedMax   = 512 << 20        // the City database is about 50 MB
	geoDownloadTime  = 10 * time.Minute
)

// geoFirstCheck is how long after start the first check waits; tests push it out so they never reach the network.
var geoFirstCheck = 20 * time.Second

var (
	geoEditions = map[string]bool{"GeoLite2-City": true} // City only; an instance that chose Country before uses City
	geoSources  = map[string]bool{"plost": true, "online": true, "off": true}
	sha256Form  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// geoState is what the settings page shows about the downloaded database, kept in settings.geoip_state.
type geoState struct {
	Source    string `json:"source,omitempty"`   // where the database in use came from
	Edition   string `json:"edition,omitempty"`  // which database it is
	SHA256    string `json:"sha256,omitempty"`   // of the archive it came in, compared with the published one
	Version   string `json:"version,omitempty"`  // MaxMind's build date of the database in use, as 20261103
	Latest    string `json:"latest,omitempty"`   // the newest version the source offered at the last check
	LatestAt  int64  `json:"latestAt,omitempty"` // when the Plost mirror published it
	BuiltAt   int64  `json:"builtAt,omitempty"`  // when MaxMind built it
	Size      int64  `json:"size,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"` // when it was put in place
	CheckedAt int64  `json:"checkedAt,omitempty"` // the last look for a new version, successful or not
	Error     string `json:"error,omitempty"`     // why that look failed
}

func (a *App) geoManaged() bool { return a.cfg.GeoIPPath == "" }

func (a *App) geoDir() string { return filepath.Join(a.cfg.DataDir, "geoip") }

func (a *App) geoFile() string { return filepath.Join(a.geoDir(), "GeoLite2.mmdb") }

// geoSettings reads the chosen source and edition. An instance that used its own MaxMind account before falls back
// to the mirror. Without a choice the Plost mirror's City database is used, so a
// new instance places its visitors without any setup.
func (a *App) geoSettings(ctx context.Context) (source, edition string, state geoState) {
	source = a.setting(ctx, "geoip_source", "plost")
	if !geoSources[source] {
		source = "plost"
	}
	edition = a.setting(ctx, "geoip_edition", "GeoLite2-City")
	if !geoEditions[edition] {
		edition = "GeoLite2-City"
	}
	_ = json.Unmarshal([]byte(a.setting(ctx, "geoip_state", "{}")), &state)
	return source, edition, state
}

func (a *App) saveGeoState(state geoState, epoch uint64) {
	data, _ := json.Marshal(state)
	a.mu.RLock()
	defer a.mu.RUnlock()
	if epoch != a.epoch {
		return
	}
	if err := a.setSetting(context.Background(), "geoip_state", string(data)); err != nil {
		log.Printf("GeoIP state not saved: %v", err)
	}
}

// geoDue reports whether the background check should look for a new version now.
func geoDue(source, edition string, state geoState, loaded bool, now time.Time) bool {
	if source == "off" || source == "online" { // no database is kept; remove one that is
		return loaded || state.Source != ""
	}
	if !loaded || state.Source != source || state.Edition != edition {
		return state.Error == "" || now.Unix()-state.CheckedAt >= int64(geoRetryAfter/time.Second)
	}
	wait := geoCheckDaily
	if state.Error != "" {
		wait = geoRetryAfter
	}
	return now.Unix()-state.CheckedAt >= int64(wait/time.Second)
}

func (a *App) geoipLoop() {
	defer a.workers.Done()
	if !a.geoManaged() {
		return
	}
	timer := time.NewTimer(geoFirstCheck)
	defer timer.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-timer.C:
			a.mu.RLock()
			source, edition, state := a.geoSettings(a.jobCtx)
			a.mu.RUnlock()
			if geoDue(source, edition, state, a.geo.ready(), time.Now()) {
				_, _ = a.updateGeoIP(a.jobCtx)
			}
			timer.Reset(10 * time.Minute)
		}
	}
}

// updateGeoIP brings the database in line with the settings: it downloads a new version when the published one
// differs from the one in use, or removes the database when GeoIP is off. A failure keeps the database in use.
func (a *App) updateGeoIP(ctx context.Context) (geoState, error) {
	if !a.geoUpdating.CompareAndSwap(false, true) {
		return geoState{}, failure(409, "IP 数据库正在更新，请稍后再试")
	}
	defer func() {
		a.geoUpdating.Store(false)
		if a.geoAgain.Swap(false) {
			a.startGeoUpdate()
		}
	}()
	return a.runGeoUpdate(ctx)
}

// runGeoUpdate does the work of updateGeoIP; the caller holds geoUpdating.
func (a *App) runGeoUpdate(ctx context.Context) (geoState, error) {
	a.mu.RLock()
	source, edition, state := a.geoSettings(ctx)
	epoch := a.epoch
	now := time.Now()
	if source == "off" || source == "online" {
		a.geo.unload()
		err := a.clearGeoDir("")
		a.mu.RUnlock()
		state = geoState{}
		if err != nil {
			state.Error = "删除 IP 数据库失败：" + err.Error()
		}
		a.saveGeoState(state, epoch)
		return state, nil
	}
	a.mu.RUnlock()
	next, err := a.downloadGeoIP(ctx, source, edition, state, epoch)
	if err != nil {
		next.CheckedAt, next.Error = now.Unix(), err.Error()
		a.saveGeoState(next, epoch)
		return next, failure(502, err.Error())
	}
	next.CheckedAt = time.Now().Unix()
	a.saveGeoState(next, epoch)
	return next, nil
}

func (a *App) geoMirrorBase() string {
	if a.geoMirrorURL != "" {
		return a.geoMirrorURL
	}
	return geoMirrorBase
}

// geoURLs names the archive and its checksum on the mirror.
func (a *App) geoURLs(edition string) (archive, sum string) {
	base := a.geoMirrorBase()
	return base + edition + ".tar.gz", base + edition + ".tar.gz.sha256"
}

func (a *App) geoClient() *http.Client {
	if a.geoHTTP != nil {
		return a.geoHTTP
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: outboundGuard(a.outboundAllow)}
	return &http.Client{Timeout: geoDownloadTime, Transport: &http.Transport{
		// Environment proxies would make the dial-time address check see the proxy instead of the download host.
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DisableKeepAlives:     true,
	}}
}

// geoGet fetches a URL from the mirror.
func (a *App) geoGet(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Plost/"+a.cfg.Version)
	resp, err := a.geoClient().Do(req)
	if err != nil {
		if errors.Is(err, errNotPublic) {
			return nil, errors.New("下载地址没有解析到公网地址")
		}
		return nil, errors.New("无法连接下载服务器，请检查服务器的网络")
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, errors.New("下载次数过多，请稍后再试")
	}
	return nil, fmt.Errorf("下载服务器返回 HTTP %d", resp.StatusCode)
}

// geoRelease is what a source says about its newest database: its checksum, its version, and when the Plost mirror
// published it.
type geoRelease struct {
	Version     string `json:"version"`
	SHA256      string `json:"sha256"`
	PublishedAt int64  `json:"publishedAt"`
}

var geoVersionForm = regexp.MustCompile(`^[0-9]{8}$`)

type geoLatestCache struct {
	mu       sync.Mutex
	key      string // mirror base + "\x00" + edition
	value    *geoRelease
	until    time.Time
	inFlight chan struct{}
}

// get returns the mirror's latest release for key, refreshing via fetch at most once per TTL or failure window.
func (c *geoLatestCache) get(ctx context.Context, key string, fetch func(context.Context) (geoRelease, error)) (geoRelease, bool) {
	for {
		c.mu.Lock()
		if c.key != key {
			c.key = key
			c.value = nil
			c.until = time.Time{}
			c.inFlight = nil
		}
		if time.Now().Before(c.until) {
			v := c.value
			c.mu.Unlock()
			if v != nil {
				return *v, true
			}
			return geoRelease{}, false
		}
		if c.inFlight != nil {
			ch := c.inFlight
			fallback := c.value
			c.mu.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				if fallback != nil {
					return *fallback, true
				}
				return geoRelease{}, false
			}
		}
		ch := make(chan struct{})
		c.inFlight = ch
		fallback := c.value
		c.mu.Unlock()

		got, err := c.runFetch(ctx, key, ch, fetch)
		if err == nil && got.Version != "" {
			return got, true
		}
		if fallback != nil {
			return *fallback, true
		}
		return geoRelease{}, false
	}
}

func (c *geoLatestCache) runFetch(ctx context.Context, key string, ch chan struct{}, fetch func(context.Context) (geoRelease, error)) (got geoRelease, err error) {
	fctx, cancel := context.WithTimeout(ctx, geoLatestTimeout)
	defer cancel()
	defer func() {
		c.mu.Lock()
		if c.key == key {
			if err == nil && got.Version != "" {
				rel := got
				c.value = &rel
				c.until = time.Now().Add(geoLatestKeep)
			} else {
				// Keep the previous valid release while backing off failed checks.
				c.until = time.Now().Add(geoLatestMiss)
			}
		}
		if c.inFlight == ch {
			c.inFlight = nil
		}
		close(ch)
		c.mu.Unlock()
	}()
	return fetch(fctx)
}

func (c *geoLatestCache) set(key string, rel geoRelease) {
	if rel.Version == "" {
		return
	}
	c.mu.Lock()
	r := rel
	c.key = key
	c.value = &r
	c.until = time.Now().Add(geoLatestKeep)
	c.mu.Unlock()
}

// geoLatest asks the mirror for its newest release. It lists every edition in version.json; a mirror without that file publishes a checksum line that names the archive after its build date.
func (a *App) geoLatest(ctx context.Context, source, edition string) (geoRelease, error) {
	if source == "plost" {
		base := a.geoMirrorBase()
		if resp, err := a.geoGet(ctx, base+"version.json"); err == nil {
			var list map[string]geoRelease
			err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&list)
			resp.Body.Close()
			if r, ok := list[edition]; err == nil && ok {
				r.SHA256 = strings.ToLower(r.SHA256)
				if sha256Form.MatchString(r.SHA256) && geoVersionForm.MatchString(r.Version) {
					return r, nil
				}
			}
		}
	}
	_, sumURL := a.geoURLs(edition)
	resp, err := a.geoGet(ctx, sumURL)
	if err != nil {
		return geoRelease{}, err
	}
	line, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	resp.Body.Close()
	fields := strings.Fields(string(line))
	if len(fields) == 0 || !sha256Form.MatchString(strings.ToLower(fields[0])) {
		return geoRelease{}, errors.New("下载服务器没有给出有效的 SHA-256 校验值")
	}
	r := geoRelease{SHA256: strings.ToLower(fields[0])}
	if len(fields) > 1 { // GeoLite2-City_20261103.tar.gz
		if v := strings.TrimSuffix(strings.TrimPrefix(fields[1], edition+"_"), ".tar.gz"); geoVersionForm.MatchString(v) {
			r.Version = v
		}
	}
	return r, nil
}

func (a *App) downloadGeoIP(ctx context.Context, source, edition string, state geoState, epoch uint64) (geoState, error) {
	latest, err := a.geoLatest(ctx, source, edition)
	if err != nil {
		return state, err
	}
	state.Latest, state.LatestAt = latest.Version, latest.PublishedAt
	if source == "plost" {
		a.geoRelease.set(a.geoMirrorBase()+"\x00"+edition, latest)
	}
	want := latest.SHA256
	if want == state.SHA256 && source == state.Source && edition == state.Edition && a.geo.ready() {
		state.Error = ""
		if state.Version == "" {
			state.Version = latest.Version
		}
		return state, nil
	}
	archiveURL, _ := a.geoURLs(edition)
	if source == "plost" && latest.Version != "" {
		archiveURL += "?v=" + latest.Version
	}
	var resp *http.Response
	if err := os.MkdirAll(a.geoDir(), 0o700); err != nil {
		return state, fmt.Errorf("无法创建 IP 数据库目录：%w", err)
	}
	// Leftovers from a download that was cut off go first, so a failed run cannot pile them up.
	_ = a.clearGeoDir(a.geoFile())

	archive, err := os.CreateTemp(a.geoDir(), ".download-*.tmp")
	if err != nil {
		return state, err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	if resp, err = a.geoGet(ctx, archiveURL); err != nil {
		return state, err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(archive, hash), io.LimitReader(resp.Body, geoDownloadMax+1))
	resp.Body.Close()
	if err != nil {
		return state, errors.New("下载中断，请重试")
	}
	if n > geoDownloadMax {
		return state, errors.New("下载的文件过大")
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return state, errors.New("下载的文件与 SHA-256 校验值不符，已丢弃")
	}

	unpacked, err := os.CreateTemp(a.geoDir(), ".unpack-*.tmp")
	if err != nil {
		return state, err
	}
	defer os.Remove(unpacked.Name())
	size, err := unpackGeoIP(archive, unpacked, edition)
	if cerr := unpacked.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return state, err
	}
	built, err := verifyGeoIP(unpacked.Name(), edition)
	if err != nil {
		return state, err
	}
	if err := os.Chmod(unpacked.Name(), 0o600); err != nil {
		return state, err
	}
	// The transfer runs without the database lock. A restore may have selected another source in the meantime;
	// never install an old job's file or reopen a database that the restored settings turned off.
	a.mu.RLock()
	defer a.mu.RUnlock()
	if epoch != a.epoch {
		return state, context.Canceled
	}
	// Renaming replaces the previous version in one step; lookups keep the old mapping until they switch.
	if err := os.Rename(unpacked.Name(), a.geoFile()); err != nil {
		return state, fmt.Errorf("无法替换 IP 数据库：%w", err)
	}
	if err := a.geo.load(); err != nil {
		return state, fmt.Errorf("新的 IP 数据库无法打开：%w", err)
	}
	_ = a.clearGeoDir(a.geoFile())
	return geoState{Source: source, Edition: edition, SHA256: want, Version: latest.Version, Latest: latest.Version, LatestAt: latest.PublishedAt,
		BuiltAt: built, Size: size, UpdatedAt: time.Now().Unix()}, nil
}

// unpackGeoIP copies the edition's .mmdb out of a MaxMind archive (a .tar.gz holding one dated folder).
func unpackGeoIP(archive *os.File, out io.Writer, edition string) (int64, error) {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return 0, err
	}
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return 0, errors.New("下载的文件不是有效的压缩包")
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return 0, fmt.Errorf("压缩包里没有 %s.mmdb", edition)
		}
		if err != nil {
			return 0, errors.New("下载的文件不是有效的压缩包")
		}
		if h.Typeflag != tar.TypeReg || path.Base(h.Name) != edition+".mmdb" {
			continue
		}
		n, err := io.Copy(out, io.LimitReader(tr, geoUnpackedMax+1))
		if err != nil {
			return 0, errors.New("解压失败，请重试")
		}
		if n > geoUnpackedMax {
			return 0, errors.New("解压后的数据库过大")
		}
		return n, nil
	}
}

// verifyGeoIP opens a downloaded database and checks that it is the edition asked for and is sound throughout,
// returning when it was built.
func verifyGeoIP(file, edition string) (int64, error) {
	reader, err := maxminddb.Open(file)
	if err != nil {
		return 0, errors.New("下载的 IP 数据库无法打开")
	}
	defer reader.Close()
	if reader.Metadata.DatabaseType != edition {
		return 0, fmt.Errorf("下载的是 %s，不是 %s", reader.Metadata.DatabaseType, edition)
	}
	if err := reader.Verify(); err != nil {
		log.Printf("GeoIP download not verified: %v", err)
		return 0, errors.New("下载的 IP 数据库校验失败")
	}
	return int64(reader.Metadata.BuildEpoch), nil
}

// clearGeoDir deletes everything in the GeoIP directory except keep (empty: delete everything), which takes away
// any earlier version and any download that did not finish.
func (a *App) clearGeoDir(keep string) error {
	entries, err := os.ReadDir(a.geoDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, entry := range entries {
		name := filepath.Join(a.geoDir(), entry.Name())
		if name == keep || entry.IsDir() {
			continue
		}
		if err := os.Remove(name); err != nil && first == nil {
			first = err
		}
	}
	return first
}

type geoView struct {
	Managed  bool     `json:"managed"`  // false: -geoip-db names the database and this page only reports it
	FlagPath string   `json:"flagPath"` // the -geoip-db file
	Loaded   bool     `json:"loaded"`   // a database is in use
	Source   string   `json:"source"`   // plost, online or off
	Edition  string   `json:"edition"`  // GeoLite2-City
	Updating bool     `json:"updating"` // a download is running
	State    geoState `json:"state"`
	// The ip2region release cnip.io is using; missing while it cannot be fetched.
	CNVersion *cnipRelease `json:"cnVersion,omitempty"`
	// How much the mainland China lookups at cnip.io have been used.
	CNStats cnipStatsView `json:"cnStats"`
	// With -geoip-db: when the file in use was built and when it last changed on disk.
	FileBuiltAt   int64 `json:"fileBuiltAt,omitempty"`
	FileChangedAt int64 `json:"fileChangedAt,omitempty"`
}

func (a *App) geoViewOf(ctx context.Context) geoView {
	source, edition, state := a.geoSettings(ctx)
	view := geoView{Managed: a.geoManaged(), FlagPath: a.cfg.GeoIPPath, Loaded: a.geo.ready(), Source: source, Edition: edition,
		Updating: a.geoUpdating.Load(), State: state,
	}
	if !view.Managed && a.geo != nil {
		if builtAt, changedAt, ok := a.geo.FileMetadata(); ok {
			view.FileBuiltAt, view.FileChangedAt = builtAt, changedAt
		}
	}
	return view
}

func (a *App) geoipGet(w http.ResponseWriter, r *http.Request) error {
	a.mu.RLock()
	view := a.geoViewOf(r.Context())
	a.mu.RUnlock()
	if view.Managed && view.Source == "plost" {
		key := a.geoMirrorBase() + "\x00" + view.Edition
		if latest, ok := a.geoRelease.get(r.Context(), key, func(ctx context.Context) (geoRelease, error) {
			return a.geoLatest(ctx, view.Source, view.Edition)
		}); ok {
			view.State.Latest = latest.Version
			view.State.LatestAt = latest.PublishedAt
			if view.State.Version == "" && view.State.SHA256 != "" && view.State.SHA256 == latest.SHA256 {
				view.State.Version = latest.Version
			}
		}
	}
	view.CNVersion = a.cnipVersion.Get(r.Context())
	view.CNStats = a.cnipStats.view()
	return jsonResponse(w, view)
}

// geoipPut saves the source or the edition, then brings the database in line in the background.
func (a *App) geoipPut(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Source  *string `json:"source"`
		Edition *string `json:"edition"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if !a.geoManaged() {
		return failure(400, "IP 数据库由启动参数 -geoip-db 指定，请在服务器上更新该文件")
	}
	source, edition, _ := a.geoSettings(r.Context())
	if in.Source != nil {
		if !geoSources[*in.Source] {
			return failure(400, "未知的 IP 数据来源")
		}
		source = *in.Source
	}
	if in.Edition != nil {
		if !geoEditions[*in.Edition] {
			return failure(400, "未知的 IP 数据库类型")
		}
		edition = *in.Edition
	}
	for k, v := range map[string]string{"geoip_source": source, "geoip_edition": edition} {
		if err := a.setSetting(r.Context(), k, v); err != nil {
			return err
		}
	}
	a.geoOnline.Store(source == "online")
	if source != "online" {
		a.online.clear()
	}
	a.startGeoUpdate()
	view := a.geoViewOf(r.Context())
	view.Updating = true
	return jsonResponse(w, view)
}

// geoipUpdate looks for a new version now and waits for the download.
func (a *App) geoipUpdate(w http.ResponseWriter, r *http.Request) error {
	if !a.geoManaged() {
		return failure(400, "IP 数据库由启动参数 -geoip-db 指定，请在服务器上更新该文件")
	}
	if _, err := a.updateGeoIP(r.Context()); err != nil {
		return err
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return jsonResponse(w, a.geoViewOf(r.Context()))
}

// startGeoUpdate runs an update as a background job, which Close waits for. It is marked as running before this
// returns, so the page sees it at once; settings saved while one runs are applied by another run right after.
func (a *App) startGeoUpdate() {
	a.jobsMu.Lock()
	defer a.jobsMu.Unlock()
	if a.closing {
		return
	}
	if !a.geoUpdating.CompareAndSwap(false, true) {
		a.geoAgain.Store(true)
		return
	}
	a.workers.Add(1)
	go func() {
		defer a.workers.Done()
		for {
			a.geoAgain.Store(false)
			_, _ = a.runGeoUpdate(a.jobCtx)
			if a.geoAgain.Load() && a.jobCtx.Err() == nil {
				continue
			}
			a.geoUpdating.Store(false)
			// A save that came in between the check and the release starts no run of its own; pick it up here.
			if !a.geoAgain.Load() || !a.geoUpdating.CompareAndSwap(false, true) {
				return
			}
		}
	}()
}
