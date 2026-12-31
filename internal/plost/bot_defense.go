package plost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type botVerdict struct {
	Bot      string `json:"bot"`
	Vendor   string `json:"vendor"`
	Category string `json:"category"`
	Hits     int64  `json:"hits"`
	Verified int64  `json:"verified"`
	Spoof    int64  `json:"spoof"`
	Risk     string `json:"risk"`   // "high" | "medium" | "low"
	Action   string `json:"action"` // "block" | "allow" | "rate_limit"
	Reason   string `json:"reason"`
}

type botAnomaly struct {
	Kind            string `json:"kind"` // "404_scan" | "burst_cluster" | "headless_env"
	Title           string `json:"title"`
	Detail          string `json:"detail"`
	Count           int64  `json:"count"`
	SamplePath      string `json:"samplePath,omitempty"`
	SuggestedAction string `json:"suggestedAction"` // "block" | "rate_limit"
}

type botBlockSnippets struct {
	RobotsTxt     string `json:"robotsTxt"`
	Nginx         string `json:"nginx"`
	CloudflareWaf string `json:"cloudflareWaf"`
	Caddy         string `json:"caddy"`
	Apache        string `json:"apache"`
}

type botAnalysisResponse struct {
	Mode             string           `json:"mode"` // "builtin" | "llm"
	Model            string           `json:"model,omitempty"`
	LLMError         string           `json:"llmError,omitempty"`
	Domain           string           `json:"domain"`
	Summary          string           `json:"summary"`
	ExtraAdvice      string           `json:"extraAdvice,omitempty"`
	Verdicts         []botVerdict     `json:"verdicts"`
	Anomalies        []botAnomaly     `json:"anomalies"`
	RecommendedBlock []string         `json:"recommendedBlock"`
	RecommendedAllow []string         `json:"recommendedAllow"`
	ScanPaths        []string         `json:"scanPaths"`
	AgentPrompt      string           `json:"agentPrompt"`
	Snippets         botBlockSnippets `json:"snippets"`
}

func (a *App) scanBotAnomalies(ctx context.Context, site Site, rng Range, locale string) ([]botAnomaly, []string) {
	zh := isZhLocale(locale)
	w, args := where(site.ID, rng, nil)
	var anomalies []botAnomaly
	var scanPaths []string

	// 1. Repeated 404 vulnerability / scanner probing paths.
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT pathname, count(*) AS cnt FROM events_v2 WHERE "+w+" AND name='404' AND pathname<>'' GROUP BY pathname HAVING cnt>=2 ORDER BY cnt DESC LIMIT 8",
		args...,
	)
	if err == nil {
		for rows.Next() {
			var p string
			var cnt int64
			if rows.Scan(&p, &cnt) == nil && p != "" {
				scanPaths = append(scanPaths, p)
				title := fmt.Sprintf("High-frequency 404 probe: %s", p)
				detail := fmt.Sprintf("%d requests hit missing path %s in selected range.", cnt, p)
				if zh {
					title = fmt.Sprintf("高频 404 探测路径：%s", p)
					detail = fmt.Sprintf("统计周期内命中 %d 次缺失路径，疑似漏洞扫描或死链脚本探测。", cnt)
				}
				anomalies = append(anomalies, botAnomaly{
					Kind:            "404_scan",
					Title:           title,
					Detail:          detail,
					Count:           cnt,
					SamplePath:      p,
					SuggestedAction: "block",
				})
			}
		}
		rows.Close()
	}

	// 2. High-frequency non-converting visitor clusters (aggregated fingerprint, zero PII).
	burstRows, err := a.rdb.QueryContext(ctx,
		"SELECT browser, os, country_code, count(*) AS hits, SUM(CASE WHEN name<>'pageview' AND name<>'404' AND name<>'Outbound Link: Click' AND name<>'Scroll Depth' THEN 1 ELSE 0 END) AS convs FROM events_v2 WHERE "+w+" GROUP BY "+visitorSQL+", browser, os, country_code HAVING hits>=25 AND convs=0 ORDER BY hits DESC LIMIT 5",
		args...,
	)
	if err == nil {
		for burstRows.Next() {
			var br, osName, cc string
			var hits, convs int64
			if burstRows.Scan(&br, &osName, &cc, &hits, &convs) == nil {
				title := fmt.Sprintf("Automated burst session (%s / %s · %s)", br, osName, cc)
				detail := fmt.Sprintf("%d hits from a single non-converting fingerprint — consider rate-limiting.", hits)
				if zh {
					title = fmt.Sprintf("高频零转化异常集群（%s / %s · %s）", br, osName, cc)
					detail = fmt.Sprintf("单会话/指纹短时发起 %d 次请求且零转化，建议启用限流或质询。", hits)
				}
				anomalies = append(anomalies, botAnomaly{
					Kind:            "burst_cluster",
					Title:           title,
					Detail:          detail,
					Count:           hits,
					SuggestedAction: "rate_limit",
				})
			}
		}
		burstRows.Close()
	}

	// 3. Missing browser environment signals (empty screen or empty language).
	var emptyEnvHits int64
	_ = a.rdb.QueryRowContext(ctx,
		"SELECT count(*) FROM events_v2 WHERE "+w+" AND name='pageview' AND (screen='' OR language='')",
		args...,
	).Scan(&emptyEnvHits)
	if emptyEnvHits >= 10 {
		title := "Requests missing screen/language signals"
		detail := fmt.Sprintf("%d pageviews lack normal browser screen or language attributes.", emptyEnvHits)
		if zh {
			title = "缺少屏幕分辨率/语言指纹的疑似脚本访问"
			detail = fmt.Sprintf("发现 %d 次浏览缺失常规浏览器分辨率或语言信息，疑似无头抓取脚本。", emptyEnvHits)
		}
		anomalies = append(anomalies, botAnomaly{
			Kind:            "headless_env",
			Title:           title,
			Detail:          detail,
			Count:           emptyEnvHits,
			SuggestedAction: "rate_limit",
		})
	}

	if anomalies == nil {
		anomalies = []botAnomaly{}
	}
	if scanPaths == nil {
		scanPaths = []string{}
	}
	return anomalies, scanPaths
}

