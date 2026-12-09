package plost

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const maxSiteGoals = 20

type GoalStep struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

type SiteGoal struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Type  string     `json:"type"`
	Value string     `json:"value,omitempty"`
	Steps []GoalStep `json:"steps,omitempty"`
}

type GoalStepResult struct {
	Kind           string  `json:"kind"`
	Value          string  `json:"value"`
	Visitors       int64   `json:"visitors"`
	ConversionRate float64 `json:"conversionRate"`
	DropoffRate    float64 `json:"dropoffRate"`
}

type GoalResult struct {
	SiteGoal
	Visitors       int64            `json:"visitors"`
	Conversions    int64            `json:"conversions"`
	ConversionRate float64          `json:"conversionRate"`
	StepResults    []GoalStepResult `json:"stepResults,omitempty"`
}

func siteGoalsKey(siteID int64) string {
	return "site_goals:" + strconvID(siteID)
}

func roundRate(n float64) float64 {
	return math.Round(n*100) / 100
}

func (a *App) loadSiteGoals(ctx context.Context, siteID int64) []SiteGoal {
	raw := a.setting(ctx, siteGoalsKey(siteID), "")
	if raw == "" {
		return []SiteGoal{}
	}
	var list []SiteGoal
	if json.Unmarshal([]byte(raw), &list) != nil || list == nil {
		return []SiteGoal{}
	}
	return list
}

func (a *App) saveSiteGoals(ctx context.Context, siteID int64, list []SiteGoal) error {
	if len(list) == 0 {
		a.deleteSiteGoals(ctx, siteID)
		return nil
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return a.setSetting(ctx, siteGoalsKey(siteID), string(b))
}

func (a *App) deleteSiteGoals(ctx context.Context, siteID int64) {
	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteGoalsKey(siteID))
}

func validateGoalStep(kind, value string) (GoalStep, error) {
	v := strings.TrimSpace(value)
	switch kind {
	case "page":
		if v == "" || len(v) > 512 || !strings.HasPrefix(v, "/") || strings.ContainsAny(v, " \t\r\n\x00") {
			return GoalStep{}, failure(400, "目标页面路径必须以 / 开头")
		}
	case "event":
		if v == "" || len(v) > 255 || v == "pageview" || strings.ContainsRune(v, 0) {
			return GoalStep{}, failure(400, "请输入有效的自定义事件名称")
		}
	default:
		return GoalStep{}, failure(400, "转化目标类型无效")
	}
	return GoalStep{Kind: kind, Value: v}, nil
}

func pageStepCondition(value string) (string, []any) {
	if strings.HasSuffix(value, "*") {
		prefix := strings.TrimSuffix(value, "*")
		return "name='pageview' AND substr(pathname,1,?)=?", []any{utf8.RuneCountInString(prefix), prefix}
	}
	return "name='pageview' AND pathname=?", []any{value}
}

func stepCondition(step GoalStep) (string, []any) {
	if step.Kind == "page" {
		return pageStepCondition(step.Value)
	}
	return "name=?", []any{step.Value}
}

func stepMatches(step GoalStep, name, pathname string) bool {
	if step.Kind == "page" {
		if name != "pageview" {
			return false
		}
		if strings.HasSuffix(step.Value, "*") {
			return strings.HasPrefix(pathname, strings.TrimSuffix(step.Value, "*"))
		}
		return pathname == step.Value
	}
	return name == step.Value
}

var sessionEntryFilterKeys = []string{"source", "channel", "utm_source", "utm_medium", "utm_campaign"}

// splitEntryFilters separates session-entry attribution parameters from dimension filters so
// internal page hops within a matching session are preserved across funnel steps and AI analytics.
func splitEntryFilters(q url.Values) (url.Values, bool) {
	baseQ := url.Values{}
	if len(q) == 0 {
		return baseQ, false
	}
	isEntry := make(map[string]bool, len(sessionEntryFilterKeys))
	for _, k := range sessionEntryFilterKeys {
		isEntry[k] = true
	}
	hasEntryFilter := false
	for k, vs := range q {
		if isEntry[k] {
			if len(vs) > 0 && vs[0] != "" {
				hasEntryFilter = true
			}
			continue
		}
		if len(vs) > 0 {
			baseQ[k] = append([]string(nil), vs...)
		}
	}
	return baseQ, hasEntryFilter
}

