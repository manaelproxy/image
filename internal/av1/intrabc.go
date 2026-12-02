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

// Intra block copy, which predicts a block of an intra frame from the
// part of the frame already decoded, as an inter block predicts from a
// reference frame. In an intra frame every block has RefFrame[ 0 ] equal
// to INTRA_FRAME and RefFrame[ 1 ] equal to NONE, force_integer_mv is
// set and allow_high_precision_mv is not, use_ref_frame_mvs is 0, and
// the only inter blocks are those that use intra block copy: the
// processes here are those of Sections 5.11, 7.10.2 and 7.11.3 with
// those values in place.

const (
	intrabcDelayPixels = 256 // INTRABC_DELAY_PIXELS
	intrabcDelaySB64   = 4   // INTRABC_DELAY_SB64
)

// intrabcModeInfo codes the mode info of intra_frame_mode_info(),
// Section 5.11.7, for a block that uses intra block copy: assign_mv( 0 )
// with the motion vector prediction of find_mv_stack( 0 ). It sets Mv to
// the motion vector that the chooser gave the block when writing.
func (t *tileCoder) intrabcModeInfo() {
	b := &t.b
	b.yMode, b.uvMode = dcPred, dcPred
	b.angleDeltaY, b.angleDeltaUV = 0, 0
	b.paletteSizeY, b.paletteSizeUV = 0, 0
	b.useFilterIntra = false
	b.mv = t.readMV(mvIntrabcContext, t.predMV())
	if !t.isMVValid() {
		if t.enc != nil {
			panic("av1: encoder chose an intra block copy motion vector the syntax cannot code")
		}
		t.err = FormatError("invalid intra block copy motion vector")
	}
}

// predMV is PredMv[ 0 ] as assign_mv() sets it for a block that uses
// intra block copy: the first motion vector of RefStackMv that is not
// zero, or one that points a superblock up or, in the first superblock
// row of the tile, a superblock and INTRABC_DELAY_PIXELS to the left. Of
// a block that uses intra block copy, RefFrame[ 0 ] is INTRA_FRAME, so
// that the find MV stack process finds only the blocks that use it too,
// and GlobalMvs[ 0 ] is zero.
func (t *tileCoder) predMV() motionVector {
	b := &t.b
	b.refFrame = [2]int8{intraFrame, noneFrame}
	t.findMVStack()
	stack := &t.stack.mvs
	pred := stack[0]
	if pred == (motionVector{}) {
		pred = stack[1]
	}
	if pred == (motionVector{}) {
		sbSize4 := t.f.sbSize4
		if b.miRow-sbSize4 < t.miRowStart {
			pred = motionVector{0, -int32(sbSize4*4+intrabcDelayPixels) * 8}
		} else {
			pred = motionVector{-int32(sbSize4 * 4 * 8), 0}
		}
	}
	return pred
}

// isMVValid is is_mv_valid( 0 ) of Section 6.10.25 for the current block,
// which uses intra block copy: whether Mv is a whole number of samples
// that points into the part of the tile decoded at least
// INTRABC_DELAY_SB64 superblocks of 64 × 64 samples before the current
// one, in the order of a decoder that works on superblock rows in a
// wavefront.
func (t *tileCoder) isMVValid() bool {
	f, b := t.f, &t.b
	mv := b.mv
	if max(mv[0], -mv[0]) >= 1<<14 || max(mv[1], -mv[1]) >= 1<<14 {
		return false
	}
	if mv[0]&7 != 0 || mv[1]&7 != 0 {
		return false
	}
	bw, bh := blockWidth(b.miSize), blockHeight(b.miSize)
	srcTop := b.miRow*4 + int(mv[0]>>3)
	srcLeft := b.miCol*4 + int(mv[1]>>3)
	srcBottom, srcRight := srcTop+bh, srcLeft+bw
	if b.hasChroma {
		if bw < 8 && f.subX == 1 {
			srcLeft -= 4
		}
		if bh < 8 && f.subY == 1 {
			srcTop -= 4
		}
	}
	if srcTop < t.miRowStart*4 || srcLeft < t.miColStart*4 || srcBottom > t.miRowEnd*4 || srcRight > t.miColEnd*4 {
		return false
	}
	sbH := f.sbSize4 * 4
	activeSbRow := b.miRow * 4 / sbH
	activeSb64Col := b.miCol * 4 >> 6
	srcSbRow := (srcBottom - 1) / sbH
	srcSb64Col := (srcRight - 1) >> 6
	totalSb64PerRow := (t.miColEnd-t.miColStart-1)>>4 + 1
	activeSb64 := activeSbRow*totalSb64PerRow + activeSb64Col
	srcSb64 := srcSbRow*totalSb64PerRow + srcSb64Col
	if srcSb64 >= activeSb64-intrabcDelaySB64 {
		return false
	}
	gradient := 1 + intrabcDelaySB64 + b2i(f.sbSize == block128x128)
	wfOffset := gradient * (activeSbRow - srcSbRow)
	return srcSbRow <= activeSbRow && srcSb64Col < activeSb64Col-intrabcDelaySB64+wfOffset
}

// bilinearFilter is Subpel_Filters[ BILINEAR ] of Section 7.11.3.4, the
// interpolation filter of a block that uses intra block copy, by the
// position of a sample in units of 1/16 of a sample.
var bilinearFilter = &subpelFilters[Bilinear]

