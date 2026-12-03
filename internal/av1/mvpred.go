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

// The motion vector prediction of Section 7.10.2 and the motion vector
// syntax of Sections 5.11.31 and 5.11.32, for an inter block of an inter
// frame, which predicts from one reference frame or, with compound
// prediction, from two, or a block of an intra frame that uses intra
// block copy, whose RefFrame[ 0 ] is INTRA_FRAME.

const (
	maxRefMVStackSize = 8   // MAX_REF_MV_STACK_SIZE
	refCatLevel       = 640 // REF_CAT_LEVEL
	mvBorder          = 128 // MV_BORDER
)

// A motionVector is a motion vector in units of 1/8 of a luma sample:
// its row, then its column component, as Mv[ ] holds them.
type motionVector [2]int32

// miRef is what the motion vector prediction, the inter prediction and
// the contexts of the mode info read of a mode info unit of a frame
// with inter blocks: whether RefFrames has been written there in the
// frame, IsInters, SkipModes, CompGroupIdxs and CompoundIdxs, RefFrames,
// Mvs by list, and InterpFilters. A motion vector of a block is less
// than 1 << 14 in magnitude, as is_mv_valid() requires. Of a block that
// predicts from one reference frame, the second list of Mvs is 0, where
// decode_block() leaves it as it was: nothing reads it, since the
// second list of RefFrames is not a reference frame.
type miRef struct {
	written, isInter          bool
	skipMode                  bool
	compGroupIdx, compoundIdx uint8
	refFrame                  [2]int8
	mv                        [2][2]int16
	filter                    [2]InterpolationFilter
}

// refStack is the state of the find MV stack process of Section 7.10.2
// for the current block: RefStackMv, WeightStack and NumMvFound,
// GlobalMvs, and the contexts that it derives, NewMvContext,
// RefMvContext, ZeroMvContext and DrlCtxStack. Of a block that predicts
// from one reference frame, only the first list of RefStackMv and
// GlobalMvs is set.
//
// temporal is set once the temporal sample process of Section 7.10.2.6
// finds a motion vector in MotionFieldMvs.
type refStack struct {
	mvs                             [maxRefMVStackSize][2]motionVector
	weights                         [maxRefMVStackSize]int
	n                               int
	globalMVs                       [2]motionVector
	newMVCtx, refMVCtx, zeroMVCtx   int
	drlCtx                          [maxRefMVStackSize]int
	foundMatch                      bool
	newMVCount                      int
	closeMatches, totalMatches      int
	foundAboveMatch, foundLeftMatch bool
	temporal                        bool
}

// isCompound is isCompound of inter_block_mode_info() for the current
// block, whose RefFrame is set: whether it predicts from two reference
// frames.
func (t *tileCoder) isCompound() bool { return t.b.refFrame[1] > intraFrame }

// findMVStack is the find MV stack process of Section 7.10.2 for the
// current block, whose RefFrame is set, with isCompound as it gives. It
// leaves the stack and the contexts in t.stack.
func (t *tileCoder) findMVStack() {
	b := &t.b
	s := &t.stack
	*s = refStack{}
	s.globalMVs[0] = t.setupGlobalMV(0)
	if t.isCompound() {
		s.globalMVs[1] = t.setupGlobalMV(1)
	}
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	t.scanRow(-1)
	s.foundAboveMatch, s.foundMatch = s.foundMatch, false
	t.scanCol(-1)
	s.foundLeftMatch, s.foundMatch = s.foundMatch, false
	if max(bw4, bh4) <= 16 {
		t.scanPoint(-1, bw4)
	}
	if s.foundMatch {
		s.foundAboveMatch = true
	}
	s.closeMatches = b2i(s.foundAboveMatch) + b2i(s.foundLeftMatch)
	numNearest, numNew := s.n, s.newMVCount
	for i := range numNearest {
		s.weights[i] += refCatLevel
	}
	// ZeroMvContext is 0 unless the temporal scan sets it.
	if t.f.hdr.UseRefFrameMVs {
		t.temporalScan()
	}
	t.scanPoint(-1, -1)
	if s.foundMatch {
		s.foundAboveMatch = true
	}
	s.foundMatch = false
	t.scanRow(-3)
	if s.foundMatch {
		s.foundAboveMatch = true
	}
	s.foundMatch = false
	t.scanCol(-3)
	if s.foundMatch {
		s.foundLeftMatch = true
	}
	s.foundMatch = false
	if bh4 > 1 {
		t.scanRow(-5)
	}
	if s.foundMatch {
		s.foundAboveMatch = true
	}
	s.foundMatch = false
	if bw4 > 1 {
		t.scanCol(-5)
	}
	if s.foundMatch {
		s.foundLeftMatch = true
	}
	s.totalMatches = b2i(s.foundAboveMatch) + b2i(s.foundLeftMatch)
	s.sort(0, numNearest)
	s.sort(numNearest, s.n)
	if s.n < 2 {
		t.extraSearch()
	}
	t.contextAndClamp(numNew)
}

