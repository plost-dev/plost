package plost

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Vite's file-route chunks start with underscores; Go's default embed glob omits them.
//
//go:embed all:web
var assets embed.FS

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string        { return e.message }
func failure(status int, s string) error { return &apiError{status, s} }
func jsonResponse(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	return json.NewEncoder(w).Encode(v)
}
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	limit := int64(64 << 10)
	if r.URL.Path == "/api/account" {
		limit = 256 << 10
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return failure(400, "请求格式无效或过大")
	}
	if d.Decode(new(any)) != io.EOF {
		return failure(400, "请求格式无效")
	}
	return nil
}

type endpoint func(http.ResponseWriter, *http.Request) error

const apiTimeout = 20 * time.Second

func (a *App) api(fn endpoint, auth bool) http.HandlerFunc {
	return a.apiWithTimeout(fn, auth, apiTimeout)
}

func (a *App) apiWithTimeout(fn endpoint, auth bool, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		if timeout > apiTimeout {
			// Historical report panels may run longer than the server's normal write deadline.
			deadline, _ := ctx.Deadline()
			_ = http.NewResponseController(w).SetWriteDeadline(deadline.Add(10 * time.Second))
		}
		r = r.WithContext(ctx)
		a.mu.RLock()
		defer a.mu.RUnlock()
		if auth {
			if _, err := a.user(r); err != nil {
				writeError(w, failure(401, "请先登录"))
				return
			}
		}
		if err := fn(w, r); err != nil {
			writeError(w, err)
		}
	}
}

// apiOpen is for slow operations (network calls, large transfers). It authenticates under the
// read lock but does not hold it while fn runs, so a waiting restore cannot stall every request.
// fn must lock a.mu itself around any database use.
func (a *App) apiOpen(fn endpoint, timeout time.Duration) http.HandlerFunc {
	return a.apiOpenAccess(fn, true, timeout)
}

func (a *App) apiOpenPublic(fn endpoint, timeout time.Duration) http.HandlerFunc {
	return a.apiOpenAccess(fn, false, timeout)
}

func (a *App) apiOpenAccess(fn endpoint, auth bool, timeout time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		r = r.WithContext(ctx)
		if auth {
			a.mu.RLock()
			_, err := a.user(r)
			a.mu.RUnlock()
			if err != nil {
				writeError(w, failure(401, "请先登录"))
				return
			}
		}
		if timeout > apiTimeout {
			// The server's default timeouts are too short for large transfers or slow uploads.
			ctl := http.NewResponseController(w)
			_ = ctl.SetReadDeadline(time.Now().Add(timeout + 10*time.Second))
			_ = ctl.SetWriteDeadline(time.Now().Add(timeout + 10*time.Second))
		}
		if err := fn(w, r); err != nil {
			writeError(w, err)
		}
	}
}

