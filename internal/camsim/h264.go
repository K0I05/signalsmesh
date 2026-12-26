package camsim

import (
	"image"
	"math/bits"
)

// encoder is a small H.264 encoder (constrained baseline, CAVLC) for the
// simulated video: 16x16 intra blocks where the picture changed, skipped
// blocks where it did not. It follows ITU-T H.264 and makes no attempt to
// match real encoders in size.
type encoder struct {
	width, height int // of the picture; coded in whole blocks of 16
	mbw, mbh      int
	qp            int
	sps, pps      []byte

	frame int // since the last key frame
	idr   int
	last  *image.YCbCr // what the coded blocks were made from
	rec   [3][]byte    // what a decoder shows
	step  [3]int       // bytes per row of rec
	count [3][]uint8   // coefficients in each 4x4 block, for the choice of code table

	w bitWriter
}

func newEncoder(width, height, qp int) *encoder {
	e := &encoder{width: width, height: height, mbw: (width + 15) / 16, mbh: (height + 15) / 16, qp: qp}
	n := e.mbw * e.mbh
	e.step = [3]int{e.mbw * 16, e.mbw * 8, e.mbw * 8}
	e.rec = [3][]byte{make([]byte, n*256), make([]byte, n*64), make([]byte, n*64)}
	e.count = [3][]uint8{make([]uint8, n*16), make([]uint8, n*4), make([]uint8, n*4)}
	e.last = image.NewYCbCr(image.Rect(0, 0, e.mbw*16, e.mbh*16), image.YCbCrSubsampleRatio420)
	e.sps, e.pps = e.parameterSets()
	return e
}

func (e *encoder) level() int {
	switch n := e.mbw * e.mbh; {
	case n <= 396:
		return 21
	case n <= 1620:
		return 30
	case n <= 3600:
		return 31
	}
	return 40
}

func (e *encoder) parameterSets() (sps, pps []byte) {
	var w bitWriter
	w.u(66, 8)   // profile: baseline
	w.u(0xC0, 8) // constrained
	w.u(e.level(), 8)
	w.ue(0)
	w.ue(4) // log2_max_frame_num - 4
	w.ue(2) // pictures are shown in the order they are coded
	w.ue(1) // one reference picture
	w.u(0, 1)
	w.ue(e.mbw - 1)
	w.ue(e.mbh - 1)
	w.u(1, 1) // frames, not fields
	w.u(1, 1)
	if right, bottom := e.mbw*16-e.width, e.mbh*16-e.height; right+bottom > 0 {
		w.u(1, 1)
		w.ue(0)
		w.ue(right / 2)
		w.ue(0)
		w.ue(bottom / 2)
	} else {
		w.u(0, 1)
	}
	w.u(1, 1) // VUI
	w.u(0, 2) // no aspect ratio, no overscan
	w.u(1, 1) // video signal type
	w.u(5, 3)
	w.u(1, 1) // full range, as in JPEG
	w.u(1, 1)
	w.u(6, 8) // BT.601
	w.u(6, 8)
	w.u(6, 8)
	w.u(0, 5) // no chroma location, timing, HRD (two) or picture structure
	w.u(1, 1) // bitstream restriction
	w.u(1, 1)
	w.ue(0)
	w.ue(0)
	w.ue(16)
	w.ue(16)
	w.ue(0) // no reordering
	w.ue(1)
	sps = w.nal(0x67)

	w = bitWriter{}
	w.ue(0)
	w.ue(0)
	w.u(0, 2) // CAVLC
	w.ue(0)
	w.ue(0)
	w.ue(0)
	w.u(0, 3)
	w.se(e.qp - 26)
	w.se(0)
	w.se(0)
	w.u(1, 1) // slices say how they are deblocked
	w.u(0, 2)
	return sps, w.nal(0x68)
}

