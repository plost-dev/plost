package plost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

type geoRobotBotStatus struct {
	Name     string `json:"name"`
	Vendor   string `json:"vendor"`
	Category string `json:"category"`
	Status   string `json:"status"` // "allowed" | "blocked" | "unspecified"
}

type geoAuditIssue struct {
	Code     string `json:"code"`
	Severity string `json:"severity"` // "high" | "medium" | "low"
}

type geoAuditReport struct {
	CheckedAt string `json:"checkedAt"`
	Domain    string `json:"domain"`
	Score     int    `json:"score"`
	Robots    struct {
		Found    bool                `json:"found"`
		Status   int                 `json:"status"`
		Sitemaps []string            `json:"sitemaps"`
		Bots     []geoRobotBotStatus `json:"bots"`
	} `json:"robots"`
	LlmsTxt struct {
		Found  bool `json:"found"`
		Status int  `json:"status"`
		Bytes  int  `json:"bytes"`
		Lines  int  `json:"lines"`
	} `json:"llmsTxt"`
	LlmsFullTxt struct {
		Found  bool `json:"found"`
		Status int  `json:"status"`
		Bytes  int  `json:"bytes"`
	} `json:"llmsFullTxt"`
	Sitemap struct {
		Found  bool   `json:"found"`
		URL    string `json:"url"`
		Status int    `json:"status"`
	} `json:"sitemap"`
	Homepage struct {
		Status      int      `json:"status"`
		LatencyMs   int64    `json:"latencyMs"`
		Redirects   int      `json:"redirects"`
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Canonical   string   `json:"canonical"`
		HasH1       bool     `json:"hasH1"`
		SchemaTypes []string `json:"schemaTypes"`
	} `json:"homepage"`
	Issues []geoAuditIssue `json:"issues"`
}

func siteGEOAuditKey(siteID int64) string {
	return "site_geo_audit:" + strconvID(siteID)
}

func (a *App) loadGEOAudit(ctx context.Context, siteID int64) *geoAuditReport {
	if !a.plugin("bots", siteID) {
		return nil
	}
	raw := a.setting(ctx, siteGEOAuditKey(siteID), "")
	if raw == "" {
		return nil
	}
	var rep geoAuditReport
	if json.Unmarshal([]byte(raw), &rep) != nil {
		return nil
	}
	return &rep
}

func (a *App) deleteSiteGEOAudit(ctx context.Context, siteID int64) {
	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteGEOAuditKey(siteID))
}

func (a *App) geoHTTPClient(hops *int) *http.Client {
	base := newSiteHTTPClient(a.outboundAllow)
	if a.geoAuditHTTP != nil {
		base = &http.Client{
			Transport: a.geoAuditHTTP.Transport,
			Timeout:   a.geoAuditHTTP.Timeout,
		}
	}
	if base.Timeout <= 0 || base.Timeout > 12*time.Second {
		base.Timeout = 10 * time.Second
	}
	base.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if hops != nil {
			*hops = len(via)
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return base
}

func fetchGEOResource(ctx context.Context, client *http.Client, targetURL string) (status int, ctype string, body string, latencyMs int64) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, "GET", targetURL, nil)
	if err != nil {
		return 0, "", "", 0
	}
	req.Header.Set("User-Agent", "PlostGEOAuditor/1.0 (+https://plo.st)")
	req.Header.Set("Accept", "text/html,text/plain,application/xml,application/json;q=0.9,*/*;q=0.5")
	resp, err := client.Do(req)
	latencyMs = time.Since(start).Milliseconds()
	if err != nil {
		return 0, "", "", latencyMs
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	return resp.StatusCode, strings.ToLower(resp.Header.Get("Content-Type")), string(b), latencyMs
}

type robotsRule struct {
	allow bool
	path  string
}

func parseRobotsTxt(raw string) (map[string][]robotsRule, []string) {
	groups := map[string][]robotsRule{}
	var sitemaps []string
	var currentAgents []string
	var seenRule bool

	for _, line := range strings.Split(raw, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			currentAgents = nil
			seenRule = false
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "user-agent":
			if seenRule {
				currentAgents = nil
				seenRule = false
			}
			if val != "" {
				currentAgents = append(currentAgents, strings.ToLower(val))
			}
		case "disallow":
			seenRule = true
			for _, ag := range currentAgents {
				if val == "" {
					groups[ag] = append(groups[ag], robotsRule{allow: true, path: "/"})
				} else {
					groups[ag] = append(groups[ag], robotsRule{allow: false, path: val})
				}
			}
		case "allow":
			seenRule = true
			for _, ag := range currentAgents {
				if val != "" {
					groups[ag] = append(groups[ag], robotsRule{allow: true, path: val})
				}
			}
		case "sitemap":
			if val != "" && !slices.Contains(sitemaps, val) {
				sitemaps = append(sitemaps, val)
			}
		}
	}
	return groups, sitemaps
}

