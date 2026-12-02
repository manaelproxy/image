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

// The inter prediction of an inter block of an inter frame from its
// reference frames: compute_prediction() of Section 5.11.33 and the
// inter prediction process of Section 7.11.3 for a block that predicts
// by a translation from one reference frame, or from two whose
// predictions it averages or weights by the distances of the reference
// frames from the frame, without a mask or OBMC, from reference frames
// of the frame's size or of another, which the motion vector scaling
// process scales. The block inter prediction process reads only the
// reference frames, which nothing writes once they are saved, so that
// the tiles of a frame, decoded at the same time, read the same
// samples.

// predictInterBlock is the inter prediction of compute_prediction(),
// Section 5.11.33, for the current block, an inter block of an inter
// frame. Each plane is predicted whole with the motion vector of the
// block, but in 4:2:0 the chroma of a block narrower or shorter than 8
// luma samples, which covers the luma of the blocks before it too, is
// predicted in parts, each with the motion vector, the reference frame
// and the filters of the block whose luma it covers, unless one of
// those blocks is intra.
func (t *tileCoder) predictInterBlock() {
	f, b := t.f, &t.b
	for p := range 1 + 2*b2i(b.hasChroma) {
		subX, subY := f.planeSubsampling(p)
		planeSz := subsampledSize[b.miSize][subX][subY]
		num4x4W, num4x4H := int(numW4[planeSz]), int(numH4[planeSz])
		baseX, baseY := b.miCol>>subX*4, b.miRow>>subY*4
		candRow, candCol := b.miRow>>subY<<subY, b.miCol>>subX<<subX
		predW, predH := blockWidth(b.miSize)>>subX, blockHeight(b.miSize)>>subY
		someUseIntra := false
		for r := range num4x4H << subY {
			for c := range num4x4W << subX {
				// RefFrames past the frame is that of the current block,
				// which is not intra.
				row, col := candRow+r, candCol+c
				if row < f.miRows && col < f.miCols && f.refs[t.mi(row, col)].refFrame[0] == intraFrame {
					someUseIntra = true
				}
			}
		}
		if someUseIntra {
			predW, predH = num4x4W*4, num4x4H*4
			candRow, candCol = b.miRow, b.miCol
		}
		for r, y := 0, 0; y < num4x4H*4; r, y = r+1, y+predH {
			for c, x := 0, 0; x < num4x4W*4; c, x = c+1, x+predW {
				t.predictInter(p, baseX+x, baseY+y, predW, predH, candRow+r, candCol+c)
			}
		}
	}
}

// predictInter is the inter prediction process of Section 7.11.3.1 for
// the region of plane of w × h samples at x, y of CurrFrame, with the
// motion vector information at mode info position candRow, candCol, of
// a block that predicts without warp from one reference frame, or from
// two whose predictions the current block blends with compound_type
// COMPOUND_AVERAGE or COMPOUND_DISTANCE: the rounding variables
// derivation process of Section 7.11.3.2, the motion vector scaling
// process of Section 7.11.3.3 and the block inter prediction process of
// Section 7.11.3.4 for each reference frame, and the distance weights
// process of Section 7.11.3.15. The prediction is clipped into
// CurrFrame.
func (t *tileCoder) predictInter(plane, x, y, w, h, candRow, candCol int) {
	f, b := t.f, &t.b
	cand := &f.refs[t.mi(candRow, candCol)]
	// The rounding variables derivation process of Section 7.11.3.2.
	isCompound := cand.refFrame[1] > intraFrame
	round0, round1 := 3, 11
	if isCompound {
		round1 = 7
	}
	if f.bitDepth == 12 {
		round0 += 2
		if !isCompound {
			round1 -= 2
		}
	}
	postRound := 2*filterBits - (round0 + round1)
	cur := &f.cur[plane]
	maxV := int32(1)<<f.bitDepth - 1
	if !isCompound {
		// InterPostRound is 0.
		t.blockInterPrediction(plane, x, y, w, h, cand, 0, round0, round1, nil)
		return
	}
	for list := range t.predBuf {
		if len(t.predBuf[list]) < w*h {
			t.predBuf[list] = make([]int32, maxBlockSamples)
		}
		t.blockInterPrediction(plane, x, y, w, h, cand, list, round0, round1, t.predBuf[list][:w*h])
	}
	p0, p1 := t.predBuf[0][:w*h], t.predBuf[1][:w*h]
	if b.compoundIdx == 1 {
		// COMPOUND_AVERAGE.
		for r := range h {
			dst := cur.pix[(y+r)*cur.stride+x:][:w]
			for c := range dst {
				i := r*w + c
				dst[c] = uint16(min(max(round2(p0[i]+p1[i], 1+postRound), 0), maxV))
			}
		}
		return
	}
	// COMPOUND_DISTANCE, with the weights of the distance weights
	// process of Section 7.11.3.15.
	fwd, bck := t.distanceWeights(cand)
	for r := range h {
		dst := cur.pix[(y+r)*cur.stride+x:][:w]
		for c := range dst {
			i := r*w + c
			dst[c] = uint16(min(max(round2(fwd*p0[i]+bck*p1[i], 4+postRound), 0), maxV))
		}
	}
}

