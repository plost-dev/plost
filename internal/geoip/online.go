package geoip

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/ingest"
	"github.com/plost-dev/plost/internal/netguard"
)

const (
	// OnlineBase is the default Plost GeoIP API endpoint.
	OnlineBase = "https://geo-api.plost.io/v1/"
	// CNIPBase is the mainland China city lookup endpoint sponsored by cnip.io.
	CNIPBase       = "https://api.cnip.io/geoip/"
	onlineTimeout  = 1500 * time.Millisecond
	onlineKeep     = 24 * time.Hour
	onlineMiss     = time.Minute
	onlineEntries  = 20000
	onlineWaiting  = 16
	onlineBodyMax  = 4 << 10
)

// OnlinePlace describes the cached geographic result returned by an online GeoIP lookup service.
type OnlinePlace struct {
	Country  string
	Region   string
	City     string
	Lat, Lon float64
	Placed   bool
	until    time.Time
}

// Online resolves public IP addresses against a remote GeoIP service with singleflight and bounded TTL caching.
type Online struct {
	base   string
	client *http.Client
	mu     sync.Mutex
	cache  map[netip.Addr]OnlinePlace
	flight map[netip.Addr]chan struct{}
	stats  *CNIPStats
}

// NewOnline creates a cached online GeoIP client for base.
func NewOnline(base string, client *http.Client) *Online {
	return &Online{base: base, client: client, cache: map[netip.Addr]OnlinePlace{}, flight: map[netip.Addr]chan struct{}{}}
}

// Client returns the HTTP client configured for outbound lookups.
func (o *Online) Client() *http.Client { return o.client }

// SetStats binds optional lookup statistics tracking (used for cnip.io usage counters).
func (o *Online) SetStats(stats *CNIPStats) {
	o.mu.Lock()
	o.stats = stats
	o.mu.Unlock()
}

// NewOnlineClient constructs an SSRF-guarded HTTP client for online GeoIP lookups.
func NewOnlineClient(allow []netip.Prefix) *http.Client {
	dialer := &net.Dialer{Timeout: onlineTimeout, Control: netguard.Control(allow)}
	return &http.Client{Timeout: onlineTimeout, Transport: &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: onlineTimeout,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
	}}
}

// Place returns cached geographic information for ip, querying the upstream service at most once concurrently.
func (o *Online) Place(ip netip.Addr, now time.Time) OnlinePlace {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return OnlinePlace{}
	}
	o.mu.Lock()
	if p, ok := o.cache[ip]; ok && now.Before(p.until) {
		o.mu.Unlock()
		return p
	}
	if wait, ok := o.flight[ip]; ok {
		o.mu.Unlock()
		select {
		case <-wait:
		case <-time.After(onlineTimeout):
		}
		o.mu.Lock()
		p := o.cache[ip]
		o.mu.Unlock()
		return p
	}
	if len(o.flight) >= onlineWaiting {
		o.mu.Unlock()
		return OnlinePlace{}
	}
	done := make(chan struct{})
	o.flight[ip] = done
	stats := o.stats
	o.mu.Unlock()

	p, ok := o.ask(ip)
	if stats != nil {
		stats.Record(p, ok)
	}
	if ok {
		p.until = now.Add(onlineKeep)
	} else {
		p = OnlinePlace{until: now.Add(onlineMiss)}
	}
	o.mu.Lock()
	if len(o.cache) >= onlineEntries {
		for k, old := range o.cache {
			if now.After(old.until) {
				delete(o.cache, k)
			}
		}
		for k := range o.cache {
			if len(o.cache) < onlineEntries {
				break
			}
			delete(o.cache, k)
		}
	}
	o.cache[ip] = p
	delete(o.flight, ip)
	o.mu.Unlock()
	close(done)
	return p
}

func (o *Online) ask(ip netip.Addr) (OnlinePlace, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), onlineTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.base+ip.String(), nil)
	if err != nil {
		return OnlinePlace{}, false
	}
	req.Header.Set("Accept", "application/json")
	resp, err := o.client.Do(req)
	if err != nil {
		return OnlinePlace{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, onlineBodyMax))
		return OnlinePlace{}, false
	}
	var answer struct {
		Country   string     `json:"country_code"`
		Region    string     `json:"region"`
		City      string     `json:"city"`
		Latitude  *flexFloat `json:"latitude"`
		Longitude *flexFloat `json:"longitude"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, onlineBodyMax)).Decode(&answer) != nil {
		return OnlinePlace{}, false
	}
	p := OnlinePlace{Country: strings.ToUpper(answer.Country)}
	if !CountryCodePattern.MatchString(p.Country) {
		p.Country = ""
	} else {
		p.Region = ingest.Short(strings.TrimSpace(answer.Region), 100)
		p.City = ingest.Short(strings.TrimSpace(answer.City), 100)
	}
	if answer.Latitude != nil && answer.Longitude != nil {
		if lat, lon := float64(*answer.Latitude), float64(*answer.Longitude); lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 {
			p.Lat, p.Lon, p.Placed = roundCoord(lat), roundCoord(lon), true
		}
	}
	return p, true
}

type flexFloat float64

func (f *flexFloat) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = flexFloat(v)
	return nil
}

// Clear drops all cached IP lookups.
func (o *Online) Clear() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.cache = map[netip.Addr]OnlinePlace{}
}

func roundCoord(v float64) float64 { return math.Round(v*100) / 100 }
