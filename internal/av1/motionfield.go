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

// The motion field of Sections 7.9 and 7.19: the motion vectors that a
// frame saves with it, and their projection, by a later frame with
// use_ref_frame_mvs, onto the 8 × 8 grid of that frame, from which the
// temporal scan of Section 7.10.2.5 takes candidates.

const (
	mfmvStackSize    = 3         // MFMV_STACK_SIZE
	maxFrameDistance = 31        // MAX_FRAME_DISTANCE
	maxOffsetWidth   = 8         // MAX_OFFSET_WIDTH
	maxOffsetHeight  = 0         // MAX_OFFSET_HEIGHT
	refMVsLimit      = 1<<12 - 1 // REFMVS_LIMIT
	miSizeLog2       = 2         // MI_SIZE_LOG2
)

// divMult is Div_Mult of Section 7.9.3.
var divMult = [32]int64{
	0, 16384, 8192, 5461, 4096, 3276, 2730, 2340, 2048, 1820, 1638,
	1489, 1365, 1260, 1170, 1092, 1024, 963, 910, 862, 819, 780,
	744, 712, 682, 655, 630, 606, 585, 564, 546, 528,
}

// A savedMV is what the motion field motion vector storage process of
// Section 7.19 prepares at one mode info position, and the reference
// frame update process of Section 7.20 saves as SavedRefFrames and
// SavedMvs: MfRefFrames, NONE where no motion vector is saved, and
// MfMvs.
type savedMV struct {
	mv  [2]int16
	ref int8
}

// savedMotionField returns what the reference frame update process
// saves of the frame f, once it is decoded, as SavedRefFrames and
// SavedMvs, which the motion field motion vector storage process of
// Section 7.19 prepares: of each 8 × 8 block of luma samples, MiCols >>
// 1 to a row and MiRows >> 1 rows, the values at its odd row and odd
// column, the only ones that the projection process of Section 7.9.2
// reads. An intra frame, which the projection process does not read,
// saves nil.
//
// The process looks at both lists of RefFrames, and keeps the last
// whose reference frame comes before the frame in order, with a motion
// vector of at most REFMVS_LIMIT in each component: of a compound block
// whose two reference frames both qualify, the second.
func (f *frameState) savedMotionField() []savedMV {
	h := f.hdr
	if h.frameIsIntra() {
		return nil
	}
	w8, h8 := f.miCols>>1, f.miRows>>1
	saved := make([]savedMV, w8*h8)
	for y8 := range h8 {
		for x8 := range w8 {
			s := savedMV{ref: noneFrame}
			r := &f.refs[(2*y8+1)*f.miCols+2*x8+1]
			for list, ref := range r.refFrame {
				mv := r.mv[list]
				if ref > intraFrame && relativeDist(f.seq, h.OrderHints[ref], h.OrderHint) < 0 &&
					max(mv[0], -mv[0]) <= refMVsLimit && max(mv[1], -mv[1]) <= refMVsLimit {
					s = savedMV{mv: mv, ref: ref}
				}
			}
			saved[y8*w8+x8] = s
		}
	}
	return saved
}

// motionField is MotionFieldMvs of a frame with use_ref_frame_mvs, as
// the motion field estimation process of Section 7.9 leaves it.
//
// Each time the projection process of Section 7.9.2 projects a saved
// motion vector mv, which covers refOffset frames, to a position, it
// writes MotionFieldMvs there for every reference frame dst, as
// get_mv_projection( mv, refToDst, refOffset ), where refToDst is the
// distance from the frame to dst. MotionFieldMvs[ dst ] at a position
// is therefore that projection of the mv and refOffset last written
// there, which proj holds, so that MotionFieldMvs is kept once rather
// than once for each reference frame.
type motionField struct {
	// proj holds the mv and refOffset of each position, w8 to a row, with
	// a refOffset of 0 where none was projected and MotionFieldMvs holds
	// the invalid motion vector -1 << 15.
	proj []projection
	w8   int
	// refToDst is get_relative_dist( OrderHint, OrderHints[ dst ] ) for
	// each reference frame dst.
	refToDst [totalRefsPerFrame]int
}

// A projection is a saved motion vector that the projection process
// projected to a position, and refOffset, the number of frames it
// covers, from 1 to MAX_FRAME_DISTANCE, or 0 for none.
type projection struct {
	mv     [2]int16
	offset int8
}

// mv returns MotionFieldMvs[ dst ][ y8 ][ x8 ], or false where it is the
// invalid motion vector.
func (m *motionField) mv(dst int8, y8, x8 int) (motionVector, bool) {
	p := m.proj[y8*m.w8+x8]
	if p.offset == 0 {
		return motionVector{}, false
	}
	return mvProjection(p.mv, m.refToDst[dst], int(p.offset)), true
}