func buildBuiltinBotAnalysis(domain string, rep aiBotReport, anomalies []botAnomaly, scanPaths []string, locale string) botAnalysisResponse {
	zh := isZhLocale(locale)
	verdicts := make([]botVerdict, 0, len(rep.ByBot))
	var blockBots, allowBots []string

	for _, b := range rep.ByBot {
		risk, action, reason := "medium", "block", ""
		switch {
		case b.Spoof > 0 && b.Spoof >= b.Verified:
			risk, action = "high", "block"
			if zh {
				reason = fmt.Sprintf("检测到 %d 次伪装 UA 访问（来源 IP 不在官方公开网段内），强烈建议直接拦截。", b.Spoof)
			} else {
				reason = fmt.Sprintf("Detected %d spoofed requests outside official IP ranges; recommend blocking immediately.", b.Spoof)
			}
		case b.Category == "scraper":
			risk, action = "high", "block"
			if zh {
				reason = "非搜索收录类采集/自动化脚本，不带来真实用户引荐且消耗源站带宽与算力。"
			} else {
				reason = "Commercial scraper or automation client consuming bandwidth without referral value."
			}
		case b.Category == "training":
			risk, action = "medium", "block"
			if zh {
				reason = "大模型语料训练爬虫，若不希望内容免费用于模型训练且不带来即时搜索跳转，建议拦截。"
			} else {
				reason = "LLM training crawler; block unless you explicitly opt in to pre-training ingestion."
			}
		case b.Category == "search" || b.Category == "user":
			risk, action = "low", "allow"
			if zh {
				reason = "实时 AI 搜索索引或用户主动对话抓取，可为站点带来高转化 AI 引荐流量，建议放行。"
			} else {
				reason = "Real-time search indexer or user-triggered assistant fetcher that drives referral clicks; keep allowed."
			}
		default:
			risk, action = "medium", "rate_limit"
			if zh {
				reason = "常规或未分类自动化抓取，建议结合频率进行限流观察。"
			} else {
				reason = "Unclassified automated crawler; apply conservative rate limiting."
			}
		}
		if b.Spoof > 0 && action == "allow" {
			// Still warn when search/user UA has spoofs, while preserving verified official bots in allow list.
			risk = "medium"
			if zh {
				reason += fmt.Sprintf("（注：其中 %d 次未通过官方 IP 核验，可针对非官方 IP 开启质询）", b.Spoof)
			} else {
				reason += fmt.Sprintf(" (Note: %d unverified/spoofed hits should be challenged when IP does not match.)", b.Spoof)
			}
		}

		verdicts = append(verdicts, botVerdict{
			Bot:      b.Bot,
			Vendor:   b.Vendor,
			Category: b.Category,
			Hits:     b.Hits,
			Verified: b.Verified,
			Spoof:    b.Spoof,
			Risk:     risk,
			Action:   action,
			Reason:   reason,
		})
		if action == "block" {
			blockBots = append(blockBots, b.Bot)
		} else if action == "allow" {
			allowBots = append(allowBots, b.Bot)
		}
	}

	var summary string
	if zh {
		summary = fmt.Sprintf("共评估 %d 类自动化爬虫/脚本（总抓取 %d 次，其中伪装存疑 %d 次）及 %d 项行为异常；建议拦截 %d 类爬虫，保留 %d 类高价值 AI 搜索/对话入口。",
			len(verdicts), rep.TotalHits, rep.SpoofHits, len(anomalies), len(blockBots), len(allowBots))
	} else {
		summary = fmt.Sprintf("Evaluated %d crawler signatures (%d total hits, %d suspected spoofs) and %d behavioral anomalies; recommend blocking %d bots while keeping %d search/assistant fetchers allowed.",
			len(verdicts), rep.TotalHits, rep.SpoofHits, len(anomalies), len(blockBots), len(allowBots))
	}

	return botAnalysisResponse{
		Mode:             "builtin",
		Domain:           domain,
		Summary:          summary,
		Verdicts:         verdicts,
		Anomalies:        anomalies,
		RecommendedBlock: blockBots,
		RecommendedAllow: allowBots,
		ScanPaths:        scanPaths,
	}
}