func (a *App) matchingEntrySessions(ctx context.Context, siteID int64, rng Range, q url.Values) (map[string]struct{}, error) {
	w, args := where(siteID, rng, q)
	rows, err := a.rdb.QueryContext(ctx, "SELECT DISTINCT "+visitorSQL+","+visitSQL+" FROM events_v2 WHERE "+w+" AND name='pageview'", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := map[string]struct{}{}
	for rows.Next() {
		var vis, ses string
		if err := rows.Scan(&vis, &ses); err != nil {
			return nil, err
		}
		if ses == "" {
			ses = vis
		}
		if ses != "" {
			sessions[ses] = struct{}{}
		}
	}
	return sessions, rows.Err()
}

func (a *App) computeFunnelGoal(ctx context.Context, siteID int64, rng Range, q url.Values, goal SiteGoal, allowedSessions map[string]struct{}) (GoalResult, error) {
	out := GoalResult{SiteGoal: goal, StepResults: make([]GoalStepResult, len(goal.Steps))}
	if len(goal.Steps) == 0 {
		return out, nil
	}
	if allowedSessions != nil && len(allowedSessions) == 0 {
		return out, nil
	}
	w, args := where(siteID, rng, q)
	conds := make([]string, 0, len(goal.Steps))
	stepArgs := append([]any{}, args...)
	for _, st := range goal.Steps {
		c, ca := stepCondition(st)
		conds = append(conds, "("+c+")")
		stepArgs = append(stepArgs, ca...)
	}
	query := "SELECT " + visitorSQL + "," + visitSQL + ",name,pathname FROM events_v2 WHERE " + w + " AND (" + strings.Join(conds, " OR ") + ") ORDER BY 1,timestamp ASC,id ASC"
	rows, err := a.rdb.QueryContext(ctx, query, stepArgs...)
	if err != nil {
		return out, err
	}
	defer rows.Close()

	stepCounts := make([]int64, len(goal.Steps))
	curVisitor := ""
	stage := 0
	for rows.Next() {
		var visitor, ses, name, pathname string
		if err := rows.Scan(&visitor, &ses, &name, &pathname); err != nil {
			return out, err
		}
		if allowedSessions != nil {
			if ses == "" {
				ses = visitor
			}
			if _, ok := allowedSessions[ses]; !ok {
				continue
			}
		}
		if visitor != curVisitor {
			curVisitor = visitor
			stage = 0
		}
		if stage < len(goal.Steps) && stepMatches(goal.Steps[stage], name, pathname) {
			stepCounts[stage]++
			stage++
		}
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	first := stepCounts[0]
	for i, st := range goal.Steps {
		var conv, drop float64
		if first > 0 {
			conv = roundRate(100 * float64(stepCounts[i]) / float64(first))
		}
		if i > 0 && stepCounts[i-1] > 0 {
			drop = roundRate(100 * float64(stepCounts[i-1]-stepCounts[i]) / float64(stepCounts[i-1]))
		}
		out.StepResults[i] = GoalStepResult{
			Kind:           st.Kind,
			Value:          st.Value,
			Visitors:       stepCounts[i],
			ConversionRate: conv,
			DropoffRate:    drop,
		}
	}
	lastCount := stepCounts[len(goal.Steps)-1]
	out.Visitors = lastCount
	out.Conversions = lastCount
	if first > 0 {
		out.ConversionRate = roundRate(100 * float64(lastCount) / float64(first))
	}
	return out, nil
}

func (a *App) computeSiteGoals(ctx context.Context, site Site, rng Range, q url.Values) (int64, []GoalResult, error) {
	goals := a.loadSiteGoals(ctx, site.ID)
	results := make([]GoalResult, len(goals))
	w, args := where(site.ID, rng, q)
	var totalVisitors int64
	if err := a.rdb.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+") FROM events_v2 WHERE "+w+" AND name='pageview'", args...).Scan(&totalVisitors); err != nil {
		return 0, nil, err
	}
	if len(goals) == 0 {
		return totalVisitors, results, nil
	}
	baseQ, hasEntryFilter := splitEntryFilters(q)
	var allowedSessions map[string]struct{}
	goalQ := q
	if hasEntryFilter {
		var err error
		allowedSessions, err = a.matchingEntrySessions(ctx, site.ID, rng, q)
		if err != nil {
			return 0, nil, err
		}
		if len(allowedSessions) == 0 {
			for i, g := range goals {
				res := GoalResult{SiteGoal: g}
				if g.Type == "funnel" {
					res.StepResults = make([]GoalStepResult, len(g.Steps))
					for si, st := range g.Steps {
						res.StepResults[si] = GoalStepResult{Kind: st.Kind, Value: st.Value}
					}
				}
				results[i] = res
			}
			return totalVisitors, results, nil
		}
		goalQ = baseQ
	}
	baseW, baseArgs := where(site.ID, rng, goalQ)
	tasks := make([]func(context.Context) error, len(goals))
	for i := range goals {
		idx := i
		g := goals[idx]
		tasks[idx] = func(ctx context.Context) error {
			if g.Type == "funnel" {
				res, err := a.computeFunnelGoal(ctx, site.ID, rng, goalQ, g, allowedSessions)
				if err != nil {
					return err
				}
				results[idx] = res
				return nil
			}
			cond, condArgs := stepCondition(GoalStep{Kind: g.Type, Value: g.Value})
			qArgs := append(append([]any{}, baseArgs...), condArgs...)
			var visitors, conversions int64
			if hasEntryFilter {
				rows, err := a.rdb.QueryContext(ctx, "SELECT "+visitorSQL+","+visitSQL+" FROM events_v2 WHERE "+baseW+" AND "+cond, qArgs...)
				if err != nil {
					return err
				}
				defer rows.Close()
				seen := map[string]struct{}{}
				for rows.Next() {
					var vis, ses string
					if err := rows.Scan(&vis, &ses); err != nil {
						return err
					}
					if ses == "" {
						ses = vis
					}
					if _, ok := allowedSessions[ses]; !ok {
						continue
					}
					conversions++
					if vis != "" {
						seen[vis] = struct{}{}
					}
				}
				if err := rows.Err(); err != nil {
					return err
				}
				visitors = int64(len(seen))
			} else {
				if err := a.rdb.QueryRowContext(ctx, "SELECT count(DISTINCT "+visitorSQL+"),count(*) FROM events_v2 WHERE "+baseW+" AND "+cond, qArgs...).Scan(&visitors, &conversions); err != nil {
					return err
				}
			}
			var rate float64
			if totalVisitors > 0 {
				rate = roundRate(100 * float64(visitors) / float64(totalVisitors))
				if rate > 100 {
					rate = 100
				}
			}
			results[idx] = GoalResult{
				SiteGoal:       g,
				Visitors:       visitors,
				Conversions:    conversions,
				ConversionRate: rate,
			}
			return nil
		}
	}
	if err := parallel(ctx, tasks...); err != nil {
		return 0, nil, err
	}
	return totalVisitors, results, nil
}

func (a *App) siteGoalsGet(w http.ResponseWriter, r *http.Request) error {
	s, _, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	rng, err := parseRange(q, s.Timezone)
	if err != nil {
		return err
	}
	totalVisitors, goals, err := a.computeSiteGoals(r.Context(), s, rng.asOf(time.Now()), q)
	if err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{
		"totalVisitors": totalVisitors,
		"goals":         goals,
	})
}

