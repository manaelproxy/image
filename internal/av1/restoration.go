// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package av1

import "slices"

// Constants of Section 3 that the loop restoration syntax and process
// use.
const (
	wienerCoeffs      = 3  // WIENER_COEFFS
	sgrprojParamsBits = 4  // SGRPROJ_PARAMS_BITS
	sgrprojPrjSubexpK = 4  // SGRPROJ_PRJ_SUBEXP_K
	sgrprojPrjBits    = 7  // SGRPROJ_PRJ_BITS
	sgrprojRstBits    = 4  // SGRPROJ_RST_BITS
	sgrprojMtableBits = 20 // SGRPROJ_MTABLE_BITS
	sgrprojRecipBits  = 12 // SGRPROJ_RECIP_BITS
	sgrprojSgrBits    = 8  // SGRPROJ_SGR_BITS
)

// The ranges and the references that read_lr_unit() (Section 5.11.58)
// codes the coefficients of a unit within and against: Wiener_Taps_Min,
// Wiener_Taps_Max and Wiener_Taps_K, Sgrproj_Xqd_Min and
// Sgrproj_Xqd_Max, and Wiener_Taps_Mid and Sgrproj_Xqd_Mid, which
// decode_tile() (Section 5.11.2) starts the references of each tile at.
var (
	wienerTapsMin = [wienerCoeffs]int{-5, -23, -17}
	wienerTapsMax = [wienerCoeffs]int{10, 8, 46}
	wienerTapsK   = [wienerCoeffs]int{1, 2, 3}
	wienerTapsMid = [wienerCoeffs]int8{3, -7, 15}
	sgrprojXqdMin = [2]int{-96, -32}
	sgrprojXqdMax = [2]int{31, 95}
	sgrprojXqdMid = [2]int8{-32, 31}
)

// sgrParams is Sgr_Params of Section 7.17.3: for each set, the radius
// and eps of the first box filter and then of the second.
var sgrParams = [1 << sgrprojParamsBits][4]int32{
	{2, 12, 1, 4}, {2, 15, 1, 6}, {2, 18, 1, 8}, {2, 21, 1, 9},
	{2, 24, 1, 10}, {2, 29, 1, 11}, {2, 36, 1, 12}, {2, 45, 1, 13},
	{2, 56, 1, 14}, {2, 68, 1, 15}, {0, 0, 1, 5}, {0, 0, 1, 8},
	{0, 0, 1, 11}, {0, 0, 1, 14}, {2, 30, 0, 0}, {2, 75, 0, 0},
}

// lrUnit holds what read_lr_unit() codes for one loop restoration unit
// of a plane: LrType, LrWiener, the coefficients of the vertical and
// then the horizontal filter, LrSgrSet and LrSgrXqd.
type lrUnit struct {
	typ    RestorationType
	wiener [2][wienerCoeffs]int8
	sgrSet uint8
	sgrXqd [2]int8
}

// lrPlane holds the loop restoration units of one plane, rows × cols
// of them in rows, each of unitSize samples of the plane, except the
// last of each row and column, which takes the rest of the plane.
type lrPlane struct {
	units      []lrUnit
	rows, cols int
	unitSize   int
}

// countUnitsInFrame is count_units_in_frame() of Section 5.11.57.
func countUnitsInFrame(unitSize, frameSize int) int {
	return max((frameSize+unitSize>>1)/unitSize, 1)
}

// initRestoration allocates the loop restoration units of each plane
// whose FrameRestorationType is not RESTORE_NONE, which read_lr() codes
// and the loop restoration process reads. A frame that allows intra
// block copy codes no units, and lr_params() (Section 5.9.20) codes no
// FrameRestorationType for it.
func (f *frameState) initRestoration() {
	l := &f.hdr.LoopRestoration
	if !l.UsesLr || f.hdr.AllowIntraBC {
		return
	}
	for p := range f.numPlanes {
		if l.Type[p] == RestoreNone {
			continue
		}
		subX, subY := f.planeSubsampling(p)
		size := l.Size[p]
		rows := countUnitsInFrame(size, (f.hdr.FrameHeight+subY)>>subY)
		cols := countUnitsInFrame(size, (f.hdr.UpscaledWidth+subX)>>subX)
		f.lr[p] = lrPlane{units: make([]lrUnit, rows*cols), rows: rows, cols: cols, unitSize: size}
	}
}

