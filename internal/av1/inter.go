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

// The mode info of a block of an inter frame, inter_frame_mode_info()
// of Section 5.11.18 and the syntax below it, with the contexts of
// Section 8.3.2. A block is intra, or predicted by a translation from one
// reference frame: the syntax of the tools that later parts of the
// decoder add, compound prediction, skip mode, inter-intra prediction,
// overlapped block motion compensation and warped motion, is read where
// it is coded, and a block that uses one of them returns an
// UnsupportedError. Of these, the writing direction codes that none is
// used. The reference frame may be of another size than the frame, as
// frame_size_with_refs() and superres code it, which the inter
// prediction scales.

// Constants of Section 3 for the syntax of inter blocks.
const (
	noneFrame      = -1 // NONE
	segLvlGlobalMV = 7  // SEG_LVL_GLOBALMV
)

// sizeGroup is Size_Group of Section 9.3, by block size.
var sizeGroup = [blockSizes]uint8{0, 0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 3, 3, 3, 3, 0, 0, 1, 1, 2, 2}

// interFrameModeInfo codes inter_frame_mode_info(), Section 5.11.18:
// the segment_id, before or after skip, skip_mode, cdef_idx, the deltas
// of the quantizer index and the loop filter, is_inter, and the mode
// info of an intra or an inter block.
func (t *tileCoder) interFrameModeInfo() {
	h, b := t.f.hdr, &t.b
	if t.enc != nil {
		t.choose.modes(t)
	}
	t.neighbourRefs()
	seg := t.interSegmentID(true)
	if t.err != nil {
		return
	}
	t.skipMode(seg)
	if t.err != nil {
		return
	}
	t.skipFlag()
	if !h.Segmentation.SegIDPreSkip {
		t.interSegmentID(false)
	}
	if t.err != nil {
		return
	}
	t.readCDEF()
	t.deltaQIndex()
	t.deltaLF()
	t.readDeltas = false
	t.setQuantizers()
	if t.uses != nil {
		t.uses.segment += b2i(b.segmentID != 0)
		t.uses.deltaQ += b2i(b.deltaQ != 0)
		t.uses.deltaLF += b2i(b.deltaLF != [frameLFCount]int{})
	}
	t.isInterSyntax()
	if b.isInter {
		t.interBlockModeInfo()
	} else {
		t.intraBlockModeInfo()
	}
}

// neighbourRefs sets LeftRefFrame and AboveRefFrame as
// inter_frame_mode_info() sets them for the contexts of the current
// block: the reference frames of the blocks to the left and above, or
// INTRA_FRAME and NONE where there is none.
func (t *tileCoder) neighbourRefs() {
	b := &t.b
	t.leftRef, t.aboveRef = [2]int8{intraFrame, noneFrame}, [2]int8{intraFrame, noneFrame}
	if b.availL {
		t.leftRef = t.f.refs[t.mi(b.miRow, b.miCol-1)].refFrame
	}
	if b.availU {
		t.aboveRef = t.f.refs[t.mi(b.miRow-1, b.miCol)].refFrame
	}
}

// predictedSegmentID is get_segment_id() of Section 5.11.21: the
// smallest of PrevSegmentIds over the part of the current block inside
// the frame.
func (t *tileCoder) predictedSegmentID() int {
	f, b := t.f, &t.b
	if f.prevSegmentIDs == nil {
		return 0
	}
	seg := uint8(maxSegments - 1)
	for y := b.miRow; y < min(f.miRows, b.miRow+int(numH4[b.miSize])); y++ {
		for _, s := range f.prevSegmentIDs[t.mi(y, b.miCol):t.mi(y, min(f.miCols, b.miCol+int(numW4[b.miSize])))] {
			seg = min(seg, s)
		}
	}
	return int(seg)
}

