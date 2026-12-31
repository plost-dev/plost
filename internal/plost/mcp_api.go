package plost

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

func writeMCPResult(w http.ResponseWriter, id json.RawMessage, result any) error {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return jsonResponse(w, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeMCPError(w http.ResponseWriter, id json.RawMessage, code int, msg string) error {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return jsonResponse(w, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
}

func (a *App) mcpAPI(w http.ResponseWriter, r *http.Request) error {
	site, _, err := a.authenticateV1(w, r, "mcp", 60)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return writeMCPError(w, nil, -32700, "Failed to read request body")
	}
	var req mcpRequest
	if err := json.Unmarshal(body, &req); err != nil {
		return writeMCPError(w, nil, -32700, "Parse error")
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return writeMCPError(w, req.ID, -32600, "Invalid Request")
	}

	switch req.Method {
	case "initialize":
		return writeMCPResult(w, req.ID, map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "plost", "version": a.cfg.Version},
		})
	case "notifications/initialized":
		trimmed := bytes.TrimSpace(req.ID)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			w.WriteHeader(http.StatusAccepted)
			return nil
		}
		return writeMCPResult(w, req.ID, map[string]any{})
	case "ping":
		return writeMCPResult(w, req.ID, map[string]any{})
	case "tools/list":
		tools := []map[string]any{}
		for _, tool := range mcpToolDefinitions() {
			if a.mcpToolEnabled(site.ID, tool["name"].(string)) {
				tools = append(tools, tool)
			}
		}
		return writeMCPResult(w, req.ID, map[string]any{"tools": tools})
	case "tools/call":
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if len(req.Params) == 0 || json.Unmarshal(req.Params, &call) != nil || call.Name == "" {
			return writeMCPError(w, req.ID, -32602, "Invalid tool call params")
		}
		if rawDom, hasDom := call.Arguments["domain"]; hasDom && rawDom != nil {
			dom, ok := rawDom.(string)
			if !ok {
				return writeMCPError(w, req.ID, -32602, "Invalid tool call params")
			}
			if dom != "" && dom != site.Domain {
				return writeMCPError(w, req.ID, -32602, "API Key is scoped to a single site")
			}
		}
		payload, toolErr := a.runMCPTool(r, site, call.Name, call.Arguments)
		if toolErr != nil {
			code, msg := -32603, "Internal error"
			var apiErr *apiError
			var safe safeError
			if errors.As(toolErr, &apiErr) {
				if apiErr.status < 500 {
					code = -32602
				}
				msg = apiErr.message
			} else if errors.As(toolErr, &safe) {
				code, msg = -32602, safe.Error()
			}
			return writeMCPError(w, req.ID, code, msg)
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return writeMCPError(w, req.ID, -32603, "Internal error")
		}
		return writeMCPResult(w, req.ID, map[string]any{
			"content": []map[string]string{{"type": "text", "text": string(encoded)}},
			"isError": false,
		})
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			trimmed := bytes.TrimSpace(req.ID)
			if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
				w.WriteHeader(http.StatusAccepted)
				return nil
			}
			return writeMCPResult(w, req.ID, map[string]any{})
		}
		return writeMCPError(w, req.ID, -32601, "Method not found")
	}
}

