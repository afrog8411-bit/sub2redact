package guard

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"testing"
)

func fixtureModel(t testing.TB) *Model {
	t.Helper()
	dir := os.Getenv("ASTRLINK_TEST_DIR")
	if dir == "" {
		t.Skip("set ASTRLINK_TEST_DIR to the local INT8 model")
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func fixtureIDs(n int) []int {
	ids := make([]int, n)
	for i := 1; i < n-1; i++ {
		ids[i] = (i*971 + 913) % vocabSize
	}
	ids[n-1] = 2
	return ids
}

func TestInferenceFingerprint(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("reference logits were recorded on amd64")
	}
	m := fixtureModel(t)
	// Hash every float32 score from the original column-wise implementation,
	// including partial rows, non-aligned attention lengths and a full window.
	for _, tc := range []struct {
		n    int
		hash string
	}{
		{7, "3af2cde90936690d955e9b94597295eb6dce1e81deaa7340acd51fcde9274af8"},
		{32, "9e8d3f062c1bda543ddd070cdb3a1fbf11e1f5bec44de15a41e4fa4b8b588154"},
		{257, "85f4e545d91e6515997b3166b7732a35b3a1e03d9d60adced9d6554da7585381"},
		{maxPos, "be9c551e2e35115f4a1590cee87df71b687422917f97c638442aabbb5263b9d5"},
	} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			t.Parallel()
			logits := m.net.logits(fixtureIDs(tc.n), 1)
			h := sha256.New()
			if err := binary.Write(h, binary.LittleEndian, logits); err != nil {
				t.Fatal(err)
			}
			if got := fmt.Sprintf("%x", h.Sum(nil)); got != tc.hash {
				t.Fatalf("logits digest %s, want %s", got, tc.hash)
			}
		})
	}
}

func TestMatmulExact(t *testing.T) {
	// Cover packed and ordinary matrices, including asymmetric zero points,
	// the classifier's odd column count, and a row count across a tile boundary.
	for _, tc := range []struct {
		k, n, rows int
		asymmetric bool
	}{
		{16, 16, 1, false}, {32, 48, 5, false}, {384, 32, 6, false},
		{1536, 16, 7, false}, {384, 21, 11, false}, {384, 32, 13, true},
		{23, 16, 11, false},
	} {
		k, n, rows := tc.k, tc.n, tc.rows
		t.Run(fmt.Sprintf("%dx%dx%d", rows, k, n), func(t *testing.T) {
			raw := make([]byte, k*n)
			for i := range raw {
				raw[i] = byte(i*73 + i/n*17)
			}
			// Same-sign factors near both limits would saturate a 16-bit sum.
			for r := range k {
				raw[r*n], raw[r*n+1] = 128, 127
			}
			m := qmat{k: k, n: n, zp: make([]int32, n), scale: make([]float32, n), src: [][]byte{raw}}
			for c := range n {
				m.scale[c] = float32(c+1) * 0.0037
				if tc.asymmetric {
					m.zp[c] = int32(c%7) - 3
				}
			}
			fillMats([]*qmat{&m})
			if want := packedMatmul != nil && !tc.asymmetric && k%16 == 0 && n%16 == 0; m.packed != want {
				t.Fatalf("packed %t, want %t", m.packed, want)
			}
			x := make([]float32, rows*k)
			for i := range x {
				x[i] = float32((i * 47) % 256)
			}
			for i := range k {
				x[i] = 255
			}
			q, xs, xz := quant(x)
			dst := make([]float32, paddedRows(rows)*n+1)
			dst[len(dst)-1] = 123.5
			scratch := make([]int16, paddedRows(rows)*k)
			got := m.matmul(x, dst, scratch, rows, 3)
			if len(got) != rows*n || dst[len(dst)-1] != 123.5 {
				t.Fatal("output outside caller's matrix")
			}
			for i, v := range got {
				c, r := i%n, i/n
				var sum int32
				for j := range k {
					sum += (int32(q[r*k+j]) - xz) * (int32(int8(raw[j*n+c])) - m.zp[c])
				}
				want := float32(sum) * (xs * m.scale[c])
				if math.Float32bits(v) != math.Float32bits(want) {
					t.Fatalf("[%d,%d]=%v want %v", r, c, v, want)
				}
			}
		})
	}
}

func TestExtrema(t *testing.T) {
	for _, n := range []int{0, 1, 31, 32, 39, 257, 512} {
		p := make([]float32, n)
		for i := range p {
			p[i] = float32((i*137)%113) - 69
		}
		check := func() {
			t.Helper()
			lo, hi, mx := float32(0), float32(0), float32(math.Inf(-1))
			for _, x := range p {
				lo, hi, mx = min(lo, x), max(hi, x), max(mx, x)
			}
			m := maxOf(p)
			a, b := rangeOf(p)
			if !sameFloat(a, lo) || !sameFloat(b, hi) || !sameFloat(m, mx) {
				t.Fatalf("n=%d range (%g,%g), max %g, want (%g,%g), %g", n, a, b, m, lo, hi, mx)
			}
		}
		check()
		for i := range p {
			old := p[i]
			p[i] = float32(math.NaN())
			check()
			p[i] = old
		}
	}
}

func sameFloat(a, b float32) bool {
	return a == b || (a != a && b != b)
}

func BenchmarkGuardWindow(b *testing.B) {
	m := fixtureModel(b)
	for _, n := range []int{32, maxPos} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			ids := fixtureIDs(n)
			b.ReportAllocs()
			for b.Loop() {
				m.net.logits(ids, 1)
			}
		})
	}
}

func BenchmarkGuard4KiB(b *testing.B) {
	m := fixtureModel(b)
	const code = "func page(items []string, start, limit int) []string { end := min(start+limit, len(items)); return items[start:end] } "
	const tail = "请检查分页边界和空列表，保留接口签名。Email: sample@synthetic-redaction-fixture.com"
	text := strings.Repeat(code, 4096/len(code)+1)[:4096-len(tail)] + tail
	b.ReportAllocs()
	for b.Loop() {
		m.Find(text)
	}
}

func TestModelWorkerLimit(t *testing.T) {
	for n, want := range map[int]int{1: 1, 2: 1, 3: 2, 4: 2, 5: 3, 8: 4, 16: 4, 64: 4} {
		if got := modelWorkerLimit(n); got != want {
			t.Errorf("workers on %d cores = %d, want %d", n, got, want)
		}
	}
}
