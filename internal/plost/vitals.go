package plost

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const (
	vitalsRetention  = 90 * 24 * time.Hour
	vitalsMaxSamples = 3000
)

type vitalSample struct {
	At      int64    `json:"at"`
	Path    string   `json:"path"`
	Country string   `json:"country,omitempty"`
	Device  string   `json:"device"`
	LCP     *float64 `json:"lcp,omitempty"`
	INP     *float64 `json:"inp,omitempty"`
	CLS     *float64 `json:"cls,omitempty"`
	TTFB    *float64 `json:"ttfb,omitempty"`
}

func siteVitalsKey(siteID int64) string {
	return "site_vitals:" + strconvID(siteID)
}

func (a *App) loadVitalsSamplesLocked(ctx context.Context, siteID int64) []vitalSample {
	if a.vitalsCache == nil {
		a.vitalsCache = make(map[int64][]vitalSample)
	}
	if cached, ok := a.vitalsCache[siteID]; ok {
		return cached
	}
	raw := a.setting(ctx, siteVitalsKey(siteID), "")
	if raw == "" {
		a.vitalsCache[siteID] = nil
		return nil
	}
	var out []vitalSample
	if json.Unmarshal([]byte(raw), &out) != nil {
		a.vitalsCache[siteID] = nil
		return nil
	}
	a.vitalsCache[siteID] = out
	return out
}

func (a *App) loadVitalsSamples(ctx context.Context, siteID int64) []vitalSample {
	a.vitalsMu.Lock()
	cur := a.loadVitalsSamplesLocked(ctx, siteID)
	out := append([]vitalSample(nil), cur...)
	a.vitalsMu.Unlock()
	return out
}

func (a *App) deleteSiteVitals(ctx context.Context, siteID int64) {
	a.vitalsFlushMu.Lock()
	defer a.vitalsFlushMu.Unlock()

	a.vitalsMu.Lock()
	delete(a.vitalsCache, siteID)
	delete(a.vitalsDirty, siteID)
	a.vitalsMu.Unlock()

	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteVitalsKey(siteID))
}

func boundedVital(v *float64, maxVal float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > maxVal {
		return nil
	}
	val := math.Round(*v*1000) / 1000
	return &val
}

func (a *App) recordVitalSample(ctx context.Context, siteID int64, s vitalSample) error {
	if !a.plugin("vitals", siteID) {
		return nil
	}
	cutoff := time.Now().Add(-vitalsRetention).Unix()
	a.vitalsMu.Lock()
	defer a.vitalsMu.Unlock()

	cur := a.loadVitalsSamplesLocked(ctx, siteID)
	kept := make([]vitalSample, 0, len(cur)+1)
	for _, item := range cur {
		if item.At >= cutoff {
			kept = append(kept, item)
		}
	}
	kept = append(kept, s)
	if len(kept) > vitalsMaxSamples {
		kept = kept[len(kept)-vitalsMaxSamples:]
	}
	a.vitalsCache[siteID] = kept
	if a.vitalsDirty == nil {
		a.vitalsDirty = make(map[int64]bool)
	}
	a.vitalsDirty[siteID] = true
	return nil
}

func (a *App) flushVitals(ctx context.Context) {
	a.vitalsFlushMu.Lock()
	defer a.vitalsFlushMu.Unlock()

	type pendingVitals struct {
		siteID  int64
		samples []vitalSample
	}
	a.vitalsMu.Lock()
	if len(a.vitalsDirty) == 0 {
		a.vitalsMu.Unlock()
		return
	}
	pending := make([]pendingVitals, 0, len(a.vitalsDirty))
	for siteID := range a.vitalsDirty {
		pending = append(pending, pendingVitals{
			siteID:  siteID,
			samples: append([]vitalSample(nil), a.vitalsCache[siteID]...),
		})
	}
	clear(a.vitalsDirty)
	a.vitalsMu.Unlock()

	for _, item := range pending {
		b, err := json.Marshal(item.samples)
		if err == nil {
			err = a.setSetting(ctx, siteVitalsKey(item.siteID), string(b))
		}
		if err != nil {
			a.vitalsMu.Lock()
			if _, exists := a.vitalsCache[item.siteID]; exists {
				if a.vitalsDirty == nil {
					a.vitalsDirty = make(map[int64]bool)
				}
				a.vitalsDirty[item.siteID] = true
			}
			a.vitalsMu.Unlock()
		}
	}
}

