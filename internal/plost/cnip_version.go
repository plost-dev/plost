package plost

import (
	"net/http"

	"github.com/plost-dev/plost/internal/geoip"
)

const cnipVersionURL = geoip.CNIPVersionURL

type (
	cnipRelease = geoip.CNIPRelease
	cnipVersion = geoip.CNIPVersion
)

func newCNIPVersion(url string, client *http.Client) *cnipVersion {
	return geoip.NewCNIPVersion(url, client)
}