// setupGlobalMV is the setup global MV process of Section 7.10.2.1 for
// the list refList of the current block: the motion vector that the
// global motion of RefFrame[ refList ] gives the centre of the block, or
// zero for INTRA_FRAME.
func (t *tileCoder) setupGlobalMV(refList int) motionVector {
	h, b := t.f.hdr, &t.b
	ref := b.refFrame[refList]
	if ref <= intraFrame || h.GmType[ref] == Identity {
		return motionVector{}
	}
	gm := &h.GmParams[ref]
	var mv motionVector
	if h.GmType[ref] == Translation {
		// Section 7.10.2.1 takes the row from gm_params[ ref ][ 0 ] and
		// the column from gm_params[ ref ][ 1 ].
		mv = motionVector{gm[0] >> (warpedModelPrecBits - 3), gm[1] >> (warpedModelPrecBits - 3)}
	} else {
		x := int64(b.miCol*4 + blockWidth(b.miSize)/2 - 1)
		y := int64(b.miRow*4 + blockHeight(b.miSize)/2 - 1)
		xc := (int64(gm[2])-1<<warpedModelPrecBits)*x + int64(gm[3])*y + int64(gm[0])
		yc := int64(gm[4])*x + (int64(gm[5])-1<<warpedModelPrecBits)*y + int64(gm[1])
		if h.AllowHighPrecisionMV {
			mv = motionVector{int32(round2Signed(yc, warpedModelPrecBits-3)), int32(round2Signed(xc, warpedModelPrecBits-3))}
		} else {
			mv = motionVector{int32(round2Signed(yc, warpedModelPrecBits-2) * 2), int32(round2Signed(xc, warpedModelPrecBits-2) * 2)}
		}
	}
	return t.lowerMVPrecision(mv)
}

// scanRow is the scan row process of Section 7.10.2.2.
func (t *tileCoder) scanRow(deltaRow int) {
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
		t.addRefMVCandidate(mvRow, mvCol, 2*n)
		i += n
	}
}

// scanCol is the scan col process of Section 7.10.2.3.
func (t *tileCoder) scanCol(deltaCol int) {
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
		t.addRefMVCandidate(mvRow, mvCol, 2*n)
		i += n
	}
}

// scanPoint is the scan point process of Section 7.10.2.4.
func (t *tileCoder) scanPoint(deltaRow, deltaCol int) {
	b := &t.b
	mvRow, mvCol := b.miRow+deltaRow, b.miCol+deltaCol
	if t.isInside(mvRow, mvCol) && t.f.refs[t.mi(mvRow, mvCol)].written {
		t.addRefMVCandidate(mvRow, mvCol, 4)
	}
}

