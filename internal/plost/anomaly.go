package plost

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

type siteAnomaly struct {
	Kind     string  `json:"kind"`     // "traffic_spike" | "traffic_drop" | "notfound_surge" | "bot_surge" | "vitals_regression"
	Severity string  `json:"severity"` // "high" | "medium"
	Metric   string  `json:"metric"`
	Current  float64 `json:"current"`
	Baseline float64 `json:"baseline"`
	Ratio    float64 `json:"ratio"`
	Sample   string  `json:"sample,omitempty"`
	Title    string  `json:"title"`
	Detail   string  `json:"detail"`
}

type siteAnomaliesReport struct {
	Domain       string        `json:"domain"`
	CheckedAt    string        `json:"checkedAt"`
	WindowHours  int           `json:"windowHours"`
	BaselineDays int           `json:"baselineDays"`
	Anomalies    []siteAnomaly `json:"anomalies"`
}

func (a *App) detectSiteAnomalies(ctx context.Context, site Site, now time.Time) (siteAnomaliesReport, error) {
	if !a.plugin("pulse", site.ID) {
		return siteAnomaliesReport{}, nil
	}
	qDB := a.readQueryDB()
	nowUnix := now.Unix()
	winStart := nowUnix - 24*3600
	winEnd := nowUnix + 1
	baseStart := winStart - 7*86400
	baseEnd := winStart

	rep := siteAnomaliesReport{
		Domain:       site.Domain,
		CheckedAt:    now.UTC().Format(time.RFC3339),
		WindowHours:  24,
		BaselineDays: 7,
		Anomalies:    []siteAnomaly{},
	}

	var pv24, pvBase7d int64
	if err := qDB.QueryRowContext(ctx,
		"SELECT count(*) FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp>=? AND timestamp<?",
		site.ID, winStart, winEnd,
	).Scan(&pv24); err != nil {
		return rep, err
	}
	if err := qDB.QueryRowContext(ctx,
		"SELECT count(*) FROM events_v2 WHERE site_id=? AND name='pageview' AND timestamp>=? AND timestamp<?",
		site.ID, baseStart, baseEnd,
	).Scan(&pvBase7d); err != nil {
		return rep, err
	}

	basePV := float64(pvBase7d) / 7.0
	if pv24 >= 100 && basePV >= 20 && float64(pv24) >= basePV*2.5 {
		ratio := roundRate(float64(pv24) / basePV)
		sev := "medium"
		if ratio >= 4.0 {
			sev = "high"
		}
		rep.Anomalies = append(rep.Anomalies, siteAnomaly{
			Kind:     "traffic_spike",
			Severity: sev,
			Metric:   "pageviews",
			Current:  float64(pv24),
			Baseline: roundRate(basePV),
			Ratio:    ratio,
			Title:    fmt.Sprintf("24 小时浏览量突增 %.1f 倍", ratio),
			Detail:   fmt.Sprintf("近 24 小时 %d 次浏览，显著高于前 7 天日均 %.1f 次。", pv24, basePV),
		})
	} else if basePV >= 50 && float64(pv24) <= basePV*0.4 {
		ratio := roundRate(float64(pv24) / basePV)
		sev := "medium"
		if ratio <= 0.2 {
			sev = "high"
		}
		rep.Anomalies = append(rep.Anomalies, siteAnomaly{
			Kind:     "traffic_drop",
			Severity: sev,
			Metric:   "pageviews",
			Current:  float64(pv24),
			Baseline: roundRate(basePV),
			Ratio:    ratio,
			Title:    fmt.Sprintf("24 小时浏览量断崖回落（仅为均值 %.0f%%）", ratio*100),
			Detail:   fmt.Sprintf("近 24 小时仅 %d 次浏览，明显低于前 7 天日均 %.1f 次，建议检查入口渠道或埋点状态。", pv24, basePV),
		})
	}

	var nf24, nfBase7d int64
	if err := qDB.QueryRowContext(ctx,
		"SELECT count(*) FROM events_v2 WHERE site_id=? AND name='404' AND timestamp>=? AND timestamp<?",
		site.ID, winStart, winEnd,
	).Scan(&nf24); err != nil {
		return rep, err
	}
	if err := qDB.QueryRowContext(ctx,
		"SELECT count(*) FROM events_v2 WHERE site_id=? AND name='404' AND timestamp>=? AND timestamp<?",
		site.ID, baseStart, baseEnd,
	).Scan(&nfBase7d); err != nil {
		return rep, err
	}

	baseNF := float64(nfBase7d) / 7.0
	if nf24 >= 15 && (baseNF < 2 || float64(nf24) >= baseNF*3.0) {
		var top404 string
		var hits int64
		if err := qDB.QueryRowContext(ctx,
			"SELECT pathname,count(*) AS hits FROM events_v2 WHERE site_id=? AND name='404' AND timestamp>=? AND timestamp<? GROUP BY pathname ORDER BY hits DESC,pathname LIMIT 1",
			site.ID, winStart, winEnd,
		).Scan(&top404, &hits); err != nil {
			return rep, err
		}
		ratio := float64(nf24)
		if baseNF > 0 {
			ratio = roundRate(float64(nf24) / baseNF)
		}
		sev := "medium"
		if nf24 >= 100 {
			sev = "high"
		}
		rep.Anomalies = append(rep.Anomalies, siteAnomaly{
			Kind:     "notfound_surge",
			Severity: sev,
			Metric:   "404",
			Current:  float64(nf24),
			Baseline: roundRate(baseNF),
			Ratio:    ratio,
			Sample:   top404,
			Title:    fmt.Sprintf("404 异常访问激增（%d 次）", nf24),
			Detail:   fmt.Sprintf("近 24 小时触发 %d 次 404（前 7 天日均 %.1f 次），高频缺失路径：%s。", nf24, baseNF, fallbackStr(top404, "/")),
		})
	}

	recentRng := Range{From: time.Unix(winStart, 0), To: time.Unix(winEnd, 0), Period: "custom"}
	priorRng := Range{From: time.Unix(baseStart, 0), To: time.Unix(baseEnd, 0), Period: "custom"}

	bots24 := a.buildAIBotsReport(ctx, site, recentRng, "")
	botsBase := a.buildAIBotsReport(ctx, site, priorRng, "")
	baseBots := float64(botsBase.TotalHits) / 7.0
	if bots24.TotalHits >= 30 && (baseBots < 5 || float64(bots24.TotalHits) >= baseBots*3.0) {
		topBot := ""
		if len(bots24.ByBot) > 0 {
			topBot = bots24.ByBot[0].Bot
		}
		ratio := float64(bots24.TotalHits)
		if baseBots > 0 {
			ratio = roundRate(float64(bots24.TotalHits) / baseBots)
		}
		sev := "medium"
		if bots24.TotalHits >= 200 || bots24.SpoofHits >= 20 {
			sev = "high"
		}
		rep.Anomalies = append(rep.Anomalies, siteAnomaly{
			Kind:     "bot_surge",
			Severity: sev,
			Metric:   "ai_bots",
			Current:  float64(bots24.TotalHits),
			Baseline: roundRate(baseBots),
			Ratio:    ratio,
			Sample:   topBot,
			Title:    fmt.Sprintf("AI 爬虫抓取量激增（%d 次）", bots24.TotalHits),
			Detail:   fmt.Sprintf("近 24 小时监测到 %d 次爬虫抓取（前 7 天日均 %.1f 次），主要来自 %s。", bots24.TotalHits, baseBots, fallbackStr(topBot, "Unknown Bot")),
		})
	}

	vit24 := a.buildVitalsReport(ctx, site, recentRng, nil)
	vitBase := a.buildVitalsReport(ctx, site, priorRng, nil)
	if vit24.Samples >= 10 && vitBase.Samples >= 10 && vit24.LCP.P75 != nil && vitBase.LCP.P75 != nil {
		recentLCP := *vit24.LCP.P75
		baseLCP := *vitBase.LCP.P75
		if recentLCP > 2500 && baseLCP > 0 && recentLCP >= baseLCP*1.35 {
			ratio := roundRate(recentLCP / baseLCP)
			sev := "medium"
			if recentLCP > 4000 {
				sev = "high"
			}
			rep.Anomalies = append(rep.Anomalies, siteAnomaly{
				Kind:     "vitals_regression",
				Severity: sev,
				Metric:   "lcp_p75_ms",
				Current:  math.Round(recentLCP),
				Baseline: math.Round(baseLCP),
				Ratio:    ratio,
				Title:    fmt.Sprintf("页面性能 LCP 劣化（P75 升至 %.0f ms）", recentLCP),
				Detail:   fmt.Sprintf("近 24 小时真实用户 P75 LCP 达 %.0f ms，较前 7 天基线（%.0f ms）上升 %.1f 倍。", recentLCP, baseLCP, ratio),
			})
		}
	}

	return rep, nil
}

