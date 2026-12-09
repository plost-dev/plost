package plost

import (
	"context"
	"net/http"
	"time"

	"github.com/plost-dev/plost/internal/favicon"
)

type cachedFavicon = favicon.CachedIcon

type faviconCache struct {
	dir    string
	client *http.Client
	start  func(func(context.Context)) bool
	saved  func(host string)
	core   *favicon.Cache
}

func newFaviconCache(dir string, client *http.Client, start func(func(context.Context)) bool) *faviconCache {
	core := favicon.NewCache(dir, client, start)
	return &faviconCache{dir: core.Dir(), client: client, start: start, core: core}
}

func (c *faviconCache) syncCore() *favicon.Cache {
	c.core.SetClient(c.client)
	c.core.SetStart(c.start)
	c.core.SetSaved(c.saved)
	return c.core
}

func (c *faviconCache) path(host string) string { return c.core.Path(host) }

func (c *faviconCache) load(host string) *cachedFavicon { return c.core.Load(host) }

func (c *faviconCache) reserve(host string) (chan struct{}, bool) { return c.core.Reserve(host) }

func (c *faviconCache) finish(host string, success bool) { c.core.Finish(host, success) }

func (c *faviconCache) removeHost(host string) { c.core.RemoveHost(host) }

func (c *faviconCache) get(ctx context.Context, host string) (*cachedFavicon, string) {
	return c.syncCore().Get(ctx, host)
}

func (c *faviconCache) refresh(ctx context.Context, host string) (*cachedFavicon, error) {
	return c.syncCore().Refresh(ctx, host)
}

func (c *faviconCache) save(host string, image faviconImage, verification string) (*cachedFavicon, error) {
	return c.syncCore().Save(host, image, verification)
}

func (a *App) refreshSiteIcon(w http.ResponseWriter, r *http.Request) error {
	if !a.limits.allow("site-icon-refresh", a.clientIP(r), 12, 5*time.Minute) {
		return failure(429, "操作过于频繁，请稍后再试")
	}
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
	c.core.ClearRetry(host)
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
