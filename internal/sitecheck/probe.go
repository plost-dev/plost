package sitecheck

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/plost-dev/plost/internal/ingest"
	"github.com/plost-dev/plost/internal/netguard"
	"golang.org/x/net/publicsuffix"
)

// Error aliases netguard.URLValidationError so probe validation and redirect errors format safely.
type Error = netguard.URLValidationError

// ContentCheckKey carries an optional HTML body substring requirement through ProbeHTTP context.
type ContentCheckKey struct{}

// ExpiryLookupVersion increments whenever domain expiry lookup gains additional authoritative fallbacks.
const ExpiryLookupVersion = 2

// DialFunc establishes outbound network connections for TLS inspection and WHOIS queries.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// FetchFunc executes public GET requests returning status code and body bytes.
type FetchFunc func(ctx context.Context, u *url.URL) (int, []byte, error)

// HTTPCheck stores the outcome of an HTTP GET site reachability check.
type HTTPCheck struct {
	CheckedAt  string `json:"checkedAt"`
	OK         bool   `json:"ok"`
	Status     *int   `json:"status"`
	DurationMs *int   `json:"durationMs"`
	Error      string `json:"error"`
}

// DomainExpiry stores domain expiration, registration date, registrar, and lookup source metadata.
type DomainExpiry struct {
	Domain        string `json:"domain"`
	ExpiresAt     string `json:"expiresAt"`
	Error         string `json:"error"`
	RegisteredAt  string `json:"registeredAt,omitempty"`
	Registrar     string `json:"registrar,omitempty"`
	Retryable     *bool  `json:"retryable,omitempty"`
	Stale         bool   `json:"stale,omitempty"`
	LastSuccessAt string `json:"lastSuccessAt,omitempty"`
	Source        string `json:"source,omitempty"`
}

// CertificateResult stores TLS leaf certificate expiry and validation status.
type CertificateResult struct {
	ExpiresAt     string `json:"expiresAt"`
	Valid         bool   `json:"valid"`
	Error         string `json:"error"`
	Validation    string `json:"validation,omitempty"`
	Stale         bool   `json:"stale,omitempty"`
	LastSuccessAt string `json:"lastSuccessAt,omitempty"`
}

// ExpirySnapshot combines domain expiry and TLS certificate inspection results.
type ExpirySnapshot struct {
	CheckedAt   string            `json:"checkedAt"`
	Lookup      int               `json:"lookup,omitempty"`
	Domain      DomainExpiry      `json:"domain"`
	Certificate CertificateResult `json:"certificate"`
}

// Checker bundles HTTP reachability and domain/certificate expiry probes.
type Checker struct {
	HTTP   func(ctx context.Context, u *url.URL) HTTPCheck
	Expiry func(ctx context.Context, host string) ExpirySnapshot
}

// ISOTime formats t as canonical millisecond UTC RFC3339.
func ISOTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// ValidatePublicURL refuses non-HTTP(S) schemes, credentials, custom ports, and private/reserved targets.
func ValidatePublicURL(u *url.URL) error { return netguard.ValidatePublicURL(u) }

// RedirectPolicy follows at most three redirects, never downgrades HTTPS to HTTP, and re-validates every hop.
var RedirectPolicy = netguard.RedirectPolicy

// FollowPublicRedirect enforces ValidatePublicURL and prevents HTTPS->HTTP downgrades across redirects.
var FollowPublicRedirect = netguard.FollowPublicRedirect

// NewHTTPClient returns an HTTP client bound to outbound allowlists and public-only redirect policy.
func NewHTTPClient(allow []netip.Prefix) *http.Client { return netguard.NewPublicHTTPClient(allow) }

// CheckURL resolves an HTTPS URL constrained strictly to domain and a relative path.
func CheckURL(domain, path string) (*url.URL, error) {
	bad := Error("请输入本站的检查路径，例如 / 或 /health")
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || len(path) > 2048 || strings.Contains(path, "#") {
		return nil, bad
	}
	rel, err := url.Parse(path)
	if err != nil || rel.IsAbs() || rel.Host != "" || rel.User != nil || rel.Fragment != "" {
		return nil, bad
	}
	u := (&url.URL{Scheme: "https", Host: domain, Path: "/"}).ResolveReference(rel)
	if u.Host != domain || u.Scheme != "https" {
		return nil, bad
	}
	return u, nil
}

