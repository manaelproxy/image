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
	"image"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// randomSegment gives the current block, whose skip flag is chosen, a
// segment_id and the deltas of the quantizer index and the loop filter
// chosen at random among those the syntax can code, where the frame
// codes them. The deltas are mostly small, and sometimes as large as
// the remaining bits code.
func randomSegment(r *rand.Rand, t *tileCoder) {
	b := &t.b
	h := t.f.hdr
	if s := &h.Segmentation; s.Enabled {
		id := r.IntN(s.LastActiveSegID + 1)
		if !s.SegIDPreSkip && b.skip {
			id, _ = t.segmentPred()
		}
		t.setSegment(id)
		if s.SegIDPreSkip && h.segFeatureActive(id, segLvlSkip) {
			b.skip = true
		}
	}
	if !t.deltasCoded() {
		return
	}
	delta := func() int {
		switch r.IntN(4) {
		case 0:
			return 0
		case 1:
			return r.IntN(2*maxDelta+1) - maxDelta
		}
		return r.IntN(2*deltaQSmall+3) - deltaQSmall - 1
	}
	b.deltaQ = delta()
	if h.DeltaLFPresent {
		n := 1
		if h.DeltaLFMulti {
			n = frameLFCount - 2*b2i(t.f.numPlanes == 1)
		}
		for i := range n {
			b.deltaLF[i] = delta()
		}
	}
}

// segmentHeader returns a function that sets in a frame header the
// segmentation and the delta q and delta lf parameters: segmentation
// with the features of features, each a segment, a feature and its
// value, if it is not nil, and delta q with deltaQRes, if deltaQ is
// set, and delta lf with deltaLFRes and multi, if deltaLF is set, which
// needs deltaQ.
func segmentHeader(features [][3]int, deltaQ bool, deltaQRes int, deltaLF bool, deltaLFRes int, multi bool) func(*FrameHeader) {
	return func(h *FrameHeader) {
		if features != nil {
			s := &h.Segmentation
			s.Enabled, s.UpdateMap, s.UpdateData = true, true, true
			for _, f := range features {
				s.FeatureEnabled[f[0]][f[1]] = true
				s.FeatureData[f[0]][f[1]] = int16(f[2])
			}
		}
		if deltaQ {
			h.DeltaQPresent, h.DeltaQRes = true, uint8(deltaQRes)
		}
		if deltaLF {
			h.DeltaLFPresent, h.DeltaLFRes, h.DeltaLFMulti = true, uint8(deltaLFRes), multi
		}
	}
}

// Segmentations for the tests: the quantizer index of every segment
// changed, and the loop filter levels of some; segment 2 lossless; only
// segments 0 to 2 active, so that segment_id codes fewer values; and
// segments that skip, or set the reference frame, so that segment_id
// comes before skip.
var (
	segmentsAll = [][3]int{
		{0, segLvlAltQ, -40}, {1, segLvlAltQ, 30}, {2, segLvlAltQ, -90}, {3, segLvlAltQ, 100},
		{4, segLvlAltQ, -128}, {5, segLvlAltQ, 127}, {6, segLvlAltQ, 5}, {7, segLvlAltQ, -5},
		{1, segLvlAltLFYV, 20}, {3, segLvlAltLFYV + 3, -10},
	}
	segmentsLossless = [][3]int{{1, segLvlAltQ, 50}, {2, segLvlAltQ, -255}}
	segmentsFew      = [][3]int{{2, segLvlAltQ, -60}}
	segmentsPreSkip  = [][3]int{{1, segLvlAltQ, -60}, {3, segLvlSkip, 0}, {4, segLvlRefFrame, 0}}
)

