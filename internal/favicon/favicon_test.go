package favicon

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><path fill="#5544cc" d="M0 0h32v32H0z"/></svg>`

func TestValidateAndCacheSaveLoad(t *testing.T) {
	img, err := ValidateImage([]byte(testSVG))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ValidateImage([]byte(`<svg viewBox="0 0 32 32"><script>alert(1)</script><path d="M0 0h32v32z"/></svg>`)); err == nil {
		t.Fatal("expected script SVG to be rejected")
	}

	called := ""
	c := NewCache(t.TempDir(), &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/svg+xml"}}, Body: io.NopCloser(strings.NewReader(testSVG)), Request: r}, nil
	})}, nil)
	c.SetSaved(func(host string) { called = host })

	saved, err := c.Save("example.com", img, "website-declaration")
	if err != nil {
		t.Fatal(err)
	}
	if called != "example.com" || saved.Digest == "" {
		t.Fatalf("unexpected saved result: called=%q %+v", called, saved)
	}
	loaded, status := c.Get(context.Background(), "example.com")
	if status != "hit" || loaded == nil || loaded.Digest != saved.Digest {
		t.Fatalf("expected cache hit matching digest, got status=%q loaded=%+v", status, loaded)
	}
	c.RemoveHost("example.com")
	if c.Load("example.com") != nil {
		t.Fatal("expected cached file removed")
	}
}
