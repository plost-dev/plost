package plost

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	collectRateLimit  = 1200
	collectRatePeriod = time.Minute
	collectLimiterCap = 65536
	siteCacheTTL      = 30 * time.Second
	unknownDomainTTL  = 5 * time.Second
	unknownDomainCap  = 1024
	sessionWindowSec  = 1800
	sessionCacheMax   = 16384
)

type ingestMetrics struct {
	botBlocked         atomic.Int64
	excluded           atomic.Int64
	rateLimited        atomic.Int64
	dropped            atomic.Int64
	pageviewSend       atomic.Int64
	pageviewImage      atomic.Int64
	pageviewBeacon     atomic.Int64
	pageviewOther      atomic.Int64
	pageviewDuplicates atomic.Int64
	pageviewFailed     atomic.Int64
	pageviewWaitEnded  atomic.Int64
}

// Worker outcomes are independent of HTTP cancellation. A sender can stop
// waiting before its transaction commits. Transport labels are client supplied.
func (m *ingestMetrics) pageviewResult(e *Event, err error) {
	if e.Name != "pageview" {
		return
	}
	if err != nil {
		m.pageviewFailed.Add(1)
		return
	}
	switch e.Via {
	case "send":
		m.pageviewSend.Add(1)
	case "img":
		m.pageviewImage.Add(1)
	case "beacon":
		m.pageviewBeacon.Add(1)
	default:
		m.pageviewOther.Add(1)
	}
}

// collectLimiter isolates high-volume ingestion rate limits from admin auth/settings limits so visitor traffic floods
// cannot evict or stall administrator logins.
type collectLimiter struct {
	mu      sync.Mutex
	entries map[string]limitEntry
}

func newCollectLimiter() *collectLimiter {
	return &collectLimiter{entries: make(map[string]limitEntry)}
}

func (l *collectLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	k := digest(key)
	if len(l.entries) >= collectLimiterCap {
		for item, v := range l.entries {
			if !now.Before(v.reset) {
				delete(l.entries, item)
			}
		}
		// Under an active volumetric flood, fail open once capacity remains saturated rather than blocking normal traffic.
		if len(l.entries) >= collectLimiterCap {
			return true
		}
	}
	v := l.entries[k]
	if !now.Before(v.reset) {
		v = limitEntry{reset: now.Add(collectRatePeriod)}
	}
	v.count++
	l.entries[k] = v
	return v.count <= collectRateLimit
}

type siteTrafficRules struct {
	ExcludeIPs       []string `json:"excludeIPs"`
	ExcludePaths     []string `json:"excludePaths"`
	ExcludeReferrers []string `json:"excludeReferrers"`
	AllowedHosts     []string `json:"allowedHosts"`
}

type parsedTrafficRules struct {
	excludeNets      []netip.Prefix
	excludePaths     []string
	excludeReferrers map[string]bool
	exactAliases     map[string]bool
	wildcardSuffixes []string
}

func parseTrafficRules(rules siteTrafficRules) parsedTrafficRules {
	var parsed parsedTrafficRules
	for _, raw := range rules.ExcludeIPs {
		if p, err := netip.ParsePrefix(raw); err == nil {
			if p.Addr().Is4In6() {
				p = netip.PrefixFrom(p.Addr().Unmap(), max(0, p.Bits()-96))
			}
			parsed.excludeNets = append(parsed.excludeNets, p.Masked())
		} else if addr, err := netip.ParseAddr(raw); err == nil {
			addr = addr.Unmap()
			parsed.excludeNets = append(parsed.excludeNets, netip.PrefixFrom(addr, addr.BitLen()))
		}
	}
	for _, raw := range rules.ExcludePaths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		if p != "/" {
			p = strings.TrimRight(p, "/")
		}
		parsed.excludePaths = append(parsed.excludePaths, p)
	}
	if len(rules.ExcludeReferrers) > 0 {
		parsed.excludeReferrers = make(map[string]bool, len(rules.ExcludeReferrers))
		for _, raw := range rules.ExcludeReferrers {
			if h := canonicalHost(raw); h != "" {
				parsed.excludeReferrers[h] = true
			}
		}
	}
	for _, raw := range rules.AllowedHosts {
		h := strings.TrimSpace(strings.ToLower(raw))
		if h == "" {
			continue
		}
		if strings.HasPrefix(h, "*.") {
			suffix := strings.TrimPrefix(h, "*")
			if len(suffix) > 2 {
				parsed.wildcardSuffixes = append(parsed.wildcardSuffixes, suffix)
			}
			continue
		}
		if canon := canonicalHost(h); canon != "" {
			if parsed.exactAliases == nil {
				parsed.exactAliases = map[string]bool{}
			}
			parsed.exactAliases[canon] = true
		}
	}
	return parsed
}