func sanitizeUAAlternation(bots []string) string {
	cleaned := make([]string, 0, len(bots))
	for _, b := range bots {
		s := strings.TrimSpace(b)
		if s == "" || slices.Contains(cleaned, s) {
			continue
		}
		cleaned = append(cleaned, regexp.QuoteMeta(s))
	}
	if len(cleaned) == 0 {
		return "GPTBot|ClaudeBot|CCBot|Bytespider|AhrefsBot|SemrushBot"
	}
	return strings.Join(cleaned, "|")
}

func buildBlockSnippets(domain string, blockBots, scanPaths []string) botBlockSnippets {
	effectiveBots := blockBots
	if len(effectiveBots) == 0 {
		effectiveBots = []string{"GPTBot", "ClaudeBot", "CCBot", "Bytespider", "AhrefsBot", "SemrushBot"}
	}
	uaPattern := sanitizeUAAlternation(effectiveBots)

	// 1. robots.txt
	var robotsLines []string
	robotsLines = append(robotsLines, "# Added by Plost Crawler Defense")
	for _, b := range effectiveBots {
		robotsLines = append(robotsLines, "User-agent: "+b, "Disallow: /", "")
	}

	// 2. Nginx
	var scanLocation string
	if len(scanPaths) > 0 {
		escaped := make([]string, 0, len(scanPaths))
		for _, p := range scanPaths {
			escaped = append(escaped, regexp.QuoteMeta(p))
		}
		scanLocation = fmt.Sprintf("\n# Block repeated 404 probe paths\nlocation ~* \"^(%s)$\" {\n    return 444;\n}\n", strings.Join(escaped, "|"))
	}
	nginx := fmt.Sprintf("# Place inside server { ... } for %s\nif ($http_user_agent ~* \"(%s)\") {\n    return 403;\n}\n%s",
		domain, uaPattern, strings.TrimPrefix(scanLocation, "\n"))

	// 3. Cloudflare WAF custom expression
	cfParts := make([]string, 0, len(effectiveBots))
	for _, b := range effectiveBots {
		escaped := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(b)), `"`, "")
		if escaped != "" {
			cfParts = append(cfParts, fmt.Sprintf(`lower(http.user_agent) contains "%s"`, escaped))
		}
	}
	cfExpr := "(" + strings.Join(cfParts, " or ") + ")"
	if len(scanPaths) > 0 {
		quotedPaths := make([]string, 0, len(scanPaths))
		for _, p := range scanPaths {
			quotedPaths = append(quotedPaths, `"`+strings.ReplaceAll(p, `"`, "")+`"`)
		}
		cfExpr += "\nor (http.request.uri.path in {" + strings.Join(quotedPaths, " ") + "})"
	}

	// 4. Caddy
	caddy := fmt.Sprintf("%s {\n    @blocked_bots header_regexp User-Agent (?i)(%s)\n    respond @blocked_bots 403\n}",
		domain, uaPattern)

	// 5. Apache (.htaccess)
	apache := fmt.Sprintf("<IfModule mod_rewrite.c>\nRewriteEngine On\nRewriteCond %%{HTTP_USER_AGENT} (%s) [NC]\nRewriteRule .* - [F,L]\n</IfModule>",
		uaPattern)

	return botBlockSnippets{
		RobotsTxt:     strings.Join(robotsLines, "\n"),
		Nginx:         strings.TrimSpace(nginx),
		CloudflareWaf: strings.TrimSpace(cfExpr),
		Caddy:         strings.TrimSpace(caddy),
		Apache:        strings.TrimSpace(apache),
	}
}

