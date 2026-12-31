package plost

import (
	"cmp"
	"context"
	"errors"
	"log"
	"maps"
	"math"
	"runtime/debug"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// A disposable projection of committed pageviews. OpenDB stays authoritative.
// Keep only the columns needed by the calendar summaries, filters and ranking panels.
type monthEvent struct {
	id, at                  int64
	visitor, session, place uint32
	source, page, client    uint32
}

func compareMonthTime(a, b monthEvent) int { return cmp.Compare(a.at, b.at) }

type monthPlace struct{ country, region string }
type monthView struct {
	epoch           uint64
	from, watermark int64
	sites           map[int64][][]monthEvent
	places          []monthPlace
	visitors        int
	extended        bool
	sources         []string
	pages           []monthPage
	clients         []monthClient
}
type monthIndex struct {
	start                  sync.Once
	mu                     sync.Mutex
	view                   atomic.Pointer[monthView]
	visitorIDs, sessionIDs monthIDs
	placeIDs               map[monthPlace]uint32
	places                 []monthPlace
	bytes                  int64
	compactOnly            bool
	sources                monthDictionary[string]
	pages                  monthDictionary[monthPage]
	clients                monthDictionary[monthClient]
	retryAfter             time.Time
}

// Leave headroom on small personal installations that use a low -memory limit.
func monthIndexBudget() int64 {
	limit := debug.SetMemoryLimit(-1)
	if limit <= 0 || limit == math.MaxInt64 {
		return 32 << 20
	}
	if limit < 256<<20 {
		return max(8<<20, limit/4)
	}
	return min(128<<20, limit/4)
}

var errMonthIndexSize = errors.New("calendar index size limit")

func (m *monthIndex) invalidate() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.clear()
	m.retryAfter = time.Time{}
}

func (m *monthIndex) clear() {
	m.view.Store(nil)
	m.visitorIDs = monthIDs{}
	m.sessionIDs = monthIDs{}
	m.placeIDs = nil
	m.places = nil
	m.sources = monthDictionary[string]{}
	m.pages = monthDictionary[monthPage]{}
	m.clients = monthDictionary[monthClient]{}
	m.bytes = 0
}
func (m *monthIndex) placeID(p monthPlace) uint32 {
	if id, ok := m.placeIDs[p]; ok {
		return id
	}
	id := uint32(len(m.places))
	m.placeIDs[p] = id
	m.places = append(m.places, p)
	m.bytes += int64(160 + len(p.country) + len(p.region))
	return id
}

