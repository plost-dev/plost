package plost

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

var errFaviconImage = errors.New("invalid favicon image")

type faviconImage struct {
	data      []byte
	kind      string
	signature string
	pixels    []color.NRGBA
}

func faviconDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func validateFaviconImage(data []byte) (faviconImage, error) {
	if len(data) == 0 || len(data) > siteIconMax {
		return faviconImage{}, errFaviconImage
	}
	trimmed := bytes.TrimSpace(data)
	if bytes.HasPrefix(trimmed, []byte("<")) {
		return validateFaviconSVG(trimmed)
	}
	var img image.Image
	var format string
	var err error
	if len(data) >= 6 && bytes.Equal(data[:4], []byte{0, 0, 1, 0}) {
		img, err = decodeFaviconICO(data)
		format = "ico"
	} else {
		var cfg image.Config
		cfg, format, err = image.DecodeConfig(bytes.NewReader(data))
		if err == nil && faviconRasterSize(cfg.Width, cfg.Height) {
			img, _, err = image.Decode(bytes.NewReader(data))
		} else {
			return faviconImage{}, errFaviconImage
		}
	}
	kinds := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp", "ico": "image/x-icon"}
	if err != nil || img == nil || kinds[format] == "" {
		return faviconImage{}, errFaviconImage
	}
	b := img.Bounds()
	if !faviconRasterSize(b.Dx(), b.Dy()) {
		return faviconImage{}, errFaviconImage
	}
	// An empty/solid image is usually a tracking pixel or the upstream's generic fallback.
	var first color.NRGBA
	visible, different := false, false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if x == b.Min.X && y == b.Min.Y {
				first = c
			}
			if c.A > 0 {
				visible = true
			}
			if c != first {
				different = true
			}
		}
	}
	if !visible || !different {
		return faviconImage{}, errFaviconImage
	}
	pixels := make([]color.NRGBA, 32*32)
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			pixels[y*32+x] = color.NRGBAModel.Convert(img.At(b.Min.X+(2*x+1)*b.Dx()/64, b.Min.Y+(2*y+1)*b.Dy()/64)).(color.NRGBA)
		}
	}
	return faviconImage{data: data, kind: kinds[format], signature: faviconDigest(data), pixels: pixels}, nil
}

func faviconRasterSize(w, h int) bool {
	return w >= 4 && h >= 4 && w <= 1024 && h <= 1024 && w*h <= 1024*1024 && w <= h*4 && h <= w*4
}