// restores reports whether the loop restoration process filters any
// plane of the frame: whether any plane has restoration units.
func (f *frameState) restores() bool {
	return f.lr[0].units != nil || f.lr[1].units != nil || f.lr[2].units != nil
}

// resetLRRefs sets RefLrWiener and RefSgrXqd to Wiener_Taps_Mid and
// Sgrproj_Xqd_Mid, as decode_tile() (Section 5.11.2) does at the start
// of each tile.
func (t *tileCoder) resetLRRefs() {
	for p := range t.refLrWiener {
		t.refLrWiener[p] = [2][wienerCoeffs]int8{wienerTapsMid, wienerTapsMid}
		t.refSgrXqd[p] = sgrprojXqdMid
	}
}

// readLR codes read_lr(), Section 5.11.57, for the superblock at r, c:
// read_lr_unit() for each restoration unit that lrUnitsIn gives for it.
// In a frame that allows intra block copy it codes nothing.
func (t *tileCoder) readLR(r, c int) {
	f := t.f
	if f.hdr.AllowIntraBC {
		return
	}
	for p := range f.numPlanes {
		lp := &f.lr[p]
		if lp.units == nil {
			continue
		}
		rowStart, rowEnd, colStart, colEnd := f.lrUnitsIn(p, r, c)
		for row := rowStart; row < rowEnd; row++ {
			for col := colStart; col < colEnd; col++ {
				t.readLRUnit(p, &lp.units[row*lp.cols+col])
			}
		}
	}
}

// lrUnitsIn returns the rows and the columns of the restoration units of
// plane p, which has them, that read_lr() codes in the superblock at r,
// c: those whose first sample lies in the superblock, the columns of
// a frame that uses superres counted in the frame that the upscaling
// process widens to UpscaledWidth.
func (f *frameState) lrUnitsIn(p, r, c int) (rowStart, rowEnd, colStart, colEnd int) {
	lp := &f.lr[p]
	subX, subY := f.planeSubsampling(p)
	n4, size := f.sbSize4, lp.unitSize
	// MI_SIZE is 4 samples of luma.
	rowStart = (r*(4>>subY) + size - 1) / size
	rowEnd = min(lp.rows, ((r+n4)*(4>>subY)+size-1)/size)
	num, den := 4>>subX, size
	if f.hdr.UseSuperres {
		num, den = (4>>subX)*f.hdr.SuperresDenom, size*superresNum
	}
	colStart = (c*num + den - 1) / den
	colEnd = min(lp.cols, ((c+n4)*num+den-1)/den)
	return rowStart, rowEnd, colStart, colEnd
}

