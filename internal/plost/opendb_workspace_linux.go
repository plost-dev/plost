//go:build linux

package plost

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// The reporting process may have a very small Go heap target. Use at most
// one anonymous, pointer-free workspace, charged to the same memory cgroup
// as OpenDB. Never reserve this on a host with unknown or tight headroom.
const coldWorkspaceSize = 384 << 20

var coldInUse atomic.Bool

func coldHeadroom() bool { return reportHeadroom(2 << 30) }

func reportHeadroom(reserve uint64) bool {
	info, e := os.ReadFile("/proc/meminfo")
	if e != nil {
		return false
	}
	_, tail, ok := strings.Cut(string(info), "MemAvailable:")
	if !ok {
		return false
	}
	fields := strings.Fields(tail)
	if len(fields) < 2 || fields[1] != "kB" {
		return false
	}
	available, e := strconv.ParseUint(fields[0], 10, 64)
	if e != nil || available < 2<<20 {
		return false
	}
	group, e := os.ReadFile("/proc/self/cgroup")
	if e != nil {
		return false
	}
	path, ok := strings.CutPrefix(strings.TrimSpace(string(group)), "0::/")
	if !ok || strings.Contains(path, "..") {
		return false
	}
	const root = "/sys/fs/cgroup"
	for dir := filepath.Join(root, path); ; dir = filepath.Dir(dir) {
		maxBytes, err := os.ReadFile(filepath.Join(dir, "memory.max"))
		if dir == root && os.IsNotExist(err) {
			return true
		}
		if err != nil {
			return false
		}
		if v := strings.TrimSpace(string(maxBytes)); v != "max" {
			limit, err := strconv.ParseUint(v, 10, 64)
			if err != nil || limit < 3<<30 {
				return false
			}
			used, err := os.ReadFile(filepath.Join(dir, "memory.current"))
			if err != nil {
				return false
			}
			current, err := strconv.ParseUint(strings.TrimSpace(string(used)), 10, 64)
			if err != nil || reserve > limit || current > limit-reserve {
				return false
			}
		}
		if dir == root {
			return true
		}
	}
}
func coldWorkspace() ([]byte, func()) {
	return reportWorkspace(coldWorkspaceSize, 2<<30)
}

// All report engines share one anonymous workspace slot. The caller's
// reservation includes both the mapping and headroom for other work.
func reportWorkspace(size int, reserve uint64) ([]byte, func()) {
	if !coldInUse.CompareAndSwap(false, true) {
		return nil, nil
	}
	if reportHeadroom(reserve) {
		b, e := unix.Mmap(-1, 0, size, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_ANON|unix.MAP_PRIVATE)
		if e == nil {
			return b, func() { _ = unix.Munmap(b); coldInUse.Store(false) }
		}
	}
	coldInUse.Store(false)
	return nil, nil
}
