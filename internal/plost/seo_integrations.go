package plost

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	eventingest "github.com/plost-dev/plost/internal/ingest"
)

const EnvSEOConfig = "PLOST_SEO_CONFIG"

type seoGoogleConfig struct {
	SiteURL     string `json:"siteUrl,omitempty"`
	ClientEmail string `json:"clientEmail,omitempty"`
	PrivateKey  string `json:"privateKey,omitempty"`
}

type seoBingConfig struct {
	SiteURL string `json:"siteUrl,omitempty"`
	APIKey  string `json:"apiKey,omitempty"`
}

type seoYandexConfig struct {
	OAuthToken string `json:"oauthToken,omitempty"`
	HostID     string `json:"hostId,omitempty"`
}

type seoIndexNowConfig struct {
	Key         string `json:"key,omitempty"`
	KeyLocation string `json:"keyLocation,omitempty"`
}

type seoBaiduConfig struct {
	SiteURL string `json:"siteUrl,omitempty"`
	Token   string `json:"token,omitempty"`
}

// siteSEOConfig holds search-platform API keys for one site inside EnvSEOConfig (never written to SQLite).
type siteSEOConfig struct {
	Google   *seoGoogleConfig   `json:"google,omitempty"`
	Bing     *seoBingConfig     `json:"bing,omitempty"`
	Yandex   *seoYandexConfig   `json:"yandex,omitempty"`
	IndexNow *seoIndexNowConfig `json:"indexNow,omitempty"`
	Baidu    *seoBaiduConfig    `json:"baidu,omitempty"`
}

func decodeSEOConfigs(raw string) (map[string]siteSEOConfig, error) {
	out := map[string]siteSEOConfig{}
	if strings.TrimSpace(raw) == "" {
		return out, nil
	}
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (a *App) seoSiteConfig(siteID int64) siteSEOConfig {
	a.keysMu.RLock()
	raw := a.cfg.SEOConfig
	a.keysMu.RUnlock()
	m, err := decodeSEOConfigs(raw)
	if err != nil {
		return siteSEOConfig{}
	}
	return m[strconvID(siteID)]
}

func (a *App) saveSiteSEOConfig(siteID int64, update func(*siteSEOConfig) error) (siteSEOConfig, error) {
	if a.cfg.EnvFile == "" {
		return siteSEOConfig{}, failure(400, "启动 Plost 时没有指定 env 文件（-env-file），请通过 -env-file 挂载配置文件后保存密钥")
	}
	a.keysMu.Lock()
	defer a.keysMu.Unlock()

	all, err := decodeSEOConfigs(a.cfg.SEOConfig)
	if err != nil {
		all = map[string]siteSEOConfig{}
	}
	key := strconvID(siteID)
	cur := all[key]
	if err := update(&cur); err != nil {
		return siteSEOConfig{}, err
	}
	if cur.Google == nil && cur.Bing == nil && cur.Yandex == nil && cur.IndexNow == nil && cur.Baidu == nil {
		delete(all, key)
	} else {
		all[key] = cur
	}
	raw, err := json.Marshal(all)
	if err != nil {
		return siteSEOConfig{}, err
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	if err := writeEnvKey(a.cfg.EnvFile, EnvSEOConfig, encoded); err != nil {
		return siteSEOConfig{}, failure(500, "无法写入 env 配置文件，请检查权限")
	}
	a.cfg.SEOConfig = encoded
	return cur, nil
}

func (a *App) seoHTTPClient() *http.Client {
	if a.seoHTTP != nil {
		return a.seoHTTP
	}
	c := newSiteHTTPClient(a.outboundAllow)
	c.Timeout = 15 * time.Second
	return c
}

var reIndexNowKey = regexp.MustCompile(`^[A-Za-z0-9-]{8,128}$`)

func seoSiteMatchesDomain(rawURL, domain string, allowScDomain bool) bool {
	s := strings.TrimSpace(rawURL)
	dom := eventingest.CanonicalHost(domain)
	if s == "" || dom == "" {
		return false
	}
	if allowScDomain && strings.HasPrefix(strings.ToLower(s), "sc-domain:") {
		prop := strings.TrimSuffix(strings.TrimSpace(s[len("sc-domain:"):]), "/")
		prop = eventingest.CanonicalHost(prop)
		return prop != "" && (dom == prop || strings.HasSuffix(dom, "."+prop))
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return false
	}
	h := eventingest.CanonicalHost(u.Hostname())
	return h != "" && (h == dom || strings.HasSuffix(dom, "."+h) || strings.HasSuffix(h, "."+dom))
}

func seoValidatePushURLs(raw []string, domain string) ([]string, error) {
	dom := eventingest.CanonicalHost(domain)
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		s := strings.TrimSpace(item)
		if s == "" {
			continue
		}
		u, err := url.Parse(s)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Hostname() == "" {
			return nil, failure(400, "推送地址格式无效，必须为当前站点的 http/https 完整链接")
		}
		if eventingest.CanonicalHost(u.Hostname()) != dom {
			return nil, failure(400, "仅允许推送当前站点域名下的链接")
		}
		clean := u.String()
		if _, dup := seen[clean]; !dup {
			seen[clean] = struct{}{}
			out = append(out, clean)
		}
		if len(out) > 100 {
			return nil, failure(400, "单次最多推送 100 条网址")
		}
	}
	if len(out) == 0 {
		return nil, failure(400, "请填写至少一条有效网址")
	}
	return out, nil
}

func parseGooglePrivateKey(raw string) (*rsa.PrivateKey, error) {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), `\n`, "\n")
	block, _ := pem.Decode([]byte(norm))
	if block == nil {
		return nil, errors.New("无效的 PEM 私钥")
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := k.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("需要 RSA 服务账号私钥")
		}
		return rsaKey, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, errors.New("无法解析 Google 服务账号私钥")
}