// temporalScan is the temporal scan process of Section 7.10.2.5: it
// looks up MotionFieldMvs at every other 8 × 8 block of the current
// block, or every fourth in a direction of 64 samples or more, up to 64
// samples in, and, for a block from 8 × 8 to smaller than 64 × 64, at
// three positions below and to the right of it that are in the same 64
// × 64 block.
func (t *tileCoder) temporalScan() {
	b := &t.b
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	stepW4, stepH4 := 2, 2
	if bw4 >= 16 {
		stepW4 = 4
	}
	if bh4 >= 16 {
		stepH4 = 4
	}
	for deltaRow := 0; deltaRow < min(bh4, 16); deltaRow += stepH4 {
		for deltaCol := 0; deltaCol < min(bw4, 16); deltaCol += stepW4 {
			t.addTplRefMV(deltaRow, deltaCol)
		}
	}
	if bh4 < int(numH4[block8x8]) || bh4 >= int(numH4[block64x64]) || bw4 < int(numW4[block8x8]) || bw4 >= int(numW4[block64x64]) {
		return
	}
	// tplSamplePos, each checked by check_sb_border().
	for _, d := range [3][2]int{{bh4, -2}, {bh4, bw4}, {bh4 - 2, bw4}} {
		row, col := b.miRow&15+d[0], b.miCol&15+d[1]
		if row >= 0 && row < 16 && col >= 0 && col < 16 {
			t.addTplRefMV(d[0], d[1])
		}
	}
}

// addTplRefMV is the temporal sample process of Section 7.10.2.6: it
// adds the motion vectors of MotionFieldMvs for RefFrame[ 0 ], and of a
// compound block for RefFrame[ 1 ] too, at the 8 × 8 block deltaRow and
// deltaCol units of 4 × 4 samples from the current block, with a weight
// of 2, and sets ZeroMvContext from them at the block's own position.
func (t *tileCoder) addTplRefMV(deltaRow, deltaCol int) {
	b, s := &t.b, &t.stack
	mvRow, mvCol := (b.miRow+deltaRow)|1, (b.miCol+deltaCol)|1
	if !t.isInside(mvRow, mvCol) {
		return
	}
	origin := deltaRow == 0 && deltaCol == 0
	if origin {
		s.zeroMVCtx = 1
	}
	lists := 1 + b2i(t.isCompound())
	var cand [2]motionVector
	for list := range lists {
		mv, ok := t.f.motionField.mv(b.refFrame[list], mvRow>>1, mvCol>>1)
		if !ok {
			return
		}
		cand[list] = mv
	}
	far := false
	for list := range lists {
		cand[list] = t.lowerMVPrecision(cand[list])
		c, g := cand[list], s.globalMVs[list]
		far = far || max(c[0]-g[0], g[0]-c[0]) >= 16 || max(c[1]-g[1], g[1]-c[1]) >= 16
	}
	if origin {
		s.zeroMVCtx = b2i(far)
	}
	s.temporal = true
	for idx := range s.n {
		if s.mvs[idx][0] == cand[0] && (lists == 1 || s.mvs[idx][1] == cand[1]) {
			s.weights[idx] += 2
			return
		}
	}
	if s.n < maxRefMVStackSize {
		s.mvs[s.n], s.weights[s.n] = cand, 2
		s.n++
	}
}

// addRefMVCandidate is the add reference motion vector process of
// Section 7.10.2.7: for a block that predicts from one reference frame,
// the search stack process of Section 7.10.2.8 for each list of the
// candidate whose reference frame is RefFrame[ 0 ], and for a compound
// block the compound search stack process of Section 7.10.2.9 if the
// candidate predicts from the same two reference frames.
func (t *tileCoder) addRefMVCandidate(mvRow, mvCol, weight int) {
	f, b := t.f, &t.b
	i := t.mi(mvRow, mvCol)
	r := &f.refs[i]
	if !r.isInter {
		return
	}
	if t.isCompound() {
		if r.refFrame == b.refFrame {
			t.compoundSearchStack(i, weight)
		}
		return
	}
	for candList, ref := range r.refFrame {
		if ref == b.refFrame[0] {
			t.searchStack(i, candList, weight)
		}
	}
}

// searchStack is the search stack process of Section 7.10.2.8 for the
// list candList of the candidate at mode info unit i.
func (t *tileCoder) searchStack(i, candList, weight int) {
	f, b, s := t.f, &t.b, &t.stack
	r := &f.refs[i]
	candMode, candSize := f.yModes[i], f.miSizes[i]
	large := min(blockWidth(candSize), blockHeight(candSize)) >= 8
	cand := motionVector{int32(r.mv[candList][0]), int32(r.mv[candList][1])}
	if (candMode == globalMV || candMode == globalGlobalMV) && f.hdr.GmType[b.refFrame[0]] > Translation && large {
		cand = s.globalMVs[0]
	}
	cand = t.lowerMVPrecision(cand)
	if hasNewMV(candMode) {
		s.newMVCount++
	}
	s.foundMatch = true
	for idx := range s.n {
		if s.mvs[idx][0] == cand {
			s.weights[idx] += weight
			return
		}
	}
	if s.n < maxRefMVStackSize {
		s.mvs[s.n][0], s.weights[s.n] = cand, weight
		s.n++
	}
}

