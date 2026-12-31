package plost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	aiChatMaxMessages     = 12
	aiChatMaxRunes        = 2000
	aiChatMaxRounds       = 3
	aiChatMaxToolCalls    = 8
	aiChatMaxToolResultSz = 6000
)

type aiChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type aiChatResponse struct {
	Answer    string   `json:"answer"`
	Model     string   `json:"model"`
	Mode      string   `json:"mode"` // "tool_calling" | "context_fallback"
	ToolsUsed []string `json:"toolsUsed"`
}

type llmFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type llmToolDef struct {
	Type     string         `json:"type"`
	Function llmFunctionDef `json:"function"`
}

type llmToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type llmChatMsg struct {
	Role       string        `json:"role"`
	Content    string        `json:"content"`
	ToolCalls  []llmToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

func aiChatToolDefs() []llmToolDef {
	periodProp := map[string]any{
		"type":        "string",
		"enum":        []string{"today", "yesterday", "24h", "7d", "30d", "all"},
		"description": "Optional period override; defaults to dashboard range.",
	}
	return []llmToolDef{
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_overview",
				Description: "Get current and previous period traffic overview (visitors, visits, pageviews, bounceRate, duration, online).",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_top",
				Description: "Get top analytics rankings for a dimension such as pages, sources, channels, ai_sources, countries, browsers, os, devices, utm_campaign, events.",
				Parameters: map[string]any{
					"type":     "object",
					"required": []string{"dimension"},
					"properties": map[string]any{
						"dimension": map[string]any{"type": "string", "enum": v1TopDimensionNames},
						"period":    periodProp,
						"limit":     map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
					},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_ai_insights",
				Description: "Compare AI engine referrals (ChatGPT, Claude, Perplexity, etc.) against search/social channels and list top AI landing pages.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_ai_bots",
				Description: "Get AI crawler and real-time fetcher hit breakdown, IP verification counts, and top crawled URLs.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_goals_and_journeys",
				Description: "Get configured conversion goals/funnels, top multi-step user journeys, weekly retention cohorts, and AI vs overall 7-day return rates.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_geo_and_seo",
				Description: "Get GEO AI readiness score/issues, search engine organic breakdowns, and top SEO keyword opportunities.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
		{
			Type: "function",
			Function: llmFunctionDef{
				Name:        "get_vitals_revenue_anomalies",
				Description: "Get P75 Core Web Vitals, revenue attribution summary, and active 24h statistical anomalies.",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"period": periodProp},
				},
			},
		},
	}
}

func truncateJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	if len(b) <= aiChatMaxToolResultSz {
		return string(b)
	}
	return string(b[:aiChatMaxToolResultSz-3]) + "..."
}

