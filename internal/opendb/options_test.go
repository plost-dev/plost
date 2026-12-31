package opendb

import (
	"math"
	"path/filepath"
	"runtime/debug"
	"testing"
	"unsafe"
)

func TestOpenOptionsLayoutAndAdaptiveBudgets(t *testing.T) {
	if unsafe.Sizeof(nativeOpenOptions{}) != 48 {
		t.Fatalf("nativeOpenOptions size = %d, want 48", unsafe.Sizeof(nativeOpenOptions{}))
	}

	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	cases := []struct {
		limit      int64
		wantPages  uint32
		wantCol    uint64
		wantStream uint64
		wantRows   uint64
		wantSpill  uint64
	}{
		{math.MaxInt64, 4096, 64 << 20, 128 << 20, 1_000_000, 512 << 20},
		{128 << 20, 1024, 16 << 20, 32 << 20, 200_000, 128 << 20},
		{256 << 20, 2048, 32 << 20, 64 << 20, 500_000, 256 << 20},
		{512 << 20, 4096, 64 << 20, 128 << 20, 1_000_000, 512 << 20},
		{1024 << 20, 4096, 64 << 20, 128 << 20, 1_000_000, 512 << 20},
	}

	for _, tc := range cases {
		debug.SetMemoryLimit(tc.limit)
		opts := defaultOpenOptions()
		if opts.StructSize != 48 {
			t.Fatalf("limit=%d StructSize=%d, want 48", tc.limit, opts.StructSize)
		}
		if opts.BusyTimeoutMs != 5000 {
			t.Fatalf("limit=%d BusyTimeoutMs=%d, want 5000", tc.limit, opts.BusyTimeoutMs)
		}
		if opts.CachePages != tc.wantPages || opts.ColumnCacheBytes != tc.wantCol {
			t.Fatalf("limit=%d got (%d, %d), want (%d, %d)", tc.limit, opts.CachePages, opts.ColumnCacheBytes, tc.wantPages, tc.wantCol)
		}
		mem, rows := streamMemoryLimits()
		if mem != tc.wantStream || rows != tc.wantRows {
			t.Fatalf("limit=%d stream got (%d, %d), want (%d, %d)", tc.limit, mem, rows, tc.wantStream, tc.wantRows)
		}
		if spill := streamSpillMaxBytes(); spill != tc.wantSpill {
			t.Fatalf("limit=%d spill=%d, want %d", tc.limit, spill, tc.wantSpill)
		}
	}
}

func TestCreateAndOpenWithAdaptiveOptions(t *testing.T) {
	lib := library(t)
	prev := debug.SetMemoryLimit(256 << 20)
	defer debug.SetMemoryLimit(prev)

	path := filepath.Join(t.TempDir(), "adaptive.odb")
	db, err := Create(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	if db.api.createWithOptions == nil || db.api.openWithOptions == nil {
		_ = db.Close()
		t.Fatal("expected native library to export odb_create_with_options and odb_open_with_options")
	}
	exec(t, db, "CREATE TABLE t(id INTEGER PRIMARY KEY, label TEXT NOT NULL)")
	exec(t, db, "INSERT INTO t VALUES(1, 'ok')")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(lib, path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	res, err := reopened.Execute("SELECT label FROM t WHERE id = 1")
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "ok" {
		t.Fatalf("unexpected select result: %+v, err=%v", res, err)
	}

	var streamed []string
	if err := reopened.Stream(t.Context(), "SELECT label FROM t WHERE id = 1", nil, func(batch Result) bool {
		for _, r := range batch.Rows {
			if s, ok := r[0].(string); ok {
				streamed = append(streamed, s)
			}
		}
		return true
	}); err != nil || len(streamed) != 1 || streamed[0] != "ok" {
		t.Fatalf("unexpected stream result: %+v, err=%v", streamed, err)
	}
}
