package netguard

import (
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"testing"
)

func TestIsPublicAddressAndControl(t *testing.T) {
	for _, pub := range []string{"1.1.1.1", "8.8.8.8", "2606:4700:4700::1111"} {
		if !IsPublicAddress(netip.MustParseAddr(pub)) {
			t.Fatalf("expected %s to be public", pub)
		}
	}
	for _, priv := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.5", "192.168.1.1", "100.64.0.1", "198.18.0.1", "::1", "fc00::1", "fe80::1"} {
		if IsPublicAddress(netip.MustParseAddr(priv)) {
			t.Fatalf("expected %s to be rejected", priv)
		}
	}

	ctrl := Control([]netip.Prefix{netip.MustParsePrefix("198.18.0.0/15")})
	if err := ctrl("tcp", "198.18.10.2:443", nil); err != nil {
		t.Fatalf("expected allowlisted 198.18.x to pass, got %v", err)
	}
	if err := ctrl("tcp", "10.0.0.1:443", nil); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("expected ErrNotPublic for 10.0.0.1, got %v", err)
	}
	if err := ctrl("tcp", "not-an-ip:443", nil); !errors.Is(err, ErrNotPublic) {
		t.Fatalf("expected ErrNotPublic for invalid IP, got %v", err)
	}
}

func TestValidatePublicURLAndRedirectPolicy(t *testing.T) {
	u, _ := url.Parse("https://example.com/path")
	if err := ValidatePublicURL(u); err != nil {
		t.Fatalf("expected valid public URL, got %v", err)
	}
	for _, bad := range []string{"http://localhost/", "https://user:pass@example.com/", "https://127.0.0.1/", "https://example.com:8443/", "https://site.internal/"} {
		parsed, _ := url.Parse(bad)
		if err := ValidatePublicURL(parsed); err == nil {
			t.Fatalf("expected rejection for %s", bad)
		}
	}
	httpsReq, _ := http.NewRequest("GET", "https://example.com/a", nil)
	httpReq, _ := http.NewRequest("GET", "http://example.com/b", nil)
	if err := FollowPublicRedirect(httpReq, []*http.Request{httpsReq}); err == nil {
		t.Fatal("expected HTTPS->HTTP redirect rejection")
	}
}