// estimateMotionField is the motion field estimation process of Section
// 7.9.1 for the frame hdr of seq, whose reference frames, by RefFrame -
// LAST_FRAME, are refs, and returns MotionFieldMvs. It projects the
// motion vectors of LAST_FRAME, unless its ALTREF_FRAME is the frame's
// GOLDEN_FRAME, and those of BWDREF_FRAME, ALTREF2_FRAME and ALTREF_FRAME
// where they come after the frame, and then of LAST2_FRAME, the last two
// only while fewer than MFMV_STACK_SIZE - 1 have been projected.
func estimateMotionField(seq *SequenceHeader, hdr *FrameHeader, refs *[refsPerFrame]*refFrame) *motionField {
	w8, h8 := hdr.MiCols>>1, hdr.MiRows>>1
	m := &motionField{proj: make([]projection, w8*h8), w8: w8}
	for dst := lastFrame; dst <= altrefFrame; dst++ {
		m.refToDst[dst] = relativeDist(seq, hdr.OrderHint, hdr.OrderHints[dst])
	}
	if refs[0].savedOrderHints[altrefFrame] != hdr.OrderHints[goldenFrame] {
		m.project(seq, hdr, refs, lastFrame, -1)
	}
	refStamp := mfmvStackSize - 2
	for _, src := range [...]int{bwdrefFrame, altref2Frame, altrefFrame} {
		if relativeDist(seq, hdr.OrderHints[src], hdr.OrderHint) > 0 && (src != altrefFrame || refStamp >= 0) &&
			m.project(seq, hdr, refs, src, 1) {
			refStamp--
		}
	}
	if refStamp >= 0 {
		m.project(seq, hdr, refs, last2Frame, -1)
	}
	return m
}

// project is the projection process of Section 7.9.2, with the get
// block position process of Section 7.9.4: it projects the motion
// vectors saved with the reference frame src of the frame hdr into m,
// and reports whether it could, which it cannot from a frame of another
// number of mode info units or from an intra frame.
func (m *motionField) project(seq *SequenceHeader, hdr *FrameHeader, refs *[refsPerFrame]*refFrame, src, dstSign int) bool {
	ref := refs[src-lastFrame]
	rh := ref.hdr
	if rh.MiRows != hdr.MiRows || rh.MiCols != hdr.MiCols || rh.FrameType == IntraOnlyFrame || rh.FrameType == KeyFrame {
		return false
	}
	w8, h8 := hdr.MiCols>>1, hdr.MiRows>>1
	refToCur := relativeDist(seq, hdr.OrderHints[src], hdr.OrderHint)
	if max(refToCur, -refToCur) > maxFrameDistance {
		// posValid is 0 for every position.
		return true
	}
	for y8 := range h8 {
		for x8 := range w8 {
			s := ref.mvs[y8*w8+x8]
			if s.ref <= intraFrame {
				continue
			}
			refOffset := relativeDist(seq, hdr.OrderHints[src], ref.savedOrderHints[s.ref])
			if refOffset <= 0 || refOffset > maxFrameDistance {
				continue
			}
			projMV := mvProjection(s.mv, refToCur*dstSign, refOffset)
			posY8, okY := projectPos(y8, projMV[0], dstSign, h8, maxOffsetHeight)
			posX8, okX := projectPos(x8, projMV[1], dstSign, w8, maxOffsetWidth)
			if okY && okX {
				m.proj[posY8*w8+posX8] = projection{mv: s.mv, offset: int8(refOffset)}
			}
		}
	}
	return true
}

// projectPos is project() of the get block position process of Section
// 7.9.4: the position v8 moved by delta, in units of 1/8 of a luma
// sample, in the direction dstSign, on a grid of max8 positions, and
// whether it is on the grid and within maxOff8 of the group of 8
// positions that v8 is in.
func projectPos(v8 int, delta int32, dstSign, max8, maxOff8 int) (int, bool) {
	base8 := v8 >> 3 << 3
	var offset8 int
	if delta >= 0 {
		offset8 = int(delta >> (3 + 1 + miSizeLog2))
	} else {
		offset8 = -int(-delta >> (3 + 1 + miSizeLog2))
	}
	v8 += dstSign * offset8
	return v8, v8 >= 0 && v8 < max8 && v8 >= base8-maxOff8 && v8 < base8+8+maxOff8
}

// mvProjection is the get mv projection process of Section 7.9.3: the
// motion vector mv, which covers denominator frames, scaled to cover
// numerator frames, each clipped to MAX_FRAME_DISTANCE.
func mvProjection(mv [2]int16, numerator, denominator int) motionVector {
	den := min(maxFrameDistance, denominator)
	num := int64(min(max(numerator, -maxFrameDistance), maxFrameDistance))
	var p motionVector
	for i, v := range mv {
		scaled := round2Signed(int64(v)*num*divMult[den], 14)
		p[i] = int32(min(max(scaled, -(1<<14)+1), 1<<14-1))
	}
	return p
}
