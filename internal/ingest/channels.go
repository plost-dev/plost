package ingest

import (
	"regexp"
	"strings"
)

// AIReferrers lists hostnames classified under the AI traffic channel.
var AIReferrers = []string{
	"chatgpt.com", "openai.com", "perplexity.ai", "pplx.ai", "claude.ai", "gemini.google.com", "bard.google.com",
	"notebooklm.google", "notebooklm.google.com", "copilot.microsoft.com", "copilot.com", "copilot.cloud.microsoft", "grok.com",
	"deepseek.com", "meta.ai", "kimi.com", "kimi.ai", "kimi.moonshot.cn", "doubao.com", "qwen.ai", "tongyi.aliyun.com",
	"qianwen.aliyun.com", "tongyi.com", "qianwen.com", "chat.mistral.ai", "poe.com", "phind.com", "you.com",
	"yuanbao.tencent.com", "yiyan.baidu.com", "chatglm.cn", "metaso.cn",
}

// SearchPatterns lists glob host patterns classified under organic_search.
var SearchPatterns = []string{"google.*", "www.google.*", "search.yahoo.*", "*.search.yahoo.*", "yandex.*", "*.yandex.*"}

// SearchReferrers lists domains classified under organic_search.
var SearchReferrers = []string{
	"com.google.android.googlequicksearchbox", "bing.com", "baidu.com", "duckduckgo.com", "ya.ru", "search.brave.com",
	"ecosia.org", "sogou.com", "so.com", "sm.cn", "search.naver.com", "qwant.com", "kagi.com", "startpage.com",
	"seznam.cz", "search.daum.net",
}

// SocialReferrers lists domains classified under organic_social.
var SocialReferrers = []string{
	"twitter.com", "x.com", "t.co", "com.twitter.android", "facebook.com", "fb.com", "instagram.com", "reddit.com",
	"weibo.com", "weibo.cn", "t.cn", "youtube.com", "youtu.be", "bsky.app", "threads.net", "threads.com", "tiktok.com",
	"linkedin.com", "lnkd.in", "pinterest.com", "telegram.org", "t.me", "org.telegram.messenger",
	"org.telegram.messenger.web", "discord.com", "zhihu.com", "xiaohongshu.com", "bilibili.com", "douban.com",
	"vk.com", "quora.com", "mastodon.social", "tumblr.com", "weixin.qq.com", "news.ycombinator.com", "v2ex.com",
	"whatsapp.com", "line.me", "zalo",
}

// CampaignPrefix marks sources inferred only from utm_source tags.
const CampaignPrefix = "utm:"

var taggedSites = map[string]string{
	"chatgpt": "chatgpt.com", "openai": "openai.com", "perplexity": "perplexity.ai", "pplx": "perplexity.ai",
	"gemini": "gemini.google.com", "bard": "bard.google.com", "notebooklm": "notebooklm.google.com",
	"copilot": "copilot.microsoft.com", "claude": "claude.ai", "deepseek": "deepseek.com", "grok": "grok.com",
	"metaai": "meta.ai", "kimi": "kimi.com", "moonshot": "kimi.moonshot.cn", "doubao": "doubao.com",
	"qwen": "qwen.ai", "tongyi": "tongyi.aliyun.com", "qianwen": "qianwen.aliyun.com",
	"mistral": "chat.mistral.ai", "poe": "poe.com", "phind": "phind.com", "you": "you.com",
	"yuanbao": "yuanbao.tencent.com", "yiyan": "yiyan.baidu.com", "chatglm": "chatglm.cn", "metaso": "metaso.cn",
	"zalo": "zalo",
}

var hostTag = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// CanonicalHost normalizes a hostname by lowercasing and stripping leading www. and trailing dots.
func CanonicalHost(host string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.ToLower(host), "www."), ".")
}

// Short truncates s to at most max bytes and strips invalid UTF-8 sequences.
func Short(s string, max int) string {
	if len(s) > max {
		s = s[:max]
	}
	return strings.ToValidUTF8(s, "")
}

