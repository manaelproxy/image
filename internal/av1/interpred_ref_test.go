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

import "manael.org/x/image/internal/ycbcr"

// refPredictInter is the prediction of predictInter, written as Sections
// 7.11.3.1 to 7.11.3.4 give it, without compound prediction: the motion
// vector scaling process from a reference frame ref of its own size to a
// frame of frameW × frameH luma samples, and the block inter prediction
// process with every tap of Subpel_Filters, horizontal filter typ[ 1 ]
// and vertical filter typ[ 0 ], for the region of plane of w × h samples
// at x, y, with the motion vector mv. It returns the samples, clipped as
// CurrFrame holds them, in rows of w.
func refPredictInter(ref *ycbcr.Planes, frameW, frameH, plane, x, y, w, h int, mv motionVector, typ [2]InterpolationFilter, bitDepth int) []uint16 {
	// Section 7.11.3.2 with isCompound equal to 0.
	interRound0, interRound1 := 3, 11
	if bitDepth == 12 {
		interRound0, interRound1 = 5, 9
	}
	preds := refBlockInterPrediction(ref, frameW, frameH, plane, x, y, w, h, mv, typ, interRound0, interRound1)
	out := make([]uint16, w*h)
	for i, p := range preds {
		out[i] = uint16(min(max(p, 0), 1<<bitDepth-1))
	}
	return out
}

// refPredictCompound is the prediction of predictInter for a compound
// block, written as Sections 7.11.3.1, 7.11.3.2 and 7.11.3.15 give it:
// the predictions of refBlockInterPrediction from refs[ 0 ] and refs[ 1 ]
// with mvs[ 0 ] and mvs[ 1 ], whose order hints are hints, into a frame
// of order hint orderHint, blended by COMPOUND_DISTANCE if distance is
// set and by COMPOUND_AVERAGE if not.
func refPredictCompound(seq *SequenceHeader, refs [2]*ycbcr.Planes, hints [2]uint32, orderHint uint32, frameW, frameH, plane, x, y, w, h int,
	mvs [2]motionVector, typ [2]InterpolationFilter, bitDepth int, distance bool) []uint16 {
	// Section 7.11.3.2 with isCompound equal to 1.
	interRound0, interRound1 := 3, 7
	if bitDepth == 12 {
		interRound0 += 2
	}
	interPostRound := 2*7 - (interRound0 + interRound1)
	var preds [2][]int32
	for refList := range 2 {
		preds[refList] = refBlockInterPrediction(refs[refList], frameW, frameH, plane, x, y, w, h, mvs[refList], typ, interRound0, interRound1)
	}
	// Section 7.11.3.15.
	const maxFrameDistance = 31
	quantDistWeight := [4][2]int{{2, 3}, {2, 5}, {2, 7}, {1, maxFrameDistance}}
	quantDistLookup := [4][2]int32{{9, 7}, {11, 5}, {12, 4}, {13, 3}}
	var dist [2]int
	for refList := range 2 {
		d := relativeDist(seq, hints[refList], orderHint)
		dist[refList] = min(max(0, max(d, -d)), maxFrameDistance)
	}
	d0, d1 := dist[1], dist[0]
	order := 0
	if d0 <= d1 {
		order = 1
	}
	var fwdWeight, bckWeight int32
	if d0 == 0 || d1 == 0 {
		fwdWeight = quantDistLookup[3][order]
		bckWeight = quantDistLookup[3][1-order]
	} else {
		i := 0
		for i = 0; i < 3; i++ {
			c0 := quantDistWeight[i][order]
			c1 := quantDistWeight[i][1-order]
			if order == 1 {
				if d0*c0 > d1*c1 {
					break
				}
			} else {
				if d0*c0 < d1*c1 {
					break
				}
			}
		}
		fwdWeight = quantDistLookup[i][order]
		bckWeight = quantDistLookup[i][1-order]
	}
	out := make([]uint16, w*h)
	for i := range out {
		var v int32
		if distance {
			v = round2(fwdWeight*preds[0][i]+bckWeight*preds[1][i], 4+interPostRound)
		} else {
			v = round2(preds[0][i]+preds[1][i], 1+interPostRound)
		}
		out[i] = uint16(min(max(v, 0), 1<<bitDepth-1))
	}
	return out
}

// refBlockInterPrediction is the motion vector scaling process of
// Section 7.11.3.3 and the block inter prediction process of Section
// 7.11.3.4, as refPredictInter describes them, with the rounding
// variables interRound0 and interRound1, for the subsampling of ref. It
// returns pred, in rows of w.
func refBlockInterPrediction(ref *ycbcr.Planes, frameW, frameH, plane, x, y, w, h int, mv motionVector, typ [2]InterpolationFilter, interRound0, interRound1 int) []int32 {
	subX, subY := 0, 0
	pix, stride := ref.Y, ref.YStride
	if plane > 0 {
		subX, subY = b2i(ref.SubsamplingX), b2i(ref.SubsamplingY)
		pix, stride = ref.Cb, ref.CStride
		if plane == 2 {
			pix = ref.Cr
		}
	}
	// Section 7.11.3.3.
	xScale := ((ref.Width << 14) + (frameW / 2)) / frameW
	yScale := ((ref.Height << 14) + (frameH / 2)) / frameH
	halfSample := 1 << (4 - 1)
	origX := ((x << 4) + ((2 * int(mv[1])) >> subX) + halfSample)
	origY := ((y << 4) + ((2 * int(mv[0])) >> subY) + halfSample)
	baseX := (origX*xScale - (halfSample << 14))
	baseY := (origY*yScale - (halfSample << 14))
	off := ((1 << (10 - 4)) / 2)
	startX := int(round2Signed(int64(baseX), 14+4-10)) + off
	startY := int(round2Signed(int64(baseY), 14+4-10)) + off
	xStep := int(round2Signed(int64(xScale), 14-10))
	yStep := int(round2Signed(int64(yScale), 14-10))
	// Section 7.11.3.4.
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	lastX := ((ref.Width + subX) >> subX) - 1
	lastY := ((ref.Height + subY) >> subY) - 1
	intermediateHeight := (((h-1)*yStep + (1 << 10) - 1) >> 10) + 8
	small := func(f InterpolationFilter, n int) int {
		if n <= 4 {
			switch f {
			case EightTap, EightTapSharp:
				return 4
			case EightTapSmooth:
				return 5
			}
		}
		return int(f)
	}
	intermediate := make([][]int32, intermediateHeight)
	interpFilter := small(typ[1], w)
	for r := range intermediateHeight {
		intermediate[r] = make([]int32, w)
		for c := range w {
			var s int32
			p := startX + xStep*c
			for t := range 8 {
				s += subpelFilters[interpFilter][(p>>6)&15][t] *
					int32(pix[clip3(0, lastY, (startY>>10)+r-3)*stride+clip3(0, lastX, (p>>10)+t-3)])
			}
			intermediate[r][c] = round2(s, interRound0)
		}
	}
	interpFilter = small(typ[0], h)
	pred := make([]int32, w*h)
	for r := range h {
		for c := range w {
			var s int32
			p := (startY & 1023) + yStep*r
			for t := range 8 {
				s += subpelFilters[interpFilter][(p>>6)&15][t] * intermediate[(p>>10)+t][c]
			}
			pred[r*w+c] = round2(s, interRound1)
		}
	}
	return pred
}