// ErrorMessage maps network, TLS, and SSRF errors into concise user-safe Chinese diagnostics.
func ErrorMessage(err error) string {
	var known Error
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var netErr net.Error
	var op *net.OpError
	switch {
	case errors.As(err, &known):
		return string(known)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "检查超时"
	case errors.Is(err, netguard.ErrNotPublic):
		return "域名没有可安全访问的公网地址"
	case errors.As(err, &dns):
		return "域名解析失败"
	case errors.As(err, &cert):
		return "HTTPS 证书验证失败"
	case errors.As(err, &op) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "无法连接网站"
	}
	return "检查失败，请稍后重试"
}

// ProbeHTTP performs one bounded GET check against u and optionally checks body content from ctx.
func ProbeHTTP(ctx context.Context, client *http.Client, u *url.URL, now func() time.Time) HTTPCheck {
	result := HTTPCheck{CheckedAt: ISOTime(now())}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		result.Error = ErrorMessage(err)
		return result
	}
	req.Header.Set("User-Agent", "Plost-SiteCheck/1.0")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		result.Error = ErrorMessage(err)
		return result
	}
	defer resp.Body.Close()
	status, ms := resp.StatusCode, int(time.Since(start).Milliseconds())
	result.Status, result.DurationMs, result.OK = &status, &ms, status == http.StatusOK
	if !result.OK {
		result.Error = fmt.Sprintf("HTTP %d", status)
	}
	if result.OK {
		if keyword, _ := ctx.Value(ContentCheckKey{}).(string); keyword != "" {
			body, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
			switch {
			case err != nil:
				result.OK, result.Error = false, ErrorMessage(err)
			case len(body) > 2<<20:
				result.OK, result.Error = false, "页面内容超过检查上限"
			case !strings.Contains(string(body), keyword):
				result.OK, result.Error = false, "页面缺少指定内容"
			}
		}
	}
	return result
}

// CertificateValidation extracts the EV/OV/DV validation level from certificate policy OIDs.
func CertificateValidation(cert *x509.Certificate) string {
	have := map[string]bool{}
	for _, policy := range cert.Policies {
		have[policy.String()] = true
	}
	switch {
	case have["2.23.140.1.1"]:
		return "EV"
	case have["2.23.140.1.2.2"]:
		return "OV"
	case have["2.23.140.1.2.1"]:
		return "DV"
	}
	return ""
}

func certificateValidation(cert *x509.Certificate) string {
	return CertificateValidation(cert)
}

// InspectCertificate performs a TLS handshake without HTTP requests and verifies chain and hostname validity.
func InspectCertificate(ctx context.Context, dial DialFunc, roots *x509.CertPool, host string, now time.Time) (CertificateResult, error) {
	raw, err := dial(ctx, "tcp", net.JoinHostPort(host, "443"))
	if err != nil {
		return CertificateResult{}, err
	}
	defer raw.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = raw.SetDeadline(deadline)
	}
	conn := tls.Client(raw, &tls.Config{ServerName: host, InsecureSkipVerify: true})
	if err := conn.HandshakeContext(ctx); err != nil {
		return CertificateResult{}, err
	}
	chain := conn.ConnectionState().PeerCertificates
	if len(chain) == 0 {
		return CertificateResult{Error: "证书未通过验证"}, nil
	}
	leaf := chain[0]
	intermediates := x509.NewCertPool()
	for _, c := range chain[1:] {
		intermediates.AddCert(c)
	}
	_, chainErr := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, CurrentTime: now})
	hostErr := leaf.VerifyHostname(host)
	expired, notYet := !now.Before(leaf.NotAfter), now.Before(leaf.NotBefore)
	valid := chainErr == nil && hostErr == nil && !expired && !notYet
	result := CertificateResult{ExpiresAt: ISOTime(leaf.NotAfter), Valid: valid, Validation: certificateValidation(leaf)}
	switch {
	case valid:
	case expired:
		result.Error = "证书已过期"
	case hostErr != nil:
		result.Error = "证书域名不匹配"
	default:
		result.Error = "证书未通过验证"
	}
	return result, nil
}

