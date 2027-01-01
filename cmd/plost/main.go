package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/plost-dev/plost/internal/plost"
)

var version = "0.1.0-dev"

func main() {
	addr := flag.String("listen", "127.0.0.1:3101", "HTTP listening address")
	data := flag.String("data", "./data", "Private data directory")
	origin := flag.String("origin", "", "Public origin, e.g. https://stats.example.com")
	proxy := flag.Bool("trust-proxy", false, "Trust a reverse proxy on this machine (same as -trusted-proxies loopback)")
	trusted := flag.String("trusted-proxies", "", "Comma-separated proxies and CDNs whose forwarding headers count: loopback, private (Docker, LAN), cloudflare, networks such as 203.0.113.0/24, or @file with one per line")
	ipHeader := flag.String("client-ip-header", "", "Header a trusted proxy sets to the visitor's address alone, e.g. CF-Connecting-IP or Ali-CDN-Real-IP; by default X-Forwarded-For is read")
	geoip := flag.String("geoip-db", "", "MaxMind-format database (GeoLite2 City or Country) you keep up to date yourself; without it Plost downloads and updates one (Settings → IP database)")
	install := flag.Bool("install", false, "Choose a database in a local browser before creating the administrator (new -env-file required)")
	configure := flag.Bool("configure", false, "Choose storage for a new installation and save to -env-file")
	resetPassword := flag.Bool("reset-password", false, "Reset the administrator password offline and invalidate all sessions")
	disable2FA := flag.Bool("disable-2fa", false, "Disable administrator two-factor authentication offline and invalidate all sessions")
	database := flag.String("database", "", "Storage engine: opendb, sqlite or postgres. Left out, an existing data directory keeps its engine and a new one uses opendb")
	nativeLibrary := flag.String("opendb-library", "", "Native OpenDB shared-library path (or PLOST_OPENDB_LIBRARY); by default the library beside this program is used")
	showVersion := flag.Bool("version", false, "Print version")
	memory := flag.Int("memory", 64, "Go runtime soft memory limit in MiB (not a total process limit)")
	envFile := flag.String("env-file", os.Getenv("PLOST_ENV_FILE"), "The service's env file (systemd EnvironmentFile); the settings page saves the map keys into it. Defaults to $PLOST_ENV_FILE")
	allowOutbound := flag.String("allow-outbound", "", "Comma-separated networks that site checks and cloud backups may connect to although they are normally refused, e.g. 198.18.0.0/15 for a local proxy's fake-IP mode")
	flag.Parse()
	if *showVersion {
		fmt.Println("Plost", version)
		return
	}
	modes := 0
	for _, on := range []bool{*install, *configure, *resetPassword, *disable2FA} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		log.Fatal("Use only one of -install, -configure, -reset-password or -disable-2fa")
	}
	if *configure {
		if err := runConfigure(*envFile, *data); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *resetPassword || *disable2FA {
		cfg := plost.Config{OpenDBLibrary: *nativeLibrary, DatabaseEngine: *database, DataDir: *data, EnvFile: *envFile}
		var err error
		if *resetPassword {
			err = runResetPassword(cfg)
		} else {
			err = runDisable2FA(cfg)
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	if *memory > 0 {
		debug.SetMemoryLimit(int64(*memory) << 20)
	}
	var allow []netip.Prefix
	for _, field := range strings.Split(*allowOutbound, ",") {
		if field = strings.TrimSpace(field); field == "" {
			continue
		}
		network, err := netip.ParsePrefix(field)
		if err != nil {
			log.Fatalf("-allow-outbound: %q is not a network such as 198.18.0.0/15", field)
		}
		allow = append(allow, network)
	}
	trustedNets, trustedNames, err := plost.ParseTrustedProxies(*trusted)
	if err != nil {
		log.Fatal("-trusted-proxies: ", err)
	}
	header, err := plost.CanonicalClientIPHeader(*ipHeader)
	if err != nil {
		log.Fatal("-", err)
	}
	if header != "" && !*proxy && len(trustedNets) == 0 {
		log.Fatal("-client-ip-header only applies behind a trusted proxy; add -trusted-proxies")
	}
	cfg := plost.Config{OpenDBLibrary: *nativeLibrary, DatabaseEngine: *database, DataDir: *data, Origin: *origin, TrustProxy: *proxy, TrustedProxies: trustedNets, TrustedProxyNames: trustedNames, ClientIPHeader: header, GeoIPPath: *geoip, Version: version, OutboundAllow: allow, EnvFile: *envFile}
	if err := plost.EnvKeys(&cfg); err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: *addr, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	if *install {
		installer, err := newLocalInstaller(*addr, cfg)
		if err != nil {
			log.Fatal(err)
		}
		defer installer.close()
		srv.Handler = installer
		srv.RegisterOnShutdown(installer.stop)
		log.Printf("Plost installation http://%s/install", *addr)
	} else {
		if err := plost.DatabaseEnv(&cfg); err != nil {
			log.Fatal(err)
		}
		app, err := plost.Open(cfg)
		if err != nil {
			log.Fatal("Cannot open Plost: ", err)
		}
		defer app.Close()
		srv.Handler = app.Handler()
		srv.RegisterOnShutdown(app.BeginShutdown)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	log.Printf("Plost %s listening on %s", version, *addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatal("HTTP server: ", err)
	}
}
