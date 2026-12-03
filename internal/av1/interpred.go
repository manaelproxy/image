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
// by a translation, or by the warp of its global motion or of a local
// model, from one reference frame, or from two whose predictions it
// averages, weights by the distances of the reference frames from the
// frame or blends with a wedge or by their difference, and for a block
// that blends its prediction from one reference frame with an intra
// prediction, or by OBMC with predictions from the motion vectors of
// its neighbours, from reference frames of the frame's size or of
// another, which the motion vector scaling process scales. The
// block inter prediction process reads only the reference frames, which
// nothing writes once they are saved, so that the tiles of a frame,
// decoded at the same time, read the same samples.

// predictInterBlock is the inter prediction of compute_prediction(),
// Section 5.11.33, for the current block, an inter block of an inter
// frame. Each plane is predicted whole with the motion vector of the
// block, but in 4:2:0 the chroma of a block narrower or shorter than 8
// luma samples, which covers the luma of the blocks before it too, is
// predicted in parts, each with the motion vector, the reference frame
// and the filters of the block whose luma it covers, unless one of
// those blocks is intra. A block with inter-intra prediction, of 8 × 8
// luma samples or more, is predicted whole by the intra prediction
// process first, which the inter prediction blends with. A block of
// motion_mode OBMC, of 8 × 8 luma samples or more too, is predicted
// whole, and then blended by the overlapped motion compensation process.
// A block of motion_mode LOCALWARP, which is of 8 × 8 luma samples or
// more too, takes LocalWarpParams and LocalValid first, as the inter
// prediction process does for its luma, which it predicts first.
func (t *tileCoder) predictInterBlock() {
	f, b := t.f, &t.b
	if b.motionMode == motionLocalWarp {
		t.localWarp, t.localValid = t.warpEstimation()
		if t.localValid {
			t.localShear, t.localValid = setupShear(&t.localWarp)
		}
		if t.uses != nil {
			t.uses.localWarp++
			t.uses.localValid += b2i(t.localValid)
		}
	}
	if t.uses != nil && b.motionMode != motionLocalWarp {
		for list := range 1 + b2i(t.isCompound()) {
			if _, _, ok := t.warpParams(b.refFrame[list], blockWidth(b.miSize), blockHeight(b.miSize)); ok {
				t.uses.globalWarp++
				break
			}
		}
	}
	for p := range 1 + 2*b2i(b.hasChroma) {
		subX, subY := f.planeSubsampling(p)
		planeSz := subsampledSize[b.miSize][subX][subY]
		num4x4W, num4x4H := int(numW4[planeSz]), int(numH4[planeSz])
		baseX, baseY := b.miCol>>subX*4, b.miRow>>subY*4
		candRow, candCol := b.miRow>>subY<<subY, b.miCol>>subX<<subX
		if b.interintra {
			t.predictInterIntra(p, planeSz, baseX, baseY)
		}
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
				if b.motionMode == motionOBMC {
					t.overlappedMotionCompensation(p, predW, predH)
				}
			}
		}
	}
}

