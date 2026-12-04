package plost

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// The same Chrome 146 client hints accompanied these ten desktop UAs during
// a page crawl. Match the complete observed signature: privacy tools and UA
// overrides can also produce individual discrepancies for real visitors.
func matchesCleanIPCrawler(domain, ua, hints, language, screen string) bool {
	const chrome146 = `"Chromium";v="146", "Not-A.Brand";v="24", "Google Chrome";v="146"`
	if domain != "cleanip.io" || hints != chrome146 || language != "zh-CN" || screen != "1920x1080" {
		return false
	}
	const winChrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/"
	const macChrome = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/"
	const safari = ".0.0.0 Safari/537.36"
	switch ua {
	case winChrome + "118" + safari, winChrome + "119" + safari, winChrome + "120" + safari,
		winChrome + "119" + safari + " Edg/119.0.0.0", winChrome + "120" + safari + " Edg/120.0.0.0",
		macChrome + "119" + safari, macChrome + "120" + safari,
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:121.0) Gecko/20100101 Firefox/121.0",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:121.0) Gecko/20100101 Firefox/121.0":
		return true
	}
	return false
}

// These UAs recur together on CleanIP's localized ASN and login pages. Keep the
// malformed Safari token for Chrome 105 literal: the genuine spelling is a control.
var cleanIPTraversalUA = regexp.MustCompile(`^Mozilla/5\.0 \(Windows NT 10\.0; Win64; x64\) AppleWebKit/537\.36 \(KHTML, like Gecko\) Chrome/(?:(?:(?:103|107|108|109|110|111|112|116|117|120|124|131|133)\.0\.0\.0|104\.0\.5112\.81|106\.0\.5249\.119) Safari/537\.36|105\.0\.0\.0 Safari/537\.3)$`)
var cleanIPASNDetail = regexp.MustCompile(`^AS[0-9]+$`)

func matchesCleanIPTraversal(r *http.Request, domain, language, screen string, page *url.URL, data map[string]json.RawMessage) bool {
	if domain != "cleanip.io" || screen != "1280x1200" || language != "en-US" || string(data["w"]) != "1280" {
		return false
	}
	if r.Method != http.MethodPost || r.URL.Path != "/api/send" || r.Header.Get("Origin") != "https://cleanip.io" ||
		r.Header.Get("Accept") != "*/*" || r.Header.Get("Accept-Language") != "zh-CN,zh;q=0.9,en;q=0.8" {
		return false
	}
	if first(data, "r", "referrer") != "" {
		return false
	}
	if name := first(data, "n", "name"); name != "" && name != "pageview" {
		return false
	}
	for name := range r.Header {
		if strings.HasPrefix(strings.ToLower(name), "sec-") {
			return false
		}
	}
	if !cleanIPTraversalUA.MatchString(r.UserAgent()) {
		return false
	}

	locale, route, _ := strings.Cut(strings.TrimPrefix(page.Path, "/"), "/")
	if locale != "en-US" && locale != "zh-TW" {
		return false
	}
	return cleanIPASNDetail.MatchString(route) || route == "asn-graph" ||
		(route == "login" && page.Query().Get("return_to") != "")
}