func mcpToolDefinitions() []map[string]any {
	mcpPeriodProp := map[string]any{
		"type":        "string",
		"enum":        []string{"today", "yesterday", "24h", "7d", "30d", "all"},
		"description": "Reporting period (default 30d).",
	}
	return []map[string]any{
		{
			"name":        "plost_get_summary",
			"description": "Get site-scoped traffic summary metrics (visitors, visits, pageviews, online now, bounceRate, duration).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"period": map[string]any{
						"type":        "string",
						"enum":        []string{"today", "yesterday", "24h", "7d", "30d", "all"},
						"description": "Reporting period (default today).",
					},
				},
			},
		},
		{
			"name":        "plost_get_top",
			"description": "Get top analytics rankings for the scoped site across a single dimension.",
			"inputSchema": map[string]any{
				"type":     "object",
				"required": []string{"dimension"},
				"properties": map[string]any{
					"dimension": map[string]any{
						"type": "string",
						"enum": v1TopDimensionNames,
					},
					"period": map[string]any{
						"type": "string",
						"enum": []string{"today", "yesterday", "24h", "7d", "30d", "all"},
					},
					"limit": map[string]any{
						"type":    "integer",
						"minimum": 1,
						"maximum": 50,
					},
				},
			},
		},
		{
			"name":        "plost_get_health",
			"description": "Get availability check status, 90-day uptime percentage, and TLS/domain expiry dates for the scoped site.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "plost_get_ai_insights",
			"description": "Compare AI referral traffic quality (ChatGPT, Claude, Perplexity, etc.) against search/social channels and list top AI landing pages.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_ai_bots",
			"description": "Get AI crawler and real-time search/user agent hit counts, IP verification status, and top crawled URLs.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_geo_audit",
			"description": "Get the latest GEO & AI search readiness score, robots.txt AI crawler rules, /llms.txt presence, and schema audit.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "plost_get_web_vitals",
			"description": "Get real-user P75 Core Web Vitals (LCP, INP, CLS, TTFB) overall, by device, and by page.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_revenue",
			"description": "Revenue by currency, with orders, RPV, AOV, channel, source, campaign and page for one currency. Defaults to the currency with the most orders. Never add different currencies.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp, "currency": map[string]any{"type": "string", "description": "Three-letter currency code from byCurrency, such as USD or JPY."}},
			},
		},
		{
			"name":        "plost_get_seo_overview",
			"description": "Get search engine referral breakdowns (Google, Bing, Baidu, Yandex, DuckDuckGo), cached search console/webmaster keywords, SEO opportunities, and URL push logs.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_goals",
			"description": "Get configured conversion goals, multi-step funnel results, and conversion rates for the scoped site.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_journeys",
			"description": "Get top multi-step user browsing journeys, 6-week retention cohorts, and AI vs overall 7-day return rate for the scoped site.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{"period": mcpPeriodProp},
			},
		},
		{
			"name":        "plost_get_anomalies",
			"description": "Get active statistical anomalies over the last 24 hours vs 7-day baseline (traffic spikes/drops, 404 surges, bot surges, LCP regressions).",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "plost_get_geo_fix",
			"description": "Generate read-only ready-to-paste GEO fix assets (/llms.txt, JSON-LD schema, AI-friendly robots.txt, and prompt) from site analytics.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

func (a *App) runMCPTool(r *http.Request, site Site, name string, args map[string]any) (any, error) {
	if !a.mcpToolEnabled(site.ID, name) {
		return nil, pluginOff()
	}
	ctx := r.Context()
	siteInfo := map[string]string{"domain": site.Domain, "timezone": site.Timezone}
	switch name {
	case "plost_get_summary":
		var rawPeriod string
		if raw, exists := args["period"]; exists && raw != nil {
			s, ok := raw.(string)
			if !ok {
				return nil, failure(400, "invalid period")
			}
			rawPeriod = s
		}
		period, err := parseV1Period(rawPeriod, "today")
		if err != nil {
			return nil, err
		}
		rng, err := parseRange(url.Values{"period": {period}}, site.Timezone)
		if err != nil {
			return nil, err
		}
		ov, err := a.overview(ctx, site.ID, rng, nil)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"site":     siteInfo,
			"period":   period,
			"overview": ov,
		}, nil

	case "plost_get_top":
		dim, _ := args["dimension"].(string)
		if !slices.Contains(v1TopDimensionNames, dim) {
			return nil, failure(400, "invalid dimension")
		}
		var rawPeriod string
		if raw, exists := args["period"]; exists && raw != nil {
			s, ok := raw.(string)
			if !ok {
				return nil, failure(400, "invalid period")
			}
			rawPeriod = s
		}
		period, err := parseV1Period(rawPeriod, "30d")
		if err != nil {
			return nil, err
		}
		limit := 20
		if raw, exists := args["limit"]; exists && raw != nil {
			rawLimit, ok := raw.(float64)
			if !ok || rawLimit < 1 || rawLimit > 50 || rawLimit != float64(int(rawLimit)) {
				return nil, failure(400, "invalid limit")
			}
			limit = int(rawLimit)
		}
		rng, err := parseRange(url.Values{"period": {period}}, site.Timezone)
		if err != nil {
			return nil, err
		}
		rows, err := a.topDimensionRows(ctx, site.ID, rng, nil, dim)
		if err != nil {
			return nil, err
		}
		if len(rows) > limit {
			rows = rows[:limit]
		}
		return map[string]any{
			"site":      siteInfo,
			"dimension": dim,
			"period":    period,
			"rows":      rows,
		}, nil

	case "plost_get_health":
		report, err := a.siteCheckReport(ctx, site)
		if err != nil {
			return nil, err
		}
		var okChecks, totalChecks int
		for _, d := range report.Uptime.Days {
			if d.Total > 0 {
				totalChecks += d.Total
				okChecks += d.Total - d.Failed
			}
		}
		var uptime90d *float64
		if totalChecks > 0 {
			pct := math.Round(float64(okChecks)/float64(totalChecks)*10000) / 100
			uptime90d = &pct
		}
		return map[string]any{
			"site":      siteInfo,
			"enabled":   report.Enabled,
			"path":      report.Path,
			"url":       report.URL,
			"latest":    report.Latest,
			"uptime90d": uptime90d,
			"expiry":    report.Expiry,
		}, nil

	case "plost_get_ai_insights", "plost_get_ai_bots", "plost_get_web_vitals", "plost_get_revenue", "plost_get_seo_overview", "plost_get_goals", "plost_get_journeys":
		var rawPeriod string
		if raw, exists := args["period"]; exists && raw != nil {
			s, ok := raw.(string)
			if !ok {
				return nil, failure(400, "invalid period")
			}
			rawPeriod = s
		}
		period, err := parseV1Period(rawPeriod, "30d")
		if err != nil {
			return nil, err
		}
		rng, err := parseRange(url.Values{"period": {period}}, site.Timezone)
		if err != nil {
			return nil, err
		}
		switch name {
		case "plost_get_ai_insights":
			return a.computeAIInsights(ctx, site, rng, nil)
		case "plost_get_ai_bots":
			return a.buildAIBotsReport(ctx, site, rng, ""), nil
		case "plost_get_web_vitals":
			return a.buildVitalsReport(ctx, site, rng, nil), nil
		case "plost_get_revenue":
			currency, ok := args["currency"].(string)
			if !ok && args["currency"] != nil {
				return nil, failure(400, "invalid currency")
			}
			return a.computeRevenue(ctx, site, rng, url.Values{"currency": {currency}})
		case "plost_get_seo_overview":
			return a.buildSEOOverview(ctx, site, rng, nil)
		case "plost_get_goals":
			totalVis, goals, err := a.computeSiteGoals(ctx, site, rng, nil)
			if err != nil {
				return nil, err
			}
			return map[string]any{"site": siteInfo, "period": period, "totalVisitors": totalVis, "goals": goals}, nil
		case "plost_get_journeys":
			return a.computeSiteJourneys(ctx, site, rng, nil)
		}
		return nil, nil

	case "plost_get_geo_audit":
		a.geoAuditMu.Lock()
		rep := a.loadGEOAudit(ctx, site.ID)
		a.geoAuditMu.Unlock()
		return map[string]any{"site": siteInfo, "report": rep}, nil

	case "plost_get_anomalies":
		return a.detectSiteAnomalies(ctx, site, time.Now())

	case "plost_get_geo_fix":
		return a.buildGEOFixAssets(ctx, site)

	default:
		return nil, failure(400, "unknown tool")
	}
}
