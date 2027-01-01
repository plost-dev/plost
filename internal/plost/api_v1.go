package plost

import (
	"context"
	"fmt"
	"html"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) authenticateV1(w http.ResponseWriter, r *http.Request, bucket string, maxReq int) (Site, string, error) {
	authHeader := r.Header.Get("Authorization")
	token := strings.TrimPrefix(authHeader, "Bearer ")
	if token == authHeader || token == "" {
		return Site{}, "", failure(401, "需要 Bearer API Key")
	}
	site, scope, err := a.apiKeySiteWithScope(r.Context(), token)
	if err != nil {
		return Site{}, "", failure(401, "API Key 无效或已删除")
	}
	if d := r.URL.Query().Get("domain"); d != "" && d != site.Domain {
		return Site{}, "", failure(403, "凭证不允许读取这个网站")
	}
	if bucket == "revenue" || bucket == "bot-hit" {
		if scope != "ingest" && scope != "all" {
			return Site{}, "", failure(403, "该 API Key 仅限只读，不允许上报数据")
		}
	} else if scope != "read" && scope != "all" {
		return Site{}, "", failure(403, "该 API Key 仅用于数据上报，不允许读取统计")
	}
	switch bucket {
	case "revenue", "mcp", "bot-hit":
		plugin := bucket
		if plugin == "bot-hit" {
			plugin = "bots"
		}
		if !a.plugin(plugin, site.ID) {
			return Site{}, "", pluginOff()
		}
	}
	if !a.limits.allow(bucket, token, maxReq, time.Minute) {
		w.Header().Set("Retry-After", "60")
		return Site{}, "", failure(429, "请求过于频繁")
	}
	return site, token, nil
}

func parseV1Period(raw, fallback string) (string, error) {
	if raw == "" {
		return fallback, nil
	}
	switch raw {
	case "today", "yesterday", "24h", "7d", "30d", "all":
		return raw, nil
	default:
		return "", failure(400, "不支持的统计时间范围")
	}
}

func parseV1Limit(raw string, def, maxVal int) (int, error) {
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxVal {
		return 0, failure(400, "limit 参数无效")
	}
	return n, nil
}

func validateV1QueryKeys(q url.Values, allowed ...string) error {
	set := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		set[k] = true
	}
	for k, vals := range q {
		if !set[k] || len(vals) != 1 {
			return failure(400, "查询参数无效")
		}
	}
	return nil
}

var v1TopDimensionNames = []string{
	"pages", "sources", "channels", "ai_sources", "utm_source", "utm_medium", "utm_campaign",
	"countries", "browsers", "os", "devices", "languages", "screens", "hostnames", "events",
}

var v1TopFilterKeys = []string{
	"source", "channel", "utm_source", "utm_medium", "utm_campaign",
	"country", "region", "city", "page", "browser", "os", "device",
	"language", "screen", "hostname", "title",
}

var v1TopDimensions = map[string]struct {
	col string
	pv  bool
	ev  bool
}{
	"pages":     {col: "pathname", pv: true, ev: false},
	"sources":   {col: "referrer_source", pv: false, ev: false},
	"countries": {col: "country_code", pv: false, ev: false},
	"browsers":  {col: "browser", pv: false, ev: false},
	"os":        {col: "os", pv: false, ev: false},
	"devices":   {col: "device", pv: false, ev: false},
	"events":    {col: "name", pv: false, ev: true},
}

func (a *App) topDimensionRows(ctx context.Context, siteID int64, rng Range, q url.Values, dim string) ([]Row, error) {
	var rows []Row
	var err error
	if spec, ok := v1TopDimensions[dim]; ok {
		rows, err = a.rows(ctx, siteID, rng, q, spec.col, spec.pv, spec.ev)
	} else {
		switch dim {
		case "channels":
			if a.isOpenDB() {
				rows, _, err = a.nativeChannels(ctx, siteID, rng, q)
			} else {
				w, args := where(siteID, rng, q)
				rows, err = collectRows(a.rdb.QueryContext(ctx, "SELECT "+a.channelSQLExpr()+",count(DISTINCT "+visitorSQL+") AS n FROM events_v2 WHERE "+w+" AND name='pageview' GROUP BY 1 ORDER BY n DESC,1 LIMIT 200", args...))
			}
		case "ai_sources":
			if a.isOpenDB() {
				_, rows, err = a.nativeChannels(ctx, siteID, rng, q)
			} else {
				rows, err = a.groupRows(ctx, siteID, rng, q, "referrer_source", " AND name='pageview' AND ("+a.channelSQLExpr()+")='ai'", true)
			}
		case "utm_source":
			rows, err = a.groupRows(ctx, siteID, rng, q, "utm_source", " AND name='pageview' AND utm_source<>''", true)
		case "utm_medium":
			rows, err = a.groupRows(ctx, siteID, rng, q, "utm_medium", " AND name='pageview' AND utm_medium<>''", true)
		case "utm_campaign":
			rows, err = a.groupRows(ctx, siteID, rng, q, "utm_campaign", " AND name='pageview' AND utm_campaign<>''", true)
		case "languages":
			rows, err = a.rows(ctx, siteID, rng, q, "language", false, false)
		case "screens":
			rows, err = a.rows(ctx, siteID, rng, q, "screen", false, false)
		case "hostnames":
			rows, err = a.groupRows(ctx, siteID, rng, q, "hostname", " AND name='pageview' AND hostname<>''", true)
		default:
			return nil, failure(400, "不支持的统计维度")
		}
	}
	if err != nil {
		return nil, err
	}
	if rows == nil {
		return []Row{}, nil
	}
	return rows, nil
}

