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

// ScopedImageMask permits sharing only within the authenticated policy scope.
// Callers must treat returned image bytes as immutable.
func ScopedImageMask(scope []byte) func(context.Context, string, []byte, func(string) ([]ImageSpan, error)) ([]byte, string, error) {
	return func(ctx context.Context, typ string, raw []byte, scan func(string) ([]ImageSpan, error)) ([]byte, string, error) {
		return imgmask.MaskScoped(ctx, scope, typ, raw, scan)
	}
}
