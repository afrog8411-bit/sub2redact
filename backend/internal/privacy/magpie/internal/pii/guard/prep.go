package guard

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
		m.sum = make([]int32, m.n)
		c := 0
		for _, p := range m.src {
			pn := len(p) / m.k
			for pc := 0; pc < pn; pc, c = pc+1, c+1 {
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
