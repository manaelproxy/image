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
func predictIntra(cur *plane, q *intraParams) {
	w, h := 1<<q.log2W, 1<<q.log2H
	x, y := q.x, q.y
	at := func(r, c int) int32 { return int32(cur.pix[r*cur.stride+c]) }
	// aboveRow[i+1] and leftCol[i+1] hold AboveRow[i] and LeftCol[i] for
	// i from -1 to w + h - 1.
	var aboveRow, leftCol [2*64 + 1]int32
	n := w + h
	base := int32(1) << (q.bitDepth - 1)
	switch {
	case !q.haveAbove && q.haveLeft:
		fill(aboveRow[1:n+1], at(y, x-1))
	case !q.haveAbove:
		fill(aboveRow[1:n+1], base-1)
	default:
		w2 := w
		if q.haveAboveRight {
			w2 = 2 * w
		}
		aboveLimit := min(q.maxX, x+w2-1)
		for i := range n {
			aboveRow[i+1] = at(y-1, min(aboveLimit, x+i))
		}
	}
	switch {
	case !q.haveLeft && q.haveAbove:
		fill(leftCol[1:n+1], at(y-1, x))
	case !q.haveLeft:
		fill(leftCol[1:n+1], base+1)
	default:
		h2 := h
		if q.haveBelowLeft {
			h2 = 2 * h
		}
		leftLimit := min(q.maxY, y+h2-1)
		for i := range n {
			leftCol[i+1] = at(min(leftLimit, y+i), x-1)
		}
	}
	switch {
	case q.haveAbove && q.haveLeft:
		aboveRow[0] = at(y-1, x-1)
	case q.haveAbove:
		aboveRow[0] = at(y-1, x)
	case q.haveLeft:
		aboveRow[0] = at(y, x-1)
	default:
		aboveRow[0] = base
	}
	leftCol[0] = aboveRow[0]

	out := func(i, j int, v int32) { cur.pix[(y+i)*cur.stride+x+j] = uint16(v) }
	maxV := int32(1)<<q.bitDepth - 1
	switch {
	case isDirectional(q.mode):
		predictDirectional(aboveRow[:], leftCol[:], q, w, h, out)
	case q.mode == smoothPred || q.mode == smoothVPred || q.mode == smoothHPred:
		predictSmooth(aboveRow[1:], leftCol[1:], q, w, h, out)
	case q.mode == dcPred:
		predictDC(aboveRow[1:], leftCol[1:], q, w, h, base, maxV, out)
	default:
		predictPaeth(aboveRow[:], leftCol[:], w, h, out)
	}
}

func fill(s []int32, v int32) {
	for i := range s {
		s[i] = v
	}
}

// round2 is Round2 of Section 4.7 for n > 0.
func round2(x int32, n int) int32 { return (x + 1<<(n-1)) >> n }

// predictPaeth is the basic intra prediction process of Section
// 7.11.2.2, from aboveRow and leftCol that start at index -1.
func predictPaeth(aboveRow, leftCol []int32, w, h int, out func(i, j int, v int32)) {
	topLeft := aboveRow[0]
	for i := range h {
		for j := range w {
			top, left := aboveRow[j+1], leftCol[i+1]
			base := top + left - topLeft
			pLeft, pTop, pTopLeft := abs32(base-left), abs32(base-top), abs32(base-topLeft)
			switch {
			case pLeft <= pTop && pLeft <= pTopLeft:
				out(i, j, left)
			case pTop <= pTopLeft:
				out(i, j, top)
			default:
				out(i, j, topLeft)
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
func predictDirectional(aboveRow, leftCol []int32, q *intraParams, w, h int, out func(i, j int, v int32)) {
	pAngle := int(modeToAngle[q.mode]) + q.angleDelta*angleStep
	// above and left take the indices of AboveRow and LeftCol, from -1.
	above := func(i int32) int32 { return aboveRow[i+1] }
	left := func(i int32) int32 { return leftCol[i+1] }
	switch {
	case pAngle < 90:
		dx := drIntraDerivative[pAngle]
		maxBaseX := int32(w + h - 1)
		for i := range int32(h) {
			for j := range int32(w) {
				idx := (i + 1) * dx
				base := idx>>6 + j
				shift := idx >> 1 & 0x1f
				if base < maxBaseX {
					out(int(i), int(j), round2(above(base)*(32-shift)+above(base+1)*shift, 5))
				} else {
					out(int(i), int(j), above(maxBaseX))
				}
			}
		}
	case pAngle > 90 && pAngle < 180:
		dx := drIntraDerivative[180-pAngle]
		dy := drIntraDerivative[pAngle-90]
		for i := range int32(h) {
			for j := range int32(w) {
				idx := j<<6 - (i+1)*dx
				base := idx >> 6
				if base >= -1 {
					shift := idx >> 1 & 0x1f
					out(int(i), int(j), round2(above(base)*(32-shift)+above(base+1)*shift, 5))
					continue
				}
				idx = i<<6 - (j+1)*dy
				base = idx >> 6
				shift := idx >> 1 & 0x1f
				out(int(i), int(j), round2(left(base)*(32-shift)+left(base+1)*shift, 5))
			}
		}
	case pAngle > 180:
		dy := drIntraDerivative[270-pAngle]
		for i := range int32(h) {
			for j := range int32(w) {
				idx := (j + 1) * dy
				base := idx>>6 + i
				shift := idx >> 1 & 0x1f
				out(int(i), int(j), round2(left(base)*(32-shift)+left(base+1)*shift, 5))
			}
		}
	case pAngle == 90:
		for i := range h {
			for j := range w {
				out(i, j, aboveRow[j+1])
			}
		}
	default: // 180
		for i := range h {
			for j := range w {
				out(i, j, leftCol[i+1])
			}
		}
	}
}

// predictDC is the DC intra prediction process of Section 7.11.2.5, from
// aboveRow and leftCol that start at index 0.
func predictDC(aboveRow, leftCol []int32, q *intraParams, w, h int, base, maxV int32, out func(i, j int, v int32)) {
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
	for i := range h {
		for j := range w {
			out(i, j, avg)
		}
	}
}

// predictSmooth is the smooth intra prediction process of Section
// 7.11.2.6, from aboveRow and leftCol that start at index 0.
func predictSmooth(aboveRow, leftCol []int32, q *intraParams, w, h int, out func(i, j int, v int32)) {
	wX, wY := smWeights[q.log2W], smWeights[q.log2H]
	bottomLeft, topRight := leftCol[h-1], aboveRow[w-1]
	for i := range h {
		for j := range w {
			var v int32
			switch q.mode {
			case smoothPred:
				v = round2(int32(wY[i])*aboveRow[j]+(256-int32(wY[i]))*bottomLeft+
					int32(wX[j])*leftCol[i]+(256-int32(wX[j]))*topRight, 9)
			case smoothVPred:
				v = round2(int32(wY[i])*aboveRow[j]+(256-int32(wY[i]))*bottomLeft, 8)
			default:
				v = round2(int32(wX[j])*leftCol[i]+(256-int32(wX[j]))*topRight, 8)
			}
			out(i, j, v)
		}
	}
}