// encode codes a picture as one slice, without its start code. A key frame
// stands on its own.
func (e *encoder) encode(p *image.YCbCr, key bool) []byte {
	if key {
		e.frame, e.idr = 0, e.idr^1
	}
	w := &e.w
	*w = bitWriter{b: w.b[:0]}
	w.ue(0)
	if key {
		w.ue(7)
	} else {
		w.ue(5)
	}
	w.ue(0)
	w.u(e.frame&0xff, 8)
	if key {
		w.ue(e.idr)
		w.u(0, 2)
	} else {
		w.u(0, 3) // default references, twice, and no marking
	}
	w.se(0)
	w.ue(1) // no deblocking, so that rec is what decoders show
	skipped := 0
	for y := range e.mbh {
		for x := range e.mbw {
			if !e.take(p, x, y) && !key {
				skipped++
				e.clearCounts(x, y)
				continue
			}
			if !key {
				w.ue(skipped)
				skipped = 0
			}
			e.block(x, y, !key)
		}
	}
	if skipped > 0 {
		w.ue(skipped)
	}
	e.frame++
	if key {
		return w.nal(0x65)
	}
	return w.nal(0x61)
}

// take copies one block of the picture and tells whether it changed.
func (e *encoder) take(p *image.YCbCr, mx, my int) bool {
	changed := false
	plane := func(dst, src []byte, ds, ss, size, w, h int) {
		for y := range size {
			sy := min(my*size+y, h-1)
			for x := range size {
				v := src[sy*ss+min(mx*size+x, w-1)]
				if d := &dst[(my*size+y)*ds+mx*size+x]; *d != v {
					*d, changed = v, true
				}
			}
		}
	}
	plane(e.last.Y, p.Y, e.last.YStride, p.YStride, 16, e.width, e.height)
	plane(e.last.Cb, p.Cb, e.last.CStride, p.CStride, 8, e.width/2, e.height/2)
	plane(e.last.Cr, p.Cr, e.last.CStride, p.CStride, 8, e.width/2, e.height/2)
	return changed
}

func (e *encoder) clearCounts(mx, my int) {
	for c, n := range [3]int{4, 2, 2} {
		for y := range n {
			clear(e.count[c][(my*n+y)*e.mbw*n+mx*n:][:n])
		}
	}
}

// predict fills in what a block of size by size is guessed to be from the
// pixels left of and above it: mode 0 is the average, 1 rows, 2 columns.
func (e *encoder) predict(c, mx, my, size, mode int, out []int) bool {
	rec, step := e.rec[c], e.step[c]
	at := my*size*step + mx*size
	left, up := mx > 0, my > 0
	if mode == 1 && !left || mode == 2 && !up {
		return false
	}
	if mode > 0 {
		for y := range size {
			for x := range size {
				if mode == 1 {
					out[y*size+x] = int(rec[at+y*step-1])
				} else {
					out[y*size+x] = int(rec[at-step+x])
				}
			}
		}
		return true
	}
	mean := func(bx, by, n int, left, up bool) int {
		sum, k := 0, 0
		if left {
			for i := range n {
				sum += int(rec[at+(by+i)*step-1])
			}
			k += n
		}
		if up {
			for i := range n {
				sum += int(rec[at-step+bx+i])
			}
			k += n
		}
		if k == 0 {
			return 128
		}
		return (sum + k/2) / k
	}
	if size == 16 {
		v := mean(0, 0, 16, left, up)
		for i := range out[:256] {
			out[i] = v
		}
		return true
	}
	for q := range 4 { // chroma: each quarter by the pixels next to it
		bx, by := q%2*4, q/2*4
		l, u := left, up
		if q == 1 && up {
			l = false
		} else if q == 2 && left {
			u = false
		}
		v := mean(bx, by, 4, l, u)
		for i := range 16 {
			out[(by+i/4)*8+bx+i%4] = v
		}
	}
	return true
}

