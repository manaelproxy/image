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

// plane is one plane of CurrFrame, the frame being reconstructed, with
// samples of up to 16 bits so that the decoder can use it at every bit
// depth. It covers whole superblocks, so that a transform block that
// starts inside the frame lies inside it.
type plane struct {
	pix    []uint16
	stride int
}

// intraParams are the inputs of the intra prediction process of Section
// 7.11.2.1, for one transform block of a plane.
type intraParams struct {
	// x and y are the position of the block in the plane, in samples.
	x, y int
	// haveLeft, haveAbove, haveAboveRight and haveBelowLeft report
	// whether the samples on each side have been reconstructed.
	haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool
	mode                                               predMode
	// angleDelta is AngleDeltaY or AngleDeltaUV, from -3 to 3, for a
	// directional mode.
	angleDelta   int
	log2W, log2H int
	// maxX and maxY are the largest coordinates of the plane inside the
	// frame, rounded up to whole 8 × 8 luma blocks.
	maxX, maxY int
	bitDepth   int
}

// predictIntra carries out the intra prediction process of Section
// 7.11.2 for a block that uses neither filter intra nor palette, in a
// frame whose sequence header leaves enable_intra_edge_filter unset, and
// writes the prediction into cur.
//
// The intra edge filter and upsampling of Sections 7.11.2.7 to 7.11.2.12
// apply only with enable_intra_edge_filter, and the recursive prediction
// of Section 7.11.2.3 only with filter intra; the encoder enables
// neither, and they are left to the decoder (#10).
//
// Each mode writes the rows of the block straight into cur, and works
// out per row or per column whatever the specification's per-sample
// formula leaves unchanged along it, so that the encoder's search, which
// predicts every mode it considers, spends little on each sample.
func predictIntra(cur *plane, q *intraParams) {
	w, h := 1<<q.log2W, 1<<q.log2H
	x, y := q.x, q.y
	stride := cur.stride
	// aboveRow[i+1] and leftCol[i+1] hold AboveRow[i] and LeftCol[i] for
	// i from -1 to w + h - 1.
	var aboveRow, leftCol [2*64 + 1]int32
	n := w + h
	base := int32(1) << (q.bitDepth - 1)
	switch {
	case !q.haveAbove && q.haveLeft:
		fill(aboveRow[1:n+1], int32(cur.pix[y*stride+x-1]))
	case !q.haveAbove:
		fill(aboveRow[1:n+1], base-1)
	default:
		w2 := w
		if q.haveAboveRight {
			w2 = 2 * w
		}
		// The samples up to aboveLimit, then the one at aboveLimit
		// repeated.
		aboveLimit := min(q.maxX, x+w2-1)
		src := cur.pix[(y-1)*stride:]
		k := min(n, aboveLimit-x+1)
		for i, v := range src[x : x+k] {
			aboveRow[i+1] = int32(v)
		}
		fill(aboveRow[k+1:n+1], int32(src[aboveLimit]))
	}
	switch {
	case !q.haveLeft && q.haveAbove:
		fill(leftCol[1:n+1], int32(cur.pix[(y-1)*stride+x]))
	case !q.haveLeft:
		fill(leftCol[1:n+1], base+1)
	default:
		h2 := h
		if q.haveBelowLeft {
			h2 = 2 * h
		}
		leftLimit := min(q.maxY, y+h2-1)
		k := min(n, leftLimit-y+1)
		for i := range k {
			leftCol[i+1] = int32(cur.pix[(y+i)*stride+x-1])
		}
		fill(leftCol[k+1:n+1], int32(cur.pix[leftLimit*stride+x-1]))
	}
	switch {
	case q.haveAbove && q.haveLeft:
		aboveRow[0] = int32(cur.pix[(y-1)*stride+x-1])
	case q.haveAbove:
		aboveRow[0] = int32(cur.pix[(y-1)*stride+x])
	case q.haveLeft:
		aboveRow[0] = int32(cur.pix[y*stride+x-1])
	default:
		aboveRow[0] = base
	}
	leftCol[0] = aboveRow[0]

	// dst[i*stride+j] is pred[i][j].
	dst := cur.pix[y*stride+x:]
	maxV := int32(1)<<q.bitDepth - 1
	switch {
	case isDirectional(q.mode):
		predictDirectional(dst, stride, aboveRow[:n+1], leftCol[:n+1], q, w, h)
	case q.mode == smoothPred || q.mode == smoothVPred || q.mode == smoothHPred:
		predictSmooth(dst, stride, aboveRow[1:n+1], leftCol[1:n+1], q, w, h)
	case q.mode == dcPred:
		predictDC(dst, stride, aboveRow[1:n+1], leftCol[1:n+1], q, w, h, base, maxV)
	default:
		predictPaeth(dst, stride, aboveRow[:n+1], leftCol[:n+1], w, h)
	}
}