func buildAgentBlockPrompt(domain, target string, blockBots, allowBots, scanPaths []string, sn botBlockSnippets, zh bool) string {
	blockList := strings.Join(blockBots, ", ")
	if blockList == "" {
		blockList = "GPTBot, ClaudeBot, CCBot, Bytespider, AhrefsBot, SemrushBot"
	}
	allowList := strings.Join(allowBots, ", ")
	if allowList == "" {
		allowList = "OAI-SearchBot, ChatGPT-User, PerplexityBot, Googlebot, Bingbot, DuckDuckBot"
	}
	scanList := strings.Join(scanPaths, ", ")

	targetSnippet := sn.Nginx
	targetName := "Nginx / Caddy / Cloudflare WAF (先自动检查当前站点使用哪种方案)"
	switch target {
	case "nginx":
		targetName, targetSnippet = "Nginx", sn.Nginx
	case "cloudflare":
		targetName, targetSnippet = "Cloudflare WAF 自定义规则", sn.CloudflareWaf
	case "caddy":
		targetName, targetSnippet = "Caddy", sn.Caddy
	case "apache":
		targetName, targetSnippet = "Apache (.htaccess)", sn.Apache
	}

	if zh {
		scanSection := ""
		if scanList != "" {
			scanSection = "\n- 同时封禁以下高频 404 恶意探测路径（直接返回 403/444）：" + scanList
		}
		return fmt.Sprintf(`请帮我为站点 %s 配置自动化爬虫与异常请求拦截规则（执行环境：%s）：

1. 修改任何配置前，请先查看当前服务器 Web 服务配置或边缘规则，并自动做好原配置备份。
2. 需要拦截的用户代理 / 爬虫名单：
   %s%s
3. 请务必**保留放行**以下真实搜索或 AI 实时引用爬虫（不要误杀 SEO 与 AI 推荐流量）：
   %s
4. 参考配置模板：
%s

5. 应用修改后先执行配置语法校验并平滑重载服务，最后分别用正常浏览器 UA、放行爬虫 UA 和被拦截爬虫 UA 执行 curl -I 验证返回状态码（正常/放行应为 200，被拦截应为 403/444）。`,
			domain, targetName, blockList, scanSection, allowList, targetSnippet)
	}

	scanSection := ""
	if scanList != "" {
		scanSection = "\n- Also block these repeated 404 probe paths with 403/444: " + scanList
	}
	return fmt.Sprintf(`Please configure automated crawler and scanner blocking rules for %s (target: %s):

1. Inspect my current web server / edge WAF configuration first and create a backup before making any edits.
2. Block these identified crawlers / scrapers:
   %s%s
3. Explicitly KEEP these high-value search & real-time AI assistant bots ALLOWED (do not harm SEO or AI referral traffic):
   %s
4. Reference rule snippet:
%s

5. Validate syntax, reload safely, and verify with curl -I tests using both an allowed bot UA (expect 200) and a blocked bot UA (expect 403/444).`,
		domain, target, blockList, scanSection, allowList, targetSnippet)
}

