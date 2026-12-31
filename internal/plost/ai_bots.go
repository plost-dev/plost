package plost

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

const (
	aiBotsRetention   = 90 * 24 * time.Hour
	aiBotsMaxBuckets  = 4000
	aiBotsMaxRecent   = 40
	aiBotPushMaxBatch = 100
)

type aiBotHitInput struct {
	At           int64
	Bot          string
	Vendor       string
	Category     string
	Path         string
	Status       int
	Verification string
}

type aiBotBucket struct {
	Hour     int64  `json:"hour"`
	Bot      string `json:"bot"`
	Vendor   string `json:"vendor"`
	Category string `json:"category"`
	Path     string `json:"path"`
	Hits     int64  `json:"hits"`
	Verified int64  `json:"verified"`
	Spoof    int64  `json:"spoof"`
}

type aiBotSample struct {
	At           int64  `json:"at"`
	Bot          string `json:"bot"`
	Vendor       string `json:"vendor"`
	Category     string `json:"category"`
	Path         string `json:"path"`
	Status       int    `json:"status,omitempty"`
	Verification string `json:"verification"`
}

type aiBotState struct {
	Buckets []aiBotBucket `json:"buckets"`
	Recent  []aiBotSample `json:"recent"`
}

func siteAIBotsKey(siteID int64) string {
	return "site_ai_bots:" + strconvID(siteID)
}

func (a *App) loadAIBotStateLocked(ctx context.Context, siteID int64) aiBotState {
	if a.aiBotsCache == nil {
		a.aiBotsCache = make(map[int64]aiBotState)
	}
	if cached, ok := a.aiBotsCache[siteID]; ok {
		return cached
	}
	raw := a.setting(ctx, siteAIBotsKey(siteID), "")
	if raw == "" {
		a.aiBotsCache[siteID] = aiBotState{}
		return aiBotState{}
	}
	var st aiBotState
	if json.Unmarshal([]byte(raw), &st) != nil {
		a.aiBotsCache[siteID] = aiBotState{}
		return aiBotState{}
	}
	a.aiBotsCache[siteID] = st
	return st
}

func (a *App) loadAIBotState(ctx context.Context, siteID int64) aiBotState {
	a.aiBotsMu.Lock()
	st := a.loadAIBotStateLocked(ctx, siteID)
	out := aiBotState{
		Buckets: append([]aiBotBucket(nil), st.Buckets...),
		Recent:  append([]aiBotSample(nil), st.Recent...),
	}
	a.aiBotsMu.Unlock()
	return out
}

func (a *App) deleteSiteAIBots(ctx context.Context, siteID int64) {
	a.aiBotsFlushMu.Lock()
	defer a.aiBotsFlushMu.Unlock()

	a.aiBotsMu.Lock()
	delete(a.aiBotsCache, siteID)
	delete(a.aiBotsDirty, siteID)
	a.aiBotsMu.Unlock()

	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteAIBotsKey(siteID))
}

func normalizeBotPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/"
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		if u, err := url.Parse(raw); err == nil && u.Path != "" {
			raw = u.Path
		}
	}
	if !strings.HasPrefix(raw, "/") {
		raw = "/" + raw
	}
	return short(raw, 512)
}