// compoundSearchStack is the compound search stack process of Section
// 7.10.2.9 for the candidate at mode info unit i.
func (t *tileCoder) compoundSearchStack(i, weight int) {
	f, b, s := t.f, &t.b, &t.stack
	r := &f.refs[i]
	candMode := f.yModes[i]
	var cand [2]motionVector
	for list := range cand {
		cand[list] = motionVector{int32(r.mv[list][0]), int32(r.mv[list][1])}
		if candMode == globalGlobalMV && f.hdr.GmType[b.refFrame[list]] > Translation {
			cand[list] = s.globalMVs[list]
		}
		cand[list] = t.lowerMVPrecision(cand[list])
	}
	s.foundMatch = true
	found := false
	for idx := range s.n {
		if s.mvs[idx] == cand {
			s.weights[idx] += weight
			found = true
			break
		}
	}
	if !found && s.n < maxRefMVStackSize {
		s.mvs[s.n], s.weights[s.n] = cand, weight
		s.n++
	}
	if hasNewMV(candMode) {
		s.newMVCount++
	}
}

// hasNewMV is has_newmv( mode ) of Section 7.10.2.9: whether the inter
// mode codes a motion vector difference for one of its lists.
func hasNewMV(mode predMode) bool {
	switch mode {
	case newMV, newNewMV, nearNewMV, newNearMV, nearestNewMV, newNearestMV:
		return true
	}
	return false
}

// lowerMVPrecision is the lower precision process of Section 7.10.2.10:
// without allow_high_precision_mv it rounds each component of mv to a
// quarter sample, or with force_integer_mv to a whole sample, towards
// zero at a half.
func (t *tileCoder) lowerMVPrecision(mv motionVector) motionVector {
	h := t.f.hdr
	if h.AllowHighPrecisionMV {
		return mv
	}
	for i, v := range mv {
		if h.ForceIntegerMV {
			a := (max(v, -v) + 3) >> 3 << 3
			if v > 0 {
				mv[i] = a
			} else {
				mv[i] = -a
			}
		} else if v&1 != 0 {
			if v > 0 {
				mv[i]--
			} else {
				mv[i]++
			}
		}
	}
	return mv
}

// sort is the sorting process of Section 7.10.2.11: a stable sort of the
// entries from start to before end by decreasing weight. swap_stack()
// swaps the second list of RefStackMv only for a compound block, but
// the second list of any other block is not read.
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

// extraMVs holds RefIdMvs and RefIdCount, or RefDiffMvs and
// RefDiffCount, of the extra search process of Section 7.10.2.12 for a
// compound block, by list.
type extraMVs struct {
	mvs [2][2]motionVector
	n   [2]int
}

