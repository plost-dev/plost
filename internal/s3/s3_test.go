package s3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTargetAddressingAndSigning(t *testing.T) {
	c := &Client{Cfg: Config{Region: "eu-west-1", Bucket: "my-bucket"}}
	u, err := c.Target("b.enc", nil)
	if err != nil || u.String() != "https://my-bucket.s3.eu-west-1.amazonaws.com/b.enc" {
		t.Fatalf("unexpected AWS URL: %v %v", u, err)
	}
	c2 := &Client{Cfg: Config{Endpoint: "https://example.com", Bucket: "b"}}
	u2, err := c2.Target("", map[string]string{"prefix": "a b/é", "list-type": "2"})
	if err != nil || !strings.Contains(u2.RawQuery, "list-type=2") {
		t.Fatalf("unexpected custom endpoint URL: %v %v", u2, err)
	}

	req, _ := http.NewRequest("GET", u.String(), nil)
	SignRequest(req, EmptyPayload, "ak", "sk", "eu-west-1", time.Unix(1700000000, 0).UTC())
	if !strings.HasPrefix(req.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		t.Fatalf("missing SigV4 header: %q", req.Header.Get("Authorization"))
	}
}

func TestCloudFailureMessageAndList(t *testing.T) {
	if msg := CloudFailureMessage(&Error{Status: 403, Code: "AccessDenied"}); !strings.Contains(msg, "认证或权限失败") {
		t.Fatalf("unexpected 403 msg: %q", msg)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>k1.plb</Key><Size>42</Size></Contents></ListBucketResult>`))
	}))
	defer srv.Close()

	client := &Client{Cfg: Config{Endpoint: srv.URL, Bucket: "bk", AccessKey: "a", SecretKey: "b"}, HTTP: srv.Client(), Now: time.Now}
	objs, err := client.List(context.Background(), "", 0)
	if err != nil || len(objs) != 1 || objs[0].Key != "k1.plb" {
		t.Fatalf("list mismatch: %+v %v", objs, err)
	}
	if err := client.Put(context.Background(), "big", nil, MaxSinglePutBytes+1); !errors.Is(err, ErrBackupTooLarge) {
		t.Fatalf("expected ErrBackupTooLarge, got %v", err)
	}
}
