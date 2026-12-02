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
// syntax of Sections 5.11.31 and 5.11.32, for a block predicted from one
// reference: an inter block of an inter frame, or a block of an intra
// frame that uses intra block copy, whose RefFrame[ 0 ] is INTRA_FRAME.
// The decoder decodes no compound block, so that the find MV stack
// process runs with isCompound equal to 0, and no block that it reads
// has a second reference frame after INTRA_FRAME: the processes look
// only at the first list of each candidate, which is the only one whose
// RefFrames can match.

const (
	maxRefMVStackSize = 8   // MAX_REF_MV_STACK_SIZE
	refCatLevel       = 640 // REF_CAT_LEVEL
	mvBorder          = 128 // MV_BORDER
)

// A motionVector is a motion vector in units of 1/8 of a luma sample:
// its row, then its column component, as Mv[ ] holds them.
type motionVector [2]int32

// miRef is what the motion vector prediction and the inter prediction
// read of a mode info unit of a frame with inter blocks: whether
// RefFrames has been written there in the frame, IsInters, RefFrames,
// Mvs for the first list, and InterpFilters. A motion vector of a block
// is less than 1 << 14 in magnitude, as is_mv_valid() requires.
type miRef struct {
	written, isInter bool
	refFrame         [2]int8
	mv               [2]int16
	filter           [2]InterpolationFilter
}

// refStack is the state of the find MV stack process of Section 7.10.2
// for the current block: RefStackMv for the first list, WeightStack and
// NumMvFound, GlobalMvs[ 0 ], and the contexts that it derives,
// NewMvContext, RefMvContext, ZeroMvContext and DrlCtxStack.
//
// temporal is set once the temporal sample process of Section 7.10.2.6
// finds a motion vector in MotionFieldMvs.
type refStack struct {
	mvs                             [maxRefMVStackSize]motionVector
	weights                         [maxRefMVStackSize]int
	n                               int
	globalMV                        motionVector
	newMVCtx, refMVCtx, zeroMVCtx   int
	drlCtx                          [maxRefMVStackSize]int
	foundMatch                      bool
	newMVCount                      int
	closeMatches, totalMatches      int
	foundAboveMatch, foundLeftMatch bool
	temporal                        bool
}

