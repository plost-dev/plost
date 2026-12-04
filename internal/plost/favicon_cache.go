package plost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

const faviconFreshFor = 7 * 24 * time.Hour
const faviconRetryAfter = 15 * time.Minute
const faviconCacheLimit = 512

type cachedFavicon struct {
	Version      int       `json:"version"`
	Host         string    `json:"host"`
	Kind         string    `json:"kind"`
	Data         []byte    `json:"data"`
	Digest       string    `json:"digest"`
	VerifiedAt   time.Time `json:"verified_at"`
	Verification string    `json:"verification"`
}

// Derived files live separately from site_icons: refresh can never overwrite an uploaded icon.
type faviconCache struct {
	dir     string
	client  *http.Client
	start   func(func(context.Context)) bool
	now     func() time.Time
	mu      sync.Mutex
	active  map[string]chan struct{}
	changed chan struct{}
	retry   map[string]time.Time
	writeMu sync.Mutex
}

func newFaviconCache(dir string, client *http.Client, start func(func(context.Context)) bool) *faviconCache {
	return &faviconCache{dir: filepath.Join(dir, "favicon-cache"), client: client, start: start, now: time.Now, active: map[string]chan struct{}{}, retry: map[string]time.Time{}, changed: make(chan struct{})}
}

func (c *faviconCache) path(host string) string {
	return filepath.Join(c.dir, faviconDigest([]byte(host))+".json")
}

func (c *faviconCache) load(host string) *cachedFavicon {
	file, err := os.Open(c.path(host))
	if err != nil {
		return nil
	}
	defer file.Close()
	var icon cachedFavicon
	data, err := io.ReadAll(io.LimitReader(file, 512<<10))
	if err != nil || json.Unmarshal(data, &icon) != nil {
		return nil
	}
	if icon.Version != 1 || icon.Host != host || len(icon.Data) == 0 || len(icon.Data) > siteIconMax || icon.Digest != faviconDigest(icon.Data) || icon.VerifiedAt.IsZero() || (icon.Verification != "website-declaration" && icon.Verification != "favicon.la-matched") {
		return nil
	}
	switch icon.Kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/svg+xml":
	default:
		return nil
	}
	return &icon
}

// A single flight per host and at most four upstream jobs keep reports responsive and bound public misses.
func (c *faviconCache) reserve(host string) (chan struct{}, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if done := c.active[host]; done != nil {
		return done, false
	}
	if c.now().Before(c.retry[host]) || len(c.active) >= 4 {
		return nil, false
	}
	done := make(chan struct{})
	c.active[host] = done
	return done, true
}

func (c *faviconCache) finish(host string, success bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if success {
		delete(c.retry, host)
	} else {
		if len(c.retry) >= faviconCacheLimit {
			for key, until := range c.retry {
				if !c.now().Before(until) {
					delete(c.retry, key)
				}
			}
			if len(c.retry) >= faviconCacheLimit {
				for key := range c.retry {
					delete(c.retry, key)
					break
				}
			}
		}
		c.retry[host] = c.now().Add(faviconRetryAfter)
	}
	if done := c.active[host]; done != nil {
		delete(c.active, host)
		close(done)
	}
	close(c.changed)
	c.changed = make(chan struct{})
}

func (c *faviconCache) get(parent context.Context, host string) (*cachedFavicon, string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	for {
		old := c.load(host)
		if old != nil && c.now().Sub(old.VerifiedAt) < faviconFreshFor {
			return old, "hit"
		}
		done, owner := c.reserve(host)
		if owner {
			// Another request may have finished between the initial disk read and taking the flight.
			if current := c.load(host); current != nil && c.now().Sub(current.VerifiedAt) < faviconFreshFor {
				c.finish(host, true)
				return current, "hit"
			}
		}
		if old != nil {
			if owner {
				if c.start == nil || !c.start(func(ctx context.Context) { _, err := c.refresh(ctx, host); c.finish(host, err == nil) }) {
					c.finish(host, false)
				}
			}
			return old, "stale"
		}
		if owner {
			icon, err := c.refresh(ctx, host)
			c.finish(host, err == nil)
			return icon, "miss"
		}
		if done != nil {
			select {
			case <-done:
				return c.load(host), "hit"
			case <-ctx.Done():
				return nil, "unavailable"
			}
		}
		// A cold report may need more than four different icons. Wait for a worker rather than
		// returning a successful placeholder that would stay visible after the workers become free.
		c.mu.Lock()
		retrying := c.now().Before(c.retry[host])
		free := len(c.active) < 4
		changed := c.changed
		c.mu.Unlock()
		if retrying {
			return nil, "unavailable"
		}
		if free {
			continue
		}
		select {
		case <-changed:
			continue
		case <-ctx.Done():
			return nil, "unavailable"
		}
	}
}

