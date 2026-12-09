package netguard

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// ErrNotPublic indicates a resolved or dialed address is non-public and not permitted by the outbound allowlist.
var ErrNotPublic = errors.New("storage address is not public")

// URLValidationError carries a safe user-facing validation or redirect error message.
type URLValidationError string

func (e URLValidationError) Error() string { return string(e) }

var blockedHostPattern = regexp.MustCompile(`^(localhost|.*\.(localhost|local|internal|invalid|test|onion))$`)

// IsBlockedHost reports whether hostname is a synthetic, loopback, or reserved DNS suffix.
func IsBlockedHost(host string) bool {
	return blockedHostPattern.MatchString(strings.ToLower(strings.TrimSpace(host)))
}

var reservedRanges = func() []netip.Prefix {
	var out []netip.Prefix
	for _, p := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "64:ff9b::/96", "100::/64"} {
		out = append(out, netip.MustParsePrefix(p))
	}
	return out
}()

// IsPublicAddress rejects loopback, private, link-local, shared, documentation and other non-routable ranges.
func IsPublicAddress(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsMulticast() {
		return false
	}
	for _, p := range reservedRanges {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// Control guards the actual address dialed so DNS rebinding or proxy settings cannot reach private networks.
func Control(allow []netip.Prefix) func(network, address string, c syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return ErrNotPublic
		}
		if IsPublicAddress(ip) {
			return nil
		}
		ip = ip.Unmap().WithZone("")
		for _, network := range allow {
			if network.Contains(ip) {
				return nil
			}
		}
		return ErrNotPublic
	}
}

// ValidatePublicURL refuses anything but a standard web address on a public host.
func ValidatePublicURL(u *url.URL) error {
	port := u.Port()
	standard := port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80")
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || !standard || u.Hostname() == "" || u.Fragment != "" {
		return URLValidationError("仅支持不含凭据的标准 HTTP/HTTPS 地址")
	}
	host := strings.ToLower(u.Hostname())
	if ip, err := netip.ParseAddr(host); err == nil && !IsPublicAddress(ip) {
		return URLValidationError("不允许检查内网或保留地址")
	}
	if IsBlockedHost(host) {
		return URLValidationError("不允许检查内网或保留地址")
	}
	return nil
}

// RedirectPolicy follows at most three redirects, never downgrades HTTPS to HTTP, and re-validates every hop.
func RedirectPolicy(validate func(*url.URL) error) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 {
			return URLValidationError("跳转次数过多")
		}
		if via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https" {
			return URLValidationError("HTTPS 跳转到了不安全的 HTTP 地址")
		}
		return validate(req.URL)
	}
}

// FollowPublicRedirect enforces RedirectPolicy against ValidatePublicURL.
var FollowPublicRedirect = RedirectPolicy(ValidatePublicURL)

// NewPublicHTTPClient returns an HTTP client bound to Control(allow) with proxy bypass and redirect protection.
func NewPublicHTTPClient(allow []netip.Prefix) *http.Client {
	dialer := &net.Dialer{Timeout: 8 * time.Second, Control: Control(allow)}
	return &http.Client{
		CheckRedirect: FollowPublicRedirect,
		Transport: &http.Transport{
			// Environment proxies would make the dial-time address check see the proxy instead of the remote host.
			Proxy:                  nil,
			DialContext:            dialer.DialContext,
			ForceAttemptHTTP2:      true,
			TLSHandshakeTimeout:    8 * time.Second,
			ResponseHeaderTimeout:  10 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
			DisableKeepAlives:      true,
		},
	}
}
