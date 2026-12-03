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

// Overlapped block motion compensation: the overlapped motion
// compensation process of Section 7.11.3.9 and the overlap blending
// process of Section 7.11.3.10, which blend the prediction of a block
// of motion_mode OBMC, near its top and left edges, with predictions
// from the motion vectors of the inter blocks above and to the left.

// Obmc_Mask_2 to Obmc_Mask_32 of Section 7.11.3.9: the weights of the
// prediction of the current block, in 1/64, by the distance from the
// edge that the neighbour's prediction blends at.
var (
	obmcMask2  = []int32{45, 64}
	obmcMask4  = []int32{39, 50, 59, 64}
	obmcMask8  = []int32{36, 42, 48, 53, 57, 61, 64, 64}
	obmcMask16 = []int32{34, 37, 40, 43, 46, 49, 52, 54, 56, 58, 60, 61, 64, 64, 64, 64}
	obmcMask32 = []int32{
		33, 35, 36, 38, 40, 41, 43, 44, 45, 47, 48, 50, 51, 52, 53, 55,
		56, 57, 58, 59, 60, 60, 61, 62, 64, 64, 64, 64, 64, 64, 64, 64,
	}
)

// obmcMask is get_obmc_mask( length ) of Section 7.11.3.9.
func obmcMask(length int) []int32 {
	switch length {
	case 2:
		return obmcMask2
	case 4:
		return obmcMask4
	case 8:
		return obmcMask8
	case 16:
		return obmcMask16
	}
	return obmcMask32
}

// overlappedMotionCompensation is the overlapped motion compensation
// process of Section 7.11.3.9 for plane of the current block, of w × h
// samples, which CurrFrame holds the prediction of: up to four inter
// blocks above it, if the plane's part of the block is at least 8 × 8 by
// the order of the block sizes, and then up to four to its left, each
// looked at every 8 luma samples, blend their predictions over the top
// half of the block, at most 32 luma samples, and over its left half.
func (t *tileCoder) overlappedMotionCompensation(plane, w, h int) {
	f, b := t.f, &t.b
	subX, subY := f.planeSubsampling(plane)
	if b.availU && subsampledSize[b.miSize][subX][subY] >= block8x8 {
		w4 := int(numW4[b.miSize])
		nLimit := min(4, int(miWidthLog2[b.miSize]))
		for x4, n := b.miCol, 0; n < nLimit && x4 < min(f.miCols, b.miCol+w4); {
			candRow, candCol := b.miRow-1, x4|1
			step4 := min(max(int(numW4[f.miSizes[t.mi(candRow, candCol)]]), 2), 16)
			if f.refs[t.mi(candRow, candCol)].refFrame[0] > intraFrame {
				n++
				predW, predH := min(w, step4*4>>subX), min(h>>1, 32>>subY)
				t.predictOverlap(plane, candRow, candCol, x4, b.miRow, predW, predH, false, obmcMask(predH))
			}
			x4 += step4
		}
	}
	if b.availL {
		h4 := int(numH4[b.miSize])
		nLimit := min(4, int(miHeightLog2[b.miSize]))
		for y4, n := b.miRow, 0; n < nLimit && y4 < min(f.miRows, b.miRow+h4); {
			candRow, candCol := y4|1, b.miCol-1
			step4 := min(max(int(numH4[f.miSizes[t.mi(candRow, candCol)]]), 2), 16)
			if f.refs[t.mi(candRow, candCol)].refFrame[0] > intraFrame {
				n++
				predW, predH := min(w>>1, 32>>subX), min(h, step4*4>>subY)
				t.predictOverlap(plane, candRow, candCol, b.miCol, y4, predW, predH, true, obmcMask(predW))
			}
			y4 += step4
		}
	}
}

// predictOverlap is predict_overlap() of Section 7.11.3.9 for plane: the
// prediction of the region of predW × predH samples at mode info
// position x4, y4 from the first motion vector and reference frame of
// the block at candRow, candCol, with its interpolation filters, by the
// motion vector scaling and block inter prediction processes of
// Sections 7.11.3.3 and 7.11.3.4 with the rounding variables of a block
// that predicts from one reference frame, which the current block is,
// clipped, and the overlap blending process of Section 7.11.3.10, which
// blends it into CurrFrame with the weights of mask by row, or with left
// set, by column.
func (t *tileCoder) predictOverlap(plane, candRow, candCol, x4, y4, predW, predH int, left bool, mask []int32) {
	f := t.f
	subX, subY := f.planeSubsampling(plane)
	predX, predY := x4*4>>subX, y4*4>>subY
	// The rounding variables derivation process of Section 7.11.3.2,
	// without compound prediction.
	round0, round1 := 3, 11
	if f.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	// The block is predicted from one reference frame without inter-intra
	// prediction, so the inter prediction process left predBuf unused.
	if len(t.predBuf[0]) < predW*predH {
		t.predBuf[0] = make([]int32, maxBlockSamples)
	}
	pred := t.predBuf[0][:predW*predH]
	t.blockInterPrediction(plane, predX, predY, predW, predH, &f.refs[t.mi(candRow, candCol)], 0, round0, round1, pred)
	cur := &f.cur[plane]
	maxV := int32(1)<<f.bitDepth - 1
	for i := range predH {
		dst := cur.pix[(predY+i)*cur.stride+predX:][:predW]
		src := pred[i*predW:][:predW]
		for j := range dst {
			var m int32
			if left {
				m = mask[j]
			} else {
				m = mask[i]
			}
			p := min(max(src[j], 0), maxV)
			dst[j] = uint16(round2(m*int32(dst[j])+(64-m)*p, 6))
		}
	}
}