func buildGoogleJWTAssertion(clientEmail, pemKey, tokenURL string, now time.Time) (string, error) {
	rsaKey, err := parseGooglePrivateKey(pemKey)
	if err != nil {
		return "", err
	}
	enc := func(v any) (string, error) {
		b, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return base64.RawURLEncoding.EncodeToString(b), nil
	}
	hdr, err := enc(map[string]string{"alg": "RS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claims, err := enc(map[string]any{
		"iss":   clientEmail,
		"scope": "https://www.googleapis.com/auth/webmasters.readonly",
		"aud":   tokenURL,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	if err != nil {
		return "", err
	}
	signingInput := hdr + "." + claims
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

type seoGoogleView struct {
	Configured    bool   `json:"configured"`
	SiteURL       string `json:"siteUrl"`
	ClientEmail   string `json:"clientEmail"`
	HasPrivateKey bool   `json:"hasPrivateKey"`
}

type seoBingView struct {
	Configured bool   `json:"configured"`
	SiteURL    string `json:"siteUrl"`
	HasAPIKey  bool   `json:"hasApiKey"`
	MaskedKey  string `json:"maskedKey"`
}

type seoYandexView struct {
	Configured bool   `json:"configured"`
	HostID     string `json:"hostId"`
	HasToken   bool   `json:"hasToken"`
	MaskedKey  string `json:"maskedKey"`
}

type seoIndexNowView struct {
	Configured  bool   `json:"configured"`
	HasKey      bool   `json:"hasKey"`
	MaskedKey   string `json:"maskedKey"`
	KeyLocation string `json:"keyLocation"`
}

type seoBaiduView struct {
	Configured bool   `json:"configured"`
	SiteURL    string `json:"siteUrl"`
	HasToken   bool   `json:"hasToken"`
	MaskedKey  string `json:"maskedKey"`
}

type seoSettingsView struct {
	Editable bool            `json:"editable"`
	Google   seoGoogleView   `json:"google"`
	Bing     seoBingView     `json:"bing"`
	Yandex   seoYandexView   `json:"yandex"`
	IndexNow seoIndexNowView `json:"indexNow"`
	Baidu    seoBaiduView    `json:"baidu"`
}

func buildSEOSettingsView(domain string, cfg siteSEOConfig, editable bool) seoSettingsView {
	defaultURL := "https://" + domain + "/"
	v := seoSettingsView{
		Editable: editable,
		Google:   seoGoogleView{SiteURL: defaultURL},
		Bing:     seoBingView{SiteURL: defaultURL},
		IndexNow: seoIndexNowView{KeyLocation: defaultURL + "<key>.txt"},
		Baidu:    seoBaiduView{SiteURL: defaultURL},
	}
	if cfg.Google != nil {
		v.Google = seoGoogleView{
			Configured:    cfg.Google.SiteURL != "" && cfg.Google.ClientEmail != "" && cfg.Google.PrivateKey != "",
			SiteURL:       cfg.Google.SiteURL,
			ClientEmail:   cfg.Google.ClientEmail,
			HasPrivateKey: cfg.Google.PrivateKey != "",
		}
	}
	if cfg.Bing != nil {
		v.Bing = seoBingView{
			Configured: cfg.Bing.SiteURL != "" && cfg.Bing.APIKey != "",
			SiteURL:    cfg.Bing.SiteURL,
			HasAPIKey:  cfg.Bing.APIKey != "",
			MaskedKey:  maskKey(cfg.Bing.APIKey),
		}
	}
	if cfg.Yandex != nil {
		v.Yandex = seoYandexView{
			Configured: cfg.Yandex.OAuthToken != "",
			HostID:     cfg.Yandex.HostID,
			HasToken:   cfg.Yandex.OAuthToken != "",
			MaskedKey:  maskKey(cfg.Yandex.OAuthToken),
		}
	}
	if cfg.IndexNow != nil {
		loc := cfg.IndexNow.KeyLocation
		if loc == "" && cfg.IndexNow.Key != "" {
			loc = "https://" + domain + "/" + cfg.IndexNow.Key + ".txt"
		}
		v.IndexNow = seoIndexNowView{
			Configured:  cfg.IndexNow.Key != "",
			HasKey:      cfg.IndexNow.Key != "",
			MaskedKey:   maskKey(cfg.IndexNow.Key),
			KeyLocation: loc,
		}
	}
	if cfg.Baidu != nil {
		v.Baidu = seoBaiduView{
			Configured: cfg.Baidu.SiteURL != "" && cfg.Baidu.Token != "",
			SiteURL:    cfg.Baidu.SiteURL,
			HasToken:   cfg.Baidu.Token != "",
			MaskedKey:  maskKey(cfg.Baidu.Token),
		}
	}
	return v
}

func (a *App) siteSEOSettingsGet(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	cfg := a.seoSiteConfig(s.ID)
	return jsonResponse(w, buildSEOSettingsView(s.Domain, cfg, a.cfg.EnvFile != ""))
}

func (a *App) siteSEOSettingsPut(w http.ResponseWriter, r *http.Request) error {
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		return failure(404, "网站不存在")
	}
	var in struct {
		Provider           string `json:"provider"`
		Clear              bool   `json:"clear"`
		SiteURL            string `json:"siteUrl"`
		ClientEmail        string `json:"clientEmail"`
		PrivateKey         string `json:"privateKey"`
		ServiceAccountJSON string `json:"serviceAccountJson"`
		APIKey             string `json:"apiKey"`
		OAuthToken         string `json:"oauthToken"`
		HostID             string `json:"hostId"`
		Key                string `json:"key"`
		KeyLocation        string `json:"keyLocation"`
		Token              string `json:"token"`
	}
	if err := readJSON(w, r, &in); err != nil {
		return err
	}

	next, err := a.saveSiteSEOConfig(s.ID, func(cur *siteSEOConfig) error {
		switch strings.ToLower(strings.TrimSpace(in.Provider)) {
		case "google":
			if in.Clear {
				cur.Google = nil
				return nil
			}
			g := seoGoogleConfig{}
			if cur.Google != nil {
				g = *cur.Google
			}
			if strings.TrimSpace(in.ServiceAccountJSON) != "" {
				var sa struct {
					ClientEmail string `json:"client_email"`
					PrivateKey  string `json:"private_key"`
				}
				if json.Unmarshal([]byte(in.ServiceAccountJSON), &sa) != nil || strings.TrimSpace(sa.ClientEmail) == "" || strings.TrimSpace(sa.PrivateKey) == "" {
					return failure(400, "无法解析服务账号 JSON，请检查 client_email 与 private_key")
				}
				g.ClientEmail = strings.TrimSpace(sa.ClientEmail)
				g.PrivateKey = sa.PrivateKey
			}
			if u := strings.TrimSpace(in.SiteURL); u != "" {
				g.SiteURL = u
			} else if g.SiteURL == "" {
				g.SiteURL = "sc-domain:" + s.Domain
			}
			if email := strings.TrimSpace(in.ClientEmail); email != "" {
				g.ClientEmail = email
			}
			if pk := strings.TrimSpace(in.PrivateKey); pk != "" {
				g.PrivateKey = in.PrivateKey
			}
			if !seoSiteMatchesDomain(g.SiteURL, s.Domain, true) {
				return failure(400, "Google 资源地址必须属于当前站点（如 sc-domain:"+s.Domain+" 或 https://"+s.Domain+"/）")
			}
			if g.ClientEmail == "" || !strings.Contains(g.ClientEmail, "@") || len(g.ClientEmail) > 320 {
				return failure(400, "请填写有效的服务账号邮箱")
			}
			if _, perr := parseGooglePrivateKey(g.PrivateKey); perr != nil {
				return failure(400, perr.Error())
			}
			cur.Google = &g

		case "bing":
			if in.Clear {
				cur.Bing = nil
				return nil
			}
			b := seoBingConfig{}
			if cur.Bing != nil {
				b = *cur.Bing
			}
			if u := strings.TrimSpace(in.SiteURL); u != "" {
				b.SiteURL = u
			} else if b.SiteURL == "" {
				b.SiteURL = "https://" + s.Domain + "/"
			}
			if k := strings.TrimSpace(in.APIKey); k != "" {
				b.APIKey = k
			}
			if !seoSiteMatchesDomain(b.SiteURL, s.Domain, false) {
				return failure(400, "Bing 站点地址必须为当前站点的 http/https 链接")
			}
			if b.APIKey == "" || !plainKey(b.APIKey) || len(b.APIKey) > 512 {
				return failure(400, "请填写有效的 Bing Webmaster API Key")
			}
			cur.Bing = &b

		case "yandex":
			if in.Clear {
				cur.Yandex = nil
				return nil
			}
			y := seoYandexConfig{}
			if cur.Yandex != nil {
				y = *cur.Yandex
			}
			if tok := strings.TrimSpace(in.OAuthToken); tok != "" {
				y.OAuthToken = tok
			}
			if in.HostID != "" || cur.Yandex == nil {
				y.HostID = strings.TrimSpace(in.HostID)
			}
			if y.OAuthToken == "" || !plainKey(y.OAuthToken) || len(y.OAuthToken) > 1024 {
				return failure(400, "请填写有效的 Yandex OAuth Token")
			}
			if len(y.HostID) > 256 || !plainKey(y.HostID) {
				return failure(400, "Yandex Host ID 格式无效")
			}
			cur.Yandex = &y

		case "indexnow":
			if in.Clear {
				cur.IndexNow = nil
				return nil
			}
			ix := seoIndexNowConfig{}
			if cur.IndexNow != nil {
				ix = *cur.IndexNow
			}
			if k := strings.TrimSpace(in.Key); k != "" {
				ix.Key = k
			}
			if loc := strings.TrimSpace(in.KeyLocation); loc != "" {
				if !seoSiteMatchesDomain(loc, s.Domain, false) {
					return failure(400, "IndexNow Key 文件地址必须位于当前站点域名下")
				}
				ix.KeyLocation = loc
			} else if in.KeyLocation == "" && cur.IndexNow != nil && in.Key != "" {
				ix.KeyLocation = ""
			}
			if !reIndexNowKey.MatchString(ix.Key) {
				return failure(400, "IndexNow Key 须为 8–128 位字母、数字或连字符")
			}
			cur.IndexNow = &ix

		case "baidu":
			if in.Clear {
				cur.Baidu = nil
				return nil
			}
			bd := seoBaiduConfig{}
			if cur.Baidu != nil {
				bd = *cur.Baidu
			}
			if u := strings.TrimSpace(in.SiteURL); u != "" {
				bd.SiteURL = u
			} else if bd.SiteURL == "" {
				bd.SiteURL = "https://" + s.Domain
			}
			if tok := strings.TrimSpace(in.Token); tok != "" {
				bd.Token = tok
			}
			if !seoSiteMatchesDomain(bd.SiteURL, s.Domain, false) {
				return failure(400, "百度站点地址必须属于当前站点域名")
			}
			if bd.Token == "" || !plainKey(bd.Token) || len(bd.Token) > 256 {
				return failure(400, "请填写有效的百度普通收录 API Token")
			}
			cur.Baidu = &bd

		default:
			return failure(400, "不支持的搜索引擎配置项")
		}
		return nil
	})
	if err != nil {
		return err
	}
	return jsonResponse(w, buildSEOSettingsView(s.Domain, next, a.cfg.EnvFile != ""))
}

func seoJSONRequest(ctx context.Context, client *http.Client, method, rawURL string, headers map[string]string, body io.Reader, out any) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, raw, fmt.Errorf("upstream status %d", resp.StatusCode)
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp.StatusCode, raw, err
		}
	}
	return resp.StatusCode, raw, nil
}

