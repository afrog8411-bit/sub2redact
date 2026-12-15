package privacy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie"
)

// One admission pool for the whole process, independent of text inference.
// Never queue additional unbounded request buffers behind the OCR workers.
const ImageOCRConcurrency = 10
const maxOCRPixels int64 = 32 << 20

var ocrRunning = make(chan struct{}, ImageOCRConcurrency)
var ocrPixels atomic.Int64
var ErrImageUnread = errors.New("image could not be checked")
var ErrOCRBusy = errors.New("image recognition busy")

type ocrPolicyKey struct{}

func WithImageOCR(ctx context.Context) context.Context {
	return context.WithValue(ctx, ocrPolicyKey{}, true)
}

var imageOCRProbe = sync.OnceValue(magpie.OCRAvailable)

func ImageOCRAvailable() bool { return imageOCRProbe() }

type checkedImage struct {
	raw  []byte
	mime string
}
type imageScan struct {
	memo  map[[32]byte]checkedImage
	used  map[string]string
	bytes int
	run   func(context.Context, string, []byte, func(string) ([]magpie.ImageSpan, error)) ([]byte, string, error)
}

func (p *scanner) imageSpans(text string) ([]magpie.ImageSpan, error) {
	if len(text) > MaxChatBytes {
		return nil, ErrImageUnread
	}
	if _, err := p.scan(text); err != nil {
		return nil, err
	}
	r := p.replacer()
	var spans []magpie.ImageSpan
	_, err := r.maskText(text, false, func(start, end, _ int) {
		tag := p.tokens[text[start:end]]
		spans = append(spans, magpie.ImageSpan{Start: start, End: end, Tag: tag})
		p.ocr.used[tag] = p.x.values[tag]
	})
	if len(spans) > 2048 {
		return nil, ErrImageUnread
	}
	return spans, err
}

func (p *scanner) protectImage(raw []byte, typ string) ([]byte, string, error) {
	if p.ocr == nil {
		return raw, typ, nil
	}
	if len(raw) == 0 || len(raw) > MaxImageBytes {
		return nil, "", ErrImageUnread
	}
	actual := http.DetectContentType(raw)
	if typ != "" {
		mt, _, err := mime.ParseMediaType(typ)
		if err != nil || (mt != "application/octet-stream" && mt != actual) {
			return nil, "", ErrImageUnread
		}
	}
	switch actual {
	case "image/png":
		// The Go PNG decoder ignores APNG frames. A clean first frame must
		// never cause unscanned later frames to be forwarded.
		for pos := 8; pos+12 <= len(raw); {
			size := int64(binary.BigEndian.Uint32(raw[pos:]))
			if size > int64(len(raw)-pos-12) {
				return nil, "", ErrImageUnread
			}
			switch string(raw[pos+4 : pos+8]) {
			case "acTL", "fcTL", "fdAT":
				return nil, "", ErrImageUnread
			}
			pos += int(size) + 12
		}
	case "image/jpeg", "image/webp", "image/gif":
	default:
		return nil, "", ErrImageUnread
	}
	key := sha256.Sum256(raw)
	if prev, ok := p.ocr.memo[key]; ok {
		return prev.raw, prev.mime, nil
	}
	if p.ctx.Err() != nil {
		return nil, "", ErrUnavailable
	}
	select {
	case ocrRunning <- struct{}{}:
		defer func() { <-ocrRunning }()
	default:
		return nil, "", ErrOCRBusy
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16384 || cfg.Height > 16384 || cfg.Width > (16<<20)/cfg.Height {
		return nil, "", ErrImageUnread
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	total := ocrPixels.Add(pixels)
	defer ocrPixels.Add(-pixels)
	if total > maxOCRPixels {
		return nil, "", ErrOCRBusy
	}
	out, media, err := p.ocr.run(p.ctx, actual, raw, p.imageSpans)
	if p.ctx.Err() != nil {
		return nil, "", ErrUnavailable
	}
	if err != nil {
		if errors.Is(err, ErrBlocked) || errors.Is(err, ErrUnavailable) {
			return nil, "", err
		}
		return nil, "", ErrImageUnread
	}
	if len(out) == 0 || len(out) > MaxImageBytes || len(out) > MaxMediaBytes-p.ocr.bytes || http.DetectContentType(out) != media {
		return nil, "", ErrImageUnread
	}
	p.ocr.bytes += len(out)
	p.ocr.memo[key] = checkedImage{out, media}
	return out, media, nil
}

func (p *scanner) imageBase64(data, media string) (string, string, error) {
	if p.ocr == nil {
		return data, media, nil
	}
	if len(data) > base64.StdEncoding.EncodedLen(MaxImageBytes) {
		return "", "", ErrImageUnread
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(data)
	if err != nil {
		return "", "", ErrImageUnread
	}
	out, typ, err := p.protectImage(raw, media)
	if err != nil {
		return "", "", err
	}
	if bytes.Equal(out, raw) {
		return data, media, nil
	}
	return base64.StdEncoding.EncodeToString(out), typ, nil
}

func (p *scanner) imageURL(s string) (string, error) {
	if p.ocr == nil {
		return s, nil
	}
	head, data, ok := strings.Cut(s, ";base64,")
	if !ok || !strings.HasPrefix(head, "data:image/") {
		return "", ErrImageUnread
	}
	value, media, err := p.imageBase64(data, head[5:])
	if err != nil {
		return "", err
	}
	return "data:" + media + ";base64," + value, nil
}

// The envelope has already validated the allowed shapes (single URL,
// image_url/url object, or an array of these) and rejected duplicate keys.
func (p *scanner) editValue(v any) (any, error) {
	switch item := v.(type) {
	case string:
		return p.imageURL(item)
	case []any:
		for i, part := range item {
			checked, err := p.editValue(part)
			if err != nil {
				return nil, err
			}
			item[i] = checked
		}
	case map[string]any:
		for k, part := range item {
			checked, err := p.editValue(part)
			if err != nil {
				return nil, err
			}
			item[k] = checked
		}
	default:
		return nil, ErrImageUnread
	}
	return v, nil
}

func (r *imageEnvelope) checkImages(p *scanner) error {
	if p.ocr == nil {
		return nil
	}
	for i := range r.parts {
		part := &r.parts[i]
		raw, media, err := p.protectImage(part.data, part.mime)
		if err != nil {
			return err
		}
		part.data, part.mime = raw, media
		part.filename = "upload." + strings.TrimPrefix(media, "image/")
	}
	for key, field := range r.fields {
		if raw, ok := field.(json.RawMessage); ok {
			var obj any
			if json.Unmarshal(raw, &obj) != nil {
				return ErrImageUnread
			}
			clean, err := p.editValue(obj)
			if err != nil {
				return err
			}
			r.fields[key] = clean
		}
	}
	return nil
}
