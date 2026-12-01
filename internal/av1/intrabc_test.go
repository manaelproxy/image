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

// TestLowerMVPrecision checks the lower precision process of Section
// 7.10.2.10 with force_integer_mv, which rounds to whole samples, halves
// towards zero.
func TestLowerMVPrecision(t *testing.T) {
	for _, tc := range []struct{ in, want int32 }{
		{0, 0}, {8, 8}, {-8, -8}, {4, 0}, {5, 8}, {3, 0}, {-4, 0}, {-5, -8}, {12, 8}, {-13, -16}, {11, 8},
	} {
		if got := lowerMVPrecision(motionVector{tc.in, -tc.in}); got != (motionVector{tc.want, -tc.want}) {
			t.Errorf("%d: %v, want %d", tc.in, got, tc.want)
		}
	}
}

// screenTileCoder returns a coder of the only tile of a 4:2:0 frame of
// w × h samples with 64 × 64 superblocks that allows intra block copy.
func screenTileCoder(w, h int) *tileCoder {
	seq := encoderSequence(&source{width: w, height: h, numPlanes: 3})
	hdr := encoderFrameHeader(seq, testBaseQIdx, 0, 0, superresNum)
	hdr.AllowScreenContentTools, hdr.AllowIntraBC = true, true
	return newTileCoder(newFrameState(seq, hdr), 0, 0)
}

// TestIsMVValid checks is_mv_valid() of Section 6.10.25 for blocks of
// a frame of 8 × 4 superblocks.
func TestIsMVValid(t *testing.T) {
	tc := screenTileCoder(512, 256)
	for _, c := range []struct {
		name         string
		r, c         int
		size         blockSize
		hasChroma    bool
		dRow, dCol   int // in samples
		want         bool
		fractionalMV bool
	}{
		// The block at superblock column 5 of the first row, from the
		// first superblock: 5 superblocks back.
		{"row", 0, 80, block16x16, true, 0, -320, true, false},
		// From the second superblock, 4 back, too close.
		{"delay", 0, 80, block16x16, true, 0, -256, false, false},
		// Not a whole number of samples.
		{"fraction", 0, 80, block16x16, true, 0, -320, false, true},
		// Past the left of the tile.
		{"left", 0, 80, block16x16, true, 0, -336, false, false},
		// The superblock row above, in which the wavefront allows the
		// source up to the current superblock column, but not past it.
		{"above", 16, 64, block16x16, true, -64, 0, true, false},
		{"above-left", 16, 64, block16x16, true, -64, -256, true, false},
		{"wavefront", 16, 64, block16x16, true, -64, 64, false, false},
		// Below the block.
		{"below", 16, 0, block16x16, true, 16, 0, false, false},
		// A 4 × 4 block with chroma predicts the chroma of the 8 × 8
		// samples to its top left, which here begins past the tile.
		{"chroma", 17, 1, block4x4, true, -64, -4, false, false},
		{"chroma-inside", 17, 1, block4x4, true, -64, 0, true, false},
		{"no-chroma", 17, 1, block4x4, false, -64, -4, true, false},
	} {
		tc.b = block{miRow: c.r, miCol: c.c, miSize: c.size, hasChroma: c.hasChroma}
		tc.b.mv = motionVector{int32(c.dRow * 8), int32(c.dCol * 8)}
		if c.fractionalMV {
			tc.b.mv[1] += 4
		}
		if got := tc.isMVValid(); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestPredictInterBilinear checks the block inter prediction of intra
// block copy at a half sample, as the chroma of a motion vector of an odd
// number of luma samples falls: the BILINEAR filter averages the two
// samples on each side, rounding up, in each direction.
func TestPredictInterBilinear(t *testing.T) {
	tc := screenTileCoder(64, 64)
	r := rand.New(rand.NewPCG(1, 2))
	cp := &tc.f.cur[1]
	for i := range cp.pix {
		cp.pix[i] = uint16(r.IntN(256))
	}
	at := func(y, x int) int { return int(cp.pix[y*cp.stride+x]) }
	// The 8 × 8 chroma of the block at luma 32, 32, from luma 13, 11
	// samples up and to the left: chroma 6.5, 5.5.
	tc.b = block{miRow: 8, miCol: 8, miSize: block16x16, hasChroma: true, mv: motionVector{-13 * 8, -11 * 8}}
	want := make([]int, 64)
	for y := range 8 {
		for x := range 8 {
			sy, sx := 16-7+y, 16-6+x
			want[y*8+x] = (at(sy, sx) + at(sy, sx+1) + at(sy+1, sx) + at(sy+1, sx+1) + 2) >> 2
		}
	}
	tc.predictInter(1, 16, 16, 8, 8)
	for y := range 8 {
		for x := range 8 {
			if got := at(16+y, 16+x); got != want[y*8+x] {
				t.Fatalf("sample %d, %d: %d, want %d", x, y, got, want[y*8+x])
			}
		}
	}
}
