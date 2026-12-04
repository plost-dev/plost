//go:build linux

package plost

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Never drops the host's caches. Only the explicitly retained synthetic fixture
// is eligible, after every native handle has closed and durable writes completed.
func coldSyntheticHeap(t *testing.T, path string) {
	t.Helper()
	root := filepath.Dir(filepath.Dir(path))
	if !strings.HasPrefix(filepath.Base(root), "plost-synthetic-scale-") {
		t.Fatal("cold cache gate requires retained synthetic fixture")
	}
	var meta struct {
		SyntheticOnly bool
		Native        string
	}
	b, err := os.ReadFile(filepath.Join(root, "synthetic-only.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &meta); err != nil || !meta.SyntheticOnly || meta.Native != path {
		t.Fatal("invalid cold synthetic fixture", err)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		t.Fatal("synthetic native path must be direct", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var stat unix.Stat_t
	if err = unix.Fstat(int(f.Fd()), &stat); err != nil || stat.Nlink != 1 {
		t.Fatal("synthetic cache gate requires an unshared file", err)
	}
	if err = unix.Fadvise(int(f.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
		t.Fatal(err)
	}
	t.Log("PASS synthetic-only native file-cache eviction; host and production caches untouched")
}
