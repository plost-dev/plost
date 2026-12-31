package plost

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Summary is everything needed for the six headline figures, comparison and trend chart.
// AsOf freezes the reporting window for the panels loaded after the summary.
type Summary struct {
	Snapshot       string    `json:"snapshot,omitempty"`
	Plugins        []string  `json:"plugins"`
	Site           Site      `json:"site"`
	Range          Range     `json:"range"`
	Overview       Overview  `json:"overview"`
	Previous       Overview  `json:"previous"`
	Series         []Point   `json:"series"`
	PreviousSeries []Point   `json:"previousSeries,omitempty"`
	Readonly       bool      `json:"readonly"`
	AsOf           int64     `json:"asOf"`
	ComputedAt     time.Time `json:"computedAt"`
}

func (a *App) computeSummary(ctx context.Context, site Site, rng Range, q url.Values, now time.Time) (Summary, error) {
	if isMinuteReport(q) {
		if prior := a.defaultReportParts(site, now.Unix()); prior != nil {
			// The summary and the rankings have independent size bounds. If the summary
			// was evicted first, rebuild it against its original event watermark.
			rng = prior.rangeAt
		} else {
			var err error
			rng, err = a.frozenRange(ctx, rng)
			if err != nil {
				return Summary{}, err
			}
			rng.To = now.In(rng.From.Location())
		}
	}
	multiDay := rng.Period != "all" && rng.To.Sub(rng.From) > 26*time.Hour && q.Get("interval") != "hour" && q.Get("interval") != "minute"
	if a.isOpenDB() || multiDay || a.isSQLite() && rng.Period == "all" {
		var err error
		rng, err = a.frozenRange(ctx, rng)
		if err != nil {
			return Summary{}, err
		}
	}
	s := Summary{Range: rng, AsOf: now.Unix()}
	rng = rng.asOf(now)
	wantCompare := q.Get("compare") == "1" && rng.Period != "all"
	if !a.isPostgres() && rng.Period == "all" {
		var err error
		s.Overview, s.Series, err = a.reportCalendar(ctx, site.ID, rng, q)
		if err == nil {
			s.Overview.Online, err = a.onlineNow(ctx, site.ID, q)
		}
		s.ComputedAt = time.Now().UTC()
		return s, err
	}
	if multiDay {
		bounds, _, err := seriesBounds(rng.From, rng.To, q.Get("interval"))
		if err != nil {
			return Summary{}, err
		}
		prev := previousReportRange(rng).asOf(now)
		var prevBounds []time.Time
		if wantCompare {
			if pb, _, pbErr := seriesBounds(prev.From, prev.To, q.Get("interval")); pbErr == nil {
				prevBounds = pb
			}
		}
		var view *monthView
		var filters []monthCondition
		if len(bounds) <= 201 {
			view = a.monthViewAt(ctx, prev)
			if view != nil {
				var ok bool
				filters, ok = view.conditions(q)
				if !ok {
					view = nil
				}
			}
		}
		if view != nil || a.isOpenDB() {
			summarize := func(ctx context.Context, r Range, bounds []time.Time) (Overview, []Point, error) {
				if view != nil {
					return view.summary(ctx, site.ID, r, bounds, filters)
				}
				return a.boundedCalendar(ctx, site.ID, r, q, bounds)
			}
			err = parallel(ctx, func(ctx context.Context) error {
				var e error
				s.Overview, s.Series, e = summarize(ctx, rng, bounds)
				return e
			}, func(ctx context.Context) error {
				var e error
				s.Previous, s.PreviousSeries, e = summarize(ctx, prev, prevBounds)
				return e
			})
			if err == nil {
				s.Overview.Online, err = a.onlineNow(ctx, site.ID, q)
				s.Previous.Online = s.Overview.Online
				s.ComputedAt = time.Now().UTC()
				return s, err
			}
			if !errors.Is(err, errSummaryBudget) {
				return Summary{}, err
			}
			// Fall back to SQL queries for larger cardinalities.
		}
	}
	tasks := []func(context.Context) error{
		func(ctx context.Context) (err error) { s.Overview, err = a.overview(ctx, site.ID, rng, q); return },
		func(ctx context.Context) (err error) { s.Series, err = a.series(ctx, site.ID, rng, q); return },
	}
	if rng.Period != "all" {
		prev := previousReportRange(rng).asOf(now)
		tasks = append(tasks, func(ctx context.Context) (err error) {
			s.Previous, err = a.rangeOverview(ctx, site.ID, prev, q)
			return
		})
		if wantCompare {
			tasks = append(tasks, func(ctx context.Context) (err error) {
				s.PreviousSeries, err = a.series(ctx, site.ID, prev, q)
				return
			})
		}
	}
	err := parallel(ctx, tasks...)
	if rng.Period != "all" {
		s.Previous.Online = s.Overview.Online
	}
	s.ComputedAt = time.Now().UTC()
	return s, err
}