// RegistrableDomain extracts the ICANN registrable apex domain for host.
func RegistrableDomain(host string) (string, bool) {
	labels := strings.Split(strings.ToLower(strings.TrimSuffix(host, ".")), ".")
	for i := range labels {
		candidate := strings.Join(labels[i:], ".")
		if suffix, icann := publicsuffix.PublicSuffix(candidate); icann && suffix == candidate {
			if i == 0 {
				return "", false
			}
			return strings.Join(labels[i-1:], "."), true
		}
	}
	return "", false
}

func rdapEarliest(events []rdapEvent, action string) string {
	var best time.Time
	for _, e := range events {
		if e.Action != action {
			continue
		}
		if t, err := time.Parse(time.RFC3339, e.Date); err == nil && (best.IsZero() || t.Before(best)) {
			best = t
		}
	}
	if best.IsZero() {
		return ""
	}
	return ISOTime(best)
}

type rdapEvent struct {
	Action string `json:"eventAction"`
	Date   string `json:"eventDate"`
}

type rdapDomain struct {
	Events   []rdapEvent `json:"events"`
	Entities []struct {
		Roles []string        `json:"roles"`
		VCard json.RawMessage `json:"vcardArray"`
	} `json:"entities"`
}

func (d rdapDomain) registrar() string {
	for _, entity := range d.Entities {
		isRegistrar := false
		for _, role := range entity.Roles {
			isRegistrar = isRegistrar || role == "registrar"
		}
		var card []any
		if !isRegistrar || json.Unmarshal(entity.VCard, &card) != nil || len(card) < 2 {
			continue
		}
		items, _ := card[1].([]any)
		for _, item := range items {
			if fields, _ := item.([]any); len(fields) >= 4 && fields[0] == "fn" {
				if name, _ := fields[3].(string); strings.TrimSpace(name) != "" {
					return ingest.Short(strings.TrimSpace(name), 200)
				}
			}
		}
	}
	return ""
}

type rdapBootstrap struct {
	Services [][][]string `json:"services"`
}

// DomainLookup resolves domain registration dates via RDAP, CNNIC WHOIS, and who.ga fallback.
type DomainLookup struct {
	Fetch     FetchFunc
	Whois     func(ctx context.Context, domain string) WhoisResult
	Now       func() time.Time
	WhogaBase string

	mu      sync.Mutex
	boot    *rdapBootstrap
	expires time.Time
}

func (l *DomainLookup) currentNow() time.Time {
	if l.Now == nil {
		return time.Now()
	}
	return l.Now()
}

func (l *DomainLookup) bootstrap(ctx context.Context) (*rdapBootstrap, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.boot != nil && l.currentNow().Before(l.expires) {
		return l.boot, nil
	}
	status, body, err := l.Fetch(ctx, &url.URL{Scheme: "https", Host: "data.iana.org", Path: "/rdap/dns.json"})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, Error("域名到期信息暂时不可用")
	}
	var boot rdapBootstrap
	if json.Unmarshal(body, &boot) != nil || len(boot.Services) == 0 {
		return nil, Error("域名到期信息格式无效")
	}
	l.boot, l.expires = &boot, l.currentNow().Add(24*time.Hour)
	return l.boot, nil
}

