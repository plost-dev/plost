package plost

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

type Config struct {
	FreshInstall      bool // Require an unused target when opening from the browser wizard.
	DatabaseEngine    string
	OpenDBLibrary     string
	MigrationProgress func(string, int64)
	DatabaseURL       string
	DataDir           string
	Origin            string
	// TrustProxy trusts a reverse proxy on this machine (the loopback address), as -trust-proxy always has.
	TrustProxy bool
	// TrustedProxies are further proxies and CDNs whose forwarding headers count (-trusted-proxies), and
	// TrustedProxyNames the entries as they were written, for the settings page.
	TrustedProxies    []netip.Prefix
	TrustedProxyNames []string
	// ClientIPHeader optionally names the header a trusted proxy sets to the visitor's address alone, such as
	// CF-Connecting-IP; without it the X-Forwarded-For chain is read.
	ClientIPHeader string
	// GeoIPPath is an optional MaxMind-format database (GeoLite2 City or Country) used to tell the visitor's
	// country when no Cloudflare header does. Without it Plost downloads and updates one itself (geoip_update.go).
	GeoIPPath string
	Version   string
	// OutboundAllow lists networks that site checks and cloud backups may connect to although they are
	// normally refused (private, loopback, reserved). It exists for setups such as a local proxy that
	// answers every name with a fake address, and is only ever set by whoever starts the program.
	OutboundAllow []netip.Prefix
	// Keys come only from the environment (the service's env file), never the database, so a database
	// restore or a new data directory cannot lose them: the visitor map's MapboxToken (PLOST_MAPBOX_TOKEN)
	// and GoogleMapsKey (PLOST_GOOGLE_MAPS_KEY), and the cloud backup's BackupAccessKey
	// (PLOST_BACKUP_ACCESS_KEY), BackupSecretKey (PLOST_BACKUP_SECRET_KEY) and BackupPassword
	// (PLOST_BACKUP_PASSWORD).
	MapboxToken, GoogleMapsKey                       string
	BackupAccessKey, BackupSecretKey, BackupPassword string
	// EnvFile is the env file the service starts with (-env-file); when set, the settings page may save the
	// map keys into it.
	EnvFile            string
	NotificationConfig string
	SEOConfig          string
}

type App struct {
	history            historyStore
	pluginMu           sync.Mutex
	plugins            atomic.Pointer[pluginConfig]
	cfg                Config
	db                 *sql.DB
	rdb                *sql.DB     // Read-only pool for reports, see reader.go.
	reports            reportCache // Long-range reports, see report_cache.go.
	summaries          summaryCache
	sqliteCalendarSlot chan struct{}
	monthIndex         monthIndex
	minuteRankings     minuteRankingsCache
	mu                 sync.RWMutex // Quiesce all database access for an in-process restore.
	collectMu          sync.RWMutex // Restore also waits for collection's GeoIP lookups and in-memory updates.
	secret             []byte
	epoch              uint64
	queue              chan *ingest
	stop               chan struct{}
	workers            sync.WaitGroup
	limits             *limiter
	collectLimits      *collectLimiter
	ingestStats        ingestMetrics
	sites              *siteCache
	sessions           *sessionCache
	retentionMu        sync.Mutex
	retentionAt        atomic.Int64
	retentionDeleted   atomic.Int64
	retentionFailures  atomic.Int64
	retentionSuccess   atomic.Int64
	optimizeAt         atomic.Int64
	startedAt          time.Time
	closed             sync.Once
	lockFile           *os.File
	geo                *geoIP
	recent             *recentEvents

	googleMaps atomic.Bool  // Google Maps is the visitor map; the page policy then allows its hosts.
	keysMu     sync.RWMutex // Guards the map keys in cfg, which the settings page may replace.
	live       *livePlaces  // Where the visitors online now are, in memory only.
	changes    *changeHub   // Tells the open admin pages when new visits were stored.

	trendMu sync.Mutex // Guards trends, the 30-day site card trends, which the site list asks for on every refresh.
	trends  map[int64]cachedTrend

	backupFilesMu  sync.Mutex
	backupFiles    map[string]backupTicket
	restoreRunning atomic.Bool
	umamiMu        sync.Mutex // Guards umamiJob, the one Umami import or removal (umami_online.go).
	umamiJob       *umamiJob
	openUmami      func(context.Context, string) (umamiConnection, error) // Test seam for the Umami connection.
	backupRunning  atomic.Bool
	jobsMu         sync.Mutex // Orders job starts against Close.
	closing        bool
	jobCtx         context.Context
	cancelJobs     context.CancelFunc
	ceremonyMu     sync.Mutex // Guards pending passkey registrations and sign-ins.
	ceremonies     map[string]ceremony

	// Test seams: tests point cloud requests at a local fake and allow its loopback address.
	newCloud          func(cloudSettings) *s3Client
	allowPrivateCloud bool

	notificationMu    sync.Mutex
	notificationSend  func(context.Context, notificationSettings, string, string, string) error
	notificationHTTP  *http.Client
	geoAuditMu        sync.Mutex
	aiBotsMu          sync.Mutex
	aiBotsFlushMu     sync.Mutex
	aiBotsCache       map[int64]aiBotState
	aiBotsDirty       map[int64]bool
	vitalsMu          sync.Mutex
	vitalsFlushMu     sync.Mutex
	vitalsCache       map[int64][]vitalSample
	vitalsDirty       map[int64]bool
	seoMu             sync.Mutex
	geoAuditHTTP      *http.Client
	aiSummaryHTTP     *http.Client
	seoHTTP           *http.Client
	seoGoogleTokenURL string
	seoGoogleAPIURL   string
	seoBingAPIURL     string
	seoYandexAPIURL   string
	seoIndexNowURL    string
	seoBaiduPushURL   string
	siteProbe         siteChecker // Network probes behind the site check; tests replace them.
	outboundAllow     []netip.Prefix

	geoUpdating   atomic.Bool    // A GeoLite2 download is running (geoip_update.go).
	geoAgain      atomic.Bool    // Settings changed while it ran; run once more.
	geoOnline     atomic.Bool    // Addresses are looked up at geo-api.plost.io instead (geoip_online.go).
	geoRelease    geoLatestCache // Cached newest release from the Plost mirror, refreshed on GET /api/geoip.
	online        *onlineGeo
	cnip          *onlineGeo
	cnipVersion   *cnipVersion // the ip2region release cnip.io is using, shown on the IP database page
	cnipStats     *cnipStats   // how much the cnip.io lookups have been used, shown on the same page
	geoHTTP       *http.Client // Test seams: a local fake for the download servers.
	geoMirrorURL  string
	favicons      *faviconCache
	draftsMu      sync.Mutex
	siteDrafts    map[string]*siteDraft
	annotationsMu sync.Mutex
	goalsMu       sync.Mutex
	auditMu       sync.Mutex
}