func hostIn(domains []string) string {
	// Keep the native parser budget for the surrounding report query.
	// Exact names share an IN list, while suffixes still require a dot boundary.
	parts := []string{"lower(referrer_source) IN ('" + strings.Join(domains, "','") + "')"}
	for _, d := range domains {
		parts = append(parts, "lower(referrer_source) LIKE '%."+d+"'")
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func searchHostMatch(patterns []string) string {
	parts := make([]string, 0, len(patterns))
	for _, p := range patterns {
		parts = append(parts, "lower(referrer_source) LIKE '"+strings.ReplaceAll(p, "*", "%")+"'")
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

func mediumIn(values ...string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = "'" + v + "'"
	}
	return "lower(trim(utm_medium)) IN (" + strings.Join(quoted, ",") + ")"
}

// ChannelExpression builds the SQL CASE expression classifying (referrer_source, utm_medium) into a channel.
// It uses portable ANSI SQL so SQLite, PostgreSQL, and OpenDB evaluate identical rules.
func ChannelExpression(_ bool) string {
	searchMatch := "(" + searchHostMatch(SearchPatterns) + " OR " + hostIn(SearchReferrers) + ")"
	socialMatch := hostIn(SocialReferrers)
	paidGeneric := mediumIn("paid", "ad", "ads")
	return "CASE WHEN " + hostIn(AIReferrers) + " THEN 'ai' " +
		"WHEN " + mediumIn("cpc", "ppc", "paidsearch", "paid_search", "paid-search", "sem") + " THEN 'paid_search' " +
		"WHEN " + mediumIn("paid_social", "paid-social", "paidsocial", "social_paid", "social-paid") + " THEN 'paid_social' " +
		"WHEN " + mediumIn("email", "e-mail", "mail", "newsletter", "edm") + " THEN 'email' " +
		"WHEN " + mediumIn("display", "banner", "cpm", "cpm_display", "programmatic", "interstitial", "native") + " THEN 'display' " +
		"WHEN " + mediumIn("affiliate", "affiliates", "partner", "partners") + " THEN 'affiliate' " +
		"WHEN " + searchMatch + " OR " + mediumIn("organic", "organic_search", "organic-search", "search", "seo") + " THEN CASE WHEN " + paidGeneric + " THEN 'paid_search' ELSE 'organic_search' END " +
		"WHEN " + socialMatch + " OR " + mediumIn("social", "social-network", "social_network", "social-media", "social_media", "organic_social", "organic-social", "sm") + " THEN CASE WHEN " + paidGeneric + " THEN 'paid_social' ELSE 'organic_social' END " +
		"WHEN " + paidGeneric + " THEN 'display' " +
		"WHEN referrer_source IN ('','Direct') THEN 'direct' " +
		"ELSE 'referral' END"
}

var (
	// ChannelSQL classifies (referrer_source, utm_medium) on SQLite/OpenDB.
	ChannelSQL = ChannelExpression(false)
	// PostgresChannelSQL classifies (referrer_source, utm_medium) on PostgreSQL.
	PostgresChannelSQL = ChannelExpression(true)
)

// ClassifyChannel evaluates channel classification identically to ChannelExpression in Go.
func ClassifyChannel(source, utmMedium string) string {
	lower := strings.ToLower(source)
	hostInList := func(domains []string) bool {
		for _, d := range domains {
			if lower == d || strings.HasSuffix(lower, "."+d) {
				return true
			}
		}
		return false
	}
	isSearch := func() bool {
		for _, pattern := range SearchPatterns {
			if GlobMatch(pattern, lower) {
				return true
			}
		}
		return hostInList(SearchReferrers)
	}
	isSocial := func() bool { return hostInList(SocialReferrers) }
	if hostInList(AIReferrers) {
		return "ai"
	}
	m := strings.ToLower(strings.TrimSpace(utmMedium))
	paidGeneric := m == "paid" || m == "ad" || m == "ads"
	switch m {
	case "cpc", "ppc", "paidsearch", "paid_search", "paid-search", "sem":
		return "paid_search"
	}
	if paidGeneric && isSearch() {
		return "paid_search"
	}
	switch m {
	case "paid_social", "paid-social", "paidsocial", "social_paid", "social-paid":
		return "paid_social"
	}
	if paidGeneric && isSocial() {
		return "paid_social"
	}
	switch m {
	case "email", "e-mail", "mail", "newsletter", "edm":
		return "email"
	case "display", "banner", "cpm", "cpm_display", "programmatic", "interstitial", "native", "paid", "ad", "ads":
		return "display"
	case "affiliate", "affiliates", "partner", "partners":
		return "affiliate"
	}
	if isSearch() {
		return "organic_search"
	}
	switch m {
	case "organic", "organic_search", "organic-search", "search", "seo":
		return "organic_search"
	}
	if isSocial() {
		return "organic_social"
	}
	switch m {
	case "social", "social-network", "social_network", "social-media", "social_media", "organic_social", "organic-social", "sm":
		return "organic_social"
	}
	if source == "" || source == "Direct" {
		return "direct"
	}
	return "referral"
}

// GlobMatch evaluates simple asterisk patterns used in SearchPatterns.
func GlobMatch(pattern, value string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == value
	}
	if !strings.HasPrefix(value, parts[0]) {
		return false
	}
	value = value[len(parts[0]):]
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(value, part)
		if i < 0 {
			return false
		}
		value = value[i+len(part):]
	}
	return strings.HasSuffix(value, parts[len(parts)-1])
}

// SourceName determines the displayed source label from referring site and utm_source tag.
func SourceName(site, utmSource string) string {
	if site != "" && site != "Direct" {
		return site
	}
	tag := strings.TrimSpace(utmSource)
	if tag == "" {
		return "Direct"
	}
	lower := strings.ToLower(tag)
	if known, ok := taggedSites[lower]; ok {
		return known
	}
	if len(lower) <= 253 && hostTag.MatchString(lower) {
		return CanonicalHost(lower)
	}
	return CampaignPrefix + Short(tag, 200)
}