func robotsRootStatus(groups map[string][]robotsRule, agentName string) string {
	rules, ok := groups[strings.ToLower(agentName)]
	if !ok {
		rules, ok = groups["*"]
	}
	if !ok || len(rules) == 0 {
		return "unspecified"
	}
	bestLen := -1
	allowed := true
	matched := false
	for _, r := range rules {
		if r.path == "/" || r.path == "/*" {
			if len(r.path) > bestLen || (len(r.path) == bestLen && r.allow) {
				bestLen = len(r.path)
				allowed = r.allow
				matched = true
			}
		}
	}
	if !matched {
		return "allowed"
	}
	if allowed {
		return "allowed"
	}
	return "blocked"
}

var (
	reTitle       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reH1          = regexp.MustCompile(`(?is)<h1(?:\s|>|/)`)
	reMetaTag     = regexp.MustCompile(`(?is)<meta\s+[^>]+>`)
	reLinkTag     = regexp.MustCompile(`(?is)<link\s+[^>]+>`)
	reJSONLD      = regexp.MustCompile(`(?is)<script[^>]*type\s*=\s*["']application/ld\+json["'][^>]*>(.*?)</script>`)
	reMetaName    = regexp.MustCompile(`(?is)(?:name|property)\s*=\s*["']description["']`)
	reContentAttr = regexp.MustCompile(`(?is)content\s*=\s*["']([^"']*)["']`)
	reRelCanon    = regexp.MustCompile(`(?is)rel\s*=\s*["']canonical["']`)
	reHrefAttr    = regexp.MustCompile(`(?is)href\s*=\s*["']([^"']*)["']`)
	reSpaces      = regexp.MustCompile(`\s+`)
)

func extractSchemaTypes(doc any, out *[]string) {
	switch v := doc.(type) {
	case map[string]any:
		if rawType, ok := v["@type"]; ok {
			switch t := rawType.(type) {
			case string:
				if t != "" && !slices.Contains(*out, t) {
					*out = append(*out, t)
				}
			case []any:
				for _, item := range t {
					if s, ok := item.(string); ok && s != "" && !slices.Contains(*out, s) {
						*out = append(*out, s)
					}
				}
			}
		}
		if graph, ok := v["@graph"]; ok {
			extractSchemaTypes(graph, out)
		}
	case []any:
		for _, item := range v {
			extractSchemaTypes(item, out)
		}
	}
}

func parseHomepageSignals(rawHTML string) (title, desc, canonical string, hasH1 bool, schemas []string) {
	if m := reTitle.FindStringSubmatch(rawHTML); len(m) == 2 {
		title = strings.TrimSpace(reSpaces.ReplaceAllString(html.UnescapeString(m[1]), " "))
		title = short(title, 160)
	}
	hasH1 = reH1.MatchString(rawHTML)
	for _, tag := range reMetaTag.FindAllString(rawHTML, 64) {
		if reMetaName.MatchString(tag) {
			if cm := reContentAttr.FindStringSubmatch(tag); len(cm) == 2 {
				desc = short(strings.TrimSpace(html.UnescapeString(cm[1])), 320)
				break
			}
		}
	}
	for _, tag := range reLinkTag.FindAllString(rawHTML, 64) {
		if reRelCanon.MatchString(tag) {
			if hm := reHrefAttr.FindStringSubmatch(tag); len(hm) == 2 {
				canonical = short(strings.TrimSpace(hm[1]), 512)
				break
			}
		}
	}
	for _, m := range reJSONLD.FindAllStringSubmatch(rawHTML, 16) {
		var parsed any
		if json.Unmarshal([]byte(strings.TrimSpace(m[1])), &parsed) == nil {
			extractSchemaTypes(parsed, &schemas)
		}
	}
	if schemas == nil {
		schemas = []string{}
	}
	return
}

