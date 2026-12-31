//go:build (darwin || linux) && (amd64 || arm64)

package opendb

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMissingReaderBudgetRefusesSQLBeforeOpen(t *testing.T) {
	dir := t.TempDir()
	lib, path := filepath.Join(dir, "old-library"), filepath.Join(dir, "untouched.odb")
	old := &api{}
	libraries.Lock()
	libraries.entries[lib] = old
	libraries.Unlock()
	defer func() { libraries.Lock(); delete(libraries.entries, lib); libraries.Unlock() }()
	for _, create := range []bool{false, true} {
		if db, e := OpenSQL(lib, path, create); db != nil || !errors.Is(e, errSnapshotBudget) {
			t.Fatalf("unexpected library acceptance: %v", e)
		}
	}
	if _, e := os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("database touched", e)
	}
	// Also fail closed if an offline handle is accidentally passed to SQL.
	if _, e := (&DB{api: old, handle: 1}).readSnapshot(32 << 20); !errors.Is(e, errSnapshotBudget) {
		t.Fatal(e)
	}
}

func TestPreviousLibraryWithoutSnapshotBudget(t *testing.T) {
	lib := os.Getenv("OPENDB_UNBUDGETED_TEST_LIBRARY")
	if lib == "" {
		t.Skip("requires a pre-budget OpenDB library")
	}
	path := filepath.Join(t.TempDir(), "old.odb")
	if _, err := OpenSQL(lib, path, true); !errors.Is(err, errSnapshotBudget) {
		t.Fatalf("unexpected ABI result: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected database creation", err)
	}
}
