package ingest

import (
	"net/netip"
	"strings"
)

// AIBotInfo identifies a known LLM training crawler, AI search indexer, or user-triggered agent fetcher.
type AIBotInfo struct {
	Name     string `json:"name"`
	Vendor   string `json:"vendor"`
	Category string `json:"category"` // "training" | "search" | "user"
}

var aiBotRules = []struct {
	token string
	info  AIBotInfo
}{
	// User-triggered / real-time conversational fetchers (check before generic bot tokens)
	{"chatgpt-user", AIBotInfo{Name: "ChatGPT-User", Vendor: "OpenAI", Category: "user"}},
	{"claude-user", AIBotInfo{Name: "Claude-User", Vendor: "Anthropic", Category: "user"}},
	{"perplexity-user", AIBotInfo{Name: "Perplexity-User", Vendor: "Perplexity", Category: "user"}},
	{"mistralai-user", AIBotInfo{Name: "MistralAI-User", Vendor: "Mistral", Category: "user"}},
	{"openai-operator", AIBotInfo{Name: "Operator", Vendor: "OpenAI", Category: "user"}},
	{"operator/", AIBotInfo{Name: "Operator", Vendor: "OpenAI", Category: "user"}},

	// AI answer-engine search indexers
	{"oai-searchbot", AIBotInfo{Name: "OAI-SearchBot", Vendor: "OpenAI", Category: "search"}},
	{"claude-searchbot", AIBotInfo{Name: "Claude-SearchBot", Vendor: "Anthropic", Category: "search"}},
	{"perplexitybot", AIBotInfo{Name: "PerplexityBot", Vendor: "Perplexity", Category: "search"}},
	{"youbot", AIBotInfo{Name: "YouBot", Vendor: "You.com", Category: "search"}},
	{"duckassistbot", AIBotInfo{Name: "DuckAssistBot", Vendor: "DuckDuckGo", Category: "search"}},

	// LLM pre-training & corpus crawlers
	{"gptbot", AIBotInfo{Name: "GPTBot", Vendor: "OpenAI", Category: "training"}},
	{"claudebot", AIBotInfo{Name: "ClaudeBot", Vendor: "Anthropic", Category: "training"}},
	{"anthropic-ai", AIBotInfo{Name: "anthropic-ai", Vendor: "Anthropic", Category: "training"}},
	{"google-extended", AIBotInfo{Name: "Google-Extended", Vendor: "Google", Category: "training"}},
	{"applebot-extended", AIBotInfo{Name: "Applebot-Extended", Vendor: "Apple", Category: "training"}},
	{"meta-externalagent", AIBotInfo{Name: "Meta-ExternalAgent", Vendor: "Meta", Category: "training"}},
	{"bytespider", AIBotInfo{Name: "Bytespider", Vendor: "ByteDance", Category: "training"}},
	{"ccbot", AIBotInfo{Name: "CCBot", Vendor: "Common Crawl", Category: "training"}},
	{"amazonbot", AIBotInfo{Name: "Amazonbot", Vendor: "Amazon", Category: "training"}},
	{"cohere-ai", AIBotInfo{Name: "Cohere-ai", Vendor: "Cohere", Category: "training"}},
	{"diffbot", AIBotInfo{Name: "Diffbot", Vendor: "Diffbot", Category: "training"}},
}

// KnownAuditBots returns the flagship crawlers checked in robots.txt GEO audits.
func KnownAuditBots() []AIBotInfo {
	return []AIBotInfo{
		{Name: "GPTBot", Vendor: "OpenAI", Category: "training"},
		{Name: "OAI-SearchBot", Vendor: "OpenAI", Category: "search"},
		{Name: "ChatGPT-User", Vendor: "OpenAI", Category: "user"},
		{Name: "ClaudeBot", Vendor: "Anthropic", Category: "training"},
		{Name: "Claude-SearchBot", Vendor: "Anthropic", Category: "search"},
		{Name: "PerplexityBot", Vendor: "Perplexity", Category: "search"},
		{Name: "DuckDuckBot", Vendor: "DuckDuckGo", Category: "search"},
		{Name: "Baiduspider", Vendor: "Baidu", Category: "search"},
		{Name: "YandexBot", Vendor: "Yandex", Category: "search"},
		{Name: "Google-Extended", Vendor: "Google", Category: "training"},
		{Name: "Applebot-Extended", Vendor: "Apple", Category: "training"},
		{Name: "Bytespider", Vendor: "ByteDance", Category: "training"},
		{Name: "CCBot", Vendor: "Common Crawl", Category: "training"},
	}
}

// ClassifyAIBot detects major AI crawlers and user-triggered LLM fetchers from a User-Agent string.
func ClassifyAIBot(ua string) (AIBotInfo, bool) {
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return AIBotInfo{}, false
	}
	for _, r := range aiBotRules {
		if strings.Contains(lower, r.token) {
			return r.info, true
		}
	}
	return AIBotInfo{}, false
}

