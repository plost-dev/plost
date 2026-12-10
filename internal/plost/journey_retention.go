package plost

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

const (
	journeysMaxRows  = 12
	journeysMaxSteps = 4
	retentionWeeks   = 6
	retentionMaxCol  = 5 // W0..W4
)

type userJourneyRow struct {
	Steps          []string `json:"steps"`
	Sessions       int64    `json:"sessions"`
	Visitors       int64    `json:"visitors"`
	SharePct       float64  `json:"sharePct"`
	Conversions    int64    `json:"conversions"`
	ConversionRate float64  `json:"conversionRate"`
}

type retentionCohortRow struct {
	WeekStart string    `json:"weekStart"`
	Size      int64     `json:"size"`
	Rates     []float64 `json:"rates"`
	Counts    []int64   `json:"counts"`
}

type retentionComparison struct {
	WindowDays           int     `json:"windowDays"`
	OverallVisitors      int64   `json:"overallVisitors"`
	OverallReturned      int64   `json:"overallReturned"`
	OverallReturnRatePct float64 `json:"overallReturnRatePct"`
	AIVisitors           int64   `json:"aiVisitors"`
	AIReturned           int64   `json:"aiReturned"`
	AIReturnRatePct      float64 `json:"aiReturnRatePct"`
}

type journeysRetentionReport struct {
	TotalSessions     int64                `json:"totalSessions"`
	MultiStepSessions int64                `json:"multiStepSessions"`
	TopJourneys       []userJourneyRow     `json:"topJourneys"`
	Cohorts           []retentionCohortRow `json:"cohorts"`
	Comparison        retentionComparison  `json:"comparison"`
}

func (a *App) readQueryDB() *sql.DB {
	if a.rdb != nil {
		return a.rdb
	}
	return a.db
}