func (a *App) siteGoalsCreate(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("goals", a.clientIP(r), 30, time.Minute) {
		return failure(429, "操作过于频繁")
	}
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Name  string     `json:"name"`
		Type  string     `json:"type"`
		Value string     `json:"value"`
		Steps []GoalStep `json:"steps"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || strings.ContainsRune(name, 0) || utf8.RuneCountInString(name) > 80 {
		return failure(400, "请输入目标名称（最多 80 字）")
	}
	item := SiteGoal{ID: randomHex(8), Name: name, Type: in.Type}
	switch in.Type {
	case "page", "event":
		step, err := validateGoalStep(in.Type, in.Value)
		if err != nil {
			return err
		}
		item.Value = step.Value
	case "funnel":
		if len(in.Steps) < 2 || len(in.Steps) > 5 {
			return failure(400, "漏斗需要 2 到 5 个步骤")
		}
		steps := make([]GoalStep, 0, len(in.Steps))
		for _, raw := range in.Steps {
			step, err := validateGoalStep(raw.Kind, raw.Value)
			if err != nil {
				return err
			}
			steps = append(steps, step)
		}
		item.Steps = steps
	default:
		return failure(400, "转化目标类型无效")
	}

	a.goalsMu.Lock()
	defer a.goalsMu.Unlock()
	list := a.loadSiteGoals(r.Context(), s.ID)
	if len(list) >= maxSiteGoals {
		return failure(400, "每个站点最多保留 20 个转化目标")
	}
	list = append(list, item)
	if err := a.saveSiteGoals(r.Context(), s.ID, list); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"goal": item, "goals": list})
}

func (a *App) siteGoalsDelete(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		return failure(400, "目标编号无效")
	}
	a.goalsMu.Lock()
	defer a.goalsMu.Unlock()
	list := a.loadSiteGoals(r.Context(), s.ID)
	next := make([]SiteGoal, 0, len(list))
	found := false
	for _, item := range list {
		if item.ID == id {
			found = true
			continue
		}
		next = append(next, item)
	}
	if !found {
		return failure(404, "转化目标不存在")
	}
	if err := a.saveSiteGoals(r.Context(), s.ID, next); err != nil {
		return err
	}
	return jsonResponse(w, map[string]any{"goals": next})
}