func (a *App) fetchGoogleSearchConsole(ctx context.Context, cfg seoGoogleConfig, from, to string) (seoProviderSnapshot, error) {
	tokenURL := a.seoGoogleTokenURL
	if tokenURL == "" {
		tokenURL = "https://oauth2.googleapis.com/token"
	}
	apiBase := strings.TrimRight(a.seoGoogleAPIURL, "/")
	if apiBase == "" {
		apiBase = "https://www.googleapis.com"
	}

	assertion, err := buildGoogleJWTAssertion(cfg.ClientEmail, cfg.PrivateKey, tokenURL, time.Now())
	if err != nil {
		return seoProviderSnapshot{}, failure(400, "Google 服务账号私钥无效")
	}
	client := a.seoHTTPClient()
	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	status, _, err := seoJSONRequest(ctx, client, http.MethodPost, tokenURL, map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
	}, strings.NewReader(form.Encode()), &tok)
	if err != nil || tok.AccessToken == "" {
		if status == 400 || status == 401 || status == 403 {
			return seoProviderSnapshot{}, failure(502, "Google 鉴权失败，请检查服务账号密钥与 Search Console 权限")
		}
		return seoProviderSnapshot{}, failure(502, "无法获取 Google 访问令牌")
	}

	authHdr := map[string]string{
		"Authorization": "Bearer " + tok.AccessToken,
		"Content-Type":  "application/json",
	}
	siteEsc := url.PathEscape(cfg.SiteURL)
	queryEndpoint := apiBase + "/webmasters/v3/sites/" + siteEsc + "/searchAnalytics/query"

	queryPayload := func(dim string, limit int) ([]seoGoogleMetricRow, error) {
		bodyBytes, _ := json.Marshal(map[string]any{
			"startDate":  from,
			"endDate":    to,
			"dimensions": []string{dim},
			"rowLimit":   limit,
			"startRow":   0,
		})
		var res struct {
			Rows []seoGoogleMetricRow `json:"rows"`
		}
		st, _, err := seoJSONRequest(ctx, client, http.MethodPost, queryEndpoint, authHdr, bytes.NewReader(bodyBytes), &res)
		if err != nil {
			if st == 401 || st == 403 {
				return nil, failure(502, "该服务账号没有对应 Search Console 资源的读取权限")
			}
			return nil, failure(502, "读取 Google Search Console 数据失败")
		}
		return res.Rows, nil
	}

	qRows, err := queryPayload("query", 50)
	if err != nil {
		return seoProviderSnapshot{}, err
	}
	pRows, _ := queryPayload("page", 25)

	var smRes struct {
		Sitemap []struct {
			Path string `json:"path"`
		} `json:"sitemap"`
	}
	_, _, _ = seoJSONRequest(ctx, client, http.MethodGet, apiBase+"/webmasters/v3/sites/"+siteEsc+"/sitemaps", map[string]string{
		"Authorization": "Bearer " + tok.AccessToken,
	}, nil, &smRes)

	keywords := make([]seoKeywordRow, 0, len(qRows))
	for _, r := range qRows {
		if len(r.Keys) == 0 || strings.TrimSpace(r.Keys[0]) == "" {
			continue
		}
		keywords = append(keywords, seoKeywordRow{
			Query:       strings.TrimSpace(r.Keys[0]),
			Clicks:      math.Round(r.Clicks),
			Impressions: floatPtr(math.Round(r.Impressions)),
			CTR:         floatPtr(r.CTR),
			Position:    roundPosPtr(r.Position),
		})
	}
	pages := make([]seoPageRow, 0, len(pRows))
	for _, r := range pRows {
		if len(r.Keys) == 0 || strings.TrimSpace(r.Keys[0]) == "" {
			continue
		}
		pages = append(pages, seoPageRow{
			Page:        strings.TrimSpace(r.Keys[0]),
			Clicks:      math.Round(r.Clicks),
			Impressions: floatPtr(math.Round(r.Impressions)),
			CTR:         floatPtr(r.CTR),
			Position:    roundPosPtr(r.Position),
		})
	}

	return seoProviderSnapshot{
		Provider:  "google",
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		From:      from,
		To:        to,
		Resource:  cfg.SiteURL,
		RangeMode: "selected_days",
		Keywords:  keywords,
		Pages:     pages,
		IndexStats: &seoIndexStats{
			SitemapsCount: len(smRes.Sitemap),
		},
	}, nil
}