// Inspect resolves domain expiry using RDAP, CNNIC WHOIS (for .cn), and who.ga when authoritative sources lack a date.
func (l *DomainLookup) Inspect(ctx context.Context, hostname string) DomainExpiry {
	domain, ok := RegistrableDomain(hostname)
	if !ok {
		return DomainExpiry{Error: "无法识别可注册域名", Retryable: boolPtr(false)}
	}
	official := l.RDAP(ctx, domain)
	if official.ExpiresAt != "" {
		official.Source = "rdap"
		return official
	}
	unsupported := official.Error == rdapUnsupported
	if strings.HasSuffix(domain, ".cn") {
		result := l.Whois(ctx, domain)
		if result.Error == "" {
			return DomainExpiry{Domain: domain, ExpiresAt: result.ExpiresAt, Retryable: boolPtr(false), Source: "cnnic"}
		}
		official = DomainExpiry{Domain: domain, Error: result.Error, Retryable: boolPtr(result.Retryable)}
		unsupported = false
	}
	fallback := l.Whoga(ctx, domain)
	if fallback.ExpiresAt != "" {
		return fallback
	}
	out := official
	if unsupported {
		out = fallback
	}
	out.Domain = domain
	if retryable(official) || retryable(fallback) {
		out.Retryable = nil
	}
	return out
}

const rdapUnsupported = "暂不支持该域名后缀的到期查询，请到注册商查看"

func retryable(d DomainExpiry) bool { return d.Error != "" && (d.Retryable == nil || *d.Retryable) }

func boolPtr(v bool) *bool { return &v }

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// RDAP queries IANA bootstrap and the authoritative TLD RDAP server for domain.
func (l *DomainLookup) RDAP(ctx context.Context, domain string) DomainExpiry {
	tld := domain[strings.LastIndex(domain, ".")+1:]
	boot, err := l.bootstrap(ctx)
	if err != nil {
		return DomainExpiry{Domain: domain, Error: ErrorMessage(err)}
	}
	endpoint := ""
	for _, service := range boot.Services {
		if len(service) != 2 || !slices.Contains(service[0], tld) {
			continue
		}
		for _, candidate := range service[1] {
			if strings.HasPrefix(candidate, "https://") {
				endpoint = candidate
				break
			}
		}
		break
	}
	if endpoint == "" {
		return DomainExpiry{Domain: domain, Error: rdapUnsupported, Retryable: boolPtr(false)}
	}
	base, err := url.Parse(endpoint)
	if err != nil {
		return DomainExpiry{Domain: domain, Error: "域名到期信息格式无效"}
	}
	if !strings.HasSuffix(base.Path, "/") {
		base.Path += "/"
	}
	status, body, err := l.Fetch(ctx, base.ResolveReference(&url.URL{Path: "domain/" + domain}))
	if err != nil {
		return DomainExpiry{Domain: domain, Error: ErrorMessage(err)}
	}
	if status != http.StatusOK {
		return DomainExpiry{Domain: domain, Error: "域名到期信息暂时不可用"}
	}
	var payload rdapDomain
	if json.Unmarshal(body, &payload) != nil {
		return DomainExpiry{Domain: domain, Error: "域名到期信息格式无效"}
	}
	expires := rdapEarliest(payload.Events, "expiration")
	if expires == "" {
		return DomainExpiry{Domain: domain, Error: "查询服务未返回该域名的到期时间，请到注册商查看", Retryable: boolPtr(false)}
	}
	return DomainExpiry{Domain: domain, ExpiresAt: expires, RegisteredAt: rdapEarliest(payload.Events, "registration"), Registrar: payload.registrar(), Retryable: boolPtr(false)}
}

// NewChecker constructs a Checker backed by outbound-guarded HTTP, TLS, RDAP, WHOIS, and who.ga probes.
func NewChecker(allow []netip.Prefix) Checker {
	client := NewHTTPClient(allow)
	dialer := &net.Dialer{Timeout: 8 * time.Second, Control: netguard.Control(allow)}
	lookup := &DomainLookup{Now: time.Now, Fetch: PublicFetch(client, ValidatePublicURL)}
	lookup.Whois = func(ctx context.Context, domain string) WhoisResult {
		return InspectCnWhois(ctx, dialer.DialContext, domain)
	}
	return Checker{
		HTTP: func(ctx context.Context, u *url.URL) HTTPCheck {
			if err := ValidatePublicURL(u); err != nil {
				return HTTPCheck{CheckedAt: ISOTime(time.Now()), Error: ErrorMessage(err)}
			}
			return ProbeHTTP(ctx, client, u, time.Now)
		},
		Expiry: func(ctx context.Context, host string) ExpirySnapshot {
			return CheckExpiry(ctx, lookup, dialer.DialContext, nil, host)
		},
	}
}