// TestSegmentationUse checks that randomChooser codes segments other
// than 0, and deltas of the quantizer index and the loop filter that are
// not 0, in the frames that allow them, and none in a frame that does
// not, and that DecodeTiles records the segment_id and DeltaLF of each
// block that the encoder coded.
func TestSegmentationUse(t *testing.T) {
	src := toYCbCr420(imagetest.Corpus()[1].Image).SubImage(image.Rect(0, 0, 256, 192))
	for _, tc := range []struct {
		name    string
		header  func(*FrameHeader)
		segment bool
		deltaQ  bool
		deltaLF bool
	}{
		{"none", nil, false, false, false},
		{"segmentation", segmentHeader(segmentsAll, false, 0, false, 0, false), true, false, false},
		{"delta-q", segmentHeader(nil, true, 1, false, 0, false), false, true, false},
		{"delta-lf", segmentHeader(nil, true, 0, true, 2, true), false, true, true},
		{"all", segmentHeader(segmentsPreSkip, true, 2, true, 0, false), true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var choices []int
			p := encodeParams{baseQIdx: testBaseQIdx, header: tc.header}
			p.choose = func(*source) blockChooser {
				return &recordSegments{randomChooser{r: rand.New(rand.NewPCG(1, 1))}, &choices}
			}
			e := checkRoundTrip(t, src, p)
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			fr := tu.Frames[0]
			var u intraToolUse
			f, err := decodeTilesWith(tu.Sequence, fr.Header, fr.Tiles, decodeParams{uses: &u})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d blocks of a segment other than 0, %d with a delta q, %d with a delta lf", u.segment, u.deltaQ, u.deltaLF)
			if (u.segment > 0) != tc.segment || (u.deltaQ > 0) != tc.deltaQ || (u.deltaLF > 0) != tc.deltaLF {
				t.Errorf("%d blocks of a segment other than 0, %d with a delta q, %d with a delta lf", u.segment, u.deltaQ, u.deltaLF)
			}
			// The segment_id of each block as SegmentIds records it at
			// its top left, against those the encoder chose, in order.
			if tc.segment {
				var got []int
				for i := 0; i < len(choices); i += 3 {
					got = append(got, int(f.segmentIDs[choices[i]*f.miCols+choices[i+1]]))
				}
				want := make([]int, 0, len(choices)/3)
				for i := 2; i < len(choices); i += 3 {
					want = append(want, choices[i])
				}
				if !slices.Equal(got, want) {
					t.Error("SegmentIds differ from the segment_id the encoder chose")
				}
			}
		})
	}
}

// recordSegments is randomChooser, which records in choices the mode
// info position and the segment_id of every block it codes.
type recordSegments struct {
	randomChooser
	choices *[]int
}

func (c *recordSegments) modes(t *tileCoder) {
	c.randomChooser.modes(t)
	*c.choices = append(*c.choices, t.b.miRow, t.b.miCol, t.b.segmentID)
}

// TestNegDeinterleave checks that neg_deinterleave() maps the values
// that segment_id codes, 0 to max - 1, onto the segments 0 to max - 1
// one to one for every prediction, with the prediction itself first.
func TestNegDeinterleave(t *testing.T) {
	for n := 1; n <= maxSegments; n++ {
		for ref := range n {
			seen := make([]bool, n)
			for diff := range n {
				v := negDeinterleave(diff, ref, n)
				if v < 0 || v >= n || seen[v] {
					t.Fatalf("neg_deinterleave(%d, %d, %d) = %d, outside 0 to %d or repeated", diff, ref, n, v, n-1)
				}
				seen[v] = true
			}
			if v := negDeinterleave(0, ref, n); v != ref {
				t.Errorf("neg_deinterleave(0, %d, %d) = %d, want the prediction", ref, n, v)
			}
		}
	}
	// Values worked out by hand from Section 5.11.9: around the
	// prediction 2 of 8 segments, then upwards; and from the prediction
	// 6, around it, then downwards.
	for _, tc := range []struct{ diff, ref, max, want int }{
		{1, 2, 8, 3}, {2, 2, 8, 1}, {3, 2, 8, 4}, {4, 2, 8, 0}, {5, 2, 8, 5}, {7, 2, 8, 7},
		{1, 6, 8, 7}, {2, 6, 8, 5}, {3, 6, 8, 4}, {7, 6, 8, 0},
		{1, 7, 8, 6}, {7, 7, 8, 0},
	} {
		if v := negDeinterleave(tc.diff, tc.ref, tc.max); v != tc.want {
			t.Errorf("neg_deinterleave(%d, %d, %d) = %d, want %d", tc.diff, tc.ref, tc.max, v, tc.want)
		}
	}
}