type seoGoogleMetricRow struct {
	Keys        []string `json:"keys"`
	Clicks      float64  `json:"clicks"`
	Impressions float64  `json:"impressions"`
	CTR         float64  `json:"ctr"`
	Position    float64  `json:"position"`
}

func parseBingMSDate(raw string) string {
	if !strings.HasPrefix(raw, "/Date(") {
		if len(raw) >= 10 && raw[4] == '-' && raw[7] == '-' {
			return raw[:10]
		}
		return ""
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(raw, "/Date("), ")/")
	var shiftMin int
	for i := 1; i < len(inner); i++ {
		if inner[i] == '+' || inner[i] == '-' {
			if len(inner[i:]) >= 5 {
				h, _ := strconv.Atoi(inner[i+1 : i+3])
				m, _ := strconv.Atoi(inner[i+3 : i+5])
				shiftMin = h*60 + m
				if inner[i] == '-' {
					shiftMin = -shiftMin
				}
			}
			inner = inner[:i]
			break
		}
	}
	ms, err := strconv.ParseInt(inner, 10, 64)
	if err != nil {
		return ""
	}
	t := time.UnixMilli(ms).UTC().Add(time.Duration(shiftMin) * time.Minute)
	return t.Format("2006-01-02")
}

func aggregateSEORows(input []seoKeywordRow, limit int) []seoKeywordRow {
	type grp struct {
		clicks      float64
		impressions float64
		hasImp      bool
		posWeighted float64
		posWeight   float64
		posSum      float64
		posCount    int
		singleCTR   *float64
	}
	byQuery := map[string]*grp{}
	order := make([]string, 0, len(input))
	for _, r := range input {
		q := strings.TrimSpace(r.Query)
		if q == "" {
			continue
		}
		g := byQuery[q]
		if g == nil {
			g = &grp{hasImp: r.Impressions != nil, singleCTR: r.CTR}
			byQuery[q] = g
			order = append(order, q)
		} else {
			g.singleCTR = nil
		}
		g.clicks += r.Clicks
		if r.Impressions == nil {
			g.hasImp = false
		} else if g.hasImp {
			g.impressions += *r.Impressions
		}
		if r.Position != nil && *r.Position >= 1 {
			if r.Impressions != nil && *r.Impressions > 0 {
				g.posWeighted += *r.Position * (*r.Impressions)
				g.posWeight += *r.Impressions
			}
			g.posSum += *r.Position
			g.posCount++
		}
	}
	out := make([]seoKeywordRow, 0, len(order))
	for _, q := range order {
		g := byQuery[q]
		row := seoKeywordRow{Query: q, Clicks: math.Round(g.clicks)}
		if g.hasImp {
			imp := math.Round(g.impressions)
			row.Impressions = &imp
			if imp > 0 {
				ctr := g.clicks / g.impressions
				if ctr <= 1 {
					row.CTR = &ctr
				}
			}
		} else if g.singleCTR != nil {
			row.CTR = g.singleCTR
		}
		if g.posWeight > 0 {
			row.Position = roundPosPtr(g.posWeighted / g.posWeight)
		} else if g.posCount > 0 {
			row.Position = roundPosPtr(g.posSum / float64(g.posCount))
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Clicks != out[j].Clicks {
			return out[i].Clicks > out[j].Clicks
		}
		return out[i].Query < out[j].Query
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (a *App) fetchBingWebmaster(ctx context.Context, cfg seoBingConfig) (seoProviderSnapshot, error) {
	base := strings.TrimRight(a.seoBingAPIURL, "/")
	if base == "" {
		base = "https://ssl.bing.com/webmaster/api.svc/json"
	}
	client := a.seoHTTPClient()
	buildURL := func(ep string) string {
		q := url.Values{"apikey": {cfg.APIKey}, "siteUrl": {cfg.SiteURL}}
		return base + "/" + ep + "?" + q.Encode()
	}

	type bingStatRow struct {
		Query                 string  `json:"Query"`
		QueryLower            string  `json:"query"`
		Clicks                float64 `json:"Clicks"`
		ClicksLower           float64 `json:"clicks"`
		Impressions           float64 `json:"Impressions"`
		ImpressionsLower      float64 `json:"impressions"`
		AvgImpressionPosition float64 `json:"AvgImpressionPosition"`
		AvgPosLower           float64 `json:"avgImpressionPosition"`
		Date                  string  `json:"Date"`
		DateLower             string  `json:"date"`
	}
	var qRes struct {
		D []bingStatRow `json:"d"`
	}
	st, _, err := seoJSONRequest(ctx, client, http.MethodGet, buildURL("GetQueryStats"), map[string]string{"Accept": "application/json"}, nil, &qRes)
	if err != nil {
		if st == 401 || st == 403 {
			return seoProviderSnapshot{}, failure(502, "Bing Webmaster API Key 无效或无权限访问该站点")
		}
		return seoProviderSnapshot{}, failure(502, "无法连接 Bing Webmaster 接口")
	}

	var dates []string
	rawQueries := make([]seoKeywordRow, 0, len(qRes.D))
	for _, r := range qRes.D {
		name := strings.TrimSpace(r.Query)
		if name == "" {
			name = strings.TrimSpace(r.QueryLower)
		}
		if name == "" {
			continue
		}
		cl := r.Clicks
		if cl == 0 && r.ClicksLower != 0 {
			cl = r.ClicksLower
		}
		im := r.Impressions
		if im == 0 && r.ImpressionsLower != 0 {
			im = r.ImpressionsLower
		}
		pos := r.AvgImpressionPosition
		if pos == 0 && r.AvgPosLower != 0 {
			pos = r.AvgPosLower
		}
		d := r.Date
		if d == "" {
			d = r.DateLower
		}
		if ds := parseBingMSDate(d); ds != "" {
			dates = append(dates, ds)
		}
		rawQueries = append(rawQueries, seoKeywordRow{
			Query:       name,
			Clicks:      cl,
			Impressions: floatPtr(im),
			Position:    roundPosPtr(pos),
		})
	}
	sort.Strings(dates)

	var pRes struct {
		D []bingStatRow `json:"d"`
	}
	_, _, _ = seoJSONRequest(ctx, client, http.MethodGet, buildURL("GetPageStats"), map[string]string{"Accept": "application/json"}, nil, &pRes)
	rawPages := make([]seoKeywordRow, 0, len(pRes.D))
	for _, r := range pRes.D {
		pg := strings.TrimSpace(r.Query)
		if pg == "" {
			pg = strings.TrimSpace(r.QueryLower)
		}
		if pg == "" {
			continue
		}
		rawPages = append(rawPages, seoKeywordRow{
			Query:       pg,
			Clicks:      max(r.Clicks, r.ClicksLower),
			Impressions: floatPtr(max(r.Impressions, r.ImpressionsLower)),
			Position:    roundPosPtr(max(r.AvgImpressionPosition, r.AvgPosLower)),
		})
	}
	aggPages := aggregateSEORows(rawPages, 25)
	pages := make([]seoPageRow, 0, len(aggPages))
	for _, p := range aggPages {
		pages = append(pages, seoPageRow{
			Page:        p.Query,
			Clicks:      p.Clicks,
			Impressions: p.Impressions,
			CTR:         p.CTR,
			Position:    p.Position,
		})
	}

	var crawlRes struct {
		D []struct {
			InIndex      int64  `json:"InIndex"`
			CrawledPages int64  `json:"CrawledPages"`
			CrawlErrors  int64  `json:"CrawlErrors"`
			Date         string `json:"Date"`
		} `json:"d"`
	}
	_, _, _ = seoJSONRequest(ctx, client, http.MethodGet, buildURL("GetCrawlStats"), map[string]string{"Accept": "application/json"}, nil, &crawlRes)
	var idxStats *seoIndexStats
	if len(crawlRes.D) > 0 {
		latest := crawlRes.D[0]
		latestDate := parseBingMSDate(latest.Date)
		for _, item := range crawlRes.D[1:] {
			if ds := parseBingMSDate(item.Date); ds > latestDate {
				latestDate = ds
				latest = item
			}
		}
		idxStats = &seoIndexStats{
			InIndex:      latest.InIndex,
			CrawledPages: latest.CrawledPages,
			CrawlErrors:  latest.CrawlErrors,
		}
	}

	snap := seoProviderSnapshot{
		Provider:   "bing",
		FetchedAt:  time.Now().UTC().Format(time.RFC3339),
		Resource:   cfg.SiteURL,
		RangeMode:  "provider_available",
		Keywords:   aggregateSEORows(rawQueries, 50),
		Pages:      pages,
		IndexStats: idxStats,
	}
	if len(dates) > 0 {
		snap.From = dates[0]
		snap.To = dates[len(dates)-1]
	}
	return snap, nil
}

func (a *App) fetchYandexWebmaster(ctx context.Context, domain string, cfg seoYandexConfig, from, to string) (seoProviderSnapshot, error) {
	base := strings.TrimRight(a.seoYandexAPIURL, "/")
	if base == "" {
		base = "https://api.webmaster.yandex.net/v4"
	}
	client := a.seoHTTPClient()
	hdr := map[string]string{
		"Authorization": "OAuth " + cfg.OAuthToken,
		"Accept":        "application/json",
	}

	var userRes struct {
		UserID int64 `json:"user_id"`
	}
	st, _, err := seoJSONRequest(ctx, client, http.MethodGet, base+"/user", hdr, nil, &userRes)
	if err != nil || userRes.UserID == 0 {
		if st == 401 || st == 403 {
			return seoProviderSnapshot{}, failure(502, "Yandex OAuth Token 无效或权限不足")
		}
		return seoProviderSnapshot{}, failure(502, "无法连接 Yandex Webmaster 接口")
	}

	uidStr := strconv.FormatInt(userRes.UserID, 10)
	hostID := cfg.HostID
	resource := hostID
	if hostID == "" {
		var hostsRes struct {
			Hosts []struct {
				HostID         string `json:"host_id"`
				UnicodeHostURL string `json:"unicode_host_url"`
				ASCIIHostURL   string `json:"ascii_host_url"`
				Verified       bool   `json:"verified"`
			} `json:"hosts"`
		}
		if _, _, err := seoJSONRequest(ctx, client, http.MethodGet, base+"/user/"+uidStr+"/hosts", hdr, nil, &hostsRes); err != nil {
			return seoProviderSnapshot{}, failure(502, "无法读取 Yandex 站点列表")
		}
		bestScore := -1
		for _, h := range hostsRes.Hosts {
			candidate := h.UnicodeHostURL
			if candidate == "" {
				candidate = h.ASCIIHostURL
			}
			if !seoSiteMatchesDomain(candidate, domain, false) {
				continue
			}
			score := 0
			if h.Verified {
				score += 4
			}
			if strings.HasPrefix(candidate, "https://") {
				score += 2
			}
			if score > bestScore {
				bestScore = score
				hostID = h.HostID
				resource = candidate
			}
		}
		if hostID == "" {
			return seoProviderSnapshot{}, failure(404, "在 Yandex Webmaster 账号中未找到当前域名，请在配置中手动填写 Host ID")
		}
	}

	hostPath := base + "/user/" + uidStr + "/hosts/" + url.PathEscape(hostID)
	var sumRes struct {
		SQI             int64 `json:"sqi"`
		SearchablePages int64 `json:"searchable_pages_count"`
		ExcludedPages   int64 `json:"excluded_pages_count"`
	}
	_, _, _ = seoJSONRequest(ctx, client, http.MethodGet, hostPath+"/summary", hdr, nil, &sumRes)

	qParams := url.Values{
		"order_by": {"TOTAL_CLICKS"},
		"limit":    {"50"},
	}
	for _, ind := range []string{"TOTAL_SHOWS", "TOTAL_CLICKS", "AVG_SHOW_POSITION"} {
		qParams.Add("query_indicator", ind)
	}
	if from != "" && to != "" {
		qParams.Set("date_from", from)
		qParams.Set("date_to", to)
	}
	var popRes struct {
		DateFrom string `json:"date_from"`
		DateTo   string `json:"date_to"`
		Queries  []struct {
			QueryText  string             `json:"query_text"`
			Indicators map[string]float64 `json:"indicators"`
		} `json:"queries"`
	}
	if _, _, err := seoJSONRequest(ctx, client, http.MethodGet, hostPath+"/search-queries/popular?"+qParams.Encode(), hdr, nil, &popRes); err != nil {
		return seoProviderSnapshot{}, failure(502, "读取 Yandex 热门搜索词失败")
	}

	keywords := make([]seoKeywordRow, 0, len(popRes.Queries))
	for _, item := range popRes.Queries {
		text := strings.TrimSpace(item.QueryText)
		if text == "" {
			continue
		}
		clicksVal := math.Round(item.Indicators["TOTAL_CLICKS"])
		shows := item.Indicators["TOTAL_SHOWS"]
		pos := item.Indicators["AVG_SHOW_POSITION"]
		var ctrPtr *float64
		if shows > 0 {
			c := clicksVal / shows
			if c <= 1 {
				ctrPtr = &c
			}
		}
		keywords = append(keywords, seoKeywordRow{
			Query:       text,
			Clicks:      clicksVal,
			Impressions: floatPtr(math.Round(shows)),
			CTR:         ctrPtr,
			Position:    roundPosPtr(pos),
		})
	}
	sort.Slice(keywords, func(i, j int) bool {
		if keywords[i].Clicks != keywords[j].Clicks {
			return keywords[i].Clicks > keywords[j].Clicks
		}
		return keywords[i].Query < keywords[j].Query
	})

	return seoProviderSnapshot{
		Provider:  "yandex",
		FetchedAt: time.Now().UTC().Format(time.RFC3339),
		From:      firstNonEmpty(popRes.DateFrom, from),
		To:        firstNonEmpty(popRes.DateTo, to),
		Resource:  resource,
		RangeMode: "selected_days",
		Keywords:  keywords,
		IndexStats: &seoIndexStats{
			SQI:             sumRes.SQI,
			SearchablePages: sumRes.SearchablePages,
			ExcludedPages:   sumRes.ExcludedPages,
		},
	}, nil
}

func (a *App) pushIndexNow(ctx context.Context, domain string, cfg seoIndexNowConfig, urls []string) seoPushLogEntry {
	endpoint := a.seoIndexNowURL
	if endpoint == "" {
		endpoint = "https://api.indexnow.org/indexnow"
	}
	loc := cfg.KeyLocation
	if loc == "" {
		loc = "https://" + domain + "/" + cfg.Key + ".txt"
	}
	payload, _ := json.Marshal(map[string]any{
		"host":        eventingest.CanonicalHost(domain),
		"key":         cfg.Key,
		"keyLocation": loc,
		"urlList":     urls,
	})
	st, raw, err := seoJSONRequest(ctx, a.seoHTTPClient(), http.MethodPost, endpoint, map[string]string{
		"Content-Type": "application/json; charset=utf-8",
	}, bytes.NewReader(payload), nil)
	entry := seoPushLogEntry{
		At:         time.Now().Unix(),
		Provider:   "indexnow",
		Count:      len(urls),
		Status:     st,
		OK:         err == nil && (st >= 200 && st < 300),
		SampleURLs: urls[:min(3, len(urls))],
	}
	if entry.OK {
		entry.Message = fmt.Sprintf("已通知 IndexNow 收录 %d 条网址", len(urls))
	} else if st == 403 {
		entry.Message = "IndexNow 校验密钥文件失败（请确认站点根目录存在对应 .txt 文件）"
	} else if st == 422 {
		entry.Message = "推送地址与域名不匹配"
	} else {
		entry.Message = fmt.Sprintf("IndexNow 返回状态 %d (%s)", st, short(strings.TrimSpace(string(raw)), 120))
	}
	return entry
}

func (a *App) pushBaiduURLs(ctx context.Context, cfg seoBaiduConfig, urls []string) seoPushLogEntry {
	endpoint := a.seoBaiduPushURL
	if endpoint == "" {
		endpoint = "http://data.zz.baidu.com/urls"
	}
	siteParam := strings.TrimSpace(cfg.SiteURL)
	if u, perr := url.Parse(siteParam); perr == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		siteParam = u.Scheme + "://" + u.Host
	}
	target := endpoint + "?site=" + siteParam + "&token=" + url.QueryEscape(cfg.Token)
	body := strings.Join(urls, "\n")

	var res struct {
		Success int    `json:"success"`
		Remain  *int   `json:"remain"`
		Error   int    `json:"error"`
		Message string `json:"message"`
	}
	st, raw, err := seoJSONRequest(ctx, a.seoHTTPClient(), http.MethodPost, target, map[string]string{
		"Content-Type": "text/plain",
	}, strings.NewReader(body), &res)
	entry := seoPushLogEntry{
		At:         time.Now().Unix(),
		Provider:   "baidu",
		Count:      len(urls),
		Status:     st,
		Remain:     res.Remain,
		SampleURLs: urls[:min(3, len(urls))],
	}
	if err == nil && st >= 200 && st < 300 && res.Error == 0 {
		entry.OK = true
		entry.Count = res.Success
		entry.Message = fmt.Sprintf("百度已接收 %d 条链接", res.Success)
	} else {
		_ = json.Unmarshal(raw, &res)
		msg := strings.TrimSpace(res.Message)
		if msg == "" {
			msg = short(strings.TrimSpace(string(raw)), 120)
		}
		entry.Message = fmt.Sprintf("百度推送失败 (%d): %s", st, msg)
	}
	return entry
}

func floatPtr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	return &v
}

func roundPosPtr(v float64) *float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 1 {
		return nil
	}
	r := math.Round(v*10) / 10
	return &r
}