// predictInterIntra is the intra prediction of compute_prediction(),
// Section 5.11.33, for plane p of the current block, a block with
// inter-intra prediction whose part of the plane, of size planeSz, is
// at x, y of CurrFrame: the intra prediction process of Section 7.11.2
// over the whole of it, with the intra mode that interintra_mode gives
// and no angle delta. The modes are DC_PRED, V_PRED, H_PRED and
// SMOOTH_PRED, of which neither directional one filters or upsamples
// its edges, so the intra filter type process is not needed.
func (t *tileCoder) predictInterIntra(p int, planeSz blockSize, x, y int) {
	f, b := t.f, &t.b
	subX, subY := f.planeSubsampling(p)
	sbMask := f.sbSize4 - 1
	sbRow, sbCol := (b.miRow&sbMask)>>subY, (b.miCol&sbMask)>>subX
	num4x4W, num4x4H := int(numW4[planeSz]), int(numH4[planeSz])
	bd := &t.blockDecoded[p]
	q := intraParams{
		x: x, y: y,
		haveLeft:       p == 0 && b.availL || p > 0 && b.availLChroma,
		haveAbove:      p == 0 && b.availU || p > 0 && b.availUChroma,
		haveAboveRight: bd[sbRow][sbCol+num4x4W+1],
		haveBelowLeft:  bd[sbRow+num4x4H+1][sbCol],
		mode:           interIntraIntraModes[b.interintraMode],
		log2W:          2 + int(miWidthLog2[planeSz]), log2H: 2 + int(miHeightLog2[planeSz]),
		maxX: f.miCols*4>>subX - 1, maxY: f.miRows*4>>subY - 1, bitDepth: f.bitDepth,
		edgeFilter: f.seq.EnableIntraEdgeFilter,
	}
	predictIntra(&f.cur[p], &q)
}

// predictInter is the inter prediction process of Section 7.11.3.1 for
// the region of plane of w × h samples at x, y of CurrFrame, with the
// motion vector information at mode info position candRow, candCol, of
// a block that predicts from one reference frame, or from two whose
// predictions the current block blends by its compound_type: the
// rounding variables derivation process of Section 7.11.3.2, and for
// each reference frame the block warp process of Section 7.11.3.5
// where predictList finds that it predicts, and otherwise the motion
// vector scaling process of Section 7.11.3.3 and the block inter
// prediction process of Section 7.11.3.4, the
// distance weights process of Section 7.11.3.15 for COMPOUND_DISTANCE,
// and for the others but COMPOUND_AVERAGE the mask of Sections
// 7.11.3.11 to 7.11.3.13 and the mask blend process of Section
// 7.11.3.14. A block with inter-intra prediction blends its prediction
// from one reference frame with the intra prediction that CurrFrame
// holds. The prediction is clipped into CurrFrame.
//
// The masks of COMPOUND_WEDGE and COMPOUND_DIFFWTD are those of the
// luma, which the luma, predicted first and whole, sets in t.mask, and
// the chroma reads subsampled; that of COMPOUND_INTRA is set for each
// plane.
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
	if !isCompound && !b.interintra {
		// InterPostRound is 0.
		t.predictList(plane, x, y, w, h, cand, 0, round0, round1, nil)
		return
	}
	for list := range 1 + b2i(isCompound) {
		if len(t.predBuf[list]) < w*h {
			t.predBuf[list] = make([]int32, maxBlockSamples)
		}
		t.predictList(plane, x, y, w, h, cand, list, round0, round1, t.predBuf[list][:w*h])
	}
	p0, p1 := t.predBuf[0][:w*h], t.predBuf[1]
	typ := b.compoundType
	switch typ {
	case compoundAverage:
		p1 = p1[:w*h]
		for r := range h {
			dst := cur.pix[(y+r)*cur.stride+x:][:w]
			for c := range dst {
				i := r*w + c
				dst[c] = uint16(min(max(round2(p0[i]+p1[i], 1+postRound), 0), maxV))
			}
		}
		return
	case compoundDistance:
		fwd, bck := t.distanceWeights(cand)
		p1 = p1[:w*h]
		for r := range h {
			dst := cur.pix[(y+r)*cur.stride+x:][:w]
			for c := range dst {
				i := r*w + c
				dst[c] = uint16(min(max(round2(fwd*p0[i]+bck*p1[i], 4+postRound), 0), maxV))
			}
		}
		return
	}
	if t.maskBuf == nil {
		t.maskBuf = make([]uint8, maxBlockSamples)
	}
	switch {
	case typ == compoundWedge && plane == 0:
		t.mask, t.maskStride = wedgeMask(b.miSize, b.wedgeSign, b.wedgeIndex), w
	case typ == compoundIntra:
		t.mask, t.maskStride = t.maskBuf[:w*h], w
		intraVariantMask(t.mask, b.interintraMode, w, h)
	case typ == compoundDiffWtd && plane == 0:
		t.mask, t.maskStride = t.maskBuf[:w*h], w
		diffWtdMask(t.mask, [2][]int32{p0, p1[:w*h]}, w, h, f.bitDepth, postRound, b.maskType)
	}
	// The mask blend process of Section 7.11.3.14, with the mask of the
	// plane for COMPOUND_INTRA and that of the luma for the others.
	subX, subY := f.planeSubsampling(plane)
	if typ == compoundIntra {
		subX, subY = 0, 0
	}
	if b.interintra {
		for r := range h {
			dst := cur.pix[(y+r)*cur.stride+x:][:w]
			for c := range dst {
				m := maskWeight(t.mask, t.maskStride, c, r, subX, subY)
				// InterPostRound is 0 without compound prediction.
				pred0 := min(max(p0[r*w+c], 0), maxV)
				dst[c] = uint16(round2(m*int32(dst[c])+(64-m)*pred0, 6))
			}
		}
		return
	}
	p1 = p1[:w*h]
	for r := range h {
		dst := cur.pix[(y+r)*cur.stride+x:][:w]
		for c := range dst {
			m := maskWeight(t.mask, t.maskStride, c, r, subX, subY)
			i := r*w + c
			dst[c] = uint16(min(max(round2(m*p0[i]+(64-m)*p1[i], 6+postRound), 0), maxV))
		}
	}
}

