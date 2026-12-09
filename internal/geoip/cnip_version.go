package geoip

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"sync"
	"time"
)

const (
	// CNIPVersionURL publishes the active ip2region release metadata at api.cnip.io.
	CNIPVersionURL  = "https://api.cnip.io/ip2region/version.json"
	cnipVersionKeep = 6 * time.Hour
	cnipVersionMiss = 10 * time.Minute
)

var cnipVersionForm = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

// CNIPRelease describes the ip2region release date and deployment timestamp reported by cnip.io.
type CNIPRelease struct {
	Version   string `json:"version"`
	UpdatedAt int64  `json:"updatedAt"`
}

// CNIPVersion caches the remote ip2region release metadata with background staleness refresh.
type CNIPVersion struct {
	url     string
	client  *http.Client
	mu      sync.Mutex
	value   *CNIPRelease
	until   time.Time
	loading bool
}

// NewCNIPVersion constructs a CNIPVersion tracker targeting url via client.
func NewCNIPVersion(url string, client *http.Client) *CNIPVersion {
	return &CNIPVersion{url: url, client: client}
}

// ResetExpiry clears the cache freshness timestamp so the next Get fetches again.
func (c *CNIPVersion) ResetExpiry() {
	c.mu.Lock()
	c.until = time.Time{}
	c.mu.Unlock()
}

// Get returns cached release info, refreshing asynchronously when stale or synchronously on cold start.
func (c *CNIPVersion) Get(ctx context.Context) *CNIPRelease {
	c.mu.Lock()
	value, fresh := c.value, time.Now().Before(c.until)
	if fresh || c.loading {
		c.mu.Unlock()
		return value
	}
	c.loading = true
	c.mu.Unlock()
	if value != nil {
		go c.refresh(context.WithoutCancel(ctx))
		return value
	}
	return c.refresh(ctx)
}

func (c *CNIPVersion) refresh(ctx context.Context) *CNIPRelease {
	got := c.fetch(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loading = false
	if got != nil {
		c.value, c.until = got, time.Now().Add(cnipVersionKeep)
	} else {
		c.until = time.Now().Add(cnipVersionMiss)
	}
	return c.value
}

func (c *CNIPVersion) fetch(ctx context.Context) *CNIPRelease {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return nil
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var doc CNIPRelease
	if json.NewDecoder(io.LimitReader(resp.Body, 8<<10)).Decode(&doc) != nil || !cnipVersionForm.MatchString(doc.Version) || doc.UpdatedAt <= 0 {
		return nil
	}
	return &doc
}