func fallbackStr(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func (a *App) siteAnomaliesGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	rep, err := a.detectSiteAnomalies(r.Context(), s, time.Now())
	if err != nil {
		return err
	}
	return jsonResponse(w, rep)
}

func (a *App) runAnomalyAlerts(ctx context.Context, c notificationSettings, now time.Time) {
	type detectedItem struct {
		site Site
		list []siteAnomaly
	}
	items := func() []detectedItem {
		a.mu.RLock()
		defer a.mu.RUnlock()
		qDB := a.readQueryDB()
		rows, err := qDB.QueryContext(ctx, "SELECT id,domain,name,timezone,public,created_at FROM sites WHERE created_at<=?", now.Unix()-172800)
		if err != nil {
			return nil
		}
		var sites []Site
		for rows.Next() {
			var s Site
			if rows.Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt) == nil {
				sites = append(sites, s)
			}
		}
		rows.Close()
		if rows.Err() != nil {
			return nil
		}
		var out []detectedItem
		for _, s := range sites {
			rep, err := a.detectSiteAnomalies(ctx, s, now)
			if err != nil || len(rep.Anomalies) == 0 {
				continue
			}
			out = append(out, detectedItem{site: s, list: rep.Anomalies})
		}
		return out
	}()

	if len(items) == 0 {
		return
	}
	channels := a.alertChannels(c, true)
	if len(channels) == 0 {
		return
	}
	state12h := fmt.Sprintf("%s:%d", now.UTC().Format("2006-01-02"), now.UTC().Hour()/12)
	for _, it := range items {
		for _, an := range it.list {
			subject := fmt.Sprintf("Plost · 异常波动告警 / Anomaly alert · %s", it.site.Domain)
			body := fmt.Sprintf("[%s] %s\n%s", it.site.Domain, an.Title, an.Detail)
			if a.plugin("ai", it.site.ID) && aiConfigured(c) {
				subCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				hint, llmErr := a.callConfiguredLLM(
					subCtx,
					c,
					"You are an SRE and web analytics assistant. Give one concise sentence (Simplified Chinese) suggesting the top possible cause and next check for this metric anomaly.",
					fmt.Sprintf("Domain: %s, Kind: %s, Current: %.1f, Baseline: %.1f, Sample: %s, Detail: %s", it.site.Domain, an.Kind, an.Current, an.Baseline, an.Sample, an.Detail),
				)
				cancel()
				if llmErr == nil && strings.TrimSpace(hint) != "" {
					body += "\nAI 建议：" + strings.TrimSpace(hint)
				}
			}
			for _, ch := range channels {
				key := fmt.Sprintf("anomaly:%s:%d:%s", an.Kind, it.site.ID, ch)
				a.deliverNotification(ctx, c, key, state12h, ch, subject, body, now)
			}
		}
	}
}