func (e *encoder) best(c, mx, my, size int, out []int) int {
	src := [3][]byte{e.last.Y, e.last.Cb, e.last.Cr}[c]
	step := e.step[c]
	var try [256]int
	mode, least := 0, 1<<30
	for m := range 3 {
		if !e.predict(c, mx, my, size, m, try[:]) {
			continue
		}
		sum := 0
		for i := range size * size {
			d := int(src[(my*size+i/size)*step+mx*size+i%size]) - try[i]
			sum += max(d, -d)
		}
		if sum < least {
			mode, least = m, sum
			copy(out, try[:size*size])
		}
	}
	return mode
}

var (
	zigzag = [16]int{0, 1, 4, 8, 5, 2, 3, 6, 9, 12, 13, 10, 7, 11, 14, 15}
	// blockAt is the place of the 16 luma blocks in the order they are coded.
	blockAt  = [16][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {2, 0}, {3, 0}, {2, 1}, {3, 1}, {0, 2}, {1, 2}, {0, 3}, {1, 3}, {2, 2}, {3, 2}, {2, 3}, {3, 3}}
	quant    = [6][3]int{{13107, 5243, 8066}, {11916, 4660, 7490}, {10082, 4194, 6554}, {9362, 3647, 5825}, {8192, 3355, 5243}, {7282, 2893, 4559}}
	unquant  = [6][3]int{{10, 16, 13}, {11, 18, 14}, {13, 20, 16}, {14, 23, 18}, {16, 25, 20}, {18, 29, 23}}
	chromaQP = [52]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29,
		29, 30, 31, 32, 32, 33, 34, 34, 35, 35, 36, 36, 37, 37, 37, 38, 38, 38, 39, 39, 39, 39}
)

// kind of a coefficient, for the quantizer: both even, both odd, mixed.
func kind(i int) int {
	x, y := i%4&1, i/4&1
	if x != y {
		return 2
	}
	return x
}

func divide(v, by, add, shift int) int {
	if v < 0 {
		return -((-v*by + add) >> shift)
	}
	return (v*by + add) >> shift
}

func forward(d *[16]int) {
	for pass := range 2 {
		a, b := 4, 1
		if pass == 1 {
			a, b = 1, 4
		}
		for i := range 4 {
			p, q, r, s := d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b]
			d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b] = p+q+r+s, 2*p+q-r-2*s, p-q-r+s, p-2*q+2*r-s
		}
	}
}

func inverse(d *[16]int) {
	for pass := range 2 {
		a, b := 4, 1
		if pass == 1 {
			a, b = 1, 4
		}
		for i := range 4 {
			p, q, r, s := d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b]
			w, x, y, z := p+r, p-r, q>>1-s, q+s>>1
			d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b] = w+z, x+y, x-y, w-z
		}
	}
}

func hadamard(d *[16]int) {
	for pass := range 2 {
		a, b := 4, 1
		if pass == 1 {
			a, b = 1, 4
		}
		for i := range 4 {
			p, q, r, s := d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b]
			d[i*a], d[i*a+b], d[i*a+2*b], d[i*a+3*b] = p+q+r+s, p+q-r-s, p-q-r+s, p-q+r-s
		}
	}
}

