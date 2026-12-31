package plost

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type seoKeywordRow struct {
	Query       string   `json:"query"`
	Clicks      float64  `json:"clicks"`
	Impressions *float64 `json:"impressions"`
	CTR         *float64 `json:"ctr"`
	Position    *float64 `json:"position"`
}

type seoPageRow struct {
	Page        string   `json:"page"`
	Clicks      float64  `json:"clicks"`
	Impressions *float64 `json:"impressions"`
	CTR         *float64 `json:"ctr"`
	Position    *float64 `json:"position"`
}

type seoIndexStats struct {
	SitemapsCount   int   `json:"sitemapsCount,omitempty"`
	InIndex         int64 `json:"inIndex,omitempty"`
	CrawledPages    int64 `json:"crawledPages,omitempty"`
	CrawlErrors     int64 `json:"crawlErrors,omitempty"`
	SQI             int64 `json:"sqi,omitempty"`
	SearchablePages int64 `json:"searchablePages,omitempty"`
	ExcludedPages   int64 `json:"excludedPages,omitempty"`
}

type seoProviderSnapshot struct {
	Provider   string          `json:"provider"`
	FetchedAt  string          `json:"fetchedAt"`
	From       string          `json:"from,omitempty"`
	To         string          `json:"to,omitempty"`
	Resource   string          `json:"resource,omitempty"`
	RangeMode  string          `json:"rangeMode"`
	Keywords   []seoKeywordRow `json:"keywords"`
	Pages      []seoPageRow    `json:"pages,omitempty"`
	IndexStats *seoIndexStats  `json:"indexStats,omitempty"`
}

type seoImportBatch struct {
	ID         int64           `json:"id"`
	Provider   string          `json:"provider"`
	From       string          `json:"from"`
	To         string          `json:"to"`
	ImportedAt string          `json:"importedAt"`
	RowCount   int             `json:"rowCount"`
	Rows       []seoKeywordRow `json:"rows,omitempty"`
}

type seoImportSummary struct {
	ID         int64  `json:"id"`
	Provider   string `json:"provider"`
	From       string `json:"from"`
	To         string `json:"to"`
	ImportedAt string `json:"importedAt"`
	RowCount   int    `json:"rowCount"`
}

type seoPushLogEntry struct {
	At         int64    `json:"at"`
	Provider   string   `json:"provider"`
	Count      int      `json:"count"`
	Status     int      `json:"status"`
	OK         bool     `json:"ok"`
	Remain     *int     `json:"remain,omitempty"`
	Message    string   `json:"message"`
	SampleURLs []string `json:"sampleUrls,omitempty"`
}

type seoOpportunities struct {
	SourceLabel string          `json:"sourceLabel"`
	QuickWins   []seoKeywordRow `json:"quickWins"`
	LowCTR      []seoKeywordRow `json:"lowCtr"`
	TopRank     []seoKeywordRow `json:"topRank"`
}

type seoEngineLandingPage struct {
	Path        string `json:"path"`
	Visitors    int64  `json:"visitors"`
	Conversions int64  `json:"conversions"`
}

type seoOrganicEngineRow struct {
	Engine         string                 `json:"engine"`
	Visitors       int64                  `json:"visitors"`
	Visits         int64                  `json:"visits"`
	Pageviews      int64                  `json:"pageviews"`
	Conversions    int64                  `json:"conversions"`
	ConversionRate float64                `json:"conversionRate"`
	TopPages       []seoEngineLandingPage `json:"topPages"`
}

type seoDuckDuckGoStatus struct {
	BingConnected     bool   `json:"bingConnected"`
	IndexNowConnected bool   `json:"indexNowConnected"`
	DuckDuckBotStatus string `json:"duckDuckBotStatus"`
	Visitors          int64  `json:"visitors"`
}

type seoConnectionStatus struct {
	Google   bool `json:"google"`
	Bing     bool `json:"bing"`
	Yandex   bool `json:"yandex"`
	IndexNow bool `json:"indexNow"`
	Baidu    bool `json:"baidu"`
}

