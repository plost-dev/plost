package plost

import (
	"math"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Where the visitors online now are, for the live dots on the map. A City GeoIP database places each pageview's
// address at the middle of its city or area; only those rounded coordinates, the country and the time are kept, in
// memory, for the five minutes a visitor counts as online, and never written to the database. Each visitor (the
// session hash, or the browser id) keeps only their latest place.

const liveWindow = 5 * time.Minute
const livePerSite = 5000 // A ceiling on memory for a very busy site; the oldest places go first.

type livePlace struct {
	at       int64
	arrived  int64 // When this visitor came online: their first pageview of the current five-minute stretch.
	lat, lon float64
	country  string
}

type livePlaces struct {
	mu    sync.Mutex
	sites map[int64]map[string]livePlace
}

func newLivePlaces() *livePlaces { return &livePlaces{sites: map[int64]map[string]livePlace{}} }

func (l *livePlaces) record(site int64, visitor string, place livePlace) {
	l.mu.Lock()
	defer l.mu.Unlock()
	places := l.sites[site]
	if places == nil {
		places = map[string]livePlace{}
		l.sites[site] = places
	}
	place.arrived = place.at
	if before, ok := places[visitor]; ok && place.at-before.at <= int64(liveWindow/time.Second) {
		place.arrived = before.arrived
	}
	places[visitor] = place
	if len(places) > livePerSite {
		l.pruneLocked(site, place.at)
		for len(places) > livePerSite {
			oldest, at := "", int64(math.MaxInt64)
			for key, p := range places {
				if p.at < at {
					oldest, at = key, p.at
				}
			}
			delete(places, oldest)
		}
	}
}

func (l *livePlaces) clearSite(site int64) {
	l.mu.Lock()
	delete(l.sites, site)
	l.mu.Unlock()
}

func (l *livePlaces) pruneLocked(site int64, now int64) {
	for key, p := range l.sites[site] {
		if now-p.at > int64(liveWindow/time.Second) {
			delete(l.sites[site], key)
		}
	}
}

// LivePoint is one place on the map with the number of visitors online there.
type LivePoint struct {
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Country string  `json:"country"`
	Count   int     `json:"count"`
	Last    int64   `json:"last"`    // The latest visit there, Unix seconds.
	Arrived int64   `json:"arrived"` // When the newest of the visitors there came online, Unix seconds.
}

// points groups the site's visitors online now by place, the busiest first. A country filter narrows it; other
// report filters do not apply, since a place is not tied to a page or a source.
func (l *livePlaces) points(site int64, now time.Time, country string) []LivePoint {
	l.mu.Lock()
	l.pruneLocked(site, now.Unix())
	counts := map[[2]float64]*LivePoint{}
	for _, p := range l.sites[site] {
		if country != "" && p.country != country {
			continue
		}
		key := [2]float64{p.lat, p.lon}
		if counts[key] == nil {
			counts[key] = &LivePoint{Lat: p.lat, Lon: p.lon, Country: p.country}
		}
		counts[key].Count++
		counts[key].Last = max(counts[key].Last, p.at)
		counts[key].Arrived = max(counts[key].Arrived, p.arrived)
	}
	l.mu.Unlock()
	out := make([]LivePoint, 0, len(counts))
	for _, p := range counts {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Lat < out[j].Lat || (out[i].Lat == out[j].Lat && out[i].Lon < out[j].Lon)
	})
	return out
}

// recordPlace notes where a pageview's visitor is, when the GeoIP database can place their address.
func (a *App) recordPlace(r *http.Request, site int64, visitor, country string, now time.Time) {
	if !a.placesKnown() || !a.visitorKnown(r) {
		return
	}
	addr, _ := a.visitorAddr(r)
	var lat, lon float64
	var ok bool
	if a.geoOnline.Load() {
		p := a.online.place(addr, now)
		lat, lon, ok = p.lat, p.lon, p.placed
	} else {
		lat, lon, ok = a.geo.location(addr, now)
	}
	if !ok {
		return
	}
	a.live.record(site, visitor, livePlace{at: now.Unix(), lat: lat, lon: lon, country: country})
}

