package plost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type largeBackupRoundTripper func(*http.Request) (*http.Response, error)

func (fn largeBackupRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return fn(r)
}

func sparseCloudBackup(t *testing.T, size int64) *os.File {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "backup.plostbk"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestS3SinglePutLargeFileBoundaryStreamsFromDisk(t *testing.T) {
	for _, size := range []int64{1<<30 + 1, 1_180_000_000, maxS3SinglePutBytes - 1, maxS3SinglePutBytes, maxS3SinglePutBytes + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f := sparseCloudBackup(t, size)
			called := false
			client := newS3Client(cloudSettings{Bucket: "test-backups", Region: "us-east-1"}, nil)
			client.http.Transport = largeBackupRoundTripper(func(r *http.Request) (*http.Response, error) {
				called = true
				defer r.Body.Close()
				if r.ContentLength != size {
					t.Fatalf("content length = %d, want %d", r.ContentLength, size)
				}
				if r.Body != f {
					t.Fatal("upload body is not the original disk file")
				}
				if offset, err := f.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
					t.Fatalf("file was read before sending: offset=%d, err=%v", offset, err)
				}
				// Consume one byte only: testing the 5 GB boundary never allocates or reads 5 GB.
				if _, err := io.ReadFull(r.Body, make([]byte, 1)); err != nil {
					t.Fatal(err)
				}
				if offset, err := f.Seek(0, io.SeekCurrent); err != nil || offset != 1 {
					t.Fatalf("stream did not advance incrementally: offset=%d, err=%v", offset, err)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			err := client.put(context.Background(), "backup.plostbk", f, size)
			if size > maxS3SinglePutBytes {
				if called {
					t.Fatal("oversized upload reached the transport")
				}
				if !errors.Is(err, errCloudBackupTooLarge) {
					t.Fatalf("oversized upload error = %v", err)
				}
				var safe safeError
				if !errors.As(err, &safe) {
					t.Fatal("oversized upload error is not safe to display")
				}
				if offset, err := f.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
					t.Fatalf("rejected file was read: offset=%d, err=%v", offset, err)
				}
			} else if err != nil || !called {
				t.Fatalf("allowed upload: sent=%v, err=%v", called, err)
			}
		})
	}
}

func TestS3LargeTransfersHaveNoClientTotalTimeout(t *testing.T) {
	client := newS3Client(cloudSettings{}, nil)
	if client.http.Timeout != 0 {
		t.Fatalf("client timeout = %v; transfer lifetime must use the caller context", client.http.Timeout)
	}
}

func TestS3PutLargeStreamHonorsCancellation(t *testing.T) {
	started := make(chan error, 1)
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := io.ReadFull(r.Body, make([]byte, 1))
		started <- err
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	client := newS3Client(cloudSettings{Endpoint: srv.URL, Bucket: "test-backups"}, nil)
	client.http = srv.Client()
	f := sparseCloudBackup(t, 1<<30+1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.put(ctx, "backup.plostbk", f, 1<<30+1) }()
	select {
	case err := <-started:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not start streaming")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled upload error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload did not stop after cancellation")
	}
}

func TestS3GetStreamHonorsCancellation(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "start")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	client := newS3Client(cloudSettings{Endpoint: srv.URL, Bucket: "test-backups"}, nil)
	client.http = srv.Client()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type openedStream struct {
		body io.ReadCloser
		err  error
	}
	opened := make(chan openedStream, 1)
	go func() {
		body, err := client.get(ctx, "backup.plostbk")
		opened <- openedStream{body, err}
	}()
	var body io.ReadCloser
	select {
	case stream := <-opened:
		if stream.err != nil {
			t.Fatal(stream.err)
		}
		body = stream.body
	case <-time.After(5 * time.Second):
		t.Fatal("download buffered the body instead of returning a stream")
	}
	defer body.Close()
	if _, err := io.ReadFull(body, make([]byte, len("start"))); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, body)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled download error = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("download did not stop after cancellation")
	}
}

func TestS3OversizeProviderErrorsAreSafe(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		code   string
	}{
		{"status", http.StatusRequestEntityTooLarge, ""},
		{"code", http.StatusBadRequest, "EntityTooLarge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newS3Client(cloudSettings{Bucket: "test-backups", Region: "us-east-1"}, nil)
			client.http.Transport = largeBackupRoundTripper(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				body := fmt.Sprintf("<Error><Code>%s</Code><Message>private-provider-details</Message></Error>", tc.code)
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			err := client.put(context.Background(), "backup.plostbk", sparseCloudBackup(t, 1), 1)
			if err == nil {
				t.Fatal("provider rejection was accepted")
			}
			if got := cloudFailureMessage(err); got != string(errCloudBackupTooLarge) {
				t.Fatalf("unsafe or incorrect cloud error = %q", got)
			}
			if strings.Contains(err.Error(), "private-provider-details") {
				t.Fatal("provider body leaked into the error")
			}
		})
	}
	if got := cloudFailureMessage(fmt.Errorf("upload failed: %w", errCloudBackupTooLarge)); got != string(errCloudBackupTooLarge) {
		t.Fatalf("wrapped local size error = %q", got)
	}
}