// ICO directories may wrap PNG or uncompressed Windows DIB images. Decode the actual payload,
// including the transparency mask, instead of trusting only an ICO magic number.
func decodeFaviconICO(data []byte) (image.Image, error) {
	if len(data) < 6 {
		return nil, errFaviconImage
	}
	n := int(binary.LittleEndian.Uint16(data[4:6]))
	if n < 1 || n > 64 || len(data) < 6+16*n {
		return nil, errFaviconImage
	}
	for i := 0; i < n; i++ {
		entry := data[6+16*i : 6+16*(i+1)]
		w, h := int(entry[0]), int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size, offset := uint64(binary.LittleEndian.Uint32(entry[8:12])), uint64(binary.LittleEndian.Uint32(entry[12:16]))
		if offset < uint64(6+16*n) || size == 0 || offset+size > uint64(len(data)) {
			continue
		}
		payload := data[int(offset):int(offset+size)]
		if bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
			cfg, _, err := image.DecodeConfig(bytes.NewReader(payload))
			if err != nil || cfg.Width != w || cfg.Height != h || !faviconRasterSize(w, h) {
				continue
			}
			img, _, err := image.Decode(bytes.NewReader(payload))
			if err == nil {
				return img, nil
			}
			continue
		}
		if len(payload) < 40 {
			continue
		}
		header := int(binary.LittleEndian.Uint32(payload[:4]))
		if (header != 40 && header != 108 && header != 124) || header > len(payload) {
			continue
		}
		if int32(binary.LittleEndian.Uint32(payload[4:8])) != int32(w) || int32(binary.LittleEndian.Uint32(payload[8:12])) != int32(h*2) || binary.LittleEndian.Uint16(payload[12:14]) != 1 || binary.LittleEndian.Uint32(payload[16:20]) != 0 {
			continue
		}
		bits := int(binary.LittleEndian.Uint16(payload[14:16]))
		if bits != 1 && bits != 4 && bits != 8 && bits != 24 && bits != 32 {
			continue
		}
		palette := 0
		if bits <= 8 {
			palette = 1 << bits
			if used := int(binary.LittleEndian.Uint32(payload[32:36])); used > 0 {
				if used > palette {
					continue
				}
				palette = used
			}
		}
		start := header + palette*4
		stride, maskStride := ((w*bits+31)/32)*4, ((w+31)/32)*4
		if start+stride*h > len(payload) || (bits != 32 && start+stride*h+maskStride*h > len(payload)) {
			continue
		}
		file := make([]byte, 14+start+stride*h)
		copy(file, []byte("BM"))
		binary.LittleEndian.PutUint32(file[2:6], uint32(len(file)))
		binary.LittleEndian.PutUint32(file[10:14], uint32(14+start))
		copy(file[14:], payload[:start+stride*h])
		binary.LittleEndian.PutUint32(file[22:26], uint32(h))
		img, err := bmp.Decode(bytes.NewReader(file))
		if err != nil {
			continue
		}
		out := image.NewNRGBA(image.Rect(0, 0, w, h))
		alpha := false
		if bits == 32 {
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					if payload[start+y*stride+x*4+3] != 0 {
						alpha = true
					}
				}
			}
		}
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
				if bits == 32 && alpha {
					c.A = payload[start+(h-1-y)*stride+x*4+3]
				} else {
					c.A = 255
				}
				mask := start + stride*h + (h-1-y)*maskStride + x/8
				if mask < len(payload) && payload[mask]&(1<<uint(7-x%8)) != 0 {
					c.A = 0
				}
				out.SetNRGBA(x, y, c)
			}
		}
		return out, nil
	}
	return nil, errFaviconImage
}

var faviconSVGTags = strings.Fields("svg g path circle ellipse rect line polyline polygon defs linearGradient radialGradient stop clipPath mask use symbol")
var faviconSVGAttrs = strings.Fields("viewBox width height x y x1 x2 y1 y2 cx cy r rx ry d points fill fill-rule fill-opacity stroke stroke-width stroke-linecap stroke-linejoin stroke-miterlimit stroke-opacity stroke-dasharray stroke-dashoffset opacity transform id href preserveAspectRatio gradientUnits gradientTransform spreadMethod offset stop-color stop-opacity clip-path clip-rule mask maskUnits maskContentUnits vector-effect color version")
var faviconLocalReference = regexp.MustCompile(`^url\(\s*#[a-zA-Z_][\w:.-]*\s*\)$`)