// block codes one 16x16 block.
func (e *encoder) block(mx, my int, inter bool) {
	w := &e.w
	var pred [256]int
	mode := [3]int{2, 1, 0}[e.best(0, mx, my, 16, pred[:])]
	var luma [16][16]int // coefficients by place, row by row
	var dc [16]int
	qbits, m := 15+e.qp/6, quant[e.qp%6]
	any := false
	for by := range 4 {
		for bx := range 4 {
			d := &luma[by*4+bx]
			for i := range 16 {
				x, y := bx*4+i%4, by*4+i/4
				d[i] = int(e.last.Y[(my*16+y)*e.step[0]+mx*16+x]) - pred[y*16+x]
			}
			forward(d)
			dc[by*4+bx] = d[0]
			d[0] = 0
			for i := 1; i < 16; i++ {
				d[i] = divide(d[i], m[kind(i)], 1<<qbits/3, qbits)
				any = any || d[i] != 0
			}
		}
	}
	hadamard(&dc)
	for i := range dc {
		dc[i] = divide((dc[i]+1)>>1, m[0], 1<<(qbits+1)/3, qbits+1)
	}

	// Chroma.
	qc := chromaQP[e.qp]
	cbits, cm := 15+qc/6, quant[qc%6]
	var cpred [2][64]int
	cmode := e.best(1, mx, my, 8, cpred[0][:])
	e.predict(2, mx, my, 8, cmode, cpred[1][:])
	var chroma [2][4][16]int
	var cdc [2][4]int
	ccbp := 0
	for c := range 2 {
		src := [2][]byte{e.last.Cb, e.last.Cr}[c]
		for b := range 4 {
			d := &chroma[c][b]
			for i := range 16 {
				x, y := b%2*4+i%4, b/2*4+i/4
				d[i] = int(src[(my*8+y)*e.step[1]+mx*8+x]) - cpred[c][y*8+x]
			}
			forward(d)
			cdc[c][b] = d[0]
			d[0] = 0
			for i := 1; i < 16; i++ {
				if d[i] = divide(d[i], cm[kind(i)], 1<<cbits/3, cbits); d[i] != 0 {
					ccbp = 2
				}
			}
		}
		p, q, r, s := cdc[c][0], cdc[c][1], cdc[c][2], cdc[c][3]
		cdc[c] = [4]int{p + q + r + s, p - q + r - s, p + q - r - s, p - q - r + s}
		for i := range 4 {
			if cdc[c][i] = divide(cdc[c][i], cm[0], 1<<(cbits+1)/3, cbits+1); cdc[c][i] != 0 {
				ccbp = max(ccbp, 1)
			}
		}
	}

	kindOf := 1 + mode + 4*ccbp
	if any {
		kindOf += 12
	}
	if inter {
		kindOf += 5
	}
	w.ue(kindOf)
	w.ue(cmode)
	w.se(0)
	scan := func(d *[16]int, from int) (out [16]int) {
		for i := from; i < 16; i++ {
			out[i-from] = d[zigzag[i]]
		}
		return
	}
	lined := scan(&dc, 0)
	w.residual(lined[:], e.neighbors(0, mx*4, my*4, 4))
	for _, at := range blockAt {
		x, y := mx*4+at[0], my*4+at[1]
		n := 0
		if any {
			lined = scan(&luma[at[1]*4+at[0]], 1)
			n = w.residual(lined[:15], e.neighbors(0, x, y, 4))
		}
		e.count[0][y*e.mbw*4+x] = uint8(n)
	}
	if ccbp > 0 {
		w.residual(cdc[0][:], -1)
		w.residual(cdc[1][:], -1)
	}
	for c := range 2 {
		for b := range 4 {
			x, y, n := mx*2+b%2, my*2+b/2, 0
			if ccbp == 2 {
				lined = scan(&chroma[c][b], 1)
				n = w.residual(lined[:15], e.neighbors(c+1, x, y, 2))
			}
			e.count[c+1][y*e.mbw*2+x] = uint8(n)
		}
	}

	// Decode it again, for the blocks that are guessed from this one.
	put := func(c, x, y, guess, d int) {
		e.rec[c][y*e.step[c]+x] = byte(min(max(guess+(d+32)>>6, 0), 255))
	}
	hadamard(&dc)
	u := unquant[e.qp%6]
	for b := range 16 {
		d := &luma[b]
		for i := 1; i < 16; i++ {
			d[i] = d[i] * u[kind(i)] << (e.qp / 6)
		}
		if s := e.qp / 6; s >= 2 {
			d[0] = dc[b] * u[0] << (s - 2)
		} else {
			d[0] = (dc[b]*u[0] + 1<<(1-s)) >> (2 - s)
		}
		inverse(d)
		for i := range 16 {
			x, y := b%4*4+i%4, b/4*4+i/4
			put(0, mx*16+x, my*16+y, pred[y*16+x], d[i])
		}
	}
	u = unquant[qc%6]
	for c := range 2 {
		p, q, r, s := cdc[c][0], cdc[c][1], cdc[c][2], cdc[c][3]
		for b, v := range [4]int{p + q + r + s, p - q + r - s, p + q - r - s, p - q - r + s} {
			d := &chroma[c][b]
			for i := 1; i < 16; i++ {
				d[i] = d[i] * u[kind(i)] << (qc / 6)
			}
			d[0] = v * u[0] << (qc / 6) >> 1
			inverse(d)
			for i := range 16 {
				x, y := b%2*4+i%4, b/2*4+i/4
				put(c+1, mx*8+x, my*8+y, cpred[c][y*8+x], d[i])
			}
		}
	}
}