func fill[T any](s []T, v T) {
	for i := range s {
		s[i] = v
	}
}

// fillBlock sets every sample of the w × h block that dst starts with,
// whose rows are stride apart, to v.
func fillBlock(dst []uint16, stride, w, h int, v uint16) {
	first := dst[:w]
	fill(first, v)
	for i := 1; i < h; i++ {
		copy(dst[i*stride:][:w], first)
	}
}

// round2 is Round2 of Section 4.7 for n > 0.
func round2(x int32, n int) int32 { return (x + 1<<(n-1)) >> n }

// predictPaeth is the basic intra prediction process of Section
// 7.11.2.2, from aboveRow and leftCol that start at index -1.
func predictPaeth(dst []uint16, stride int, aboveRow, leftCol []int32, w, h int) {
	topLeft := aboveRow[0]
	above := aboveRow[1 : w+1]
	for i := range h {
		row := dst[i*stride:][:w]
		left := leftCol[i+1]
		// base - left is top - topLeft, and base - top is left - topLeft.
		pTop := abs32(left - topLeft)
		for j, top := range above {
			pLeft, pTopLeft := abs32(top-topLeft), abs32(top+left-2*topLeft)
			switch {
			case pLeft <= pTop && pLeft <= pTopLeft:
				row[j] = uint16(left)
			case pTop <= pTopLeft:
				row[j] = uint16(top)
			default:
				row[j] = uint16(topLeft)
			}
		}
	}
}

func abs32(x int32) int32 {
	if x < 0 {
		return -x
	}
	return x
}

// predictDirectional is the directional intra prediction process of
// Section 7.11.2.4 without the intra edge filter, so that neither edge
// is upsampled. aboveRow and leftCol start at index -1.
//
// Along a row, idx of the specification steps by a multiple of 64 for
// the samples taken from AboveRow, so that shift is the same for the
// whole row and base steps by one; along a column, the same holds for
// the samples taken from LeftCol. The loops work out shift and the
// first base once per row or column, and the samples come out as the
// specification's formula gives them.
func predictDirectional(dst []uint16, stride int, aboveRow, leftCol []int32, q *intraParams, w, h int) {
	pAngle := int(modeToAngle[q.mode]) + q.angleDelta*angleStep
	switch {
	case pAngle < 90:
		// idx = (i + 1) * dx and base = (idx >> 6) + j: base starts at
		// idx >> 6 and runs up to maxBaseX, past which the sample is
		// AboveRow[maxBaseX].
		dx := int(drIntraDerivative[pAngle])
		above := aboveRow[1:]
		maxBaseX := w + h - 1
		last := uint16(above[maxBaseX])
		for i := range h {
			idx := (i + 1) * dx
			first := idx >> 6
			shift := int32(idx >> 1 & 0x1f)
			row := dst[i*stride:][:w]
			k := min(w, max(maxBaseX-first, 0))
			if k > 0 {
				interpolateRow(row[:k], above[first:first+k+1], shift)
			}
			fill(row[k:], last)
		}
	case pAngle > 90 && pAngle < 180:
		// For the samples taken from AboveRow, idx = (j << 6) - (i + 1)
		// * dx, so base is j + (-(i + 1) * dx >> 6), which is -1 or more
		// from column -1 - (-(i + 1) * dx >> 6) on; the samples before it
		// are taken from LeftCol, with idx = (i << 6) - (j + 1) * dy.
		dx := int(drIntraDerivative[180-pAngle])
		dy := int(drIntraDerivative[pAngle-90])
		var leftBase [64]int
		var leftShift [64]int32
		for j := range w {
			k := -(j + 1) * dy
			// leftCol[leftBase[j]+i] is LeftCol[base] in row i.
			leftBase[j] = k>>6 + 1
			leftShift[j] = int32(k >> 1 & 0x1f)
		}
		for i := range h {
			k := -(i + 1) * dx
			// aboveRow[off+j] is AboveRow[base] in column j.
			off := k>>6 + 1
			shift := int32(k >> 1 & 0x1f)
			split := min(w, max(-off, 0))
			row := dst[i*stride:][:w]
			for j := range split {
				b, s := leftBase[j]+i, leftShift[j]
				row[j] = uint16(round2(leftCol[b]*(32-s)+leftCol[b+1]*s, 5))
			}
			if split < w {
				interpolateRow(row[split:], aboveRow[off+split:off+w+1], shift)
			}
		}
	case pAngle > 180:
		// idx = (j + 1) * dy and base = (idx >> 6) + i: shift is the
		// same for the whole column.
		dy := int(drIntraDerivative[270-pAngle])
		left := leftCol[1:]
		var leftBase [64]int
		var leftShift [64]int32
		for j := range w {
			idx := (j + 1) * dy
			leftBase[j] = idx >> 6
			leftShift[j] = int32(idx >> 1 & 0x1f)
		}
		for i := range h {
			row := dst[i*stride:][:w]
			for j := range row {
				b, s := leftBase[j]+i, leftShift[j]
				row[j] = uint16(round2(left[b]*(32-s)+left[b+1]*s, 5))
			}
		}
	case pAngle == 90:
		first := dst[:w]
		for j, v := range aboveRow[1 : w+1] {
			first[j] = uint16(v)
		}
		for i := 1; i < h; i++ {
			copy(dst[i*stride:][:w], first)
		}
	default: // 180
		for i := range h {
			fill(dst[i*stride:][:w], uint16(leftCol[i+1]))
		}
	}
}