func (c *faviconCache) refresh(parent context.Context, host string) (*cachedFavicon, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	service, _ := url.Parse("https://favicon.la/" + url.PathEscape(host))
	data, err := c.fetch(ctx, service, siteIconMax, false, host)
	if err != nil {
		return nil, err
	}
	candidate, err := validateFaviconImage(data)
	if err != nil {
		return nil, err
	}
	declared, err := c.websiteIcons(ctx, host)
	if err != nil {
		return nil, err
	}
	var official *faviconImage
	for _, address := range declared {
		body, err := c.fetch(ctx, address, siteIconMax, false, host)
		if err != nil {
			continue
		}
		verified, err := validateFaviconImage(body)
		if err != nil {
			continue
		}
		if official == nil {
			copy := verified
			official = &copy
		}
		if sameFavicon(candidate, verified) {
			return c.save(host, candidate, "favicon.la-matched")
		}
	}
	// The site's own declared icon is authoritative when a third-party image is different or cannot be compared.
	if official != nil {
		return c.save(host, *official, "website-declaration")
	}
	return nil, errors.New("favicon could not be verified against the website")
}

func (a *App) refreshSiteIcon(w http.ResponseWriter, r *http.Request) error {
	a.mu.RLock()
	s, err := readSite(r.Context(), a.db, r.PathValue("domain"))
	if err != nil {
		a.mu.RUnlock()
		return failure(404, "网站不存在")
	}
	var manual bool
	err = a.db.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM site_icons WHERE site_id=?)", s.ID).Scan(&manual)
	a.mu.RUnlock()
	if err != nil {
		return err
	}
	if manual {
		return failure(409, "请先恢复默认图标")
	}
	host, ok := publicFaviconHost(s.Domain)
	if !ok || a.favicons == nil {
		return failure(400, "暂未获取到可验证的图标")
	}
	c := a.favicons
	c.mu.Lock()
	delete(c.retry, host)
	c.mu.Unlock()
	_, owner := c.reserve(host)
	if !owner {
		return failure(429, "图标正在更新，请稍后重试")
	}
	icon, err := c.refresh(r.Context(), host)
	c.finish(host, err == nil)
	if err != nil {
		if c.load(host) != nil {
			return failure(502, "获取失败，已保留上次图标")
		}
		return failure(502, "暂未获取到可验证的图标")
	}
	return jsonResponse(w, map[string]any{"verifiedAt": icon.VerifiedAt, "cached": true})
}

func faviconSite(host string) string {
	host = strings.ToLower(host)
	site, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return site
}