// readLRUnit codes read_lr_unit(), Section 5.11.58, for the unit u of
// plane p: it reads the unit into u, or writes the unit that u holds,
// which the encoder has set. Where the syntax codes no value, the first
// coefficient of a chroma Wiener filter and the projection coefficient
// of a box filter whose radius is 0, it sets in u the value that the
// syntax derives, in either direction.
func (t *tileCoder) readLRUnit(p int, u *lrUnit) {
	typ := u.typ
	switch t.f.hdr.LoopRestoration.Type[p] {
	case RestoreWiener:
		if t.dec == nil && typ != RestoreNone && typ != RestoreWiener {
			panic("av1: encoder chose a restoration type the syntax cannot code")
		}
		if t.symbol(t.cdf.useWiener[:], b2i(typ == RestoreWiener)) != 0 {
			typ = RestoreWiener
		} else {
			typ = RestoreNone
		}
	case RestoreSgrproj:
		if t.dec == nil && typ != RestoreNone && typ != RestoreSgrproj {
			panic("av1: encoder chose a restoration type the syntax cannot code")
		}
		if t.symbol(t.cdf.useSgrproj[:], b2i(typ == RestoreSgrproj)) != 0 {
			typ = RestoreSgrproj
		} else {
			typ = RestoreNone
		}
	default:
		if t.dec == nil && typ > RestoreSgrproj {
			panic("av1: encoder chose a restoration type the syntax cannot code")
		}
		typ = RestorationType(t.symbol(t.cdf.restorationType[:], int(typ)))
	}
	u.typ = typ
	switch typ {
	case RestoreWiener:
		for pass := range 2 {
			first := 0
			if p > 0 {
				first, u.wiener[pass][0] = 1, 0
			}
			for j := first; j < wienerCoeffs; j++ {
				ref := &t.refLrWiener[p][pass][j]
				v := t.signedSubexpRef(wienerTapsMin[j], wienerTapsMax[j]+1, wienerTapsK[j], int(*ref), int(u.wiener[pass][j]))
				u.wiener[pass][j], *ref = int8(v), int8(v)
			}
		}
		if t.uses != nil {
			t.uses.wiener++
		}
	case RestoreSgrproj:
		if t.dec == nil && u.sgrSet >= 1<<sgrprojParamsBits {
			panic("av1: encoder chose a self guided filter set the syntax cannot code")
		}
		u.sgrSet = uint8(t.literal(sgrprojParamsBits, int(u.sgrSet)))
		ref := &t.refSgrXqd[p]
		for i := range 2 {
			lo, hi := sgrprojXqdMin[i], sgrprojXqdMax[i]
			v := 0
			switch {
			case sgrParams[u.sgrSet][2*i] != 0:
				v = t.signedSubexpRef(lo, hi+1, sgrprojPrjSubexpK, int(ref[i]), int(u.sgrXqd[i]))
			case i == 1:
				v = min(max(1<<sgrprojPrjBits-int(ref[0]), lo), hi)
			}
			u.sgrXqd[i], ref[i] = int8(v), int8(v)
		}
		if t.uses != nil {
			t.uses.sgrproj++
		}
	}
}

// signedSubexpRef codes decode_signed_subexp_with_ref_bool( low, high,
// k, r ) of Section 5.11.58, through
// decode_unsigned_subexp_with_ref_bool(): it reads a value from low to
// high - 1, or writes v, which must lie in that range. It returns the
// value.
func (t *tileCoder) signedSubexpRef(low, high, k, r, v int) int {
	mx := high - low
	r -= low
	// x is the value that decode_subexp_bool() codes, which the writing
	// direction finds by undoing inverse_recenter().
	x := 0
	if t.dec == nil {
		if v < low || v >= high {
			panic("av1: encoder chose a restoration coefficient the syntax cannot code")
		}
		if v -= low; r<<1 <= mx {
			x = recenter(r, v)
		} else {
			x = recenter(mx-1-r, mx-1-v)
		}
	}
	x = t.subexp(mx, k, x)
	if r<<1 <= mx {
		return low + inverseRecenter(r, x)
	}
	return low + mx - 1 - inverseRecenter(mx-1-r, x)
}

// subexp codes decode_subexp_bool( numSyms, k ) of Section 5.11.58: it
// reads a value less than numSyms, or writes x. It returns the value.
func (t *tileCoder) subexp(numSyms, k, x int) int {
	i, mk := 0, 0
	for {
		b2 := k
		if i > 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return mk + t.ns(numSyms-mk, x-mk)
		}
		// subexp_more_bools
		if !t.bit(x >= mk+a) {
			return mk + t.literal(b2, x-mk)
		}
		i++
		mk += a
	}
}

// inverseRecenter is inverse_recenter() of Section 5.9.28.
func inverseRecenter(r, v int) int {
	switch {
	case v > 2*r:
		return v
	case v&1 != 0:
		return r - (v+1)>>1
	}
	return r + v>>1
}

// recenter returns the v for which inverseRecenter( r, v ) is x, for
// x and r of at least 0.
func recenter(r, x int) int {
	switch {
	case x > 2*r:
		return x
	case x >= r:
		return (x - r) << 1
	}
	return (r-x)<<1 - 1
}

