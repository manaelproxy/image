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

package jxl

import (
	"slices"
	"testing"
)

// zigzag8 is the zig-zag order of JPEG (ITU-T T.81, Figure A.6), as
// positions row by row, which is the natural order of an 8 × 8 varblock.
var zigzag8 = []uint32{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// TestNaturalOrder checks the natural coefficient orders: that of an
// 8 × 8 varblock is JPEG's zig-zag, the first of a DCT16 and of a
// DCT16x8 are worked out by hand from Section 6.4.2, and each order is a
// permutation of the coefficients of its varblock that starts with its
// lowest frequencies in raster order.
func TestNaturalOrder(t *testing.T) {
	if got := naturalOrder(DCT8); !slices.Equal(got, zigzag8) {
		t.Errorf("DCT8: %v", got)
	}
	// DCT16: the 2 × 2 lowest frequencies at 0, 1, 16 and 17 of rows of
	// 16, then the diagonals from the third on.
	if got := naturalOrder(DCT16)[:10]; !slices.Equal(got, []uint32{0, 1, 16, 17, 32, 2, 3, 18, 33, 48}) {
		t.Errorf("DCT16: %v", got)
	}
	// DCT16x8: a row of 2 lowest frequencies in 8 rows of 16, and the
	// even rows of the zig-zag of a square of 16.
	if got := naturalOrder(DCT16x8)[:9]; !slices.Equal(got, []uint32{0, 1, 16, 2, 3, 17, 32, 18, 4}) {
		t.Errorf("DCT16x8: %v", got)
	}
	for ty := range numTransformTypes {
		o := naturalOrder(ty)
		bw, bh := ty.Blocks()
		cx, cy := max(bw, bh), min(bw, bh)
		if len(o) != 64*bw*bh {
			t.Fatalf("type %d: %d coefficients", ty, len(o))
		}
		seen := make([]bool, len(o))
		for _, p := range o {
			if seen[p] {
				t.Fatalf("type %d: position %d twice", ty, p)
			}
			seen[p] = true
		}
		for y := range cy {
			for x := range cx {
				if got := o[y*cx+x]; got != uint32(y*8*cx+x) {
					t.Fatalf("type %d: lowest frequency %d is %d", ty, y*cx+x, got)
				}
			}
		}
	}
}

// TestReadCoeffOrders reads the coefficient orders of a pass that
// permutes those of DCT8 and DCT16 and checks them, for a frame that
// uses DCT8 alone, whose DCT16 orders are read but not kept, and the
// order of IDENTITY, which keeps its natural order.
func TestReadCoeffOrders(t *testing.T) {
	var w bitWriter
	// The channels are read X, Y, B: X of DCT8 swaps positions 1 and 2
	// of its order, Y moves position 63 to 1, and B keeps it; those of
	// DCT16 keep theirs.
	lehmerOrders(1|1<<2, []uint32{2, 1, 0}, []uint32{1, 62}, []uint32{0}, []uint32{1, 250}, []uint32{0}, []uint32{0})(&w)
	w.pad()
	r := newBitReader(w.b)
	o := readCoeffOrders(r, 1<<DCT8|1<<DCT4)
	if r.err != nil {
		t.Fatal(r.err)
	}
	x := slices.Clone(zigzag8)
	x[1], x[2] = x[2], x[1]
	y := slices.Concat(zigzag8[:1], zigzag8[63:], zigzag8[1:63])
	for c, want := range [][]uint32{x, y, zigzag8} {
		if !slices.Equal(o[0][c], want) {
			t.Errorf("DCT8 channel %d: %v", c, o[0][c])
		}
		if !slices.Equal(o[1][c], zigzag8) {
			t.Errorf("order 1, channel %d: %v", c, o[1][c])
		}
		if o[2][c] != nil {
			t.Errorf("DCT16 channel %d kept", c)
		}
	}
}