func (a *App) recordAIBotHits(ctx context.Context, siteID int64, hits []aiBotHitInput) error {
	if !a.plugin("bots", siteID) {
		return nil
	}
	if len(hits) == 0 {
		return nil
	}
	cutoffHour := (time.Now().Add(-aiBotsRetention).Unix() / 3600) * 3600

	a.aiBotsMu.Lock()
	defer a.aiBotsMu.Unlock()

	st := a.loadAIBotStateLocked(ctx, siteID)
	type bKey struct {
		hour     int64
		bot      string
		category string
		path     string
	}
	byKey := make(map[bKey]int, len(st.Buckets)+len(hits))
	kept := make([]aiBotBucket, 0, len(st.Buckets)+len(hits))
	for _, b := range st.Buckets {
		if b.Hour < cutoffHour || b.Hits <= 0 {
			continue
		}
		k := bKey{b.Hour, b.Bot, b.Category, b.Path}
		if idx, ok := byKey[k]; ok {
			kept[idx].Hits += b.Hits
			kept[idx].Verified += b.Verified
			kept[idx].Spoof += b.Spoof
			continue
		}
		byKey[k] = len(kept)
		kept = append(kept, b)
	}

	recent := st.Recent
	for _, h := range hits {
		at := h.At
		if at <= 0 {
			at = time.Now().Unix()
		}
		hour := (at / 3600) * 3600
		if hour < cutoffHour {
			continue
		}
		path := normalizeBotPath(h.Path)
		k := bKey{hour, h.Bot, h.Category, path}
		var verDelta, spoofDelta int64
		if h.Verification == "verified" {
			verDelta = 1
		} else if h.Verification == "spoof_suspected" {
			spoofDelta = 1
		}
		if idx, ok := byKey[k]; ok {
			kept[idx].Hits++
			kept[idx].Verified += verDelta
			kept[idx].Spoof += spoofDelta
		} else {
			byKey[k] = len(kept)
			kept = append(kept, aiBotBucket{
				Hour:     hour,
				Bot:      h.Bot,
				Vendor:   h.Vendor,
				Category: h.Category,
				Path:     path,
				Hits:     1,
				Verified: verDelta,
				Spoof:    spoofDelta,
			})
		}
		recent = append([]aiBotSample{{
			At:           at,
			Bot:          h.Bot,
			Vendor:       h.Vendor,
			Category:     h.Category,
			Path:         path,
			Status:       h.Status,
			Verification: h.Verification,
		}}, recent...)
	}

	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Hour != kept[j].Hour {
			return kept[i].Hour > kept[j].Hour
		}
		return kept[i].Hits > kept[j].Hits
	})
	if len(kept) > aiBotsMaxBuckets {
		kept = kept[:aiBotsMaxBuckets]
	}
	if len(recent) > aiBotsMaxRecent {
		recent = recent[:aiBotsMaxRecent]
	}

	a.aiBotsCache[siteID] = aiBotState{Buckets: kept, Recent: recent}
	if a.aiBotsDirty == nil {
		a.aiBotsDirty = make(map[int64]bool)
	}
	a.aiBotsDirty[siteID] = true
	return nil
}

func (a *App) flushAIBots(ctx context.Context) {
	a.aiBotsFlushMu.Lock()
	defer a.aiBotsFlushMu.Unlock()

	type pendingBots struct {
		siteID int64
		state  aiBotState
	}
	a.aiBotsMu.Lock()
	if len(a.aiBotsDirty) == 0 {
		a.aiBotsMu.Unlock()
		return
	}
	pending := make([]pendingBots, 0, len(a.aiBotsDirty))
	for siteID := range a.aiBotsDirty {
		cached := a.aiBotsCache[siteID]
		pending = append(pending, pendingBots{
			siteID: siteID,
			state: aiBotState{
				Buckets: append([]aiBotBucket(nil), cached.Buckets...),
				Recent:  append([]aiBotSample(nil), cached.Recent...),
			},
		})
	}
	clear(a.aiBotsDirty)
	a.aiBotsMu.Unlock()

	for _, item := range pending {
		encoded, err := json.Marshal(item.state)
		if err == nil {
			err = a.setSetting(ctx, siteAIBotsKey(item.siteID), string(encoded))
		}
		if err != nil {
			a.aiBotsMu.Lock()
			if _, exists := a.aiBotsCache[item.siteID]; exists {
				if a.aiBotsDirty == nil {
					a.aiBotsDirty = make(map[int64]bool)
				}
				a.aiBotsDirty[item.siteID] = true
			}
			a.aiBotsMu.Unlock()
		}
	}
}

// captureAIBotFromCollect best-effort logs AI crawler / scraper hits arriving on ingestion endpoints
// without writing to events_v2 or ever delaying/failing the 202 response.
func (a *App) captureAIBotFromCollect(r *http.Request, data map[string]json.RawMessage, ua string) {
	if !a.plugin("bots", 0) {
		return
	}
	bot, ok := eventingest.ClassifyGeneralBot(ua)
	if !ok {
		return
	}
	u, err := url.Parse(first(data, "u", "url"))
	if err != nil || u.Hostname() == "" {
		return
	}
	pageHost := canonicalHost(u.Hostname())
	domain := first(data, "d", "domain")
	if domain == "" {
		domain = u.Hostname()
	}
	domain, err = normalizeDomain(domain)
	if err != nil {
		return
	}
	a.mu.RLock()
	epoch := a.epoch
	a.mu.RUnlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	cached, found, err := a.lookupSite(ctx, domain, pageHost, epoch)
	if err != nil || !found || !a.plugin("bots", cached.site.ID) || !cached.matchesHost(pageHost) {
		return
	}
	var ipStr string
	if addr, _ := a.visitorAddr(r); addr.IsValid() {
		ipStr = addr.String()
	}
	ver := eventingest.VerifyAIBotIP(bot.Name, ipStr)
	_ = a.recordAIBotHits(ctx, cached.site.ID, []aiBotHitInput{{
		At:           time.Now().Unix(),
		Bot:          bot.Name,
		Vendor:       bot.Vendor,
		Category:     bot.Category,
		Path:         u.Path,
		Status:       200,
		Verification: ver,
	}})
}

