package plost

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

type aiSummaryHighlight struct {
	Tone string `json:"tone"` // "good" | "warn" | "info"
	Text string `json:"text"`
}

type aiSummaryResult struct {
	Mode       string               `json:"mode"` // "builtin" | "llm"
	Model      string               `json:"model,omitempty"`
	Summary    string               `json:"summary"`
	Highlights []aiSummaryHighlight `json:"highlights"`
}

func isZhLocale(loc string) bool {
	return strings.HasPrefix(strings.ToLower(loc), "zh")
}

func buildBuiltinInsights(domain, period, locale string, ov, prev Overview, ai aiInsightsReport, bots aiBotReport, geo *geoAuditReport, vit vitalsReport, rev revenueReport) aiSummaryResult {
	zh := isZhLocale(locale)
	var hl []aiSummaryHighlight

	// 1. Traffic delta highlight
	if prev.Visitors > 0 && period != "all" {
		pct := (float64(ov.Visitors) - float64(prev.Visitors)) / float64(prev.Visitors) * 100
		if pct >= 15 {
			hl = append(hl, aiSummaryHighlight{
				Tone: "good",
				Text: func() string {
					if zh {
						return fmt.Sprintf("访客规模明显增长：共 %d 名访客，较上一周期提升 %.1f%%。", ov.Visitors, pct)
					}
					return fmt.Sprintf("Strong growth: %d visitors (+%.1f%% vs previous period).", ov.Visitors, pct)
				}(),
			})
		} else if pct <= -15 {
			hl = append(hl, aiSummaryHighlight{
				Tone: "warn",
				Text: func() string {
					if zh {
						return fmt.Sprintf("流量较上期回落 %.1f%%（当前 %d 访客），建议检查高占比来源页变化。", -pct, ov.Visitors)
					}
					return fmt.Sprintf("Traffic declined %.1f%% (%d visitors vs %d prior); check top landing channels.", -pct, ov.Visitors, prev.Visitors)
				}(),
			})
		}
	}

	// 2. AI traffic conversion highlight
	if ai.Summary.AIVisitors > 0 {
		tone := "info"
		if ai.Summary.AIConversionRate > ai.Summary.OverallConversionRate {
			tone = "good"
		}
		topSrc := ""
		if len(ai.AISources) > 0 {
			topSrc = ai.AISources[0].Name
		}
		hl = append(hl, aiSummaryHighlight{
			Tone: tone,
			Text: func() string {
				if zh {
					return fmt.Sprintf("AI 引擎带来 %d 名访客（占 %.1f%%），转化率 %.1f%%（全站 %.1f%%），主力入口为 %s。", ai.Summary.AIVisitors, ai.Summary.AISharePct, ai.Summary.AIConversionRate, ai.Summary.OverallConversionRate, topSrc)
				}
				return fmt.Sprintf("AI engines drove %d visitors (%.1f%% share) at %.1f%% conversion vs %.1f%% overall; top source: %s.", ai.Summary.AIVisitors, ai.Summary.AISharePct, ai.Summary.AIConversionRate, ai.Summary.OverallConversionRate, topSrc)
			}(),
		})
	} else {
		hl = append(hl, aiSummaryHighlight{
			Tone: "info",
			Text: func() string {
				if zh {
					return "本期暂未收到来自 ChatGPT / Perplexity / Claude 等 AI 引擎的引荐点击，可在 GEO 体检检查索引开放情况。"
				}
				return "No AI referral visits in this range yet; review GEO readiness and /llms.txt coverage."
			}(),
		})
	}

	// 3. AI crawler activity
	if bots.TotalHits > 0 {
		hl = append(hl, aiSummaryHighlight{
			Tone: "info",
			Text: func() string {
				if zh {
					return fmt.Sprintf("检测到 %d 次 AI 爬虫/Agent 抓取（其中 %d 次通过真实 IP 核验）。", bots.TotalHits, bots.VerifiedHits)
				}
				return fmt.Sprintf("Recorded %d AI bot hits (%d IP-verified across crawlers & search fetchers).", bots.TotalHits, bots.VerifiedHits)
			}(),
		})
	}

	// 4. GEO readiness
	if geo != nil {
		tone := "good"
		if geo.Score < 70 {
			tone = "warn"
		}
		hl = append(hl, aiSummaryHighlight{
			Tone: tone,
			Text: func() string {
				if zh {
					return fmt.Sprintf("GEO AI 可读性评分为 %d/100（/llms.txt：%s，结构化标签：%d 类）。", geo.Score, map[bool]string{true: "已部署", false: "缺失"}[geo.LlmsTxt.Found], len(geo.Homepage.SchemaTypes))
				}
				return fmt.Sprintf("GEO readiness score: %d/100 (/llms.txt: %v, JSON-LD types: %d).", geo.Score, geo.LlmsTxt.Found, len(geo.Homepage.SchemaTypes))
			}(),
		})
	}

	// 5. Core Web Vitals
	if vit.Samples > 0 && vit.LCP.P75 != nil {
		tone := "good"
		if vit.LCP.Status == "poor" || vit.INP.Status == "poor" || vit.CLS.Status == "poor" {
			tone = "warn"
		}
		hl = append(hl, aiSummaryHighlight{
			Tone: tone,
			Text: func() string {
				if zh {
					return fmt.Sprintf("真实用户性能 P75（%d 样本）：LCP %.0fms（%s）。", vit.Samples, *vit.LCP.P75, vit.LCP.Status)
				}
				return fmt.Sprintf("Real-user P75 across %d samples: LCP %.0fms (%s).", vit.Samples, *vit.LCP.P75, vit.LCP.Status)
			}(),
		})
	}

	// 6. Revenue attribution
	if len(rev.ByCurrency) > 1 {
		parts := make([]string, 0, len(rev.ByCurrency))
		for _, c := range rev.ByCurrency {
			if zh {
				parts = append(parts, fmt.Sprintf("%.2f %s（%d 笔）", c.TotalRevenue, c.Currency, c.Orders))
			} else {
				parts = append(parts, fmt.Sprintf("%.2f %s (%d orders)", c.TotalRevenue, c.Currency, c.Orders))
			}
		}
		text := "Revenue by currency · " + strings.Join(parts, ", ")
		if zh {
			text = "分币种收入 · " + strings.Join(parts, "，")
		}
		hl = append(hl, aiSummaryHighlight{Tone: "good", Text: text})
	} else if rev.Orders > 0 {
		hl = append(hl, aiSummaryHighlight{
			Tone: "good",
			Text: func() string {
				if zh {
					return fmt.Sprintf("收入归因记录 %d 笔交易共 %.2f %s，单访客价值（RPV）%.2f %s。", rev.Orders, rev.TotalRevenue, rev.Currency, rev.RPV, rev.Currency)
				}
				return fmt.Sprintf("Revenue attribution logged %d orders totaling %.2f %s (RPV: %.2f %s).", rev.Orders, rev.TotalRevenue, rev.Currency, rev.RPV, rev.Currency)
			}(),
		})
	}

	summary := ""
	if zh {
		summary = fmt.Sprintf("%s 本期共有 %d 访客、%d 次浏览（跳出率 %.1f%%），AI 流量占比 %.1f%%，AI 渠道转化率 %.1f%%。", domain, ov.Visitors, ov.Pageviews, ov.BounceRate, ai.Summary.AISharePct, ai.Summary.AIConversionRate)
	} else {
		summary = fmt.Sprintf("%s served %d visitors (%d pageviews, %.1f%% bounce). AI referrals represent %.1f%% of visitors at %.1f%% conversion.", domain, ov.Visitors, ov.Pageviews, ov.BounceRate, ai.Summary.AISharePct, ai.Summary.AIConversionRate)
	}
	return aiSummaryResult{
		Mode:       "builtin",
		Summary:    summary,
		Highlights: hl,
	}
}