func (c *faviconCache) fetch(ctx context.Context, address *url.URL, limit int64, page bool, host string) ([]byte, error) {
	if err := validatePublicURL(address); err != nil {
		return nil, err
	}
	client := *c.client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := followPublicRedirect(req, via); err != nil {
			return err
		}
		if page && faviconSite(req.URL.Hostname()) != faviconSite(host) {
			return errors.New("website redirected to another domain")
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; Plost-Favicon/1.0)")
	if page {
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
	} else {
		req.Header.Set("Accept", "image/svg+xml,image/png,image/webp,image/x-icon,image/jpeg,image/gif;q=0.9")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || (page && faviconSite(resp.Request.URL.Hostname()) != faviconSite(host)) {
		return nil, errors.New("icon source unavailable")
	}
	// Relative icon links resolve against the final document, including a same-site redirect to a subdirectory.
	if page {
		*address = *resp.Request.URL
	}
	if resp.ContentLength > limit {
		return nil, errFaviconImage
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, errFaviconImage
	}
	if page {
		kind := strings.TrimSpace(strings.ToLower(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
		if kind != "text/html" && kind != "application/xhtml+xml" {
			return nil, errors.New("website did not return HTML")
		}
	}
	return data, nil
}

func (c *faviconCache) websiteIcons(ctx context.Context, host string) ([]*url.URL, error) {
	root, _ := url.Parse("https://" + host + "/")
	data, err := c.fetch(ctx, root, 512<<10, true, host)
	if err != nil {
		return nil, err
	}
	tokenizer := html.NewTokenizer(strings.NewReader(string(data)))
	base := root
	var icons, touch []*url.URL
	seen := map[string]bool{}
	for {
		token := tokenizer.Next()
		if token == html.ErrorToken {
			if tokenizer.Err() != io.EOF {
				return nil, tokenizer.Err()
			}
			break
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		t := tokenizer.Token()
		if t.Data == "body" {
			break
		}
		attrs := map[string]string{}
		for _, a := range t.Attr {
			attrs[a.Key] = a.Val
		}
		if t.Data == "base" {
			if u, e := root.Parse(attrs["href"]); e == nil && validatePublicURL(u) == nil {
				base = u
			}
			continue
		}
		if t.Data != "link" || attrs["href"] == "" {
			continue
		}
		rels := strings.Fields(strings.ToLower(attrs["rel"]))
		regular, apple := faviconContains(rels, "icon"), faviconContains(rels, "apple-touch-icon") || faviconContains(rels, "apple-touch-icon-precomposed")
		if !regular && !apple {
			continue
		}
		u, e := base.Parse(attrs["href"])
		if e != nil || validatePublicURL(u) != nil || seen[u.String()] {
			continue
		}
		seen[u.String()] = true
		if regular {
			icons = append(icons, u)
		} else {
			touch = append(touch, u)
		}
		if len(icons)+len(touch) >= 8 {
			break
		}
	}
	icons = append(icons, touch...)
	fallback := root.ResolveReference(&url.URL{Path: "/favicon.ico"})
	if !seen[fallback.String()] {
		icons = append(icons, fallback)
	}
	return icons, nil
}

func (c *faviconCache) save(host string, image faviconImage, verification string) (*cachedFavicon, error) {
	icon := &cachedFavicon{Version: 1, Host: host, Kind: image.kind, Data: image.data, Digest: faviconDigest(image.data), VerifiedAt: c.now().UTC(), Verification: verification}
	data, err := json.Marshal(icon)
	if err != nil {
		return nil, err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if err = os.MkdirAll(c.dir, 0700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(c.dir, ".icon-*")
	if err != nil {
		return nil, err
	}
	temp := file.Name()
	defer os.Remove(temp)
	if _, err = file.Write(data); err != nil {
		file.Close()
		return nil, err
	}
	if err = file.Sync(); err != nil {
		file.Close()
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	if err = os.Rename(temp, c.path(host)); err != nil {
		return nil, err
	}
	// Limit disposable automatic entries without touching manual uploads or the just-verified record.
	entries, _ := os.ReadDir(c.dir)
	type entry struct {
		name string
		at   time.Time
	}
	var files []entry
	for _, item := range entries {
		if !item.IsDir() && len(item.Name()) == 69 && strings.HasSuffix(item.Name(), ".json") && strings.Trim(item.Name()[:64], "0123456789abcdef") == "" {
			if info, e := item.Info(); e == nil {
				files = append(files, entry{item.Name(), info.ModTime()})
			}
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].at.Before(files[j].at) })
	remaining := len(files)
	for _, old := range files {
		if remaining <= faviconCacheLimit {
			break
		}
		if filepath.Join(c.dir, old.name) != c.path(host) {
			if os.Remove(filepath.Join(c.dir, old.name)) == nil {
				remaining--
			}
		}
	}
	return icon, nil
}

func (a *App) serveCachedFavicon(w http.ResponseWriter, r *http.Request, host string) bool {
	if a.favicons == nil {
		return false
	}
	icon, status := a.favicons.get(r.Context(), host)
	if icon == nil {
		return false
	}
	// An upload arriving during a cold fetch still wins this response.
	if a.serveSiteIcon(w, r, host) {
		return true
	}
	h := w.Header()
	h.Set("Content-Type", icon.Kind)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Plost-Icon-Cache", status)
	h.Set("ETag", `"`+icon.Digest+`"`)
	// The browser revalidates cheap local responses; the upstream stays cached for a week.
	// This also makes an explicit icon refresh visible on other pages immediately.
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	if r.Header.Get("If-None-Match") == `"`+icon.Digest+`"` {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	_, _ = w.Write(icon.Data)
	return true
}