// interSegmentID codes inter_segment_id( preSkip ), Section 5.11.19, and
// returns segment_id as it then stands. When decoding it sets segment_id
// and Lossless with setSegment; when writing, the segment is b.segmentID,
// which the chooser set with setSegment, and seg_id_predicted is
// b.segIDPredicted, which must code it. Before skip, without
// SegIdPreSkip, the syntax takes segment 0 until it codes the segment
// after skip.
func (t *tileCoder) interSegmentID(preSkip bool) int {
	b := &t.b
	s := &t.f.hdr.Segmentation
	if !s.Enabled {
		return 0
	}
	pred := t.predictedSegmentID()
	var id int
	switch {
	case !s.UpdateMap:
		id = pred
	case preSkip && !s.SegIDPreSkip:
		if t.dec != nil {
			t.setSegment(0)
		}
		return 0
	case !preSkip && b.skip:
		t.setSegPredContext(false)
		id = t.readSegmentID(true)
	case s.TemporalUpdate:
		ctx := int(t.leftSegPred[b.miRow] + t.aboveSegPred[b.miCol])
		predicted := t.symbol(t.cdf.segmentIDPredicted[ctx][:], b2i(b.segIDPredicted)) == 1
		if predicted {
			id = pred
		} else {
			id = t.readSegmentID(false)
		}
		t.setSegPredContext(predicted)
		if t.uses != nil {
			t.uses.segPredicted += b2i(predicted)
		}
	default:
		id = t.readSegmentID(false)
	}
	if t.err != nil {
		return 0
	}
	if t.enc != nil && id != b.segmentID {
		panic("av1: encoder chose a segment_id the syntax cannot code")
	}
	if t.dec != nil {
		t.setSegment(id)
	}
	return id
}

// setSegPredContext sets AboveSegPredContext and LeftSegPredContext over
// the current block to seg_id_predicted.
func (t *tileCoder) setSegPredContext(predicted bool) {
	b := &t.b
	v := uint8(b2i(predicted))
	fill(t.aboveSegPred[b.miCol:b.miCol+int(numW4[b.miSize])], v)
	fill(t.leftSegPred[b.miRow:b.miRow+int(numH4[b.miSize])], v)
}

// skipMode codes read_skip_mode(), Section 5.11.10, for the current
// block of segment seg. A block that sets skip_mode returns an
// UnsupportedError; the writing direction sets none.
func (t *tileCoder) skipMode(seg int) {
	h, b := t.f.hdr, &t.b
	if h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlRefFrame) || h.segFeatureActive(seg, segLvlGlobalMV) ||
		!h.SkipModePresent || blockWidth(b.miSize) < 8 || blockHeight(b.miSize) < 8 {
		return
	}
	ctx := 0
	// SkipModes of every block decoded is 0.
	if t.symbol(t.cdf.skipMode[ctx][:], 0) == 1 {
		t.err = UnsupportedError("skip mode")
	}
}

// isInterSyntax codes read_is_inter(), Section 5.11.20, which the
// segment features of the current block may set without coding it, and
// sets is_inter: when writing, to b.isInter, which must then be set.
func (t *tileCoder) isInterSyntax() {
	h, b := t.f.hdr, &t.b
	seg := b.segmentID
	isInter := b.isInter
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		isInter = h.Segmentation.FeatureData[seg][segLvlRefFrame] != intraFrame
	case h.segFeatureActive(seg, segLvlGlobalMV):
		isInter = true
	default:
		// The context of Section 8.3.2 for is_inter.
		leftIntra, aboveIntra := t.leftRef[0] <= intraFrame, t.aboveRef[0] <= intraFrame
		ctx := 0
		switch {
		case b.availU && b.availL:
			ctx = b2i(leftIntra || aboveIntra)
			if leftIntra && aboveIntra {
				ctx = 3
			}
		case b.availU:
			ctx = 2 * b2i(aboveIntra)
		case b.availL:
			ctx = 2 * b2i(leftIntra)
		}
		isInter = t.symbol(t.cdf.isInter[ctx][:], b2i(isInter)) == 1
	}
	if t.enc != nil && isInter != b.isInter {
		panic("av1: encoder chose is_inter against the segment features")
	}
	b.isInter = isInter
}