// predictList predicts the list refList of the motion vector
// information cand over the region of plane of w × h samples at x, y of
// CurrFrame, as the inter prediction process of Section 7.11.3.1 does
// for each reference frame, with the rounding variables InterRound0 and
// InterRound1 round0 and round1: by the block warp process of Section
// 7.11.3.5 where warpParams finds that useWarp is not 0, and otherwise
// by the motion vector scaling process and the block inter prediction
// process, as blockInterPrediction writes pred.
func (t *tileCoder) predictList(plane, x, y, w, h int, cand *miRef, refList, round0, round1 int, pred []int32) {
	if p, s, ok := t.warpParams(cand.refFrame[refList], w, h); ok {
		t.blockWarp(p, s, plane, cand.refFrame[refList], x, y, w, h, round0, round1, pred)
		return
	}
	t.blockInterPrediction(plane, x, y, w, h, cand, refList, round0, round1, pred)
}

// warpParams is the derivation of useWarp of the inter prediction
// process of Section 7.11.3.1 for a region of w × h samples of the
// current block predicted from the reference frame refFrame: it returns
// the affine model that the block warp process predicts by, with the
// shears that the setup shear process derives from it, and whether
// useWarp is not 0. That is LocalWarpParams for a block of motion_mode
// LOCALWARP whose LocalValid is 1, and gm_params[ refFrame ] for a block
// of GLOBALMV or GLOBAL_GLOBALMV whose reference frame has global motion
// other than a translation, is not is_scaled(), and whose warpValid,
// globalValid, is 1; neither warps a region narrower or shorter than 8
// samples, or with force_integer_mv. The chroma of a block narrower or
// shorter than 8 luma samples, predicted with the motion vector
// information of other blocks, is narrower or shorter than 8 samples.
func (t *tileCoder) warpParams(refFrame int8, w, h int) (*[6]int32, shear, bool) {
	hdr, b := t.f.hdr, &t.b
	if w < 8 || h < 8 || hdr.ForceIntegerMV {
		return nil, shear{}, false
	}
	if b.motionMode == motionLocalWarp && t.localValid {
		return &t.localWarp, t.localShear, true
	}
	if (b.yMode == globalMV || b.yMode == globalGlobalMV) && hdr.GmType[refFrame] > Translation && !t.isScaled(refFrame) {
		p := &hdr.GmParams[refFrame]
		if s, ok := setupShear(p); ok {
			return p, s, true
		}
	}
	return nil, shear{}, false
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