func Open(cfg Config) (*App, error) {
	allow := make([]netip.Prefix, 0, len(cfg.OutboundAllow))
	for _, network := range cfg.OutboundAllow {
		widest := 16 // IPv6
		if network.Addr().Is4() || network.Addr().Is4In6() {
			widest = 8
		}
		if !network.IsValid() || network.Bits() < widest {
			return nil, errors.New("allow-outbound networks must be valid and no wider than /8 (IPv4) or /16 (IPv6)")
		}
		allow = append(allow, network.Masked())
	}
	cfg.OutboundAllow = allow
	if cfg.Origin != "" {
		u, err := url.Parse(cfg.Origin)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
			return nil, errors.New("origin must be an HTTP(S) origin without a path")
		}
		cfg.Origin = strings.TrimSuffix(cfg.Origin, "/")
	}
	var geo *geoIP
	if cfg.GeoIPPath != "" {
		var err error
		if geo, err = openGeoIP(cfg.GeoIPPath); err != nil {
			return nil, fmt.Errorf("geoip-db %s: %w", cfg.GeoIPPath, err)
		}
	}
	dir, err := filepath.Abs(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	cfg.DataDir = dir
	if cfg.GeoIPPath == "" {
		geo = newManagedGeoIP(filepath.Join(dir, "geoip", "GeoLite2.mmdb"))
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	lock, err := lockDirectory(dir)
	if err != nil {
		return nil, err
	}
	opened := false
	defer func() {
		if !opened {
			unlockDirectory(lock)
		}
	}()
	if cfg.FreshInstall && installedEngine(dir) != "" {
		return nil, errors.New("installation requires a fresh data directory")
	}
	cleanupBackupTemporaryFiles(dir)
	engine, err := databaseEngine(cfg.DatabaseEngine, cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	cfg.DatabaseEngine = engine
	savedHistory := readHistoryImage(cfg)
	db, rdb, err := openStorage(cfg)
	if err != nil {
		return nil, err
	}
	var secret string
	if err = db.QueryRow("SELECT value FROM settings WHERE key='visitor_secret'").Scan(&secret); err != nil {
		db.Close()
		rdb.Close()
		return nil, err
	}
	key, err := hex.DecodeString(secret)
	if err != nil || len(key) != 32 {
		db.Close()
		rdb.Close()
		return nil, errors.New("invalid visitor secret")
	}
	a := &App{cfg: cfg, db: db, rdb: rdb, secret: key, queue: make(chan *ingest, 1024), stop: make(chan struct{}), limits: newLimiter(), collectLimits: newCollectLimiter(), sites: newSiteCache(), sessions: newSessionCache(), startedAt: time.Now(), lockFile: lock, geo: geo, recent: newRecentEvents(), live: newLivePlaces(), changes: newChangeHub()}
	a.restoreHistory(savedHistory)
	// A full-history calendar already uses two streaming readers. Keep
	// other reader connections available to interactive requests on the
	// smallest memory tier, matching readerPragmas.
	if a.isSQLite() && debug.SetMemoryLimit(-1) < 128<<20 {
		a.sqliteCalendarSlot = make(chan struct{}, 1)
	}
	a.jobCtx, a.cancelJobs = context.WithCancel(context.Background())
	a.outboundAllow = cfg.OutboundAllow
	a.siteProbe = newSiteChecker(cfg.OutboundAllow)
	a.favicons = newFaviconCache(cfg.DataDir, newSiteHTTPClient(cfg.OutboundAllow), a.startJob)
	a.favicons.saved = a.faviconSaved
	a.online = newOnlineGeo(geoOnlineBase, newOnlineClient(cfg.OutboundAllow))
	a.cnip = newOnlineGeo(cnipBase, a.online.client)
	a.cnipVersion = newCNIPVersion(cnipVersionURL, a.online.client)
	a.cnipStats = a.loadCNIPStats()
	a.cnip.stats = a.cnipStats
	a.geoOnline.Store(cfg.GeoIPPath == "" && a.setting(context.Background(), "geoip_source", "plost") == "online")
	// Google Maps counts as on only with a key, so the page policy never allows its hosts for nothing.
	a.googleMaps.Store(cfg.GoogleMapsKey != "" && a.setting(context.Background(), "google_maps_enabled", "false") == "true")
	a.loadPlugins(context.Background())
	a.workers.Add(8)
	go a.warmActiveSummaries()
	go a.cnipStatsLoop()
	go a.telemetryFlushLoop()
	go a.ingestLoop()
	go a.scheduleLoop()
	go a.siteCheckLoop()
	go a.notificationLoop()
	go a.geoipLoop()
	opened = true
	return a, nil
}

func sqliteURL(path string, extra ...string) string {
	u := &url.URL{Scheme: "file", Path: path}
	q := u.Query()
	for _, p := range append([]string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(ON)", "temp_store(MEMORY)", "trusted_schema(OFF)"}, extra...) {
		q.Add("_pragma", p)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func openDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", sqliteURL(path, "cache_size(-4096)"))
	if err != nil {
		return nil, err
	}
	// A single connection serializes writes and bounds cache memory. Queries have deadlines.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

const schema = `
CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY,value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users(
 id INTEGER PRIMARY KEY CHECK(id=1),email TEXT NOT NULL UNIQUE,name TEXT NOT NULL,
 password_hash TEXT NOT NULL,locale TEXT NOT NULL DEFAULT 'zh-CN',theme TEXT NOT NULL DEFAULT 'system',
 totp_secret TEXT NOT NULL DEFAULT '',totp_pending TEXT NOT NULL DEFAULT '',totp_last INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS sessions(
 token_hash TEXT PRIMARY KEY,user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 host TEXT NOT NULL,expires INTEGER NOT NULL,pending INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS recovery_codes(hash TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS sites(
 id INTEGER PRIMARY KEY AUTOINCREMENT,domain TEXT NOT NULL UNIQUE,name TEXT NOT NULL,
 timezone TEXT NOT NULL DEFAULT 'Etc/UTC',public INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS shared_links(
 id INTEGER PRIMARY KEY AUTOINCREMENT,site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
 name TEXT NOT NULL,token_hash TEXT NOT NULL UNIQUE,created_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS api_keys(
 id INTEGER PRIMARY KEY AUTOINCREMENT,site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
 name TEXT NOT NULL,token_hash TEXT NOT NULL UNIQUE,hint TEXT NOT NULL,created_at INTEGER NOT NULL,
 last_used_at INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS events_v2(
 id INTEGER PRIMARY KEY AUTOINCREMENT,site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
 timestamp INTEGER NOT NULL,name TEXT NOT NULL,hostname TEXT NOT NULL,pathname TEXT NOT NULL,
 referrer_source TEXT NOT NULL DEFAULT '',referrer TEXT NOT NULL DEFAULT '',
 user_id TEXT NOT NULL,session_id TEXT NOT NULL,
 country_code TEXT NOT NULL DEFAULT '',browser TEXT NOT NULL DEFAULT '',os TEXT NOT NULL DEFAULT '',
 device TEXT NOT NULL DEFAULT '',language TEXT NOT NULL DEFAULT '',screen TEXT NOT NULL DEFAULT '',title TEXT NOT NULL DEFAULT '',
 utm_source TEXT NOT NULL DEFAULT '',utm_medium TEXT NOT NULL DEFAULT '',utm_campaign TEXT NOT NULL DEFAULT '',
 props TEXT NOT NULL DEFAULT '{}');
CREATE INDEX IF NOT EXISTS events_site_time ON events_v2(site_id,timestamp);
CREATE INDEX IF NOT EXISTS events_visitor_time ON events_v2(site_id,user_id,timestamp DESC);
CREATE INDEX IF NOT EXISTS events_session ON events_v2(site_id,session_id,timestamp);
CREATE TABLE IF NOT EXISTS backup_settings(
 id INTEGER PRIMARY KEY CHECK(id=1),provider TEXT NOT NULL DEFAULT 'r2',endpoint TEXT NOT NULL DEFAULT '',
 region TEXT NOT NULL DEFAULT 'auto',bucket TEXT NOT NULL DEFAULT '',prefix TEXT NOT NULL DEFAULT '',
 access_key TEXT NOT NULL DEFAULT '',secret_key TEXT NOT NULL DEFAULT '',backup_password TEXT NOT NULL DEFAULT '',
 cloud_enabled INTEGER NOT NULL DEFAULT 0,schedule TEXT NOT NULL DEFAULT 'off',
 hour INTEGER NOT NULL DEFAULT 3,minute INTEGER NOT NULL DEFAULT 0,weekday INTEGER NOT NULL DEFAULT 0,keep INTEGER NOT NULL DEFAULT 7,
 last_run_at INTEGER NOT NULL DEFAULT 0,last_attempt_at INTEGER NOT NULL DEFAULT 0,
 last_status TEXT NOT NULL DEFAULT '',last_error TEXT NOT NULL DEFAULT '',last_backup TEXT NOT NULL DEFAULT '');
INSERT INTO backup_settings(id) VALUES(1) ON CONFLICT(id) DO NOTHING;
CREATE TABLE IF NOT EXISTS site_check_settings(
 site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,enabled INTEGER NOT NULL DEFAULT 0,
 path TEXT NOT NULL DEFAULT '/',version INTEGER NOT NULL DEFAULT 1,next_check_at INTEGER NOT NULL DEFAULT 0,
 last_started_at INTEGER NOT NULL DEFAULT 0,expiry TEXT NOT NULL DEFAULT '',expiry_host TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS notification_delivery(
 key TEXT PRIMARY KEY, sent TEXT NOT NULL DEFAULT '', attempt INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS site_check_results(
 id INTEGER PRIMARY KEY AUTOINCREMENT,site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
 target_url TEXT NOT NULL,checked_at INTEGER NOT NULL,ok INTEGER NOT NULL,status INTEGER NOT NULL DEFAULT 0,
 duration_ms INTEGER NOT NULL DEFAULT -1,error TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS site_check_results_site_time ON site_check_results(site_id,checked_at DESC);
CREATE TABLE IF NOT EXISTS site_icons(
 site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,type TEXT NOT NULL,data BLOB NOT NULL,
 updated_at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS passkeys(
 id INTEGER PRIMARY KEY AUTOINCREMENT,user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 credential_id TEXT NOT NULL UNIQUE,name TEXT NOT NULL,credential TEXT NOT NULL,
 created_at INTEGER NOT NULL,last_used_at INTEGER NOT NULL DEFAULT 0);
`

var additionalColumns = []struct{ table, name, kind string }{{"api_keys", "scope", "TEXT NOT NULL DEFAULT 'all'"}, {"site_check_results", "check_version", "INTEGER NOT NULL DEFAULT 0"}, {"site_check_settings", "content", "TEXT NOT NULL DEFAULT ''"}, {"users", "avatar", "TEXT NOT NULL DEFAULT ''"}, {"users", "login_effect", "TEXT NOT NULL DEFAULT ''"}, {"shared_links", "slug", "TEXT NOT NULL DEFAULT ''"}, {"shared_links", "enabled", "INTEGER NOT NULL DEFAULT 1"}, {"events_v2", "source_id", "TEXT NOT NULL DEFAULT ''"}, {"events_v2", "session_visitor_id", "TEXT NOT NULL DEFAULT ''"}, {"events_v2", "via", "TEXT NOT NULL DEFAULT ''"}, {"events_v2", "region", "TEXT NOT NULL DEFAULT ''"}, {"events_v2", "city", "TEXT NOT NULL DEFAULT ''"}, {"events_v2", "city_zh", "TEXT NOT NULL DEFAULT ''"}}

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > 1 {
		return errors.New("database was created by a newer Plost version")
	}
	if _, err := db.Exec(schema + "PRAGMA user_version=1;"); err != nil {
		return err
	}
	for _, column := range additionalColumns {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM pragma_table_info(?) WHERE name=?", column.table, column.name).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec("ALTER TABLE " + column.table + " ADD COLUMN " + column.name + " " + column.kind); err != nil {
				return err
			}
		}
	}
	// Finding the visit an address hash is still in; only events that have a hash need an entry.
	if _, err := db.Exec("CREATE INDEX IF NOT EXISTS events_hash_time ON events_v2(site_id,session_visitor_id,timestamp DESC) WHERE session_visitor_id<>''"); err != nil {
		return err
	}
	if err := ensureSQLiteCountryIndex(db); err != nil {
		return err
	}
	// Imported history carries the id of its source row, which makes a repeated import a no-op and lets it be rolled back.
	if _, err := db.Exec("CREATE UNIQUE INDEX IF NOT EXISTS events_source ON events_v2(site_id,source_id) WHERE source_id<>''"); err != nil {
		return err
	}
	_, err := db.Exec("INSERT INTO settings(key,value) VALUES('visitor_secret',?) ON CONFLICT(key) DO NOTHING", randomHex(32))
	return err
}

// BeginShutdown stops new background work, cancels running jobs, and closes change streams so HTTP shutdown does not stall on SSE.
func (a *App) BeginShutdown() {
	a.jobsMu.Lock()
	a.closing = true
	a.jobsMu.Unlock()
	a.cancelJobs()
	a.changes.close()
}

func (a *App) optimizeSQLite(ctx context.Context) {
	if !a.isSQLite() || a.db == nil {
		return
	}
	_, _ = a.db.ExecContext(ctx, "PRAGMA optimize")
}

func (a *App) Close() error {
	var err error
	a.closed.Do(func() {
		a.BeginShutdown()
		close(a.stop)
		a.workers.Wait()
		a.mu.Lock()
		defer a.mu.Unlock()
		a.clearBackupTickets()
		optCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		a.optimizeSQLite(optCtx)
		cancel()
		err = a.db.Close()
		if a.rdb != nil {
			if e := a.rdb.Close(); err == nil {
				err = e
			}
		}
		if err == nil {
			a.saveHistory()
		}
		unlockDirectory(a.lockFile)
	})
	return err
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("secure random source unavailable")
	}
	return hex.EncodeToString(b)
}

