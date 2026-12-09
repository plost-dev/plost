package plost

import (
	"net/http"
	"net/netip"
	"time"

	"github.com/plost-dev/plost/internal/geoip"
)

const (
	geoOnlineBase = geoip.OnlineBase
	cnipBase      = geoip.CNIPBase
)

type onlinePlace struct {
	country  string
	region   string
	city     string
	lat, lon float64
	placed   bool
}

type onlineGeo struct {
	core   *geoip.Online
	client *http.Client
	stats  *cnipStats
}

func newOnlineGeo(base string, client *http.Client) *onlineGeo {
	return &onlineGeo{core: geoip.NewOnline(base, client), client: client}
}

func newOnlineClient(allow []netip.Prefix) *http.Client {
	return geoip.NewOnlineClient(allow)
}

func (o *onlineGeo) place(ip netip.Addr, now time.Time) onlinePlace {
	if o.stats != nil {
		o.core.SetStats(&o.stats.CNIPStats)
	} else {
		o.core.SetStats(nil)
	}
	p := o.core.Place(ip, now)
	return onlinePlace{
		country: p.Country,
		region:  p.Region,
		city:    p.City,
		lat:     p.Lat,
		lon:     p.Lon,
		placed:  p.Placed,
	}
}

func (o *onlineGeo) clear() { o.core.Clear() }
