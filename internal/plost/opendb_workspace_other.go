//go:build !linux

package plost

func coldWorkspace() ([]byte, func()) { return nil, nil }

func reportWorkspace(int, uint64) ([]byte, func()) { return nil, nil }
