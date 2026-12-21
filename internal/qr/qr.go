// Package qr makes QR codes for short text, such as the link the console
// shows for the phone handoff. It covers what xChaos needs and no more:
// byte mode, error correction level M, versions 1 to 6 (up to 106 bytes).
//
// The layout follows ISO/IEC 18004; the structure mirrors Project Nayuki's
// reference QR Code generator.
package qr

import "errors"

// Code is a QR symbol: Size × Size modules, true = dark. It has no quiet
// zone; leave 4 light modules around it when drawing.
type Code struct {
	Size    int
	Modules [][]bool // [row][column]
}

// ErrTooLong means the text doesn't fit in the largest supported version.
var ErrTooLong = errors.New("qr: text too long")

// Level M blocks per version 1..6: error-correction codewords per block,
// and the data codewords of each block.
var versions = []struct {
	ec     int
	blocks []int
}{
	{10, []int{16}},
	{16, []int{28}},
	{26, []int{44}},
	{18, []int{32, 32}},
	{24, []int{43, 43}},
	{16, []int{27, 27, 27, 27}},
}

// Alignment pattern centres per version (version 1 has none).
var alignment = [][]int{nil, {6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}}

// Encode makes the smallest code that holds text.
func Encode(text string) (*Code, error) {
	data := []byte(text)
	for v := 1; v <= len(versions); v++ {
		capacity := 0
		for _, n := range versions[v-1].blocks {
			capacity += n
		}
		// 4-bit mode + 8-bit length, then the bytes.
		if 12+8*len(data) <= 8*capacity {
			return build(v, data, capacity), nil
		}
	}
	return nil, ErrTooLong
}

func build(v int, data []byte, capacity int) *Code {
	// Bit stream: byte mode, length, data, terminator, padding.
	var bits []bool
	put := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, val>>i&1 == 1)
		}
	}
	put(0b0100, 4)
	put(len(data), 8)
	for _, b := range data {
		put(int(b), 8)
	}
	for i := 0; i < 4 && len(bits) < 8*capacity; i++ {
		bits = append(bits, false)
	}
	for len(bits)%8 != 0 {
		bits = append(bits, false)
	}
	cw := make([]byte, 0, capacity)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			if bits[i+j] {
				b |= 1 << (7 - j)
			}
		}
		cw = append(cw, b)
	}
	for pad := byte(0xEC); len(cw) < capacity; pad ^= 0xEC ^ 0x11 {
		cw = append(cw, pad)
	}

	// Split into blocks, add error correction, interleave.
	ver := versions[v-1]
	div := rsDivisor(ver.ec)
	var dataBlocks, ecBlocks [][]byte
	off := 0
	for _, n := range ver.blocks {
		blk := cw[off : off+n]
		off += n
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, rsRemainder(blk, div))
	}
	var all []byte
	for i := 0; ; i++ {
		any := false
		for _, blk := range dataBlocks {
			if i < len(blk) {
				all = append(all, blk[i])
				any = true
			}
		}
		if !any {
			break
		}
	}
	for i := 0; i < ver.ec; i++ {
		for _, blk := range ecBlocks {
			all = append(all, blk[i])
		}
	}

	m := newMatrix(v)
	m.drawFunctions(v)
	m.drawData(all)

	// Try every mask, keep the one that reads best.
	best, bestScore := 0, -1
	for mask := 0; mask < 8; mask++ {
		m.applyMask(mask)
		m.drawFormat(mask)
		if s := m.penalty(); bestScore < 0 || s < bestScore {
			best, bestScore = mask, s
		}
		m.applyMask(mask) // XOR again to undo
	}
	m.applyMask(best)
	m.drawFormat(best)
	return &Code{Size: m.size, Modules: m.dark}
}

type matrix struct {
	size     int
	dark     [][]bool
	function [][]bool // finder, timing, alignment and format modules
}

func newMatrix(v int) *matrix {
	n := 17 + 4*v
	m := &matrix{size: n, dark: make([][]bool, n), function: make([][]bool, n)}
	for i := range m.dark {
		m.dark[i] = make([]bool, n)
		m.function[i] = make([]bool, n)
	}
	return m
}

// set marks a function module at column x, row y.
func (m *matrix) set(x, y int, dark bool) {
	m.dark[y][x] = dark
	m.function[y][x] = true
}

