package favicon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/netguard"
	"golang.org/x/net/html"
	"golang.org/x/net/publicsuffix"
)

const (
	// FreshFor is how long a verified favicon stays fresh before re-checking in the background.
	FreshFor = 7 * 24 * time.Hour
	// RetryAfter limits retries after a failed upstream favicon lookup.
	RetryAfter = 15 * time.Minute
	// CacheLimit caps the number of derived cached favicon files kept on disk.
	CacheLimit = 512
)

// CachedIcon is the persisted disk format for fetched and verified third-party/website favicons.
type CachedIcon struct {
	Version      int       `json:"version"`
	Host         string    `json:"host"`
	Kind         string    `json:"kind"`
	Data         []byte    `json:"data"`
	Digest       string    `json:"digest"`
	VerifiedAt   time.Time `json:"verified_at"`
	Verification string    `json:"verification"`
}

// Cache validates, caches, and rate-limits fetched favicons on disk separately from manual uploads.
type Cache struct {
	dir     string
	client  *http.Client
	start   func(func(context.Context)) bool
	now     func() time.Time
	mu      sync.Mutex
	active  map[string]chan struct{}
	changed chan struct{}
	retry   map[string]time.Time
	writeMu sync.Mutex
	saved   func(host string)
}

// NewCache creates a disk-backed favicon cache under filepath.Join(dir, "favicon-cache").
func NewCache(dir string, client *http.Client, start func(func(context.Context)) bool) *Cache {
	return &Cache{
		dir:     filepath.Join(dir, "favicon-cache"),
		client:  client,
		start:   start,
		now:     time.Now,
		active:  map[string]chan struct{}{},
		retry:   map[string]time.Time{},
		changed: make(chan struct{}),
	}
}

// Dir returns the cache directory path.
func (c *Cache) Dir() string { return c.dir }

// SetClient updates the HTTP client under the cache mutex.
func (c *Cache) SetClient(client *http.Client) {
	c.mu.Lock()
	c.client = client
	c.mu.Unlock()
}

// SetSaved updates the saved callback under the cache mutex.
func (c *Cache) SetSaved(fn func(host string)) {
	c.mu.Lock()
	c.saved = fn
	c.mu.Unlock()
}

// SetNow updates the clock function under the cache mutex (primarily for deterministic tests).
func (c *Cache) SetNow(fn func() time.Time) {
	c.mu.Lock()
	if fn == nil {
		fn = time.Now
	}
	c.now = fn
	c.mu.Unlock()
}

// SetStart updates the background task starter under the cache mutex.
func (c *Cache) SetStart(fn func(func(context.Context)) bool) {
	c.mu.Lock()
	c.start = fn
	c.mu.Unlock()
}

func (c *Cache) currentStart() func(func(context.Context)) bool {
	c.mu.Lock()
	fn := c.start
	c.mu.Unlock()
	return fn
}

func (c *Cache) currentClient() *http.Client {
	c.mu.Lock()
	cl := c.client
	c.mu.Unlock()
	return cl
}

func (c *Cache) currentNow() time.Time {
	c.mu.Lock()
	fn := c.now
	c.mu.Unlock()
	return fn()
}

// Path returns the JSON cache path for host.
func (c *Cache) Path(host string) string {
	return filepath.Join(c.dir, Digest([]byte(host))+".json")
}

// RemoveHost deletes the cached icon file for host under writeMu.
func (c *Cache) RemoveHost(host string) {
	c.writeMu.Lock()
	_ = os.Remove(c.Path(host))
	c.writeMu.Unlock()
}

// ClearRetry forgets any retry cooldown stored for host.
func (c *Cache) ClearRetry(host string) {
	c.mu.Lock()
	delete(c.retry, host)
	c.mu.Unlock()
}

// Load reads and verifies a cached favicon JSON file from disk.
func (c *Cache) Load(host string) *CachedIcon {
	file, err := os.Open(c.Path(host))
	if err != nil {
		return nil
	}
	defer file.Close()
	var icon CachedIcon
	data, err := io.ReadAll(io.LimitReader(file, 512<<10))
	if err != nil || json.Unmarshal(data, &icon) != nil {
		return nil
	}
	if icon.Version != 1 || icon.Host != host || len(icon.Data) == 0 || len(icon.Data) > SiteIconMax || icon.Digest != Digest(icon.Data) || icon.VerifiedAt.IsZero() || (icon.Verification != "website-declaration" && icon.Verification != "favicon.la-matched") {
		return nil
	}
	switch icon.Kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/x-icon", "image/svg+xml":
	default:
		return nil
	}
	return &icon
}

