//go:build (!darwin && !linux) || (!amd64 && !arm64)

package opendb

import "errors"

func load(string) (*api, error) {
	return nil, errors.New("OpenDB native integration requires Linux/macOS on amd64/arm64")
}
