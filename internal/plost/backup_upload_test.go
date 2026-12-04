package plost

import (
	"bytes"
	"context"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBackupUploadRejectsMalformedFieldsAndCleansFiles(t *testing.T) {
	for _, kind := range []string{"duplicate", "large", "unknown", "two-files", "truncated"} {
		t.Run(kind, func(t *testing.T) {
			x := newTestApp(t)
			x.setup(t)
			var body bytes.Buffer
			mw := multipart.NewWriter(&body)
			file, _ := mw.CreateFormFile("file", "fixture.plostbk")
			file.Write([]byte("not a valid backup"))
			switch kind {
			case "duplicate":
				mw.WriteField("password", testBackupPassword)
				mw.WriteField("password", testBackupPassword)
			case "large":
				mw.WriteField("password", strings.Repeat("x", 4097))
			case "unknown":
				mw.WriteField("unexpected", "value")
			case "two-files":
				f, _ := mw.CreateFormFile("file", "second.plostbk")
				f.Write([]byte("second"))
			case "truncated":
			}
			if kind != "truncated" {
				mw.Close()
			}
			req, _ := http.NewRequest("POST", x.server.URL+"/api/backup/validate", &body)
			req.Header.Set("Content-Type", mw.FormDataContentType())
			req.Header.Set("X-Plost-Request", "1")
			res, err := x.client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode != 400 {
				t.Fatalf("got %d", res.StatusCode)
			}
			paths, _ := filepath.Glob(filepath.Join(x.app.cfg.DataDir, ".backup-upload-*"))
			if len(paths) != 0 {
				t.Fatal("failed upload left temporary files")
			}
			x.call(t, "GET", "/api/sites", nil, 200)
		})
	}
}

func TestBackupDiskGuardStopsBeforeWritingAndExplainsFailure(t *testing.T) {
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "temp"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	w := &backupSpaceWriter{file: f, dir: dir, reserve: math.MaxInt64 - (16 << 20)}
	_, err = w.Write([]byte("must not be written"))
	if err == nil {
		t.Fatal("unavailable space accepted")
	}
	info, _ := f.Stat()
	if info.Size() != 0 {
		t.Fatal("disk guard wrote before checking")
	}
	r := httptest.NewRecorder()
	writeError(r, err)
	if r.Code != 400 || !strings.Contains(r.Body.String(), "磁盘空间不足") {
		t.Fatal("missing actionable space error")
	}
	if err := requireBackupSpace(dir, -1); err == nil {
		t.Fatal("invalid size accepted")
	}
	if backupEncryptedSize(math.MaxInt64) != math.MaxInt64 {
		t.Fatal("encrypted size overflowed")
	}
}

func TestBackupContextReaderCancelsBeforeReading(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	input := bytes.NewReader([]byte("unread"))
	_, err := (backupContextReader{ctx, input}).Read(make([]byte, 1))
	if err != context.Canceled || input.Len() != 6 {
		t.Fatal("cancelled transfer read data")
	}
}
