package plost

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEncryptFileCancellationRemovesPartialBackup(t *testing.T) {
	dir := t.TempDir()
	source, target := filepath.Join(dir, "synthetic.db"), filepath.Join(dir, "backup.part")
	f, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	// Sparse input exercises the large-file path without holding or writing a large fixture.
	if err := f.Truncate((1 << 30) + chunkSize); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- encryptFile(ctx, source, target, testBackupPassword) }()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	started := false
	for !started {
		select {
		case err := <-done:
			t.Fatalf("encryption finished before cancellation: %v", err)
		case <-timeout.C:
			cancel()
			<-done
			t.Fatal("encryption did not begin")
		case <-ticker.C:
			if info, err := os.Stat(target); err == nil && info.Size() > chunkSize {
				started = true
			}
		}
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("large-file encryption did not stop after cancellation")
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancelled encryption left its partial backup: %v", err)
	}
	if info, err := os.Stat(source); err != nil || info.Size() != (1<<30)+chunkSize {
		t.Fatal("cancellation changed the source")
	}
}

func TestEncryptFileAlreadyCancelledDoesNotOpenFiles(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	target := filepath.Join(t.TempDir(), "backup.part")
	if err := encryptFile(ctx, "does-not-exist", target, testBackupPassword); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before file access, got %v", err)
	}
	if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a cancelled job created a file")
	}
}

func sparseScheduledBackup(t *testing.T) (*App, string, int64) {
	t.Helper()
	a := &App{cfg: Config{DataDir: t.TempDir()}}
	if err := os.MkdirAll(a.scheduledDir(), 0700); err != nil {
		t.Fatal(err)
	}
	name := "plost-go-20261107T000000Z-1234abcd.plostbk"
	f, err := os.Create(filepath.Join(a.scheduledDir(), name))
	if err != nil {
		t.Fatal(err)
	}
	const size = (1 << 30) + 31
	if _, err := f.WriteString("synthetic backup"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Truncate(size); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()
	return a, name, size
}

type backupCancelWriter struct {
	headers http.Header
	cancel  context.CancelFunc
	written int64
}

func (w *backupCancelWriter) Header() http.Header { return w.headers }
func (w *backupCancelWriter) WriteHeader(int)     {}
func (w *backupCancelWriter) Write(p []byte) (int, error) {
	w.written += int64(len(p))
	w.cancel()
	return len(p), nil
}

func TestLocalBackupLargeDownloadStreamsAndCancels(t *testing.T) {
	a, name, size := sparseScheduledBackup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest(http.MethodGet, "/api/backup/local/"+name, nil).WithContext(ctx)
	r.SetPathValue("name", name)
	w := &backupCancelWriter{headers: make(http.Header), cancel: cancel}
	if err := a.localDownload(w, r); err != nil {
		t.Fatal(err)
	}
	if w.Header().Get("Content-Length") != strconv.FormatInt(size, 10) {
		t.Fatal("large local download was truncated to the old limit")
	}
	if w.written == 0 || w.written > 64<<10 {
		t.Fatalf("download ignored cancellation or buffered the whole file: %d bytes", w.written)
	}
}

func TestLocalBackupLargeSourceCancelsBetweenReads(t *testing.T) {
	a, name, _ := sparseScheduledBackup(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	source, err := a.openBackupSource(ctx, "local:"+name)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	buf := make([]byte, 32)
	if n, err := source.Read(buf); err != nil || n == 0 {
		t.Fatalf("reading large source: %d %v", n, err)
	}
	cancel()
	if _, err := source.Read(buf); !errors.Is(err, context.Canceled) {
		t.Fatalf("source ignored cancellation: %v", err)
	}
}

type backupJobTransport func(*http.Request) (*http.Response, error)

func (f backupJobTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestScheduledBackupUploadPreservesJobDeadline(t *testing.T) {
	for _, bounded := range []bool{false, true} {
		t.Run(strconv.FormatBool(bounded), func(t *testing.T) {
			x := newTestApp(t)
			x.enablePlugins(t, "cloud")
			x.envBackupKeys()
			ctx := context.Background()
			if bounded {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 4*time.Hour)
				defer cancel()
			}
			deadline, hasDeadline := ctx.Deadline()
			settings := backupSettings{
				cloudSettings: cloudSettings{Provider: "s3", Region: "us-east-1", Bucket: fakeBucket},
				CloudEnabled:  true, Keep: 1, Schedule: "off",
			}
			if err := x.app.saveSettings(ctx, settings); err != nil {
				t.Fatal(err)
			}
			requests := 0
			x.app.newCloud = func(c cloudSettings) *s3Client {
				return &s3Client{cfg: c, now: time.Now, http: &http.Client{Transport: backupJobTransport(func(r *http.Request) (*http.Response, error) {
					requests++
					gotDeadline, gotBounded := r.Context().Deadline()
					if gotBounded != hasDeadline || !gotDeadline.Equal(deadline) {
						t.Error("cloud upload imposed its own total transfer deadline")
					}
					defer r.Body.Close()
					if n, err := io.Copy(io.Discard, r.Body); err != nil || n == 0 {
						t.Fatalf("upload stream: %d bytes, %v", n, err)
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header), Request: r}, nil
				})}}
			}
			if _, err := x.app.writeBackup(ctx, "test"); err != nil {
				t.Fatal(err)
			}
			if requests != 1 {
				t.Fatalf("expected one streamed upload, got %d", requests)
			}
		})
	}
}