// extraSearch is the extra search process of Section 7.10.2.12, with
// the add extra mv candidate process of Section 7.10.2.13: it looks at
// the blocks above and to the left that predict from other reference
// frames. For a block that predicts from one reference frame it adds
// their motion vectors, and fills the stack up to two entries with
// GlobalMvs[ 0 ] without counting them; for a compound block it adds
// two pairs, of those of each list's reference frame first, those of
// other reference frames next and GlobalMvs last, or one, other than
// the one entry of the stack.
func (t *tileCoder) extraSearch() {
	f, b, s := t.f, &t.b, &t.stack
	w4 := min(16, int(numW4[b.miSize]), f.miCols-b.miCol)
	h4 := min(16, int(numH4[b.miSize]), f.miRows-b.miRow)
	num4x4 := min(w4, h4)
	var id, diff extraMVs
	for pass := range 2 {
		for idx := 0; idx < num4x4 && s.n < 2; {
			mvRow, mvCol := b.miRow-1, b.miCol+idx
			if pass == 1 {
				mvRow, mvCol = b.miRow+idx, b.miCol-1
			}
			if !t.isInside(mvRow, mvCol) {
				break
			}
			t.addExtraMVCandidate(mvRow, mvCol, &id, &diff)
			if pass == 0 {
				idx += int(numW4[f.miSizes[t.mi(mvRow, mvCol)]])
			} else {
				idx += int(numH4[f.miSizes[t.mi(mvRow, mvCol)]])
			}
		}
	}
	if !t.isCompound() {
		for idx := s.n; idx < 2; idx++ {
			s.mvs[idx][0] = s.globalMVs[0]
		}
		return
	}
	var combined [2][2]motionVector
	for list := range 2 {
		n := 0
		for idx := range id.n[list] {
			combined[n][list] = id.mvs[list][idx]
			n++
		}
		for idx := 0; idx < diff.n[list] && n < 2; idx++ {
			combined[n][list] = diff.mvs[list][idx]
			n++
		}
		for ; n < 2; n++ {
			combined[n][list] = s.globalMVs[list]
		}
	}
	if s.n == 1 {
		if combined[0] == s.mvs[0] {
			s.mvs[s.n] = combined[1]
		} else {
			s.mvs[s.n] = combined[0]
		}
		s.weights[s.n] = 2
		s.n++
		return
	}
	for idx := range 2 {
		s.mvs[s.n], s.weights[s.n] = combined[idx], 2
		s.n++
	}
}

// addExtraMVCandidate is the add extra mv candidate process of Section
// 7.10.2.13 for the candidate at mvRow and mvCol: for a compound block
// it adds the motion vector of each list of the candidate that predicts
// from a reference frame to id, for each list of the block whose
// reference frame it is, and to diff for the other, negated if the two
// reference frames lie on different sides of the frame; for any other
// block it adds them, negated so, to the stack.
func (t *tileCoder) addExtraMVCandidate(mvRow, mvCol int, id, diff *extraMVs) {
	h, b, s := t.f.hdr, &t.b, &t.stack
	r := &t.f.refs[t.mi(mvRow, mvCol)]
	for candList, candRef := range r.refFrame {
		if candRef <= intraFrame {
			continue
		}
		mv := motionVector{int32(r.mv[candList][0]), int32(r.mv[candList][1])}
		if t.isCompound() {
			for list, ref := range b.refFrame {
				cand := mv
				switch {
				case candRef == ref && id.n[list] < 2:
					id.mvs[list][id.n[list]] = cand
					id.n[list]++
				case diff.n[list] < 2:
					if h.RefFrameSignBias[candRef] != h.RefFrameSignBias[ref] {
						cand = motionVector{-cand[0], -cand[1]}
					}
					diff.mvs[list][diff.n[list]] = cand
					diff.n[list]++
				}
			}
			continue
		}
		if h.RefFrameSignBias[candRef] != h.RefFrameSignBias[b.refFrame[0]] {
			mv = motionVector{-mv[0], -mv[1]}
		}
		found := false
		for idx := range s.n {
			if s.mvs[idx][0] == mv {
				found = true
				break
			}
		}
		if !found {
			s.mvs[s.n][0], s.weights[s.n] = mv, 2
			s.n++
		}
	}
}

