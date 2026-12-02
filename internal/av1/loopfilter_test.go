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
	"slices"
	"testing"
)

// filterLine returns the samples of a line across an edge: those of p,
// from p[0] farthest from the edge to the one next to it, then those of
// q, with the offset of q0.
func filterLine(p, q []uint16) ([]uint16, int) {
	return append(slices.Clone(p), q...), len(p)
}

// TestNarrowFilter checks the narrow filter process of Section 7.14.6.3
// against values worked out by hand: without high edge variance, which
// changes p1 to q1, with it, which changes p0 and q0 only, and with the
// intermediate values clamped.
func TestNarrowFilter(t *testing.T) {
	for _, tc := range []struct {
		name     string
		p, q     []uint16
		hev      bool
		bitDepth int
		want     []uint16
	}{
		// filter 3 × 10 = 30, filter1 = 34 >> 3 = 4, filter2 = 33 >> 3
		// = 4, and Round2( 4, 1 ) = 2 for p1 and q1.
		{name: "no hev", p: []uint16{100, 100}, q: []uint16{110, 110}, bitDepth: 8, want: []uint16{102, 104, 106, 108}},
		// filter -35 + 30 = -5, filter1 = -1 >> 3 = -1, filter2 = -2 >>
		// 3 = -1.
		{name: "hev", p: []uint16{90, 100}, q: []uint16{110, 125}, hev: true, bitDepth: 8, want: []uint16{90, 99, 111, 125}},
		// filter 3 × 255 clamped to 127, filter1 = filter2 = 127 >> 3 =
		// 15, and Round2( 15, 1 ) = 8.
		{name: "clamped", p: []uint16{0, 0}, q: []uint16{255, 255}, bitDepth: 8, want: []uint16{8, 15, 240, 247}},
		// The 8-bit case "no hev" at 10 bits, every sample times 4:
		// filter 120, filter1 = 124 >> 3 = 15, filter2 = 123 >> 3 = 15,
		// and Round2( 15, 1 ) = 8.
		{name: "10-bit", p: []uint16{400, 400}, q: []uint16{440, 440}, bitDepth: 10, want: []uint16{408, 415, 425, 432}},
	} {
		s, pos := filterLine(tc.p, tc.q)
		narrowFilter(s, pos, 1, tc.hev, tc.bitDepth)
		if !slices.Equal(s, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, s, tc.want)
		}
	}
}

// TestWideFilter checks the wide filter process of Section 7.14.6.4
// against values worked out by hand from its taps, for a step of 10 in
// luma and chroma with log2Size 3, and for a step of 16 with log2Size 4.
func TestWideFilter(t *testing.T) {
	rep := func(v uint16, n int) []uint16 { return slices.Repeat([]uint16{v}, n) }
	for _, tc := range []struct {
		name     string
		p, q     []uint16
		chroma   bool
		log2Size int
		want     []uint16
	}{
		// n = 3 with taps 1, 1, 1, 2, 1, 1, 1: p2 is Round2( 3 × 10 + 2
		// × 10 + 10 + 10 + 20, 3 ) = 11.
		{name: "luma 8", p: rep(10, 4), q: rep(20, 4), log2Size: 3, want: []uint16{10, 11, 13, 14, 16, 18, 19, 20}},
		// n = 2 with taps 1, 2, 2, 2, 1: p1 is Round2( 10 + 2 × 10 + 2 ×
		// 10 + 2 × 10 + 20, 3 ) = 11.
		{name: "chroma 6", p: rep(10, 3), q: rep(20, 3), chroma: true, log2Size: 3, want: []uint16{10, 11, 14, 16, 19, 20}},
		// n = 6 with taps of 2 for j from -1 to 1: p5 takes q0 once, so
		// Round2( 16, 4 ) = 1, and p0 takes q0 to q5 with q0 twice, so
		// Round2( 7 × 16, 4 ) = 7.
		{name: "luma 16", p: rep(0, 7), q: rep(16, 7), log2Size: 4, want: []uint16{0, 1, 2, 3, 4, 5, 7, 9, 11, 12, 13, 14, 15, 16}},
	} {
		s, pos := filterLine(tc.p, tc.q)
		wideFilter(s, pos, 1, tc.chroma, tc.log2Size)
		if !slices.Equal(s, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, s, tc.want)
		}
	}
}

