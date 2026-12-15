package guard

// packedMatmul is available only on CPUs with a kernel for this layout.
var packedMatmul func(*qmat, []float32, []float32, []int16, int, int) []float32

const tileRows = 6

func paddedRows(n int) int { return (n + tileRows - 1) / tileRows * tileRows }

func (m *qmat) canPack() bool {
	if packedMatmul == nil || m.k <= 0 || m.k%16 != 0 || m.n <= 0 || m.n%16 != 0 {
		return false
	}
	for _, z := range m.zp {
		if z != 0 {
			return false
		}
	}
	return true
}

// mats are nt's weight matrices, in the order the file has them.
func (nt *net) mats() []*qmat {
	var ms []*qmat
	for i := range nt.layers {
		l := &nt.layers[i]
		ms = append(ms, &l.qkv, &l.attnOut, &l.up, &l.down)
	}
	if nt.cls.k*nt.cls.n > 0 {
		ms = append(ms, &nt.cls)
	}
	return ms
}

// Transpose the verified weights in memory. No persistent cache is read or written.
func fillMats(ms []*qmat) {
	for _, m := range ms {
		m.w = make([]int8, m.k*m.n)
		m.packed = m.canPack()
		if !m.packed {
			m.sum = make([]int32, m.n)
		}
		c := 0
		for _, p := range m.src {
			pn := len(p) / m.k
			for pc := 0; pc < pn; pc, c = pc+1, c+1 {
				if m.packed {
					// [n/16][k/2][16][2] makes a pair of weights
					// for each of 16 columns contiguous for VPMADDWD.
					tile := m.w[(c/16)*16*m.k+(c%16)*2:]
					for r := 0; r < m.k; r += 2 {
						tile[16*r] = int8(p[r*pn+pc])
						tile[16*r+1] = int8(p[(r+1)*pn+pc])
					}
					continue
				}
				col := m.w[c*m.k : (c+1)*m.k]
				var s int32
				for r := range col {
					v := p[r*pn+pc]
					col[r] = int8(v)
					s += int32(int8(v))
				}
				m.sum[c] = s
			}
		}
		m.src = nil
	}
}