// loopRestore is the loop restoration process of Section 7.17, with
// UpscaledCdefFrame in f.cur and UpscaledCurrFrame in curr: it filters
// each plane that has restoration units into LrFrame, which then takes
// the place of f.cur. LrFrame starts as a copy of UpscaledCdefFrame,
// so that the samples of a unit whose LrType is RESTORE_NONE keep their
// values.
//
// The process runs the loop restore block process of Section 7.17.1 on
// each 4 × 4 block of luma samples and the chroma samples at the same
// place. Its output depends on the block only through the stripe that
// holds it, StripeStartY and StripeEndY, and the unit it lies in, and
// the samples of a block lie in one of each, so that the process runs
// on each part of a plane that lies in one stripe and one unit at once,
// as the note in Section 7.17.1 allows. The stripes, 64 luma rows high
// and the first 8 rows shorter, start at a row of the plane that is
// even, so that a part starts at an even row as each block does, which
// the first box filter of Section 7.17.3 depends on. A unit holds
// whole stripes: unitRow is set from the row 8 luma samples below the
// block, so that the units of a column start where stripes start.
func (f *frameState) loopRestore(curr *[3]plane) {
	var s lrScratch
	for p := range f.numPlanes {
		lp := &f.lr[p]
		if lp.units == nil || !slices.ContainsFunc(lp.units, func(u lrUnit) bool { return u.typ != RestoreNone }) {
			continue
		}
		subX, subY := f.planeSubsampling(p)
		planeW := (f.hdr.UpscaledWidth + subX) >> subX
		planeH := (f.hdr.FrameHeight + subY) >> subY
		out := plane{pix: slices.Clone(f.cur[p].pix), stride: f.cur[p].stride}
		src := lrSource{cdef: &f.cur[p], curr: &curr[p], endX: planeW - 1, endY: planeH - 1}
		off := 8 >> subY
		for y0 := 0; y0 < planeH; {
			stripeNum := (y0 + off) / (64 >> subY)
			src.stripeStart = (stripeNum*64 - 8) >> subY
			src.stripeEnd = src.stripeStart + 64>>subY - 1
			y1 := min(planeH, src.stripeEnd+1)
			unitRow := min(lp.rows-1, (y0+off)/lp.unitSize)
			for unitCol := range lp.cols {
				u := &lp.units[unitRow*lp.cols+unitCol]
				if u.typ == RestoreNone {
					continue
				}
				x0 := unitCol * lp.unitSize
				x1 := x0 + lp.unitSize
				if unitCol == lp.cols-1 {
					x1 = planeW
				}
				f.restoreBlock(&out, &src, u, x0, y0, x1-x0, y1-y0, &s)
			}
			y0 = y1
		}
		f.cur[p] = out
	}
}

// lrSource is what the get source sample process of Section 7.17.6
// reads for one stripe of a plane: UpscaledCdefFrame and
// UpscaledCurrFrame of the plane, PlaneEndX and PlaneEndY, and
// StripeStartY and StripeEndY.
type lrSource struct {
	cdef, curr             *plane
	endX, endY             int
	stripeStart, stripeEnd int
}

// row returns the row of samples that the get source sample process
// reads for row y, from its first column.
func (s *lrSource) row(y int) []uint16 {
	y = min(max(y, 0), s.endY)
	switch {
	case y < s.stripeStart:
		y = max(s.stripeStart-2, y)
		return s.curr.pix[y*s.curr.stride:]
	case y > s.stripeEnd:
		y = min(s.stripeEnd+2, y)
		return s.curr.pix[y*s.curr.stride:]
	}
	return s.cdef.pix[y*s.cdef.stride:]
}

// lrPad is how many samples past each side of a block the filters of
// loop restoration read: the 7 taps of a Wiener filter reach 3, and the
// box filters of radius 2 reach 3 from A and B, which are prepared one
// sample past the block.
const lrPad = 3

// lrScratch holds the arrays of the filters of loop restoration, which
// loopRestore reuses from block to block.
type lrScratch struct {
	// src holds the samples that the get source sample process returns
	// around a block, lrPad past each side of it.
	src []int32
	// inter is the intermediate array of the Wiener filter process.
	inter []int32
	// a, b and flt are A, B and the output F of the box filter process,
	// for each pass.
	a, b []int32
	flt  [2][]int32
}

// grow returns buf, or a new slice in its place if it is shorter than
// n, with n elements.
func grow(buf []int32, n int) []int32 {
	if cap(buf) < n {
		return make([]int32, n)
	}
	return buf[:n]
}