type Site struct {
	ID        int64  `json:"id"`
	Domain    string `json:"domain"`
	Name      string `json:"name"`
	Timezone  string `json:"timezone"`
	Public    bool   `json:"public"`
	CreatedAt int64  `json:"createdAt"`
}

func readSite(ctx context.Context, db queryer, domain string) (Site, error) {
	var s Site
	err := db.QueryRowContext(ctx, "SELECT id,domain,name,timezone,public,created_at FROM sites WHERE domain=?", domain).Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt)
	return s, err
}

func normalizeDomain(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	// A pasted address is fine: the scheme, www., port, path, query and fragment are dropped, leaving the host.
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return "", errors.New("网站域名无效")
	}
	host := strings.TrimSuffix(strings.TrimPrefix(u.Hostname(), "www."), ".")
	if len(host) > 253 || !strings.Contains(host, ".") || strings.ContainsAny(host, " /\\@:%[]") {
		return "", errors.New("网站域名无效")
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", errors.New("网站域名无效")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return "", errors.New("国际域名请使用 Punycode")
			}
		}
	}
	return host, nil
}

const telemetryFlushInterval = 5 * time.Minute

func (a *App) telemetryFlushLoop() {
	defer a.workers.Done()
	ticker := time.NewTicker(telemetryFlushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-a.stop:
			a.mu.RLock()
			a.flushVitals(context.Background())
			a.flushAIBots(context.Background())
			a.mu.RUnlock()
			return
		case <-ticker.C:
			a.mu.RLock()
			a.flushVitals(a.jobCtx)
			a.flushAIBots(a.jobCtx)
			a.mu.RUnlock()
		}
	}
}

func unixNow() int64 { return time.Now().Unix() }