func (a *App) pagesAPI(w http.ResponseWriter, r *http.Request) error {
	site, _, err := a.authenticateV1(w, r, "api-v1-pages", 60)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	if err := validateV1QueryKeys(q, "path", "period", "limit", "domain"); err != nil {
		return err
	}
	pagePath := q.Get("path")
	if (q.Has("path") && pagePath == "") || len(pagePath) > 2048 || strings.ContainsRune(pagePath, 0) {
		return failure(400, "path 参数无效")
	}
	defPeriod := "30d"
	if pagePath != "" {
		defPeriod = "all"
	}
	period, err := parseV1Period(q.Get("period"), defPeriod)
	if err != nil {
		return err
	}
	rng, err := parseRange(url.Values{"period": {period}}, site.Timezone)
	if err != nil {
		return err
	}
	siteInfo := map[string]string{"domain": site.Domain, "timezone": site.Timezone}
	nowStr := time.Now().UTC().Format(time.RFC3339)
	if pagePath != "" {
		ov, err := a.rangeOverview(r.Context(), site.ID, rng, url.Values{"page": {pagePath}})
		if err != nil {
			return err
		}
		return jsonResponse(w, map[string]any{
			"apiVersion":  "1",
			"site":        siteInfo,
			"period":      period,
			"path":        pagePath,
			"pageviews":   ov.Pageviews,
			"visitors":    ov.Visitors,
			"visits":      ov.Visits,
			"generatedAt": nowStr,
		})
	}
	limit, err := parseV1Limit(q.Get("limit"), 20, 50)
	if err != nil {
		return err
	}
	rows, err := a.rows(r.Context(), site.ID, rng, nil, "pathname", true, false)
	if err != nil {
		return err
	}
	if rows == nil {
		rows = []Row{}
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return jsonResponse(w, map[string]any{
		"apiVersion":  "1",
		"site":        siteInfo,
		"period":      period,
		"rows":        rows,
		"generatedAt": nowStr,
	})
}

func (a *App) topAPI(w http.ResponseWriter, r *http.Request) error {
	site, _, err := a.authenticateV1(w, r, "api-v1-top", 60)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	allowed := append([]string{"dimension", "period", "limit", "domain"}, v1TopFilterKeys...)
	if err := validateV1QueryKeys(q, allowed...); err != nil {
		return err
	}
	dim := q.Get("dimension")
	if dim == "" {
		dim = "pages"
	}
	if !slices.Contains(v1TopDimensionNames, dim) {
		return failure(400, "不支持的统计维度")
	}
	period, err := parseV1Period(q.Get("period"), "30d")
	if err != nil {
		return err
	}
	limit, err := parseV1Limit(q.Get("limit"), 20, 50)
	if err != nil {
		return err
	}
	rng, err := parseRange(url.Values{"period": {period}}, site.Timezone)
	if err != nil {
		return err
	}
	filterQ := make(url.Values)
	for _, k := range v1TopFilterKeys {
		if v := q.Get(k); v != "" {
			filterQ.Set(k, v)
		}
	}
	rows, err := a.topDimensionRows(r.Context(), site.ID, rng, filterQ, dim)
	if err != nil {
		return err
	}
	if len(rows) > limit {
		rows = rows[:limit]
	}
	return jsonResponse(w, map[string]any{
		"apiVersion":  "1",
		"site":        map[string]string{"domain": site.Domain, "timezone": site.Timezone},
		"dimension":   dim,
		"period":      period,
		"rows":        rows,
		"generatedAt": time.Now().UTC().Format(time.RFC3339),
	})
}

func isValidHexColor(s string) bool {
	if len(s) != 6 {
		return false
	}
	for i := 0; i < 6; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func cleanBadgeLabel(s, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if out == "" {
		return fallback
	}
	if utf8.RuneCountInString(out) > 40 {
		runes := []rune(out)
		return string(runes[:40])
	}
	return out
}

func formatBadgeNumber(n int64) string {
	if n < 0 {
		n = 0
	}
	if n < 1000 {
		return strconv.FormatInt(n, 10)
	}
	if n < 1_000_000 {
		v := fmt.Sprintf("%.1f", float64(n)/1000.0)
		return strings.TrimSuffix(v, ".0") + "k"
	}
	v := fmt.Sprintf("%.1f", float64(n)/1_000_000.0)
	return strings.TrimSuffix(v, ".0") + "M"
}

func estimateBadgeTextWidth(s string) int {
	var w float64
	for _, r := range s {
		if r <= 127 {
			w += 6.8
		} else {
			w += 11.5
		}
	}
	width := int(math.Ceil(w)) + 14
	if width < 32 {
		width = 32
	}
	return width
}

func (a *App) badgeAPI(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var site Site
	cacheControl := "public, max-age=60"
	authHeader := r.Header.Get("Authorization")
	siteParam := strings.TrimSpace(q.Get("site"))
	if strings.HasPrefix(authHeader, "Bearer ") {
		token := strings.TrimPrefix(authHeader, "Bearer ")
		if token == "" {
			return failure(401, "API Key 无效或已删除")
		}
		s, scope, err := a.apiKeySiteWithScope(r.Context(), token)
		if err != nil {
			return failure(401, "API Key 无效或已删除")
		}
		if scope != "read" && scope != "all" {
			return failure(403, "该 API Key 仅用于数据上报，不允许读取统计")
		}
		if siteParam != "" && siteParam != s.Domain {
			return failure(403, "凭证不允许读取这个网站")
		}
		if !a.limits.allow("badge", token, 120, time.Minute) {
			w.Header().Set("Retry-After", "60")
			return failure(429, "请求过于频繁")
		}
		site = s
		cacheControl = "private, max-age=60"
	} else if siteParam != "" {
		s, err := readSite(r.Context(), a.db, siteParam)
		if err != nil || !s.Public {
			return failure(404, "网站不存在或未公开")
		}
		if !a.limits.allow("badge-pub", a.clientIP(r), 120, time.Minute) {
			w.Header().Set("Retry-After", "60")
			return failure(429, "请求过于频繁")
		}
		site = s
	} else {
		return failure(401, "需要 Bearer API Key 或公开站点参数")
	}

	metric := q.Get("metric")
	if metric == "" {
		metric = "visitors"
	}
	if metric != "online" && metric != "visitors" && metric != "pageviews" {
		return failure(400, "不支持的指标类型")
	}
	period, err := parseV1Period(q.Get("period"), "today")
	if err != nil {
		return err
	}
	color := "6d5dfc"
	if c := strings.TrimPrefix(q.Get("color"), "#"); isValidHexColor(c) {
		color = strings.ToLower(c)
	}
	label := cleanBadgeLabel(q.Get("label"), metric)

	var count int64
	if metric == "online" {
		count, err = a.onlineNow(r.Context(), site.ID, nil)
	} else {
		var rng Range
		rng, err = parseRange(url.Values{"period": {period}}, site.Timezone)
		if err == nil {
			var ov Overview
			ov, err = a.rangeOverview(r.Context(), site.ID, rng, nil)
			if err == nil {
				if metric == "pageviews" {
					count = ov.Pageviews
				} else {
					count = ov.Visitors
				}
			}
		}
	}
	if err != nil {
		return err
	}

	valueText := formatBadgeNumber(count)
	lw := estimateBadgeTextWidth(label)
	rw := estimateBadgeTextWidth(valueText)
	totalW := lw + rw
	lx := lw / 2
	rx := lw + rw/2
	escLabel := html.EscapeString(label)
	escValue := html.EscapeString(valueText)

	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="20" role="img" aria-label="%s: %s"><title>%s: %s</title><linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient><clipPath id="r"><rect width="%d" height="20" rx="3" fill="#fff"/></clipPath><g clip-path="url(#r)"><rect width="%d" height="20" fill="#4b5563"/><rect x="%d" width="%d" height="20" fill="#%s"/><rect width="%d" height="20" fill="url(#s)"/></g><g fill="#fff" text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" text-rendering="geometricPrecision" font-size="11"><text x="%d" y="14">%s</text><text x="%d" y="14">%s</text></g></svg>`,
		totalW, escLabel, escValue, escLabel, escValue,
		totalW, lw, lw, rw, color, totalW,
		lx, escLabel, rx, escValue)

	w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Vary", "Authorization")
	_, err = w.Write([]byte(svg))
	return err
}