func aiConfigured(c notificationSettings) bool {
	return c.AIEnabled && strings.TrimSpace(c.AIBaseURL) != "" && strings.TrimSpace(c.AIModel) != ""
}

func normalizeLLMEndpoint(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(strings.ToLower(trimmed), "/chat/completions") {
		return trimmed
	}
	return trimmed + "/chat/completions"
}

func truncateRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	runes := []rune(s)
	return string(runes[:max]) + "…"
}

func extractLLMMessageText(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var buf strings.Builder
		for _, p := range parts {
			if strings.TrimSpace(p.Text) != "" {
				if buf.Len() > 0 {
					buf.WriteByte('\n')
				}
				buf.WriteString(strings.TrimSpace(p.Text))
			}
		}
		return strings.TrimSpace(buf.String())
	}
	return ""
}

func formatLLMHTTPError(status int, body []byte) error {
	var upstream struct {
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	msg := ""
	if json.Unmarshal(body, &upstream) == nil {
		if upstream.Error != nil && strings.TrimSpace(upstream.Error.Message) != "" {
			msg = truncateRunes(upstream.Error.Message, 180)
		} else if strings.TrimSpace(upstream.Message) != "" {
			msg = truncateRunes(upstream.Message, 180)
		}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if msg == "" {
			msg = "请检查 API Key 权限"
		}
		return fmt.Errorf("AI 接口认证失败（%d）：%s", status, msg)
	case http.StatusNotFound:
		if msg == "" {
			msg = "请确认 Base URL 含 /v1 且模型名正确"
		}
		return fmt.Errorf("AI 接口路径或模型不存在（404）：%s", msg)
	case http.StatusTooManyRequests:
		if msg == "" {
			msg = "请稍后重试或检查配额"
		}
		return fmt.Errorf("AI 接口限流或余额不足（429）：%s", msg)
	case http.StatusBadRequest:
		if msg == "" {
			msg = "请检查模型名与参数格式"
		}
		return fmt.Errorf("AI 接口拒绝请求（400）：%s", msg)
	default:
		if msg != "" {
			return fmt.Errorf("AI 接口返回异常（%d）：%s", status, msg)
		}
		return fmt.Errorf("AI 接口返回异常（%d）", status)
	}
}

func formatLLMTransportError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("连接 AI 接口超时，请检查网络或更换响应更快的模型")
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "timeout") || strings.Contains(low, "deadline") {
		return errors.New("连接 AI 接口超时，请检查网络或更换响应更快的模型")
	}
	if strings.Contains(low, "private") || strings.Contains(low, "loopback") || strings.Contains(low, "refused") || strings.Contains(low, "outbound") {
		return errors.New("无法连接该 AI 地址（内网/本机地址需通过 -allow-outbound 放行，或检查网络连通性）")
	}
	return fmt.Errorf("连接 AI 接口失败：%s", short(err.Error(), 160))
}

