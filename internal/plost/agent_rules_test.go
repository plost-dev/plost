package plost

// Project rules that used to live as prose in AGENTS.md. Each test fails with the rule text, so the
// reason travels with the failure instead of sitting in the always-loaded instructions.

import (
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const frontendSrc = "../../frontend/src"

// walkFrontend calls fn for every .ts/.tsx/.css file under frontend/src (generated route tree excluded).
func walkFrontend(t *testing.T, fn func(rel, text string)) {
	t.Helper()
	err := filepath.WalkDir(frontendSrc, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := filepath.Ext(path)
		if ext != ".ts" && ext != ".tsx" && ext != ".css" || strings.HasSuffix(path, "routeTree.gen.ts") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(frontendSrc, path)
		fn(filepath.ToSlash(rel), string(b))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRuleFrontendSourceBans(t *testing.T) {
	bans := []struct {
		re     *regexp.Regexp
		except string
		rule   string
	}{
		{regexp.MustCompile(`type=["{]+"?password`), "components/PasswordInput.tsx",
			"密码输入框统一用 PasswordInput 组件（带显示明文的眼睛），不要直接写 type=\"password\""},
		{regexp.MustCompile(`\.blob\(\)`), "",
			"大备份必须流式处理，不得用 response.blob() 在浏览器里全量缓冲"},
		{regexp.MustCompile(`[?&]tab=|\{-\$tab\}`), "",
			"设置页一律用静态路径（/settings/<页>），不用 ?tab= 查询参数或 {-$tab} 动态分页参数"},
		{regexp.MustCompile(`(?i)allow-?outbound`), "",
			"-allow-outbound 只能由启动参数设置，界面里不得提供开关"},
	}
	walkFrontend(t, func(rel, text string) {
		for _, ban := range bans {
			if rel == ban.except {
				continue
			}
			if loc := ban.re.FindStringIndex(text); loc != nil {
				line := strings.Count(text[:loc[0]], "\n") + 1
				t.Errorf("frontend/src/%s:%d: %s", rel, line, ban.rule)
			}
		}
	})
}

// The six UI languages are listed twice: LOCALES in i18n.tsx and uiLocales on the server.
func TestRuleUILocalesMatchFrontend(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(frontendSrc, "lib/i18n.tsx"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	start := strings.Index(text, "export const LOCALES")
	end := strings.Index(text[start:], "] as const")
	if start < 0 || end < 0 {
		t.Fatal("LOCALES not found in i18n.tsx")
	}
	codes := map[string]bool{}
	for _, m := range regexp.MustCompile(`code: "([^"]+)"`).FindAllStringSubmatch(text[start:start+end], -1) {
		codes[m[1]] = true
	}
	for code := range codes {
		if !uiLocales[code] {
			t.Errorf("i18n.tsx 的 LOCALES 有 %s，auth.go 的 uiLocales 没有：两边要同步", code)
		}
	}
	for code := range uiLocales {
		if !codes[code] {
			t.Errorf("auth.go 的 uiLocales 有 %s，i18n.tsx 的 LOCALES 没有：两边要同步", code)
		}
	}
}

// Every routes/settings.<page>.tsx must also be in http.go's page whitelist, or a reload of that page 404s.
func TestRuleSettingsPagesAreServed(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(frontendSrc, "routes/settings.*.tsx"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no settings routes found: %v", err)
	}
	x := newTestApp(t)
	x.setup(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, f := range files {
		page := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "settings."), ".tsx")
		path := "/settings/" + page
		if page == "index" {
			path = "/settings"
		}
		resp, err := client.Get(x.server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound {
			t.Errorf("%s 返回 404：新增设置页时要把它加进 http.go 的页面白名单", path)
		}
	}
}

// Visitor and visit counts go through visitorSQL/visitSQL in visitors.go (HMAC visitor + 30-minute visits).
// count(DISTINCT user_id) is the retired per-browser count. The allowance below is the one existing use.
func TestRuleVisitorCountsUseVisitorSQL(t *testing.T) {
	allowed := map[string]int{"ui.go": 1} // online-now count on the site list
	re := regexp.MustCompile(`(?i)count\(\s*distinct\s+user_id`)
	found := map[string]int{}
	err := filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "frontend" || d.Name() == "data" || d.Name() == "dist") {
			return filepath.SkipDir
		}
		if d.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if n := len(re.FindAllIndex(b, -1)); n > 0 {
			found[filepath.Base(path)] += n
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for file, n := range found {
		if n > allowed[file] {
			t.Errorf("%s: %d 处 count(DISTINCT user_id)：访客/访问一律用 visitors.go 的 visitorSQL/visitSQL", file, n)
		}
	}
}