var generalBotRules = []struct {
	token string
	info  AIBotInfo
}{
	{"baiduspider", AIBotInfo{Name: "Baiduspider", Vendor: "Baidu", Category: "search"}},
	{"yandexbot", AIBotInfo{Name: "YandexBot", Vendor: "Yandex", Category: "search"}},
	{"googlebot", AIBotInfo{Name: "Googlebot", Vendor: "Google", Category: "search"}},
	{"bingbot", AIBotInfo{Name: "Bingbot", Vendor: "Microsoft", Category: "search"}},
	{"duckduckbot", AIBotInfo{Name: "DuckDuckBot", Vendor: "DuckDuckGo", Category: "search"}},
	{"ahrefsbot", AIBotInfo{Name: "AhrefsBot", Vendor: "Ahrefs", Category: "scraper"}},
	{"semrushbot", AIBotInfo{Name: "SemrushBot", Vendor: "Semrush", Category: "scraper"}},
	{"mj12bot", AIBotInfo{Name: "MJ12bot", Vendor: "Majestic", Category: "scraper"}},
	{"dotbot", AIBotInfo{Name: "DotBot", Vendor: "Moz", Category: "scraper"}},
	{"petalbot", AIBotInfo{Name: "PetalBot", Vendor: "Huawei", Category: "scraper"}},
	{"blexbot", AIBotInfo{Name: "BLEXBot", Vendor: "WebMeUp", Category: "scraper"}},
	{"dataforseobot", AIBotInfo{Name: "DataForSeoBot", Vendor: "DataForSEO", Category: "scraper"}},
	{"scrapy", AIBotInfo{Name: "Scrapy", Vendor: "Python", Category: "scraper"}},
	{"python-requests", AIBotInfo{Name: "python-requests", Vendor: "Python", Category: "scraper"}},
	{"python-urllib", AIBotInfo{Name: "python-urllib", Vendor: "Python", Category: "scraper"}},
	{"httpx", AIBotInfo{Name: "httpx", Vendor: "Python", Category: "scraper"}},
	{"aiohttp", AIBotInfo{Name: "aiohttp", Vendor: "Python", Category: "scraper"}},
	{"headlesschrome", AIBotInfo{Name: "HeadlessChrome", Vendor: "Automation", Category: "scraper"}},
	{"playwright", AIBotInfo{Name: "Playwright", Vendor: "Automation", Category: "scraper"}},
	{"puppeteer", AIBotInfo{Name: "Puppeteer", Vendor: "Automation", Category: "scraper"}},
	{"selenium", AIBotInfo{Name: "Selenium", Vendor: "Automation", Category: "scraper"}},
	{"curl/", AIBotInfo{Name: "curl", Vendor: "CLI", Category: "scraper"}},
	{"wget/", AIBotInfo{Name: "wget", Vendor: "CLI", Category: "scraper"}},
	{"go-http-client", AIBotInfo{Name: "Go-http-client", Vendor: "Go", Category: "scraper"}},
	{"axios/", AIBotInfo{Name: "axios", Vendor: "Node.js", Category: "scraper"}},
	{"node-fetch", AIBotInfo{Name: "node-fetch", Vendor: "Node.js", Category: "scraper"}},
	{"undici", AIBotInfo{Name: "undici", Vendor: "Node.js", Category: "scraper"}},
}

// ClassifyGeneralBot detects traditional search bots, SEO scrapers, headless browsers, and CLI scripts.
func ClassifyGeneralBot(ua string) (AIBotInfo, bool) {
	if info, ok := ClassifyAIBot(ua); ok {
		return info, true
	}
	lower := strings.ToLower(strings.TrimSpace(ua))
	if lower == "" {
		return AIBotInfo{}, false
	}
	for _, r := range generalBotRules {
		if strings.Contains(lower, r.token) {
			return r.info, true
		}
	}
	if IsBot(ua) {
		return AIBotInfo{Name: "Other-Bot", Vendor: "Automated", Category: "scraper"}, true
	}
	return AIBotInfo{}, false
}

var openAIPrefixes = mustPrefixes(
	// Documented OpenAI crawler CIDR blocks (GPTBot / OAI-SearchBot / ChatGPT-User).
	"23.98.142.176/28", "40.84.180.224/28", "13.65.240.240/28",
	"20.171.206.0/24", "20.171.207.0/24", "52.230.152.0/24",
	"74.7.227.0/25", "132.196.86.0/24", "172.182.202.0/25",
	"20.42.10.176/28", "172.182.204.0/24", "20.125.66.0/24",
)

var anthropicPrefixes = mustPrefixes(
	// Anthropic crawler IP blocks (GCP us-east/central egress ranges commonly used by ClaudeBot).
	"160.79.104.0/21", "34.172.0.0/16", "35.192.0.0/12",
)

var googleExtendedPrefixes = mustPrefixes(
	"66.249.64.0/19", "66.102.0.0/20", "64.233.160.0/19", "72.14.192.0/18",
)

var appleExtendedPrefixes = mustPrefixes(
	"17.0.0.0/8",
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		if p, err := netip.ParsePrefix(c); err == nil {
			out = append(out, p)
		}
	}
	return out
}

func inAnyPrefix(addr netip.Addr, list []netip.Prefix) bool {
	for _, p := range list {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// VerifyAIBotIP classifies whether the client IP appears consistent with the claimed AI crawler.
// Returns "verified", "spoof_suspected", or "unverified".
func VerifyAIBotIP(botName, rawIP string) string {
	trimmed := strings.TrimSpace(rawIP)
	if trimmed == "" {
		return "unverified"
	}
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return "unverified"
	}
	addr = addr.Unmap()
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return "spoof_suspected"
	}
	switch botName {
	case "GPTBot", "OAI-SearchBot", "ChatGPT-User", "Operator":
		if inAnyPrefix(addr, openAIPrefixes) {
			return "verified"
		}
		return "spoof_suspected"
	case "Google-Extended":
		if inAnyPrefix(addr, googleExtendedPrefixes) {
			return "verified"
		}
		return "spoof_suspected"
	case "Applebot-Extended":
		if inAnyPrefix(addr, appleExtendedPrefixes) {
			return "verified"
		}
		return "spoof_suspected"
	case "ClaudeBot", "Claude-SearchBot", "Claude-User", "anthropic-ai":
		if inAnyPrefix(addr, anthropicPrefixes) {
			return "verified"
		}
		return "unverified"
	default:
		return "unverified"
	}
}
