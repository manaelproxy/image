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
	"slices"
	"testing"
)

// headers returns a function that changes a frame header with each of
// fs in turn.
func headers(fs ...func(*FrameHeader)) func(*FrameHeader) {
	return func(h *FrameHeader) {
		for _, f := range fs {
			f(h)
		}
	}
}

// cdefHeader returns a function that sets in a frame header cdef_params()
// with cdef_bits bits, and a damping and strengths chosen at random from
// seed, each secondary strength one of those that cdef_params() codes,
// unless the frame is coded lossless or allows intra block copy, where
// cdef_params() codes none.
func cdefHeader(bits int, seed uint64) func(*FrameHeader) {
	return func(h *FrameHeader) {
		if h.CodedLossless || h.AllowIntraBC {
			return
		}
		r := rand.New(rand.NewPCG(seed, 7))
		c := &h.CDEF
		c.Damping, c.Bits = 3+r.IntN(4), bits
		sec := [4]uint8{0, 1, 2, 4}
		for i := range 1 << bits {
			c.YPriStrength[i], c.YSecStrength[i] = uint8(r.IntN(16)), sec[r.IntN(4)]
			c.UVPriStrength[i], c.UVSecStrength[i] = uint8(r.IntN(16)), sec[r.IntN(4)]
		}
	}
}

// fuzzLoopHeader returns a function that sets in a frame header the loop
// filter that fuzzLoopFilter chooses from lf, with levels for chroma.
func fuzzLoopHeader(lf uint8) func(*FrameHeader) {
	return func(h *FrameHeader) { fuzzLoopFilter(h, 3, lf) }
}

// monochromeHeader clears in a frame header the loop filter levels, the
// CDEF strengths and the FrameRestorationType for chroma, which a
// monochrome frame does not code.
func monochromeHeader(h *FrameHeader) {
	h.LoopFilter.Level[2], h.LoopFilter.Level[3] = 0, 0
	h.CDEF.UVPriStrength, h.CDEF.UVSecStrength = [8]uint8{}, [8]uint8{}
	l := &h.LoopRestoration
	l.Type[1], l.Type[2] = RestoreNone, RestoreNone
	l.setSizes(l.Size[0], 0)
}

// cdefTestFrame returns the state of a monochrome frame of w × h
// samples at bitDepth with enable_cdef, every sample 128 << (bitDepth -
// 8), and every cdef_idx 0.
func cdefTestFrame(w, h, bitDepth int) *frameState {
	seq := encoderSequence(&source{width: w, height: h, numPlanes: 1})
	seq.EnableCDEF, seq.ColorConfig.BitDepth = true, bitDepth
	f := newFrameState(seq, encoderFrameHeader(seq, testBaseQIdx, 0, 0, superresNum))
	for i := range f.cur[0].pix {
		f.cur[0].pix[i] = 128 << (bitDepth - 8)
	}
	return f
}

// TestCDEFDirection checks the CDEF direction process of Section 7.15.2
// against values worked out by hand. In a flat block every cost is 0.
// Columns of -16 and 16 alternately, about 128, put 8 × ±16 in each
// partial[ 6 ][ j ], so that cost[ 6 ] is 8 × 128² × 105 = 13762560,
// and partial[ 2 ][ i ] is 0, as are those of directions 1 and 3, whose
// column pairs cancel, and nearly all of the others; var is then
// 13762560 >> 10 = 13440. Rows of them do the same for direction 2.
func TestCDEFDirection(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sample   func(i, j int) uint16
		bitDepth int
		dir, v   int
	}{
		{name: "flat", sample: func(int, int) uint16 { return 128 }, bitDepth: 8},
		{name: "columns", sample: func(_, j int) uint16 { return uint16(112 + 32*(j&1)) }, bitDepth: 8, dir: 6, v: 13440},
		{name: "rows", sample: func(i, _ int) uint16 { return uint16(112 + 32*(i&1)) }, bitDepth: 8, dir: 2, v: 13440},
		// At 10 bits each sample is reduced to 8 bits first, dropping the
		// 2 bits that differ here.
		{name: "columns-10-bit", sample: func(i, j int) uint16 { return uint16(448 + 128*(j&1) + (i+j)&3) }, bitDepth: 10, dir: 6, v: 13440},
	} {
		f := cdefTestFrame(16, 16, tc.bitDepth)
		pl := &f.cur[0]
		for i := range 8 {
			for j := range 8 {
				pl.pix[(8+i)*pl.stride+8+j] = tc.sample(i, j)
			}
		}
		if dir, v := f.cdefDirection(2, 2); dir != tc.dir || v != tc.v {
			t.Errorf("%s: direction %d and var %d, want %d and %d", tc.name, dir, v, tc.dir, tc.v)
		}
	}
}

