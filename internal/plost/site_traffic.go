package plost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	siteFiltersPrefix   = "site_filters:"
	maxTrafficRuleItems = 50
)

func siteFilterKey(siteID int64) string {
	return siteFiltersPrefix + strconv.FormatInt(siteID, 10)
}

func parseSiteFilterKey(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, siteFiltersPrefix)
	if !ok || rest == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

func (a *App) readSiteTrafficRules(ctx context.Context, siteID int64) siteTrafficRules {
	raw := a.setting(ctx, siteFilterKey(siteID), "")
	if raw == "" {
		return siteTrafficRules{}
	}
	var rules siteTrafficRules
	if json.Unmarshal([]byte(raw), &rules) != nil {
		return siteTrafficRules{}
	}
	return normalizeRuleLists(rules)
}

func normalizeRuleLists(rules siteTrafficRules) siteTrafficRules {
	if rules.ExcludeIPs == nil {
		rules.ExcludeIPs = []string{}
	}
	if rules.ExcludePaths == nil {
		rules.ExcludePaths = []string{}
	}
	if rules.ExcludeReferrers == nil {
		rules.ExcludeReferrers = []string{}
	}
	if rules.AllowedHosts == nil {
		rules.AllowedHosts = []string{}
	}
	return rules
}

func dedupAppend(list []string, seen map[string]bool, val string) []string {
	if val == "" || seen[val] {
		return list
	}
	seen[val] = true
	return append(list, val)
}

func validateTrafficRules(primaryDomain string, in siteTrafficRules) (siteTrafficRules, error) {
	out := siteTrafficRules{
		ExcludeIPs:       []string{},
		ExcludePaths:     []string{},
		ExcludeReferrers: []string{},
		AllowedHosts:     []string{},
	}
	if len(in.ExcludeIPs) > maxTrafficRuleItems || len(in.ExcludePaths) > maxTrafficRuleItems ||
		len(in.ExcludeReferrers) > maxTrafficRuleItems || len(in.AllowedHosts) > maxTrafficRuleItems {
		return out, failure(400, "每项规则最多填写 50 条")
	}

	seenIPs := map[string]bool{}
	for _, raw := range in.ExcludeIPs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		var canonical string
		if p, err := netip.ParsePrefix(s); err == nil {
			if p.Addr().Is4In6() {
				p = netip.PrefixFrom(p.Addr().Unmap(), max(0, p.Bits()-96))
			}
			if !p.IsValid() || p.Bits() == 0 {
				return out, failure(400, "排除 IP 格式无效，请填写 IP 或网段（如 192.0.2.1/24）")
			}
			canonical = p.Masked().String()
		} else if addr, err := netip.ParseAddr(s); err == nil {
			canonical = addr.Unmap().WithZone("").String()
		} else {
			return out, failure(400, "排除 IP 格式无效，请填写 IP 或网段（如 192.0.2.1/24）")
		}
		out.ExcludeIPs = dedupAppend(out.ExcludeIPs, seenIPs, canonical)
	}

	seenPaths := map[string]bool{}
	for _, raw := range in.ExcludePaths {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if len(s) > 300 || !strings.HasPrefix(s, "/") || strings.ContainsAny(s, " \t\r\n\x00") {
			return out, failure(400, "排除路径必须以 / 开头")
		}
		if s != "/" {
			s = strings.TrimRight(s, "/")
		}
		out.ExcludePaths = dedupAppend(out.ExcludePaths, seenPaths, s)
	}

	seenRefs := map[string]bool{}
	for _, raw := range in.ExcludeReferrers {
		s := strings.TrimSpace(strings.ToLower(raw))
		if s == "" {
			continue
		}
		if strings.Contains(s, "://") {
			u, err := url.Parse(s)
			if err != nil || u.Hostname() == "" {
				return out, failure(400, "排除来源域名无效")
			}
			s = u.Hostname()
		}
		d, err := normalizeDomain(s)
		if err != nil {
			return out, failure(400, "排除来源域名无效")
		}
		out.ExcludeReferrers = dedupAppend(out.ExcludeReferrers, seenRefs, d)
	}

	seenHosts := map[string]bool{}
	for _, raw := range in.AllowedHosts {
		s := strings.TrimSpace(strings.ToLower(raw))
		if s == "" {
			continue
		}
		if strings.HasPrefix(s, "*.") {
			base := strings.TrimPrefix(s, "*.")
			d, err := normalizeDomain(base)
			if err != nil {
				return out, failure(400, "允许的子域名或别名域名无效")
			}
			out.AllowedHosts = dedupAppend(out.AllowedHosts, seenHosts, "*."+d)
			continue
		}
		d, err := normalizeDomain(s)
		if err != nil {
			return out, failure(400, "允许的子域名或别名域名无效")
		}
		if d == primaryDomain {
			continue
		}
		out.AllowedHosts = dedupAppend(out.AllowedHosts, seenHosts, d)
	}

	return out, nil
}

func (a *App) siteTrafficRulesGet(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	rules := a.readSiteTrafficRules(r.Context(), s.ID)
	currentIP := ""
	if addr, _ := a.visitorAddr(r); addr.IsValid() {
		currentIP = addr.String()
	}
	return jsonResponse(w, map[string]any{"rules": rules, "currentIP": currentIP})
}

func (a *App) siteTrafficRulesPut(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in siteTrafficRules
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	cleaned, err := validateTrafficRules(s.Domain, in)
	if err != nil {
		return err
	}
	encoded, _ := json.Marshal(cleaned)
	if slices.Equal(encoded, []byte(`{"excludeIPs":[],"excludePaths":[],"excludeReferrers":[],"allowedHosts":[]}`)) {
		if _, err := a.db.ExecContext(r.Context(), "DELETE FROM settings WHERE key=?", siteFilterKey(s.ID)); err != nil {
			return err
		}
	} else {
		if err := a.setSetting(r.Context(), siteFilterKey(s.ID), string(encoded)); err != nil {
			return err
		}
	}
	a.invalidateSiteCache()
	return jsonResponse(w, map[string]any{"ok": true, "rules": cleaned})
}

func (a *App) deleteSiteFilterSetting(ctx context.Context, siteID int64) {
	_, _ = a.db.ExecContext(ctx, "DELETE FROM settings WHERE key=?", siteFilterKey(siteID))
}