// maxBlockSamples is the number of samples of the largest block, 128 ×
// 128.
const maxBlockSamples = 128 * 128

// quantDistWeight and quantDistLookup are Quant_Dist_Weight and
// Quant_Dist_Lookup of Section 7.11.3.15.
var (
	quantDistWeight = [4][2]int{{2, 3}, {2, 5}, {2, 7}, {1, maxFrameDistance}}
	quantDistLookup = [4][2]int32{{9, 7}, {11, 5}, {12, 4}, {13, 3}}
)

// distanceWeights is the distance weights process of Section 7.11.3.15
// for a block that predicts from the reference frames of cand: it
// returns FwdWeight and BckWeight, which weight the prediction from the
// first reference frame by the distance of the second from the frame,
// and that from the second by the distance of the first, in steps of
// 1/16.
func (t *tileCoder) distanceWeights(cand *miRef) (fwd, bck int32) {
	f, h := t.f, t.f.hdr
	var dist [2]int
	for list, ref := range cand.refFrame {
		d := relativeDist(f.seq, h.OrderHints[ref], h.OrderHint)
		dist[list] = min(max(d, -d), maxFrameDistance)
	}
	d0, d1 := dist[1], dist[0]
	order := b2i(d0 <= d1)
	i := 3
	if d0 != 0 && d1 != 0 {
		for i = 0; i < 3; i++ {
			c0, c1 := quantDistWeight[i][order], quantDistWeight[i][1-order]
			if order == 1 && d0*c0 > d1*c1 || order == 0 && d0*c0 < d1*c1 {
				break
			}
		}
	}
	return quantDistLookup[i][order], quantDistLookup[i][1-order]
}