// interpolateRow sets row[j] to Round2(edge[j] * (32 - shift) + edge[j +
// 1] * shift, 5), the interpolation of Section 7.11.2.4 between two
// neighbouring edge samples. edge has one sample more than row.
func interpolateRow(row []uint16, edge []int32, shift int32) {
	edge = edge[:len(row)+1]
	for j := range row {
		row[j] = uint16(round2(edge[j]*(32-shift)+edge[j+1]*shift, 5))
	}
}

// predictDC is the DC intra prediction process of Section 7.11.2.5, from
// aboveRow and leftCol that start at index 0.
func predictDC(dst []uint16, stride int, aboveRow, leftCol []int32, q *intraParams, w, h int, base, maxV int32) {
	sum := func(s []int32) int32 {
		var t int32
		for _, v := range s {
			t += v
		}
		return t
	}
	var avg int32
	switch {
	case q.haveLeft && q.haveAbove:
		avg = (sum(leftCol[:h]) + sum(aboveRow[:w]) + int32(w+h)>>1) / int32(w+h)
	case q.haveLeft:
		avg = min(max((sum(leftCol[:h])+int32(h>>1))>>q.log2H, 0), maxV)
	case q.haveAbove:
		avg = min(max((sum(aboveRow[:w])+int32(w>>1))>>q.log2W, 0), maxV)
	default:
		avg = base
	}
	fillBlock(dst, stride, w, h, uint16(avg))
}

// predictSmooth is the smooth intra prediction process of Section
// 7.11.2.6, from aboveRow and leftCol that start at index 0.
//
// The terms of each formula that depend only on the column are worked
// out once for the block, and those that depend only on the row once
// per row; the sums are of integers, so the order does not change them.
func predictSmooth(dst []uint16, stride int, aboveRow, leftCol []int32, q *intraParams, w, h int) {
	wX, wY := smWeights[q.log2W][:w], smWeights[q.log2H][:h]
	bottomLeft, topRight := leftCol[h-1], aboveRow[w-1]
	above := aboveRow[:w]
	switch q.mode {
	case smoothPred:
		// col[j] is smWeightsX[j] * LeftCol[i] + (256 - smWeightsX[j]) *
		// AboveRow[w - 1] without the first product.
		var col [64]int32
		for j, wx := range wX {
			col[j] = (256 - int32(wx)) * topRight
		}
		for i, wy := range wY {
			row := dst[i*stride:][:w]
			a := int32(wy)
			c := (256-a)*bottomLeft + 1<<8
			l := leftCol[i]
			for j, wx := range wX {
				row[j] = uint16((a*above[j] + int32(wx)*l + col[j] + c) >> 9)
			}
		}
	case smoothVPred:
		for i, wy := range wY {
			row := dst[i*stride:][:w]
			a := int32(wy)
			c := (256-a)*bottomLeft + 1<<7
			for j, v := range above {
				row[j] = uint16((a*v + c) >> 8)
			}
		}
	default:
		// Each row of SMOOTH_H_PRED is the same function of LeftCol[i].
		var col [64]int32
		var wgt [64]int32
		for j, wx := range wX {
			wgt[j] = int32(wx)
			col[j] = (256-int32(wx))*topRight + 1<<7
		}
		for i := range h {
			row := dst[i*stride:][:w]
			l := leftCol[i]
			for j := range row {
				row[j] = uint16((wgt[j]*l + col[j]) >> 8)
			}
		}
	}
}