type seoOverviewResponse struct {
	Connected      seoConnectionStatus            `json:"connected"`
	Providers      map[string]seoProviderSnapshot `json:"providers"`
	OrganicEngines []seoOrganicEngineRow          `json:"organicEngines"`
	Imports        []seoImportSummary             `json:"imports"`
	LatestImport   *seoImportBatch                `json:"latestImport,omitempty"`
	PushLogs       []seoPushLogEntry              `json:"pushLogs"`
	Opportunities  seoOpportunities               `json:"opportunities"`
	DuckDuckGo     seoDuckDuckGoStatus            `json:"duckDuckGo"`
}

func siteSEOCacheKey(siteID int64) string   { return "site_seo_cache:" + strconvID(siteID) }
func siteSEOImportsKey(siteID int64) string { return "site_seo_imports:" + strconvID(siteID) }
func siteSEOPushLogKey(siteID int64) string { return "site_seo_push_log:" + strconvID(siteID) }

func (a *App) deleteSiteSEO(ctx context.Context, siteID int64) {
	for _, k := range []string{siteSEOCacheKey(siteID), siteSEOImportsKey(siteID), siteSEOPushLogKey(siteID)} {
		_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", k)
	}
}

func (a *App) loadSEOCacheLocked(ctx context.Context, siteID int64) map[string]seoProviderSnapshot {
	raw := a.setting(ctx, siteSEOCacheKey(siteID), "")
	out := map[string]seoProviderSnapshot{}
	if raw == "" {
		return out
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return map[string]seoProviderSnapshot{}
	}
	return out
}

func (a *App) saveSEOCacheProvider(ctx context.Context, siteID int64, snap seoProviderSnapshot) error {
	a.seoMu.Lock()
	defer a.seoMu.Unlock()
	m := a.loadSEOCacheLocked(ctx, siteID)
	m[snap.Provider] = snap
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return a.setSetting(ctx, siteSEOCacheKey(siteID), string(b))
}

func (a *App) loadSEOImportsLocked(ctx context.Context, siteID int64) []seoImportBatch {
	raw := a.setting(ctx, siteSEOImportsKey(siteID), "")
	if raw == "" {
		return nil
	}
	var list []seoImportBatch
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	return list
}

