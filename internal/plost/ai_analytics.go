package plost

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

type aiInsightsSummary struct {
	TotalVisitors         int64   `json:"totalVisitors"`
	AIVisitors            int64   `json:"aiVisitors"`
	AISharePct            float64 `json:"aiSharePct"`
	AIConversionRate      float64 `json:"aiConversionRate"`
	OverallConversionRate float64 `json:"overallConversionRate"`
	AIAvgDuration         float64 `json:"aiAvgDuration"`
	OverallAvgDuration    float64 `json:"overallAvgDuration"`
}

type aiChannelStat struct {
	Channel        string  `json:"channel"`
	Visitors       int64   `json:"visitors"`
	Visits         int64   `json:"visits"`
	Pageviews      int64   `json:"pageviews"`
	BounceRate     float64 `json:"bounceRate"`
	AvgDuration    float64 `json:"avgDuration"`
	Conversions    int64   `json:"conversions"`
	ConversionRate float64 `json:"conversionRate"`
}

type aiSourceStat struct {
	Name           string  `json:"name"`
	Visitors       int64   `json:"visitors"`
	Visits         int64   `json:"visits"`
	Pageviews      int64   `json:"pageviews"`
	BounceRate     float64 `json:"bounceRate"`
	AvgDuration    float64 `json:"avgDuration"`
	Conversions    int64   `json:"conversions"`
	ConversionRate float64 `json:"conversionRate"`
}

type aiLandingStat struct {
	Path           string  `json:"path"`
	Visitors       int64   `json:"visitors"`
	Pageviews      int64   `json:"pageviews"`
	Conversions    int64   `json:"conversions"`
	ConversionRate float64 `json:"conversionRate"`
}

type aiInsightsReport struct {
	Summary        aiInsightsSummary `json:"summary"`
	Channels       []aiChannelStat   `json:"channels"`
	AISources      []aiSourceStat    `json:"aiSources"`
	AILandingPages []aiLandingStat   `json:"aiLandingPages"`
}

func isConversionEvent(name string) bool {
	return name != "" && name != "pageview" && name != "404" && name != "Outbound Link: Click" && name != "File Download" && name != "Scroll Depth" && name != "Button Click"
}

func sessionMatchesEntryFilters(channel, source, utmSource, utmMedium, utmCampaign string, q url.Values) bool {
	check := func(key, got string, maxLen int) bool {
		values, ok := q[key]
		if !ok || len(values) == 0 || values[0] == "" {
			return true
		}
		return got == short(values[0], maxLen)
	}
	return check("channel", channel, 64) &&
		check("source", source, 2048) &&
		check("utm_source", utmSource, 2048) &&
		check("utm_medium", utmMedium, 2048) &&
		check("utm_campaign", utmCampaign, 2048)
}

