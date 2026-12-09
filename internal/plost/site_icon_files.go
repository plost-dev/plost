package plost

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

// Every site's current icon, uploaded or fetched, is also kept as an image file named after the site's domain in
// site-icons/ of the data directory. The database row (uploads) and favicon-cache (fetched) stay the source the pages
// are served from and what a backup holds; these files follow them and go away with the site.

var siteIconExtensions = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/x-icon": ".ico", "image/svg+xml": ".svg"}

// siteIconFileBase is the file path without its extension, or "" for a domain that cannot name a file.
func (a *App) siteIconFileBase(domain string) string {
	if a.cfg.DataDir == "" || domain == "" || len(domain) > 200 || strings.HasPrefix(domain, ".") || strings.ContainsAny(domain, "/\\\x00") || filepath.Base(domain) != domain {
		return ""
	}
	return filepath.Join(a.cfg.DataDir, "site-icons", domain)
}

func (a *App) removeSiteIconFile(domain string) {
	base := a.siteIconFileBase(domain)
	if base == "" {
		return
	}
	for _, extension := range siteIconExtensions {
		_ = os.Remove(base + extension)
	}
}

func (a *App) writeSiteIconFile(domain, kind string, data []byte) {
	base, extension := a.siteIconFileBase(domain), siteIconExtensions[kind]
	if base == "" || extension == "" || len(data) == 0 {
		return
	}
	dir := filepath.Dir(base)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	file, err := os.CreateTemp(dir, ".icon-*")
	if err != nil {
		return
	}
	temp := file.Name()
	defer os.Remove(temp)
	_, err = file.Write(data)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		return
	}
	// The icon may have changed type, and a domain keeps one file.
	a.removeSiteIconFile(domain)
	_ = os.Rename(temp, base+extension)
}

// syncSiteIconFile makes the site's file match the icon it shows now: its upload, else the fetched one, else none.
func (a *App) syncSiteIconFile(ctx context.Context, siteID int64, domain string) {
	var kind string
	var data []byte
	if a.db.QueryRowContext(ctx, "SELECT type,data FROM site_icons WHERE site_id=?", siteID).Scan(&kind, &data) == nil {
		a.writeSiteIconFile(domain, kind, data)
		return
	}
	if host, ok := publicFaviconHost(domain); ok && a.favicons != nil {
		if icon := a.favicons.load(host); icon != nil {
			a.writeSiteIconFile(domain, icon.Kind, icon.Data)
			return
		}
	}
	a.removeSiteIconFile(domain)
}

// faviconSaved runs after the cache stores a fetched icon, which may belong to a site here.
func (a *App) faviconSaved(host string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.db == nil {
		return
	}
	for _, domain := range []string{host, "www." + host} {
		if s, err := readSite(a.jobCtx, a.db, domain); err == nil {
			a.syncSiteIconFile(a.jobCtx, s.ID, s.Domain)
		}
	}
}

// forgetSiteIcon removes what a deleted or renamed site's old domain left on disk.
func (a *App) forgetSiteIcon(domain string) {
	a.removeSiteIconFile(domain)
	host, ok := publicFaviconHost(domain)
	if !ok || a.favicons == nil {
		return
	}
	// A site added under the other spelling shares the fetched icon.
	other := "www." + host
	if domain == other {
		other = host
	}
	if _, err := readSite(a.jobCtx, a.db, other); err == nil {
		return
	}
	a.favicons.removeHost(host)
}