// PublicFetch wraps client HTTP GET with bounded response size and pre-flight validation.
func PublicFetch(client *http.Client, validate func(*url.URL) error) FetchFunc {
	return func(ctx context.Context, u *url.URL) (int, []byte, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if err := validate(u); err != nil {
			return 0, nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", "Plost-SiteCheck/1.0")
		req.Header.Set("Accept", "application/rdap+json, application/json")
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
		if err != nil {
			return 0, nil, err
		}
		if len(body) > 1<<20 {
			return 0, nil, Error("响应内容过大")
		}
		return resp.StatusCode, body, nil
	}
}

// CheckExpiry runs domain lookup and TLS inspection concurrently for host.
func CheckExpiry(ctx context.Context, lookup *DomainLookup, dial DialFunc, roots *x509.CertPool, host string) ExpirySnapshot {
	var domain DomainExpiry
	var cert CertificateResult
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); domain = lookup.Inspect(ctx, host) }()
	go func() {
		defer wg.Done()
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		result, err := InspectCertificate(ctx, dial, roots, host, time.Now())
		if err != nil {
			result = CertificateResult{Error: ErrorMessage(err)}
		}
		cert = result
	}()
	wg.Wait()
	return ExpirySnapshot{CheckedAt: ISOTime(time.Now()), Lookup: ExpiryLookupVersion, Domain: domain, Certificate: cert}
}

// ExpiryRefreshDue reports whether an expiry snapshot needs refreshing.
func ExpiryRefreshDue(s *ExpirySnapshot, now time.Time) bool {
	if s == nil {
		return true
	}
	if s.Lookup < ExpiryLookupVersion && s.Domain.ExpiresAt == "" {
		return true
	}
	canRetry := s.Domain.Retryable == nil || *s.Domain.Retryable
	failed := (s.Domain.Error != "" && canRetry) || s.Certificate.Error != ""
	checked, err := time.Parse(time.RFC3339, s.CheckedAt)
	if err != nil {
		return true
	}
	wait := 24 * time.Hour
	if failed {
		wait = 15 * time.Minute
	}
	return !now.Before(checked.Add(wait))
}

// MergeExpiry retains last-known good dates during transient lookup failures while surfacing current errors.
func MergeExpiry(previous *ExpirySnapshot, current ExpirySnapshot) ExpirySnapshot {
	var oldDomain DomainExpiry
	var oldCert CertificateResult
	prevChecked := ""
	if previous != nil {
		oldDomain, oldCert, prevChecked = previous.Domain, previous.Certificate, previous.CheckedAt
	}
	d := current.Domain
	if d.RegisteredAt == "" {
		d.RegisteredAt = oldDomain.RegisteredAt
	}
	if d.Registrar == "" {
		d.Registrar = oldDomain.Registrar
	}
	switch {
	case d.ExpiresAt != "":
		d.Stale, d.LastSuccessAt = false, current.CheckedAt
	case d.Error != "" && oldDomain.ExpiresAt != "":
		d.ExpiresAt, d.Stale, d.LastSuccessAt = oldDomain.ExpiresAt, true, firstNonEmpty(oldDomain.LastSuccessAt, prevChecked)
		d.Source = oldDomain.Source
	}
	c := current.Certificate
	if c.Validation == "" {
		c.Validation = oldCert.Validation
	}
	switch {
	case c.ExpiresAt != "":
		c.Stale, c.LastSuccessAt = false, current.CheckedAt
	case c.Error != "" && oldCert.ExpiresAt != "":
		c.ExpiresAt, c.Stale, c.LastSuccessAt = oldCert.ExpiresAt, true, firstNonEmpty(oldCert.LastSuccessAt, prevChecked)
	}
	return ExpirySnapshot{CheckedAt: current.CheckedAt, Lookup: current.Lookup, Domain: d, Certificate: c}
}