// restoreBlock runs the filter of the unit u on the block of w × h
// samples of the plane at x, y, which lies in the stripe of src and in
// the unit, writing the samples it filters to out, LrFrame.
func (f *frameState) restoreBlock(out *plane, src *lrSource, u *lrUnit, x, y, w, h int, s *lrScratch) {
	sw := w + 2*lrPad
	s.src = grow(s.src, sw*(h+2*lrPad))
	for r := range h + 2*lrPad {
		row := src.row(y - lrPad + r)
		dst := s.src[r*sw:][:sw]
		for c := range dst {
			dst[c] = int32(row[min(max(x-lrPad+c, 0), src.endX)])
		}
	}
	if u.typ == RestoreWiener {
		f.wienerFilter(out, u, x, y, w, h, s)
	} else {
		f.selfGuidedFilter(out, u, x, y, w, h, s)
	}
}

// wienerCoefficients is the Wiener coefficient process of Section
// 7.17.5: the 7 taps of the symmetric filter whose first three are
// coeff and whose taps sum to 128.
func wienerCoefficients(coeff [wienerCoeffs]int8) [7]int32 {
	var filter [7]int32
	filter[3] = 128
	for i, c := range coeff {
		filter[i], filter[6-i] = int32(c), int32(c)
		filter[3] -= 2 * int32(c)
	}
	return filter
}

// wienerFilter is the Wiener filter process of Section 7.17.4, for the
// block of w × h samples at x, y whose source samples s.src holds,
// with the rounding variables of Section 7.11.3.2 for isCompound 0.
func (f *frameState) wienerFilter(out *plane, u *lrUnit, x, y, w, h int, s *lrScratch) {
	round0, round1 := 3, 11
	if f.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	vf, hf := wienerCoefficients(u.wiener[0]), wienerCoefficients(u.wiener[1])
	offset := int32(1) << (f.bitDepth + filterBits - round0 - 1)
	limit := int32(1)<<(f.bitDepth+1+filterBits-round0) - 1
	sw := w + 2*lrPad
	s.inter = grow(s.inter, w*(h+2*lrPad))
	for r := range h + 2*lrPad {
		in := s.src[r*sw:][:sw]
		inter := s.inter[r*w:][:w]
		for c := range inter {
			t := in[c:][:7]
			sum := hf[0]*t[0] + hf[1]*t[1] + hf[2]*t[2] + hf[3]*t[3] + hf[4]*t[4] + hf[5]*t[5] + hf[6]*t[6]
			inter[c] = min(max(round2(sum, round0), -offset), limit-offset)
		}
	}
	maxV := int32(1)<<f.bitDepth - 1
	for r := range h {
		dst := out.pix[(y+r)*out.stride+x:][:w]
		for c := range dst {
			sum := int32(0)
			for t, v := range vf {
				sum += v * s.inter[(r+t)*w+c]
			}
			dst[c] = uint16(min(max(round2(sum, round1), 0), maxV))
		}
	}
}

// selfGuidedFilter is the self guided filter process of Section 7.17.2,
// for the block of w × h samples at x, y whose source samples s.src
// holds.
func (f *frameState) selfGuidedFilter(out *plane, u *lrUnit, x, y, w, h int, s *lrScratch) {
	params := &sgrParams[u.sgrSet]
	for pass := range 2 {
		if params[2*pass] != 0 {
			f.boxFilter(w, h, params[2*pass], params[2*pass+1], pass, s)
		}
	}
	w0, w1 := int32(u.sgrXqd[0]), int32(u.sgrXqd[1])
	w2 := 1<<sgrprojPrjBits - w0 - w1
	maxV := int32(1)<<f.bitDepth - 1
	sw := w + 2*lrPad
	for i := range h {
		in := s.src[(i+lrPad)*sw+lrPad:][:w]
		dst := out.pix[(y+i)*out.stride+x:][:w]
		for j := range dst {
			// UpscaledCdefFrame, which s.src holds inside the stripe.
			u := in[j] << sgrprojRstBits
			v := w1 * u
			if params[0] != 0 {
				v += w0 * s.flt[0][i*w+j]
			} else {
				v += w0 * u
			}
			if params[2] != 0 {
				v += w2 * s.flt[1][i*w+j]
			} else {
				v += w2 * u
			}
			sv := round2(v, sgrprojRstBits+sgrprojPrjBits)
			dst[j] = uint16(min(max(sv, 0), maxV))
		}
	}
}