func (a *App) computeAIInsights(ctx context.Context, site Site, rng Range, q url.Values) (aiInsightsReport, error) {
	var goals []SiteGoal
	if a.plugin("product", site.ID) {
		goals = a.loadSiteGoals(ctx, site.ID)
	}
	var singleGoals []GoalStep
	var funnelGoals [][]GoalStep
	for _, g := range goals {
		if g.Type == "funnel" && len(g.Steps) >= 2 {
			funnelGoals = append(funnelGoals, g.Steps)
		} else if (g.Type == "page" || g.Type == "event") && g.Value != "" {
			singleGoals = append(singleGoals, GoalStep{Kind: g.Type, Value: g.Value})
		}
	}

	baseQ, hasEntryFilter := splitEntryFilters(q)
	baseW, baseArgs := where(site.ID, rng, baseQ)
	rows, err := a.rdb.QueryContext(ctx,
		"SELECT timestamp,name,pathname,referrer_source,utm_source,utm_medium,utm_campaign,"+visitorSQL+","+visitSQL+" FROM events_v2 WHERE "+baseW+" ORDER BY timestamp ASC,id ASC LIMIT 500000",
		baseArgs...,
	)
	if err != nil {
		return aiInsightsReport{}, err
	}
	defer rows.Close()

	type sesState struct {
		vis          string
		channel      string
		source       string
		utmSource    string
		utmMedium    string
		utmCampaign  string
		landingPage  string
		pvCount      int64
		minPV        int64
		maxPV        int64
		converted    bool
		hasPV        bool
		funnelStages []int
	}
	sessions := map[string]*sesState{}
	order := []string{}

	for rows.Next() {
		var ts int64
		var name, path, src, utmSrc, med, utmCamp, vis, ses string
		if err := rows.Scan(&ts, &name, &path, &src, &utmSrc, &med, &utmCamp, &vis, &ses); err != nil {
			return aiInsightsReport{}, err
		}
		if ses == "" {
			ses = vis
		}
		st := sessions[ses]
		if st == nil {
			ch := eventingest.ClassifyChannel(src, med)
			st = &sesState{
				vis:          vis,
				channel:      ch,
				source:       src,
				utmSource:    utmSrc,
				utmMedium:    med,
				utmCampaign:  utmCamp,
				funnelStages: make([]int, len(funnelGoals)),
			}
			sessions[ses] = st
			order = append(order, ses)
		}
		if name == "pageview" {
			if !st.hasPV {
				st.hasPV = true
				st.landingPage = path
				st.channel = eventingest.ClassifyChannel(src, med)
				st.source = src
				st.utmSource = utmSrc
				st.utmMedium = med
				st.utmCampaign = utmCamp
				st.minPV = ts
				st.maxPV = ts
			} else {
				if ts < st.minPV {
					st.minPV = ts
				}
				if ts > st.maxPV {
					st.maxPV = ts
				}
			}
			st.pvCount++
		} else if isConversionEvent(name) {
			st.converted = true
		}
		if !st.converted {
			for _, g := range singleGoals {
				if stepMatches(g, name, path) {
					st.converted = true
					break
				}
			}
		}
		if !st.converted {
			for fi, steps := range funnelGoals {
				stage := st.funnelStages[fi]
				if stage < len(steps) && stepMatches(steps[stage], name, path) {
					stage++
					st.funnelStages[fi] = stage
					if stage == len(steps) {
						st.converted = true
					}
				}
			}
		}
	}
	if err := rows.Err(); err != nil {
		return aiInsightsReport{}, err
	}

	type bucketAgg struct {
		visitors    map[string]struct{}
		convVis     map[string]struct{}
		visits      int64
		pageviews   int64
		bounces     int64
		totalDurSec int64
	}
	newAgg := func() *bucketAgg {
		return &bucketAgg{visitors: map[string]struct{}{}, convVis: map[string]struct{}{}}
	}

	overallVis := map[string]struct{}{}
	overallConvVis := map[string]struct{}{}
	var overallVisits, overallDurSec int64
	aiVis := map[string]struct{}{}
	aiConvVis := map[string]struct{}{}
	var aiVisits, aiDurSec int64

	chMap := map[string]*bucketAgg{}
	aiSrcMap := map[string]*bucketAgg{}
	aiLandMap := map[string]*bucketAgg{}

	addTo := func(m map[string]*bucketAgg, key string, st *sesState, dur int64) {
		b := m[key]
		if b == nil {
			b = newAgg()
			m[key] = b
		}
		if st.vis != "" {
			b.visitors[st.vis] = struct{}{}
			if st.converted {
				b.convVis[st.vis] = struct{}{}
			}
		}
		b.visits++
		b.pageviews += st.pvCount
		if st.pvCount == 1 {
			b.bounces++
		}
		b.totalDurSec += dur
	}

	for _, id := range order {
		st := sessions[id]
		if st.pvCount == 0 {
			continue
		}
		if hasEntryFilter && !sessionMatchesEntryFilters(st.channel, st.source, st.utmSource, st.utmMedium, st.utmCampaign, q) {
			continue
		}
		dur := int64(0)
		if st.maxPV > st.minPV {
			dur = st.maxPV - st.minPV
		}
		if st.vis != "" {
			overallVis[st.vis] = struct{}{}
			if st.converted {
				overallConvVis[st.vis] = struct{}{}
			}
		}
		overallVisits++
		overallDurSec += dur
		addTo(chMap, st.channel, st, dur)

		if st.channel == "ai" {
			if st.vis != "" {
				aiVis[st.vis] = struct{}{}
				if st.converted {
					aiConvVis[st.vis] = struct{}{}
				}
			}
			aiVisits++
			aiDurSec += dur
			srcKey := strings.TrimSpace(st.source)
			if srcKey == "" {
				srcKey = "ai"
			}
			addTo(aiSrcMap, srcKey, st, dur)
			if st.landingPage != "" {
				addTo(aiLandMap, st.landingPage, st, dur)
			}
		}
	}

	round1 := func(v float64) float64 { return math.Round(v*10) / 10 }
	out := aiInsightsReport{
		Channels:       []aiChannelStat{},
		AISources:      []aiSourceStat{},
		AILandingPages: []aiLandingStat{},
	}

	totalV := int64(len(overallVis))
	aiV := int64(len(aiVis))
	out.Summary.TotalVisitors = totalV
	out.Summary.AIVisitors = aiV
	if totalV > 0 {
		out.Summary.AISharePct = roundRate(100 * float64(aiV) / float64(totalV))
		out.Summary.OverallConversionRate = roundRate(100 * float64(len(overallConvVis)) / float64(totalV))
	}
	if aiV > 0 {
		out.Summary.AIConversionRate = roundRate(100 * float64(len(aiConvVis)) / float64(aiV))
	}
	if overallVisits > 0 {
		out.Summary.OverallAvgDuration = round1(float64(overallDurSec) / float64(overallVisits))
	}
	if aiVisits > 0 {
		out.Summary.AIAvgDuration = round1(float64(aiDurSec) / float64(aiVisits))
	}

	for ch, b := range chMap {
		vis := int64(len(b.visitors))
		if vis == 0 && b.pageviews == 0 {
			continue
		}
		var br, dur, cr float64
		if b.visits > 0 {
			br = roundRate(100 * float64(b.bounces) / float64(b.visits))
			dur = round1(float64(b.totalDurSec) / float64(b.visits))
		}
		if vis > 0 {
			cr = roundRate(100 * float64(len(b.convVis)) / float64(vis))
		}
		out.Channels = append(out.Channels, aiChannelStat{
			Channel:        ch,
			Visitors:       vis,
			Visits:         b.visits,
			Pageviews:      b.pageviews,
			BounceRate:     br,
			AvgDuration:    dur,
			Conversions:    int64(len(b.convVis)),
			ConversionRate: cr,
		})
	}
	sort.Slice(out.Channels, func(i, j int) bool {
		if out.Channels[i].Visitors != out.Channels[j].Visitors {
			return out.Channels[i].Visitors > out.Channels[j].Visitors
		}
		return out.Channels[i].Channel < out.Channels[j].Channel
	})

	for src, b := range aiSrcMap {
		vis := int64(len(b.visitors))
		var br, dur, cr float64
		if b.visits > 0 {
			br = roundRate(100 * float64(b.bounces) / float64(b.visits))
			dur = round1(float64(b.totalDurSec) / float64(b.visits))
		}
		if vis > 0 {
			cr = roundRate(100 * float64(len(b.convVis)) / float64(vis))
		}
		out.AISources = append(out.AISources, aiSourceStat{
			Name:           src,
			Visitors:       vis,
			Visits:         b.visits,
			Pageviews:      b.pageviews,
			BounceRate:     br,
			AvgDuration:    dur,
			Conversions:    int64(len(b.convVis)),
			ConversionRate: cr,
		})
	}
	sort.Slice(out.AISources, func(i, j int) bool {
		if out.AISources[i].Visitors != out.AISources[j].Visitors {
			return out.AISources[i].Visitors > out.AISources[j].Visitors
		}
		return out.AISources[i].Name < out.AISources[j].Name
	})

	for p, b := range aiLandMap {
		vis := int64(len(b.visitors))
		var cr float64
		if vis > 0 {
			cr = roundRate(100 * float64(len(b.convVis)) / float64(vis))
		}
		out.AILandingPages = append(out.AILandingPages, aiLandingStat{
			Path:           p,
			Visitors:       vis,
			Pageviews:      b.pageviews,
			Conversions:    int64(len(b.convVis)),
			ConversionRate: cr,
		})
	}
	sort.Slice(out.AILandingPages, func(i, j int) bool {
		if out.AILandingPages[i].Visitors != out.AILandingPages[j].Visitors {
			return out.AILandingPages[i].Visitors > out.AILandingPages[j].Visitors
		}
		return out.AILandingPages[i].Path < out.AILandingPages[j].Path
	})
	if len(out.AILandingPages) > 15 {
		out.AILandingPages = out.AILandingPages[:15]
	}
	return out, nil
}

func (a *App) siteAIInsightsGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	rep, err := a.computeAIInsights(r.Context(), s, rng.asOf(time.Now()), q)
	if err != nil {
		return err
	}
	return jsonResponse(w, rep)
}