type cachedSite struct {
	site  Site
	loc   *time.Location
	rules parsedTrafficRules
}

func (c cachedSite) matchesHost(host string) bool {
	if host == "" {
		return false
	}
	if host == c.site.Domain || c.rules.exactAliases[host] {
		return true
	}
	for _, suffix := range c.rules.wildcardSuffixes {
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	return false
}

func (c cachedSite) matchesExcludedIP(addr netip.Addr) bool {
	if !addr.IsValid() || len(c.rules.excludeNets) == 0 {
		return false
	}
	addr = addr.Unmap()
	for _, netw := range c.rules.excludeNets {
		if netw.Contains(addr) {
			return true
		}
	}
	return false
}

func (c cachedSite) matchesExcludedPath(pathname string) bool {
	for _, prefix := range c.rules.excludePaths {
		if prefix == "/" {
			if pathname == "/" {
				return true
			}
			continue
		}
		if pathname == prefix || strings.HasPrefix(pathname, prefix+"/") {
			return true
		}
	}
	return false
}

func (c cachedSite) matchesExcludedReferrer(hosts ...string) bool {
	if len(c.rules.excludeReferrers) == 0 {
		return false
	}
	for _, h := range hosts {
		h = canonicalHost(h)
		if h == "" {
			continue
		}
		if c.rules.excludeReferrers[h] {
			return true
		}
		for blocked := range c.rules.excludeReferrers {
			if strings.HasSuffix(h, "."+blocked) {
				return true
			}
		}
	}
	return false
}

type siteSnapshot struct {
	epoch     uint64
	version   uint64
	loadedAt  time.Time
	byDomain  map[string]cachedSite
	byAlias   map[string]cachedSite
	wildcards []cachedSite
}

type siteCache struct {
	version atomic.Uint64
	mu      sync.RWMutex
	snap    *siteSnapshot
	unknown map[string]time.Time
}

func newSiteCache() *siteCache {
	return &siteCache{unknown: map[string]time.Time{}}
}

func (c *siteCache) invalidate() {
	c.version.Add(1)
	c.mu.Lock()
	c.snap = nil
	clear(c.unknown)
	c.mu.Unlock()
}

func (s *siteSnapshot) match(domain string) (cachedSite, bool) {
	if cs, ok := s.byDomain[domain]; ok {
		return cs, true
	}
	if cs, ok := s.byAlias[domain]; ok {
		return cs, true
	}
	for _, cs := range s.wildcards {
		if cs.matchesHost(domain) {
			return cs, true
		}
	}
	return cachedSite{}, false
}

func (a *App) loadSiteSnapshot(ctx context.Context, epoch, ver uint64) (*siteSnapshot, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.epoch != epoch {
		return nil, errEpochChanged
	}
	q := a.rdb
	if q == nil {
		q = a.db
	}
	rows, err := q.QueryContext(ctx, "SELECT id,domain,name,timezone,public,created_at FROM sites ORDER BY id")
	if err != nil {
		return nil, err
	}
	var sites []Site
	for rows.Next() {
		var s Site
		if err := rows.Scan(&s.ID, &s.Domain, &s.Name, &s.Timezone, &s.Public, &s.CreatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		sites = append(sites, s)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	rulesBySite := map[int64]siteTrafficRules{}
	ruleRows, err := q.QueryContext(ctx, "SELECT key,value FROM settings WHERE key LIKE 'site_filters:%'")
	if err == nil {
		for ruleRows.Next() {
			var key, value string
			if ruleRows.Scan(&key, &value) == nil {
				if id, ok := parseSiteFilterKey(key); ok {
					var raw siteTrafficRules
					if json.Unmarshal([]byte(value), &raw) == nil {
						rulesBySite[id] = raw
					}
				}
			}
		}
		_ = ruleRows.Err()
		ruleRows.Close()
	}

	snap := &siteSnapshot{
		epoch:    epoch,
		version:  ver,
		loadedAt: time.Now(),
		byDomain: make(map[string]cachedSite, len(sites)),
		byAlias:  map[string]cachedSite{},
	}
	for _, s := range sites {
		loc, err := uiLocation(s.Timezone)
		if err != nil || loc == nil {
			loc = time.UTC
		}
		parsed := parseTrafficRules(rulesBySite[s.ID])
		cs := cachedSite{site: s, loc: loc, rules: parsed}
		snap.byDomain[s.Domain] = cs
		for alias := range parsed.exactAliases {
			if _, exists := snap.byAlias[alias]; !exists {
				snap.byAlias[alias] = cs
			}
		}
		if len(parsed.wildcardSuffixes) > 0 {
			snap.wildcards = append(snap.wildcards, cs)
		}
	}
	return snap, nil
}

var errEpochChanged = errors.New("epoch changed")

func (a *App) lookupSite(ctx context.Context, domain, host string, epoch uint64) (cachedSite, bool, error) {
	now := time.Now()
	c := a.sites
	c.mu.RLock()
	snap := c.snap
	if snap != nil && snap.epoch == epoch && now.Sub(snap.loadedAt) < siteCacheTTL {
		if cs, ok := snap.match(domain); ok {
			c.mu.RUnlock()
			return cs, true, nil
		}
		if host != "" && host != domain {
			if cs, ok := snap.match(host); ok {
				c.mu.RUnlock()
				return cs, true, nil
			}
		}
		if until, ok := c.unknown[domain]; ok && now.Before(until) {
			c.mu.RUnlock()
			return cachedSite{}, false, nil
		}
		c.mu.RUnlock()
		// Fallback once for sites inserted outside HTTP handlers (such as SQL fixtures in tests).
		return a.lookupSiteFallback(ctx, domain, host, epoch)
	}
	c.mu.RUnlock()

	ver := c.version.Load()
	loaded, err := a.loadSiteSnapshot(ctx, epoch, ver)
	if err != nil {
		if errors.Is(err, errEpochChanged) {
			return cachedSite{}, false, nil
		}
		return cachedSite{}, false, err
	}
	c.mu.Lock()
	if c.version.Load() == ver {
		c.snap = loaded
	}
	c.mu.Unlock()
	if cs, ok := loaded.match(domain); ok {
		return cs, true, nil
	}
	if host != "" && host != domain {
		if cs, ok := loaded.match(host); ok {
			return cs, true, nil
		}
	}
	return cachedSite{}, false, nil
}

func (a *App) lookupSiteFallback(ctx context.Context, domain, host string, epoch uint64) (cachedSite, bool, error) {
	a.mu.RLock()
	if a.epoch != epoch {
		a.mu.RUnlock()
		return cachedSite{}, false, nil
	}
	q := a.rdb
	if q == nil {
		q = a.db
	}
	_, err := readSite(ctx, q, domain)
	if errors.Is(err, sql.ErrNoRows) && host != "" && host != domain {
		_, err = readSite(ctx, q, host)
	}
	a.mu.RUnlock()
	if err == nil {
		a.invalidateSiteCache()
		return a.lookupSite(ctx, domain, host, epoch)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return cachedSite{}, false, err
	}
	c := a.sites
	c.mu.Lock()
	if len(c.unknown) >= unknownDomainCap {
		now := time.Now()
		for k, until := range c.unknown {
			if !now.Before(until) {
				delete(c.unknown, k)
			}
		}
		if len(c.unknown) >= unknownDomainCap {
			clear(c.unknown)
		}
	}
	c.unknown[domain] = time.Now().Add(unknownDomainTTL)
	c.mu.Unlock()
	return cachedSite{}, false, nil
}

func (a *App) invalidateSiteCache() {
	if a.sites != nil {
		a.sites.invalidate()
	}
}

type sessionKey struct {
	siteID  int64
	byHash  bool
	visitor string
}

type sessionEntry struct {
	id     string
	lastAt int64
}

// sessionCache keeps active 30-minute visit ids in memory so persistBatch skips repetitive session lookups when a
// visitor opens several pages in a short burst. Delayed/out-of-order events still fall back to SQL.
type sessionCache struct {
	mu      sync.Mutex
	epoch   uint64
	entries map[sessionKey]sessionEntry
}

func newSessionCache() *sessionCache {
	return &sessionCache{entries: make(map[sessionKey]sessionEntry)}
}

func (s *sessionCache) clear() {
	s.mu.Lock()
	clear(s.entries)
	s.mu.Unlock()
}

func (s *sessionCache) get(epoch uint64, key sessionKey, eventAt int64) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		clear(s.entries)
		s.epoch = epoch
		return "", false
	}
	e, ok := s.entries[key]
	if !ok || e.lastAt > eventAt || e.lastAt < eventAt-sessionWindowSec {
		return "", false
	}
	return e.id, true
}

func (s *sessionCache) putBatch(epoch uint64, items map[sessionKey]sessionEntry) {
	if len(items) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.epoch != epoch {
		clear(s.entries)
		s.epoch = epoch
	}
	if len(s.entries)+len(items) >= sessionCacheMax {
		cutoff := time.Now().Unix() - sessionWindowSec
		for k, v := range s.entries {
			if v.lastAt < cutoff {
				delete(s.entries, k)
			}
		}
		if len(s.entries)+len(items) >= sessionCacheMax {
			clear(s.entries)
		}
	}
	for k, v := range items {
		if prev, ok := s.entries[k]; !ok || v.lastAt >= prev.lastAt {
			s.entries[k] = v
		}
	}
}
