package plost

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/plost-dev/plost/internal/geoip"
)

const geoCheckEvery = geoip.CheckEvery

type geoIP struct {
	*geoip.Reader
}

type geoPlace struct {
	region       string
	city, cityZh string
}

func openGeoIP(path string) (*geoIP, error) {
	r, err := geoip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	return &geoIP{Reader: r}, nil
}

func newManagedGeoIP(path string) *geoIP {
	return &geoIP{Reader: geoip.NewManagedReader(path)}
}

func (a *App) placesKnown() bool { return a.geoOnline.Load() || a.geo.ready() }

func (g *geoIP) ready() bool { return g != nil && g.Reader.Ready() }

func (g *geoIP) load() error { return g.Reader.Load() }

func (g *geoIP) unload() { g.Reader.Unload() }

func (g *geoIP) location(ip netip.Addr, now time.Time) (float64, float64, bool) {
	return g.Reader.Location(ip, now)
}

func (g *geoIP) country(ip netip.Addr, now time.Time) string { return g.Reader.Country(ip, now) }

func (g *geoIP) region(ip netip.Addr, now time.Time) (string, geoPlace) {
	c, p := g.Reader.Region(ip, now)
	return c, geoPlace{region: p.Region, city: p.City, cityZh: p.CityZh}
}

func chinaRegionCode(name string) string { return geoip.ChinaRegionCode(name) }

func (a *App) requestPlace(r *http.Request, country string, now time.Time) geoPlace {
	if country == "" || !a.visitorKnown(r) {
		return geoPlace{}
	}
	ip, _ := a.visitorAddr(r)
	if !ip.IsValid() {
		return geoPlace{}
	}
	if country == "CN" {
		if p := a.cnip.place(ip, now); p.country == "CN" && p.city != "" {
			return geoPlace{region: chinaRegionCode(p.region), city: p.city, cityZh: p.city}
		}
	}
	if !a.placesKnown() {
		return geoPlace{}
	}
	if a.geoOnline.Load() {
		if p := a.online.place(ip, now); p.country == country {
			return geoPlace{region: p.region, city: p.city, cityZh: p.city}
		}
		return geoPlace{}
	}
	if c, place := a.geo.region(ip, now); c == country {
		return place
	}
	return geoPlace{}
}

func (a *App) requestCountry(r *http.Request, now time.Time) string {
	if code := a.visitorCountryHeader(r); code != "" {
		return code
	}
	if !a.placesKnown() || !a.visitorKnown(r) {
		return ""
	}
	ip, _ := a.visitorAddr(r)
	if !ip.IsValid() {
		return ""
	}
	if a.geoOnline.Load() {
		return a.online.place(ip, now).country
	}
	return a.geo.country(ip, now)
}