func (a *App) collectVital(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
	w.Header().Set("Access-Control-Max-Age", "86400")
	if o := r.Header.Get("Origin"); o != "" && o != "null" {
		w.Header().Set("Access-Control-Allow-Origin", o)
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !a.collectLimits.allow(a.clientIP(r)) {
		a.ingestStats.rateLimited.Add(1)
		w.Header().Set("Retry-After", "60")
		writeError(w, failure(429, "请求过于频繁"))
		return
	}
	ua := r.UserAgent()
	if isBot(ua) {
		accepted(w, r)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	b, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, failure(413, "请求过大"))
		return
	}
	var in struct {
		D      string   `json:"d"`
		Domain string   `json:"domain"`
		U      string   `json:"u"`
		URL    string   `json:"url"`
		LCP    *float64 `json:"lcp"`
		INP    *float64 `json:"inp"`
		CLS    *float64 `json:"cls"`
		TTFB   *float64 `json:"ttfb"`
		W      int      `json:"w"`
	}
	if json.Unmarshal(b, &in) != nil {
		writeError(w, failure(400, "请求格式无效"))
		return
	}
	rawURL := in.U
	if rawURL == "" {
		rawURL = in.URL
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || len(rawURL) > 8192 {
		writeError(w, failure(400, "页面地址无效"))
		return
	}
	lcp := boundedVital(in.LCP, 60_000)
	inp := boundedVital(in.INP, 60_000)
	cls := boundedVital(in.CLS, 10)
	ttfb := boundedVital(in.TTFB, 60_000)
	if lcp == nil && inp == nil && cls == nil && ttfb == nil {
		accepted(w, r)
		return
	}

	pageHost := canonicalHost(u.Hostname())
	domain := in.D
	if domain == "" {
		domain = in.Domain
	}
	if domain == "" {
		domain = u.Hostname()
	}
	domain, err = normalizeDomain(domain)
	if err != nil {
		accepted(w, r)
		return
	}
	var originHost string
	var hasOrigin bool
	if o := r.Header.Get("Origin"); o != "" {
		orig, err := url.Parse(o)
		if err != nil || (orig.Scheme != "http" && orig.Scheme != "https") {
			accepted(w, r)
			return
		}
		originHost = canonicalHost(orig.Hostname())
		hasOrigin = true
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	a.collectMu.RLock()
	defer a.collectMu.RUnlock()
	a.mu.RLock()
	epoch := a.epoch
	a.mu.RUnlock()
	cached, found, err := a.lookupSite(ctx, domain, pageHost, epoch)
	if err != nil {
		writeError(w, err)
		return
	}
	if !found || !cached.matchesHost(pageHost) || (hasOrigin && !cached.matchesHost(originHost)) {
		accepted(w, r)
		return
	}
	pathname := u.EscapedPath()
	if decoded, e := url.PathUnescape(pathname); e == nil && decoded != "" {
		pathname = decoded
	}
	if pathname == "" {
		pathname = "/"
	}
	if cached.matchesExcludedPath(pathname) {
		accepted(w, r)
		return
	}
	_, _, device := parseUA(ua)
	if device != "Tablet" && device != "Mobile" && in.W > 0 && in.W < 768 {
		device = "Mobile"
	}
	now := time.Now()
	country := a.requestCountry(r, now)
	_ = a.recordVitalSample(ctx, cached.site.ID, vitalSample{
		At:      now.Unix(),
		Path:    short(pathname, 512),
		Country: country,
		Device:  device,
		LCP:     lcp,
		INP:     inp,
		CLS:     cls,
		TTFB:    ttfb,
	})
	accepted(w, r)
}

type vitalMetricSummary struct {
	P75    *float64 `json:"p75"`
	Status string   `json:"status"` // "good" | "needs-improvement" | "poor" | "unknown"
	Count  int      `json:"count"`
}

type vitalDeviceSummary struct {
	Device string   `json:"device"`
	Count  int      `json:"count"`
	LCP    *float64 `json:"lcp"`
	INP    *float64 `json:"inp"`
	CLS    *float64 `json:"cls"`
	TTFB   *float64 `json:"ttfb"`
}

type vitalPageSummary struct {
	Path  string   `json:"path"`
	Count int      `json:"count"`
	LCP   *float64 `json:"lcp"`
	INP   *float64 `json:"inp"`
	CLS   *float64 `json:"cls"`
	TTFB  *float64 `json:"ttfb"`
}

type vitalsReport struct {
	Samples  int                  `json:"samples"`
	LCP      vitalMetricSummary   `json:"lcp"`
	INP      vitalMetricSummary   `json:"inp"`
	CLS      vitalMetricSummary   `json:"cls"`
	TTFB     vitalMetricSummary   `json:"ttfb"`
	ByDevice []vitalDeviceSummary `json:"byDevice"`
	ByPage   []vitalPageSummary   `json:"byPage"`
}

func percentile75(vals []float64, decimals int) *float64 {
	if len(vals) == 0 {
		return nil
	}
	cp := slicesClone(vals)
	sort.Float64s(cp)
	idx := int(math.Ceil(0.75*float64(len(cp)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	pow := math.Pow10(decimals)
	v := math.Round(cp[idx]*pow) / pow
	return &v
}

func slicesClone(in []float64) []float64 {
	out := make([]float64, len(in))
	copy(out, in)
	return out
}

func vitalStatus(metric string, p75 *float64) string {
	if p75 == nil {
		return "unknown"
	}
	v := *p75
	switch metric {
	case "lcp":
		if v <= 2500 {
			return "good"
		}
		if v <= 4000 {
			return "needs-improvement"
		}
		return "poor"
	case "inp":
		if v <= 200 {
			return "good"
		}
		if v <= 500 {
			return "needs-improvement"
		}
		return "poor"
	case "cls":
		if v <= 0.1 {
			return "good"
		}
		if v <= 0.25 {
			return "needs-improvement"
		}
		return "poor"
	case "ttfb":
		if v <= 800 {
			return "good"
		}
		if v <= 1800 {
			return "needs-improvement"
		}
		return "poor"
	default:
		return "unknown"
	}
}

func (a *App) buildVitalsReport(ctx context.Context, site Site, rng Range, q url.Values) vitalsReport {
	if !a.plugin("vitals", site.ID) {
		return vitalsReport{}
	}
	all := a.loadVitalsSamples(ctx, site.ID)

	fromUnix := rng.From.Unix()
	toUnix := rng.To.Unix()
	if rng.eventCutoff != 0 && rng.eventCutoff < toUnix {
		toUnix = rng.eventCutoff
	}
	pageF := q.Get("page")
	deviceF := q.Get("device")
	countryF := strings.ToUpper(q.Get("country"))

	type groupVals struct {
		count               int
		lcp, inp, cls, ttfb []float64
	}
	var overall groupVals
	byDev := map[string]*groupVals{}
	byPage := map[string]*groupVals{}

	add := func(g *groupVals, s vitalSample) {
		g.count++
		if s.LCP != nil {
			g.lcp = append(g.lcp, *s.LCP)
		}
		if s.INP != nil {
			g.inp = append(g.inp, *s.INP)
		}
		if s.CLS != nil {
			g.cls = append(g.cls, *s.CLS)
		}
		if s.TTFB != nil {
			g.ttfb = append(g.ttfb, *s.TTFB)
		}
	}

	for _, s := range all {
		if s.At < fromUnix || s.At >= toUnix {
			continue
		}
		if pageF != "" && s.Path != pageF {
			continue
		}
		if deviceF != "" && s.Device != deviceF {
			continue
		}
		if countryF != "" && !strings.EqualFold(s.Country, countryF) {
			continue
		}
		add(&overall, s)
		d := byDev[s.Device]
		if d == nil {
			d = &groupVals{}
			byDev[s.Device] = d
		}
		add(d, s)
		p := byPage[s.Path]
		if p == nil {
			p = &groupVals{}
			byPage[s.Path] = p
		}
		add(p, s)
	}

	lcpP75 := percentile75(overall.lcp, 0)
	inpP75 := percentile75(overall.inp, 0)
	clsP75 := percentile75(overall.cls, 3)
	ttfbP75 := percentile75(overall.ttfb, 0)

	rep := vitalsReport{
		Samples:  overall.count,
		LCP:      vitalMetricSummary{P75: lcpP75, Status: vitalStatus("lcp", lcpP75), Count: len(overall.lcp)},
		INP:      vitalMetricSummary{P75: inpP75, Status: vitalStatus("inp", inpP75), Count: len(overall.inp)},
		CLS:      vitalMetricSummary{P75: clsP75, Status: vitalStatus("cls", clsP75), Count: len(overall.cls)},
		TTFB:     vitalMetricSummary{P75: ttfbP75, Status: vitalStatus("ttfb", ttfbP75), Count: len(overall.ttfb)},
		ByDevice: []vitalDeviceSummary{},
		ByPage:   []vitalPageSummary{},
	}

	for _, dev := range []string{"Desktop", "Mobile", "Tablet"} {
		if g := byDev[dev]; g != nil && g.count > 0 {
			rep.ByDevice = append(rep.ByDevice, vitalDeviceSummary{
				Device: dev,
				Count:  g.count,
				LCP:    percentile75(g.lcp, 0),
				INP:    percentile75(g.inp, 0),
				CLS:    percentile75(g.cls, 3),
				TTFB:   percentile75(g.ttfb, 0),
			})
		}
	}
	for path, g := range byPage {
		rep.ByPage = append(rep.ByPage, vitalPageSummary{
			Path:  path,
			Count: g.count,
			LCP:   percentile75(g.lcp, 0),
			INP:   percentile75(g.inp, 0),
			CLS:   percentile75(g.cls, 3),
			TTFB:  percentile75(g.ttfb, 0),
		})
	}
	sort.Slice(rep.ByPage, func(i, j int) bool {
		if rep.ByPage[i].Count != rep.ByPage[j].Count {
			return rep.ByPage[i].Count > rep.ByPage[j].Count
		}
		return rep.ByPage[i].Path < rep.ByPage[j].Path
	})
	if len(rep.ByPage) > 15 {
		rep.ByPage = rep.ByPage[:15]
	}
	return rep
}

func (a *App) siteVitalsGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	return jsonResponse(w, a.buildVitalsReport(r.Context(), s, rng.asOf(time.Now()), q))
}
