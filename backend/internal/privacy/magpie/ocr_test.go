package magpie

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestMaskImageRejectsUnreadable(t *testing.T) {
	scan := func(string) ([]ImageSpan, error) { t.Fatal("called scan"); return nil, nil }
	// The GIF header declares a 65535x65535 canvas without providing a frame.
	for _, data := range []string{"invalid", "GIF89a\xff\xff\xff\xff\x00\x00\x00"} {
		out, _, err := MaskImage(t.Context(), "image/gif", []byte(data), scan)
		if err == nil || out != nil {
			t.Fatal("accepted invalid image")
		}
		if strings.HasPrefix(data, "GIF") && !strings.Contains(err.Error(), "larger") {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := MaskImage(ctx, "", nil, scan); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
