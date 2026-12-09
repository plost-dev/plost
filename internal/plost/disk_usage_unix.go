//go:build darwin || linux

package plost

import (
	"math"
	"syscall"
)

func diskUsage(dir string) (freeBytes, totalBytes int64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, 0
	}
	bsize := uint64(stat.Bsize)
	free := clampUint64Mul(uint64(stat.Bavail), bsize)
	total := clampUint64Mul(uint64(stat.Blocks), bsize)
	return free, total
}

func clampUint64Mul(a, b uint64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a > uint64(math.MaxInt64)/b {
		return math.MaxInt64
	}
	return int64(a * b)
}