// contextAndClamp is the context and clamping process of Section
// 7.10.2.14: it sets DrlCtxStack, clamps the motion vectors found of
// each list of the block, and sets NewMvContext and RefMvContext.
func (t *tileCoder) contextAndClamp(numNew int) {
	s := &t.stack
	lists := 1 + b2i(t.isCompound())
	for idx := range s.n {
		z := 0
		if idx+1 < s.n {
			w0, w1 := s.weights[idx], s.weights[idx+1]
			switch {
			case w0 < refCatLevel:
				z = 2
			case w1 < refCatLevel:
				z = 1
			}
		}
		s.drlCtx[idx] = z
		for list := range lists {
			s.mvs[idx][list] = t.clampMV(s.mvs[idx][list])
		}
	}
	switch s.closeMatches {
	case 0:
		s.newMVCtx, s.refMVCtx = min(s.totalMatches, 1), s.totalMatches
	case 1:
		s.newMVCtx, s.refMVCtx = 3-min(numNew, 1), 2+s.totalMatches
	default:
		s.newMVCtx, s.refMVCtx = 5-min(numNew, 1), 5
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

// hasOverlappableCandidates is the has overlappable candidates process of
// Section 7.10.3: whether a block above or to the left of the current
// block, looked at every 8 samples, is an inter block.
func (t *tileCoder) hasOverlappableCandidates() bool {
	f, b := t.f, &t.b
	if b.availU {
		for x4 := b.miCol; x4 < min(f.miCols, b.miCol+int(numW4[b.miSize])); x4 += 2 {
			if f.refs[t.mi(b.miRow-1, x4|1)].refFrame[0] > intraFrame {
				return true
			}
		}
	}
	if b.availL {
		for y4 := b.miRow; y4 < min(f.miRows, b.miRow+int(numH4[b.miSize])); y4 += 2 {
			if f.refs[t.mi(y4|1, b.miCol-1)].refFrame[0] > intraFrame {
				return true
			}
		}
	}
	return false
}

// leastSquaresSamplesMax is LEAST_SQUARES_SAMPLES_MAX of Section 3, the
// most candidates that the find warp samples process scans.
const leastSquaresSamplesMax = 8

// warpSamples is the state of the find warp samples process of Section
// 7.10.4 for the current block: NumSamples, NumSamplesScanned, and
// CandList, whose first NumSamples entries hold the source and
// destination positions of a sample, in units of 1/8 luma sample.
type warpSamples struct {
	n, scanned int
	cands      [leastSquaresSamplesMax][4]int
}

// findWarpSamples is the find warp samples process of Section 7.10.4
// for the current block, whose RefFrame and Mv are set: it scans the
// blocks above, to the left, above and to the left and, for a block of
// up to 64 samples each way, above and to the right that predict from
// RefFrame[ 0 ] alone, and leaves in t.warp those whose motion vectors
// are close enough to Mv[ 0 ], or the first of them if none is.
func (t *tileCoder) findWarpSamples() {
	f, b := t.f, &t.b
	t.warp = warpSamples{}
	w4, h4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	doTopLeft, doTopRight := true, true
	if b.availU {
		srcW := int(numW4[f.miSizes[t.mi(b.miRow-1, b.miCol)]])
		if w4 <= srcW {
			colOffset := -(b.miCol & (srcW - 1))
			if colOffset < 0 {
				doTopLeft = false
			}
			if colOffset+srcW > w4 {
				doTopRight = false
			}
			t.addSample(-1, 0)
		} else {
			for i, step := 0, 0; i < min(w4, f.miCols-b.miCol); i += step {
				step = min(w4, int(numW4[f.miSizes[t.mi(b.miRow-1, b.miCol+i)]]))
				t.addSample(-1, i)
			}
		}
	}
	if b.availL {
		srcH := int(numH4[f.miSizes[t.mi(b.miRow, b.miCol-1)]])
		if h4 <= srcH {
			if b.miRow&(srcH-1) != 0 {
				// rowOffset is less than 0.
				doTopLeft = false
			}
			t.addSample(0, -1)
		} else {
			for i, step := 0, 0; i < min(h4, f.miRows-b.miRow); i += step {
				step = min(h4, int(numH4[f.miSizes[t.mi(b.miRow+i, b.miCol-1)]]))
				t.addSample(i, -1)
			}
		}
	}
	if doTopLeft {
		t.addSample(-1, -1)
	}
	if doTopRight && max(w4, h4) <= 16 {
		t.addSample(-1, w4)
	}
	if t.warp.n == 0 && t.warp.scanned > 0 {
		t.warp.n = 1
	}
}

// addSample is the add sample process of Section 7.10.4.2 for the block
// deltaRow and deltaCol mode info units from the current block.
func (t *tileCoder) addSample(deltaRow, deltaCol int) {
	f, b, w := t.f, &t.b, &t.warp
	if w.scanned >= leastSquaresSamplesMax {
		return
	}
	mvRow, mvCol := b.miRow+deltaRow, b.miCol+deltaCol
	if !t.isInside(mvRow, mvCol) {
		return
	}
	if r := &f.refs[t.mi(mvRow, mvCol)]; !r.written || r.refFrame[0] != b.refFrame[0] || r.refFrame[1] != noneFrame {
		return
	}
	candSz := f.miSizes[t.mi(mvRow, mvCol)]
	candW4, candH4 := int(numW4[candSz]), int(numH4[candSz])
	candRow, candCol := mvRow&^(candH4-1), mvCol&^(candW4-1)
	midY, midX := candRow*4+candH4*2-1, candCol*4+candW4*2-1
	threshold := min(max(blockWidth(b.miSize), blockHeight(b.miSize), 16), 112)
	mv := f.refs[t.mi(candRow, candCol)].mv[0]
	mvDiffRow := absInt(int(mv[0]) - int(b.mv[0][0]))
	mvDiffCol := absInt(int(mv[1]) - int(b.mv[0][1]))
	valid := mvDiffRow+mvDiffCol <= threshold
	w.scanned++
	if !valid && w.scanned > 1 {
		return
	}
	w.cands[w.n] = [4]int{midY * 8, midX * 8, midY*8 + int(mv[0]), midX*8 + int(mv[1])}
	if valid {
		w.n++
	}
}

// readMV codes read_mv( ref ), Section 5.11.31, with the CDFs of MvCtx
// ctx, and returns Mv[ ref ]: pred plus the difference that it codes,
// which when writing is that between b.mv[ ref ] and pred.
func (t *tileCoder) readMV(ctx, ref int, pred motionVector) motionVector {
	var diff motionVector
	if t.enc != nil {
		mv := t.b.mv[ref]
		diff = motionVector{mv[0] - pred[0], mv[1] - pred[1]}
	}
	c := &t.cdf.mv[ctx]
	// mv_joint: bit 0 for a column difference, bit 1 for a row one.
	joint := t.symbol(c.joint[:], b2i(diff[1] != 0)|b2i(diff[0] != 0)<<1)
	if joint&2 != 0 {
		diff[0] = t.mvComponent(c, 0, diff[0])
	}
	if joint&1 != 0 {
		diff[1] = t.mvComponent(c, 1, diff[1])
	}
	return motionVector{pred[0] + diff[0], pred[1] + diff[1]}
}

// mvComponent codes read_mv_component( comp ), Section 5.11.32, with the
// CDFs c, and returns the difference it codes, which when writing is v:
// not zero, at most 1 << 14 in magnitude, and with the fractional bits
// that the syntax codes, a multiple of 8 with force_integer_mv and of 2
// without allow_high_precision_mv.
func (t *tileCoder) mvComponent(c *mvCDFs, comp int, v int32) int32 {
	h := t.f.hdr
	mag := int(max(v, -v))
	// offset is mag - 1 less the magnitude that mv_class starts at:
	// mv_class0_bit or the bits of mv_bit, then mv_fr or mv_class0_fr,
	// then mv_hp or mv_class0_hp.
	class, offset := 0, 0
	if t.enc != nil {
		if mag == 0 || mag > 1<<14 || h.ForceIntegerMV && mag&7 != 0 || !h.AllowHighPrecisionMV && mag&1 != 0 {
			panic("av1: encoder chose a motion vector difference the syntax cannot code")
		}
		offset = mag - 1
		if mag > 16 {
			class = bitLen(mag-1) - 4
			offset -= class0Size << (class + 2)
		}
	}
	sign := t.symbol(c.sign[comp][:], b2i(v < 0)) == 1
	class = t.symbol(c.class[comp][:], class)
	var d int
	var fr, hp []uint16
	if class == 0 {
		d = t.symbol(c.class0Bit[comp][:], offset>>3)
		fr, hp = c.class0Fr[comp][d][:], c.class0Hp[comp][:]
		mag = 0
	} else {
		for i := range class {
			d |= t.symbol(c.bit[comp][i][:], offset>>(3+i)&1) << i
		}
		fr, hp = c.fr[comp][:], c.hp[comp][:]
		mag = class0Size << (class + 2)
	}
	frac := 3
	if !h.ForceIntegerMV {
		frac = t.symbol(fr, offset>>1&3)
	}
	bit := 1
	if h.AllowHighPrecisionMV {
		bit = t.symbol(hp, offset&1)
	}
	mag += (d<<3 | frac<<1 | bit) + 1
	if sign {
		return -int32(mag)
	}
	return int32(mag)
}