func (m *matrix) drawFunctions(v int) {
	n := m.size
	for i := 0; i < n; i++ {
		m.set(6, i, i%2 == 0)
		m.set(i, 6, i%2 == 0)
	}
	m.finder(3, 3)
	m.finder(n-4, 3)
	m.finder(3, n-4)
	pos := alignment[v-1]
	for i, x := range pos {
		for j, y := range pos {
			// Skip the three corners the finders occupy.
			if (i == 0 && j == 0) || (i == 0 && j == len(pos)-1) || (i == len(pos)-1 && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					m.set(x+dx, y+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	m.drawFormat(0) // reserves the format areas; redrawn with the real mask
}

// finder draws a finder pattern and its light separator around (x, y).
func (m *matrix) finder(x, y int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			xx, yy := x+dx, y+dy
			if xx < 0 || yy < 0 || xx >= m.size || yy >= m.size {
				continue
			}
			d := max(abs(dx), abs(dy))
			m.set(xx, yy, d != 2 && d != 4)
		}
	}
}

func (m *matrix) drawFormat(mask int) {
	// Level M is 00.
	data := mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return bits>>i&1 == 1 }
	n := m.size
	for i := 0; i <= 5; i++ {
		m.set(8, i, bit(i))
	}
	m.set(8, 7, bit(6))
	m.set(8, 8, bit(7))
	m.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		m.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		m.set(n-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		m.set(8, n-15+i, bit(i))
	}
	m.set(8, n-8, true) // the dark module
}

func (m *matrix) drawData(data []byte) {
	n := m.size
	i := 0
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5 // skip the vertical timing column
		}
		for vert := 0; vert < n; vert++ {
			for j := 0; j < 2; j++ {
				x := right - j
				y := vert
				if (right+1)&2 == 0 {
					y = n - 1 - vert // this column pair runs upwards
				}
				if m.function[y][x] {
					continue
				}
				if i < len(data)*8 {
					m.dark[y][x] = data[i>>3]>>(7-i&7)&1 == 1
					i++
				}
			}
		}
	}
}

func (m *matrix) applyMask(mask int) {
	for y := 0; y < m.size; y++ {
		for x := 0; x < m.size; x++ {
			if m.function[y][x] {
				continue
			}
			var flip bool
			switch mask {
			case 0:
				flip = (x+y)%2 == 0
			case 1:
				flip = y%2 == 0
			case 2:
				flip = x%3 == 0
			case 3:
				flip = (x+y)%3 == 0
			case 4:
				flip = (x/3+y/2)%2 == 0
			case 5:
				flip = x*y%2+x*y%3 == 0
			case 6:
				flip = (x*y%2+x*y%3)%2 == 0
			case 7:
				flip = ((x+y)%2+x*y%3)%2 == 0
			}
			if flip {
				m.dark[y][x] = !m.dark[y][x]
			}
		}
	}
}

// penalty scores how hard the symbol is to read (lower is better), using
// the standard's four rules.
func (m *matrix) penalty() int {
	n := m.size
	score := 0
	at := func(x, y int, row bool) bool {
		if row {
			return m.dark[y][x]
		}
		return m.dark[x][y]
	}
	finderLike := func(s []bool) bool {
		// 1:1:3:1:1 dark pattern with 4 light modules on one side.
		p := []bool{true, false, true, true, true, false, true}
		for i := range p {
			if s[i] != p[i] {
				return false
			}
		}
		return true
	}
	for _, row := range []bool{true, false} {
		for a := 0; a < n; a++ {
			// Rule 1: runs of 5 or more of one colour.
			run := 1
			for b := 1; b < n; b++ {
				if at(b, a, row) == at(b-1, a, row) {
					run++
					if run == 5 {
						score += 3
					} else if run > 5 {
						score++
					}
				} else {
					run = 1
				}
			}
			// Rule 3: finder-like patterns.
			line := make([]bool, n)
			for b := 0; b < n; b++ {
				line[b] = at(b, a, row)
			}
			for b := 0; b+7 <= n; b++ {
				if !finderLike(line[b : b+7]) {
					continue
				}
				lightBefore := b >= 4 && !line[b-1] && !line[b-2] && !line[b-3] && !line[b-4]
				lightAfter := b+11 <= n && !line[b+7] && !line[b+8] && !line[b+9] && !line[b+10]
				if lightBefore || lightAfter {
					score += 40
				}
			}
		}
	}
	// Rule 2: 2×2 blocks of one colour.
	dark := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if m.dark[y][x] {
				dark++
			}
			if x+1 < n && y+1 < n {
				c := m.dark[y][x]
				if m.dark[y][x+1] == c && m.dark[y+1][x] == c && m.dark[y+1][x+1] == c {
					score += 3
				}
			}
		}
	}
	// Rule 4: balance of dark and light.
	total := n * n
	k := (abs(dark*20-total*10) + total - 1) / total
	score += max(k-1, 0) * 10
	return score
}

// ---- Reed–Solomon over GF(256), polynomial 0x11D ----

func gfMul(a, b byte) byte {
	var z int
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x11D
		z ^= int(b>>i&1) * int(a)
	}
	return byte(z)
}

func rsDivisor(degree int) []byte {
	r := make([]byte, degree)
	r[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := range r {
			r[j] = gfMul(r[j], root)
			if j+1 < len(r) {
				r[j] ^= r[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return r
}

func rsRemainder(data, div []byte) []byte {
	r := make([]byte, len(div))
	for _, b := range data {
		f := b ^ r[0]
		copy(r, r[1:])
		r[len(r)-1] = 0
		for i := range r {
			r[i] ^= gfMul(div[i], f)
		}
	}
	return r
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
