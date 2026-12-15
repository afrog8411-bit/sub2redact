package privacy

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/webp"
)

const (
	MaxMediaBytes = 32 << 20
	MaxImageBytes = 16 << 20
	maxPixels     = 16 << 20
)

// Cap concurrent decode working sets independent of ingress byte limits.
var decodePermit = make(chan struct{}, 2)

type imageBuffer struct{ bytes.Buffer }

func (b *imageBuffer) Write(p []byte) (int, error) {
	if len(p) > MaxImageBytes-b.Len() {
		return 0, ErrUnsupported
	}
	return b.Buffer.Write(p)
}

// SanitizeImage discards file metadata and trailing data, not information
// visible in the pixels. Re-encode only decoded raster samples. Never fetch URLs.
func SanitizeImage(raw []byte) ([]byte, string, error) {
	if len(raw) == 0 || len(raw) > MaxImageBytes {
		return nil, "", ErrUnsupported
	}
	select {
	case decodePermit <- struct{}{}:
		defer func() { <-decodePermit }()
	default:
		return nil, "", ErrUnavailable
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width > maxPixels/cfg.Height {
		return nil, "", ErrUnsupported
	}
	switch kind {
	case "png":
		// The standard decoder would silently use just the first animation frame.
		for pos := 8; pos+12 <= len(raw); {
			size := int64(binary.BigEndian.Uint32(raw[pos:]))
			if size > int64(len(raw)-pos-12) {
				return nil, "", ErrUnsupported
			}
			chunk := string(raw[pos+4 : pos+8])
			if chunk == "acTL" {
				return nil, "", ErrUnsupported
			}
			if chunk == "IDAT" {
				break
			}
			pos += 12 + int(size)
		}
	case "jpeg", "webp":
	default:
		return nil, "", ErrUnsupported
	}
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil || format != kind || img.Bounds().Dx() != cfg.Width || img.Bounds().Dy() != cfg.Height {
		return nil, "", ErrUnsupported
	}
	var out imageBuffer
	mime := "image/png"
	if kind == "jpeg" {
		mime = "image/jpeg"
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: 95})
	} else {
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		err = enc.Encode(&out, img)
	}
	if err != nil || out.Len() > MaxImageBytes {
		return nil, "", ErrUnsupported
	}
	return out.Bytes(), mime, nil
}