// boxFilter is the box filter process of Section 7.17.3 of pass, with
// radius r and eps, for the block of w × h samples whose source samples
// s.src holds, which sets s.flt[ pass ] to F. A and B are kept in rows
// of w + 2 entries, from row and column -1, and in the first pass only
// at the odd rows, the only ones that F reads.
func (f *frameState) boxFilter(w, h int, r, eps int32, pass int, s *lrScratch) {
	n := (2*r + 1) * (2*r + 1)
	n2e := n * n * eps
	sc := int64((1<<sgrprojMtableBits + n2e/2) / n2e)
	oneOverN := int64((1<<sgrprojRecipBits + n/2) / n)
	sw := w + 2*lrPad
	aw := w + 2
	s.a = grow(s.a, aw*(h+2))
	s.b = grow(s.b, aw*(h+2))
	shiftA, shiftB := 2*(f.bitDepth-8), f.bitDepth-8
	for i := -1; i <= h; i++ {
		if pass == 0 && i&1 == 0 {
			continue
		}
		for j := -1; j <= w; j++ {
			var a, b int32
			for dy := -r; dy <= r; dy++ {
				row := s.src[(i+lrPad+int(dy))*sw+j+lrPad-int(r):][:2*r+1]
				for _, c := range row {
					a += c * c
					b += c
				}
			}
			a = round2u(a, shiftA)
			d := round2u(b, shiftB)
			p := max(0, int64(a)*int64(n)-int64(d)*int64(d))
			z := (p*sc + 1<<(sgrprojMtableBits-1)) >> sgrprojMtableBits
			var a2 int64
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = (z<<sgrprojSgrBits + z/2) / (z + 1)
			}
			b2 := (1<<sgrprojSgrBits - a2) * int64(b) * oneOverN
			k := (i+1)*aw + j + 1
			s.a[k] = int32(a2)
			s.b[k] = int32((b2 + 1<<(sgrprojRecipBits-1)) >> sgrprojRecipBits)
		}
	}
	s.flt[pass] = grow(s.flt[pass], w*h)
	flt := s.flt[pass]
	for i := range h {
		shift := 5
		if pass == 0 && i&1 != 0 {
			shift = 4
		}
		in := s.src[(i+lrPad)*sw+lrPad:][:w]
		// up, mid and down are the rows i - 1, i and i + 1 of A and B,
		// from column -1.
		up, mid, down := (i)*aw, (i+1)*aw, (i+2)*aw
		for j := range w {
			var a, b int32
			switch {
			case pass == 0 && i&1 != 0:
				a = 6*s.a[mid+j+1] + 5*(s.a[mid+j]+s.a[mid+j+2])
				b = 6*s.b[mid+j+1] + 5*(s.b[mid+j]+s.b[mid+j+2])
			case pass == 0:
				a = 6*(s.a[up+j+1]+s.a[down+j+1]) + 5*(s.a[up+j]+s.a[up+j+2]+s.a[down+j]+s.a[down+j+2])
				b = 6*(s.b[up+j+1]+s.b[down+j+1]) + 5*(s.b[up+j]+s.b[up+j+2]+s.b[down+j]+s.b[down+j+2])
			default:
				a = 4*(s.a[mid+j+1]+s.a[up+j+1]+s.a[down+j+1]+s.a[mid+j]+s.a[mid+j+2]) +
					3*(s.a[up+j]+s.a[up+j+2]+s.a[down+j]+s.a[down+j+2])
				b = 4*(s.b[mid+j+1]+s.b[up+j+1]+s.b[down+j+1]+s.b[mid+j]+s.b[mid+j+2]) +
					3*(s.b[up+j]+s.b[up+j+2]+s.b[down+j]+s.b[down+j+2])
			}
			flt[i*w+j] = round2(a*in[j]+b, sgrprojSgrBits+shift-sgrprojRstBits)
		}
	}
}

// round2u is Round2( x, n ) of Section 4.7 for n of 0 too.
func round2u(x int32, n int) int32 {
	if n == 0 {
		return x
	}
	return round2(x, n)
}