func (a *App) performGEOAudit(ctx context.Context, site Site) (geoAuditReport, error) {
	baseURL := "https://" + site.Domain
	var rep geoAuditReport
	rep.CheckedAt = time.Now().UTC().Format(time.RFC3339)
	rep.Domain = site.Domain
	rep.Issues = []geoAuditIssue{}

	// 1. Homepage check + redirect hop tracking
	hops := 0
	homeClient := a.geoHTTPClient(&hops)
	homeStatus, _, homeBody, homeLatency := fetchGEOResource(ctx, homeClient, baseURL+"/")
	rep.Homepage.Status = homeStatus
	rep.Homepage.LatencyMs = homeLatency
	rep.Homepage.Redirects = hops
	title, desc, canonical, hasH1, schemas := parseHomepageSignals(homeBody)
	rep.Homepage.Title = title
	rep.Homepage.Description = desc
	rep.Homepage.Canonical = canonical
	rep.Homepage.HasH1 = hasH1
	rep.Homepage.SchemaTypes = schemas

	// 2. robots.txt
	c := a.geoHTTPClient(nil)
	rStatus, rType, rBody, _ := fetchGEOResource(ctx, c, baseURL+"/robots.txt")
	rep.Robots.Status = rStatus
	rep.Robots.Sitemaps = []string{}
	if rStatus == 200 && !strings.Contains(rType, "html") {
		rep.Robots.Found = true
	}
	groups, sitemaps := parseRobotsTxt(rBody)
	if rep.Robots.Found {
		rep.Robots.Sitemaps = sitemaps
	}
	for _, b := range eventingest.KnownAuditBots() {
		status := "unspecified"
		if rep.Robots.Found {
			status = robotsRootStatus(groups, b.Name)
		}
		rep.Robots.Bots = append(rep.Robots.Bots, geoRobotBotStatus{
			Name:     b.Name,
			Vendor:   b.Vendor,
			Category: b.Category,
			Status:   status,
		})
	}

	// 3. /llms.txt & /llms-full.txt
	lStatus, lType, lBody, _ := fetchGEOResource(ctx, c, baseURL+"/llms.txt")
	rep.LlmsTxt.Status = lStatus
	if lStatus == 200 && !strings.Contains(lType, "html") && strings.TrimSpace(lBody) != "" {
		rep.LlmsTxt.Found = true
		rep.LlmsTxt.Bytes = len(lBody)
		rep.LlmsTxt.Lines = len(strings.Split(strings.TrimSpace(lBody), "\n"))
	}
	lfStatus, lfType, lfBody, _ := fetchGEOResource(ctx, c, baseURL+"/llms-full.txt")
	rep.LlmsFullTxt.Status = lfStatus
	if lfStatus == 200 && !strings.Contains(lfType, "html") && strings.TrimSpace(lfBody) != "" {
		rep.LlmsFullTxt.Found = true
		rep.LlmsFullTxt.Bytes = len(lfBody)
	}

	// 4. Sitemap
	sitemapURL := baseURL + "/sitemap.xml"
	if len(rep.Robots.Sitemaps) > 0 && (strings.HasPrefix(rep.Robots.Sitemaps[0], "https://") || strings.HasPrefix(rep.Robots.Sitemaps[0], "http://")) {
		sitemapURL = rep.Robots.Sitemaps[0]
	}
	sStatus, sType, sBody, _ := fetchGEOResource(ctx, c, sitemapURL)
	rep.Sitemap.URL = sitemapURL
	rep.Sitemap.Status = sStatus
	if sStatus == 200 && !strings.Contains(sType, "html") && (strings.Contains(sBody, "<urlset") || strings.Contains(sBody, "<sitemapindex") || strings.TrimSpace(sBody) != "") {
		rep.Sitemap.Found = true
	}

	// Score & issue computation (0-100)
	score := 0
	if rep.Homepage.Status >= 200 && rep.Homepage.Status < 300 {
		score += 15
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "homepage_error", Severity: "high"})
	}
	if rep.Homepage.Redirects <= 1 {
		score += 5
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "redirect_chain", Severity: "medium"})
	}
	if rep.Homepage.Title != "" && rep.Homepage.Description != "" && rep.Homepage.HasH1 {
		score += 5
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "missing_meta", Severity: "medium"})
	}
	if rep.Robots.Found {
		score += 10
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "robots_missing", Severity: "low"})
	}
	searchBlocked := false
	for _, b := range rep.Robots.Bots {
		if b.Category == "search" && b.Status == "blocked" {
			searchBlocked = true
			break
		}
	}
	if !searchBlocked {
		score += 20
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "search_bot_blocked", Severity: "high"})
	}
	if rep.LlmsTxt.Found {
		score += 20
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "missing_llms_txt", Severity: "medium"})
	}
	if rep.LlmsFullTxt.Found {
		score += 5
	}
	if rep.Sitemap.Found {
		score += 10
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "missing_sitemap", Severity: "medium"})
	}
	if len(rep.Homepage.SchemaTypes) > 0 {
		score += 10
	} else {
		rep.Issues = append(rep.Issues, geoAuditIssue{Code: "missing_schema", Severity: "low"})
	}
	rep.Score = min(100, score)

	encoded, err := json.Marshal(rep)
	if err != nil {
		return rep, err
	}
	a.geoAuditMu.Lock()
	err = a.setSetting(ctx, siteGEOAuditKey(site.ID), string(encoded))
	a.geoAuditMu.Unlock()
	return rep, err
}