func (a *App) saveSEOImportsLocked(ctx context.Context, siteID int64, list []seoImportBatch) error {
	if len(list) > 30 {
		list = list[:30]
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return a.setSetting(ctx, siteSEOImportsKey(siteID), string(b))
}

func (a *App) loadSEOPushLogsLocked(ctx context.Context, siteID int64) []seoPushLogEntry {
	raw := a.setting(ctx, siteSEOPushLogKey(siteID), "")
	if raw == "" {
		return nil
	}
	var list []seoPushLogEntry
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	return list
}

func (a *App) recordSEOPushLog(ctx context.Context, siteID int64, entry seoPushLogEntry) ([]seoPushLogEntry, error) {
	a.seoMu.Lock()
	defer a.seoMu.Unlock()
	cur := a.loadSEOPushLogsLocked(ctx, siteID)
	next := make([]seoPushLogEntry, 0, min(20, len(cur)+1))
	next = append(next, entry)
	for _, item := range cur {
		if len(next) >= 20 {
			break
		}
		next = append(next, item)
	}
	b, err := json.Marshal(next)
	if err != nil {
		return next, err
	}
	return next, a.setSetting(ctx, siteSEOPushLogKey(siteID), string(b))
}

func classifySearchEngineName(referrerSource string) string {
	s := strings.ToLower(strings.TrimSpace(referrerSource))
	if s == "" {
		return ""
	}
	s = strings.TrimPrefix(s, "www.")
	switch {
	case strings.HasPrefix(s, "google.") || s == "com.google.android.googlequicksearchbox":
		return "Google"
	case s == "bing.com" || strings.HasSuffix(s, ".bing.com"):
		return "Bing"
	case s == "baidu.com" || strings.HasSuffix(s, ".baidu.com") || s == "m.baidu.com":
		return "Baidu"
	case strings.HasPrefix(s, "yandex.") || strings.Contains(s, ".yandex.") || s == "ya.ru":
		return "Yandex"
	case s == "duckduckgo.com" || strings.HasSuffix(s, ".duckduckgo.com"):
		return "DuckDuckGo"
	case strings.HasPrefix(s, "search.yahoo.") || strings.Contains(s, ".search.yahoo."):
		return "Yahoo"
	case s == "sogou.com" || strings.HasSuffix(s, ".sogou.com"):
		return "Sogou"
	case s == "so.com" || strings.HasSuffix(s, ".so.com"):
		return "360"
	case s == "search.brave.com":
		return "Brave"
	case s == "sm.cn" || strings.HasSuffix(s, ".sm.cn"):
		return "Shenma"
	default:
		return ""
	}
}

func (a *App) computeOrganicEngines(ctx context.Context, site Site, rng Range, q url.Values) ([]seoOrganicEngineRow, error) {
	w, args := where(site.ID, rng, q)
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT timestamp,name,pathname,referrer_source,"+visitorSQL+","+visitSQL+" FROM events_v2 WHERE "+w+" AND referrer_source<>'' ORDER BY timestamp ASC,id ASC LIMIT 250000",
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type sesInfo struct {
		engine      string
		visitor     string
		landingPage string
		pvCount     int64
		converted   bool
		hasPV       bool
	}
	sessions := map[string]*sesInfo{}
	order := []string{}

	for rows.Next() {
		var ts int64
		var name, path, src, vis, ses string
		if err := rows.Scan(&ts, &name, &path, &src, &vis, &ses); err != nil {
			return nil, err
		}
		eng := classifySearchEngineName(src)
		if eng == "" || ses == "" {
			continue
		}
		st := sessions[ses]
		if st == nil {
			st = &sesInfo{engine: eng, visitor: vis, landingPage: path}
			sessions[ses] = st
			order = append(order, ses)
		}
		if name == "pageview" {
			if !st.hasPV {
				st.landingPage = path
				st.hasPV = true
			}
			st.pvCount++
		} else if isConversionEvent(name) {
			st.converted = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	type pageAgg struct {
		visitors    map[string]struct{}
		conversions int64
	}
	type engAgg struct {
		visitors    map[string]struct{}
		convVis     map[string]struct{}
		visits      int64
		pageviews   int64
		conversions int64
		pages       map[string]*pageAgg
	}
	byEng := map[string]*engAgg{}
	for _, ses := range order {
		st := sessions[ses]
		ea := byEng[st.engine]
		if ea == nil {
			ea = &engAgg{
				visitors: map[string]struct{}{},
				convVis:  map[string]struct{}{},
				pages:    map[string]*pageAgg{},
			}
			byEng[st.engine] = ea
		}
		ea.visits++
		ea.pageviews += st.pvCount
		if st.visitor != "" {
			ea.visitors[st.visitor] = struct{}{}
		}
		if st.converted {
			ea.conversions++
			if st.visitor != "" {
				ea.convVis[st.visitor] = struct{}{}
			}
		}
		lp := st.landingPage
		if lp == "" {
			lp = "/"
		}
		pa := ea.pages[lp]
		if pa == nil {
			pa = &pageAgg{visitors: map[string]struct{}{}}
			ea.pages[lp] = pa
		}
		if st.visitor != "" {
			pa.visitors[st.visitor] = struct{}{}
		}
		if st.converted {
			pa.conversions++
		}
	}

	out := make([]seoOrganicEngineRow, 0, len(byEng))
	for eng, ea := range byEng {
		vis := int64(len(ea.visitors))
		cr := 0.0
		if vis > 0 {
			cr = math.Round((float64(len(ea.convVis))/float64(vis))*10000) / 100
		}
		top := make([]seoEngineLandingPage, 0, len(ea.pages))
		for p, pa := range ea.pages {
			top = append(top, seoEngineLandingPage{
				Path:        p,
				Visitors:    int64(len(pa.visitors)),
				Conversions: pa.conversions,
			})
		}
		sort.Slice(top, func(i, j int) bool {
			if top[i].Visitors != top[j].Visitors {
				return top[i].Visitors > top[j].Visitors
			}
			return top[i].Path < top[j].Path
		})
		if len(top) > 5 {
			top = top[:5]
		}
		out = append(out, seoOrganicEngineRow{
			Engine:         eng,
			Visitors:       vis,
			Visits:         ea.visits,
			Pageviews:      ea.pageviews,
			Conversions:    ea.conversions,
			ConversionRate: cr,
			TopPages:       top,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Visitors != out[j].Visitors {
			return out[i].Visitors > out[j].Visitors
		}
		return out[i].Engine < out[j].Engine
	})
	return out, nil
}

func computeSEOOpportunities(sourceLabel string, rows []seoKeywordRow) seoOpportunities {
	opp := seoOpportunities{
		SourceLabel: sourceLabel,
		QuickWins:   []seoKeywordRow{},
		LowCTR:      []seoKeywordRow{},
		TopRank:     []seoKeywordRow{},
	}
	for _, r := range rows {
		imp := 0.0
		if r.Impressions != nil {
			imp = *r.Impressions
		}
		if r.Position != nil && *r.Position >= 1 && *r.Position < 4 {
			opp.TopRank = append(opp.TopRank, r)
		}
		if r.Position != nil && *r.Position >= 4 && *r.Position <= 15 && imp >= 50 {
			opp.QuickWins = append(opp.QuickWins, r)
		}
		if imp >= 100 && r.CTR != nil && *r.CTR < 0.02 && (r.Position == nil || *r.Position <= 15) {
			opp.LowCTR = append(opp.LowCTR, r)
		}
	}
	sortByImp := func(list []seoKeywordRow) []seoKeywordRow {
		sort.Slice(list, func(i, j int) bool {
			li, lj := 0.0, 0.0
			if list[i].Impressions != nil {
				li = *list[i].Impressions
			}
			if list[j].Impressions != nil {
				lj = *list[j].Impressions
			}
			if li != lj {
				return li > lj
			}
			return list[i].Clicks > list[j].Clicks
		})
		if len(list) > 8 {
			return list[:8]
		}
		return list
	}
	sort.Slice(opp.TopRank, func(i, j int) bool {
		if opp.TopRank[i].Clicks != opp.TopRank[j].Clicks {
			return opp.TopRank[i].Clicks > opp.TopRank[j].Clicks
		}
		return opp.TopRank[i].Query < opp.TopRank[j].Query
	})
	if len(opp.TopRank) > 8 {
		opp.TopRank = opp.TopRank[:8]
	}
	opp.QuickWins = sortByImp(opp.QuickWins)
	opp.LowCTR = sortByImp(opp.LowCTR)
	return opp
}

func parseSEOFloat(raw string) (float64, bool, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "-" || s == "—" || s == "--" {
		return 0, false, false
	}
	isPct := strings.HasSuffix(s, "%")
	s = strings.TrimSuffix(s, "%")
	s = strings.ReplaceAll(s, ",", "")
	s = strings.TrimSpace(s)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, isPct, false
	}
	return v, isPct, true
}

func parseSEOKeywordCSV(raw string) ([]seoKeywordRow, error) {
	clean := strings.TrimPrefix(strings.TrimSpace(raw), "\uFEFF")
	if clean == "" {
		return nil, failure(400, "CSV 内容不能为空")
	}
	if len(clean) > 512<<10 {
		return nil, failure(400, "CSV 文件不能超过 512 KB")
	}
	comma := ','
	firstNL := strings.IndexByte(clean, '\n')
	headerSample := clean
	if firstNL > 0 {
		headerSample = clean[:firstNL]
	}
	if strings.Count(headerSample, "\t") > strings.Count(headerSample, ",") {
		comma = '\t'
	}

	r := csv.NewReader(strings.NewReader(clean))
	r.Comma = comma
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	headers, err := r.Read()
	if err != nil {
		return nil, failure(400, "无法解析 CSV 表头")
	}
	colQuery, colClicks, colImp, colCTR, colPos := -1, -1, -1, -1, -1
	for idx, h := range headers {
		norm := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		switch {
		case colQuery == -1 && (norm == "query" || norm == "top queries" || norm == "search query" || norm == "keyword" || norm == "keywords" || strings.Contains(norm, "查询") || strings.Contains(norm, "关键词") || strings.Contains(norm, "搜索词")):
			colQuery = idx
		case colClicks == -1 && (norm == "clicks" || norm == "click" || strings.Contains(norm, "点击次数") || norm == "点击"):
			colClicks = idx
		case colImp == -1 && (norm == "impressions" || norm == "impression" || strings.Contains(norm, "展示") || strings.Contains(norm, "展现") || norm == "显示"):
			colImp = idx
		case colCTR == -1 && (norm == "ctr" || strings.Contains(norm, "点击率")):
			colCTR = idx
		case colPos == -1 && (norm == "position" || norm == "avg position" || norm == "average position" || norm == "avg. position" || strings.Contains(norm, "平均排名") || norm == "排名"):
			colPos = idx
		}
	}
	if colQuery == -1 || colClicks == -1 {
		return nil, failure(400, "CSV 至少需包含「关键词/Query」与「点击/Clicks」列")
	}

	var out []seoKeywordRow
	for count := 0; count < 2000; count++ {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue
		}
		if colQuery >= len(rec) || colClicks >= len(rec) {
			continue
		}
		q := strings.TrimSpace(rec[colQuery])
		if q == "" {
			continue
		}
		cl, _, okCl := parseSEOFloat(rec[colClicks])
		if !okCl {
			continue
		}
		row := seoKeywordRow{Query: short(q, 250), Clicks: math.Round(cl)}
		if colImp >= 0 && colImp < len(rec) {
			if v, _, ok := parseSEOFloat(rec[colImp]); ok {
				iv := math.Round(v)
				row.Impressions = &iv
			}
		}
		if colCTR >= 0 && colCTR < len(rec) {
			if v, isPct, ok := parseSEOFloat(rec[colCTR]); ok {
				if isPct || v > 1 {
					v = v / 100.0
				}
				if v >= 0 && v <= 1 {
					row.CTR = &v
				}
			}
		}
		if colPos >= 0 && colPos < len(rec) {
			if v, _, ok := parseSEOFloat(rec[colPos]); ok && v >= 1 {
				row.Position = roundPosPtr(v)
			}
		}
		out = append(out, row)
	}
	if len(out) == 0 {
		return nil, failure(400, "CSV 中没有找到有效的关键词数据行")
	}
	return aggregateSEORows(out, 500), nil
}

func (a *App) buildSEOOverview(ctx context.Context, site Site, rng Range, q url.Values) (seoOverviewResponse, error) {
	if !a.plugin("seo", site.ID) {
		return seoOverviewResponse{}, nil
	}
	cfg := a.seoSiteConfig(site.ID)
	conn := seoConnectionStatus{
		Google:   cfg.Google != nil && cfg.Google.SiteURL != "" && cfg.Google.ClientEmail != "" && cfg.Google.PrivateKey != "",
		Bing:     cfg.Bing != nil && cfg.Bing.SiteURL != "" && cfg.Bing.APIKey != "",
		Yandex:   cfg.Yandex != nil && cfg.Yandex.OAuthToken != "",
		IndexNow: cfg.IndexNow != nil && cfg.IndexNow.Key != "",
		Baidu:    cfg.Baidu != nil && cfg.Baidu.SiteURL != "" && cfg.Baidu.Token != "",
	}

	engines, err := a.computeOrganicEngines(ctx, site, rng, q)
	if err != nil {
		return seoOverviewResponse{}, err
	}

	a.seoMu.Lock()
	providers := a.loadSEOCacheLocked(ctx, site.ID)
	imports := a.loadSEOImportsLocked(ctx, site.ID)
	pushLogs := a.loadSEOPushLogsLocked(ctx, site.ID)
	a.seoMu.Unlock()

	if pushLogs == nil {
		pushLogs = []seoPushLogEntry{}
	}
	summaries := make([]seoImportSummary, 0, len(imports))
	for _, b := range imports {
		summaries = append(summaries, seoImportSummary{
			ID: b.ID, Provider: b.Provider, From: b.From, To: b.To, ImportedAt: b.ImportedAt, RowCount: b.RowCount,
		})
	}
	var latest *seoImportBatch
	if len(imports) > 0 {
		cp := imports[0]
		latest = &cp
	}

	var oppLabel string
	var oppRows []seoKeywordRow
	for _, name := range []string{"google", "bing", "yandex"} {
		if snap, ok := providers[name]; ok && len(snap.Keywords) > 0 {
			oppLabel = strings.ToUpper(name[:1]) + name[1:]
			oppRows = snap.Keywords
			break
		}
	}
	if len(oppRows) == 0 && latest != nil && len(latest.Rows) > 0 {
		oppLabel = latest.Provider + " CSV"
		oppRows = latest.Rows
	}

	duckBotStatus := "unspecified"
	a.geoAuditMu.Lock()
	geoRep := a.loadGEOAudit(ctx, site.ID)
	a.geoAuditMu.Unlock()
	if geoRep != nil {
		for _, b := range geoRep.Robots.Bots {
			if strings.EqualFold(b.Name, "DuckDuckBot") || strings.EqualFold(b.Name, "DuckAssistBot") {
				duckBotStatus = b.Status
				break
			}
		}
	}
	var ddgVisitors int64
	for _, e := range engines {
		if e.Engine == "DuckDuckGo" {
			ddgVisitors = e.Visitors
			break
		}
	}

	return seoOverviewResponse{
		Connected:      conn,
		Providers:      providers,
		OrganicEngines: engines,
		Imports:        summaries,
		LatestImport:   latest,
		PushLogs:       pushLogs,
		Opportunities:  computeSEOOpportunities(oppLabel, oppRows),
		DuckDuckGo: seoDuckDuckGoStatus{
			BingConnected:     conn.Bing,
			IndexNowConnected: conn.IndexNow,
			DuckDuckBotStatus: duckBotStatus,
			Visitors:          ddgVisitors,
		},
	}, nil
}

func (a *App) siteSEOOverviewGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	res, err := a.buildSEOOverview(r.Context(), s, rng.asOf(time.Now()), q)
	if err != nil {
		return err
	}
	return jsonResponse(w, res)
}

func validYYYYMMDD(raw string) bool {
	if len(raw) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", raw)
	return err == nil
}

func (a *App) siteSEOSyncPost(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("seo-sync", a.clientIP(r), 12, time.Minute) {
		return failure(429, "同步请求过于频繁，请稍后再试")
	}
	var in struct {
		Provider string `json:"provider"`
		From     string `json:"from"`
		To       string `json:"to"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if in.To == "" || !validYYYYMMDD(in.To) {
		in.To = time.Now().UTC().Format("2006-01-02")
	}
	if in.From == "" || !validYYYYMMDD(in.From) || in.From > in.To {
		in.From = time.Now().UTC().Add(-28 * 24 * time.Hour).Format("2006-01-02")
	}

	a.mu.RLock()
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	a.mu.RUnlock()
	if err != nil {
		return failure(404, "网站不存在")
	}
	cfg := a.seoSiteConfig(s.ID)

	var snap seoProviderSnapshot
	switch provider {
	case "google":
		if cfg.Google == nil || cfg.Google.SiteURL == "" || cfg.Google.ClientEmail == "" || cfg.Google.PrivateKey == "" {
			return failure(400, "尚未配置 Google Search Console 服务账号")
		}
		snap, err = a.fetchGoogleSearchConsole(r.Context(), *cfg.Google, in.From, in.To)
	case "bing":
		if cfg.Bing == nil || cfg.Bing.SiteURL == "" || cfg.Bing.APIKey == "" {
			return failure(400, "尚未配置 Bing Webmaster API Key")
		}
		snap, err = a.fetchBingWebmaster(r.Context(), *cfg.Bing)
	case "yandex":
		if cfg.Yandex == nil || cfg.Yandex.OAuthToken == "" {
			return failure(400, "尚未配置 Yandex Webmaster OAuth Token")
		}
		snap, err = a.fetchYandexWebmaster(r.Context(), s.Domain, *cfg.Yandex, in.From, in.To)
	default:
		return failure(400, "仅支持同步 Google、Bing 或 Yandex")
	}
	if err != nil {
		return err
	}

	a.mu.RLock()
	saveErr := a.saveSEOCacheProvider(r.Context(), s.ID, snap)
	a.mu.RUnlock()
	if saveErr != nil {
		return saveErr
	}
	return jsonResponse(w, map[string]any{
		"snapshot":      snap,
		"opportunities": computeSEOOpportunities(strings.ToUpper(provider[:1])+provider[1:], snap.Keywords),
	})
}

func (a *App) siteSEOPushPost(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("seo-push", a.clientIP(r), 10, time.Minute) {
		return failure(429, "推送过于频繁，请稍后再试")
	}
	var in struct {
		Provider string   `json:"provider"`
		URLs     []string `json:"urls"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))

	a.mu.RLock()
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	a.mu.RUnlock()
	if err != nil {
		return failure(404, "网站不存在")
	}
	urls, err := seoValidatePushURLs(in.URLs, s.Domain)
	if err != nil {
		return err
	}
	cfg := a.seoSiteConfig(s.ID)

	var entry seoPushLogEntry
	switch provider {
	case "indexnow":
		if cfg.IndexNow == nil || cfg.IndexNow.Key == "" {
			return failure(400, "尚未配置 IndexNow Key")
		}
		entry = a.pushIndexNow(r.Context(), s.Domain, *cfg.IndexNow, urls)
	case "baidu":
		if cfg.Baidu == nil || cfg.Baidu.SiteURL == "" || cfg.Baidu.Token == "" {
			return failure(400, "尚未配置百度普通收录 API Token")
		}
		entry = a.pushBaiduURLs(r.Context(), *cfg.Baidu, urls)
	default:
		return failure(400, "仅支持推送到 IndexNow 或百度收录")
	}

	a.mu.RLock()
	logs, saveErr := a.recordSEOPushLog(r.Context(), s.ID, entry)
	a.mu.RUnlock()
	if saveErr != nil {
		return saveErr
	}
	return jsonResponse(w, map[string]any{
		"entry":    entry,
		"pushLogs": logs,
	})
}