// TestSegmentIDPastLastActive checks that a segment_id that
// neg_deinterleave() puts past LastActiveSegId is a FormatError rather
// than an index past LosslessArray.
func TestSegmentIDPastLastActive(t *testing.T) {
	f := testFrameState(1, segmentHeader(segmentsFew, false, 0, false, 0, false))
	// The first block has no neighbours, so that the context is 0 and
	// the prediction 0, from which neg_deinterleave() maps the largest
	// value, 7, onto segment 7, past LastActiveSegId 2.
	w := newTileCoder(f, 0, 0)
	w.enc = &symbolEncoder{}
	w.enc.init(false)
	w.symbol(w.cdf.segmentID[0][:], maxSegments-1)
	r := newTileCoder(f, 0, 0)
	r.dec = &symbolDecoder{}
	r.dec.init(w.enc.finish(), false)
	r.b = block{miSize: block8x8}
	r.intraSegmentID(false)
	if _, ok := r.err.(FormatError); !ok {
		t.Fatalf("segment_id read without a FormatError: error %v", r.err)
	}
}

// testFrameState returns the state of a frame of 8 × 8 samples with
// numPlanes planes, at testBaseQIdx, whose header header changes, before
// its tiles are coded.
func testFrameState(numPlanes int, header func(*FrameHeader)) *frameState {
	seq := encoderSequence(&source{width: 8, height: 8, numPlanes: numPlanes})
	h := encoderFrameHeader(seq, testBaseQIdx, 0, 0, superresNum)
	header(h)
	h.Segmentation.derive()
	h.deriveLossless()
	return newFrameState(seq, h)
}

// TestDeltaValue checks that deltaValue writes every delta it can code,
// the small ones with delta_q_abs alone and the others with the
// remaining bits, and reads it back.
func TestDeltaValue(t *testing.T) {
	var deltas []int
	for d := -maxDelta; d <= maxDelta; d++ {
		deltas = append(deltas, d)
	}
	f := testFrameState(1, segmentHeader(nil, true, 0, false, 0, false))
	w := newTileCoder(f, 0, 0)
	w.enc = &symbolEncoder{}
	w.enc.init(false)
	for _, d := range deltas {
		w.deltaValue(w.cdf.deltaQ[:], d)
	}
	data := w.enc.finish()
	r := newTileCoder(f, 0, 0)
	r.dec = &symbolDecoder{}
	r.dec.init(data, false)
	for _, d := range deltas {
		if got := r.deltaValue(r.cdf.deltaQ[:], 0); got != d {
			t.Fatalf("read %d, wrote %d", got, d)
		}
	}
}