const summaryFresh = 10 * time.Second

const minuteReportSiteLimit = 8

func isMinuteReport(q url.Values) bool {
	return len(q) == 2 && q.Get("period") == "24h" && q.Get("interval") == "hour"
}

// The core cache is bounded separately from the complete long-range reports. Viewer permissions
// and site metadata are resolved when serving an entry, never preserved in the cached value.
type summaryCache struct {
	snapshots historySnapshots
	mu        sync.Mutex
	entries   map[string]summaryEntry
	flights   map[string]*summaryFlight
	viewed    []int64 // Recently opened sites, newest first; background work never changes this order.
}

type summaryEntry struct {
	value    Summary
	lastUsed time.Time
}

type summaryFlight struct {
	done  chan struct{}
	value Summary
	err   error
}

func summaryQuery(input url.Values) url.Values {
	q := make(url.Values)
	for _, key := range []string{"period", "interval"} {
		if v := input.Get(key); v != "" {
			q.Set(key, v)
		}
	}
	if q.Get("period") == "custom" {
		q.Set("from", input.Get("from"))
		q.Set("to", input.Get("to"))
	}
	for key := range filterColumns {
		if input.Has(key) {
			q.Set(key, short(input.Get(key), 2048))
		}
	}
	if input.Has("channel") {
		q.Set("channel", short(input.Get("channel"), 64))
	}
	if input.Get("compare") == "1" {
		q.Set("compare", "1")
	}
	if q.Get("period") == "24h" && q.Get("interval") == "" {
		q.Set("interval", "hour")
	}
	return q
}

func summaryKey(epoch uint64, site Site, q url.Values, rng Range) string {
	key := reportKey(epoch, site, q)
	// Crossing local midnight, month or year must never reuse the previous calendar period.
	if rng.Period != "24h" && rng.Period != "realtime" {
		key += "|" + strconvID(rng.From.Unix())
	}
	return key
}

func summaryAgeLimit(rng Range) time.Duration {
	if ttl := reportTTL(rng); ttl > 0 {
		return ttl
	}
	return summaryFresh
}

// startSummaryLocked transfers an additional read lock to the job while the caller still owns
// its own. Never wait to acquire a second read lock: a queued restore must be able to proceed.
func (a *App) startSummaryLocked(key string, site Site, rng Range, q url.Values, now time.Time) *summaryFlight {
	c := &a.summaries
	if f := c.flights[key]; f != nil {
		return f
	}
	if len(c.flights) >= reportCacheSize || !a.mu.TryRLock() {
		return nil
	}
	generation := c.snapshots.generation
	f := &summaryFlight{done: make(chan struct{})}
	if !a.startJob(func(ctx context.Context) {
		defer a.mu.RUnlock()
		ctx, cancel := context.WithTimeout(ctx, reportComputeMax)
		defer cancel()
		f.value, f.err = a.computeSummary(ctx, site, rng, q, now)
		c.mu.Lock()
		defer c.mu.Unlock()
		if f.err == nil && a.isOpenDB() && rng.Period == "all" {
			if generation != c.snapshots.generation || f.value.Range.maxEventID == nil {
				f.err = snapshotExpired()
			} else {
				c.snapshots.remember(key, &f.value)
			}
		}
		if f.err == nil {
			if c.entries == nil {
				c.entries = make(map[string]summaryEntry)
			}
			e := c.entries[key]
			e.value = f.value
			e.lastUsed = time.Now()
			if isMinuteReport(q) {
				a.prepareDefaultReportParts(site, f.value)
			}
			c.entries[key] = e
			if len(c.entries) > reportCacheSize {
				oldest := key
				for k, candidate := range c.entries {
					if candidate.lastUsed.Before(c.entries[oldest].lastUsed) {
						oldest = k
					}
				}
				delete(c.entries, oldest)
			}
		}
		delete(c.flights, key)
		close(f.done)
	}) {
		a.mu.RUnlock()
		return nil
	}
	if c.flights == nil {
		c.flights = make(map[string]*summaryFlight)
	}
	c.flights[key] = f
	return f
}

