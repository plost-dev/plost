package plost

import (
	"context"
	"crypto/x509"
	"net/http"
	"net/netip"
	"net/url"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/sitecheck"
)

type (
	siteCheckError    = sitecheck.Error
	HTTPCheck         = sitecheck.HTTPCheck
	DomainExpiry      = sitecheck.DomainExpiry
	CertificateResult = sitecheck.CertificateResult
	ExpirySnapshot    = sitecheck.ExpirySnapshot
	siteChecker       = sitecheck.Checker
	dialFunc          = sitecheck.DialFunc
	fetchFunc         = sitecheck.FetchFunc
	contentCheckKey   = sitecheck.ContentCheckKey
)

const expiryLookupVersion = sitecheck.ExpiryLookupVersion

func isoTime(t time.Time) string { return sitecheck.ISOTime(t) }

func siteCheckURL(domain, path string) (*url.URL, error) { return sitecheck.CheckURL(domain, path) }

func validatePublicURL(u *url.URL) error { return sitecheck.ValidatePublicURL(u) }

func checkErrorMessage(err error) string { return sitecheck.ErrorMessage(err) }

var (
	redirectPolicy       = sitecheck.RedirectPolicy
	followPublicRedirect = sitecheck.FollowPublicRedirect
)

func certificateValidation(cert *x509.Certificate) string {
	return sitecheck.CertificateValidation(cert)
}

func registrableDomain(host string) (string, bool) { return sitecheck.RegistrableDomain(host) }

func newSiteHTTPClient(allow []netip.Prefix) *http.Client { return sitecheck.NewHTTPClient(allow) }

func probeHTTP(ctx context.Context, client *http.Client, u *url.URL, now func() time.Time) HTTPCheck {
	return sitecheck.ProbeHTTP(ctx, client, u, now)
}

func inspectCertificate(ctx context.Context, dial dialFunc, roots *x509.CertPool, host string, now time.Time) (CertificateResult, error) {
	return sitecheck.InspectCertificate(ctx, dial, roots, host, now)
}

func boolPtr(v bool) *bool { return &v }

type domainLookup struct {
	fetch     fetchFunc
	whois     func(ctx context.Context, domain string) whoisResult
	now       func() time.Time
	whogaBase string

	mu   sync.Mutex
	core *sitecheck.DomainLookup
}

func (l *domainLookup) initCore() *sitecheck.DomainLookup {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.core == nil {
		l.core = &sitecheck.DomainLookup{}
	}
	l.core.Fetch = l.fetch
	l.core.Whois = l.whois
	l.core.Now = l.now
	l.core.WhogaBase = l.whogaBase
	return l.core
}

func (l *domainLookup) inspect(ctx context.Context, hostname string) DomainExpiry {
	return l.initCore().Inspect(ctx, hostname)
}

func (l *domainLookup) rdap(ctx context.Context, domain string) DomainExpiry {
	return l.initCore().RDAP(ctx, domain)
}

func newSiteChecker(allow []netip.Prefix) siteChecker { return sitecheck.NewChecker(allow) }

func publicFetch(client *http.Client, validate func(*url.URL) error) fetchFunc {
	return sitecheck.PublicFetch(client, validate)
}

func checkExpiry(ctx context.Context, lookup *domainLookup, dial dialFunc, roots *x509.CertPool, host string) ExpirySnapshot {
	return sitecheck.CheckExpiry(ctx, lookup.initCore(), dial, roots, host)
}

func expiryRefreshDue(s *ExpirySnapshot, now time.Time) bool {
	return sitecheck.ExpiryRefreshDue(s, now)
}

func mergeExpiry(previous *ExpirySnapshot, current ExpirySnapshot) ExpirySnapshot {
	return sitecheck.MergeExpiry(previous, current)
}