// blockInterPrediction is the motion vector scaling process of Section
// 7.11.3.3 and the block inter prediction process of Section 7.11.3.4
// for the region of plane of w × h samples at x, y of CurrFrame, from
// the list refList of the motion vector information cand, with the
// rounding variables InterRound0 and InterRound1 round0 and round1. It
// writes the w × h samples of pred, by rows, to pred, or if pred is nil,
// as for a block that predicts from one reference frame, clipped into
// CurrFrame.
func (t *tileCoder) blockInterPrediction(plane, x, y, w, h int, cand *miRef, refList, round0, round1 int, pred []int32) {
	f, hdr := t.f, t.f.hdr
	ref := f.refPlanes[cand.refFrame[refList]-lastFrame]
	refPix, refStride := ref.Y, ref.YStride
	switch plane {
	case 1:
		refPix, refStride = ref.Cb, ref.CStride
	case 2:
		refPix, refStride = ref.Cr, ref.CStride
	}
	mv := cand.mv[refList]

	// The motion vector scaling process of Section 7.11.3.3, which
	// steps through a reference frame of another size than the frame
	// by more or less than a sample for each sample predicted.
	const (
		subpelBits      = 4  // SUBPEL_BITS
		scaleSubpelBits = 10 // SCALE_SUBPEL_BITS
	)
	subX, subY := f.planeSubsampling(plane)
	xScale, yScale := refScale(hdr, ref.Width, ref.Height)
	const halfSample = 1 << (subpelBits - 1)
	origX := x<<subpelBits + int(2*int32(mv[1]))>>subX + halfSample
	origY := y<<subpelBits + int(2*int32(mv[0]))>>subY + halfSample
	baseX := origX*xScale - halfSample<<refScaleShift
	baseY := origY*yScale - halfSample<<refScaleShift
	const off = 1 << (scaleSubpelBits - subpelBits) / 2
	startX := int(round2Signed(int64(baseX), refScaleShift+subpelBits-scaleSubpelBits)) + off
	startY := int(round2Signed(int64(baseY), refScaleShift+subpelBits-scaleSubpelBits)) + off
	stepX := int(round2Signed(int64(xScale), refScaleShift-scaleSubpelBits))
	stepY := int(round2Signed(int64(yScale), refScaleShift-scaleSubpelBits))

	// The block inter prediction process of Section 7.11.3.4, which
	// clamps every position it reads to the reference frame, of
	// RefUpscaledWidth × RefFrameHeight luma samples.
	lastX := (ref.Width+subX)>>subX - 1
	lastY := (ref.Height+subY)>>subY - 1
	interH := ((h-1)*stepY+1<<scaleSubpelBits-1)>>scaleSubpelBits + 8
	if len(t.interBuf) < interH*w {
		t.interBuf = make([]int32, interH*w)
	}
	inter := t.interBuf[:interH*w]
	filterX := &subpelFilters[smallBlockFilter(cand.filter[1], w)]
	for r := range interH {
		row := refPix[min(max(startY>>scaleSubpelBits+r-3, 0), lastY)*refStride:]
		for c := range w {
			p := startX + stepX*c
			taps := &filterX[p>>6&15]
			x0 := p>>scaleSubpelBits - 3
			var s int32
			for k, tap := range taps {
				if tap != 0 {
					s += tap * int32(row[min(max(x0+k, 0), lastX)])
				}
			}
			inter[r*w+c] = round2(s, round0)
		}
	}
	filterY := &subpelFilters[smallBlockFilter(cand.filter[0], h)]
	cur := &f.cur[plane]
	maxV := int32(1)<<f.bitDepth - 1
	for r := range h {
		p := startY&(1<<scaleSubpelBits-1) + stepY*r
		taps := &filterY[p>>6&15]
		src := inter[(p>>scaleSubpelBits)*w:]
		if pred != nil {
			dst := pred[r*w:][:w]
			for c := range dst {
				var s int32
				for k, tap := range taps {
					if tap != 0 {
						s += tap * src[k*w+c]
					}
				}
				dst[c] = round2(s, round1)
			}
			continue
		}
		dst := cur.pix[(y+r)*cur.stride+x:][:w]
		for c := range dst {
			var s int32
			for k, tap := range taps {
				if tap != 0 {
					s += tap * src[k*w+c]
				}
			}
			dst[c] = uint16(min(max(round2(s, round1), 0), maxV))
		}
	}
}

// refScaleShift is REF_SCALE_SHIFT of Section 3: xScale and yScale of
// a reference frame of the frame's size are 1 << refScaleShift.
const refScaleShift = 14

// refScale returns xScale and yScale of the motion vector scaling
// process of Section 7.11.3.3 for the frame hdr and a reference frame
// of refUpscaledWidth × refFrameHeight luma samples, RefUpscaledWidth
// and RefFrameHeight: the size of the reference frame relative to
// FrameWidth × FrameHeight, the size of the frame before superres
// upscales it. The frame header parser has checked the requirement of
// that section that each reference frame is at most twice and at least
// a sixteenth of that size in each direction.
func refScale(hdr *FrameHeader, refUpscaledWidth, refFrameHeight int) (xScale, yScale int) {
	xScale = (refUpscaledWidth<<refScaleShift + hdr.FrameWidth/2) / hdr.FrameWidth
	yScale = (refFrameHeight<<refScaleShift + hdr.FrameHeight/2) / hdr.FrameHeight
	return xScale, yScale
}