// TestCDEFConstrain checks constrain() of Section 7.15.3 against values
// worked out by hand, with the weight of the tap 1.
func TestCDEFConstrain(t *testing.T) {
	for _, tc := range []struct{ diff, threshold, damping, want int }{
		{diff: 5, threshold: 0, damping: 3, want: 0},
		// dampingAdj = 3 - FloorLog2( 4 ) = 1, and 4 - (5 >> 1) = 2.
		{diff: 5, threshold: 4, damping: 3, want: 2},
		{diff: -5, threshold: 4, damping: 3, want: -2},
		// 4 - (20 >> 1) is clipped to 0.
		{diff: 20, threshold: 4, damping: 3, want: 0},
		// dampingAdj = 6 - 3 = 3, and 8 - (3 >> 3) = 8 is clipped to 3.
		{diff: 3, threshold: 8, damping: 6, want: 3},
		// dampingAdj = Max( 0, 3 - FloorLog2( 15 ) ) = 0, and 15 - 9 = 6.
		{diff: -9, threshold: 15, damping: 3, want: -6},
	} {
		tap := newCDEFTap(tc.threshold, tc.damping, 1)
		if got := tap.constrain(tc.diff); got != tc.want {
			t.Errorf("constrain(%d, %d, %d) = %d, want %d", tc.diff, tc.threshold, tc.damping, got, tc.want)
		}
	}
}

// TestCDEFFilter checks the CDEF filter process of Section 7.15.3 against
// values worked out by hand, for one sample 3 above the others, whose
// value is 128, in a frame of 16 × 16 samples.
func TestCDEFFilter(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		bitDepth                     int
		y, x                         int
		priStr, secStr, damping, dir int
		want                         map[[2]int]uint16
	}{
		// The primary taps of direction 2 are along the row, of weights
		// 4 and 2, and constrain( -3, 4, 3 ) = -(4 - (3 >> 1)) = -3: the
		// sum -36 rounds to (8 - 36 - 1) >> 4 = -2. Each sample next to
		// it reads 4 × 3 = 12 and rounds to (8 + 12) >> 4 = 1, from
		// CurrFrame, not from the sample filtered before it; the samples
		// 2 away read 2 × 3 = 6, which rounds to 0, and those above and
		// below take no tap of it.
		{name: "primary", bitDepth: 8, y: 4, x: 4, priStr: 4, damping: 3, dir: 2,
			want: map[[2]int]uint16{{4, 4}: 129, {4, 3}: 129, {4, 5}: 129}},
		// Direction 0 puts the secondary taps at directions 6 and 2,
		// along the column and the row, of weights 2 and 1, and
		// constrain( -3, 2, 3 ) = -(2 - (3 >> 2)) = -2: the sum -24 rounds
		// to (8 - 24 - 1) >> 4 = -2. A sample next to it reads 2 × 2 = 4,
		// which rounds to 0.
		{name: "secondary", bitDepth: 8, y: 4, x: 4, secStr: 2, damping: 3,
			want: map[[2]int]uint16{{4, 4}: 129}},
		// At the left edge of the frame, the taps at x -1 and -2 are not
		// available: the sum -12 - 6 rounds to (8 - 18 - 1) >> 4 = -1.
		{name: "edge", bitDepth: 8, y: 4, x: 0, priStr: 4, damping: 3, dir: 2,
			want: map[[2]int]uint16{{4, 0}: 130, {4, 1}: 129}},
		// "primary" at 10 bits, every sample times 4, the strength 4 <<
		// 2 and the damping 3 + 2: constrain( -12, 16, 5 ) = -(16 - (12
		// >> 1)) = -10, and the sum -120 rounds to (8 - 120 - 1) >> 4 =
		// -8; a sample next to it reads 4 × 10 = 40, which rounds to 3,
		// and one 2 away 2 × 10 = 20, which rounds to 1.
		{name: "10-bit", bitDepth: 10, y: 4, x: 4, priStr: 16, damping: 5, dir: 2,
			want: map[[2]int]uint16{{4, 4}: 516, {4, 3}: 515, {4, 5}: 515, {4, 2}: 513, {4, 6}: 513}},
	} {
		f := cdefTestFrame(16, 16, tc.bitDepth)
		pl := &f.cur[0]
		flat := uint16(128 << (tc.bitDepth - 8))
		pl.pix[tc.y*pl.stride+tc.x] = flat + 3<<(tc.bitDepth-8)
		out := plane{pix: slices.Clone(pl.pix), stride: pl.stride}
		f.cdefFilter(&out, 0, 0, 0, tc.priStr, tc.secStr, tc.damping, tc.dir)
		for y := range 8 {
			for x := range 8 {
				want, ok := tc.want[[2]int{y, x}]
				if !ok {
					want = flat
				}
				if got := out.pix[y*out.stride+x]; got != want {
					t.Errorf("%s: sample %d at %d, %d, want %d", tc.name, got, x, y, want)
				}
			}
		}
	}
}