// findMVStack is the find MV stack process of Section 7.10.2, with
// isCompound equal to 0, for the current block, whose RefFrame[ 0 ] is
// set. It leaves the stack and the contexts in t.stack.
func (t *tileCoder) findMVStack() {
	b := &t.b
	s := &t.stack
	*s = refStack{globalMV: t.setupGlobalMV()}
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
// the first list of the current block: the motion vector that the
// global motion of RefFrame[ 0 ] gives the centre of the block, or zero
// for INTRA_FRAME.
func (t *tileCoder) setupGlobalMV() motionVector {
	h, b := t.f.hdr, &t.b
	ref := b.refFrame[0]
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

// temporalScan is the temporal scan process of Section 7.10.2.5 with
// isCompound equal to 0: it looks up MotionFieldMvs at every other 8 ×
// 8 block of the current block, or every fourth in a direction of 64
// samples or more, up to 64 samples in, and, for a block from 8 × 8 to
// smaller than 64 × 64, at three positions below and to the right of it
// that are in the same 64 × 64 block.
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

// addTplRefMV is the temporal sample process of Section 7.10.2.6 with
// isCompound equal to 0: it adds the motion vector of MotionFieldMvs for
// RefFrame[ 0 ] at the 8 × 8 block deltaRow and deltaCol units of 4 × 4
// samples from the current block, with a weight of 2, and sets
// ZeroMvContext from that at the block's own position.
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
	cand, ok := t.f.motionField.mv(b.refFrame[0], mvRow>>1, mvCol>>1)
	if !ok {
		return
	}
	cand = t.lowerMVPrecision(cand)
	if origin {
		g := s.globalMV
		s.zeroMVCtx = b2i(max(cand[0]-g[0], g[0]-cand[0]) >= 16 || max(cand[1]-g[1], g[1]-cand[1]) >= 16)
	}
	s.temporal = true
	for idx := range s.n {
		if s.mvs[idx] == cand {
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
// Section 7.10.2.7, with the search stack process of Section 7.10.2.8,
// for the first list of the candidate, the only one whose reference
// frame can be RefFrame[ 0 ].
func (t *tileCoder) addRefMVCandidate(mvRow, mvCol, weight int) {
	f, b, s := t.f, &t.b, &t.stack
	i := t.mi(mvRow, mvCol)
	r := &f.refs[i]
	if !r.isInter || r.refFrame[0] != b.refFrame[0] {
		return
	}
	candMode, candSize := f.yModes[i], f.miSizes[i]
	large := min(blockWidth(candSize), blockHeight(candSize)) >= 8
	cand := motionVector{int32(r.mv[0]), int32(r.mv[1])}
	if candMode == globalMV && f.hdr.GmType[b.refFrame[0]] > Translation && large {
		cand = s.globalMV
	}
	cand = t.lowerMVPrecision(cand)
	// has_newmv() of a single reference mode.
	if candMode == newMV {
		s.newMVCount++
	}
	s.foundMatch = true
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

// extraSearch is the extra search process of Section 7.10.2.12 with
// isCompound equal to 0, with the add extra mv candidate process of
// Section 7.10.2.13: it adds the motion vectors of the blocks above and
// to the left that predict from another reference frame, and fills the
// stack up to two entries with GlobalMvs[ 0 ], without counting them.
func (t *tileCoder) extraSearch() {
	f, b, s := t.f, &t.b, &t.stack
	w4 := min(16, int(numW4[b.miSize]), f.miCols-b.miCol)
	h4 := min(16, int(numH4[b.miSize]), f.miRows-b.miRow)
	num4x4 := min(w4, h4)
	for pass := range 2 {
		for idx := 0; idx < num4x4 && s.n < 2; {
			mvRow, mvCol := b.miRow-1, b.miCol+idx
			if pass == 1 {
				mvRow, mvCol = b.miRow+idx, b.miCol-1
			}
			if !t.isInside(mvRow, mvCol) {
				break
			}
			t.addExtraMVCandidate(mvRow, mvCol)
			if pass == 0 {
				idx += int(numW4[f.miSizes[t.mi(mvRow, mvCol)]])
			} else {
				idx += int(numH4[f.miSizes[t.mi(mvRow, mvCol)]])
			}
		}
	}
	for idx := s.n; idx < 2; idx++ {
		s.mvs[idx] = s.globalMV
	}
}

// addExtraMVCandidate is the add extra mv candidate process of Section
// 7.10.2.13 with isCompound equal to 0, for the first list of the
// candidate, the only one that can predict from a reference frame.
func (t *tileCoder) addExtraMVCandidate(mvRow, mvCol int) {
	h, b, s := t.f.hdr, &t.b, &t.stack
	r := &t.f.refs[t.mi(mvRow, mvCol)]
	candRef := r.refFrame[0]
	if candRef <= intraFrame {
		return
	}
	cand := motionVector{int32(r.mv[0]), int32(r.mv[1])}
	if h.RefFrameSignBias[candRef] != h.RefFrameSignBias[b.refFrame[0]] {
		cand = motionVector{-cand[0], -cand[1]}
	}
	for idx := range s.n {
		if s.mvs[idx] == cand {
			return
		}
	}
	s.mvs[s.n], s.weights[s.n] = cand, 2
	s.n++
}

// contextAndClamp is the context and clamping process of Section
// 7.10.2.14 with isCompound equal to 0: it sets DrlCtxStack, clamps the
// motion vectors found, and sets NewMvContext and RefMvContext.
func (t *tileCoder) contextAndClamp(numNew int) {
	s := &t.stack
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
		s.mvs[idx] = t.clampMV(s.mvs[idx])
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

// readMV codes read_mv( 0 ), Section 5.11.31, with the CDFs of MvCtx ctx,
// and returns Mv[ 0 ]: pred plus the difference that it codes, which when
// writing is that between b.mv and pred.
func (t *tileCoder) readMV(ctx int, pred motionVector) motionVector {
	var diff motionVector
	if t.enc != nil {
		diff = motionVector{t.b.mv[0] - pred[0], t.b.mv[1] - pred[1]}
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
