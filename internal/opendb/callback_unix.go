//go:build (darwin || linux) && (amd64 || arm64)

package opendb

import "github.com/ebitengine/purego"

func newStreamCallback(fn func(uintptr, uintptr) uintptr) uintptr { return purego.NewCallback(fn) }
