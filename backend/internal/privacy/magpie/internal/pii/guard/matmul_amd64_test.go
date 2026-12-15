package guard

import (
	"math"
	"testing"
)

func TestQuant16AVX2Exact(t *testing.T) {
	if !useAVX2 {
		t.Skip("AVX2 unavailable")
	}
	// With scale 1 and zero point 128, exercise ties on both sides of
	// zero. Also cover all-zero, positive-only and negative-only ranges.
	x := []float32{-128, 127, -127.5, -86.5, -85.5, -2.5, -1.5, -0.5, 0, 0.5, 1.5, 2.5, 85.5, 86.5, 125.5, 126.5}
	for _, factor := range []float32{0, 1, -1, 0.0123} {
		input := make([]float32, 32)
		for i, v := range x {
			input[i] = v * factor
		}
		if factor != 1 {
			for i, v := range input {
				input[i] = float32(math.Abs(float64(v)))
				if factor < 0 {
					input[i] = -input[i]
				}
			}
		}
		q, xs, xz := quant(input)
		got := make([]int16, len(input)+1)
		got[len(input)] = 523
		quant16AVX2(&input[0], &got[0], len(input), xs, xz)
		for i, v := range q {
			if want := int16(v) - int16(xz); got[i] != want {
				t.Fatalf("factor %g index %d got %d want %d", factor, i, got[i], want)
			}
		}
		if got[len(input)] != 523 {
			t.Fatal("quantizer wrote outside input length")
		}
	}
}