// isScaled is is_scaled( refFrame ) of Section 5.11.27: whether the
// reference frame refFrame, from LAST_FRAME to ALTREF_FRAME, differs in
// size from the frame enough that the motion vector scaling process of
// Section 7.11.3.3 scales the motion vector. A reference frame of
// UpscaledWidth predicts a frame that uses superres, of FrameWidth, with
// a scale.
func (t *tileCoder) isScaled(refFrame int8) bool {
	ref := t.f.refPlanes[refFrame-lastFrame]
	xScale, yScale := refScale(t.f.hdr, ref.Width, ref.Height)
	return xScale != 1<<refScaleShift || yScale != 1<<refScaleShift
}

// smallBlockFilter returns the type of the filter of Subpel_Filters that
// the block inter prediction process of Section 7.11.3.4 applies along
// a dimension of n samples with the interpolation filter typ: the
// filters of four taps for EIGHTTAP, EIGHTTAP_SHARP and EIGHTTAP_SMOOTH
// across 4 samples or fewer.
func smallBlockFilter(typ InterpolationFilter, n int) int {
	if n <= 4 {
		switch typ {
		case EightTap, EightTapSharp:
			return 4
		case EightTapSmooth:
			return 5
		}
	}
	return int(typ)
}

// subpelFilters is Subpel_Filters of Section 7.11.3.4, by the type of
// filter, EIGHTTAP, EIGHTTAP_SMOOTH, EIGHTTAP_SHARP, BILINEAR and the
// four tap versions of EIGHTTAP and EIGHTTAP_SMOOTH, and the position
// of a sample in units of 1/16 of a sample.
var subpelFilters = [6][16][8]int32{
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{0, 2, -6, 126, 8, -2, 0, 0},
		{0, 2, -10, 122, 18, -4, 0, 0},
		{0, 2, -12, 116, 28, -8, 2, 0},
		{0, 2, -14, 110, 38, -10, 2, 0},
		{0, 2, -14, 102, 48, -12, 2, 0},
		{0, 2, -16, 94, 58, -12, 2, 0},
		{0, 2, -14, 84, 66, -12, 2, 0},
		{0, 2, -14, 76, 76, -14, 2, 0},
		{0, 2, -12, 66, 84, -14, 2, 0},
		{0, 2, -12, 58, 94, -16, 2, 0},
		{0, 2, -12, 48, 102, -14, 2, 0},
		{0, 2, -10, 38, 110, -14, 2, 0},
		{0, 2, -8, 28, 116, -12, 2, 0},
		{0, 0, -4, 18, 122, -10, 2, 0},
		{0, 0, -2, 8, 126, -6, 2, 0},
	},
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{0, 2, 28, 62, 34, 2, 0, 0},
		{0, 0, 26, 62, 36, 4, 0, 0},
		{0, 0, 22, 62, 40, 4, 0, 0},
		{0, 0, 20, 60, 42, 6, 0, 0},
		{0, 0, 18, 58, 44, 8, 0, 0},
		{0, 0, 16, 56, 46, 10, 0, 0},
		{0, -2, 16, 54, 48, 12, 0, 0},
		{0, -2, 14, 52, 52, 14, -2, 0},
		{0, 0, 12, 48, 54, 16, -2, 0},
		{0, 0, 10, 46, 56, 16, 0, 0},
		{0, 0, 8, 44, 58, 18, 0, 0},
		{0, 0, 6, 42, 60, 20, 0, 0},
		{0, 0, 4, 40, 62, 22, 0, 0},
		{0, 0, 4, 36, 62, 26, 0, 0},
		{0, 0, 2, 34, 62, 28, 2, 0},
	},
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{-2, 2, -6, 126, 8, -2, 2, 0},
		{-2, 6, -12, 124, 16, -6, 4, -2},
		{-2, 8, -18, 120, 26, -10, 6, -2},
		{-4, 10, -22, 116, 38, -14, 6, -2},
		{-4, 10, -22, 108, 48, -18, 8, -2},
		{-4, 10, -24, 100, 60, -20, 8, -2},
		{-4, 10, -24, 90, 70, -22, 10, -2},
		{-4, 12, -24, 80, 80, -24, 12, -4},
		{-2, 10, -22, 70, 90, -24, 10, -4},
		{-2, 8, -20, 60, 100, -24, 10, -4},
		{-2, 8, -18, 48, 108, -22, 10, -4},
		{-2, 6, -14, 38, 116, -22, 10, -4},
		{-2, 6, -10, 26, 120, -18, 8, -2},
		{-2, 4, -6, 16, 124, -12, 6, -2},
		{0, 2, -2, 8, 126, -6, 2, -2},
	},
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{0, 0, 0, 120, 8, 0, 0, 0},
		{0, 0, 0, 112, 16, 0, 0, 0},
		{0, 0, 0, 104, 24, 0, 0, 0},
		{0, 0, 0, 96, 32, 0, 0, 0},
		{0, 0, 0, 88, 40, 0, 0, 0},
		{0, 0, 0, 80, 48, 0, 0, 0},
		{0, 0, 0, 72, 56, 0, 0, 0},
		{0, 0, 0, 64, 64, 0, 0, 0},
		{0, 0, 0, 56, 72, 0, 0, 0},
		{0, 0, 0, 48, 80, 0, 0, 0},
		{0, 0, 0, 40, 88, 0, 0, 0},
		{0, 0, 0, 32, 96, 0, 0, 0},
		{0, 0, 0, 24, 104, 0, 0, 0},
		{0, 0, 0, 16, 112, 0, 0, 0},
		{0, 0, 0, 8, 120, 0, 0, 0},
	},
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{0, 0, -4, 126, 8, -2, 0, 0},
		{0, 0, -8, 122, 18, -4, 0, 0},
		{0, 0, -10, 116, 28, -6, 0, 0},
		{0, 0, -12, 110, 38, -8, 0, 0},
		{0, 0, -12, 102, 48, -10, 0, 0},
		{0, 0, -14, 94, 58, -10, 0, 0},
		{0, 0, -12, 84, 66, -10, 0, 0},
		{0, 0, -12, 76, 76, -12, 0, 0},
		{0, 0, -10, 66, 84, -12, 0, 0},
		{0, 0, -10, 58, 94, -14, 0, 0},
		{0, 0, -10, 48, 102, -12, 0, 0},
		{0, 0, -8, 38, 110, -12, 0, 0},
		{0, 0, -6, 28, 116, -10, 0, 0},
		{0, 0, -4, 18, 122, -8, 0, 0},
		{0, 0, -2, 8, 126, -4, 0, 0},
	},
	{
		{0, 0, 0, 128, 0, 0, 0, 0},
		{0, 0, 30, 62, 34, 2, 0, 0},
		{0, 0, 26, 62, 36, 4, 0, 0},
		{0, 0, 22, 62, 40, 4, 0, 0},
		{0, 0, 20, 60, 42, 6, 0, 0},
		{0, 0, 18, 58, 44, 8, 0, 0},
		{0, 0, 16, 56, 46, 10, 0, 0},
		{0, 0, 14, 54, 48, 12, 0, 0},
		{0, 0, 12, 52, 52, 12, 0, 0},
		{0, 0, 12, 48, 54, 14, 0, 0},
		{0, 0, 10, 46, 56, 16, 0, 0},
		{0, 0, 8, 44, 58, 18, 0, 0},
		{0, 0, 6, 42, 60, 20, 0, 0},
		{0, 0, 4, 40, 62, 22, 0, 0},
		{0, 0, 4, 36, 62, 26, 0, 0},
		{0, 0, 2, 34, 62, 30, 0, 0},
	},
}