func (a *App) siteGEOAuditGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	a.geoAuditMu.Lock()
	rep := a.loadGEOAudit(r.Context(), s.ID)
	a.geoAuditMu.Unlock()
	return jsonResponse(w, map[string]any{"report": rep})
}

func (a *App) siteGEOAuditRun(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("geo-audit", a.clientIP(r), 6, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	rep, err := a.performGEOAudit(r.Context(), s)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"report": rep})
}

type geoFixAssets struct {
	Domain       string   `json:"domain"`
	GeneratedAt  string   `json:"generatedAt"`
	AuditScore   *int     `json:"auditScore,omitempty"`
	MissingCodes []string `json:"missingCodes"`
	SamplePages  []string `json:"samplePages"`
	LlmsTxt      string   `json:"llmsTxt"`
	JsonLD       string   `json:"jsonLd"`
	RobotsTxt    string   `json:"robotsTxt"`
	AgentPrompt  string   `json:"agentPrompt"`
}

func (a *App) buildGEOFixAssets(ctx context.Context, site Site) (geoFixAssets, error) {
	a.geoAuditMu.Lock()
	rep := a.loadGEOAudit(ctx, site.ID)
	a.geoAuditMu.Unlock()

	rng30d, err := parseRange(url.Values{"period": {"30d"}}, site.Timezone)
	if err != nil {
		rng30d, _ = parseRange(url.Values{"period": {"30d"}}, "UTC")
	}
	rng30d = rng30d.asOf(time.Now())

	topPages, err := a.topDimensionRows(ctx, site.ID, rng30d, nil, "pages")
	if err != nil {
		topPages = nil
	}
	pages := make([]string, 0, 12)
	hasHome := false
	for _, r := range topPages {
		p := strings.TrimSpace(r.Name)
		if p == "" || strings.Contains(strings.ToLower(p), "404") {
			continue
		}
		if p == "/" {
			hasHome = true
		}
		if !slices.Contains(pages, p) {
			pages = append(pages, p)
			if len(pages) >= 12 {
				break
			}
		}
	}
	if !hasHome {
		pages = append([]string{"/"}, pages...)
		if len(pages) > 12 {
			pages = pages[:12]
		}
	}

	pageTitles := map[string]string{}
	pageTitleCount := map[string]int64{}
	qDB := a.readQueryDB()
	w, args := where(site.ID, rng30d, nil)
	titleRows, tErr := qDB.QueryContext(ctx,
		"SELECT pathname, title, count(*) FROM events_v2 WHERE "+w+" AND name='pageview' AND title<>'' GROUP BY pathname, title",
		args...,
	)
	if tErr == nil {
		defer titleRows.Close()
		for titleRows.Next() {
			var path, title string
			var cnt int64
			if titleRows.Scan(&path, &title, &cnt) == nil {
				path = strings.TrimSpace(path)
				title = strings.TrimSpace(title)
				if path != "" && title != "" && cnt > pageTitleCount[path] {
					pageTitleCount[path] = cnt
					pageTitles[path] = title
				}
			}
		}
	}

	brand := ""
	desc := ""
	sitemapURL := "https://" + site.Domain + "/sitemap.xml"
	var auditScore *int
	missing := []string{}
	if rep != nil {
		s := rep.Score
		auditScore = &s
		brand = strings.TrimSpace(rep.Homepage.Title)
		desc = strings.TrimSpace(rep.Homepage.Description)
		if strings.TrimSpace(rep.Sitemap.URL) != "" {
			sitemapURL = strings.TrimSpace(rep.Sitemap.URL)
		}
		for _, issue := range rep.Issues {
			missing = append(missing, issue.Code)
		}
	}
	if brand == "" {
		brand = strings.TrimSpace(site.Name)
	}
	if brand == "" {
		brand = site.Domain
	}
	if desc == "" {
		desc = fmt.Sprintf("Official website, product overview, and documentation for %s.", brand)
	}

	var llms strings.Builder
	llms.WriteString("# " + brand + "\n\n")
	llms.WriteString("> " + desc + "\n\n")
	llms.WriteString("## Core Pages\n\n")
	for _, p := range pages {
		label := pageTitles[p]
		if label == "" {
			if p == "/" {
				label = "Home"
			} else {
				label = p
			}
		}
		llms.WriteString(fmt.Sprintf("- [%s](https://%s%s)\n", label, site.Domain, p))
	}
	llms.WriteString("\n## Sitemap\n\n")
	llms.WriteString("- [XML Sitemap](" + sitemapURL + ")\n")

	schemaDoc := map[string]any{
		"@context": "https://schema.org",
		"@graph": []map[string]any{
			{
				"@type":       "Organization",
				"@id":         "https://" + site.Domain + "/#organization",
				"name":        brand,
				"url":         "https://" + site.Domain + "/",
				"description": desc,
			},
			{
				"@type":       "WebSite",
				"@id":         "https://" + site.Domain + "/#website",
				"url":         "https://" + site.Domain + "/",
				"name":        brand,
				"description": desc,
				"publisher": map[string]string{
					"@id": "https://" + site.Domain + "/#organization",
				},
			},
		},
	}
	schemaBytes, _ := json.MarshalIndent(schemaDoc, "", "  ")
	jsonLD := "<script type=\"application/ld+json\">\n" + string(schemaBytes) + "\n</script>"

	robotsTxt := fmt.Sprintf(`# AI Search & Assistant Crawlers (Recommended: Allow for AI Citations)
User-agent: OAI-SearchBot
Allow: /

User-agent: ChatGPT-User
Allow: /

User-agent: PerplexityBot
Allow: /

User-agent: Perplexity-User
Allow: /

User-agent: Claude-SearchBot
Allow: /

User-agent: Claude-User
Allow: /

# General Search Engines
User-agent: Googlebot
Allow: /

User-agent: Bingbot
Allow: /

# Default rule
User-agent: *
Allow: /

# Optional: Uncomment below if you want to opt out of AI model training datasets
# User-agent: GPTBot
# Disallow: /
#
# User-agent: ClaudeBot
# Disallow: /
#
# User-agent: Google-Extended
# Disallow: /
#
# User-agent: CCBot
# Disallow: /
#
# User-agent: Bytespider
# Disallow: /

Sitemap: %s
`, sitemapURL)

	issueText := "general GEO best practices (/llms.txt, robots.txt AI search bots, and JSON-LD Schema)"
	if len(missing) > 0 {
		issueText = strings.Join(missing, ", ")
	}
	agentPrompt := fmt.Sprintf(`Please improve GEO (Generative Engine Optimization) & AI search readiness for %s (%s).
Detected missing/weak signals: %s.

1. Create or update /llms.txt at the site root using the generated markdown directory below (or static/public folder depending on our framework).
2. Update /robots.txt at the site root so real-time AI search bots (OAI-SearchBot, ChatGPT-User, PerplexityBot, Claude-SearchBot) remain explicitly allowed, and verify Sitemap points to %s.
3. Add the <script type="application/ld+json"> WebSite + Organization schema block inside the homepage <head>.
4. Verify after deployment with curl -I that /llms.txt and /robots.txt return HTTP 200 with plain text/markdown Content-Type.`,
		site.Domain, brand, issueText, sitemapURL)

	return geoFixAssets{
		Domain:       site.Domain,
		GeneratedAt:  time.Now().UTC().Format(time.RFC3339),
		AuditScore:   auditScore,
		MissingCodes: missing,
		SamplePages:  pages,
		LlmsTxt:      llms.String(),
		JsonLD:       jsonLD,
		RobotsTxt:    robotsTxt,
		AgentPrompt:  agentPrompt,
	}, nil
}

func (a *App) siteGEOFixGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	assets, err := a.buildGEOFixAssets(r.Context(), s)
	if err != nil {
		return err
	}
	return jsonResponse(w, assets)
}
