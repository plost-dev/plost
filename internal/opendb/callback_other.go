//go:build !((darwin || linux) && (amd64 || arm64))

package opendb

func newStreamCallback(func(uintptr, uintptr) uintptr) uintptr {
	panic("unsupported OpenDB callback platform")
}
