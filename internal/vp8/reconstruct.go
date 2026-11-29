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

package vp8

// tokenContexts holds the non-zero contexts of RFC 6386, Section 13.3, for
// one row of blocks across a macroblock: 4 for Y, 2 each for U and V, and
// 1 for Y2. Each records whether the block before it in its column (above)
// or row (left) had any token other than an immediate dct_eob.
type tokenContexts struct {
	y    [4]bool
	u, v [2]bool
	y2   bool
}

// reconstructFrame decodes the residual of every macroblock from the token
// partitions and reconstructs the frame into d.y, d.u and d.v, in raster
// order, before loop filtering. Macroblock row r takes its tokens from
// partition r modulo the number of partitions, RFC 6386, Section 9.5.
func (d *decoder) reconstructFrame() error {
	above := make([]tokenContexts, d.mbw)
	var coeffs [25][16]int32
	for mby := range d.mbh {
		tp := &d.parts[mby%d.nParts]
		var left tokenContexts
		for mbx := range d.mbw {
			mb := &d.mbs[mby*d.mbw+mbx]
			a := &above[mbx]
			coeffs = [25][16]int32{}
			nonZero := false
			if mb.skip {
				// A macroblock without residual clears the contexts of
				// its blocks; a B_PRED one has no Y2 block, so it leaves
				// that context as it is.
				hasY2 := mb.yMode != predB
				*a = tokenContexts{y2: a.y2 && !hasY2}
				left = tokenContexts{y2: left.y2 && !hasY2}
			} else {
				nonZero = d.readResidual(tp, mb, a, &left, &coeffs)
			}
			// Section 15: the edges between subblocks are filtered when
			// the macroblock has residual data or uses B_PRED. As in the
			// reference decoder, a block has residual data when it has
			// any token other than an immediate dct_eob.
			mb.inner = nonZero || mb.yMode == predB
			d.reconstructMacroblock(mb, mbx, mby, &coeffs)
		}
		if tp.eof {
			return errUnexpectedEOF
		}
	}
	return nil
}

// readResidual reads the tokens of a macroblock, RFC 6386, Section 13,
// into coeffs, dequantized in raster order with the layout of
// macroblock.coeffs, and updates the contexts above and to the left. It
// reports whether any block has a token other than an immediate dct_eob.
func (d *decoder) readResidual(tp *boolDecoder, mb *mbInfo, a, l *tokenContexts, coeffs *[25][16]int32) bool {
	dq := &d.dequant[mb.segment]
	probs := &d.tokenProbs
	nonZero := false
	yType, first := blockTypeYWithDC, 0
	if mb.yMode != predB {
		nz := tp.readCoeffs(&coeffs[blockY2], &probs[blockTypeY2], ctxOf(a.y2, l.y2), 0, &dq.y2)
		a.y2, l.y2 = nz, nz
		nonZero = nz
		yType, first = blockTypeYAfterY2, 1
	}
	for b := range 16 {
		c, r := b%4, b/4
		nz := tp.readCoeffs(&coeffs[blockY+b], &probs[yType], ctxOf(a.y[c], l.y[r]), first, &dq.y)
		a.y[c], l.y[r] = nz, nz
		nonZero = nonZero || nz
	}
	for b := range 4 {
		c, r := b%2, b/2
		nz := tp.readCoeffs(&coeffs[blockU+b], &probs[blockTypeUV], ctxOf(a.u[c], l.u[r]), 0, &dq.uv)
		a.u[c], l.u[r] = nz, nz
		nonZero = nonZero || nz
	}
	for b := range 4 {
		c, r := b%2, b/2
		nz := tp.readCoeffs(&coeffs[blockV+b], &probs[blockTypeUV], ctxOf(a.v[c], l.v[r]), 0, &dq.uv)
		a.v[c], l.v[r] = nz, nz
		nonZero = nonZero || nz
	}
	return nonZero
}

func ctxOf(a, l bool) int {
	return btoi(a) + btoi(l)
}