// Caller holds the index writer lock and the app's database read lock.
// Only publish after a complete successful read. Older views keep immutable
// blocks and may still be used by an earlier watermarked request.
func (a *App) extendMonthIndex(ctx context.Context, old *monthView, from, high int64) (*monthView, error) {
	m := &a.monthIndex
	v := &monthView{from: from, watermark: high, epoch: a.epoch, sites: make(map[int64][][]monthEvent)}
	v.extended = !m.compactOnly
	query := "SELECT id,site_id,timestamp,session_visitor_id,user_id,session_id,country_code,region"
	if v.extended {
		query += ",referrer_source,pathname,title,hostname,browser,os,device,language,screen"
	}
	query += " FROM events_v2 WHERE id<=? AND name='pageview'"
	args := []any{high}
	if old == nil {
		m.clear()
		m.placeIDs = make(map[monthPlace]uint32)
		query += " AND timestamp>=?"
		args = append(args, from)
	} else {
		query += " AND id>?"
		args = append(args, old.watermark)
		v.sites = maps.Clone(old.sites)
	}
	rows, err := a.rdb.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	budget := monthIndexBudget()
	var pendingRowBytes int64
	added := make(map[int64][][]monthEvent)
	var id, site, at int64
	var hash, user, session, country, region string
	var source string
	var page monthPage
	var client monthClient
	fields := []any{&id, &site, &at, &hash, &user, &session, &country, &region}
	if v.extended {
		fields = append(fields, &source, &page.path, &page.title, &page.host, &client.browser, &client.os, &client.device, &client.language, &client.screen)
	}
	for rows.Next() {
		if err = rows.Scan(fields...); err != nil {
			return nil, err
		}
		if at < from {
			continue
		}
		if hash == "" {
			hash = user
		}
		item := monthEvent{id: id, at: at, visitor: m.visitorIDs.intern(hash, &m.bytes), session: m.sessionIDs.intern(session, &m.bytes), place: m.placeID(monthPlace{country, region})}
		if v.extended {
			item.source = m.sources.intern(source, 96+len(source), &m.bytes)
			item.page = m.pages.intern(page, 208+len(page.path)+len(page.title)+len(page.host), &m.bytes)
			item.client = m.clients.intern(client, 288+len(client.browser)+len(client.os)+len(client.device)+len(client.language)+len(client.screen), &m.bytes)
		}
		blocks := added[site]
		if len(blocks) == 0 || len(blocks[len(blocks)-1]) >= 8192 {
			blocks = append(blocks, nil)
		}
		last := len(blocks) - 1
		blocks[last] = append(blocks[last], item)
		added[site] = blocks
		// Publish row accounting with the blocks. A cancelled tail scan can retry
		// the same events; dictionary entries already interned still count.
		pendingRowBytes += 50
		if m.bytes+pendingRowBytes > budget {
			return nil, errMonthIndexSize
		}
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for site, blocks := range added {
		prior := v.sites[site]
		// Coalesce short catch-ups without changing any published block.
		if n := len(prior); n > 0 && len(prior[n-1])+len(blocks[0]) <= 8192 {
			blocks[0] = slices.Concat(prior[n-1], blocks[0])
			prior = prior[:n-1]
		}
		// Each block is time-ordered, including late arrivals in subsequent blocks.
		for _, block := range blocks {
			if !slices.IsSortedFunc(block, compareMonthTime) {
				slices.SortFunc(block, compareMonthTime)
			}
		}
		v.sites[site] = append(slices.Clip(prior), blocks...)
	}
	m.bytes += pendingRowBytes
	v.sources = m.sources.labels
	v.pages = m.pages.labels
	v.clients = m.clients.labels
	v.places = m.places
	v.visitors = m.visitorIDs.count()
	m.view.Store(v)
	return v, nil
}

func (a *App) maintainMonthIndex(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		a.mu.RLock()
		func() {
			defer a.mu.RUnlock()
			m := &a.monthIndex
			m.mu.Lock()
			defer m.mu.Unlock()
			if time.Now().Before(m.retryAfter) {
				return
			}
			r, err := a.frozenRange(ctx, Range{})
			if err != nil {
				return
			}
			from := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -200).Unix()
			old := m.view.Load()
			if old != nil && (old.epoch != a.epoch || old.from < from-86400*6) {
				old = nil
			}
			if old != nil && old.watermark == *r.maxEventID {
				return
			}
			if old != nil {
				from = old.from
			}
			started := time.Now()
			built, err := a.extendMonthIndex(ctx, old, from, *r.maxEventID)
			if err == nil && old == nil {
				log.Printf("calendar index ready engine=%s extended=%t accounted_MiB=%d duration=%s", a.cfg.DatabaseEngine, built.extended, m.bytes>>20, time.Since(started).Round(time.Millisecond))
			}
			if err != nil {
				m.clear()
				m.retryAfter = time.Now().Add(time.Minute)
				if errors.Is(err, errMonthIndexSize) {
					m.onSizeLimit()
				}
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// If labels exhaust the index budget, rebuild with just the summary and
// geographic fields. Both paths continue to use native SQL while rebuilding.
func (m *monthIndex) onSizeLimit() {
	if !m.compactOnly {
		log.Printf("calendar index exceeded %d MiB, rebuilding geographic projection", monthIndexBudget()>>20)
		m.compactOnly = true
		m.retryAfter = time.Time{}
		return
	}
	m.retryAfter = time.Now().Add(24 * time.Hour)
}
func (a *App) monthViewAt(ctx context.Context, r Range) *monthView {
	m := &a.monthIndex
	v := m.view.Load()
	if v == nil || r.maxEventID == nil || v.epoch != a.epoch || r.From.Unix() < v.from {
		return nil
	}
	if v.watermark >= *r.maxEventID {
		return v
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v = m.view.Load()
	if v == nil || v.epoch != a.epoch || r.From.Unix() < v.from {
		return nil
	}
	if v.watermark >= *r.maxEventID {
		return v
	}
	// Leave large catch-ups to the background reader.
	if *r.maxEventID-v.watermark > 16384 {
		return nil
	}
	updated, err := a.extendMonthIndex(ctx, v, v.from, *r.maxEventID)
	if err != nil {
		if errors.Is(err, errMonthIndexSize) {
			m.clear()
			m.onSizeLimit()
		}
		return nil
	}
	return updated
}

func (v *monthView) each(ctx context.Context, site int64, r Range, filters []monthCondition, visit func(monthEvent)) error {
	from, to := r.From.Unix(), r.To.Unix()
	if r.eventCutoff != 0 {
		to = min(to, r.eventCutoff)
	}
	for _, block := range v.sites[site] {
		if err := ctx.Err(); err != nil {
			return err
		}
		if block[len(block)-1].at < from || block[0].at >= to {
			continue
		}
		start := sort.Search(len(block), func(i int) bool { return block[i].at >= from })
		for _, e := range block[start:] {
			if e.at >= to {
				break
			}
			if e.id <= *r.maxEventID && v.matches(e, filters) {
				visit(e)
			}
		}
	}
	return ctx.Err()
}
