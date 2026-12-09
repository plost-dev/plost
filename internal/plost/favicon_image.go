package plost

import "github.com/plost-dev/plost/internal/favicon"

var errFaviconImage = favicon.ErrImage

type faviconImage = favicon.Image

func faviconDigest(data []byte) string { return favicon.Digest(data) }

func validateFaviconImage(data []byte) (faviconImage, error) { return favicon.ValidateImage(data) }

func sameFavicon(a, b faviconImage) bool { return favicon.Same(a, b) }