// readCoeffs reads the tokens of one block from position first, RFC 6386,
// Section 13.2, with the probabilities of its block type, ctx being its
// non-zero context. It stores each coefficient, multiplied by the DC or AC
// factor of dq, at its raster position in out: a dequantized coefficient
// is kept in 16 bits, wrapping as in the reference decoder, Section 14.1.
// It reports whether the block has any token other than an immediate
// dct_eob, which is the context of the blocks after it.
//
// The tokens follow coeff_tree: dct_eob cannot follow DCT_0, so the first
// branch is not read after a zero, and nothing follows position 15.
func (d *boolDecoder) readCoeffs(out *[16]int32, probs *[numBands][numContexts][numTokenProbs]uint8, ctx, first int, dq *[2]int32) bool {
	p := &probs[coeffBands[first]][ctx]
	if !d.readBool(p[0]) {
		return false
	}
	for i := first; ; {
		if !d.readBool(p[1]) { // DCT_0.
			i++
			if i == 16 {
				return true
			}
			p = &probs[coeffBands[i]][0]
			continue
		}
		var v int32
		next := 2
		switch {
		case !d.readBool(p[2]):
			v, next = 1, 1
		case !d.readBool(p[3]):
			switch {
			case !d.readBool(p[4]):
				v = 2
			case !d.readBool(p[5]):
				v = 3
			default:
				v = 4
			}
		case !d.readBool(p[6]):
			if !d.readBool(p[7]) {
				v = 5 + d.readExtra(pCat1)
			} else {
				v = 7 + d.readExtra(pCat2)
			}
		case !d.readBool(p[8]):
			if !d.readBool(p[9]) {
				v = 11 + d.readExtra(pCat3)
			} else {
				v = 19 + d.readExtra(pCat4)
			}
		case !d.readBool(p[10]):
			v = 35 + d.readExtra(pCat5)
		default:
			v = 67 + d.readExtra(pCat6)
		}
		if d.readBool(128) {
			v = -v
		}
		out[zigzag[i]] = int32(int16(v * dq[min(i, 1)]))
		i++
		if i == 16 {
			return true
		}
		p = &probs[coeffBands[i]][next]
		if !d.readBool(p[0]) { // dct_eob.
			return true
		}
	}
}

// readExtra reads the extra bits of a dct_cat token, most significant
// first, RFC 6386, Section 13.2.
func (d *boolDecoder) readExtra(probs []uint8) int32 {
	v := int32(0)
	for _, p := range probs {
		v <<= 1
		if d.readBool(p) {
			v |= 1
		}
	}
	return v
}

// reconstructMacroblock predicts the macroblock at (mbx, mby) from the
// pixels reconstructed before it, RFC 6386, Section 12, and adds the
// inverse transform of its residual, Section 14.
func (d *decoder) reconstructMacroblock(mb *mbInfo, mbx, mby int, coeffs *[25][16]int32) {
	x0, y0 := 16*mbx, 16*mby
	if mb.yMode == predB {
		for b := range 16 {
			x, y := x0+4*(b%4), y0+4*(b/4)
			var e subblockEdges
			loadSubblockEdges(&e, d.y, d.yStride, d.mbw, mbx, mby, b)
			off := y*d.yStride + x
			predictSubblock(d.y[off:], d.yStride, &e, mb.bModes[b])
			addResidual(d.y[off:], d.yStride, &coeffs[blockY+b])
		}
	} else {
		d.predictBlock(d.y, d.yStride, x0, y0, 16, mb.yMode)
		// Section 14.3: the Y2 block holds the DC coefficients of the
		// 16 Y blocks.
		if !allZero(&coeffs[blockY2]) {
			var dc [16]int32
			iwht(&coeffs[blockY2], &dc)
			for b := range 16 {
				coeffs[blockY+b][0] = dc[b]
			}
		}
		for b := range 16 {
			off := (y0+4*(b/4))*d.yStride + x0 + 4*(b%4)
			addResidual(d.y[off:], d.yStride, &coeffs[blockY+b])
		}
	}
	x0, y0 = 8*mbx, 8*mby
	for p, plane := range [2][]uint8{d.u, d.v} {
		d.predictBlock(plane, d.uvStride, x0, y0, 8, mb.uvMode)
		for b := range 4 {
			off := (y0+4*(b/2))*d.uvStride + x0 + 4*(b%2)
			addResidual(plane[off:], d.uvStride, &coeffs[blockU+4*p+b])
		}
	}
}

// predictBlock fills the n×n block at (x, y) of plane with the prediction
// of a whole-macroblock mode, RFC 6386, Sections 12.2 and 12.3.
func (d *decoder) predictBlock(plane []uint8, stride, x, y, n int, mode uint8) {
	var e predEdges
	var pred [256]uint8
	loadEdges(&e, plane, stride, x, y, n)
	predict(pred[:], &e, int(mode), n)
	for r := range n {
		copy(plane[(y+r)*stride+x:][:n], pred[r*n:(r+1)*n])
	}
}