// predictIntrabc is the inter prediction of compute_prediction(),
// Section 5.11.33, for the current block, which uses intra block copy.
// In an intra frame every block has RefFrame[ 0 ] equal to INTRA_FRAME,
// so that someUseIntra is set, and each plane of the block is predicted
// whole with its own motion vector: the chroma of a block narrower or
// shorter than 8 luma samples covers that of the blocks before it too.
func (t *tileCoder) predictIntrabc() {
	f, b := t.f, &t.b
	for p := range 1 + 2*b2i(b.hasChroma) {
		subX, subY := f.planeSubsampling(p)
		planeSz := subsampledSize[b.miSize][subX][subY]
		w, h := 4*int(numW4[planeSz]), 4*int(numH4[planeSz])
		t.predictIntrabcRegion(p, b.miCol>>subX*4, b.miRow>>subY*4, w, h)
	}
}

// predictIntrabcRegion is the inter prediction process of Section 7.11.3 for the
// region of plane of w × h samples at x, y of the current block, which
// uses intra block copy: a single prediction from CurrFrame, with the
// motion vector Mv[ 0 ] and the BILINEAR filter, without warp, masks or
// OBMC.
func (t *tileCoder) predictIntrabcRegion(plane, x, y, w, h int) {
	f, hdr, b := t.f, t.f.hdr, &t.b
	// The rounding variables derivation process of Section 7.11.3.2,
	// without compound prediction, after which InterPostRound is 0.
	round0, round1 := 3, 11
	if f.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	// The motion vector scaling process of Section 7.11.3.3, with
	// RefUpscaledWidth[ -1 ] and RefFrameHeight[ -1 ] those of the
	// current frame, so that the scale is 1.
	const (
		refScaleShift   = 14 // REF_SCALE_SHIFT
		subpelBits      = 4  // SUBPEL_BITS
		scaleSubpelBits = 10 // SCALE_SUBPEL_BITS
	)
	subX, subY := f.planeSubsampling(plane)
	xScale := (hdr.UpscaledWidth<<refScaleShift + hdr.FrameWidth/2) / hdr.FrameWidth
	yScale := (hdr.FrameHeight<<refScaleShift + hdr.FrameHeight/2) / hdr.FrameHeight
	const halfSample = 1 << (subpelBits - 1)
	origX := x<<subpelBits + int(2*b.mv[1])>>subX + halfSample
	origY := y<<subpelBits + int(2*b.mv[0])>>subY + halfSample
	baseX := origX*xScale - halfSample<<refScaleShift
	baseY := origY*yScale - halfSample<<refScaleShift
	const off = 1 << (scaleSubpelBits - subpelBits) / 2
	startX := int(round2Signed(int64(baseX), refScaleShift+subpelBits-scaleSubpelBits)) + off
	startY := int(round2Signed(int64(baseY), refScaleShift+subpelBits-scaleSubpelBits)) + off
	stepX := int(round2Signed(int64(xScale), refScaleShift-scaleSubpelBits))
	stepY := int(round2Signed(int64(yScale), refScaleShift-scaleSubpelBits))

	// The block inter prediction process of Section 7.11.3.4, with
	// RefUpscaledWidth[ -1 ] and RefFrameHeight[ -1 ] set to the size of
	// the frame in whole mode info units, so that the prediction is not
	// cropped to the frame.
	ref := &f.cur[plane]
	lastX := (f.miCols*4+subX)>>subX - 1
	lastY := (f.miRows*4+subY)>>subY - 1
	interH := ((h-1)*stepY+1<<scaleSubpelBits-1)>>scaleSubpelBits + 8
	inter := t.interBuf[:interH*w]
	// Only taps 3 and 4 of a bilinear filter are not 0, and tap 4 is 0
	// at a whole sample. The filters read only the samples under the
	// taps that are not 0, which gives the same sums, so that the
	// prediction reads nothing outside the reference block, and the
	// sample past it at a fractional position, which is_mv_valid() keeps
	// in the tile: another tile, decoded at the same time, may be writing
	// the samples around it. firstRow and lastRow are the first and last
	// rows of inter that the vertical filter reads.
	posY := func(r int) int { return startY&1023 + stepY*r }
	firstRow := posY(0)>>10 + 3
	lastRow := posY(h-1)>>10 + 3
	if bilinearFilter[posY(h-1)>>6&15][4] != 0 {
		lastRow++
	}
	for r := firstRow; r <= lastRow; r++ {
		row := ref.pix[min(max(startY>>10+r-3, 0), lastY)*ref.stride:]
		for c := range w {
			p := startX + stepX*c
			filter := &bilinearFilter[p>>6&15]
			s := filter[3] * int32(row[min(max(p>>10, 0), lastX)])
			if filter[4] != 0 {
				s += filter[4] * int32(row[min(max(p>>10+1, 0), lastX)])
			}
			inter[r*w+c] = round2(s, round0)
		}
	}
	maxV := int32(1)<<f.bitDepth - 1
	for r := range h {
		p := posY(r)
		filter := &bilinearFilter[p>>6&15]
		dst := ref.pix[(y+r)*ref.stride+x:][:w]
		above := inter[(p>>10+3)*w:][:w]
		for c := range dst {
			s := filter[3] * above[c]
			if filter[4] != 0 {
				s += filter[4] * inter[(p>>10+4)*w+c]
			}
			dst[c] = uint16(min(max(round2(s, round1), 0), maxV))
		}
	}
}
