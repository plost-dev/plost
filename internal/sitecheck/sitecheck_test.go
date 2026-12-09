package sitecheck

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestCheckURLAndDomainHelpers(t *testing.T) {
	u, err := CheckURL("example.com", "/health")
	if err != nil || u.String() != "https://example.com/health" {
		t.Fatalf("CheckURL unexpected: %v %v", u, err)
	}
	if _, err := CheckURL("example.com", "https://evil.test/"); err == nil {
		t.Fatal("expected external URL rejection")
	}
	if d, ok := RegistrableDomain("www.blog.example.co.uk"); !ok || d != "example.co.uk" {
		t.Fatalf("RegistrableDomain unexpected: %q %v", d, ok)
	}
	if got := CnExpirationDate("2028-01-02 03:04:05"); got != "2028-01-02" {
		t.Fatalf("CnExpirationDate unexpected: %q", got)
	}
	if got := WhoisDate("2028-05-06"); got != "2028-05-06" {
		t.Fatalf("WhoisDate unexpected: %q", got)
	}
	res := ParseCnWhois("example.cn", "Domain Name: example.cn\nExpiration Time: 2029-12-31 23:59:59\n")
	if res.Error != "" || res.ExpiresAt != "2029-12-31" {
		t.Fatalf("ParseCnWhois unexpected: %+v", res)
	}
}

func TestDomainLookupRDAPAndWhogaFallback(t *testing.T) {
	l := &DomainLookup{
		Now: func() time.Time { return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) },
		Fetch: func(_ context.Context, u *url.URL) (int, []byte, error) {
			switch u.String() {
			case "https://data.iana.org/rdap/dns.json":
				return 200, []byte(`{"services":[[["st"],[]]]}`), nil
			case "https://api.who.ga/plo.st":
				return 200, []byte(`{"domain":"plo.st","expiresAt":"2027-10-29T00:00:00.000Z"}`), nil
			default:
				return 404, nil, nil
			}
		},
		Whois: func(context.Context, string) WhoisResult { return WhoisResult{} },
	}
	got := l.Inspect(context.Background(), "plo.st")
	if got.Source != "who.ga" || got.ExpiresAt != "2027-10-29T00:00:00.000Z" {
		t.Fatalf("expected who.ga fallback, got %+v", got)
	}
}