func (a *App) captureStealthCrawlerHit(r *http.Request, domain, pageHost, path string) {
	if !a.plugin("bots", 0) {
		return
	}
	a.mu.RLock()
	epoch := a.epoch
	a.mu.RUnlock()
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	cached, found, err := a.lookupSite(ctx, domain, pageHost, epoch)
	if err != nil || !found || !a.plugin("bots", cached.site.ID) || !cached.matchesHost(pageHost) {
		return
	}
	_ = a.recordAIBotHits(ctx, cached.site.ID, []aiBotHitInput{{
		At:           time.Now().Unix(),
		Bot:          "Stealth-Crawler",
		Vendor:       "Automated",
		Category:     "scraper",
		Path:         path,
		Status:       200,
		Verification: "spoof_suspected",
	}})
}

func (a *App) botHitAPI(w http.ResponseWriter, r *http.Request) error {
	site, _, err := a.authenticateV1(w, r, "bot-hit", 600)
	if err != nil {
		return err
	}
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return failure(413, "请求过大")
	}

	type rawHit struct {
		UA     string `json:"ua"`
		Path   string `json:"path"`
		URL    string `json:"url"`
		Status int    `json:"status"`
		IP     string `json:"ip"`
		At     int64  `json:"at"`
	}
	var items []rawHit
	trimmed := strings.TrimSpace(string(body))
	if strings.HasPrefix(trimmed, "[") {
		if json.Unmarshal(body, &items) != nil {
			return failure(400, "请求格式无效")
		}
	} else {
		var wrapper struct {
			Hits []rawHit `json:"hits"`
			rawHit
		}
		if json.Unmarshal(body, &wrapper) != nil {
			return failure(400, "请求格式无效")
		}
		if len(wrapper.Hits) > 0 {
			items = wrapper.Hits
		} else {
			items = []rawHit{wrapper.rawHit}
		}
	}
	if len(items) == 0 || len(items) > aiBotPushMaxBatch {
		return failure(400, "单次批量记录需在 1 到 100 条之间")
	}

	var matched []aiBotHitInput
	ignored := 0
	for _, item := range items {
		bot, ok := eventingest.ClassifyGeneralBot(item.UA)
		if !ok {
			ignored++
			continue
		}
		path := item.Path
		if path == "" {
			path = item.URL
		}
		ver := eventingest.VerifyAIBotIP(bot.Name, item.IP)
		at := item.At
		if at > 1e12 {
			at = at / 1000 // tolerate millisecond unix timestamps
		}
		matched = append(matched, aiBotHitInput{
			At:           at,
			Bot:          bot.Name,
			Vendor:       bot.Vendor,
			Category:     bot.Category,
			Path:         path,
			Status:       item.Status,
			Verification: ver,
		})
	}
	if err := a.recordAIBotHits(r.Context(), site.ID, matched); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{
		"ok":       true,
		"recorded": len(matched),
		"ignored":  ignored,
	})
}

type aiBotReport struct {
	TotalHits    int64 `json:"totalHits"`
	VerifiedHits int64 `json:"verifiedHits"`
	SpoofHits    int64 `json:"spoofHits"`
	ByCategory   []struct {
		Category string `json:"category"`
		Hits     int64  `json:"hits"`
	} `json:"byCategory"`
	ByBot []struct {
		Bot      string `json:"bot"`
		Vendor   string `json:"vendor"`
		Category string `json:"category"`
		Hits     int64  `json:"hits"`
		Verified int64  `json:"verified"`
		Spoof    int64  `json:"spoof"`
	} `json:"byBot"`
	ByPage []Row `json:"byPage"`
	Series []struct {
		At       int64 `json:"at"`
		Hits     int64 `json:"hits"`
		Training int64 `json:"training"`
		Search   int64 `json:"search"`
		User     int64 `json:"user"`
	} `json:"series"`
	Recent []aiBotSample `json:"recent"`
}