// Reserve claims an in-flight refresh slot for host.
func (c *Cache) Reserve(host string) (chan struct{}, bool) {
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

// Finish completes an in-flight refresh slot for host and updates retry backoff.
func (c *Cache) Finish(host string, success bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if success {
		delete(c.retry, host)
	} else {
		if len(c.retry) >= CacheLimit {
			for key, until := range c.retry {
				if !c.now().Before(until) {
					delete(c.retry, key)
				}
			}
			if len(c.retry) >= CacheLimit {
				for key := range c.retry {
					delete(c.retry, key)
					break
				}
			}
		}
		c.retry[host] = c.now().Add(RetryAfter)
	}
	if done := c.active[host]; done != nil {
		delete(c.active, host)
		close(done)
	}
	close(c.changed)
	c.changed = make(chan struct{})
}

// Get returns a fresh/stale cached favicon or fetches and verifies one on demand.
func (c *Cache) Get(parent context.Context, host string) (*CachedIcon, string) {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	for {
		old := c.Load(host)
		if old != nil && c.currentNow().Sub(old.VerifiedAt) < FreshFor {
			return old, "hit"
		}
		done, owner := c.Reserve(host)
		if owner {
			if current := c.Load(host); current != nil && c.currentNow().Sub(current.VerifiedAt) < FreshFor {
				c.Finish(host, true)
				return current, "hit"
			}
		}
		if old != nil {
			if owner {
				start := c.currentStart()
				if start == nil || !start(func(ctx context.Context) { _, err := c.Refresh(ctx, host); c.Finish(host, err == nil) }) {
					c.Finish(host, false)
				}
			}
			return old, "stale"
		}
		if owner {
			icon, err := c.Refresh(ctx, host)
			c.Finish(host, err == nil)
			return icon, "miss"
		}
		if done != nil {
			select {
			case <-done:
				return c.Load(host), "hit"
			case <-ctx.Done():
				return nil, "unavailable"
			}
		}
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

// Refresh fetches candidate artwork from favicon.la, cross-checks against the host's HTML icon links, and persists verified results.
func (c *Cache) Refresh(parent context.Context, host string) (*CachedIcon, error) {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	service, _ := url.Parse("https://favicon.la/" + url.PathEscape(host))
	data, err := c.fetch(ctx, service, SiteIconMax, false, host)
	if err != nil {
		return nil, err
	}
	candidate, err := ValidateImage(data)
	if err != nil {
		return nil, err
	}
	declared, err := c.websiteIcons(ctx, host)
	if err != nil {
		return nil, err
	}
	var official *Image
	for _, address := range declared {
		body, err := c.fetch(ctx, address, SiteIconMax, false, host)
		if err != nil {
			continue
		}
		verified, err := ValidateImage(body)
		if err != nil {
			continue
		}
		if official == nil {
			cp := verified
			official = &cp
		}
		if Same(candidate, verified) {
			return c.Save(host, candidate, "favicon.la-matched")
		}
	}
	if official != nil {
		return c.Save(host, *official, "website-declaration")
	}
	return nil, errors.New("favicon could not be verified against the website")
}

func faviconSite(host string) string {
	host = strings.ToLower(host)
	site, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return host
	}
	return site
}

func (c *Cache) fetch(ctx context.Context, address *url.URL, limit int64, page bool, host string) ([]byte, error) {
	if err := netguard.ValidatePublicURL(address); err != nil {
		return nil, err
	}
	baseClient := c.currentClient()
	client := *baseClient
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := netguard.FollowPublicRedirect(req, via); err != nil {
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
	if page {
		*address = *resp.Request.URL
	}
	if resp.ContentLength > limit {
		return nil, ErrImage
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, ErrImage
	}
	if page {
		kind := strings.TrimSpace(strings.ToLower(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
		if kind != "text/html" && kind != "application/xhtml+xml" {
			return nil, errors.New("website did not return HTML")
		}
	}
	return data, nil
}

func (c *Cache) websiteIcons(ctx context.Context, host string) ([]*url.URL, error) {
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
			if u, e := root.Parse(attrs["href"]); e == nil && netguard.ValidatePublicURL(u) == nil {
				base = u
			}
			continue
		}
		if t.Data != "link" || attrs["href"] == "" {
			continue
		}
		rels := strings.Fields(strings.ToLower(attrs["rel"]))
		regular, apple := slices.Contains(rels, "icon"), slices.Contains(rels, "apple-touch-icon") || slices.Contains(rels, "apple-touch-icon-precomposed")
		if !regular && !apple {
			continue
		}
		u, e := base.Parse(attrs["href"])
		if e != nil || netguard.ValidatePublicURL(u) != nil || seen[u.String()] {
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

// Save atomically persists a validated icon for host, prunes excess files, and invokes Saved after unlocking writeMu.
func (c *Cache) Save(host string, image Image, verification string) (*CachedIcon, error) {
	icon := &CachedIcon{
		Version:      1,
		Host:         host,
		Kind:         image.Kind,
		Data:         image.Data,
		Digest:       Digest(image.Data),
		VerifiedAt:   c.currentNow().UTC(),
		Verification: verification,
	}
	data, err := json.Marshal(icon)
	if err != nil {
		return nil, err
	}
	err = func() error {
		c.writeMu.Lock()
		defer c.writeMu.Unlock()
		if err := os.MkdirAll(c.dir, 0700); err != nil {
			return err
		}
		file, err := os.CreateTemp(c.dir, ".icon-*")
		if err != nil {
			return err
		}
		temp := file.Name()
		defer os.Remove(temp)
		if _, err := file.Write(data); err != nil {
			file.Close()
			return err
		}
		if err := file.Sync(); err != nil {
			file.Close()
			return err
		}
		if err := file.Close(); err != nil {
			return err
		}
		if err := os.Rename(temp, c.Path(host)); err != nil {
			return err
		}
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
			if remaining <= CacheLimit {
				break
			}
			if filepath.Join(c.dir, old.name) != c.Path(host) {
				if os.Remove(filepath.Join(c.dir, old.name)) == nil {
					remaining--
				}
			}
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	saved := c.saved
	c.mu.Unlock()
	if saved != nil {
		saved(host)
	}
	return icon, nil
}