func (a *App) execAIChatTool(ctx context.Context, site Site, baseRng Range, name, rawArgs string) (string, error) {
	var args map[string]any
	if strings.TrimSpace(rawArgs) != "" {
		_ = json.Unmarshal([]byte(rawArgs), &args)
	}
	rng := baseRng
	if p, ok := args["period"].(string); ok && strings.TrimSpace(p) != "" {
		if parsed, err := parseRange(url.Values{"period": {strings.TrimSpace(p)}}, site.Timezone); err == nil {
			rng = parsed.asOf(time.Now())
		}
	}

	a.mu.RLock()
	defer a.mu.RUnlock()

	switch name {
	case "get_overview":
		ov, err := a.overview(ctx, site.ID, rng, nil)
		if err != nil {
			return "", err
		}
		var prev Overview
		if rng.Period != "all" {
			prev, _ = a.rangeOverview(ctx, site.ID, previousReportRange(rng), nil)
		}
		return truncateJSON(map[string]any{"period": rng.Period, "overview": ov, "previous": prev}), nil

	case "get_top":
		dim, _ := args["dimension"].(string)
		switch dim {
		case "page":
			dim = "pages"
		case "source":
			dim = "sources"
		case "channel":
			dim = "channels"
		case "country":
			dim = "countries"
		case "browser":
			dim = "browsers"
		case "device":
			dim = "devices"
		case "event":
			dim = "events"
		case "language":
			dim = "languages"
		case "screen":
			dim = "screens"
		case "hostname":
			dim = "hostnames"
		}
		if !slices.Contains(v1TopDimensionNames, dim) {
			dim = "pages"
		}
		limit := 10
		if f, ok := args["limit"].(float64); ok && f >= 1 && f <= 20 {
			limit = int(f)
		}
		rows, err := a.topDimensionRows(ctx, site.ID, rng, nil, dim)
		if err != nil {
			return "", err
		}
		if len(rows) > limit {
			rows = rows[:limit]
		}
		return truncateJSON(map[string]any{"period": rng.Period, "dimension": dim, "rows": rows}), nil

	case "get_ai_insights":
		rep, err := a.computeAIInsights(ctx, site, rng, nil)
		if err != nil {
			return "", err
		}
		if len(rep.AILandingPages) > 10 {
			rep.AILandingPages = rep.AILandingPages[:10]
		}
		return truncateJSON(rep), nil

	case "get_ai_bots":
		bots := a.buildAIBotsReport(ctx, site, rng, "")
		if len(bots.ByBot) > 15 {
			bots.ByBot = bots.ByBot[:15]
		}
		if len(bots.ByPage) > 10 {
			bots.ByPage = bots.ByPage[:10]
		}
		bots.Recent = nil
		return truncateJSON(bots), nil

	case "get_goals_and_journeys":
		if !a.plugin("product", site.ID) {
			return "", pluginOff()
		}
		vis, goals, gErr := a.computeSiteGoals(ctx, site, rng, nil)
		if gErr != nil {
			return "", gErr
		}
		jr, jErr := a.computeSiteJourneys(ctx, site, rng, nil)
		if jErr != nil {
			return "", jErr
		}
		if len(jr.TopJourneys) > 8 {
			jr.TopJourneys = jr.TopJourneys[:8]
		}
		return truncateJSON(map[string]any{
			"totalVisitors": vis,
			"goals":         goals,
			"journeys":      jr,
		}), nil

	case "get_geo_and_seo":
		a.geoAuditMu.Lock()
		geo := a.loadGEOAudit(ctx, site.ID)
		a.geoAuditMu.Unlock()
		seo, err := a.buildSEOOverview(ctx, site, rng, nil)
		if err != nil {
			return "", err
		}
		quickWins := seo.Opportunities.QuickWins
		if len(quickWins) > 10 {
			quickWins = quickWins[:10]
		}
		return truncateJSON(map[string]any{
			"geoAudit": geo,
			"seo": map[string]any{
				"connected":      seo.Connected,
				"organicEngines": seo.OrganicEngines,
				"quickWins":      quickWins,
				"duckDuckGo":     seo.DuckDuckGo,
			},
		}), nil

	case "get_vitals_revenue_anomalies":
		vit := a.buildVitalsReport(ctx, site, rng, nil)
		if len(vit.ByPage) > 8 {
			vit.ByPage = vit.ByPage[:8]
		}
		rev, err := a.computeRevenue(ctx, site, rng, nil)
		if err != nil {
			return "", err
		}
		rev.Customers = nil
		rev.Series = nil
		anom, err := a.detectSiteAnomalies(ctx, site, time.Now())
		if err != nil {
			return "", err
		}
		return truncateJSON(map[string]any{
			"vitals":    vit,
			"revenue":   rev,
			"anomalies": anom,
		}), nil

	default:
		return `{"error":"unknown tool"}`, nil
	}
}

