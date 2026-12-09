package plost

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestIsBotKeepsPeopleAndDropsCrawlers(t *testing.T) {
	people := []string{
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/142.0.0.0 Safari/537.36 Edg/142.0.0.0",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
		"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
		"Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Linux; Android 13; CUBOT KingKong 9 Build/TP1A) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (Linux; Android 12; CUBOT_X50) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/128.0.0.0 Mobile Safari/537.36",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 MicroMessenger/8.0.50(0x1800323a) NetType/WIFI Language/zh_CN",
		"Mozilla/5.0 (iPhone; CPU iPhone OS 17_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148 [FBAN/FBIOS;FBAV/470.0.0.0]",
		"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36 Instagram 350.0.0.0",
		"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Mobile Safari/537.36 [Pinterest/Android]",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 OperatorBrowser/1.0",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 YaBrowser/24.10.0.0 Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 OPR/115.0.0.0",
	}
	for _, ua := range people {
		if isBot(ua) {
			t.Errorf("a person's browser was taken for a bot: %s", ua)
		}
	}
	bots := []string{
		"",
		"   ",
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm) Chrome/116.0.1938.76 Safari/537.36",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) HeadlessChrome/131.0.0.0 Safari/537.36",
		"Mozilla/5.0 (Linux; Android 11; moto g power (2022)) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/109.0.0.0 Mobile Safari/537.36 Chrome-Lighthouse",
		"facebookexternalhit/1.1 (+http://www.facebook.com/externalhit_uatext.php)",
		"Mozilla/5.0 (compatible; YandexBot/3.0; +http://yandex.com/bots)",
		"Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)",
		"Mozilla/5.0 (Linux; Android 5.0) AppleWebKit/537.36 (KHTML, like Gecko) Mobile Safari/537.36 (compatible; Bytespider; spider-feedback@bytedance.com)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; GPTBot/1.2; +https://openai.com/gptbot)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ClaudeBot/1.0; +claudebot@anthropic.com",
		"Mozilla/5.0 (compatible; AhrefsBot/7.0; +http://ahrefs.com/robot/)",
		"Mozilla/5.0 (compatible; SemrushBot/7~bl; +http://www.semrush.com/bot.html)",
		"Mozilla/5.0 (compatible; UptimeRobot/2.0; http://www.uptimerobot.com/)",
		"Pingdom.com_bot_version_1.4_(http://www.pingdom.com/)",
		"WhatsApp/2.23.20.0 A",
		"TelegramBot (like TwitterBot)",
		"python-requests/2.32.3",
		"curl/8.7.1",
		"Go-http-client/2.0",
		"Scrapy/2.11.2 (+https://scrapy.org)",
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 (compatible; PerplexityBot/1.0)",
	}
	for _, ua := range bots {
		if !isBot(ua) {
			t.Errorf("a bot got through: %q", ua)
		}
	}
}

func TestCleanIPCrawlerSignature(t *testing.T) {
	const hints = `"Chromium";v="146", "Not-A.Brand";v="24", "Google Chrome";v="146"`
	const chrome119 = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/119.0.0.0 Safari/537.36"
	const firefox121 = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:121.0) Gecko/20100101 Firefox/121.0"
	tests := []struct {
		name, ua, hints, domain, language, screen string
		drop                                      bool
	}{
		{"Chrome in observed batch", chrome119, hints, "cleanip.io", "zh-CN", "1920x1080", true},
		{"Firefox in observed batch", firefox121, hints, "cleanip.io", "zh-CN", "1920x1080", true},
		{"Edge in observed batch", chrome119 + " Edg/119.0.0.0", hints, "cleanip.io", "zh-CN", "1920x1080", true},
		{"normal Chrome 119", chrome119, strings.ReplaceAll(hints, "146", "119"), "cleanip.io", "zh-CN", "1920x1080", false},
		{"normal Chrome 146", strings.ReplaceAll(chrome119, "119", "146"), hints, "cleanip.io", "zh-CN", "1920x1080", false},
		{"normal Firefox", firefox121, "", "cleanip.io", "zh-CN", "1920x1080", false},
		{"missing hints", chrome119, "", "cleanip.io", "zh-CN", "1920x1080", false},
		{"other client hint brands", chrome119, `"Chromium";v="146", "Microsoft Edge";v="146"`, "cleanip.io", "zh-CN", "1920x1080", false},
		{"in-app browser", chrome119 + " WeChat/3.9", hints, "cleanip.io", "zh-CN", "1920x1080", false},
		{"other site", chrome119, hints, "other.test", "zh-CN", "1920x1080", false},
		{"other display", chrome119, hints, "cleanip.io", "zh-CN", "1280x1200", false},
		{"other language", chrome119, hints, "cleanip.io", "en-US", "1920x1080", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchesCleanIPCrawler(tt.domain, tt.ua, tt.hints, tt.language, tt.screen); got != tt.drop {
				t.Fatalf("filter = %v, want %v", got, tt.drop)
			}
		})
	}
}