func validateFaviconSVG(data []byte) (faviconImage, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var output, signature bytes.Buffer
	enc, canonical := xml.NewEncoder(&output), xml.NewEncoder(&signature)
	depth, skip, tokens, shapes, roots := 0, 0, 0, 0, 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return faviconImage{}, errFaviconImage
		}
		tokens++
		if tokens > 10000 {
			return faviconImage{}, errFaviconImage
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth > 32 {
				return faviconImage{}, errFaviconImage
			}
			if depth == 1 {
				roots++
				if roots != 1 || t.Name.Local != "svg" {
					return faviconImage{}, errFaviconImage
				}
			}
			if skip > 0 {
				skip++
				continue
			}
			if t.Name.Local == "title" || t.Name.Local == "desc" {
				skip = 1
				continue
			}
			if (t.Name.Space != "" && t.Name.Space != "http://www.w3.org/2000/svg") || !faviconContains(faviconSVGTags, t.Name.Local) || (depth == 1 && t.Name.Local != "svg") {
				return faviconImage{}, errFaviconImage
			}
			attrs := make([]xml.Attr, 0, len(t.Attr)+1)
			for _, a := range t.Attr {
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" {
					continue
				}
				// Accessibility/class metadata is not part of the standalone image's identity.
				if a.Name.Space == "" && (a.Name.Local == "role" || a.Name.Local == "class" || a.Name.Local == "focusable" || strings.HasPrefix(a.Name.Local, "aria-")) {
					continue
				}
				if (a.Name.Space != "" && !(a.Name.Space == "http://www.w3.org/1999/xlink" && a.Name.Local == "href")) || !faviconContains(faviconSVGAttrs, a.Name.Local) {
					return faviconImage{}, errFaviconImage
				}
				v := strings.ToLower(strings.TrimSpace(a.Value))
				if a.Name.Local == "href" && (!strings.HasPrefix(v, "#") || len(v) < 2) {
					return faviconImage{}, errFaviconImage
				}
				if strings.Contains(v, "url(") && !faviconLocalReference.MatchString(v) {
					return faviconImage{}, errFaviconImage
				}
				a.Name.Space = ""
				attrs = append(attrs, a)
			}
			if depth == 1 {
				w, h := 0.0, 0.0
				for _, a := range attrs {
					if a.Name.Local == "viewBox" {
						values := strings.Fields(strings.ReplaceAll(a.Value, ",", " "))
						if len(values) != 4 {
							return faviconImage{}, errFaviconImage
						}
						w, _ = strconv.ParseFloat(values[2], 64)
						h, _ = strconv.ParseFloat(values[3], 64)
					}
				}
				if w == 0 || h == 0 {
					for _, a := range attrs {
						switch a.Name.Local {
						case "width":
							w, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						case "height":
							h, _ = strconv.ParseFloat(strings.TrimSuffix(a.Value, "px"), 64)
						}
					}
				}
				if math.IsNaN(w) || math.IsNaN(h) || math.IsInf(w, 0) || math.IsInf(h, 0) || w < 4 || h < 4 || w > 16384 || h > 16384 || w > h*4 || h > w*4 {
					return faviconImage{}, errFaviconImage
				}
				attrs = append(attrs, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: "http://www.w3.org/2000/svg"})
			}
			sort.Slice(attrs, func(i, j int) bool { return attrs[i].Name.Local < attrs[j].Name.Local })
			t.Name.Space = ""
			t.Attr = attrs
			if err := enc.EncodeToken(t); err != nil {
				return faviconImage{}, err
			}
			if depth == 1 {
				filtered := []xml.Attr{}
				for _, a := range attrs {
					if a.Name.Local != "width" && a.Name.Local != "height" && a.Name.Local != "version" {
						filtered = append(filtered, a)
					}
				}
				t.Attr = filtered
			}
			if err := canonical.EncodeToken(t); err != nil {
				return faviconImage{}, err
			}
			if faviconContains(strings.Fields("path circle ellipse rect line polyline polygon use"), t.Name.Local) {
				shapes++
			}
		case xml.EndElement:
			depth--
			if skip > 0 {
				skip--
				continue
			}
			t.Name.Space = ""
			if enc.EncodeToken(t) != nil || canonical.EncodeToken(t) != nil {
				return faviconImage{}, errFaviconImage
			}
		case xml.CharData:
			if skip == 0 && len(bytes.TrimSpace(t)) > 0 {
				return faviconImage{}, errFaviconImage
			}
		case xml.Directive:
			return faviconImage{}, errFaviconImage
		case xml.ProcInst:
			if t.Target != "xml" || depth != 0 {
				return faviconImage{}, errFaviconImage
			}
		}
	}
	if depth != 0 || shapes == 0 || enc.Flush() != nil || canonical.Flush() != nil {
		return faviconImage{}, errFaviconImage
	}
	return faviconImage{data: output.Bytes(), kind: "image/svg+xml", signature: faviconDigest(signature.Bytes())}, nil
}

func faviconContains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

func sameFavicon(a, b faviconImage) bool {
	if a.signature == b.signature {
		return true
	}
	if len(a.pixels) != 1024 || len(b.pixels) != 1024 {
		return false
	}
	difference, close := 0, 0
	for i, x := range a.pixels {
		y := b.pixels[i]
		d := 0
		for _, pair := range [][2]uint8{{x.R, y.R}, {x.G, y.G}, {x.B, y.B}, {x.A, y.A}} {
			n := int(pair[0]) - int(pair[1])
			if n < 0 {
				n = -n
			}
			d += n
		}
		difference += d
		if d <= 32 {
			close++
		}
	}
	return difference <= 1024*4*6 && close >= 950
}