// intraBlockModeInfo codes intra_block_mode_info(), Section 5.11.22: the
// modes of an intra block of an inter frame, as intra_frame_mode_info()
// codes those of a block of an intra frame, with y_mode for the luma
// mode.
func (t *tileCoder) intraBlockModeInfo() {
	b := &t.b
	b.refFrame = [2]int8{intraFrame, noneFrame}
	t.intraModeInfo(t.cdf.yMode[sizeGroup[b.miSize]][:])
}

// interBlockModeInfo codes inter_block_mode_info(), Section 5.11.23, for
// a block that predicts from one reference frame: read_ref_frames(), the
// motion vector prediction of find_mv_stack(), YMode and RefMvIdx,
// assign_mv(), read_interintra_mode(), read_motion_mode() and the
// interpolation filters. When writing, RefFrame[ 0 ], YMode, RefMvIdx,
// the motion vector of NEWMV and the interpolation filters that the
// syntax codes are those the chooser set; the motion vector of another
// mode is the one that the prediction gives.
func (t *tileCoder) interBlockModeInfo() {
	h, b := t.f.hdr, &t.b
	b.paletteSizeY, b.paletteSizeUV = 0, 0
	b.useFilterIntra = false
	b.uvMode, b.angleDeltaY, b.angleDeltaUV = dcPred, 0, 0
	t.readRefFrames()
	if t.err != nil {
		return
	}
	ref := b.refFrame[0]
	t.findMVStack()
	t.interMode()
	t.assignMV()
	if t.err != nil {
		return
	}
	if b.yMode == globalMV && h.GmType[ref] > Translation && !h.ForceIntegerMV &&
		blockWidth(b.miSize) >= 8 && blockHeight(b.miSize) >= 8 && !t.isScaled(ref) {
		// The block warp process of Section 7.11.3.5 may predict it; a
		// reference frame that is_scaled() is predicted from by the
		// motion vector that global motion gives the block.
		t.err = UnsupportedError("warped motion")
		return
	}
	t.interIntra()
	if t.err != nil {
		return
	}
	t.motionMode()
	if t.err != nil {
		return
	}
	t.interpFilters()
	if t.uses != nil {
		t.uses.inter++
		t.uses.interModes[b.yMode-nearestMV]++
		t.uses.dualFilter += b2i(b.interpFilter[0] != b.interpFilter[1])
		t.uses.scaled += b2i(t.isScaled(ref))
		t.uses.temporal += b2i(t.stack.temporal)
	}
}

// readRefFrames codes read_ref_frames(), Section 5.11.25, without
// skip_mode, and sets RefFrame: when writing, RefFrame[ 0 ] is
// b.refFrame[ 0 ], which must be the one the segment features give, if
// they give one. A block that codes comp_mode for compound prediction
// returns an UnsupportedError.
func (t *tileCoder) readRefFrames() {
	h, b := t.f.hdr, &t.b
	seg := b.segmentID
	ref := b.refFrame[0]
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		ref = int8(h.Segmentation.FeatureData[seg][segLvlRefFrame])
	case h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV):
		ref = lastFrame
	default:
		if h.ReferenceSelect && min(numW4[b.miSize], numH4[b.miSize]) >= 2 {
			if t.symbol(t.cdf.compMode[t.compModeCtx()][:], 0) == 1 {
				t.err = UnsupportedError("compound prediction")
				return
			}
		}
		ref = t.singleRef(ref)
	}
	if t.enc != nil && ref != b.refFrame[0] {
		panic("av1: encoder chose a reference frame against the segment features")
	}
	b.refFrame = [2]int8{ref, noneFrame}
}