// TestEdgeStrength checks limit, blimit and thresh of Section 7.14.4,
// shifted to the bit depth, against values worked out by hand for each
// shift that loop_filter_sharpness selects.
func TestEdgeStrength(t *testing.T) {
	for _, tc := range []struct {
		lvl, sharpness, bitDepth int
		want                     strength
	}{
		{40, 0, 8, strength{limit: 40, blimit: 2*42 + 40, thresh: 2}},
		{40, 3, 8, strength{limit: 6, blimit: 2*42 + 6, thresh: 2}}, // 40 >> 1 clipped to 9 - 3.
		{40, 7, 8, strength{limit: 2, blimit: 2*42 + 2, thresh: 2}}, // 40 >> 2 clipped to 9 - 7.
		{1, 7, 8, strength{limit: 1, blimit: 2*3 + 1, thresh: 0}},   // 1 >> 2 clipped to 1.
		{1, 0, 8, strength{limit: 1, blimit: 2*3 + 1, thresh: 0}},
		{40, 0, 10, strength{limit: 40 << 2, blimit: (2*42 + 40) << 2, thresh: 2 << 2}},
	} {
		if got := edgeStrength(tc.lvl, tc.sharpness, tc.bitDepth); got != tc.want {
			t.Errorf("level %d, sharpness %d, %d bits: %+v, want %+v", tc.lvl, tc.sharpness, tc.bitDepth, got, tc.want)
		}
	}
}

// TestFilterSample checks that the sample filtering process of Section
// 7.14.6.1 chooses the filter that its masks select: none across a step
// larger than blimit allows or with a sample beyond limit of its
// neighbour, the narrow filter for a filter size of 4 or where the
// samples are not flat, the wide filter of 8 taps where the samples
// beyond p3 and q3 are not flat, and that of 16 where they are.
func TestFilterSample(t *testing.T) {
	st := edgeStrength(20, 0, 8)
	rep := func(v uint16, n int) []uint16 { return slices.Repeat([]uint16{v}, n) }
	with := func(s []uint16, i int, v uint16) []uint16 {
		s = slices.Clone(s)
		s[i] = v
		return s
	}
	flatP, flatQ := rep(100, 7), rep(104, 7)
	for _, tc := range []struct {
		name       string
		p, q       []uint16
		chroma     bool
		filterSize int
		// filter is the filter that must be applied, nil for none.
		filter func(s []uint16, pos int)
	}{
		{name: "step", p: rep(100, 7), q: rep(160, 7), filterSize: 16},
		{name: "limit", p: with(flatP, 3, 70), q: flatQ, filterSize: 8},
		{name: "size 4", p: flatP, q: flatQ, filterSize: 4, filter: func(s []uint16, pos int) { narrowFilter(s, pos, 1, false, 8) }},
		{name: "not flat", p: with(flatP, 4, 102), q: flatQ, filterSize: 8, filter: func(s []uint16, pos int) { narrowFilter(s, pos, 1, false, 8) }},
		{name: "size 8", p: flatP, q: flatQ, filterSize: 8, filter: func(s []uint16, pos int) { wideFilter(s, pos, 1, false, 3) }},
		{name: "chroma", p: flatP, q: flatQ, chroma: true, filterSize: 8, filter: func(s []uint16, pos int) { wideFilter(s, pos, 1, true, 3) }},
		{name: "not flat beyond p3", p: with(flatP, 1, 90), q: flatQ, filterSize: 16, filter: func(s []uint16, pos int) { wideFilter(s, pos, 1, false, 3) }},
		{name: "size 16", p: flatP, q: flatQ, filterSize: 16, filter: func(s []uint16, pos int) { wideFilter(s, pos, 1, false, 4) }},
	} {
		s, pos := filterLine(tc.p, tc.q)
		want := slices.Clone(s)
		if tc.filter != nil {
			tc.filter(want, pos)
		}
		filterSample(s, pos, 1, tc.chroma, tc.filterSize, &st, 8)
		if !slices.Equal(s, want) {
			t.Errorf("%s: %v, want %v", tc.name, s, want)
		}
	}
}

