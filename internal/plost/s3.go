package plost

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"syscall"
	"time"

	"github.com/plost-dev/plost/internal/netguard"
	"github.com/plost-dev/plost/internal/s3"
)

var errNotPublic = netguard.ErrNotPublic

func isPublicAddress(ip netip.Addr) bool { return netguard.IsPublicAddress(ip) }

func outboundGuard(allow []netip.Prefix) func(network, address string, c syscall.RawConn) error {
	return netguard.Control(allow)
}

const (
	maxS3SinglePutBytes    = s3.MaxSinglePutBytes
	emptyPayload           = s3.EmptyPayload
	errCloudBackupTooLarge = safeError("云存储单次上传最多支持 5 GB 备份文件，本地备份不受此限制")
)

type (
	s3Error  = s3.Error
	s3Object = s3.Object
)

type s3Client struct {
	cfg  cloudSettings
	http *http.Client
	now  func() time.Time
}

func newS3Client(cfg cloudSettings, allow []netip.Prefix) *s3Client {
	inner := s3.NewClient(s3.Config(cfg), allow)
	return &s3Client{cfg: cfg, http: inner.HTTP, now: inner.Now}
}

func (c *s3Client) client() *s3.Client {
	now := c.now
	if now == nil {
		now = time.Now
	}
	return &s3.Client{Cfg: s3.Config(c.cfg), HTTP: c.http, Now: now}
}

func (c *s3Client) target(key string, query map[string]string) (*url.URL, error) {
	return c.client().Target(key, query)
}

func (c *s3Client) list(ctx context.Context, prefix string, max int) ([]s3Object, error) {
	return c.client().List(ctx, prefix, max)
}

func (c *s3Client) put(ctx context.Context, key string, f *os.File, size int64) error {
	if err := c.client().Put(ctx, key, f, size); err != nil {
		if errors.Is(err, s3.ErrBackupTooLarge) {
			return errCloudBackupTooLarge
		}
		return err
	}
	return nil
}

func (c *s3Client) get(ctx context.Context, key string) (io.ReadCloser, error) {
	return c.client().Get(ctx, key)
}

func signRequest(req *http.Request, payloadHash, access, secret, region string, now time.Time) {
	s3.SignRequest(req, payloadHash, access, secret, region, now)
}

func cloudFailureMessage(err error) string {
	if errors.Is(err, errCloudBackupTooLarge) {
		return string(errCloudBackupTooLarge)
	}
	return s3.CloudFailureMessage(err)
}
