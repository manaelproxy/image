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

// Intra prediction modes of whole macroblocks, intra_mbmode of RFC 6386,
// Section 11.2. The same four apply to the 16x16 luma block and to each
// 8x8 chroma block. predB, B_PRED, predicts each 4x4 luma subblock on its
// own; the encoder does not use it.
const (
	predDC = iota
	predV
	predH
	predTM
	numPredModes
	predB = numPredModes
)

// Subblock intra prediction modes of B_PRED macroblocks, intra_bmode of
// RFC 6386, Section 11.2.
const (
	bDC = iota
	bTM
	bVE
	bHE
	bLD
	bRD
	bVR
	bVL
	bHD
	bHU
	numBModes
)

// impliedBMode is the subblock mode that a macroblock of each 16x16 luma
// mode counts as in the contexts of subblock modes, RFC 6386, Section
// 11.3.
var impliedBMode = [numPredModes]uint8{predDC: bDC, predV: bVE, predH: bHE, predTM: bTM}

// Values assumed for pixels outside the frame, RFC 6386, Section 12.2:
// the row above the frame, including the pixel above and to the left of
// the top-left pixel, is 127, and the column to its left is 129.
const (
	edgeAbove = 127
	edgeLeft  = 129
)

// predEdges holds the reconstructed pixels a block of size n is predicted
// from: the row above, the column to the left, and the pixel above and to
// the left of the block, P in RFC 6386, Section 12.2.
type predEdges struct {
	above, left       [16]uint8
	corner            uint8
	hasAbove, hasLeft bool
}

// loadEdges reads the edges of the n×n block at (x, y) of plane, which
// holds the reconstruction of the blocks before it in raster order.
func loadEdges(e *predEdges, plane []uint8, stride, x, y, n int) {
	e.hasAbove, e.hasLeft = y > 0, x > 0
	if e.hasAbove {
		copy(e.above[:n], plane[(y-1)*stride+x:])
	} else {
		for i := range n {
			e.above[i] = edgeAbove
		}
	}
	if e.hasLeft {
		for i := range n {
			e.left[i] = plane[(y+i)*stride+x-1]
		}
	} else {
		for i := range n {
			e.left[i] = edgeLeft
		}
	}
	switch {
	case !e.hasAbove:
		e.corner = edgeAbove
	case !e.hasLeft:
		e.corner = edgeLeft
	default:
		e.corner = plane[(y-1)*stride+x-1]
	}
}

// predict fills the n×n block dst, raster order, with the prediction of
// mode from e, RFC 6386, Section 12.2 for chroma (n = 8) and Section 12.3
// for 16x16 luma, which works the same way.
func predict(dst []uint8, e *predEdges, mode, n int) {
	switch mode {
	case predDC:
		// The average of the edges that lie inside the frame, or 128 for
		// the top-left macroblock. shift is log2 of the number of pixels.
		sum, shift := 0, 0
		if e.hasAbove {
			for _, v := range e.above[:n] {
				sum += int(v)
			}
			shift++
		}
		if e.hasLeft {
			for _, v := range e.left[:n] {
				sum += int(v)
			}
			shift++
		}
		dc := uint8(128)
		if shift > 0 {
			if n == 16 {
				shift += 3
			} else {
				shift += 2
			}
			dc = uint8((sum + 1<<(shift-1)) >> shift)
		}
		for i := range dst[:n*n] {
			dst[i] = dc
		}
	case predV:
		for r := range n {
			copy(dst[r*n:(r+1)*n], e.above[:n])
		}
	case predH:
		for r := range n {
			row := dst[r*n : (r+1)*n]
			for c := range row {
				row[c] = e.left[r]
			}
		}
	case predTM:
		// TM_PRED uses the out-of-frame values, unlike DC_PRED.
		for r := range n {
			d := int(e.left[r]) - int(e.corner)
			for c := range n {
				dst[r*n+c] = clamp255(d + int(e.above[c]))
			}
		}
	}
}

func clamp255(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}
