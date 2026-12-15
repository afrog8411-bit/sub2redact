package imgmask

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/privacy/magpie/internal/ppocr"
)

func TestPPInvalidConfiguration(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SUB2REDACT_PPOCR_DIR", dir)
	for _, size := range []int64{1, ppManifest[0].size} {
		if err := os.WriteFile(filepath.Join(dir, "det.onnx"), make([]byte, size), 0600); err != nil {
			t.Fatal(err)
		}
		if Available() {
			t.Fatal("accepted invalid weights")
		}
		if _, err := read(context.Background(), image.NewRGBA(image.Rect(0, 0, 16, 16))); err == nil || !strings.Contains(err.Error(), "det.onnx") {
			t.Fatalf("expected detection model rejection, got %v", err)
		}
	}
}

func TestPPCache(t *testing.T) {
	c := ppCache{gate: make(chan struct{}, 1)}
	c.gate <- struct{}{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.load(ctx, "test", ppIdle); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPPIdleRelease(t *testing.T) {
	c := ppCache{gate: make(chan struct{}, 1), r: &ppocr.Reader{}, dir: "test"}
	if _, err := c.load(context.Background(), "test", time.Millisecond); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		c.gate <- struct{}{}
		released := c.r == nil && c.idle == nil && c.dir == ""
		<-c.gate
		if released {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("reader retained after idle expiry")
}

func TestPPSynthetic(t *testing.T) {
	if ppDir() == "" {
		t.Skip("requires SUB2REDACT_PPOCR_DIR")
	}
	raw, err := os.ReadFile("../../../../../../tools/privacy-proof/ocr-synthetic.png")
	if err != nil {
		t.Fatal(err)
	}
	img, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	src := rgba(img.img)
	if !Available() {
		t.Fatal("model validation failed")
	}
	const email = "sample@outlook.com"
	for i := range 2 {
		start := time.Now()
		lines, err := read(context.Background(), src)
		if err != nil {
			t.Fatal(err)
		}
		text, pos := textOf(lines)
		t.Logf("pass %d elapsed=%v lines=%d email=%d workspace=%d local=%d build=%d", i, time.Since(start), len(lines), strings.Count(text, email), strings.Count(text, "Workspace status"), strings.Count(text, "local project"), strings.Count(text, "build completed"))
		at := strings.Index(text, email)
		if at < 0 {
			t.Fatalf("missed email: %q", text)
		}
		patches := patchesOf(lines, pos, text, Span{at, at + len(email), "EMAIL_1"})
		t.Logf("patches=%v", patches)
		if len(patches) != 1 {
			t.Fatalf("unexpected patches: %v", patches)
		}
		if i == 0 {
			_, out, err := cover(img, patches)
			if err != nil {
				t.Fatal(err)
			}
			painted, err := decode(out)
			if err != nil {
				t.Fatal(err)
			}
			// The fixture's first glyph starts at x=211, last ends before x=533.
			for _, x := range []int{211, 532} {
				for y := 207; y < 235; y++ {
					r, _, _, _ := painted.img.At(x, y).RGBA()
					if r != 0 {
						t.Fatalf("email edge uncovered at %d,%d", x, y)
					}
				}
			}
			masked, err := read(context.Background(), rgba(painted.img))
			if err != nil {
				t.Fatal(err)
			}
			after, _ := textOf(masked)
			for _, s := range []string{"sample", "outlook", ".com"} {
				if strings.Contains(strings.ToLower(after), s) {
					t.Fatalf("visible after masking: %q", s)
				}
			}
			t.Logf("masked workspace=%d", strings.Count(after, "Workspace status"))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := read(ctx, src); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected timeout, got %v", err)
	}
}
