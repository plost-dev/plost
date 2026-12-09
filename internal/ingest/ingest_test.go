package ingest

import (
	"sync"
	"testing"
)

func TestParseUAAndOS(t *testing.T) {
	b, osName, dev := ParseUA("Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 MicroMessenger/8.0.40")
	if b != "WeChat" || osName != "iOS" || dev != "Mobile" {
		t.Fatalf("unexpected parse: %s / %s / %s", b, osName, dev)
	}
	b, osName, dev = ParseUA("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/130.0.0.0 Safari/537.36")
	if b != "Chrome" || osName != "macOS" || dev != "Desktop" {
		t.Fatalf("unexpected mac chrome parse: %s / %s / %s", b, osName, dev)
	}
}

func TestIsBotAndConcurrency(t *testing.T) {
	if !IsBot("") || !IsBot("curl/8.4.0") || !IsBot("Mozilla/5.0 (compatible; Googlebot/2.1)") {
		t.Fatal("expected empty and bot agents to be rejected")
	}
	if IsBot("CUBOT_NOTE_21 Mozilla/5.0 (Linux; Android 13) Mobile Safari/537.36") {
		t.Fatal("expected CUBOT device not to be flagged as bot")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, ua := range []string{"", "curl/8.4.0", "Mozilla/5.0 Firefox/131.0", "CUBOT_NOTE_21 Chrome/120.0.0.0 Mobile"} {
				_ = IsBot(ua)
			}
		}()
	}
	wg.Wait()
}

func TestChannelsAndSourceName(t *testing.T) {
	cases := []struct{ src, medium, want string }{
		{"", "", "direct"},
		{"Direct", "", "direct"},
		{"chatgpt.com", "", "ai"},
		{"gemini.google.com", "cpc", "ai"},
		{"google.com.hk", "", "organic_search"},
		{"google.com", "cpc", "paid_search"},
		{"google.com", "paid", "paid_search"},
		{"Direct", "ppc", "paid_search"},
		{"news.ycombinator.com", "", "organic_social"},
		{"x.com", "paid", "paid_social"},
		{"Direct", "paid_social", "paid_social"},
		{"Direct", "email", "email"},
		{"partner.example", "paid", "display"},
		{"Direct", "display", "display"},
		{"partner.example", "affiliate", "affiliate"},
		{"Direct", "seo", "organic_search"},
		{"utm:spring_promo", "social", "organic_social"},
		{"blog.example", "", "referral"},
	}
	for _, c := range cases {
		if got := ClassifyChannel(c.src, c.medium); got != c.want {
			t.Fatalf("ClassifyChannel(%q, %q) = %q, want %q", c.src, c.medium, got, c.want)
		}
	}
	if got := SourceName("Direct", "chatgpt"); got != "chatgpt.com" {
		t.Fatalf("expected chatgpt.com, got %q", got)
	}
	for tag, want := range map[string]string{
		"kimi":       "kimi.com",
		"doubao":     "doubao.com",
		"qwen":       "qwen.ai",
		"yuanbao":    "yuanbao.tencent.com",
		"poe":        "poe.com",
		"mistral":    "chat.mistral.ai",
		"notebooklm": "notebooklm.google.com",
		"yiyan":      "yiyan.baidu.com",
		"chatglm":    "chatglm.cn",
		"metaso":     "metaso.cn",
	} {
		if got := SourceName("Direct", tag); got != want {
			t.Fatalf("SourceName(Direct, %q) = %q, want %q", tag, got, want)
		}
	}
	if got := SourceName("Direct", "spring_promo"); got != "utm:spring_promo" {
		t.Fatalf("expected utm prefix, got %q", got)
	}
}

func TestParseUAArcBrowser(t *testing.T) {
	b, osName, dev := ParseUA("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) ArcMobile/1.0 Mobile/15E148 Safari/604.1")
	if b != "Arc" || osName != "iOS" || dev != "Mobile" {
		t.Fatalf("ParseUA Arc mobile = (%q, %q, %q), want (Arc, iOS, Mobile)", b, osName, dev)
	}
	b, osName, dev = ParseUA("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Arc/1.72.0 Chrome/131.0.0.0 Safari/537.36")
	if b != "Arc" || osName != "macOS" || dev != "Desktop" {
		t.Fatalf("ParseUA Arc desktop = (%q, %q, %q), want (Arc, macOS, Desktop)", b, osName, dev)
	}
}