func (a *App) doLLMChatRequest(ctx context.Context, c notificationSettings, payload map[string]any) (int, llmChatMsg, error) {
	endpoint := normalizeLLMEndpoint(c.AIBaseURL)
	reqBody, err := json.Marshal(payload)
	if err != nil {
		return 0, llmChatMsg{}, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return 0, llmChatMsg{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.AIAPIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.AIAPIKey)
	}

	client := newSiteHTTPClient(a.outboundAllow)
	if a.aiSummaryHTTP != nil {
		client = a.aiSummaryHTTP
	}
	client.Timeout = 30 * time.Second

	resp, err := client.Do(req)
	if err != nil {
		return 0, llmChatMsg{}, formatLLMTransportError(err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, llmChatMsg{}, formatLLMHTTPError(resp.StatusCode, body)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Role      string          `json:"role"`
				Content   json.RawMessage `json:"content"`
				ToolCalls []llmToolCall   `json:"tool_calls,omitempty"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return resp.StatusCode, llmChatMsg{}, err
	}
	if len(parsed.Choices) == 0 {
		return resp.StatusCode, llmChatMsg{}, fmt.Errorf("AI 未返回有效分析内容")
	}
	rawMsg := parsed.Choices[0].Message
	return resp.StatusCode, llmChatMsg{
		Role:      rawMsg.Role,
		Content:   extractLLMMessageText(rawMsg.Content),
		ToolCalls: rawMsg.ToolCalls,
	}, nil
}

func (a *App) siteAIChatPost(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("ai-chat", a.clientIP(r), 15, time.Minute) {
		return failure(429, "操作过于频繁")
	}

	var in struct {
		Messages []aiChatMessage `json:"messages"`
		Period   string          `json:"period"`
		From     string          `json:"from"`
		To       string          `json:"to"`
		Locale   string          `json:"locale"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if len(in.Messages) == 0 || len(in.Messages) > aiChatMaxMessages {
		return failure(400, "对话消息数量无效")
	}
	for i, m := range in.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			return failure(400, "对话角色无效")
		}
		c := strings.TrimSpace(m.Content)
		if c == "" || utf8.RuneCountInString(c) > aiChatMaxRunes {
			return failure(400, "消息内容为空或过长")
		}
		if i == len(in.Messages)-1 && m.Role != "user" {
			return failure(400, "最后一条消息必须来自用户")
		}
	}

	cfg := a.notificationConfig()
	if !aiConfigured(cfg) {
		return failure(400, "请先在「系统设置 → AI 模型」中开启并配置 AI 接口")
	}

	a.mu.RLock()
	site, siteErr := readSite(r.Context(), a.db, r.PathValue("domain"))
	a.mu.RUnlock()
	if siteErr != nil {
		return failure(404, "网站不存在")
	}

	q := url.Values{"period": {in.Period}}
	if in.Period == "" {
		q.Set("period", "30d")
	}
	if in.From != "" {
		q.Set("from", in.From)
	}
	if in.To != "" {
		q.Set("to", in.To)
	}
	rng, err := parseRange(q, site.Timezone)
	if err != nil {
		return err
	}
	rng = rng.asOf(time.Now())

	langHint := "English"
	if isZhLocale(in.Locale) {
		langHint = "Simplified Chinese"
	}
	systemPrompt := fmt.Sprintf(
		"You are Ask Plost, an embedded analytics copilot for website %s (timezone %s, default dashboard period %s). Reply in %s within 250 words. Call the provided analytics tools whenever you need metrics — never invent numbers or claim metrics you did not observe from tool outputs. Keep byCurrency totals separate. Other revenue metrics apply only to the selected currency. Give concise, actionable analysis.",
		site.Domain, site.Timezone, rng.Period, langHint,
	)

	history := make([]llmChatMsg, 0, len(in.Messages)+1)
	history = append(history, llmChatMsg{Role: "system", Content: systemPrompt})
	for _, m := range in.Messages {
		history = append(history, llmChatMsg{Role: m.Role, Content: strings.TrimSpace(m.Content)})
	}

	toolDefs := aiChatToolDefs()
	toolsUsed := []string{}
	addUsed := func(name string) {
		if !slices.Contains(toolsUsed, name) {
			toolsUsed = append(toolsUsed, name)
		}
	}

	totalCalls := 0
	for round := 0; round < aiChatMaxRounds; round++ {
		payload := map[string]any{
			"model":       cfg.AIModel,
			"messages":    history,
			"tools":       toolDefs,
			"tool_choice": "auto",
			"temperature": 0.2,
			"max_tokens":  700,
		}
		status, msg, llmErr := a.doLLMChatRequest(r.Context(), cfg, payload)
		if llmErr != nil {
			if round == 0 && (status == 400 || status == 404 || status == 422 || status == 501) {
				// Model or gateway does not support OpenAI function-calling tools; degrade cleanly to snapshot context.
				ovJSON, _ := a.execAIChatTool(r.Context(), site, rng, "get_overview", "{}")
				topPagesJSON, _ := a.execAIChatTool(r.Context(), site, rng, "get_top", `{"dimension":"pages","limit":8}`)
				topSourcesJSON, _ := a.execAIChatTool(r.Context(), site, rng, "get_top", `{"dimension":"sources","limit":8}`)
				aiJSON, _ := a.execAIChatTool(r.Context(), site, rng, "get_ai_insights", "{}")
				healthJSON, _ := a.execAIChatTool(r.Context(), site, rng, "get_vitals_revenue_anomalies", "{}")

				fallbackMsgs := make([]llmChatMsg, 0, len(in.Messages)+1)
				fallbackMsgs = append(fallbackMsgs, llmChatMsg{
					Role: "system",
					Content: systemPrompt + "\n\nVerified analytics snapshot:\n" +
						"Overview: " + ovJSON + "\n" +
						"Top Pages: " + topPagesJSON + "\n" +
						"Top Sources: " + topSourcesJSON + "\n" +
						"AI Insights: " + aiJSON + "\n" +
						"Vitals/Revenue/Anomalies: " + healthJSON,
				})
				for _, m := range in.Messages {
					fallbackMsgs = append(fallbackMsgs, llmChatMsg{Role: m.Role, Content: strings.TrimSpace(m.Content)})
				}
				_, fbMsg, fbErr := a.doLLMChatRequest(r.Context(), cfg, map[string]any{
					"model":       cfg.AIModel,
					"messages":    fallbackMsgs,
					"temperature": 0.2,
					"max_tokens":  700,
				})
				if fbErr != nil || strings.TrimSpace(fbMsg.Content) == "" {
					if fbErr != nil {
						return failure(502, fbErr.Error())
					}
					return failure(502, "AI 未返回有效分析内容")
				}
				return jsonResponse(w, aiChatResponse{
					Answer:    strings.TrimSpace(fbMsg.Content),
					Model:     cfg.AIModel,
					Mode:      "context_fallback",
					ToolsUsed: []string{"get_overview", "get_top", "get_ai_insights", "get_vitals_revenue_anomalies"},
				})
			}
			return failure(502, llmErr.Error())
		}

		if len(msg.ToolCalls) == 0 {
			ans := strings.TrimSpace(msg.Content)
			if ans == "" {
				return failure(502, "AI 未返回有效分析内容")
			}
			return jsonResponse(w, aiChatResponse{
				Answer:    ans,
				Model:     cfg.AIModel,
				Mode:      "tool_calling",
				ToolsUsed: toolsUsed,
			})
		}

		history = append(history, llmChatMsg{
			Role:      "assistant",
			Content:   msg.Content,
			ToolCalls: msg.ToolCalls,
		})
		for _, tc := range msg.ToolCalls {
			if totalCalls >= aiChatMaxToolCalls {
				history = append(history, llmChatMsg{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    `{"error":"tool call limit reached; answer with collected data"}`,
				})
				continue
			}
			totalCalls++
			out, execErr := a.execAIChatTool(r.Context(), site, rng, tc.Function.Name, tc.Function.Arguments)
			if execErr != nil {
				out = truncateJSON(map[string]string{"error": execErr.Error()})
			} else {
				addUsed(tc.Function.Name)
			}
			history = append(history, llmChatMsg{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Function.Name,
				Content:    out,
			})
		}
	}

	// Final synthesis pass after reaching tool-calling rounds limit.
	_, finalMsg, finalErr := a.doLLMChatRequest(r.Context(), cfg, map[string]any{
		"model":       cfg.AIModel,
		"messages":    history,
		"temperature": 0.2,
		"max_tokens":  700,
	})
	if finalErr != nil {
		return failure(502, finalErr.Error())
	}
	ans := strings.TrimSpace(finalMsg.Content)
	if ans == "" {
		return failure(502, "AI 未返回有效分析内容")
	}
	return jsonResponse(w, aiChatResponse{
		Answer:    ans,
		Model:     cfg.AIModel,
		Mode:      "tool_calling",
		ToolsUsed: toolsUsed,
	})
}