// singleRef codes single_ref_p1 to single_ref_p6 of read_ref_frames(),
// and returns RefFrame[ 0 ]: ref, when writing.
func (t *tileCoder) singleRef(ref int8) int8 {
	c := &t.cdf.singleRef
	// The contexts of Section 8.3.2: single_ref_p1 compares the forward
	// references with the backward ones, single_ref_p2 BWDREF_FRAME and
	// ALTREF2_FRAME with ALTREF_FRAME, single_ref_p3 LAST_FRAME and
	// LAST2_FRAME with LAST3_FRAME and GOLDEN_FRAME, and each of the others
	// one reference with the other.
	n := t.countRefs
	if t.symbol(c[refCountCtx(n(lastFrame)+n(last2Frame)+n(last3Frame)+n(goldenFrame), n(bwdrefFrame)+n(altref2Frame)+n(altrefFrame))][0][:], b2i(ref >= bwdrefFrame)) == 1 {
		if t.symbol(c[refCountCtx(n(bwdrefFrame)+n(altref2Frame), n(altrefFrame))][1][:], b2i(ref == altrefFrame)) == 1 {
			return altrefFrame
		}
		if t.symbol(c[refCountCtx(n(bwdrefFrame), n(altref2Frame))][5][:], b2i(ref == altref2Frame)) == 1 {
			return altref2Frame
		}
		return bwdrefFrame
	}
	if t.symbol(c[refCountCtx(n(lastFrame)+n(last2Frame), n(last3Frame)+n(goldenFrame))][2][:], b2i(ref >= last3Frame)) == 1 {
		if t.symbol(c[refCountCtx(n(last3Frame), n(goldenFrame))][4][:], b2i(ref == goldenFrame)) == 1 {
			return goldenFrame
		}
		return last3Frame
	}
	if t.symbol(c[refCountCtx(n(lastFrame), n(last2Frame))][3][:], b2i(ref == last2Frame)) == 1 {
		return last2Frame
	}
	return lastFrame
}

// countRefs is count_refs( frameType ) of Section 8.3.2: how many of the
// reference frames of the blocks above and to the left are frameType.
func (t *tileCoder) countRefs(frameType int8) int {
	b := &t.b
	c := 0
	if b.availU {
		c += b2i(t.aboveRef[0] == frameType) + b2i(t.aboveRef[1] == frameType)
	}
	if b.availL {
		c += b2i(t.leftRef[0] == frameType) + b2i(t.leftRef[1] == frameType)
	}
	return c
}

// refCountCtx is ref_count_ctx( counts0, counts1 ) of Section 8.3.2.
func refCountCtx(counts0, counts1 int) int {
	switch {
	case counts0 < counts1:
		return 0
	case counts0 == counts1:
		return 1
	}
	return 2
}

// compModeCtx is the context of Section 8.3.2 for comp_mode.
func (t *tileCoder) compModeCtx() int {
	b := &t.b
	aboveSingle, leftSingle := t.aboveRef[1] <= intraFrame, t.leftRef[1] <= intraFrame
	aboveIntra, leftIntra := t.aboveRef[0] <= intraFrame, t.leftRef[0] <= intraFrame
	backward := func(ref int8) bool { return ref >= bwdrefFrame && ref <= altrefFrame }
	switch {
	case b.availU && b.availL:
		switch {
		case aboveSingle && leftSingle:
			return b2i(backward(t.aboveRef[0]) != backward(t.leftRef[0]))
		case aboveSingle:
			return 2 + b2i(backward(t.aboveRef[0]) || aboveIntra)
		case leftSingle:
			return 2 + b2i(backward(t.leftRef[0]) || leftIntra)
		}
		return 4
	case b.availU:
		if aboveSingle {
			return b2i(backward(t.aboveRef[0]))
		}
		return 3
	case b.availL:
		if leftSingle {
			return b2i(backward(t.leftRef[0]))
		}
		return 3
	}
	return 1
}

