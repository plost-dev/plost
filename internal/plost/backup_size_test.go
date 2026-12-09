package plost

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type stoppedBackupWriter struct {
	*httptest.ResponseRecorder
	err error
}

func (w stoppedBackupWriter) Write([]byte) (int, error) { return 0, w.err }

func TestBackupDownloadAllowsLargeSnapshotsWithoutReadingIntoMemory(t *testing.T) {
	for _, size := range []int64{1 << 30, (1 << 30) + 1, 4 << 30, 64 << 30} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f, err := os.Create(filepath.Join(t.TempDir(), "snapshot.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := f.Truncate(size); err != nil {
				t.Fatal(err)
			}
			stop := errors.New("stop after download starts")
			w := stoppedBackupWriter{httptest.NewRecorder(), stop}
			if err := streamBackupDownload(w, f, f, testBackupPassword); !errors.Is(err, stop) {
				t.Fatalf("large snapshot blocked: %v", err)
			}
			if w.Header().Get("Content-Disposition") == "" {
				t.Fatal("download did not start")
			}
			if offset, err := f.Seek(0, io.SeekCurrent); err != nil || offset != 0 {
				t.Fatal("sparse snapshot unexpectedly read")
			}
		})
	}
}

func TestBackupDownloadFrameBoundariesRemainRestorable(t *testing.T) {
	for _, size := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			payload := bytes.Repeat([]byte{0x5a}, size)
			path := filepath.Join(t.TempDir(), "snapshot.db")
			if err := os.WriteFile(path, payload, 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			w := httptest.NewRecorder()
			if err := streamBackupDownload(w, f, f, testBackupPassword); err != nil {
				t.Fatal(err)
			}
			frames := (size+chunkSize-1)/chunkSize + 1
			if w.Body.Len() != size+28+frames*20 {
				t.Fatal("encrypted size does not match the upload allowance's frame calculation")
			}
			if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("Content-Disposition") == "" {
				t.Fatal("valid snapshot was not returned as a download")
			}
			var restored bytes.Buffer
			if err := decryptBackup(&restored, bytes.NewReader(w.Body.Bytes()), testBackupPassword); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(restored.Bytes(), payload) {
				t.Fatal("downloaded backup did not round-trip")
			}
		})
	}
}

func TestBackupEncryptedSizeAccountsForAllFrames(t *testing.T) {
	for _, size := range []int64{0, 1, chunkSize, chunkSize + 1, 1 << 30, 4 << 30} {
		expected := size + 28 + ((size+chunkSize-1)/chunkSize+1)*20
		if got := backupEncryptedSize(size); got != expected {
			t.Fatalf("size %d: got %d want %d", size, got, expected)
		}
	}
}
