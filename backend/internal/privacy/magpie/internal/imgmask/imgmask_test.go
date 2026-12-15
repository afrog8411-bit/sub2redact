package imgmask

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func TestByteSpans(t *testing.T) {
	lines, err := tsvLines([]byte("header\n5\t1\t1\t1\t1\t1\t0\t10\t30\t30\t95\t邮\n5\t1\t1\t1\t1\t2\t30\t10\t30\t30\t96\t箱\n5\t1\t1\t1\t1\t3\t80\t10\t200\t30\t90\ta＠test.org\n"))
	if err != nil {
		t.Fatal(err)
	}
	m := image.NewRGBA(image.Rect(0, 0, 320, 50))
	draw.Draw(m, m.Bounds(), image.White, image.Point{}, draw.Src)
	img := decoded{m, "png"}
	raw := []byte("original")
	out, typ, err := apply(t.Context(), "image/png", raw, img, lines, func(text string) ([]Span, error) {
		if text != "邮箱 a@test.org" {
			t.Fatalf("OCR text %q", text)
		}
		return []Span{{len("邮箱 "), len(text), "EMAIL_1"}}, nil
	})
	if err != nil || typ != "image/png" {
		t.Fatal(typ, err)
	}
	result, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _, _ := result.At(80, 10).RGBA(); v != 0 {
		t.Fatal("missing mask")
	}
	if v, _, _, _ := result.At(15, 10).RGBA(); v != 65535 {
		t.Fatal("masked neighbour")
	}
	visible := false
	for x := 80; x < 280; x++ {
		if v, _, _, _ := result.At(x, 25).RGBA(); v > 0 {
			visible = true
		}
	}
	if !visible {
		t.Fatal("missing placeholder")
	}
	out, typ, err = apply(t.Context(), "image/png", raw, img, lines, func(string) ([]Span, error) { return nil, nil })
	if err != nil || typ != "image/png" || !bytes.Equal(raw, out) {
		t.Fatal("no hit changed original")
	}
	_, _, err = apply(t.Context(), "image/png", raw, img, lines, func(string) ([]Span, error) { return []Span{{1, 4, "x"}}, nil })
	if err == nil {
		t.Fatal("accepted partial UTF-8")
	}
	stop := errors.New("stop")
	_, _, err = apply(t.Context(), "image/png", raw, img, lines, func(string) ([]Span, error) { return nil, stop })
	if !errors.Is(err, stop) {
		t.Fatal("lost scanner failure")
	}
}

func TestTesseractEnvironment(t *testing.T) {
	t.Setenv("SERVER_SECRET", "private")
	cmd := command(t.Context(), "--list-langs")
	if !slices.Contains(cmd.Env, "OMP_THREAD_LIMIT=1") || strings.Contains(strings.Join(cmd.Environ(), " "), "SERVER_SECRET") {
		t.Fatal("unsafe environment")
	}
}