// interMode codes the YMode of inter_block_mode_info(), with new_mv,
// zero_mv and ref_mv, or GLOBALMV in a segment that skips or uses
// global motion, and RefMvIdx with drl_mode, against the stack that
// findMVStack has built. When writing, they are b.yMode and b.refMvIdx,
// which must be ones that the syntax can code.
func (t *tileCoder) interMode() {
	h, b, s := t.f.hdr, &t.b, &t.stack
	mode, idx := b.yMode, b.refMvIdx
	switch {
	case h.segFeatureActive(b.segmentID, segLvlSkip) || h.segFeatureActive(b.segmentID, segLvlGlobalMV):
		mode = globalMV
	case t.symbol(t.cdf.newMV[s.newMVCtx][:], b2i(mode != newMV)) == 0:
		mode = newMV
	case t.symbol(t.cdf.zeroMV[s.zeroMVCtx][:], b2i(mode != globalMV)) == 0:
		mode = globalMV
	case t.symbol(t.cdf.refMV[s.refMVCtx][:], b2i(mode == nearMV)) == 0:
		mode = nearestMV
	default:
		mode = nearMV
	}
	if t.enc != nil && mode != b.yMode {
		panic("av1: encoder chose an inter mode against the segment features")
	}
	b.yMode = mode
	// drl_mode reads which entry of the stack the mode takes, from the
	// first for NEWMV or the second for NEARMV, while there are more.
	refMvIdx := 0
	switch mode {
	case newMV:
		for i := 0; i < 2 && s.n > i+1; i++ {
			refMvIdx = i + t.symbol(t.cdf.drlMode[s.drlCtx[i]][:], b2i(idx > i))
			if refMvIdx == i {
				break
			}
		}
	case nearMV:
		refMvIdx = 1
		for i := 1; i < 3 && s.n > i+1; i++ {
			refMvIdx = i + t.symbol(t.cdf.drlMode[s.drlCtx[i]][:], b2i(idx > i))
			if refMvIdx == i {
				break
			}
		}
	}
	if t.enc != nil && (mode == newMV || mode == nearMV) && refMvIdx != idx {
		panic("av1: encoder chose a RefMvIdx the syntax cannot code")
	}
	b.refMvIdx = refMvIdx
}

// interPredMV is PredMv[ 0 ] as assign_mv( 0 ) sets it for the current
// block, an inter block whose YMode and RefMvIdx are set, from the stack
// that findMVStack has built.
func (t *tileCoder) interPredMV() motionVector {
	b, s := &t.b, &t.stack
	if b.yMode == globalMV {
		return s.globalMV
	}
	pos := b.refMvIdx
	if b.yMode == nearestMV || b.yMode == newMV && s.n <= 1 {
		pos = 0
	}
	return s.mvs[pos]
}

// assignMV codes assign_mv( 0 ), Section 5.11.26, for an inter block,
// and sets Mv[ 0 ]: PredMv[ 0 ], or with NEWMV PredMv[ 0 ] plus the
// difference that read_mv() codes, which when writing gives b.mv. A
// motion vector that is_mv_valid() rejects is a FormatError.
func (t *tileCoder) assignMV() {
	b := &t.b
	pred := t.interPredMV()
	if b.yMode == newMV {
		b.mv = t.readMV(0, pred)
	} else {
		b.mv = pred
	}
	for _, v := range b.mv {
		if max(v, -v) >= 1<<14 {
			if t.enc != nil {
				panic("av1: encoder chose a motion vector that is_mv_valid() rejects")
			}
			t.err = FormatError("motion vector out of range")
			return
		}
	}
}

// interIntra codes read_interintra_mode( 0 ), Section 5.11.28, whose
// interintra returns an UnsupportedError if it is set; the writing
// direction codes it unset.
func (t *tileCoder) interIntra() {
	b := &t.b
	if !t.f.seq.EnableInterintraCompound || b.miSize < block8x8 || b.miSize > block32x32 {
		return
	}
	if t.symbol(t.cdf.interIntra[sizeGroup[b.miSize]-1][:], 0) == 1 {
		t.err = UnsupportedError("inter-intra prediction")
	}
}