func allZero(c *[16]int32) bool {
	for _, v := range c {
		if v != 0 {
			return false
		}
	}
	return true
}

// addResidual adds the inverse DCT of the dequantized coefficients c,
// raster order, to the 4x4 block at the start of dst, clamping to 0 to
// 255, RFC 6386, Sections 14.4 and 14.5.
func addResidual(dst []uint8, stride int, c *[16]int32) {
	var res [16]int32
	switch {
	case allZero(c):
		return
	case c[1]|c[2]|c[3]|c[4]|c[5]|c[6]|c[7]|c[8]|c[9]|c[10]|c[11]|c[12]|c[13]|c[14]|c[15] == 0:
		// With only a DC coefficient, both passes of the inverse DCT
		// pass it through, and the result is the rounded DC / 8
		// everywhere.
		dc := (c[0] + 4) >> 3
		for i := range res {
			res[i] = dc
		}
	default:
		idct(c, &res)
	}
	for r := range 4 {
		row := dst[r*stride : r*stride+4]
		for i := range row {
			row[i] = clamp255(int(row[i]) + int(res[4*r+i]))
		}
	}
}

// subblockEdges holds the pixels a 4x4 luma subblock of a B_PRED
// macroblock is predicted from, RFC 6386, Section 12.3: the row A above,
// with the 4 pixels above and to the right, the column L to the left, and
// the pixel P above and to the left.
type subblockEdges struct {
	a [8]uint8
	l [4]uint8
	p uint8
}

// loadSubblockEdges reads the edges of subblock b of the macroblock at
// (mbx, mby) from plane, the luma reconstruction of a frame mbw
// macroblocks wide, with the values of Section 12.2 for pixels outside the
// frame.
//
// The pixels above and to the right of the subblocks on the right edge of
// a macroblock lie in the macroblock to the right, which is not yet
// reconstructed below its first row. Subblocks 3, 7, 11 and 15 all use the
// 4 pixels above and to the right of the macroblock, Section 12.3, which
// for the rightmost macroblock repeat the pixel above its right edge.
func loadSubblockEdges(e *subblockEdges, plane []uint8, s, mbw, mbx, mby, b int) {
	bx, by := b%4, b/4
	x, y := 16*mbx+4*bx, 16*mby+4*by
	if y == 0 {
		for i := range e.a {
			e.a[i] = edgeAbove
		}
	} else {
		copy(e.a[:4], plane[(y-1)*s+x:])
		switch {
		case bx < 3:
			copy(e.a[4:], plane[(y-1)*s+x+4:])
		case mby == 0:
			for i := 4; i < 8; i++ {
				e.a[i] = edgeAbove
			}
		case mbx < mbw-1:
			copy(e.a[4:], plane[(16*mby-1)*s+x+4:])
		default:
			v := plane[(16*mby-1)*s+x+3]
			for i := 4; i < 8; i++ {
				e.a[i] = v
			}
		}
	}
	if x == 0 {
		for i := range e.l {
			e.l[i] = edgeLeft
		}
	} else {
		for i := range e.l {
			e.l[i] = plane[(y+i)*s+x-1]
		}
	}
	switch {
	case y == 0:
		e.p = edgeAbove
	case x == 0:
		e.p = edgeLeft
	default:
		e.p = plane[(y-1)*s+x-1]
	}
}

func avg2(x, y uint8) uint8 {
	return uint8((uint(x) + uint(y) + 1) >> 1)
}

func avg3(x, y, z uint8) uint8 {
	return uint8((uint(x) + 2*uint(y) + uint(z) + 2) >> 2)
}