func TestCleanIPCrawlerAcrossCollectionRoutes(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "cleanip.io")
	const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0"
	const hints = `"Chromium";v="146", "Not-A.Brand";v="24", "Google Chrome";v="146"`
	const event = `{"d":"cleanip.io","u":"https://cleanip.io/example","l":"zh-CN","s":"1920x1080"}`
	const tracker = `{"type":"event","payload":{"website":"cleanip.io","hostname":"cleanip.io","url":"/example","language":"zh-CN","screen":"1920x1080"}}`
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/send", tracker}, {"POST", "/api/event", event}, {"POST", "/e", event}, {"GET", "/e?p=" + url.QueryEscape(event), ""},
	} {
		// Send the same event with and without the contradictory hints. Each route must store only the control.
		for i, ch := range []string{hints, ""} {
			before := len(storedEvents(t, x.app))
			req, err := http.NewRequest(tc.method, x.server.URL+tc.path, strings.NewReader(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", ua)
			req.Header.Set("Origin", "https://cleanip.io")
			if ch != "" {
				req.Header.Set("Sec-CH-UA", ch)
			}
			resp := mustDo(t, x.client, req)
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if tc.method == "GET" {
				if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "image/gif" || !bytes.Equal(body, pixel) {
					t.Fatalf("unexpected pixel response: %d", resp.StatusCode)
				}
			} else if resp.StatusCode != 202 {
				t.Fatalf("%s: %d", tc.path, resp.StatusCode)
			}
			if n := len(storedEvents(t, x.app)) - before; n != i {
				t.Fatalf("%s %s: stored %d events, want %d", tc.method, tc.path, n, i)
			}
		}
	}
}

func TestCleanIPTraversalRequiresWholeSignature(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "cleanip.io")
	x.addSite(t, "example.org")
	const chrome = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/"
	type sample struct {
		ua, site, path, language, screen, country, acceptLanguage, secHeader, event, referrer string
		width                                                                                 int
	}
	sampleOf := func(change func(*sample)) sample {
		s := sample{ua: chrome + "112.0.0.0 Safari/537.36", site: "cleanip.io", path: "/zh-TW/login?return_to=%2FAS123", language: "en-US", screen: "1280x1200", width: 1280, country: "CN", acceptLanguage: "zh-CN,zh;q=0.9,en;q=0.8"}
		if change != nil {
			change(&s)
		}
		return s
	}
	for _, tc := range []struct {
		name   string
		change func(*sample)
		drop   bool
	}{
		{"login replay", nil, true},
		{"observed malformed UA on ASN detail", func(s *sample) { s.path = "/en-US/AS123"; s.ua = chrome + "105.0.0.0 Safari/537.3" }, true},
		{"ASN graph", func(s *sample) { s.path = "/zh-TW/asn-graph" }, true},
		{"genuine Chrome 105", func(s *sample) { s.ua = chrome + "105.0.0.0 Safari/537.36" }, false},
		{"current Chrome", func(s *sample) { s.ua = chrome + "145.0.0.0 Safari/537.36" }, false},
		{"client hints", func(s *sample) { s.secHeader = "Sec-CH-UA" }, false},
		{"fetch metadata", func(s *sample) { s.secHeader = "Sec-Fetch-Mode" }, false},
		{"same language", func(s *sample) { s.language = "zh-CN" }, false},
		{"different HTTP language", func(s *sample) { s.acceptLanguage = "en-US,en;q=0.9" }, false},
		{"missing viewport", func(s *sample) { s.width = 0 }, false},
		{"different screen", func(s *sample) { s.screen = "1280x1024" }, false},
		{"outside observed country", func(s *sample) { s.country = "US" }, false},
		{"other site", func(s *sample) { s.site = "example.org" }, false},
		{"navigation from another page", func(s *sample) { s.referrer = "https://cleanip.io/en-US" }, false},
		{"ordinary login", func(s *sample) { s.path = "/zh-TW/login" }, false},
		{"other page", func(s *sample) { s.path = "/" }, false},
		{"interaction", func(s *sample) { s.event = "Outbound Link: Click" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := sampleOf(tc.change)
			payload := map[string]any{"website": s.site, "hostname": s.site, "url": s.path, "language": s.language, "screen": s.screen, "w": s.width, "referrer": s.referrer}
			if s.event != "" {
				payload["name"] = s.event
			}
			body, err := json.Marshal(map[string]any{"type": "event", "payload": payload})
			if err != nil {
				t.Fatal(err)
			}
			req, err := http.NewRequest("POST", x.server.URL+"/api/send", bytes.NewReader(body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("User-Agent", s.ua)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "*/*")
			req.Header.Set("Accept-Language", s.acceptLanguage)
			req.Header.Set("Origin", "https://"+s.site)
			req.Header.Set("CF-IPCountry", s.country)
			if s.secHeader != "" {
				req.Header.Set(s.secHeader, "present")
			}
			before := len(storedEvents(t, x.app))
			resp := mustDo(t, x.client, req)
			resp.Body.Close()
			if resp.StatusCode != 202 {
				t.Fatalf("status %d", resp.StatusCode)
			}
			got := len(storedEvents(t, x.app)) - before
			want := 1
			if tc.drop {
				want = 0
			}
			if got != want {
				t.Fatalf("stored %d event(s), want %d", got, want)
			}
		})
	}
}