// neighbors is the average number of coefficients in the blocks left of and
// above a 4x4 block; n is how many there are across a 16x16 one.
func (e *encoder) neighbors(c, x, y, n int) int {
	w := e.mbw * n
	switch {
	case x > 0 && y > 0:
		return (int(e.count[c][y*w+x-1]) + int(e.count[c][(y-1)*w+x]) + 1) >> 1
	case x > 0:
		return int(e.count[c][y*w+x-1])
	case y > 0:
		return int(e.count[c][(y-1)*w+x])
	}
	return 0
}

// ---- bits ----

type bitWriter struct {
	b    []byte
	acc  uint64
	have int
}

func (w *bitWriter) u(v, n int) {
	w.acc = w.acc<<n | uint64(v)&(1<<n-1)
	for w.have += n; w.have >= 8; w.have -= 8 {
		w.b = append(w.b, byte(w.acc>>(w.have-8)))
	}
}

func (w *bitWriter) ue(v int) {
	n := bits.Len(uint(v + 1))
	w.u(0, n-1)
	w.u(v+1, n)
}

func (w *bitWriter) se(v int) {
	if v > 0 {
		w.ue(2*v - 1)
	} else {
		w.ue(-2 * v)
	}
}

// nal ends the data and makes it a NAL unit.
func (w *bitWriter) nal(header byte) []byte {
	w.u(1, 1)
	if w.have > 0 {
		w.u(0, 8-w.have)
	}
	out := make([]byte, 1, len(w.b)+len(w.b)/64+1)
	out[0] = header
	zeros := 0
	for _, b := range w.b {
		if zeros == 2 && b <= 3 {
			out, zeros = append(out, 3), 0
		}
		if out = append(out, b); b == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// residual writes coefficients with CAVLC (9.2 of the standard) and returns
// how many are not zero. near picks the table; -1 is for chroma DC.
func (w *bitWriter) residual(c []int, near int) int {
	var level, run [16]int // from the last coefficient to the first
	n, ones, zeros := 0, 0, 0
	last := len(c) - 1
	for last >= 0 && c[last] == 0 {
		last--
	}
	for i := last; i >= 0; i-- {
		if c[i] == 0 {
			run[n-1]++
			zeros++
			continue
		}
		level[n] = c[i]
		n++
	}
	for ones < min(n, 3) && (level[ones] == 1 || level[ones] == -1) {
		ones++
	}
	switch {
	case near < 0:
		w.u(tokenBitsDC[n*4+ones], tokenLenDC[n*4+ones])
	case near >= 8:
		if n == 0 {
			w.u(3, 6)
		} else {
			w.u((n-1)*4+ones, 6)
		}
	default:
		t := [8]int{0, 0, 1, 1, 2, 2, 2, 2}[near]
		w.u(tokenBits[t][n*4+ones], tokenLen[t][n*4+ones])
	}
	if n == 0 {
		return 0
	}
	for i := range ones {
		w.u(b2i(level[i] < 0), 1)
	}
	suffix := 0
	if n > 10 && ones < 3 {
		suffix = 1
	}
	for i := ones; i < n; i++ {
		v := level[i]
		code := 2*v - 2
		if v < 0 {
			code = -2*v - 1
		}
		if i == ones && ones < 3 {
			code -= 2
		}
		switch {
		case suffix == 0 && code < 14:
			w.u(1, code+1)
		case suffix == 0 && code < 30:
			w.u(1, 15)
			w.u(code-14, 4)
		case suffix > 0 && code < 15<<suffix:
			w.u(1, code>>suffix+1)
			w.u(code&(1<<suffix-1), suffix)
		default:
			code -= 15 << suffix
			if suffix == 0 {
				code -= 15
			}
			w.u(1, 16)
			w.u(min(code, 4095), 12)
		}
		if suffix == 0 {
			suffix = 1
		}
		if max(v, -v) > 3<<(suffix-1) && suffix < 6 {
			suffix++
		}
	}
	if n < len(c) {
		if near < 0 {
			w.u(zerosBitsDC[n-1][zeros], zerosLenDC[n-1][zeros])
		} else {
			w.u(zerosBits[n-1][zeros], zerosLen[n-1][zeros])
		}
	}
	for i := 0; i < n-1 && zeros > 0; i++ {
		t := min(zeros, 7) - 1
		w.u(runBits[t][run[i]], runLen[t][run[i]])
		zeros -= run[i]
	}
	return n
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Tables 9-5 and 9-7 to 9-10: lengths and bits of the codes. Tokens are by
// four times the number of coefficients plus the trailing ones.
var (
	tokenLenDC  = []int{2, 0, 0, 0, 6, 1, 0, 0, 6, 6, 3, 0, 6, 7, 7, 6, 6, 8, 8, 7}
	tokenBitsDC = []int{1, 0, 0, 0, 7, 1, 0, 0, 4, 6, 1, 0, 3, 3, 2, 5, 2, 3, 2, 0}
	tokenLen    = [3][]int{
		{1, 0, 0, 0, 6, 2, 0, 0, 8, 6, 3, 0, 9, 8, 7, 5, 10, 9, 8, 6, 11, 10, 9, 7, 13, 11, 10, 8, 13, 13, 11, 9, 13, 13, 13, 10,
			14, 14, 13, 11, 14, 14, 14, 13, 15, 15, 14, 14, 15, 15, 15, 14, 16, 15, 15, 15, 16, 16, 16, 15, 16, 16, 16, 16, 16, 16, 16, 16},
		{2, 0, 0, 0, 6, 2, 0, 0, 6, 5, 3, 0, 7, 6, 6, 4, 8, 6, 6, 4, 8, 7, 7, 5, 9, 8, 8, 6, 11, 9, 9, 6, 11, 11, 11, 7,
			12, 11, 11, 9, 12, 12, 12, 11, 12, 12, 12, 11, 13, 13, 13, 12, 13, 13, 13, 13, 13, 14, 13, 13, 14, 14, 14, 13, 14, 14, 14, 14},
		{4, 0, 0, 0, 6, 4, 0, 0, 6, 5, 4, 0, 6, 5, 5, 4, 7, 5, 5, 4, 7, 5, 5, 4, 7, 6, 6, 4, 7, 6, 6, 4, 8, 7, 7, 5,
			8, 8, 7, 6, 9, 8, 8, 7, 9, 9, 8, 8, 9, 9, 9, 8, 10, 9, 9, 9, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10, 10},
	}
	tokenBits = [3][]int{
		{1, 0, 0, 0, 5, 1, 0, 0, 7, 4, 1, 0, 7, 6, 5, 3, 7, 6, 5, 3, 7, 6, 5, 4, 15, 6, 5, 4, 11, 14, 5, 4, 8, 10, 13, 4,
			15, 14, 9, 4, 11, 10, 13, 12, 15, 14, 9, 12, 11, 10, 13, 8, 15, 1, 9, 12, 11, 14, 13, 8, 7, 10, 9, 12, 4, 6, 5, 8},
		{3, 0, 0, 0, 11, 2, 0, 0, 7, 7, 3, 0, 7, 10, 9, 5, 7, 6, 5, 4, 4, 6, 5, 6, 7, 6, 5, 8, 15, 6, 5, 4, 11, 14, 13, 4,
			15, 10, 9, 4, 11, 14, 13, 12, 8, 10, 9, 8, 15, 14, 13, 12, 11, 10, 9, 12, 7, 11, 6, 8, 9, 8, 10, 1, 7, 6, 5, 4},
		{15, 0, 0, 0, 15, 14, 0, 0, 11, 15, 13, 0, 8, 12, 14, 12, 15, 10, 11, 11, 11, 8, 9, 10, 9, 14, 13, 9, 8, 10, 9, 8, 15, 14, 13, 13,
			11, 14, 10, 12, 15, 10, 13, 12, 11, 14, 9, 12, 8, 10, 13, 8, 13, 7, 9, 12, 9, 12, 11, 10, 5, 8, 7, 6, 1, 4, 3, 2},
	}
	zerosLen = [15][]int{
		{1, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 9}, {3, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 6, 6, 6, 6},
		{4, 3, 3, 3, 4, 4, 3, 3, 4, 5, 5, 6, 5, 6}, {5, 3, 4, 4, 3, 3, 3, 4, 3, 4, 5, 5, 5}, {4, 4, 4, 3, 3, 3, 3, 3, 4, 5, 4, 5},
		{6, 5, 3, 3, 3, 3, 3, 3, 4, 3, 6}, {6, 5, 3, 3, 3, 2, 3, 4, 3, 6}, {6, 4, 5, 3, 2, 2, 3, 3, 6}, {6, 6, 4, 2, 2, 3, 2, 5},
		{5, 5, 3, 2, 2, 2, 4}, {4, 4, 3, 3, 1, 3}, {4, 4, 2, 1, 3}, {3, 3, 1, 2}, {2, 2, 1}, {1, 1},
	}
	zerosBits = [15][]int{
		{1, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 1}, {7, 6, 5, 4, 3, 5, 4, 3, 2, 3, 2, 3, 2, 1, 0},
		{5, 7, 6, 5, 4, 3, 4, 3, 2, 3, 2, 1, 1, 0}, {3, 7, 5, 4, 6, 5, 4, 3, 3, 2, 2, 1, 0}, {5, 4, 3, 7, 6, 5, 4, 3, 2, 1, 1, 0},
		{1, 1, 7, 6, 5, 4, 3, 2, 1, 1, 0}, {1, 1, 5, 4, 3, 3, 2, 1, 1, 0}, {1, 1, 1, 3, 3, 2, 2, 1, 0}, {1, 0, 1, 3, 2, 1, 1, 1},
		{1, 0, 1, 3, 2, 1, 1}, {0, 1, 1, 2, 1, 3}, {0, 1, 1, 1, 1}, {0, 1, 1, 1}, {0, 1, 1}, {0, 1},
	}
	zerosLenDC  = [3][]int{{1, 2, 3, 3}, {1, 2, 2}, {1, 1}}
	zerosBitsDC = [3][]int{{1, 1, 1, 0}, {1, 1, 0}, {1, 0}}
	runLen      = [7][]int{{1, 1}, {1, 2, 2}, {2, 2, 2, 2}, {2, 2, 2, 3, 3}, {2, 2, 3, 3, 3, 3}, {2, 3, 3, 3, 3, 3, 3},
		{3, 3, 3, 3, 3, 3, 3, 4, 5, 6, 7, 8, 9, 10, 11}}
	runBits = [7][]int{{1, 0}, {1, 1, 0}, {3, 2, 1, 0}, {3, 2, 1, 1, 0}, {3, 2, 3, 2, 1, 0}, {3, 0, 1, 3, 2, 5, 4},
		{7, 6, 5, 4, 3, 2, 1, 1, 1, 1, 1, 1, 1, 1, 1}}
)
