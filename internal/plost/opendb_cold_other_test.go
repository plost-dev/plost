//go:build !linux

package plost

import "testing"

func coldSyntheticHeap(t *testing.T, path string) {
	t.Helper()
	t.Fatal("explicit synthetic file-cache eviction gate requires Linux")
}
