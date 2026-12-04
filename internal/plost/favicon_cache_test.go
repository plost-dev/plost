package plost

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const faviconTestSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><path fill="#5544cc" d="M0 0h32v32H0z"/><circle cx="16" cy="16" r="8" fill="white"/></svg>`
const faviconOtherSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><path fill="red" d="M0 0h32v32H0z"/><circle cx="16" cy="16" r="4" fill="black"/></svg>`

type faviconRoundTrip func(*http.Request) (*http.Response, error)

func (f faviconRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func offlineFaviconClient() *http.Client {
	return &http.Client{Transport: faviconRoundTrip(func(*http.Request) (*http.Response, error) { return nil, errors.New("network disabled in tests") })}
}

func faviconTestResponse(r *http.Request, status int, kind, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(body)), Request: r, ContentLength: int64(len(body))}
}

func newFaviconFixture(t *testing.T) *faviconCache {
	t.Helper()
	client := &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "favicon.la" || r.URL.Path == "/favicon.svg" {
			return faviconTestResponse(r, 200, "image/svg+xml", faviconTestSVG), nil
		}
		return faviconTestResponse(r, 200, "text/html", `<html><head><link rel="icon" href="/favicon.svg"></head></html>`), nil
	})}
	return newFaviconCache(t.TempDir(), client, nil)
}