// Caller holds a.mu for reading. A hot result may cover the previous poll while the next one
// is computed, but an inactive or failed calculation cannot leave an indefinitely stale view.
func (a *App) lookupSummary(site Site, input url.Values) (Summary, *summaryFlight, bool, error) {
	c := &a.summaries
	c.mu.Lock()
	for i, id := range c.viewed {
		if site.ID == id {
			c.viewed = append(c.viewed[:i], c.viewed[i+1:]...)
			break
		}
	}
	c.viewed = append([]int64{site.ID}, c.viewed...)
	if len(c.viewed) > minuteReportSiteLimit {
		c.viewed = c.viewed[:minuteReportSiteLimit]
	}
	c.mu.Unlock()
	return a.lookupSummaryAt(site, summaryQuery(input), time.Now())
}

func (a *App) lookupSummaryAt(site Site, q url.Values, now time.Time) (Summary, *summaryFlight, bool, error) {
	cutoff := now
	minute := isMinuteReport(q)
	if minute {
		cutoff = now.Truncate(time.Minute)
	}
	rng, err := parseRangeAt(q, site.Timezone, time.Unix(cutoff.Unix(), 0))
	if err != nil {
		return Summary{}, nil, false, err
	}
	key := summaryKey(a.epoch, site, q, rng)
	c := &a.summaries
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if ok && e.value.Snapshot != "" {
		_, err := c.snapshots.find(key, e.value.AsOf, e.value.Snapshot)
		ok = err == nil
	}
	if ok {
		e.lastUsed = now
		c.entries[key] = e
	}
	age := now.Sub(e.value.ComputedAt)
	ttl := summaryAgeLimit(rng)
	if minute {
		ttl = time.Minute
		if ok && e.value.AsOf >= cutoff.Unix() {
			return e.value, nil, true, nil
		}
	} else if ok && age < ttl {
		return e.value, nil, true, nil
	}
	f := a.startSummaryLocked(key, site, rng, q, cutoff)
	if ok && age <= 2*ttl {
		return e.value, f, true, nil
	}
	if f == nil {
		return Summary{}, nil, false, failure(503, "暂时无法完成操作，请重试")
	}
	return Summary{}, f, false, nil
}

// warmSummary lets an already-authorized HTML request include a recent result without waiting for SQL.
func (a *App) warmSummary(site Site, q url.Values, readonly bool) (Summary, bool) {
	s, _, ok, _ := a.lookupSummary(site, q)
	s.Site, s.Readonly = site, readonly
	s.Plugins = a.plugins.Load().forSite(site.ID)
	return s, ok
}

func (a *App) siteSummary(w http.ResponseWriter, r *http.Request) error {
	site, readonly, err := a.reportViewer(r)
	if err != nil {
		return err
	}
	s, flight, ok, err := a.lookupSummary(site, r.URL.Query())
	if err != nil {
		return err
	}
	if !ok {
		select {
		case <-flight.done:
			if flight.err != nil {
				return flight.err
			}
			s = flight.value
		case <-r.Context().Done():
			return r.Context().Err()
		}
	}
	s.Site, s.Readonly = site, readonly
	s.Plugins = a.plugins.Load().forSite(site.ID)
	return jsonResponse(w, s)
}
