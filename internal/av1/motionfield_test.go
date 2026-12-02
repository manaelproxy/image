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

import (
	"math/rand/v2"
	"testing"
)

// randomSavedMVs returns SavedRefFrames and SavedMvs of a frame of
// miRows × miCols mode info units at random, as the motion field motion
// vector storage process could leave them, with NONE, INTRA_FRAME and
// each reference frame, and motion vectors small enough to move a
// position of the 8 × 8 grid by a few positions and up to REFMVS_LIMIT.
func randomSavedMVs(r *rand.Rand, miRows, miCols int) ([][]int8, [][][2]int32) {
	refFrames := make([][]int8, miRows)
	mvs := make([][][2]int32, miRows)
	for row := range miRows {
		refFrames[row] = make([]int8, miCols)
		mvs[row] = make([][2]int32, miCols)
		for col := range miCols {
			refFrames[row][col] = int8(r.IntN(altrefFrame+2) - 1)
			for i := range 2 {
				lim := int32(refMVsLimit)
				if r.IntN(4) > 0 {
					lim = 300
				}
				mvs[row][col][i] = r.Int32N(2*lim+1) - lim
			}
		}
	}
	return refFrames, mvs
}

// TestEstimateMotionField checks estimateMotionField, which keeps the
// motion vector and refOffset projected to each position rather than
// MotionFieldMvs for each reference frame, against
// refMotionFieldEstimation, a transcription of Section 7.9, for frames
// of random sizes, order hints and reference frames: reference frames
// before and after the frame, at more than MAX_FRAME_DISTANCE from it,
// intra frames and frames of another size, among them several reference
// frames in one slot.
func TestEstimateMotionField(t *testing.T) {
	var writes [totalRefsPerFrame]int
	valid := 0
	for seed := range uint64(400) {
		r := rand.New(rand.NewPCG(seed, 0))
		seq := &SequenceHeader{EnableOrderHint: true, OrderHintBits: 3 + r.IntN(6)}
		hints := uint32(1) << seq.OrderHintBits
		hint := func() uint32 {
			if r.IntN(4) == 0 {
				return r.Uint32N(hints)
			}
			// Mostly near the frame, at either side.
			return (hints + 64 + uint32(r.IntN(13)) - 6) % hints
		}
		hdr := &FrameHeader{FrameType: InterFrame, MiRows: 1 + r.IntN(40), MiCols: 1 + r.IntN(40), OrderHint: 64 % hints}
		for ref := lastFrame; ref <= altrefFrame; ref++ {
			hdr.OrderHints[ref] = hint()
		}
		// The frames in up to four slots.
		frames := make([]*refMFFrame, 1+r.IntN(4))
		slots := make([]*refFrame, len(frames))
		for i := range frames {
			miRows, miCols := hdr.MiRows, hdr.MiCols
			if r.IntN(8) == 0 {
				miRows += 2
			}
			typ := InterFrame
			switch r.IntN(10) {
			case 0:
				typ = KeyFrame
			case 1:
				typ = IntraOnlyFrame
			case 2:
				typ = SwitchFrame
			}
			f := &refMFFrame{miRows: miRows, miCols: miCols, frameType: typ}
			for ref := lastFrame; ref <= altrefFrame; ref++ {
				f.savedOrderHints[ref] = hint()
			}
			f.savedRefFrames, f.savedMvs = randomSavedMVs(r, miRows, miCols)
			frames[i] = f
			w8, h8 := miCols>>1, miRows>>1
			s := &refFrame{hdr: &FrameHeader{FrameType: typ, MiRows: miRows, MiCols: miCols}, savedOrderHints: f.savedOrderHints}
			s.mvs = make([]savedMV, w8*h8)
			for y8 := range h8 {
				for x8 := range w8 {
					mv := f.savedMvs[2*y8+1][2*x8+1]
					s.mvs[y8*w8+x8] = savedMV{mv: [2]int16{int16(mv[0]), int16(mv[1])}, ref: f.savedRefFrames[2*y8+1][2*x8+1]}
				}
			}
			slots[i] = s
		}
		var refs [refsPerFrame]*refMFFrame
		var got [refsPerFrame]*refFrame
		for i := range refs {
			j := r.IntN(len(frames))
			refs[i], got[i] = frames[j], slots[j]
		}
		// One frame in four has the ALTREF_FRAME of LAST_FRAME as its
		// GOLDEN_FRAME, which leaves out the projection from LAST_FRAME.
		if r.IntN(4) == 0 {
			hdr.OrderHints[goldenFrame] = refs[0].savedOrderHints[altrefFrame]
		}
		want, w := refMotionFieldEstimation(seq, hdr, refs)
		for i, n := range w {
			writes[i] += n
		}
		m := estimateMotionField(seq, hdr, &got)
		for dst := lastFrame; dst <= altrefFrame; dst++ {
			for y8 := range hdr.MiRows >> 1 {
				for x8 := range hdr.MiCols >> 1 {
					mv, ok := m.mv(int8(dst), y8, x8)
					if !ok {
						mv = motionVector{-1 << 15, -1 << 15}
					} else {
						valid++
					}
					if w := want[dst][y8][x8]; mv != motionVector(w) {
						t.Fatalf("seed %d: MotionFieldMvs[ %d ][ %d ][ %d ] is %v, want %v", seed, dst, y8, x8, mv, w)
					}
				}
			}
		}
	}
	if valid == 0 {
		t.Error("no motion vector projected")
	}
	for _, src := range []int{lastFrame, last2Frame, bwdrefFrame, altref2Frame, altrefFrame} {
		if writes[src] == 0 {
			t.Errorf("no motion vector projected from reference frame %d", src)
		}
	}
}