func extractJSONObject(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```JSON")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)
	if start := strings.IndexByte(s, '{'); start >= 0 {
		if end := strings.LastIndexByte(s, '}'); end > start {
			return s[start : end+1]
		}
	}
	return s
}

func (a *App) siteBotsAnalyzePost(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("bot-analyze", a.clientIP(r), 10, time.Minute) {
		return failure(429, "分析请求过于频繁，请稍后再试")
	}
	var in struct {
		Period string `json:"period"`
		From   string `json:"from"`
		To     string `json:"to"`
		Target string `json:"target"`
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

	a.mu.RLock()
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	var rep aiBotReport
	var anomalies []botAnomaly
	var scanPaths []string
	if err == nil {
		q := url.Values{"period": {firstNonEmpty(in.Period, "7d")}}
		if in.From != "" {
			q.Set("from", in.From)
		}
		if in.To != "" {
			q.Set("to", in.To)
		}
		var rng Range
		rng, err = parseRange(q, s.Timezone)
		if err == nil {
			rng = rng.asOf(time.Now())
			rep = a.buildAIBotsReport(r.Context(), s, rng, "")
			anomalies, scanPaths = a.scanBotAnomalies(r.Context(), s, rng, in.Locale)
		}
	}
	a.mu.RUnlock()
	if err != nil {
		if strings.Contains(err.Error(), "no rows") {
			return failure(404, "网站不存在")
		}
		return err
	}

	res := buildBuiltinBotAnalysis(s.Domain, rep, anomalies, scanPaths, in.Locale)
	zh := isZhLocale(in.Locale)

	if mode == "llm" && !a.plugin("ai", s.ID) {
		return pluginOff()
	}
	if mode != "builtin" && a.plugin("ai", s.ID) && aiConfigured(cfg) {
		llmPayload, _ := json.Marshal(map[string]any{
			"domain":    s.Domain,
			"totalHits": rep.TotalHits,
			"spoofHits": rep.SpoofHits,
			"bots":      rep.ByBot,
			"anomalies": anomalies,
		})
		lang := "English"
		if zh {
			lang = "Simplified Chinese"
		}
		sysPrompt := fmt.Sprintf(`You are a web security and SEO/GEO architect inside Plost. Reply in %s ONLY with valid JSON matching:
{"summary":"<2 sentences>","verdicts":[{"bot":"<exact bot name>","risk":"high|medium|low","action":"block|allow|rate_limit","reason":"<1 concise sentence>"}],"extraAdvice":"<1 short actionable firewall tip>"}
Goal: recommend blocking malicious scrapers, spoofed bots, and excessive training crawlers while KEEPING real-time AI search & user-assistant bots (OAI-SearchBot, ChatGPT-User, PerplexityBot, Googlebot, Bingbot, DuckDuckBot) ALLOWED unless heavily spoofed.`, lang)

		llmRaw, llmErr := a.callConfiguredLLM(r.Context(), cfg, sysPrompt, string(llmPayload))
		if llmErr != nil {
			if mode == "llm" {
				return failure(502, llmErr.Error())
			}
			res.LLMError = llmErr.Error()
		} else {
			var parsed struct {
				Summary     string `json:"summary"`
				ExtraAdvice string `json:"extraAdvice"`
				Verdicts    []struct {
					Bot    string `json:"bot"`
					Risk   string `json:"risk"`
					Action string `json:"action"`
					Reason string `json:"reason"`
				} `json:"verdicts"`
			}
			if err := json.Unmarshal([]byte(extractJSONObject(llmRaw)), &parsed); err != nil || strings.TrimSpace(parsed.Summary) == "" {
				if mode == "llm" {
					return failure(502, "AI 返回的分析格式无效，请重试")
				}
			} else {
				res.Mode = "llm"
				res.Model = cfg.AIModel
				res.Summary = strings.TrimSpace(parsed.Summary)
				res.ExtraAdvice = strings.TrimSpace(parsed.ExtraAdvice)
				byName := map[string]struct {
					risk, action, reason string
				}{}
				for _, v := range parsed.Verdicts {
					byName[strings.ToLower(strings.TrimSpace(v.Bot))] = struct{ risk, action, reason string }{
						risk:   strings.ToLower(strings.TrimSpace(v.Risk)),
						action: strings.ToLower(strings.TrimSpace(v.Action)),
						reason: strings.TrimSpace(v.Reason),
					}
				}
				var newBlock, newAllow []string
				for i := range res.Verdicts {
					cur := &res.Verdicts[i]
					if up, ok := byName[strings.ToLower(cur.Bot)]; ok {
						if up.risk == "high" || up.risk == "medium" || up.risk == "low" {
							cur.Risk = up.risk
						}
						if up.action == "block" || up.action == "allow" || up.action == "rate_limit" {
							cur.Action = up.action
						}
						if up.reason != "" {
							cur.Reason = up.reason
						}
					}
					if cur.Action == "block" {
						newBlock = append(newBlock, cur.Bot)
					} else if cur.Action == "allow" {
						newAllow = append(newAllow, cur.Bot)
					}
				}
				res.RecommendedBlock = newBlock
				res.RecommendedAllow = newAllow
			}
		}
	}

	target := strings.ToLower(strings.TrimSpace(in.Target))
	if target == "" {
		target = "auto"
	}
	res.Snippets = buildBlockSnippets(s.Domain, res.RecommendedBlock, res.ScanPaths)
	res.AgentPrompt = buildAgentBlockPrompt(s.Domain, target, res.RecommendedBlock, res.RecommendedAllow, res.ScanPaths, res.Snippets, zh)
	return jsonResponse(w, res)
}