func faviconPNG(t *testing.T, w, h int, transparent, solid bool) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	if !transparent {
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := color.NRGBA{R: 85, G: 68, B: 204, A: 255}
				if !solid && x >= w/4 && x < 3*w/4 && y >= h/4 && y < 3*h/4 {
					c = color.NRGBA{255, 255, 255, 255}
				}
				img.SetNRGBA(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFaviconImageValidation(t *testing.T) {
	valid := [][]byte{[]byte(faviconTestSVG), faviconPNG(t, 16, 16, false, false)}
	for _, data := range valid {
		if _, err := validateFaviconImage(data); err != nil {
			t.Fatalf("valid icon: %v", err)
		}
	}
	for _, data := range [][]byte{
		[]byte(`<html><body>challenge</body></html>`), []byte("not an image"), bytes.Repeat([]byte("x"), siteIconMax+1),
		faviconPNG(t, 1, 1, false, true), faviconPNG(t, 16, 16, true, false), faviconPNG(t, 16, 16, false, true),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" onload="alert(1)"><path d="M0 0h32v32z"/></svg>`),
		[]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><script>alert(1)</script><path d="M0 0h32v32z"/></svg>`),
		[]byte(`<svg viewBox="0 0 32 32"><use href="https://internal.test/x"/></svg>`),
		[]byte(`<svg viewBox="0 0 32 32"><path fill="url(https://internal.test/x)" d="M0 0h32v32z"/></svg>`),
		[]byte(`<!DOCTYPE svg [<!ENTITY x SYSTEM "file:///etc/passwd">]><svg viewBox="0 0 32 32"><path d="M0 0h32v32z"/></svg>`),
		[]byte(`<svg viewBox="0 0 32 32"><foreignObject/></svg>`), []byte(faviconTestSVG + faviconTestSVG),
	} {
		if _, err := validateFaviconImage(data); err == nil {
			t.Errorf("accepted invalid icon %.100q", data)
		}
	}
	clean, err := validateFaviconImage([]byte(strings.Replace(faviconTestSVG, "<path", `<title>untrusted metadata</title><path`, 1)))
	if err != nil || strings.Contains(string(clean.data), "untrusted") {
		t.Fatal("SVG metadata not removed")
	}
	if _, err := validateFaviconImage(clean.data); err != nil {
		t.Fatalf("sanitized SVG is invalid: %v", err)
	}
	withRole := strings.Replace(faviconTestSVG, "<svg ", `<svg role="img" aria-label="brand" class="icon" `, 1)
	if cleaned, err := validateFaviconImage([]byte(withRole)); err != nil || !sameFavicon(clean, cleaned) {
		t.Fatal("safe SVG accessibility metadata must not change image validation")
	}
	png := faviconPNG(t, 16, 16, false, false)
	ico := make([]byte, 22+len(png))
	copy(ico, []byte{0, 0, 1, 0, 1, 0, 16, 16})
	binary.LittleEndian.PutUint16(ico[10:12], 1)
	binary.LittleEndian.PutUint16(ico[12:14], 32)
	binary.LittleEndian.PutUint32(ico[14:18], uint32(len(png)))
	binary.LittleEndian.PutUint32(ico[18:22], 22)
	copy(ico[22:], png)
	if got, err := validateFaviconImage(ico); err != nil || got.kind != "image/x-icon" {
		t.Fatalf("PNG-backed ICO: %v", err)
	}
	ico[6] = 32
	if _, err := validateFaviconImage(ico); err == nil {
		t.Fatal("ICO dimension mismatch accepted")
	}
	dib := make([]byte, 40+8*24+8*4)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], 8)
	binary.LittleEndian.PutUint32(dib[8:12], 16)
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 24)
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			at := 40 + y*24 + x*3
			dib[at] = 200
			if x > 1 && x < 6 && y > 1 && y < 6 {
				dib[at+1] = 255
				dib[at+2] = 255
			}
		}
	}
	ico = make([]byte, 22+len(dib))
	copy(ico, []byte{0, 0, 1, 0, 1, 0, 8, 8})
	binary.LittleEndian.PutUint16(ico[10:12], 1)
	binary.LittleEndian.PutUint16(ico[12:14], 24)
	binary.LittleEndian.PutUint32(ico[14:18], uint32(len(dib)))
	binary.LittleEndian.PutUint32(ico[18:22], 22)
	copy(ico[22:], dib)
	if _, err := validateFaviconImage(ico); err != nil {
		t.Fatalf("DIB-backed ICO: %v", err)
	}
}

func TestFaviconColdRequestHonorsCancellation(t *testing.T) {
	c := newFaviconFixture(t)
	c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if icon, _ := c.get(ctx, "unit-cache.com"); icon != nil {
		t.Fatal("canceled request cached")
	}
	if time.Since(start) > time.Second {
		t.Fatal("request cancellation was ignored")
	}
}

func TestFaviconRefreshAPIRequiresAuthAndHonorsManualIcons(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "unit-cache.com")
	x.app.favicons = newFaviconFixture(t)
	path := "/api/sites/unit-cache.com/icon/refresh"
	x.call(t, "POST", path, nil, 200)
	old := x.app.favicons.load("unit-cache.com")
	if old == nil {
		t.Fatal("refresh did not persist verified image")
	}
	x.app.favicons.client = offlineFaviconClient()
	x.call(t, "POST", path, nil, 502)
	if got := x.app.favicons.load("unit-cache.com"); got == nil || got.Digest != old.Digest || !got.VerifiedAt.Equal(old.VerifiedAt) {
		t.Fatal("failed refresh discarded the previous icon")
	}
	if _, err := x.app.db.Exec("INSERT INTO site_icons(site_id,type,data,updated_at) SELECT id,?,?,? FROM sites WHERE domain=?", "image/png", faviconPNG(t, 8, 8, false, false), unixNow(), "unit-cache.com"); err != nil {
		t.Fatal(err)
	}
	x.call(t, "POST", path, nil, 409)
	request, _ := http.NewRequest("POST", x.server.URL+path, nil)
	request.Header.Set("Origin", x.server.URL)
	request.Header.Set("X-Plost-Request", "1")
	response, err := (&http.Client{}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatalf("anonymous refresh status: %d", response.StatusCode)
	}
}

func TestFaviconCacheVerificationPersistenceAndETag(t *testing.T) {
	c := newFaviconFixture(t)
	icon, status := c.get(context.Background(), "unit-cache.com")
	if icon == nil || status != "miss" || icon.Verification != "favicon.la-matched" {
		t.Fatalf("cold verified icon: %v %s", icon, status)
	}
	fresh := newFaviconCache(strings.TrimSuffix(c.dir, "/favicon-cache"), offlineFaviconClient(), nil)
	if got, status := fresh.get(context.Background(), "unit-cache.com"); got == nil || status != "hit" || got.Digest != icon.Digest {
		t.Fatal("cache did not survive a new instance")
	}
	a := &App{favicons: fresh}
	request := httptest.NewRequest("GET", "/favicon/sources/unit-cache.com", nil)
	request.SetPathValue("name", "unit-cache.com")
	rec := httptest.NewRecorder()
	a.faviconSource(rec, request)
	if rec.Code != 200 || rec.Header().Get("Location") != "" || rec.Header().Get("X-Plost-Icon-Cache") != "hit" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("cached icon not served locally")
	}
	request.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	rec = httptest.NewRecorder()
	a.faviconSource(rec, request)
	if rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatal("conditional cached response failed")
	}
}

func TestFaviconCacheRejectsUnverifiedAndPreservesStale(t *testing.T) {
	for _, failure := range []string{"status", "html", "invalid", "website", "timeout"} {
		t.Run(failure, func(t *testing.T) {
			c := newFaviconFixture(t)
			image, _ := validateFaviconImage([]byte(faviconTestSVG))
			old, err := c.save("unit-cache.com", image, "favicon.la-matched")
			if err != nil {
				t.Fatal(err)
			}
			old.VerifiedAt = time.Now().Add(-8 * 24 * time.Hour)
			raw, _ := json.Marshal(old)
			if err = os.WriteFile(c.path(old.Host), raw, 0600); err != nil {
				t.Fatal(err)
			}
			original, _ := os.ReadFile(c.path(old.Host))
			c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
				if failure == "timeout" {
					return nil, context.DeadlineExceeded
				}
				if failure == "status" {
					return faviconTestResponse(r, 503, "image/png", "unavailable"), nil
				}
				if failure == "html" {
					return faviconTestResponse(r, 200, "image/png", "<html>not an image</html>"), nil
				}
				if failure == "invalid" {
					return faviconTestResponse(r, 200, "image/png", "bad"), nil
				}
				if r.URL.Host != "favicon.la" {
					return faviconTestResponse(r, 403, "text/html", "blocked"), nil
				}
				return faviconTestResponse(r, 200, "image/svg+xml", faviconTestSVG), nil
			})}
			done := make(chan struct{})
			c.start = func(fn func(context.Context)) bool {
				go func() { defer close(done); fn(context.Background()) }()
				return true
			}
			if got, status := c.get(context.Background(), old.Host); got == nil || got.Digest != old.Digest || status != "stale" {
				t.Fatal("old icon not returned immediately")
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("refresh did not complete")
			}
			after, _ := os.ReadFile(c.path(old.Host))
			if !bytes.Equal(original, after) {
				t.Fatal("failed verification overwrote the old icon")
			}
			if got, _ := c.get(context.Background(), "cold-cache.com"); got != nil {
				t.Fatal("failed cold icon was cached")
			}
			if _, err := os.Stat(c.path("cold-cache.com")); !os.IsNotExist(err) {
				t.Fatal("failed fetch persisted an entry")
			}
		})
	}
}

func TestFaviconCacheUsesWebsiteDeclarationInsteadOfWrongProviderIcon(t *testing.T) {
	c := newFaviconFixture(t)
	c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "favicon.la" {
			return faviconTestResponse(r, 200, "image/svg+xml", faviconOtherSVG), nil
		}
		if r.URL.Path == "/favicon.svg" {
			return faviconTestResponse(r, 200, "image/svg+xml", faviconTestSVG), nil
		}
		return faviconTestResponse(r, 200, "text/html", `<link rel="icon" href="/favicon.svg">`), nil
	})}
	icon, _ := c.get(context.Background(), "unit-cache.com")
	expected, _ := validateFaviconImage([]byte(faviconTestSVG))
	if icon == nil || icon.Verification != "website-declaration" || !bytes.Equal(icon.Data, expected.data) {
		t.Fatal("wrong provider icon replaced the website's actual icon")
	}
}

func TestFaviconCacheCoalescesColdRequests(t *testing.T) {
	c := newFaviconFixture(t)
	original := c.client.Transport
	var requests atomic.Int32
	gate := make(chan struct{})
	entered := make(chan struct{}, 1)
	c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "favicon.la" {
			requests.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			<-gate
		}
		return original.RoundTrip(r)
	})}
	var group sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if icon, _ := c.get(context.Background(), "unit-cache.com"); icon != nil {
				successes.Add(1)
			}
		}()
	}
	<-entered
	close(gate)
	group.Wait()
	if requests.Load() != 1 || successes.Load() != 20 {
		t.Fatalf("duplicate requests: %d; successes: %d", requests.Load(), successes.Load())
	}
}

func TestFaviconCacheQueuesDifferentColdIcons(t *testing.T) {
	c := newFaviconFixture(t)
	original := c.client.Transport
	gate := make(chan struct{})
	entered := make(chan struct{}, 8)
	var active, peak atomic.Int32
	c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "favicon.la" {
			n := active.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			entered <- struct{}{}
			select {
			case <-gate:
			case <-r.Context().Done():
				active.Add(-1)
				return nil, r.Context().Err()
			}
			active.Add(-1)
		}
		return original.RoundTrip(r)
	})}
	var wg sync.WaitGroup
	var successes atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if icon, _ := c.get(context.Background(), fmt.Sprintf("queue-%d.unitcache.com", i)); icon != nil {
				successes.Add(1)
			}
		}(i)
	}
	for i := 0; i < 4; i++ {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			close(gate)
			t.Fatal("workers not started")
		}
	}
	close(gate)
	wg.Wait()
	if peak.Load() > 4 || successes.Load() != 8 {
		t.Fatalf("peak workers %d; icons loaded %d", peak.Load(), successes.Load())
	}
}

func TestFaviconCacheBlocksUnsafeAndUnrelatedRedirects(t *testing.T) {
	for _, target := range []string{"http://127.0.0.1/private", "https://unrelated-cache.com/"} {
		t.Run(target, func(t *testing.T) {
			c := newFaviconFixture(t)
			var unsafe atomic.Int32
			c.client = &http.Client{Transport: faviconRoundTrip(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "favicon.la" {
					return faviconTestResponse(r, 200, "image/svg+xml", faviconTestSVG), nil
				}
				if r.URL.Host != "unit-cache.com" {
					unsafe.Add(1)
				}
				resp := faviconTestResponse(r, 302, "text/html", "")
				resp.Header.Set("Location", target)
				return resp, nil
			})}
			if icon, _ := c.get(context.Background(), "unit-cache.com"); icon != nil {
				t.Fatal("unsafe website accepted")
			}
			if unsafe.Load() != 0 {
				t.Fatal("unsafe redirect was requested")
			}
		})
	}
}

func TestFaviconCacheManualUploadWinsAndIsNeverChanged(t *testing.T) {
	x := newTestApp(t)
	x.setup(t)
	x.addSite(t, "unit-cache.com")
	image, _ := validateFaviconImage([]byte(faviconTestSVG))
	cached, err := x.app.favicons.save("unit-cache.com", image, "favicon.la-matched")
	if err != nil {
		t.Fatal(err)
	}
	manual := faviconPNG(t, 16, 16, false, false)
	req, _ := http.NewRequest("PUT", x.server.URL+"/api/sites/unit-cache.com/icon", bytes.NewReader(manual))
	req.Header.Set("Origin", x.server.URL)
	req.Header.Set("X-Plost-Request", "1")
	resp, err := x.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.Status)
	}
	resp, err = x.client.Get(x.server.URL + "/favicon/sources/unit-cache.com")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(got, manual) || resp.Header.Get("X-Plost-Icon-Cache") != "" {
		t.Fatal("automatic icon overrode manual upload")
	}
	if x.app.favicons.load("unit-cache.com").Digest != cached.Digest {
		t.Fatal("manual upload modified automatic cache")
	}
	x.call(t, "DELETE", "/api/sites/unit-cache.com/icon", nil, 200)
	resp, err = x.client.Get(x.server.URL + "/favicon/sources/unit-cache.com")
	if err != nil {
		t.Fatal(err)
	}
	got, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(got, cached.Data) {
		t.Fatal("removing manual icon did not restore verified cache")
	}
}