func (a *App) callConfiguredLLM(ctx context.Context, c notificationSettings, systemPrompt, userPrompt string) (string, error) {
	if !aiConfigured(c) {
		return "", errors.New("ai disabled")
	}
	endpoint := normalizeLLMEndpoint(c.AIBaseURL)
	client := newSiteHTTPClient(a.outboundAllow)
	if a.aiSummaryHTTP != nil {
		client = a.aiSummaryHTTP
	}
	client.Timeout = 35 * time.Second

	doCall := func(useCompletionTokens bool) (int, []byte, string, error) {
		payload := map[string]any{
			"model": c.AIModel,
			"messages": []map[string]string{
				{"role": "system", "content": systemPrompt},
				{"role": "user", "content": userPrompt},
			},
		}
		if useCompletionTokens {
			payload["max_completion_tokens"] = 1200
		} else {
			payload["temperature"] = 0.3
			payload["max_tokens"] = 1200
		}
		reqBody, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(reqBody))
		if err != nil {
			return 0, nil, "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.AIAPIKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.AIAPIKey)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, "", formatLLMTransportError(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return resp.StatusCode, body, "", formatLLMHTTPError(resp.StatusCode, body)
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content json.RawMessage `json:"content"`
				} `json:"message"`
			} `json:"choices"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return resp.StatusCode, body, "", errors.New("AI 返回了无法解析的 JSON 响应")
		}
		if len(parsed.Choices) == 0 {
			return resp.StatusCode, body, "", errors.New("AI 未返回有效生成内容")
		}
		text := extractLLMMessageText(parsed.Choices[0].Message.Content)
		if text == "" {
			return resp.StatusCode, body, "", errors.New("AI 未返回有效生成内容")
		}
		return resp.StatusCode, body, text, nil
	}

	status, body, text, err := doCall(false)
	if err != nil && status == http.StatusBadRequest {
		low := strings.ToLower(string(body))
		if strings.Contains(low, "max_tokens") || strings.Contains(low, "max_completion_tokens") || strings.Contains(low, "temperature") {
			_, _, retryText, retryErr := doCall(true)
			return retryText, retryErr
		}
	}
	return text, err
}

func (a *App) generateDigestInsight(ctx context.Context, c notificationSettings, digestBody string) string {
	if !c.AIEnabled {
		return ""
	}
	subCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	out, err := a.callConfiguredLLM(
		subCtx,
		c,
		"You are an analytics assistant for Plost. Summarize key trends and one actionable recommendation in 2 concise sentences.",
		digestBody,
	)
	if err != nil {
		return ""
	}
	return out
}

func (a *App) siteAISummaryPost(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("ai-summary", a.clientIP(r), 12, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	var in struct {
		Period string `json:"period"`
		From   string `json:"from"`
		To     string `json:"to"`
		Locale string `json:"locale"`
		Mode   string `json:"mode"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	cfg := a.notificationConfig()
	if mode == "llm" && !aiConfigured(cfg) {
		return failure(400, "请先在「系统设置 → AI 模型」中开启并配置 AI 接口")
	}

	var s Site
	var rng Range
	var ov, prev Overview
	var ai aiInsightsReport
	var bots aiBotReport
	var geo *geoAuditReport
	var vit vitalsReport
	var rev revenueReport

	a.mu.RLock()
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err == nil {
		q := url.Values{"period": {in.Period}}
		if in.Period == "" {
			q.Set("period", "7d")
		}
		if in.From != "" {
			q.Set("from", in.From)
		}
		if in.To != "" {
			q.Set("to", in.To)
		}
		rng, err = parseRange(q, s.Timezone)
		if err == nil {
			rng = rng.asOf(time.Now())
			err = parallel(r.Context(),
				func(ctx context.Context) (err error) { ov, err = a.overview(ctx, s.ID, rng, nil); return },
				func(ctx context.Context) (err error) {
					if rng.Period != "all" {
						prev, err = a.rangeOverview(ctx, s.ID, previousReportRange(rng), nil)
					}
					return
				},
				func(ctx context.Context) (err error) { ai, err = a.computeAIInsights(ctx, s, rng, nil); return },
				func(ctx context.Context) error { bots = a.buildAIBotsReport(ctx, s, rng, ""); return nil },
				func(ctx context.Context) error {
					a.geoAuditMu.Lock()
					geo = a.loadGEOAudit(ctx, s.ID)
					a.geoAuditMu.Unlock()
					return nil
				},
				func(ctx context.Context) error { vit = a.buildVitalsReport(ctx, s, rng, nil); return nil },
				func(ctx context.Context) (err error) { rev, err = a.computeRevenue(ctx, s, rng, nil); return },
			)
		}
	}
	a.mu.RUnlock()
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return failure(404, "网站不存在")
		}
		return err
	}

	res := buildBuiltinInsights(s.Domain, rng.Period, in.Locale, ov, prev, ai, bots, geo, vit, rev)
	if mode != "builtin" && aiConfigured(cfg) {
		rev.Customers = nil
		rev.Series = nil
		metricsJSON, _ := json.Marshal(map[string]any{
			"domain":     s.Domain,
			"period":     rng.Period,
			"overview":   ov,
			"previous":   prev,
			"aiInsights": ai.Summary,
			"aiBots":     bots.TotalHits,
			"geoScore": func() int {
				if geo != nil {
					return geo.Score
				}
				return -1
			}(),
			"vitals":  vit.LCP,
			"revenue": rev,
		})
		langHint := "English"
		if isZhLocale(in.Locale) {
			langHint = "Simplified Chinese"
		}
		text, llmErr := a.callConfiguredLLM(
			r.Context(),
			cfg,
			"You are an analytics copilot inside Plost. Reply in "+langHint+" within 120 words, focusing on actionable traffic, AI search/crawler readiness, performance, and revenue takeaways from these aggregated metrics. Keep byCurrency totals separate. Other revenue metrics apply only to the selected currency.",
			string(metricsJSON),
		)
		if llmErr != nil {
			if mode == "llm" {
				return failure(502, llmErr.Error())
			}
		} else if strings.TrimSpace(text) == "" {
			if mode == "llm" {
				return failure(502, "AI 未返回有效分析内容")
			}
		} else {
			res.Mode = "llm"
			res.Model = cfg.AIModel
			res.Summary = text
		}
	}
	return jsonResponse(w, res)
}