// motionMode codes read_motion_mode( 0 ), Section 5.11.27, which reads
// use_obmc or motion_mode where the block may use overlapped block
// motion compensation or local warped motion. A block that uses either
// returns an UnsupportedError, and so does one for which the syntax
// reads motion_mode or use_obmc by the number of warp samples of
// Section 7.10.4, which is that of warped motion; the writing direction
// codes SIMPLE.
func (t *tileCoder) motionMode() {
	h, b := t.f.hdr, &t.b
	switch {
	case !h.IsMotionModeSwitchable,
		min(blockWidth(b.miSize), blockHeight(b.miSize)) < 8,
		!h.ForceIntegerMV && b.yMode == globalMV && h.GmType[b.refFrame[0]] > Translation,
		!t.hasOverlappableCandidates():
		return
	case !h.ForceIntegerMV && h.AllowWarpedMotion && !t.isScaled(b.refFrame[0]):
		// The syntax reads motion_mode unless NumSamples is 0, and
		// use_obmc for a reference frame that is_scaled(), which local
		// warped motion does not predict from.
		t.err = UnsupportedError("warped motion")
		return
	}
	if t.symbol(t.cdf.useOBMC[b.miSize][:], 0) == 1 {
		t.err = UnsupportedError("overlapped block motion compensation")
	}
}

// interpFilters codes the interp_filter of inter_block_mode_info(),
// Section 5.11.23, and sets it by dir: to interpolation_filter unless it
// is SWITCHABLE, and otherwise, when writing, to b.interpFilter where the
// syntax codes it and EIGHTTAP where needs_interp_filter() is 0, with
// the second the same as the first without enable_dual_filter.
func (t *tileCoder) interpFilters() {
	h, b := t.f.hdr, &t.b
	if h.InterpolationFilter != Switchable {
		b.interpFilter = [2]InterpolationFilter{h.InterpolationFilter, h.InterpolationFilter}
		return
	}
	// needs_interp_filter(), without skip_mode and LOCALWARP.
	large := min(blockWidth(b.miSize), blockHeight(b.miSize)) >= 8
	needs := !large || b.yMode != globalMV || h.GmType[b.refFrame[0]] == Translation
	dirs := 1
	if t.f.seq.EnableDualFilter {
		dirs = 2
	}
	for dir := range dirs {
		if needs {
			b.interpFilter[dir] = InterpolationFilter(t.symbol(t.cdf.interpFilter[t.interpFilterCtx(dir)][:], int(b.interpFilter[dir])))
		} else {
			b.interpFilter[dir] = EightTap
		}
	}
	if dirs == 1 {
		b.interpFilter[1] = b.interpFilter[0]
	}
}

// interpFilterCtx is the context of Section 8.3.2 for interp_filter in
// direction dir, from the filters of the blocks to the left and above
// that predict from the same reference frame as the current block.
func (t *tileCoder) interpFilterCtx(dir int) int {
	f, b := t.f, &t.b
	ctx := (dir & 1) * 2 * 4
	leftType, aboveType := InterpolationFilter(3), InterpolationFilter(3)
	if b.availL {
		if r := &f.refs[t.mi(b.miRow, b.miCol-1)]; r.refFrame[0] == b.refFrame[0] || r.refFrame[1] == b.refFrame[0] {
			leftType = r.filter[dir]
		}
	}
	if b.availU {
		if r := &f.refs[t.mi(b.miRow-1, b.miCol)]; r.refFrame[0] == b.refFrame[0] || r.refFrame[1] == b.refFrame[0] {
			aboveType = r.filter[dir]
		}
	}
	switch {
	case leftType == aboveType:
		ctx += int(leftType)
	case leftType == 3:
		ctx += int(aboveType)
	case aboveType == 3:
		ctx += int(leftType)
	default:
		ctx += 3
	}
	return ctx
}

// setRefs records the mode info units of the current block, rows rows
// and cols columns from its top left, as decode_block() stores
// RefFrames, IsInters, Mvs and InterpFilters, for the motion vector
// prediction and the inter prediction of later blocks.
func (t *tileCoder) setRefs(rows, cols int) {
	b := &t.b
	r := miRef{written: true, isInter: b.isInter, refFrame: b.refFrame}
	if b.isInter {
		r.mv = [2]int16{int16(b.mv[0]), int16(b.mv[1])}
		r.filter = b.interpFilter
	}
	for y := range rows {
		i := t.mi(b.miRow+y, b.miCol)
		fill(t.f.refs[i:i+cols], r)
	}
}