func (a *App) buildAIBotsReport(ctx context.Context, site Site, rng Range, pageFilter string) aiBotReport {
	if !a.plugin("bots", site.ID) {
		return aiBotReport{}
	}
	st := a.loadAIBotState(ctx, site.ID)

	fromUnix := rng.From.Unix()
	toUnix := rng.To.Unix()
	if rng.eventCutoff != 0 && rng.eventCutoff < toUnix {
		toUnix = rng.eventCutoff
	}

	var out aiBotReport
	catTotals := map[string]int64{}
	type botAgg struct {
		vendor, category string
		hits             int64
		verified         int64
		spoof            int64
	}
	bots := map[string]*botAgg{}
	pages := map[string]int64{}
	hourly := rng.To.Sub(rng.From) <= 48*time.Hour
	seriesMap := map[int64]*struct {
		hits, training, search, user int64
	}{}

	for _, b := range st.Buckets {
		if b.Hour < fromUnix-3599 || b.Hour >= toUnix {
			continue
		}
		if pageFilter != "" && b.Path != pageFilter {
			continue
		}
		out.TotalHits += b.Hits
		out.VerifiedHits += b.Verified
		out.SpoofHits += b.Spoof
		catTotals[b.Category] += b.Hits

		agg := bots[b.Bot]
		if agg == nil {
			agg = &botAgg{vendor: b.Vendor, category: b.Category}
			bots[b.Bot] = agg
		}
		agg.hits += b.Hits
		agg.verified += b.Verified
		agg.spoof += b.Spoof

		pages[b.Path] += b.Hits

		bucketAt := b.Hour
		if !hourly {
			loc, err := time.LoadLocation(site.Timezone)
			if err != nil {
				loc = time.UTC
			}
			t := time.Unix(b.Hour, 0).In(loc)
			bucketAt = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).Unix()
		}
		s := seriesMap[bucketAt]
		if s == nil {
			s = &struct{ hits, training, search, user int64 }{}
			seriesMap[bucketAt] = s
		}
		s.hits += b.Hits
		switch b.Category {
		case "training":
			s.training += b.Hits
		case "search":
			s.search += b.Hits
		case "user":
			s.user += b.Hits
		}
	}

	cats := []string{"user", "search", "training"}
	if catTotals["scraper"] > 0 {
		cats = append(cats, "scraper")
	}
	for _, cat := range cats {
		out.ByCategory = append(out.ByCategory, struct {
			Category string `json:"category"`
			Hits     int64  `json:"hits"`
		}{Category: cat, Hits: catTotals[cat]})
	}

	for name, agg := range bots {
		out.ByBot = append(out.ByBot, struct {
			Bot      string `json:"bot"`
			Vendor   string `json:"vendor"`
			Category string `json:"category"`
			Hits     int64  `json:"hits"`
			Verified int64  `json:"verified"`
			Spoof    int64  `json:"spoof"`
		}{Bot: name, Vendor: agg.vendor, Category: agg.category, Hits: agg.hits, Verified: agg.verified, Spoof: agg.spoof})
	}
	sort.Slice(out.ByBot, func(i, j int) bool {
		if out.ByBot[i].Hits != out.ByBot[j].Hits {
			return out.ByBot[i].Hits > out.ByBot[j].Hits
		}
		return out.ByBot[i].Bot < out.ByBot[j].Bot
	})
	if out.ByBot == nil {
		out.ByBot = []struct {
			Bot      string `json:"bot"`
			Vendor   string `json:"vendor"`
			Category string `json:"category"`
			Hits     int64  `json:"hits"`
			Verified int64  `json:"verified"`
			Spoof    int64  `json:"spoof"`
		}{}
	}

	out.ByPage = make([]Row, 0, len(pages))
	for p, h := range pages {
		out.ByPage = append(out.ByPage, Row{Name: p, Value: h})
	}
	sort.Slice(out.ByPage, func(i, j int) bool {
		if out.ByPage[i].Value != out.ByPage[j].Value {
			return out.ByPage[i].Value > out.ByPage[j].Value
		}
		return out.ByPage[i].Name < out.ByPage[j].Name
	})
	if len(out.ByPage) > 20 {
		out.ByPage = out.ByPage[:20]
	}

	keys := make([]int64, 0, len(seriesMap))
	for k := range seriesMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out.Series = make([]struct {
		At       int64 `json:"at"`
		Hits     int64 `json:"hits"`
		Training int64 `json:"training"`
		Search   int64 `json:"search"`
		User     int64 `json:"user"`
	}, 0, len(keys))
	for _, k := range keys {
		s := seriesMap[k]
		out.Series = append(out.Series, struct {
			At       int64 `json:"at"`
			Hits     int64 `json:"hits"`
			Training int64 `json:"training"`
			Search   int64 `json:"search"`
			User     int64 `json:"user"`
		}{At: k, Hits: s.hits, Training: s.training, Search: s.search, User: s.user})
	}

	out.Recent = make([]aiBotSample, 0, len(st.Recent))
	for _, r := range st.Recent {
		if r.At >= fromUnix && r.At < toUnix && (pageFilter == "" || r.Path == pageFilter) {
			out.Recent = append(out.Recent, r)
		}
	}
	return out
}

func (a *App) siteAIBotsGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	rep := a.buildAIBotsReport(r.Context(), s, rng.asOf(time.Now()), q.Get("page"))
	return jsonResponse(w, rep)
}
