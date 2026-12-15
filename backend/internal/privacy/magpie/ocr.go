package magpie

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie/internal/imgmask"
)

// ImageSpan uses half-open UTF-8 byte offsets in the text passed to scan.
type ImageSpan = imgmask.Span

func OCRAvailable() bool { return imgmask.Available() }

// MaskImage keeps all value and placeholder decisions in the caller's scan.
func MaskImage(ctx context.Context, mime string, raw []byte, scan func(text string) ([]ImageSpan, error)) ([]byte, string, error) {
	return imgmask.Mask(ctx, mime, raw, scan)
}