// TestFilterLevel checks the loop filter levels that filterLevel
// derives against values worked out by hand from Sections 7.14.4 and
// 7.14.5: the frame's level for the plane and pass, plus the delta lf of
// the block, the one of delta_lf_multi for the plane and pass, plus the
// level of the segment, each clipped to 0 to MAX_LOOP_FILTER, plus the
// intra frame's reference delta, shifted by the level over 32.
func TestFilterLevel(t *testing.T) {
	f := testFrameState(3, func(h *FrameHeader) {
		h.LoopFilter.Level = [4]uint8{10, 20, 40, 63}
		segmentHeader([][3]int{{1, segLvlAltLFYV, 5}, {1, segLvlAltLFYV + 1, -30}, {1, segLvlAltLFYV + 3, 7}}, true, 0, true, 0, true)(h)
	})
	h := f.hdr
	f.segmentIDs[1] = 1
	f.deltaLFs[0] = [frameLFCount]int8{3, -25, 30, 0}
	f.deltaLFs[1] = [frameLFCount]int8{0, 0, 0, 2}
	// loop_filter_ref_deltas[ INTRA_FRAME ] is 1, shifted left by 1
	// from a level of 32.
	for _, tc := range []struct{ col, plane, pass, want int }{
		{0, 0, 0, 10 + 3 + 1},
		{0, 0, 1, 0 + 1}, // 20 - 25 clipped to 0.
		{0, 1, 0, 63},    // 40 + 30 clipped to 63, and 63 + 2 too.
		{0, 2, 1, 63},    // 63 + 0, and 63 + 2 clipped.
		{1, 0, 0, 10 + 5 + 1},
		{1, 0, 1, 0 + 1},  // 20 - 30 clipped to 0.
		{1, 1, 0, 40 + 2}, // Segment 1 has no level for U.
		{1, 2, 0, 63},     // 63 + 2 clipped, + 7 clipped, + 2 clipped.
	} {
		if got := f.filterLevel(0, tc.col, tc.plane, tc.pass); got != tc.want {
			t.Errorf("col %d plane %d pass %d: level %d, want %d", tc.col, tc.plane, tc.pass, got, tc.want)
		}
	}
	// Without delta_lf_multi every plane and pass takes DeltaLF[ 0 ].
	h.DeltaLFMulti = false
	if got := f.filterLevel(0, 0, 2, 1); got != 63 {
		t.Errorf("without delta_lf_multi: level %d, want 63", got)
	}
	if got := f.filterLevel(0, 0, 0, 1); got != 20+3+1 {
		t.Errorf("without delta_lf_multi: level %d, want %d", got, 20+3+1)
	}
}

// TestFilterLevelInter checks the loop filter levels that filterLevel
// derives for the blocks of an inter frame with loop_filter_delta_enabled
// against values worked out by hand from Section 7.14.5: the reference
// delta of the block's reference frame, and the mode delta of modeType 1
// for an inter mode other than GLOBALMV, 0 for GLOBALMV, both shifted by
// the level over 32, and for an intra block that of INTRA_FRAME alone.
func TestFilterLevelInter(t *testing.T) {
	f := testFrameState(3, func(h *FrameHeader) {
		h.LoopFilter.Level = [4]uint8{10, 40, 63, 1}
		h.LoopFilter.RefDeltas[last2Frame], h.LoopFilter.ModeDeltas = -3, [2]int8{4, -6}
	})
	f.refs = make([]miRef, len(f.miSizes))
	f.refs[0].refFrame = [2]int8{last2Frame, noneFrame}
	f.refs[1].refFrame = [2]int8{last2Frame, noneFrame}
	f.yModes[0], f.yModes[1] = newMV, globalMV
	f.refs[2].refFrame, f.yModes[2] = [2]int8{intraFrame, noneFrame}, smoothPred
	for _, tc := range []struct{ col, pass, want int }{
		{0, 0, 10 - 3 - 6},
		{1, 0, 10 - 3 + 4},
		{2, 0, 10 + 1},
		// From a level of 40, the deltas are shifted left by 1.
		{0, 1, 40 - 6 - 12},
		{1, 1, 40 - 6 + 8},
		{2, 1, 40 + 2},
	} {
		if got := f.filterLevel(0, tc.col, 0, tc.pass); got != tc.want {
			t.Errorf("col %d pass %d: level %d, want %d", tc.col, tc.pass, got, tc.want)
		}
	}
	// The levels are clipped: 1 - 3 - 6 to 0.
	if got := f.filterLevel(0, 0, 2, 0); got != 0 {
		t.Errorf("plane 2: level %d, want 0", got)
	}
}
