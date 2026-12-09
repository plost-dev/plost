//go:build !darwin && !linux

package plost

func diskUsage(_ string) (freeBytes, totalBytes int64) {
	return 0, 0
}