// TestCDEFLumaStrength checks the primary strength that the CDEF block
// process of Section 7.15.1 derives for luma from var, worked out by
// hand, for the strength 15: 0 for a var of 0, and otherwise scaled by 4 + varStr over 16,
// where varStr is FloorLog2( var >> 6 ), at most 12, or 0 where var >>
// 6 is 0.
func TestCDEFLumaStrength(t *testing.T) {
	for _, tc := range []struct{ v, want int }{
		{v: 0, want: 0},
		{v: 63, want: 4},         // varStr 0: (15 × 4 + 8) >> 4
		{v: 127, want: 4},        // varStr FloorLog2( 1 ) = 0
		{v: 13440, want: 10},     // varStr FloorLog2( 210 ) = 7: (15 × 11 + 8) >> 4
		{v: 1<<18 - 1, want: 14}, // varStr FloorLog2( 4095 ) = 11: (15 × 15 + 8) >> 4
		{v: 1 << 30, want: 15},   // varStr 24, at most 12: (15 × 16 + 8) >> 4
	} {
		if got := cdefLumaStrength(15, tc.v); got != tc.want {
			t.Errorf("var %d: strength %d, want %d", tc.v, got, tc.want)
		}
	}
}

// TestCDEFProcess checks which blocks the CDEF process of Section 7.15
// filters, with a secondary strength only, in a frame of 32 × 16
// samples whose 8 × 8 blocks each hold one sample 3 above the others: a
// block whose four mode info units are skipped and one whose cdef_idx is
// -1 are left as they are, a block with one unit not skipped is
// filtered, and so is one whose cdef_idx selects a strength, not one
// that selects none.
func TestCDEFProcess(t *testing.T) {
	f := cdefTestFrame(80, 16, 8)
	c := &f.hdr.CDEF
	c.Bits, c.YSecStrength[1] = 1, 2
	pl := &f.cur[0]
	for x := 3; x < 80; x += 8 {
		pl.pix[3*pl.stride+x] = 131
	}
	for _, mi := range [][2]int{{0, 0}, {0, 1}, {1, 0}, {1, 1}, {0, 2}, {1, 2}, {0, 3}} {
		f.skips[mi[0]*f.miCols+mi[1]] = true
	}
	// The 64 × 64 blocks: the first, of cdef_idx 1, holds the first 8 of
	// the blocks of 8 × 8 samples, and the second, of cdef_idx -1 or 0,
	// the 9th and 10th.
	for _, tc := range []struct {
		idx  int8
		want []uint16
	}{
		{idx: -1, want: []uint16{131, 129, 129, 129, 129, 129, 129, 129, 131, 131}},
		{idx: 0, want: []uint16{131, 129, 129, 129, 129, 129, 129, 129, 131, 131}},
	} {
		g := *f
		g.cur[0] = plane{pix: slices.Clone(pl.pix), stride: pl.stride}
		g.cdefIdx = []int8{1, tc.idx}
		g.cdef()
		var got []uint16
		for x := 3; x < 80; x += 8 {
			got = append(got, g.cur[0].pix[3*pl.stride+x])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("cdef_idx %d: samples %v, want %v", tc.idx, got, tc.want)
		}
	}
}