// TestSavedMotionField checks savedMotionField against
// refMotionFieldStorage, a transcription of Section 7.19, for frames of
// random sizes whose blocks predict from one or two reference frames
// before and after them, by motion vectors up to and past REFMVS_LIMIT,
// or are intra.
func TestSavedMotionField(t *testing.T) {
	saved := 0
	for seed := range uint64(100) {
		r := rand.New(rand.NewPCG(seed, 1))
		seq := &SequenceHeader{EnableOrderHint: true, OrderHintBits: 4}
		hdr := &FrameHeader{FrameType: InterFrame, MiRows: 1 + r.IntN(30), MiCols: 1 + r.IntN(30), OrderHint: 9}
		var refOrderHint [numRefFrames]uint32
		for i := range refOrderHint {
			refOrderHint[i] = r.Uint32N(16)
		}
		for i := range hdr.RefFrameIdx {
			hdr.RefFrameIdx[i] = uint8(r.IntN(numRefFrames))
			hdr.OrderHints[lastFrame+i] = refOrderHint[hdr.RefFrameIdx[i]]
		}
		n := hdr.MiRows * hdr.MiCols
		f := &frameState{seq: seq, hdr: hdr, miRows: hdr.MiRows, miCols: hdr.MiCols, refs: make([]miRef, n)}
		refFrames := make([][][2]int8, hdr.MiRows)
		mvs := make([][][2][2]int32, hdr.MiRows)
		for row := range hdr.MiRows {
			refFrames[row] = make([][2]int8, hdr.MiCols)
			mvs[row] = make([][2][2]int32, hdr.MiCols)
			for col := range hdr.MiCols {
				m := &f.refs[row*hdr.MiCols+col]
				m.refFrame = [2]int8{intraFrame, noneFrame}
				if r.IntN(4) > 0 {
					m.refFrame[0] = int8(lastFrame + r.IntN(refsPerFrame))
					switch r.IntN(3) {
					case 0:
						m.refFrame[1] = intraFrame
					case 1:
						m.refFrame[1] = int8(lastFrame + (int(m.refFrame[0]-lastFrame)+1+r.IntN(refsPerFrame-1))%refsPerFrame)
					}
				}
				for list := range m.mv {
					for i := range m.mv[list] {
						m.mv[list][i] = int16(r.IntN(2*refMVsLimit+11) - refMVsLimit - 5)
						mvs[row][col][list][i] = int32(m.mv[list][i])
					}
				}
				refFrames[row][col] = m.refFrame
			}
		}
		wantRefs, wantMvs := refMotionFieldStorage(seq, hdr, refOrderHint, refFrames, mvs)
		got := f.savedMotionField()
		w8 := hdr.MiCols >> 1
		if len(got) != w8*(hdr.MiRows>>1) {
			t.Fatalf("seed %d: %d positions saved, want %d", seed, len(got), w8*(hdr.MiRows>>1))
		}
		for i, s := range got {
			row, col := 2*(i/w8)+1, 2*(i%w8)+1
			if s.ref != wantRefs[row][col] || s.ref > intraFrame && [2]int32{int32(s.mv[0]), int32(s.mv[1])} != wantMvs[row][col] {
				t.Fatalf("seed %d: at %d, %d saved %d %v, want %d %v", seed, row, col, s.ref, s.mv, wantRefs[row][col], wantMvs[row][col])
			}
			saved += b2i(s.ref > intraFrame)
		}
	}
	if saved == 0 {
		t.Error("no motion vector saved")
	}
	hdr := &FrameHeader{FrameType: IntraOnlyFrame, MiRows: 4, MiCols: 4}
	if got := (&frameState{hdr: hdr, miRows: 4, miCols: 4}).savedMotionField(); got != nil {
		t.Errorf("intra-only frame saved %v", got)
	}
}

// TestMVProjection checks mvProjection at the limits of its arguments:
// a numerator clipped to MAX_FRAME_DISTANCE, a denominator beyond it,
// and a result clipped to (1 << 14) - 1.
func TestMVProjection(t *testing.T) {
	for _, tc := range []struct {
		mv       [2]int16
		num, den int
		want     motionVector
	}{
		{[2]int16{100, -100}, 1, 1, motionVector{100, -100}},
		{[2]int16{100, -100}, -2, 1, motionVector{-200, 200}},
		{[2]int16{3, -3}, 1, 2, motionVector{2, -2}},
		{[2]int16{4095, -4095}, 40, 1, motionVector{1<<14 - 1, -(1<<14 - 1)}},
		{[2]int16{10, -10}, 40, 31, motionVector{10, -10}},
		{[2]int16{31, 0}, 1, 40, motionVector{1, 0}},
	} {
		if got := mvProjection(tc.mv, tc.num, tc.den); got != tc.want {
			t.Errorf("mvProjection(%v, %d, %d) = %v, want %v", tc.mv, tc.num, tc.den, got, tc.want)
		}
	}
}
