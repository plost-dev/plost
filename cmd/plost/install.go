package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"

	"github.com/plost-dev/plost/internal/plost"
)

// Only an explicitly started, local installation may choose storage.
// No browser input controls the data directory, environment file or native library.
type localInstaller struct {
	host   string
	cfg    plost.Config
	mu     sync.Mutex
	closed bool
	app    *plost.App
	next   http.Handler
}

func newLocalInstaller(addr string, cfg plost.Config) (*localInstaller, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !net.ParseIP(host).IsLoopback() || port == "" || port == "0" || cfg.Origin != "" || cfg.TrustProxy || len(cfg.TrustedProxies)+len(cfg.TrustedProxyNames) > 0 {
		return nil, errors.New("浏览器安装仅支持本机回环地址，请使用 -listen 127.0.0.1:3101，不启用代理")
	}
	if cfg.EnvFile == "" {
		return nil, errors.New("请用 -env-file 指定新安装的配置文件")
	}
	_, hasDriver := os.LookupEnv(driverKey)
	_, hasURL := os.LookupEnv(urlKey)
	if cfg.DatabaseEngine != "" || cfg.DatabaseURL != "" || hasDriver || hasURL {
		return nil, errors.New("已指定数据库，请去掉 -install 按原配置启动")
	}
	if _, err := os.Lstat(cfg.EnvFile); err == nil || !os.IsNotExist(err) {
		return nil, errors.New("浏览器安装需要新的配置文件，请使用原配置启动或改用 -configure")
	}
	if err := checkFreshData(cfg.DataDir); err != nil {
		return nil, err
	}
	return &localInstaller{host: addr, cfg: cfg}, nil
}

func checkFreshData(dir string) error {
	for _, name := range []string{"plost.odb", ".plost-opendb", "plost.db", ".plost-postgres"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return errors.New("数据目录已有数据库或不可用，请核对目录并去掉 -install 启动")
		}
	}
	return nil
}

func (s *localInstaller) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	next, closed := s.next, s.closed
	s.mu.Unlock()
	if closed {
		http.Error(w, "Stopped", 503)
		return
	}
	if next != nil {
		if r.URL.Path == "/api/install" {
			http.Error(w, "Already installed", 409)
			return
		}
		if r.URL.Path == "/install" {
			http.Redirect(w, r, "/setup", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() || r.Host != s.host || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" {
		http.Error(w, "Local installation only", 403)
		return
	}
	if r.Method == "GET" {
		if r.URL.Path == "/" || r.URL.Path == "/setup" {
			http.Redirect(w, r, "/install", http.StatusSeeOther)
			return
		}
		openDBReady := s.cfg.OpenDBLibrary != "" || plost.FindOpenDBLibrary() != ""
		plost.ServeInstallPage(w, r, dailyPVThreshold, openDBReady)
		return
	}
	if r.Method != "POST" || r.URL.Path != "/api/install" {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("Origin") != "http://"+s.host || r.Header.Get("X-Plost-Request") != "1" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Invalid origin", 403)
		return
	}
	var in struct {
		Driver string
		URL    string
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&in) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid request", 400)
		return
	}
	cfg := s.cfg
	cfg.DatabaseEngine = in.Driver
	cfg.DatabaseURL = in.URL
	settings := driverKey + "=" + in.Driver + "\n"
	switch in.Driver {
	case "opendb", "sqlite":
		if in.URL != "" {
			http.Error(w, "Invalid request", 400)
			return
		}
	case "postgres":
		if !validBrowserPostgresURL(in.URL) {
			http.Error(w, "Invalid URL", 400)
			return
		}
		settings += urlKey + "=\"" + in.URL + "\"\n"
	default:
		http.Error(w, "Invalid database", 400)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.next != nil || checkFreshData(cfg.DataDir) != nil {
		http.Error(w, "Already installed", 409)
		return
	}
	cfg.FreshInstall = true
	// Never read another process's settings if the path was occupied after startup.
	cfg.EnvFile = ""
	err = plost.DatabaseEnv(&cfg)
	cfg.EnvFile = s.cfg.EnvFile
	if err != nil {
		http.Error(w, "Invalid configuration", 400)
		return
	}
	if in.Driver == "opendb" && cfg.OpenDBLibrary == "" {
		http.Error(w, "OpenDB library missing", 422)
		return
	}
	// Reserve a new file exclusively. Do not expose a working service until
	// both database initialization and the private configuration have succeeded.
	f, err := os.OpenFile(cfg.EnvFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		http.Error(w, "Cannot create configuration", 409)
		return
	}
	defer func() {
		if s.next == nil {
			if mine, e := f.Stat(); e == nil {
				if path, e := os.Lstat(cfg.EnvFile); e == nil && os.SameFile(mine, path) {
					_ = os.Remove(cfg.EnvFile)
				}
			}
		}
		_ = f.Close()
	}()
	if _, err = f.WriteString(settings); err != nil || f.Sync() != nil {
		http.Error(w, "Cannot save configuration", 500)
		return
	}
	app, err := plost.Open(cfg)
	if err != nil {
		http.Error(w, "Cannot initialize database", 422)
		return
	}
	s.app, s.next = app, app.Handler()
	w.WriteHeader(http.StatusNoContent)
}

// Limit browser-supplied options to TLS mode. Paths to local files and
// advanced connection parameters belong in the terminal configuration.
func validBrowserPostgresURL(raw string) bool {
	if !validPostgresURL(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User.Username() == "" {
		return false
	}
	params, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k, v := range params {
		if k != "sslmode" || len(v) != 1 {
			return false
		}
	}
	return true
}

func (s *localInstaller) stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	if s.app != nil {
		s.app.BeginShutdown()
	}
}

func (s *localInstaller) close() {
	s.stop()
	if s.app != nil {
		_ = s.app.Close()
	}
}