// TestLoopFilterEdges checks which edges the loop filter process of
// Section 7.14 filters in a 4:2:0 frame of 28 × 16 samples: the edges of
// the transform blocks, and not those inside them, at the left of the
// frame or at FrameWidth, beyond which the mode info extends; in a
// chroma plane only if its level is not 0; with the level of the block
// before the edge where that of the block after it is 0; and inside a
// skipped inter block only at the edges of its prediction.
func TestLoopFilterEdges(t *testing.T) {
	newFrame := func(header func(*FrameHeader)) *frameState {
		seq := encoderSequence(&source{width: 28, height: 16, numPlanes: 3})
		h := encoderFrameHeader(seq, testBaseQIdx, 0, 0, superresNum)
		h.LoopFilter.Level = [4]uint8{10, 10, 0, 10}
		if header != nil {
			header(h)
		}
		h.Segmentation.derive()
		f := newFrameState(seq, h)
		// Each row steps from 100 to 104 at x = 12 in luma and x = 4 in
		// chroma, and luma to 140 at FrameWidth.
		for p := range f.numPlanes {
			pl := &f.cur[p]
			step := 12
			if p > 0 {
				step = 4
			}
			for i := range pl.pix {
				switch x := i % pl.stride; {
				case p == 0 && x >= 28:
					pl.pix[i] = 140
				case x >= step:
					pl.pix[i] = 104
				default:
					pl.pix[i] = 100
				}
			}
		}
		return f
	}
	// The narrow filter across the step, at the level 10 + 1 of
	// loop_filter_ref_deltas[ INTRA_FRAME ] or at 10, both of which give
	// a thresh of 0, so that p1 and q1 are filtered too.
	filtered := func(x int) []uint16 {
		row := slices.Repeat([]uint16{100}, x-2)
		row = append(row, 101, 101, 102, 103)
		return append(row, slices.Repeat([]uint16{104}, 28-x-2)...)
	}
	unfiltered := func(x, w int) []uint16 {
		return append(slices.Repeat([]uint16{100}, x), slices.Repeat([]uint16{104}, w-x)...)
	}
	check := func(name string, f *frameState, want [3][]uint16) {
		t.Helper()
		f.wrapUp()
		for p := range f.numPlanes {
			pl := &f.cur[p]
			w := len(want[p])
			for y := range 16 >> min(p, 1) {
				if got := pl.pix[y*pl.stride:][:w]; !slices.Equal(got, want[p]) {
					t.Errorf("%s: plane %d, row %d: %v, want %v", name, p, y, got, want[p])
					break
				}
			}
			if p == 0 {
				if got := pl.pix[28:32]; !slices.Equal(got, []uint16{140, 140, 140, 140}) {
					t.Errorf("%s: luma beyond FrameWidth %v, want it unfiltered", name, got)
				}
			}
		}
	}

	// LoopfilterTxSizes is TX_4X4 throughout.
	check("4 × 4", newFrame(nil), [3][]uint16{filtered(12), unfiltered(4, 14), filtered(4)[:14]})

	// With 8 × 8 transform blocks in luma, the step lies inside one.
	f := newFrame(nil)
	for y := 0; y < 16; y += 8 {
		for x := 0; x < 32; x += 8 {
			f.setLoopfilterTxSize(0, x, y, tx8x8)
		}
	}
	check("8 × 8", f, [3][]uint16{unfiltered(12, 28), unfiltered(4, 14), filtered(4)[:14]})

	// Segment 1 takes the luma level for vertical edges to 0, which the
	// edge at x = 12 takes from the block before it.
	f = newFrame(func(h *FrameHeader) {
		h.LoopFilter.DeltaEnabled = false
		segmentHeader([][3]int{{1, segLvlAltLFYV, -maxLoopFilter}}, false, 0, false, 0, false)(h)
	})
	for row := range f.miRows {
		for col := 3; col < f.miCols; col++ {
			f.segmentIDs[row*f.miCols+col] = 1
		}
	}
	check("level 0 after the edge", f, [3][]uint16{filtered(12), unfiltered(4, 14), filtered(4)[:14]})

	// Inside a skipped inter block of 16 × 16 samples, whose prediction
	// covers the step, only the edges of the block are filtered, whatever
	// its transform blocks; inside one that is not skipped, or an intra
	// one, the edges of the transform blocks are filtered too. GLOBALMV
	// and LAST_FRAME leave the level at 10.
	inter := func(skip bool, ref int8) *frameState {
		f := newFrame(nil)
		f.refs = make([]miRef, len(f.miSizes))
		for i := range f.refs {
			f.miSizes[i], f.skips[i], f.yModes[i] = block16x16, skip, globalMV
			f.refs[i] = miRef{written: true, isInter: ref > intraFrame, refFrame: [2]int8{ref, noneFrame}}
		}
		return f
	}
	check("skipped inter block", inter(true, lastFrame), [3][]uint16{unfiltered(12, 28), unfiltered(4, 14), unfiltered(4, 14)})
	check("inter block", inter(false, lastFrame), [3][]uint16{filtered(12), unfiltered(4, 14), filtered(4)[:14]})
	check("skipped intra block", inter(true, intraFrame), [3][]uint16{filtered(12), unfiltered(4, 14), filtered(4)[:14]})
}