func writeError(w http.ResponseWriter, err error) {
	status, msg := 500, "暂时无法完成操作，请重试"
	var e *apiError
	var safe safeError
	if errors.As(err, &e) {
		status, msg = e.status, e.message
	} else if errors.As(err, &safe) {
		status, msg = 400, safe.Error()
	} else if errors.Is(err, context.DeadlineExceeded) {
		status, msg = 503, "查询超时，请缩短统计时间范围"
	} else if !errors.Is(err, context.Canceled) {
		log.Print("Plost request failed")
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if err := a.db.PingContext(r.Context()); err != nil {
			writeError(w, err)
			return
		}
		_ = jsonResponse(w, map[string]any{"ok": true, "version": a.cfg.Version})
	})
	mux.HandleFunc("GET /api/auth", a.api(a.authStatus, false))
	mux.HandleFunc("POST /api/setup", a.api(a.setup, false))
	mux.HandleFunc("POST /api/login", a.api(a.login, false))
	mux.HandleFunc("POST /api/login/totp", a.api(a.verifyTOTP, false))
	mux.HandleFunc("POST /api/login/passkey/begin", a.api(a.passkeyLoginBegin, false))
	mux.HandleFunc("POST /api/login/passkey/finish", a.api(a.passkeyLoginFinish, false))
	mux.HandleFunc("GET /api/passkeys", a.api(a.passkeyList, true))
	mux.HandleFunc("POST /api/passkeys/register/begin", a.api(a.passkeyRegisterBegin, true))
	mux.HandleFunc("POST /api/passkeys/register/finish", a.api(a.passkeyRegisterFinish, true))
	mux.HandleFunc("DELETE /api/passkeys/{id}", a.api(a.passkeyDelete, true))
	mux.HandleFunc("POST /api/logout", a.api(a.logout, false))
	mux.HandleFunc("GET /api/account", a.api(a.profile, true))
	mux.HandleFunc("PUT /api/account", a.api(a.profile, true))
	mux.HandleFunc("POST /api/account/totp", a.api(a.manageTOTP, true))
	mux.HandleFunc("GET /api/account/sessions", a.api(a.accountSessions, true))
	mux.HandleFunc("POST /api/account/sessions/revoke-others", a.api(a.revokeOtherSessions, true))
	mux.HandleFunc("GET /api/account/audit", a.api(a.accountAudit, true))
	mux.HandleFunc("GET /api/plugins", a.api(a.pluginSettings, true))
	mux.HandleFunc("PUT /api/plugins", a.api(a.pluginSettings, true))
	mux.HandleFunc("GET /api/preferences", a.api(a.preferences, false))
	mux.HandleFunc("PUT /api/mapbox", a.withPlugin("maps", a.api(a.mapboxSettings, true)))
	mux.HandleFunc("GET /api/notifications", a.withPlugin("notifications", a.api(a.notificationsGet, true)))
	mux.HandleFunc("PUT /api/notifications", a.withPlugin("notifications", a.api(a.notificationsPut, true)))
	mux.HandleFunc("POST /api/notifications/test", a.withPlugin("notifications", a.apiOpen(a.notificationsTest, 30*time.Second)))
	mux.HandleFunc("GET /api/ai-config", a.withPlugin("ai", a.api(a.aiConfigGet, true)))
	mux.HandleFunc("PUT /api/ai-config", a.withPlugin("ai", a.api(a.aiConfigPut, true)))
	mux.HandleFunc("POST /api/ai-config/test", a.withPlugin("ai", a.apiOpen(a.aiConfigTest, 30*time.Second)))
	mux.HandleFunc("GET /api/mapbox", a.withPlugin("maps", a.api(a.mapboxSettings, true)))
	mux.HandleFunc("GET /api/geoip", a.apiOpen(a.geoipGet, 15*time.Second))
	mux.HandleFunc("PUT /api/geoip", a.api(a.geoipPut, true))
	mux.HandleFunc("POST /api/geoip/update", a.apiOpen(a.geoipUpdate, geoDownloadTime))
	mux.HandleFunc("PUT /api/google-maps", a.withPlugin("maps", a.api(a.googleMapsSettings, true)))
	mux.HandleFunc("GET /api/google-maps", a.withPlugin("maps", a.api(a.googleMapsSettings, true)))
	mux.HandleFunc("PUT /api/map-style", a.withPlugin("maps", a.api(a.mapStyle, true)))
	mux.HandleFunc("PUT /api/google-map-style", a.withPlugin("maps", a.api(a.googleMapStyle, true)))
	mux.HandleFunc("GET /api/map-usage", a.withPlugin("maps", a.api(a.mapUsage, true)))
	mux.HandleFunc("PUT /api/map-usage", a.withPlugin("maps", a.api(a.mapUsage, true)))
	mux.HandleFunc("GET /api/overview/map", a.api(a.overviewMap, true))
	mux.HandleFunc("PUT /api/overview/map", a.api(a.overviewMapPut, true))
	mux.HandleFunc("PUT /api/sparkline", a.api(a.sparklineSettingsPut, true))
	mux.HandleFunc("PUT /api/site-order", a.api(a.saveSiteOrder, true))
	mux.HandleFunc("GET /api/sites", a.api(a.listSites, true))
	mux.HandleFunc("GET /api/overview/live", a.api(a.overviewLive, true))
	mux.HandleFunc("GET /api/changes", a.changeStream)
	mux.HandleFunc("GET /api/overview/charts", a.api(a.overviewCharts, true))
	mux.HandleFunc("POST /api/sites", a.api(a.createSite, true))
	mux.HandleFunc("POST /api/site-drafts", a.api(a.prepareSiteDraft, true))
	mux.HandleFunc("GET /api/site-drafts/{draft}", a.api(a.readSiteDraft, true))
	mux.HandleFunc("DELETE /api/site-drafts/{draft}", a.api(a.cancelSiteDraft, true))
	mux.HandleFunc("POST /api/site-drafts/{draft}/commit", a.api(a.commitSiteDraft, true))
	mux.HandleFunc("GET /api/sites/{domain}/settings", a.api(a.siteSettings, true))
	mux.HandleFunc("PUT /api/sites/{domain}/settings", a.api(a.updateSite, true))
	mux.HandleFunc("GET /api/sites/{domain}/traffic-rules", a.api(a.siteTrafficRulesGet, true))
	mux.HandleFunc("PUT /api/sites/{domain}/traffic-rules", a.api(a.siteTrafficRulesPut, true))
	mux.HandleFunc("POST /api/sites/{domain}/clear", a.apiOpen(a.clearSiteEvents, 2*time.Minute))
	mux.HandleFunc("DELETE /api/sites/{domain}", a.api(a.deleteSite, true))
	mux.HandleFunc("GET /api/system/status", a.api(a.systemStatusGet, true))
	mux.HandleFunc("GET /api/retention", a.api(a.retentionGet, true))
	mux.HandleFunc("PUT /api/retention", a.api(a.retentionPut, true))
	mux.HandleFunc("PUT /api/sites/{domain}/icon", a.api(a.putSiteIcon, true))
	mux.HandleFunc("DELETE /api/sites/{domain}/icon", a.api(a.deleteSiteIcon, true))
	mux.HandleFunc("POST /api/sites/{domain}/icon/refresh", a.apiOpen(a.refreshSiteIcon, 20*time.Second))
	mux.HandleFunc("GET /api/sites/{domain}/report", a.apiWithTimeout(a.siteReport, false, reportComputeMax))
	mux.HandleFunc("GET /api/sites/{domain}/summary", a.apiWithTimeout(a.siteSummary, false, reportComputeMax))
	mux.HandleFunc("GET /api/sites/{domain}/parts", a.apiWithTimeout(a.reportParts, false, reportComputeMax))
	mux.HandleFunc("GET /api/sites/{domain}/checks", a.api(a.siteCheckGet, true))
	mux.HandleFunc("PUT /api/sites/{domain}/checks", a.api(a.siteCheckPut, true))
	mux.HandleFunc("POST /api/sites/{domain}/checks/run", a.apiOpen(a.siteCheckRun, 30*time.Second))
	mux.HandleFunc("GET /api/sites/{domain}/activity", a.api(a.activity, true))
	mux.HandleFunc("GET /api/sites/{domain}/visitors", a.withPlugin("product", a.api(a.visitors, true)))
	mux.HandleFunc("GET /api/sites/{domain}/annotations", a.withPlugin("pulse", a.api(a.siteAnnotationsGet, false)))
	mux.HandleFunc("POST /api/sites/{domain}/annotations", a.withPlugin("pulse", a.api(a.siteAnnotationsCreate, true)))
	mux.HandleFunc("DELETE /api/sites/{domain}/annotations/{id}", a.withPlugin("pulse", a.api(a.siteAnnotationsDelete, true)))
	mux.HandleFunc("GET /api/sites/{domain}/goals", a.withPlugin("product", a.apiWithTimeout(a.siteGoalsGet, false, reportComputeMax)))
	mux.HandleFunc("POST /api/sites/{domain}/goals", a.withPlugin("product", a.api(a.siteGoalsCreate, true)))
	mux.HandleFunc("DELETE /api/sites/{domain}/goals/{id}", a.withPlugin("product", a.api(a.siteGoalsDelete, true)))
	mux.HandleFunc("GET /api/sites/{domain}/journeys", a.withPlugin("product", a.apiWithTimeout(a.siteJourneysGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/sites/{domain}/anomalies", a.withPlugin("pulse", a.apiWithTimeout(a.siteAnomaliesGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/sites/{domain}/geo-audit", a.withPlugin("bots", a.api(a.siteGEOAuditGet, false)))
	mux.HandleFunc("GET /api/sites/{domain}/geo-audit/fix", a.withPlugin("bots", a.apiWithTimeout(a.siteGEOFixGet, false, reportComputeMax)))
	mux.HandleFunc("POST /api/sites/{domain}/geo-audit", a.withPlugin("bots", a.apiOpen(a.siteGEOAuditRun, 30*time.Second)))
	mux.HandleFunc("GET /api/sites/{domain}/ai-insights", a.withPlugin("ai", a.apiWithTimeout(a.siteAIInsightsGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/sites/{domain}/ai-bots", a.withPlugin("bots", a.api(a.siteAIBotsGet, false)))
	mux.HandleFunc("POST /api/sites/{domain}/ai-bots/analyze", a.withPlugin("bots", a.apiOpen(a.siteBotsAnalyzePost, 45*time.Second)))
	mux.HandleFunc("GET /api/sites/{domain}/vitals", a.withPlugin("vitals", a.api(a.siteVitalsGet, false)))
	mux.HandleFunc("GET /api/sites/{domain}/revenue", a.withPlugin("revenue", a.apiWithTimeout(a.siteRevenueGet, false, reportComputeMax)))
	mux.HandleFunc("POST /api/sites/{domain}/ai-summary", a.withPlugin("ai", a.apiOpen(a.siteAISummaryPost, 45*time.Second)))
	mux.HandleFunc("POST /api/sites/{domain}/ai-chat", a.withPlugin("ai", a.apiOpen(a.siteAIChatPost, 45*time.Second)))
	mux.HandleFunc("GET /api/sites/{domain}/seo/settings", a.withPlugin("seo", a.api(a.siteSEOSettingsGet, true)))
	mux.HandleFunc("PUT /api/sites/{domain}/seo/settings", a.withPlugin("seo", a.api(a.siteSEOSettingsPut, true)))
	mux.HandleFunc("GET /api/sites/{domain}/seo/overview", a.withPlugin("seo", a.apiWithTimeout(a.siteSEOOverviewGet, false, reportComputeMax)))
	mux.HandleFunc("POST /api/sites/{domain}/seo/sync", a.withPlugin("seo", a.apiOpen(a.siteSEOSyncPost, 30*time.Second)))
	mux.HandleFunc("POST /api/sites/{domain}/seo/push", a.withPlugin("seo", a.apiOpen(a.siteSEOPushPost, 30*time.Second)))
	mux.HandleFunc("POST /api/sites/{domain}/seo/imports", a.withPlugin("seo", a.api(a.siteSEOImportsPost, true)))
	mux.HandleFunc("GET /api/sites/{domain}/seo/imports/{id}", a.withPlugin("seo", a.api(a.siteSEOImportGet, false)))
	mux.HandleFunc("DELETE /api/sites/{domain}/seo/imports/{id}", a.withPlugin("seo", a.api(a.siteSEOImportDelete, true)))
	mux.HandleFunc("POST /api/sites/{domain}/shares", a.api(a.createShare, true))
	mux.HandleFunc("DELETE /api/sites/{domain}/shares/{id}", a.api(a.deleteShare, true))
	mux.HandleFunc("PUT /api/sites/{domain}/share", a.api(a.setShare, true))
	mux.HandleFunc("GET /api/share/{token}", a.apiWithTimeout(a.siteReport, false, reportComputeMax))
	mux.HandleFunc("GET /api/share/{token}/summary", a.apiWithTimeout(a.siteSummary, false, reportComputeMax))
	mux.HandleFunc("GET /api/share/{token}/parts", a.apiWithTimeout(a.reportParts, false, reportComputeMax))
	mux.HandleFunc("GET /api/share/{token}/annotations", a.withPlugin("pulse", a.api(a.siteAnnotationsGet, false)))
	mux.HandleFunc("GET /api/share/{token}/goals", a.withPlugin("product", a.apiWithTimeout(a.siteGoalsGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/journeys", a.withPlugin("product", a.apiWithTimeout(a.siteJourneysGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/anomalies", a.withPlugin("pulse", a.apiWithTimeout(a.siteAnomaliesGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/geo-audit", a.withPlugin("bots", a.api(a.siteGEOAuditGet, false)))
	mux.HandleFunc("GET /api/share/{token}/geo-audit/fix", a.withPlugin("bots", a.apiWithTimeout(a.siteGEOFixGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/ai-insights", a.withPlugin("ai", a.apiWithTimeout(a.siteAIInsightsGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/ai-bots", a.withPlugin("bots", a.api(a.siteAIBotsGet, false)))
	mux.HandleFunc("GET /api/share/{token}/vitals", a.withPlugin("vitals", a.api(a.siteVitalsGet, false)))
	mux.HandleFunc("GET /api/share/{token}/revenue", a.withPlugin("revenue", a.apiWithTimeout(a.siteRevenueGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/seo/overview", a.withPlugin("seo", a.apiWithTimeout(a.siteSEOOverviewGet, false, reportComputeMax)))
	mux.HandleFunc("GET /api/share/{token}/seo/imports/{id}", a.withPlugin("seo", a.api(a.siteSEOImportGet, false)))
	mux.HandleFunc("GET /api/api-keys", a.api(a.apiKeys, true))
	mux.HandleFunc("POST /api/api-keys", a.api(a.createAPIKey, true))
	mux.HandleFunc("DELETE /api/api-keys/{id}", a.api(a.deleteAPIKey, true))
	mux.HandleFunc("GET /api/v1/stats", a.apiWithTimeout(a.statsAPI, false, reportComputeMax))
	mux.HandleFunc("GET /api/v1/metrics", a.apiWithTimeout(a.metricsAPI, false, reportComputeMax))
	mux.HandleFunc("GET /api/v1/pages", a.apiWithTimeout(a.pagesAPI, false, reportComputeMax))
	mux.HandleFunc("GET /api/v1/top", a.apiWithTimeout(a.topAPI, false, reportComputeMax))
	mux.HandleFunc("GET /api/v1/badge.svg", a.api(a.badgeAPI, false))
	mux.HandleFunc("POST /api/v1/bot-hit", a.api(a.botHitAPI, false))
	mux.HandleFunc("POST /api/v1/revenue", a.apiOpenPublic(a.revenueIngestAPI, apiTimeout))
	mux.HandleFunc("POST /api/v1/mcp", a.apiWithTimeout(a.mcpAPI, false, reportComputeMax))
	mux.HandleFunc("GET /api/v1/openapi.json", a.openapi)
	mux.HandleFunc("GET /api/export/{domain}", a.apiWithTimeout(a.exportCSV, true, reportComputeMax))
	mux.HandleFunc("GET /api/sites/{domain}/events.csv", a.apiWithTimeout(a.exportRawEventsCSV, true, reportComputeMax))
	mux.HandleFunc("POST /api/event", a.collect)
	mux.HandleFunc("OPTIONS /api/event", a.collect)
	mux.HandleFunc("POST /api/vital", a.collectVital)
	mux.HandleFunc("OPTIONS /api/vital", a.collectVital)
	// The tracker's normal address (see send.go).
	mux.HandleFunc("POST /api/send", a.collect)
	mux.HandleFunc("OPTIONS /api/send", a.collect)
	// The tracker's second address, used only when a request to /api/event fails: an image (GET) or a Beacon (POST).
	mux.HandleFunc("GET /e", a.collect)
	mux.HandleFunc("POST /e", a.collect)
	mux.HandleFunc("OPTIONS /e", a.collect)
	mux.HandleFunc("POST /api/import/csv", a.withPlugin("import", a.apiOpen(a.csvImport, 2*time.Minute)))
	mux.HandleFunc("GET /api/import/umami", a.withPlugin("import", a.api(a.umamiStatus, true)))
	mux.HandleFunc("GET /api/import/umami/sites", a.withPlugin("import", a.api(a.umamiImported, true)))
	mux.HandleFunc("POST /api/import/umami/connect", a.withPlugin("import", a.apiOpen(a.umamiConnect, 2*time.Minute)))
	mux.HandleFunc("POST /api/import/umami/start", a.withPlugin("import", a.apiOpen(a.umamiStart, time.Minute)))
	mux.HandleFunc("POST /api/import/umami/cancel", a.withPlugin("import", a.api(a.umamiCancel, true)))
	mux.HandleFunc("DELETE /api/import/umami/sites/{domain}", a.withPlugin("import", a.api(a.umamiRemove, true)))
	mux.HandleFunc("GET /api/backup/settings", a.api(a.backupSettingsGet, true))
	mux.HandleFunc("PUT /api/backup/settings", a.api(a.backupSettingsPut, true))
	mux.HandleFunc("POST /api/backup/cloud/test", a.withPlugin("cloud", a.apiOpen(a.cloudTest, 30*time.Second)))
	mux.HandleFunc("POST /api/backup/cloud/scan", a.withPlugin("cloud", a.apiOpen(a.cloudScan, 60*time.Second)))
	mux.HandleFunc("POST /api/backup/run", a.apiOpen(a.runNow, 10*time.Second))
	mux.HandleFunc("GET /api/backup/local", a.api(a.localList, true))
	mux.HandleFunc("GET /api/backup/local/{name}", a.backupAPI(a.localDownload))
	mux.HandleFunc("POST /api/backup/download", a.backupAPI(a.prepareBackupDownload))
	mux.HandleFunc("GET /api/backup/download/{token}", a.backupAPI(a.downloadPreparedBackup))
	mux.HandleFunc("POST /api/backup", a.backupAPI(a.downloadBackup))
	mux.HandleFunc("POST /api/backup/validate", a.backupUploadAPI(a.validateBackup))
	mux.HandleFunc("POST /api/backup/restore", a.backupUploadAPI(a.restoreBackup))
	for _, p := range []string{"/script.js", "/js/script.js", "/tracker.js"} {
		mux.HandleFunc("GET "+p, func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r, "script.js") })
	}
	mux.HandleFunc("GET /assets/{file...}", func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r, "assets/"+r.PathValue("file")) })
	mux.HandleFunc("GET /favicon/sources/{name...}", a.faviconSource)
	for _, prefix := range []string{"brands", "images", "flags", "fonts", "map-previews", "icons"} {
		mux.HandleFunc("GET /"+prefix+"/{file...}", func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r, strings.TrimPrefix(r.URL.Path, "/")) })
	}
	for _, name := range []string{"theme.js", "favicon.svg", "favicon-blue.svg", "favicon-green.svg", "favicon-black.svg"} {
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) { serveAsset(w, r, strings.TrimPrefix(r.URL.Path, "/")) })
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { writeError(w, failure(404, "接口不存在")) })
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(405)
			return
		}
		a.page(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		if a.cfg.Origin != "" {
			u, _ := url.Parse(a.cfg.Origin)
			if !strings.EqualFold(r.Host, u.Host) {
				writeError(w, failure(421, "服务域名与配置不匹配"))
				return
			}
		}
		if r.URL.Path != "/api/event" && r.URL.Path != "/api/send" && r.URL.Path != "/e" && r.URL.Path != "/api/vital" {
			w.Header().Set("Content-Security-Policy", a.contentSecurityPolicy())
			if r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS" &&
				r.URL.Path != "/api/v1/mcp" && r.URL.Path != "/api/v1/bot-hit" && r.URL.Path != "/api/v1/revenue" {
				origin := a.cfg.Origin
				if origin == "" {
					scheme := "http"
					if r.TLS != nil {
						scheme = "https"
					}
					origin = scheme + "://" + r.Host
				}
				if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != origin) || r.Header.Get("X-Plost-Request") != "1" {
					writeError(w, failure(403, "请求来源无效"))
					return
				}
			}
		}
		if wantsAPIGzip(r) {
			gz := newGzipResponseWriter(w)
			defer gz.Close()
			mux.ServeHTTP(gz, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// ServeInstallPage serves only the local installer's frontend before a database exists.
func ServeInstallPage(w http.ResponseWriter, r *http.Request, limit int, openDBReady bool) {
	switch p := r.URL.Path; {
	case p == "/install":
		b, _ := assets.ReadFile("web/index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		openDBState := "missing"
		if openDBReady {
			openDBState = "ready"
		}
		marker := "<meta name=\"plost-install\" content=\"" + strconv.Itoa(limit) + "\"><meta name=\"plost-install-opendb\" content=\"" + openDBState + "\">"
		_, _ = w.Write(bytes.Replace(b, []byte("</head>"), []byte(marker+"</head>"), 1))
	case p == "/theme.js" || p == "/favicon.svg" || strings.HasPrefix(p, "/assets/") || strings.HasPrefix(p, "/fonts/") || strings.HasPrefix(p, "/icons/"):
		serveAsset(w, r, strings.TrimPrefix(p, "/"))
	default:
		http.NotFound(w, r)
	}
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string) {
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	b, err := assets.ReadFile("web/" + name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	// Built files carry a hash of their content in the name, so a browser may keep them for good and not ask again on
	// a reload; the other files may change under the same name.
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.Header().Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
	compressible := compressibleAsset(name)
	if compressible {
		w.Header().Set("Vary", "Accept-Encoding")
	}
	isGzip := compressible && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && len(b) > 512
	if isGzip {
		b = gzipped(name, b)
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("ETag", assetETag(name, b, isGzip))
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(b))
}

func (a *App) page(w http.ResponseWriter, r *http.Request) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var count int
	if err := a.db.QueryRowContext(r.Context(), "SELECT count(*) FROM users").Scan(&count); err != nil {
		writeError(w, err)
		return
	}
	u, _ := a.user(r)
	redirect := ""
	switch r.URL.Path {
	case "/", "/register", "/sites", "/sites/":
		if count == 0 {
			redirect = "/setup"
		} else if u == nil {
			redirect = "/login"
		} else {
			redirect = "/dashboard"
		}
	case "/setup":
		if count > 0 {
			if u != nil {
				redirect = "/dashboard"
			} else {
				redirect = "/login"
			}
		}
	case "/login":
		if count == 0 {
			redirect = "/setup"
		} else if u != nil {
			redirect = "/dashboard"
		}
	case "/dashboard", "/sites/new", "/settings", "/settings/security", "/settings/api", "/settings/appearance",
		"/settings/plugins", "/settings/map", "/settings/geoip", "/settings/backup", "/settings/import", "/settings/notifications", "/settings/ai", "/settings/system":
		if count == 0 {
			redirect = "/setup"
		} else if u == nil {
			redirect = "/login"
		}
	default:
		if !validPagePath(r.URL.Path) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(404)
		}
	}
	if redirect != "" {
		http.Redirect(w, r, redirect, http.StatusSeeOther)
		return
	}
	b, _ := assets.ReadFile("web/index.html")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if body, ok := a.initialReportPage(r, b, count, u); ok {
		if r.Method != http.MethodHead && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Add("Vary", "Accept-Encoding")
			z := gzip.NewWriter(w)
			_, _ = z.Write(body)
			_ = z.Close()
			return
		}
		b = body
	}
	_, _ = w.Write(b)
}

// validPagePath validates SPA page routes not handled by explicit switch cases so unknown subpaths return HTTP 404.
func validPagePath(p string) bool {
	trimmed := strings.TrimSuffix(p, "/")
	if trimmed == "/docs/api" {
		return true
	}
	if strings.HasPrefix(trimmed, "/share/") {
		slug := strings.TrimPrefix(trimmed, "/share/")
		return slug != "" && !strings.Contains(slug, "/")
	}
	if strings.HasPrefix(trimmed, "/sites/") {
		parts := strings.Split(strings.TrimPrefix(trimmed, "/sites/"), "/")
		if parts[0] == "" || parts[0] == "new" {
			return false
		}
		switch len(parts) {
		case 1:
			return true
		case 2:
			return parts[1] == "activity" || parts[1] == "settings"
		case 3:
			switch parts[1] {
			case "activity":
				return parts[2] == "30m" || parts[2] == "24h" || parts[2] == "7d"
			case "settings":
				return parts[2] == "visibility" || parts[2] == "installation" || parts[2] == "seo" || parts[2] == "danger-zone"
			}
		}
	}
	return false
}

func (a *App) listSites(w http.ResponseWriter, r *http.Request) error {
	rows, err := a.db.QueryContext(r.Context(), "SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY created_at,id")
	if err != nil {
		return err
	}
	sites := []Site{}
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt); err != nil {
			rows.Close()
			return err
		}
		sites = append(sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	icons := a.siteIconVersions(r)
	a.applySiteOrder(r.Context(), sites)
	if r.URL.Query().Get("fields") == "identity" {
		result := make([]map[string]any, 0, len(sites))
		for _, site := range sites {
			result = append(result, map[string]any{"site": site, "iconVersion": icons[site.ID]})
		}
		return jsonResponse(w, result)
	}
	expiries := a.certificateExpiries(r.Context())
	_, trendSpan := a.sparklineSettings(r.Context())
	query := r.URL.Query()
	withUI := query.Get("ui") == "1"
	result := make([]map[string]any, len(sites))
	loadOne := func(ctx context.Context, i int) error {
		s := sites[i]
		rng, err := parseRange(query, s.Timezone)
		if err != nil {
			return err
		}
		over, err := a.overview(ctx, s.ID, rng, nil)
		if err != nil {
			return err
		}
		var expiry any
		if at, ok := expiries[s.ID]; ok {
			expiry = at
		}
		item := map[string]any{"site": s, "overview": over, "certificateExpiresAt": expiry, "iconVersion": icons[s.ID]}
		if withUI {
			var series []Point
			if trendSpan == "30d" {
				series, err = a.dailyTrend(ctx, s)
			} else {
				series, err = a.series(ctx, s.ID, rng, nil)
			}
			if err != nil {
				return err
			}
			prev := previousReportRange(rng)
			old, err := a.rangeOverview(ctx, s.ID, prev, nil)
			if err != nil {
				return err
			}
			item["series"] = series
			item["previous"] = old
		}
		result[i] = item
		return nil
	}
	if len(sites) == 1 {
		if err := loadOne(r.Context(), 0); err != nil {
			return err
		}
	} else if len(sites) > 1 {
		tasks := make([]func(context.Context) error, len(sites))
		for i := range sites {
			idx := i
			tasks[i] = func(ctx context.Context) error { return loadOne(ctx, idx) }
		}
		if err := parallel(r.Context(), tasks...); err != nil {
			return err
		}
	}
	return jsonResponse(w, result)
}

type siteInput struct {
	Domain   string `json:"domain"`
	Name     string `json:"name"`
	Timezone string `json:"timezone"`
	Public   bool   `json:"public"`
}

func validateSite(in siteInput) (siteInput, error) {
	d, err := normalizeDomain(in.Domain)
	if err != nil {
		return in, failure(400, err.Error())
	}
	in.Domain = d
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		in.Name = d
	}
	if len(in.Name) > 200 {
		return in, failure(400, "网站名称过长")
	}
	if in.Timezone == "" {
		in.Timezone = "Etc/UTC"
	}
	if _, err := time.LoadLocation(in.Timezone); err != nil {
		return in, failure(400, "时区无效")
	}
	return in, nil
}

func (a *App) createSite(w http.ResponseWriter, r *http.Request) error {
	var in siteInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in, err := validateSite(in)
	if err != nil {
		return err
	}
	site, err := a.insertSite(r.Context(), in)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]string{"domain": site.Domain})
}

func (a *App) siteSettings(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	if err := a.ensureShare(r.Context(), s.ID); err != nil {
		return err
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id,name,created_at,slug,enabled FROM shared_links WHERE site_id=? ORDER BY id", s.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	shares := []map[string]any{}
	for rows.Next() {
		var id, at int64
		var name, slug string
		var enabled bool
		if err := rows.Scan(&id, &name, &at, &slug, &enabled); err != nil {
			return err
		}
		shares = append(shares, map[string]any{"id": id, "name": name, "createdAt": at, "slug": slug, "enabled": enabled})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"site": s, "shares": shares, "iconVersion": a.siteIconVersions(r)[s.ID]})
}

func (a *App) updateSite(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in siteInput
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Domain == "" {
		in.Domain = s.Domain
	}
	in, err = validateSite(in)
	if err != nil {
		return err
	}
	_, err = a.db.ExecContext(r.Context(), "UPDATE sites SET domain=?,name=?,timezone=?,public=? WHERE id=?", in.Domain, in.Name, in.Timezone, in.Public, s.ID)
	if err != nil {
		if other, e := readSite(r.Context(), a.db, in.Domain); e == nil && other.ID != s.ID {
			return failure(409, "这个网站已经添加")
		}
		return err
	}
	if in.Domain != s.Domain { // the checks now concern another address, so look again soon
		_, _ = a.db.ExecContext(r.Context(), "UPDATE site_check_settings SET version=version+1,next_check_at=? WHERE site_id=?", unixNow(), s.ID)
		a.forgetSiteIcon(s.Domain)
		a.syncSiteIconFile(r.Context(), s.ID, in.Domain)
	}
	if in.Timezone != s.Timezone || in.Domain != s.Domain {
		a.invalidateComputedCaches()
	} else {
		a.invalidateSiteCache()
	}
	return jsonResponse(w, map[string]any{"ok": true, "domain": in.Domain})
}
func (a *App) deleteSite(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Confirmation string `json:"confirmation"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if in.Confirmation != s.Domain {
		return failure(400, "请输入完整域名以确认删除")
	}
	_, err = a.db.ExecContext(r.Context(), "DELETE FROM sites WHERE id=?", s.ID)
	if err != nil {
		return err
	}
	idStr := strconv.FormatInt(s.ID, 10)
	for _, pat := range []string{"uptime:" + idStr + ":%", "uptime-wh:" + idStr + ":%", "expiry:%:" + idStr + ":%", "zero-traffic:" + idStr + ":%", "spike:" + idStr + ":%"} {
		_, _ = a.db.ExecContext(r.Context(), "DELETE FROM notification_delivery WHERE key LIKE ?", pat)
	}
	a.removeSiteOrder(r.Context(), s.ID)
	a.forgetPluginSite(r.Context(), s.ID)
	a.deleteSiteFilterSetting(r.Context(), s.ID)
	a.deleteSiteAnnotations(r.Context(), s.ID)
	a.deleteSiteGoals(r.Context(), s.ID)
	a.deleteSiteAIBots(r.Context(), s.ID)
	a.deleteSiteGEOAudit(r.Context(), s.ID)
	a.deleteSiteVitals(r.Context(), s.ID)
	a.deleteSiteSEO(r.Context(), s.ID)
	a.forgetSiteIcon(s.Domain)
	a.live.clearSite(s.ID)
	a.invalidateComputedCaches()
	return jsonResponse(w, map[string]bool{"ok": true})
}
func (a *App) createShare(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 {
		return failure(400, "请输入分享名称")
	}
	token := randomHex(24)
	_, err = a.db.ExecContext(r.Context(), "INSERT INTO shared_links(site_id,name,token_hash,created_at,slug) VALUES(?,?,?,?,?)", s.ID, in.Name, digest(token), unixNow(), token)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]string{"token": token})
}

// ensureShare gives a site its share link the first time its settings are read. The link starts switched off, so
// nothing becomes readable until the owner turns it on; its address stays the same however often it is toggled.
func (a *App) ensureShare(ctx context.Context, siteID int64) error {
	var n int
	if err := a.db.QueryRowContext(ctx, "SELECT count(*) FROM shared_links WHERE site_id=?", siteID).Scan(&n); err != nil || n > 0 {
		return err
	}
	token := randomHex(24)
	_, err := a.db.ExecContext(ctx, "INSERT INTO shared_links(site_id,name,token_hash,created_at,slug,enabled) VALUES(?,?,?,?,?,0)", siteID, "公开报表", digest(token), unixNow(), token)
	return err
}

// setShare switches the site's share links on or off without changing their addresses.
func (a *App) setShare(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := a.ensureShare(r.Context(), s.ID); err != nil {
		return err
	}
	if _, err := a.db.ExecContext(r.Context(), "UPDATE shared_links SET enabled=? WHERE site_id=?", in.Enabled, s.ID); err != nil {
		return err
	}
	return jsonResponse(w, map[string]bool{"ok": true})
}

func (a *App) deleteShare(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return failure(400, "分享无效")
	}
	res, err := a.db.ExecContext(r.Context(), "DELETE FROM shared_links WHERE id=? AND site_id=?", id, s.ID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return failure(404, "分享不存在")
	}
	return jsonResponse(w, map[string]bool{"ok": true})
}

func (a *App) sharedSite(r *http.Request, token string) (Site, error) {
	if len(token) != 48 {
		return Site{}, sql.ErrNoRows
	}
	var d string
	err := a.db.QueryRowContext(r.Context(), "SELECT s.domain FROM shared_links l JOIN sites s ON s.id=l.site_id WHERE l.token_hash=? AND l.enabled=1", digest(token)).Scan(&d)
	if err != nil {
		return Site{}, err
	}
	return readSite(r.Context(), a.db, d)
}

// contentSecurityPolicy allows Google's map hosts only while Google Maps is the visitor map, so instances that do not
// use it keep the stricter policy.
func (a *App) contentSecurityPolicy() string {
	script, style, img, font, connect := "'self'", "'self' 'unsafe-inline'", "'self' data: blob: https://favicon.la https://*.favicon.la", "'self'", "'self' https://api.mapbox.com https://*.tiles.mapbox.com https://events.mapbox.com"
	if a.plugin("maps", 0) && a.googleMaps.Load() {
		script += " https://maps.googleapis.com https://maps.gstatic.com"
		style += " https://fonts.googleapis.com"
		img += " https://*.googleapis.com https://*.gstatic.com https://*.google.com https://*.googleusercontent.com"
		font += " https://fonts.gstatic.com"
		connect += " https://*.googleapis.com https://*.google.com https://*.gstatic.com"
	}
	return "default-src 'self'; script-src " + script + "; style-src " + style + "; img-src " + img + "; font-src " + font + "; connect-src " + connect + "; worker-src 'self' blob:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"
}

// gzippedAssets keeps each embedded file compressed once, at the best level, instead of again on every request.
var gzippedAssets sync.Map
var assetETags sync.Map

func compressibleAsset(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".css", ".svg", ".json", ".html", ".txt", ".xml", ".bin", ".wasm":
		return true
	default:
		return false
	}
}

func assetETag(name string, b []byte, isGzip bool) string {
	key := name
	if isGzip {
		key += "\x00gz"
	}
	if cached, ok := assetETags.Load(key); ok {
		return cached.(string)
	}
	sum := sha256.Sum256(b)
	suffix := ""
	if isGzip {
		suffix = "-gz"
	}
	tag := `W/"` + hex.EncodeToString(sum[:8]) + suffix + `"`
	assetETags.Store(key, tag)
	return tag
}

func gzipped(name string, b []byte) []byte {
	if z, ok := gzippedAssets.Load(name); ok {
		return z.([]byte)
	}
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	_, _ = z.Write(b)
	_ = z.Close()
	gzippedAssets.Store(name, buf.Bytes())
	return buf.Bytes()
}
