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
// reference frame or, with compound prediction, from two, whose
// predictions it averages, weights by their distances from the frame or
// blends with a wedge or by their difference; skip mode predicts so from
// the two reference frames that skip_mode_params() chooses. A block that
// predicts from one reference frame may blend its prediction with an
// intra prediction, or with overlapped block motion compensation blend
// it with predictions from the motion vectors of the blocks above and to
// the left. The syntax of warped motion, which a later part of the
// decoder adds, is read where it is coded, and a block that uses it
// returns an UnsupportedError; the writing direction codes that it is
// not used.
// A reference frame may be of another size than the frame, as
// frame_size_with_refs() and superres code it, which the inter
// prediction scales.

// Constants of Section 3 for the syntax of inter blocks.
const (
	noneFrame      = -1 // NONE
	segLvlGlobalMV = 7  // SEG_LVL_GLOBALMV
)

// motionMode is motion_mode, Section 6.10.27.
type motionMode uint8

const (
	motionSimple    motionMode = iota // SIMPLE
	motionOBMC                        // OBMC
	motionLocalWarp                   // LOCALWARP

	motionModes = 3 // MOTION_MODES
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
	if b.skipMode {
		b.skip = true
	} else {
		t.skipFlag()
	}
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
// block of segment seg, and sets skip_mode: when writing, to
// b.skipMode, which must be one that the syntax can code.
func (t *tileCoder) skipMode(seg int) {
	f, h, b := t.f, t.f.hdr, &t.b
	want := b.skipMode
	b.skipMode = false
	if !h.segFeatureActive(seg, segLvlSkip) && !h.segFeatureActive(seg, segLvlRefFrame) && !h.segFeatureActive(seg, segLvlGlobalMV) &&
		h.SkipModePresent && blockWidth(b.miSize) >= 8 && blockHeight(b.miSize) >= 8 {
		// The context of Section 8.3.2 for skip_mode.
		ctx := 0
		if b.availU && f.refs[t.mi(b.miRow-1, b.miCol)].skipMode {
			ctx++
		}
		if b.availL && f.refs[t.mi(b.miRow, b.miCol-1)].skipMode {
			ctx++
		}
		b.skipMode = t.symbol(t.cdf.skipMode[ctx][:], b2i(want)) == 1
	}
	if t.enc != nil && b.skipMode != want {
		panic("av1: encoder chose a skip_mode the syntax cannot code")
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
	case b.skipMode:
		isInter = true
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

// interBlockModeInfo codes inter_block_mode_info(), Section 5.11.23:
// read_ref_frames(), the motion vector prediction of find_mv_stack(),
// YMode and RefMvIdx, assign_mv(), read_interintra_mode(),
// read_motion_mode(), read_compound_type() and the interpolation
// filters. When writing, RefFrame, YMode, RefMvIdx, the motion vectors
// of the lists that code a difference, compound_idx and the
// interpolation filters that the syntax codes are those the chooser
// set; the motion vectors of the other lists are those that the
// prediction gives.
func (t *tileCoder) interBlockModeInfo() {
	b := &t.b
	b.paletteSizeY, b.paletteSizeUV = 0, 0
	b.useFilterIntra = false
	b.uvMode, b.angleDeltaY, b.angleDeltaUV = dcPred, 0, 0
	t.readRefFrames()
	if t.err != nil {
		return
	}
	t.findMVStack()
	t.interMode()
	t.assignMV()
	if t.err != nil {
		return
	}
	if t.globalWarp() {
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
	t.compoundType()
	if t.err != nil {
		return
	}
	t.interpFilters()
	if t.uses != nil {
		u := t.uses
		u.inter++
		u.dualFilter += b2i(b.interpFilter[0] != b.interpFilter[1])
		u.scaled += b2i(t.isScaled(b.refFrame[0]) || t.isCompound() && t.isScaled(b.refFrame[1]))
		u.temporal += b2i(t.stack.temporal)
		if t.isCompound() {
			u.compoundModes[b.yMode-nearestNearestMV]++
			u.distance += b2i(b.compoundType == compoundDistance)
			u.wedge += b2i(b.compoundType == compoundWedge)
			u.diffWtd += b2i(b.compoundType == compoundDiffWtd)
			u.unidirectional += b2i(sameDirection(b.refFrame[0], b.refFrame[1]))
			u.skipMode += b2i(b.skipMode)
		} else {
			u.interModes[b.yMode-nearestMV]++
		}
		if b.interintra {
			u.interIntraModes[b.interintraMode]++
			u.wedgeInterIntra += b2i(b.wedgeInterintra)
		}
		u.obmc += b2i(b.motionMode == motionOBMC)
	}
}

// globalWarp reports whether the block warp process of Section 7.11.3.5
// may predict a list of the current block from global motion, which
// the inter prediction process of Section 7.11.3.1 chooses by the
// condition of useWarp equal to 2 before it knows whether the warp is
// valid: a block of GLOBALMV or GLOBAL_GLOBALMV of 8 × 8 samples or
// more, without force_integer_mv, whose reference frame has global
// motion other than a translation and is not is_scaled().
func (t *tileCoder) globalWarp() bool {
	h, b := t.f.hdr, &t.b
	if b.yMode != globalMV && b.yMode != globalGlobalMV || h.ForceIntegerMV || blockWidth(b.miSize) < 8 || blockHeight(b.miSize) < 8 {
		return false
	}
	for list := range 1 + b2i(t.isCompound()) {
		if ref := b.refFrame[list]; h.GmType[ref] > Translation && !t.isScaled(ref) {
			return true
		}
	}
	return false
}

// readRefFrames codes read_ref_frames(), Section 5.11.25, and sets
// RefFrame: when writing, to b.refFrame, a single reference frame whose
// second list is NONE or INTRA_FRAME, or a pair of reference frames that
// the syntax can code, which must be the one that skip mode or the
// segment features give, if they give one.
func (t *tileCoder) readRefFrames() {
	h, b := t.f.hdr, &t.b
	seg := b.segmentID
	want := b.refFrame
	if want[1] <= intraFrame {
		want[1] = noneFrame
	}
	refs := [2]int8{want[0], noneFrame}
	switch {
	case b.skipMode:
		refs = [2]int8{int8(h.SkipModeFrame[0]), int8(h.SkipModeFrame[1])}
	case h.segFeatureActive(seg, segLvlRefFrame):
		refs[0] = int8(h.Segmentation.FeatureData[seg][segLvlRefFrame])
	case h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV):
		refs[0] = lastFrame
	default:
		compound := false
		if h.ReferenceSelect && min(numW4[b.miSize], numH4[b.miSize]) >= 2 {
			compound = t.symbol(t.cdf.compMode[t.compModeCtx()][:], b2i(want[1] > intraFrame)) == 1
		}
		if compound {
			refs = t.compRefs(want)
		} else {
			refs[0] = t.singleRef(want[0])
		}
	}
	if t.enc != nil && refs != want {
		panic("av1: encoder chose reference frames that the syntax cannot code")
	}
	b.refFrame = refs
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

// compRefs codes the reference frames of a compound block in
// read_ref_frames(), comp_ref_type and then uni_comp_ref to
// uni_comp_ref_p2 for two from the same group, or comp_ref to
// comp_ref_p2 and comp_bwdref and comp_bwdref_p1 for one from LAST_FRAME
// to GOLDEN_FRAME and one from BWDREF_FRAME to ALTREF_FRAME, and returns
// RefFrame: refs when writing, which must be a pair that they can code.
func (t *tileCoder) compRefs(refs [2]int8) [2]int8 {
	c := t.cdf
	// The contexts of Section 8.3.2: uni_comp_ref is that of
	// single_ref_p1, uni_comp_ref_p1 compares LAST2_FRAME with
	// LAST3_FRAME and GOLDEN_FRAME, uni_comp_ref_p2 is that of
	// comp_ref_p2, and the others compare the frames that each chooses
	// between.
	n := t.countRefs
	if t.symbol(c.compRefType[t.compRefTypeCtx()][:], b2i(!sameDirection(refs[0], refs[1]))) == 0 {
		if t.symbol(c.uniCompRef[refCountCtx(n(lastFrame)+n(last2Frame)+n(last3Frame)+n(goldenFrame), n(bwdrefFrame)+n(altref2Frame)+n(altrefFrame))][0][:], b2i(refs[0] == bwdrefFrame)) == 1 {
			return [2]int8{bwdrefFrame, altrefFrame}
		}
		if t.symbol(c.uniCompRef[refCountCtx(n(last2Frame), n(last3Frame)+n(goldenFrame))][1][:], b2i(refs[1] > last2Frame)) == 0 {
			return [2]int8{lastFrame, last2Frame}
		}
		if t.symbol(c.uniCompRef[refCountCtx(n(last3Frame), n(goldenFrame))][2][:], b2i(refs[1] == goldenFrame)) == 1 {
			return [2]int8{lastFrame, goldenFrame}
		}
		return [2]int8{lastFrame, last3Frame}
	}
	var ref0, ref1 int8
	if t.symbol(c.compRef[refCountCtx(n(lastFrame)+n(last2Frame), n(last3Frame)+n(goldenFrame))][0][:], b2i(refs[0] >= last3Frame)) == 0 {
		ref0 = lastFrame + int8(t.symbol(c.compRef[refCountCtx(n(lastFrame), n(last2Frame))][1][:], b2i(refs[0] == last2Frame)))
	} else {
		ref0 = last3Frame + int8(t.symbol(c.compRef[refCountCtx(n(last3Frame), n(goldenFrame))][2][:], b2i(refs[0] == goldenFrame)))
	}
	if t.symbol(c.compBwdRef[refCountCtx(n(bwdrefFrame)+n(altref2Frame), n(altrefFrame))][0][:], b2i(refs[1] == altrefFrame)) == 0 {
		ref1 = bwdrefFrame + int8(t.symbol(c.compBwdRef[refCountCtx(n(bwdrefFrame), n(altref2Frame))][1][:], b2i(refs[1] == altref2Frame)))
	} else {
		ref1 = altrefFrame
	}
	return [2]int8{ref0, ref1}
}

// sameDirection is is_samedir_ref_pair( ref0, ref1 ) of Section 8.3.2:
// whether the two reference frames are both from LAST_FRAME to
// GOLDEN_FRAME, or both from BWDREF_FRAME to ALTREF_FRAME.
func sameDirection(ref0, ref1 int8) bool { return (ref0 >= bwdrefFrame) == (ref1 >= bwdrefFrame) }

// compRefTypeCtx is the context of Section 8.3.2 for comp_ref_type.
func (t *tileCoder) compRefTypeCtx() int {
	b := &t.b
	above0, above1, left0, left1 := t.aboveRef[0], t.aboveRef[1], t.leftRef[0], t.leftRef[1]
	aboveIntra, leftIntra := above0 <= intraFrame, left0 <= intraFrame
	aboveCompInter := b.availU && !aboveIntra && above1 > intraFrame
	leftCompInter := b.availL && !leftIntra && left1 > intraFrame
	aboveUniComp := aboveCompInter && sameDirection(above0, above1)
	leftUniComp := leftCompInter && sameDirection(left0, left1)
	switch {
	case b.availU && !aboveIntra && b.availL && !leftIntra:
		samedir := b2i(sameDirection(above0, left0))
		switch {
		case !aboveCompInter && !leftCompInter:
			return 1 + 2*samedir
		case !aboveCompInter:
			if !leftUniComp {
				return 1
			}
			return 3 + samedir
		case !leftCompInter:
			if !aboveUniComp {
				return 1
			}
			return 3 + samedir
		case !aboveUniComp && !leftUniComp:
			return 0
		case !aboveUniComp || !leftUniComp:
			return 2
		}
		return 3 + b2i((above0 == bwdrefFrame) == (left0 == bwdrefFrame))
	case b.availU && b.availL:
		switch {
		case aboveCompInter:
			return 1 + 2*b2i(aboveUniComp)
		case leftCompInter:
			return 1 + 2*b2i(leftUniComp)
		}
		return 2
	case aboveCompInter:
		return 4 * b2i(aboveUniComp)
	case leftCompInter:
		return 4 * b2i(leftUniComp)
	}
	return 2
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

// interMode codes the YMode of inter_block_mode_info(): NEAREST_NEARESTMV
// for skip mode, GLOBALMV in a segment that skips or uses global
// motion, compound_mode for a compound block, and new_mv, zero_mv and
// ref_mv for another; and RefMvIdx with drl_mode, against the stack
// that findMVStack has built. When writing, they are b.yMode and
// b.refMvIdx, which must be ones that the syntax can code.
func (t *tileCoder) interMode() {
	h, b, s := t.f.hdr, &t.b, &t.stack
	mode, idx := b.yMode, b.refMvIdx
	switch {
	case b.skipMode:
		mode = nearestNearestMV
	case h.segFeatureActive(b.segmentID, segLvlSkip) || h.segFeatureActive(b.segmentID, segLvlGlobalMV):
		mode = globalMV
	case t.isCompound():
		// The context of Section 8.3.2 for compound_mode.
		ctx := compoundModeCtxMap[s.refMVCtx>>1][min(s.newMVCtx, compNewMVCtxs-1)]
		mode = nearestNearestMV + predMode(t.symbol(t.cdf.compoundMode[ctx][:], int(mode-nearestNearestMV)))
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
		panic("av1: encoder chose an inter mode that the syntax cannot code")
	}
	b.yMode = mode
	// drl_mode reads which entry of the stack the mode takes, from the
	// first for NEWMV and NEW_NEWMV or the second for a mode that
	// has_nearmv(), while there are more.
	refMvIdx := 0
	coded := false
	switch {
	case mode == newMV || mode == newNewMV:
		coded = true
		for i := 0; i < 2 && s.n > i+1; i++ {
			refMvIdx = i + t.symbol(t.cdf.drlMode[s.drlCtx[i]][:], b2i(idx > i))
			if refMvIdx == i {
				break
			}
		}
	case hasNearMV(mode):
		coded = true
		refMvIdx = 1
		for i := 1; i < 3 && s.n > i+1; i++ {
			refMvIdx = i + t.symbol(t.cdf.drlMode[s.drlCtx[i]][:], b2i(idx > i))
			if refMvIdx == i {
				break
			}
		}
	}
	if t.enc != nil && coded && refMvIdx != idx {
		panic("av1: encoder chose a RefMvIdx the syntax cannot code")
	}
	b.refMvIdx = refMvIdx
}

// compoundModeCtxMap is Compound_Mode_Ctx_Map of Section 8.3.2.
var compoundModeCtxMap = [3][compNewMVCtxs]int{
	{0, 1, 1, 1, 1},
	{1, 2, 3, 4, 4},
	{4, 4, 5, 6, 7},
}

// hasNearMV is has_nearmv() of Section 5.11.23: whether the inter mode
// takes a list from an entry of the stack after the first.
func hasNearMV(mode predMode) bool {
	return mode == nearMV || mode == nearNearMV || mode == nearNewMV || mode == newNearMV
}

// listMode is get_mode( refList ) of Section 5.11.26: the mode of a
// block that predicts from one reference frame that the inter mode
// mode gives the list refList.
func listMode(mode predMode, refList int) predMode {
	if mode < nearestNearestMV {
		return mode
	}
	return compoundListModes[mode-nearestNearestMV][refList]
}

// compoundListModes holds what get_mode() gives each list of the
// compound modes, from NEAREST_NEARESTMV.
var compoundListModes = [compoundModes][2]predMode{
	{nearestMV, nearestMV}, {nearMV, nearMV}, {nearestMV, newMV}, {newMV, nearestMV},
	{nearMV, newMV}, {newMV, nearMV}, {globalMV, globalMV}, {newMV, newMV},
}

// interPredMV is PredMv[ refList ] as assign_mv() sets it for the
// current block, an inter block whose YMode and RefMvIdx are set, from
// the stack that findMVStack has built.
func (t *tileCoder) interPredMV(refList int) motionVector {
	b, s := &t.b, &t.stack
	mode := listMode(b.yMode, refList)
	if mode == globalMV {
		return s.globalMVs[refList]
	}
	pos := b.refMvIdx
	if mode == nearestMV || mode == newMV && s.n <= 1 {
		pos = 0
	}
	return s.mvs[pos][refList]
}

// assignMV codes assign_mv( isCompound ), Section 5.11.26, for an inter
// block, and sets Mv for each list of the block: PredMv, or for a list
// of NEWMV PredMv plus the difference that read_mv() codes, which when
// writing gives b.mv. A motion vector that is_mv_valid() rejects is a
// FormatError.
func (t *tileCoder) assignMV() {
	b := &t.b
	for list := range 1 + b2i(t.isCompound()) {
		pred := t.interPredMV(list)
		if listMode(b.yMode, list) == newMV {
			b.mv[list] = t.readMV(0, list, pred)
		} else {
			b.mv[list] = pred
		}
		for _, v := range b.mv[list] {
			if max(v, -v) >= 1<<14 {
				if t.enc != nil {
					panic("av1: encoder chose a motion vector that is_mv_valid() rejects")
				}
				t.err = FormatError("motion vector out of range")
				return
			}
		}
	}
}

// interIntra codes read_interintra_mode( isCompound ), Section 5.11.28,
// and sets interintra, and for a block with inter-intra prediction
// interintra_mode, wedge_interintra and, for a wedge, wedge_index, with
// RefFrame[ 1 ] INTRA_FRAME: when writing, to those of the block, which
// must be set only where the syntax codes interintra. AngleDeltaY,
// AngleDeltaUV and use_filter_intra, which the syntax sets to 0, are 0
// for every inter block.
func (t *tileCoder) interIntra() {
	b := &t.b
	want := b.interintra
	b.interintra = false
	if !b.skipMode && t.f.seq.EnableInterintraCompound && !t.isCompound() && b.miSize >= block8x8 && b.miSize <= block32x32 {
		// The contexts of Section 8.3.2: Size_Group[ MiSize ] - 1 for
		// interintra and interintra_mode, MiSize for the others.
		ctx := sizeGroup[b.miSize] - 1
		b.interintra = t.symbol(t.cdf.interIntra[ctx][:], b2i(want)) == 1
	}
	if t.enc != nil && b.interintra != want {
		panic("av1: encoder chose interintra where the syntax does not code it")
	}
	if !b.interintra {
		return
	}
	ctx := sizeGroup[b.miSize] - 1
	b.interintraMode = interIntraMode(t.symbol(t.cdf.interIntraMode[ctx][:], int(b.interintraMode)))
	b.refFrame[1] = intraFrame
	b.wedgeInterintra = t.symbol(t.cdf.wedgeInterIntra[b.miSize][:], b2i(b.wedgeInterintra)) == 1
	if b.wedgeInterintra {
		b.wedgeIndex = t.symbol(t.cdf.wedgeIndex[b.miSize][:], b.wedgeIndex)
		b.wedgeSign = 0
	}
}

// motionMode codes read_motion_mode( isCompound ), Section 5.11.27, and
// sets motion_mode: SIMPLE where readsMotionMode finds that the syntax
// codes none, and otherwise use_obmc, which selects OBMC or SIMPLE, or,
// where the find warp samples process of Section 7.10.4 finds samples
// and the frame allows local warped motion from the reference frame,
// motion_mode. A block of LOCALWARP returns an UnsupportedError. When
// writing, motion_mode is that of the block, which must be SIMPLE where
// the syntax codes none and OBMC or SIMPLE where it codes use_obmc.
func (t *tileCoder) motionMode() {
	h, b := t.f.hdr, &t.b
	want := b.motionMode
	b.motionMode = motionSimple
	if t.readsMotionMode() {
		t.findWarpSamples()
		if h.ForceIntegerMV || t.warp.n == 0 || !h.AllowWarpedMotion || t.isScaled(b.refFrame[0]) {
			if t.symbol(t.cdf.useOBMC[b.miSize][:], b2i(want == motionOBMC)) == 1 {
				b.motionMode = motionOBMC
			}
		} else {
			b.motionMode = motionMode(t.symbol(t.cdf.motionMode[b.miSize][:], int(want)))
			if t.uses != nil {
				t.uses.motionModeOBMC += b2i(b.motionMode == motionOBMC)
			}
		}
	}
	if t.enc != nil && b.motionMode != want {
		panic("av1: encoder chose a motion_mode the syntax cannot code")
	}
	if b.motionMode == motionLocalWarp {
		t.err = UnsupportedError("warped motion")
	}
}

// readsMotionMode reports whether read_motion_mode() of Section 5.11.27
// codes use_obmc or motion_mode for the current block, whose RefFrame,
// YMode and skip_mode are set: not with skip mode, compound prediction,
// inter-intra prediction or global motion other than a translation that
// warps a block of GLOBALMV, nor for a block smaller than 8 samples in
// either direction, in a frame without is_motion_mode_switchable, or
// without an inter block above or to the left, which the has
// overlappable candidates process of Section 7.10.3 looks for.
func (t *tileCoder) readsMotionMode() bool {
	h, b := t.f.hdr, &t.b
	switch {
	case b.skipMode, !h.IsMotionModeSwitchable,
		min(blockWidth(b.miSize), blockHeight(b.miSize)) < 8,
		!h.ForceIntegerMV && (b.yMode == globalMV || b.yMode == globalGlobalMV) && h.GmType[b.refFrame[0]] > Translation,
		t.isCompound(), b.refFrame[1] == intraFrame:
		return false
	}
	return t.hasOverlappableCandidates()
}

// compoundType codes read_compound_type( isCompound ), Section 5.11.29,
// for a block that does not use LOCALWARP, and sets comp_group_idx,
// compound_idx and compound_type: COMPOUND_AVERAGE for skip mode; for a
// compound block, with comp_group_idx 0, COMPOUND_AVERAGE or
// COMPOUND_DISTANCE by compound_idx, and with comp_group_idx 1
// COMPOUND_WEDGE, with wedge_index and wedge_sign, or COMPOUND_DIFFWTD,
// with mask_type; and for another, COMPOUND_WEDGE or COMPOUND_INTRA by
// wedge_interintra for a block with inter-intra prediction, and
// COMPOUND_AVERAGE otherwise. When writing, the compound_type of a
// compound block and the syntax elements of its mask are those of the
// block, which must be ones the syntax can code.
func (t *tileCoder) compoundType() {
	seq, b := t.f.seq, &t.b
	want := b.compoundType
	b.compGroupIdx, b.compoundIdx = 0, 1
	switch {
	case b.skipMode:
		b.compoundType = compoundAverage
	case t.isCompound():
		masked := want == compoundWedge || want == compoundDiffWtd
		if seq.EnableMaskedCompound {
			b.compGroupIdx = t.symbol(t.cdf.compGroupIdx[t.compGroupIdxCtx()][:], b2i(masked))
		}
		switch {
		case b.compGroupIdx == 0:
			b.compoundType = compoundAverage
			if seq.EnableJntComp {
				b.compoundIdx = t.symbol(t.cdf.compoundIdx[t.compoundIdxCtx()][:], b2i(want == compoundAverage))
				if b.compoundIdx == 0 {
					b.compoundType = compoundDistance
				}
			}
		case wedgeBits[b.miSize] == 0:
			b.compoundType = compoundDiffWtd
		default:
			b.compoundType = compoundType(t.symbol(t.cdf.compoundType[b.miSize][:], int(want)))
		}
		switch b.compoundType {
		case compoundWedge:
			b.wedgeIndex = t.symbol(t.cdf.wedgeIndex[b.miSize][:], b.wedgeIndex)
			b.wedgeSign = t.literal(1, b.wedgeSign)
		case compoundDiffWtd:
			b.maskType = t.literal(1, b.maskType)
		}
		if t.enc != nil && b.compoundType != want {
			panic("av1: encoder chose a compound_type the syntax cannot code")
		}
	case b.interintra && b.wedgeInterintra:
		b.compoundType = compoundWedge
	case b.interintra:
		b.compoundType = compoundIntra
	default:
		b.compoundType = compoundAverage
	}
}

// compGroupIdxCtx is the context of Section 8.3.2 for comp_group_idx,
// from the comp_group_idx of the compound blocks above and to the left,
// and 3 for each that predicts from ALTREF_FRAME alone.
func (t *tileCoder) compGroupIdxCtx() int {
	f, b := t.f, &t.b
	ctx := 0
	if b.availU {
		if t.aboveRef[1] > intraFrame {
			ctx += int(f.refs[t.mi(b.miRow-1, b.miCol)].compGroupIdx)
		} else if t.aboveRef[0] == altrefFrame {
			ctx += 3
		}
	}
	if b.availL {
		if t.leftRef[1] > intraFrame {
			ctx += int(f.refs[t.mi(b.miRow, b.miCol-1)].compGroupIdx)
		} else if t.leftRef[0] == altrefFrame {
			ctx += 3
		}
	}
	return min(5, ctx)
}

// compoundIdxCtx is the context of Section 8.3.2 for compound_idx: 3
// if the two reference frames are as far from the frame, plus the
// compound_idx of the compound blocks above and to the left, and 1 for
// each that predicts from ALTREF_FRAME alone.
func (t *tileCoder) compoundIdxCtx() int {
	f, h, b := t.f, t.f.hdr, &t.b
	fwd := relativeDist(f.seq, h.OrderHints[b.refFrame[0]], h.OrderHint)
	bck := relativeDist(f.seq, h.OrderHints[b.refFrame[1]], h.OrderHint)
	ctx := 0
	if max(fwd, -fwd) == max(bck, -bck) {
		ctx = 3
	}
	if b.availU {
		if t.aboveRef[1] > intraFrame {
			ctx += int(f.refs[t.mi(b.miRow-1, b.miCol)].compoundIdx)
		} else if t.aboveRef[0] == altrefFrame {
			ctx++
		}
	}
	if b.availL {
		if t.leftRef[1] > intraFrame {
			ctx += int(f.refs[t.mi(b.miRow, b.miCol-1)].compoundIdx)
		} else if t.leftRef[0] == altrefFrame {
			ctx++
		}
	}
	return ctx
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
	// needs_interp_filter(), without LOCALWARP.
	large := min(blockWidth(b.miSize), blockHeight(b.miSize)) >= 8
	needs := true
	switch {
	case b.skipMode:
		needs = false
	case large && b.yMode == globalMV:
		needs = h.GmType[b.refFrame[0]] == Translation
	case large && b.yMode == globalGlobalMV:
		needs = h.GmType[b.refFrame[0]] == Translation || h.GmType[b.refFrame[1]] == Translation
	}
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
// direction dir, by whether the current block is compound, from the
// filters of the blocks to the left and above that predict from its
// first reference frame.
func (t *tileCoder) interpFilterCtx(dir int) int {
	f, b := t.f, &t.b
	ctx := ((dir&1)*2 + b2i(t.isCompound())) * 4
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
// RefFrames, IsInters, SkipModes, CompGroupIdxs, CompoundIdxs, Mvs and
// InterpFilters, for the motion vector prediction, the inter prediction
// and the contexts of later blocks.
func (t *tileCoder) setRefs(rows, cols int) {
	b := &t.b
	r := miRef{written: true, isInter: b.isInter, skipMode: b.skipMode, refFrame: b.refFrame}
	if b.isInter {
		for list := range 1 + b2i(t.isCompound()) {
			r.mv[list] = [2]int16{int16(b.mv[list][0]), int16(b.mv[list][1])}
		}
		r.filter = b.interpFilter
		r.compGroupIdx, r.compoundIdx = uint8(b.compGroupIdx), uint8(b.compoundIdx)
	}
	for y := range rows {
		i := t.mi(b.miRow+y, b.miCol)
		fill(t.f.refs[i:i+cols], r)
	}
}