// OverviewPlace is one place on the site overview's globe: the visitors online there now, across all sites, and
// when the latest of them came, so the page can make the newest dot glow. Without a City GeoIP database a place is a
// whole country and carries no coordinates.
type OverviewPlace struct {
	Lat      *float64 `json:"lat,omitempty"`
	Lon      *float64 `json:"lon,omitempty"`
	Country  string   `json:"country"`
	Visitors int      `json:"visitors"`
	Last     int64    `json:"last"`
}

// overviewLive places the visitors online now on the site overview's globe, busiest place first.
func (a *App) overviewLive(w http.ResponseWriter, r *http.Request) error {
	now := time.Now()
	rows, err := a.db.QueryContext(r.Context(), "SELECT id FROM sites")
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	type key struct {
		lat, lon float64
		country  string
	}
	places := map[key]*OverviewPlace{}
	add := func(k key, coords bool, n int, last int64) {
		p := places[k]
		if p == nil {
			p = &OverviewPlace{Country: k.country}
			if coords {
				lat, lon := k.lat, k.lon
				p.Lat, p.Lon = &lat, &lon
			}
			places[k] = p
		}
		p.Visitors += n
		p.Last = max(p.Last, last)
	}
	// Visitors the City database placed sit at their city; the rest of a country's online visitors (no
	// database, or an address it knows only the country of) sit at the country itself.
	placed := map[int64]map[string]int{}
	if a.placesKnown() {
		for _, id := range ids {
			placed[id] = map[string]int{}
			for _, pt := range a.live.points(id, now, "") {
				add(key{pt.Lat, pt.Lon, pt.Country}, true, pt.Count, pt.Last)
				placed[id][pt.Country] += pt.Count
			}
		}
	}
	if a.cfg.DatabaseEngine == "opendb" {
		for _, siteID := range ids {
			recent, queryErr := a.rdb.QueryContext(r.Context(), "SELECT country_code,count(DISTINCT "+visitorSQL+"),max(timestamp) FROM events_v2 WHERE site_id=? AND timestamp>=? AND country_code<>'' GROUP BY country_code", siteID, now.Add(-liveWindow).Unix())
			if queryErr != nil {
				return queryErr
			}
			for recent.Next() {
				var country string
				var n int
				var last int64
				if queryErr = recent.Scan(&country, &n, &last); queryErr != nil {
					recent.Close()
					return queryErr
				}
				if rest := n - placed[siteID][country]; rest > 0 {
					add(key{country: country}, false, rest, last)
				}
			}
			queryErr = recent.Err()
			recent.Close()
			if queryErr != nil {
				return queryErr
			}
		}
	} else {
		// CROSS JOIN keeps sites as the outer loop, so each site reads only its recent rows through events_site_time.
		rows, err = a.rdb.QueryContext(r.Context(), `SELECT s.id,e.country_code,count(DISTINCT `+visitorSQL+`),max(e.timestamp)
		FROM sites s CROSS JOIN events_v2 e
		WHERE e.site_id=s.id AND e.timestamp>=? AND e.country_code<>''
		GROUP BY s.id,e.country_code`, now.Add(-liveWindow).Unix())
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var country string
			var n int
			var last int64
			if err := rows.Scan(&id, &country, &n, &last); err != nil {
				rows.Close()
				return err
			}
			if rest := n - placed[id][country]; rest > 0 {
				add(key{country: country}, false, rest, last)
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	out := make([]OverviewPlace, 0, len(places))
	for _, p := range places {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Visitors != out[j].Visitors {
			return out[i].Visitors > out[j].Visitors
		}
		return out[i].Country < out[j].Country
	})
	if len(out) > 500 {
		out = out[:500]
	}
	return jsonResponse(w, out)
}
