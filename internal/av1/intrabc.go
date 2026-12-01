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
	maxRefMVStackSize  = 8   // MAX_REF_MV_STACK_SIZE
	refCatLevel        = 640 // REF_CAT_LEVEL
	mvBorder           = 128 // MV_BORDER
)

// A motionVector is a motion vector in units of 1/8 of a luma sample:
// its row, then its column component, as Mv[ ] holds them.
type motionVector [2]int32

// miRef is what the motion vector prediction of Section 7.10.2 reads of
// a mode info unit of a frame that allows intra block copy: whether
// RefFrames has been written there in the frame, IsInters, and Mvs for
// the first list. A motion vector of a block is less than 1 << 14 in
// magnitude, as is_mv_valid() requires.
type miRef struct {
	written, isInter bool
	mv               [2]int16
}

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
	b.mv = t.readMV(t.predMV())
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
// row of the tile, a superblock and INTRABC_DELAY_PIXELS to the left.
func (t *tileCoder) predMV() motionVector {
	b := &t.b
	stack := t.refStackMVs()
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

// refStack is the stack of candidate motion vectors of Section 7.10.2:
// RefStackMv for the first list, WeightStack, and NumMvFound.
type refStack struct {
	mvs     [maxRefMVStackSize]motionVector
	weights [maxRefMVStackSize]int
	n       int
}

// refStackMVs is the find MV stack process of Section 7.10.2 for the
// current block, which uses intra block copy, and returns the first two
// entries of RefStackMv for the first list, which is all that
// assign_mv() reads of it. The temporal scan does not apply, and the
// extra search finds no candidate, since it takes only those of a
// reference frame after INTRA_FRAME; the contexts that the process
// derives are those of the syntax of inter frames.
func (t *tileCoder) refStackMVs() [2]motionVector {
	b := &t.b
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	var s refStack
	t.scanRow(&s, -1)
	t.scanCol(&s, -1)
	if max(bw4, bh4) <= 16 {
		t.scanPoint(&s, -1, bw4)
	}
	numNearest := s.n
	for i := range numNearest {
		s.weights[i] += refCatLevel
	}
	t.scanPoint(&s, -1, -1)
	t.scanRow(&s, -3)
	t.scanCol(&s, -3)
	if bh4 > 1 {
		t.scanRow(&s, -5)
	}
	if bw4 > 1 {
		t.scanCol(&s, -5)
	}
	s.sort(0, numNearest)
	s.sort(numNearest, s.n)
	// The extra search process of Section 7.10.2.12 fills the stack up
	// to two entries with GlobalMvs[ 0 ], which is zero for
	// INTRA_FRAME.
	for idx := s.n; idx < 2; idx++ {
		s.mvs[idx] = motionVector{}
	}
	// The context and clamping process of Section 7.10.2.14.
	for idx := range s.n {
		s.mvs[idx] = t.clampMV(s.mvs[idx])
	}
	return [2]motionVector{s.mvs[0], s.mvs[1]}
}

// scanRow is the scan row process of Section 7.10.2.2.
func (t *tileCoder) scanRow(s *refStack, deltaRow int) {
	f, b := t.f, &t.b
	bw4 := int(numW4[b.miSize])
	end4 := min(bw4, f.miCols-b.miCol, 16)
	deltaCol := 0
	useStep16 := bw4 >= 16
	far := deltaRow < -1
	if far {
		deltaRow += b.miRow & 1
		deltaCol = 1 - b.miCol&1
	}
	for i := 0; i < end4; {
		mvRow, mvCol := b.miRow+deltaRow, b.miCol+deltaCol+i
		if !t.isInside(mvRow, mvCol) {
			break
		}
		n := min(bw4, int(numW4[f.miSizes[t.mi(mvRow, mvCol)]]))
		if far {
			n = max(2, n)
		}
		if useStep16 {
			n = max(4, n)
		}
		t.addRefMVCandidate(s, mvRow, mvCol, 2*n)
		i += n
	}
}

// scanCol is the scan col process of Section 7.10.2.3.
func (t *tileCoder) scanCol(s *refStack, deltaCol int) {
	f, b := t.f, &t.b
	bh4 := int(numH4[b.miSize])
	end4 := min(bh4, f.miRows-b.miRow, 16)
	deltaRow := 0
	useStep16 := bh4 >= 16
	far := deltaCol < -1
	if far {
		deltaRow = 1 - b.miRow&1
		deltaCol += b.miCol & 1
	}
	for i := 0; i < end4; {
		mvRow, mvCol := b.miRow+deltaRow+i, b.miCol+deltaCol
		if !t.isInside(mvRow, mvCol) {
			break
		}
		n := min(bh4, int(numH4[f.miSizes[t.mi(mvRow, mvCol)]]))
		if far {
			n = max(2, n)
		}
		if useStep16 {
			n = max(4, n)
		}
		t.addRefMVCandidate(s, mvRow, mvCol, 2*n)
		i += n
	}
}

// scanPoint is the scan point process of Section 7.10.2.4.
func (t *tileCoder) scanPoint(s *refStack, deltaRow, deltaCol int) {
	b := &t.b
	mvRow, mvCol := b.miRow+deltaRow, b.miCol+deltaCol
	if t.isInside(mvRow, mvCol) && t.f.refs[t.mi(mvRow, mvCol)].written {
		t.addRefMVCandidate(s, mvRow, mvCol, 4)
	}
}

// addRefMVCandidate is the add reference motion vector process of
// Section 7.10.2.7, with the search stack process of Section 7.10.2.8:
// of a block that uses intra block copy, the first list has RefFrame[ 0 ]
// and the second does not, and its mode is never a global one.
func (t *tileCoder) addRefMVCandidate(s *refStack, mvRow, mvCol, weight int) {
	r := &t.f.refs[t.mi(mvRow, mvCol)]
	if !r.isInter {
		return
	}
	cand := lowerMVPrecision(motionVector{int32(r.mv[0]), int32(r.mv[1])})
	for idx := range s.n {
		if s.mvs[idx] == cand {
			s.weights[idx] += weight
			return
		}
	}
	if s.n < maxRefMVStackSize {
		s.mvs[s.n], s.weights[s.n] = cand, weight
		s.n++
	}
}

// lowerMVPrecision is the lower precision process of Section 7.10.2.10
// with force_integer_mv set: it rounds each component to a whole
// sample, halves towards zero.
func lowerMVPrecision(mv motionVector) motionVector {
	for i, v := range mv {
		a := (max(v, -v) + 3) >> 3 << 3
		if v > 0 {
			mv[i] = a
		} else {
			mv[i] = -a
		}
	}
	return mv
}

// sort is the sorting process of Section 7.10.2.11: a stable sort of the
// entries from start to before end by decreasing weight.
func (s *refStack) sort(start, end int) {
	for end > start {
		newEnd := start
		for idx := start + 1; idx < end; idx++ {
			if s.weights[idx-1] < s.weights[idx] {
				s.weights[idx-1], s.weights[idx] = s.weights[idx], s.weights[idx-1]
				s.mvs[idx-1], s.mvs[idx] = s.mvs[idx], s.mvs[idx-1]
				newEnd = idx
			}
		}
		end = newEnd
	}
}

// clampMV clamps mv with clamp_mv_row() and clamp_mv_col() of Sections
// 5.11.53 and 5.11.54, as the context and clamping process of Section
// 7.10.2.14 does, to MV_BORDER past the frame beyond the current block.
func (t *tileCoder) clampMV(mv motionVector) motionVector {
	f, b := t.f, &t.b
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	toTop := -int32(b.miRow * 4 * 8)
	toBottom := int32((f.miRows - bh4 - b.miRow) * 4 * 8)
	toLeft := -int32(b.miCol * 4 * 8)
	toRight := int32((f.miCols - bw4 - b.miCol) * 4 * 8)
	borderRow := int32(mvBorder + bh4*4*8)
	borderCol := int32(mvBorder + bw4*4*8)
	return motionVector{
		min(max(mv[0], toTop-borderRow), toBottom+borderRow),
		min(max(mv[1], toLeft-borderCol), toRight+borderCol),
	}
}

// readMV codes read_mv( 0 ), Section 5.11.31, for a block that uses
// intra block copy, with MvCtx equal to MV_INTRABC_CONTEXT, and returns
// Mv[ 0 ]: pred plus the difference that it codes, which when writing is
// that between b.mv and pred.
func (t *tileCoder) readMV(pred motionVector) motionVector {
	var diff motionVector
	if t.enc != nil {
		diff = motionVector{t.b.mv[0] - pred[0], t.b.mv[1] - pred[1]}
	}
	// mv_joint: bit 0 for a column difference, bit 1 for a row one.
	joint := t.symbol(t.cdf.mvJoint[:], b2i(diff[1] != 0)|b2i(diff[0] != 0)<<1)
	if joint&2 != 0 {
		diff[0] = t.mvComponent(0, diff[0])
	}
	if joint&1 != 0 {
		diff[1] = t.mvComponent(1, diff[1])
	}
	return motionVector{pred[0] + diff[0], pred[1] + diff[1]}
}

// mvComponent codes read_mv_component( comp ), Section 5.11.32, without
// the fractional bits, which force_integer_mv sets to 3 and the lack of
// allow_high_precision_mv to 1, and returns the difference it codes,
// which when writing is v: a multiple of 8 of at most 1 << 14 in
// magnitude, but not zero.
func (t *tileCoder) mvComponent(comp int, v int32) int32 {
	mag := int(max(v, -v))
	class, offset := 0, 0
	if t.enc != nil {
		if mag == 0 || mag&7 != 0 || mag > 1<<14 {
			panic("av1: encoder chose a motion vector difference the syntax cannot code")
		}
		if mag <= 16 {
			offset = mag>>3 - 1
		} else {
			class = bitLen(mag-1) - 4
			offset = (mag - 2<<(class+2) - 8) >> 3
		}
	}
	sign := t.symbol(t.cdf.mvSign[comp][:], b2i(v < 0)) == 1
	class = t.symbol(t.cdf.mvClass[comp][:], class)
	if class == 0 {
		bit := t.symbol(t.cdf.mvClass0Bit[comp][:], offset)
		mag = (bit<<3 | 3<<1 | 1) + 1
	} else {
		d := 0
		for i := range class {
			d |= t.symbol(t.cdf.mvBit[comp][i][:], offset>>i&1) << i
		}
		mag = 2<<(class+2) + (d<<3 | 3<<1 | 1) + 1
	}
	if sign {
		return -int32(mag)
	}
	return int32(mag)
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
var bilinearFilter = [16][8]int32{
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
}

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
		t.predictInter(p, b.miCol>>subX*4, b.miRow>>subY*4, w, h)
	}
}

// predictInter is the inter prediction process of Section 7.11.3 for the
// region of plane of w × h samples at x, y of the current block, which
// uses intra block copy: a single prediction from CurrFrame, with the
// motion vector Mv[ 0 ] and the BILINEAR filter, without warp, masks or
// OBMC.
func (t *tileCoder) predictInter(plane, x, y, w, h int) {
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

// setRefs records the mode info units of the current block, rows rows
// and cols columns from its top left, as decode_block() stores RefFrames,
// IsInters and Mvs, for the motion vector prediction of later blocks.
func (t *tileCoder) setRefs(rows, cols int) {
	b := &t.b
	r := miRef{written: true, isInter: b.useIntrabc}
	if b.useIntrabc {
		r.mv = [2]int16{int16(b.mv[0]), int16(b.mv[1])}
	}
	for y := range rows {
		i := t.mi(b.miRow+y, b.miCol)
		fill(t.f.refs[i:i+cols], r)
	}
}