func (a *App) computeSiteJourneys(ctx context.Context, site Site, rng Range, q url.Values) (journeysRetentionReport, error) {
	qDB := a.readQueryDB()
	goals := a.loadSiteGoals(ctx, site.ID)
	var singleGoals []GoalStep
	var funnelGoals [][]GoalStep
	for _, g := range goals {
		if g.Type == "funnel" && len(g.Steps) >= 2 {
			funnelGoals = append(funnelGoals, g.Steps)
		} else if (g.Type == "page" || g.Type == "event") && g.Value != "" {
			singleGoals = append(singleGoals, GoalStep{Kind: g.Type, Value: g.Value})
		}
	}

	out := journeysRetentionReport{
		TopJourneys: []userJourneyRow{},
		Cohorts:     []retentionCohortRow{},
		Comparison:  retentionComparison{WindowDays: 7},
	}

	baseQ, hasEntryFilter := splitEntryFilters(q)
	baseW, baseArgs := where(site.ID, rng, baseQ)
	rows, err := qDB.QueryContext(ctx,
		"SELECT name,pathname,referrer_source,utm_source,utm_medium,utm_campaign,"+visitorSQL+","+visitSQL+" FROM events_v2 WHERE "+baseW+" ORDER BY timestamp ASC,id ASC LIMIT 500000",
		baseArgs...,
	)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	type sesState struct {
		vis          string
		channel      string
		source       string
		utmSource    string
		utmMedium    string
		utmCampaign  string
		steps        []string
		converted    bool
		hasPV        bool
		funnelStages []int
	}
	sessions := map[string]*sesState{}
	order := []string{}

	for rows.Next() {
		var name, path, src, utmSrc, med, utmCamp, vis, ses string
		if err := rows.Scan(&name, &path, &src, &utmSrc, &med, &utmCamp, &vis, &ses); err != nil {
			return out, err
		}
		if ses == "" {
			ses = vis
		}
		st := sessions[ses]
		if st == nil {
			st = &sesState{
				vis:          vis,
				channel:      eventingest.ClassifyChannel(src, med),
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
				st.channel = eventingest.ClassifyChannel(src, med)
				st.source = src
				st.utmSource = utmSrc
				st.utmMedium = med
				st.utmCampaign = utmCamp
			}
			p := strings.TrimSpace(path)
			if p == "" {
				p = "/"
			}
			if len(st.steps) == 0 || (len(st.steps) < journeysMaxSteps && st.steps[len(st.steps)-1] != p) {
				st.steps = append(st.steps, p)
			}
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
		return out, err
	}

	type seqAgg struct {
		steps       []string
		sessions    int64
		visitors    map[string]struct{}
		conversions int64
	}
	seqMap := map[string]*seqAgg{}

	for _, id := range order {
		st := sessions[id]
		if !st.hasPV {
			continue
		}
		if hasEntryFilter && !sessionMatchesEntryFilters(st.channel, st.source, st.utmSource, st.utmMedium, st.utmCampaign, q) {
			continue
		}
		out.TotalSessions++
		if len(st.steps) < 2 {
			continue
		}
		out.MultiStepSessions++
		key := strings.Join(st.steps, "\x1f")
		agg := seqMap[key]
		if agg == nil {
			agg = &seqAgg{
				steps:    append([]string(nil), st.steps...),
				visitors: map[string]struct{}{},
			}
			seqMap[key] = agg
		}
		agg.sessions++
		if st.vis != "" {
			agg.visitors[st.vis] = struct{}{}
		}
		if st.converted {
			agg.conversions++
		}
	}

	keys := make([]string, 0, len(seqMap))
	for k := range seqMap {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		aAgg, bAgg := seqMap[keys[i]], seqMap[keys[j]]
		if aAgg.sessions != bAgg.sessions {
			return aAgg.sessions > bAgg.sessions
		}
		if len(aAgg.visitors) != len(bAgg.visitors) {
			return len(aAgg.visitors) > len(bAgg.visitors)
		}
		return keys[i] < keys[j]
	})
	if len(keys) > journeysMaxRows {
		keys = keys[:journeysMaxRows]
	}
	for _, k := range keys {
		agg := seqMap[k]
		share := 0.0
		if out.MultiStepSessions > 0 {
			share = roundRate(100 * float64(agg.sessions) / float64(out.MultiStepSessions))
		}
		convRate := 0.0
		if agg.sessions > 0 {
			convRate = roundRate(100 * float64(agg.conversions) / float64(agg.sessions))
		}
		out.TopJourneys = append(out.TopJourneys, userJourneyRow{
			Steps:          agg.steps,
			Sessions:       agg.sessions,
			Visitors:       int64(len(agg.visitors)),
			SharePct:       share,
			Conversions:    agg.conversions,
			ConversionRate: convRate,
		})
	}

	// Part B: 6-week cohort retention & AI vs overall 7-day return rate.
	loc, locErr := time.LoadLocation(site.Timezone)
	if locErr != nil {
		loc = time.UTC
	}
	endUnix := rng.To.Unix()
	if rng.eventCutoff != 0 && rng.eventCutoff < endUnix {
		endUnix = rng.eventCutoff
	}
	if endUnix <= 0 {
		endUnix = time.Now().Unix() + 1
	}
	endLocal := time.Unix(endUnix-1, 0).In(loc)
	mondayOffset := (int(endLocal.Weekday()) + 6) % 7
	w5 := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day()-mondayOffset, 0, 0, 0, 0, loc)
	w0 := w5.AddDate(0, 0, -(retentionWeeks-1)*7)

	weekStarts := make([]time.Time, retentionWeeks)
	weekUnix := make([]int64, retentionWeeks)
	for i := 0; i < retentionWeeks; i++ {
		weekStarts[i] = w0.AddDate(0, 0, i*7)
		weekUnix[i] = weekStarts[i].Unix()
	}

	retQ := url.Values{}
	for k, vs := range baseQ {
		if k == "page" || len(vs) == 0 {
			continue
		}
		retQ[k] = append([]string(nil), vs...)
	}
	retRng := Range{From: w0, To: time.Unix(endUnix, 0).In(loc), Period: "custom"}
	retW, retArgs := where(site.ID, retRng, retQ)
	retRows, err := qDB.QueryContext(ctx,
		"SELECT timestamp,referrer_source,utm_source,utm_medium,utm_campaign,"+visitorSQL+" FROM events_v2 WHERE "+retW+" AND name='pageview' ORDER BY timestamp ASC,id ASC LIMIT 500000",
		retArgs...,
	)
	if err != nil {
		return out, err
	}
	defer retRows.Close()

	type visRetention struct {
		firstTs    int64
		firstWeek  int
		isAI       bool
		matched    bool
		weeksSeen  uint8
		returned7d bool
	}
	visitors := map[string]*visRetention{}

	weekIndexFor := func(ts int64) int {
		for i := retentionWeeks - 1; i >= 0; i-- {
			if ts >= weekUnix[i] {
				return i
			}
		}
		return 0
	}

	for retRows.Next() {
		var ts int64
		var src, utmSrc, med, utmCamp, vis string
		if err := retRows.Scan(&ts, &src, &utmSrc, &med, &utmCamp, &vis); err != nil {
			return out, err
		}
		if vis == "" {
			continue
		}
		wi := weekIndexFor(ts)
		vr := visitors[vis]
		if vr == nil {
			ch := eventingest.ClassifyChannel(src, med)
			matched := !hasEntryFilter || sessionMatchesEntryFilters(ch, src, utmSrc, med, utmCamp, q)
			vr = &visRetention{
				firstTs:   ts,
				firstWeek: wi,
				isAI:      ch == "ai",
				matched:   matched,
				weeksSeen: uint8(1 << wi),
			}
			visitors[vis] = vr
			continue
		}
		vr.weeksSeen |= uint8(1 << wi)
		if ts >= vr.firstTs+86400 && ts <= vr.firstTs+7*86400 {
			vr.returned7d = true
		}
	}
	if err := retRows.Err(); err != nil {
		return out, err
	}

	cohortSizes := make([]int64, retentionWeeks)
	cohortCounts := make([][]int64, retentionWeeks)
	for c := 0; c < retentionWeeks; c++ {
		cols := min(retentionMaxCol, retentionWeeks-c)
		cohortCounts[c] = make([]int64, cols)
	}

	eligibleCutoff := endUnix - 86400
	hasEligible := false
	for _, vr := range visitors {
		if !vr.matched {
			continue
		}
		if vr.firstTs <= eligibleCutoff {
			hasEligible = true
			break
		}
	}

	for _, vr := range visitors {
		if !vr.matched {
			continue
		}
		c := vr.firstWeek
		cohortSizes[c]++
		cols := len(cohortCounts[c])
		for k := 0; k < cols; k++ {
			if vr.weeksSeen&(1<<(c+k)) != 0 {
				cohortCounts[c][k]++
			}
		}
		if !hasEligible || vr.firstTs <= eligibleCutoff {
			out.Comparison.OverallVisitors++
			if vr.returned7d {
				out.Comparison.OverallReturned++
			}
			if vr.isAI {
				out.Comparison.AIVisitors++
				if vr.returned7d {
					out.Comparison.AIReturned++
				}
			}
		}
	}

	if out.Comparison.OverallVisitors > 0 {
		out.Comparison.OverallReturnRatePct = roundRate(100 * float64(out.Comparison.OverallReturned) / float64(out.Comparison.OverallVisitors))
	}
	if out.Comparison.AIVisitors > 0 {
		out.Comparison.AIReturnRatePct = roundRate(100 * float64(out.Comparison.AIReturned) / float64(out.Comparison.AIVisitors))
	}

	for c := 0; c < retentionWeeks; c++ {
		size := cohortSizes[c]
		cols := len(cohortCounts[c])
		rates := make([]float64, cols)
		if size > 0 {
			for k := 0; k < cols; k++ {
				rates[k] = roundRate(100 * float64(cohortCounts[c][k]) / float64(size))
			}
		}
		out.Cohorts = append(out.Cohorts, retentionCohortRow{
			WeekStart: weekStarts[c].Format("2006-01-02"),
			Size:      size,
			Rates:     rates,
			Counts:    cohortCounts[c],
		})
	}

	return out, nil
}

func (a *App) siteJourneysGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	rep, err := a.computeSiteJourneys(r.Context(), s, rng.asOf(time.Now()), q)
	if err != nil {
		return err
	}
	return jsonResponse(w, rep)
}