func (a *App) siteSEOImportsPost(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Provider string `json:"provider"`
		From     string `json:"from"`
		To       string `json:"to"`
		CSVText  string `json:"csvText"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	p := strings.ToLower(strings.TrimSpace(in.Provider))
	switch p {
	case "google", "bing", "yandex", "baidu":
	default:
		return failure(400, "请选择有效的数据来源（Google / Bing / Yandex / Baidu）")
	}
	if !validYYYYMMDD(in.From) || !validYYYYMMDD(in.To) || in.From > in.To {
		return failure(400, "请选择有效的开始和结束日期")
	}
	rows, err := parseSEOKeywordCSV(in.CSVText)
	if err != nil {
		return err
	}

	a.seoMu.Lock()
	defer a.seoMu.Unlock()
	cur := a.loadSEOImportsLocked(r.Context(), s.ID)
	nextID := int64(1)
	for _, b := range cur {
		if b.ID >= nextID {
			nextID = b.ID + 1
		}
	}
	batch := seoImportBatch{
		ID:         nextID,
		Provider:   p,
		From:       in.From,
		To:         in.To,
		ImportedAt: time.Now().UTC().Format(time.RFC3339),
		RowCount:   len(rows),
		Rows:       rows,
	}
	next := append([]seoImportBatch{batch}, cur...)
	if err := a.saveSEOImportsLocked(r.Context(), s.ID, next); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"batch": batch})
}

func (a *App) siteSEOImportGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return failure(400, "报告编号无效")
	}
	a.seoMu.Lock()
	cur := a.loadSEOImportsLocked(r.Context(), s.ID)
	a.seoMu.Unlock()
	for _, b := range cur {
		if b.ID == id {
			return jsonResponse(w, map[string]any{"batch": b})
		}
	}
	return failure(404, "导入记录不存在")
}

func (a *App) siteSEOImportDelete(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return failure(400, "报告编号无效")
	}
	a.seoMu.Lock()
	defer a.seoMu.Unlock()
	cur := a.loadSEOImportsLocked(r.Context(), s.ID)
	next := make([]seoImportBatch, 0, len(cur))
	found := false
	for _, b := range cur {
		if b.ID == id {
			found = true
			continue
		}
		next = append(next, b)
	}
	if !found {
		return failure(404, "导入记录不存在")
	}
	if err := a.saveSEOImportsLocked(r.Context(), s.ID, next); err != nil {
		return err
	}
	return jsonResponse(w, map[string]bool{"ok": true})
}