// predictSubblock fills the 4x4 block at the start of dst with the
// prediction of subblock mode mode from e, RFC 6386, Section 12.3, as the
// reference decoder's predict.c computes it.
func predictSubblock(dst []uint8, stride int, e *subblockEdges, mode uint8) {
	a, l, p := &e.a, &e.l, e.p
	var b [4][4]uint8
	switch mode {
	case bDC:
		v := uint(4)
		for i := range 4 {
			v += uint(a[i]) + uint(l[i])
		}
		for r := range b {
			for c := range b[r] {
				b[r][c] = uint8(v >> 3)
			}
		}
	case bTM:
		for r := range b {
			for c := range b[r] {
				b[r][c] = clamp255(int(l[r]) + int(a[c]) - int(p))
			}
		}
	case bVE:
		// Each column is the pixel above, smoothed along the row.
		v := [4]uint8{avg3(p, a[0], a[1]), avg3(a[0], a[1], a[2]), avg3(a[1], a[2], a[3]), avg3(a[2], a[3], a[4])}
		for r := range b {
			b[r] = v
		}
	case bHE:
		// Each row is the pixel to the left, smoothed along the column;
		// the bottom one repeats L[3] for the pixel below it.
		v := [4]uint8{avg3(p, l[0], l[1]), avg3(l[0], l[1], l[2]), avg3(l[1], l[2], l[3]), avg3(l[2], l[3], l[3])}
		for r := range b {
			b[r] = [4]uint8{v[r], v[r], v[r], v[r]}
		}
	case bLD:
		// Down and to the left: each anti-diagonal r+c takes a smoothed
		// pixel of A.
		for r := range b {
			for c := range b[r] {
				k := r + c
				if k < 6 {
					b[r][c] = avg3(a[k], a[k+1], a[k+2])
				} else {
					b[r][c] = avg3(a[6], a[7], a[7])
				}
			}
		}
	case bRD:
		// Down and to the right, along the edge from the bottom of L up
		// through P and along A: E[0] is L[3] and E[8] is A[3].
		edge := [9]uint8{l[3], l[2], l[1], l[0], p, a[0], a[1], a[2], a[3]}
		for r := range b {
			for c := range b[r] {
				k := 4 - r + c
				b[r][c] = avg3(edge[k-1], edge[k], edge[k+1])
			}
		}
	case bVR:
		b[0] = [4]uint8{avg2(p, a[0]), avg2(a[0], a[1]), avg2(a[1], a[2]), avg2(a[2], a[3])}
		b[1] = [4]uint8{avg3(l[0], p, a[0]), avg3(p, a[0], a[1]), avg3(a[0], a[1], a[2]), avg3(a[1], a[2], a[3])}
		b[2] = [4]uint8{avg3(l[1], l[0], p), b[0][0], b[0][1], b[0][2]}
		b[3] = [4]uint8{avg3(l[2], l[1], l[0]), b[1][0], b[1][1], b[1][2]}
	case bVL:
		b[0] = [4]uint8{avg2(a[0], a[1]), avg2(a[1], a[2]), avg2(a[2], a[3]), avg2(a[3], a[4])}
		b[1] = [4]uint8{avg3(a[0], a[1], a[2]), avg3(a[1], a[2], a[3]), avg3(a[2], a[3], a[4]), avg3(a[3], a[4], a[5])}
		// The last pixels of the bottom two rows break the pattern.
		b[2] = [4]uint8{b[0][1], b[0][2], b[0][3], avg3(a[4], a[5], a[6])}
		b[3] = [4]uint8{b[1][1], b[1][2], b[1][3], avg3(a[5], a[6], a[7])}
	case bHD:
		b[0] = [4]uint8{avg2(l[0], p), avg3(l[0], p, a[0]), avg3(p, a[0], a[1]), avg3(a[0], a[1], a[2])}
		b[1] = [4]uint8{avg2(l[1], l[0]), avg3(l[1], l[0], p), b[0][0], b[0][1]}
		b[2] = [4]uint8{avg2(l[2], l[1]), avg3(l[2], l[1], l[0]), b[1][0], b[1][1]}
		b[3] = [4]uint8{avg2(l[3], l[2]), avg3(l[3], l[2], l[1]), b[2][0], b[2][1]}
	case bHU:
		b[0] = [4]uint8{avg2(l[0], l[1]), avg3(l[0], l[1], l[2]), avg2(l[1], l[2]), avg3(l[1], l[2], l[3])}
		b[1] = [4]uint8{b[0][2], b[0][3], avg2(l[2], l[3]), avg3(l[2], l[3], l[3])}
		b[2] = [4]uint8{b[1][2], b[1][3], l[3], l[3]}
		b[3] = [4]uint8{l[3], l[3], l[3], l[3]}
	}
	for r := range b {
		copy(dst[r*stride:r*stride+4], b[r][:])
	}
}
