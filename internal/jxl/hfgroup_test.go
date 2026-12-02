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

import "testing"

// TestCoeffContext checks the contexts of the coefficients against the
// count of Section 6.4.4: the positions in a block and the non-zero
// coefficients left that a block can have, a position from 1 to 63 and
// at least one coefficient left for each that follows it, give 229
// contexts, from 0 to 228, and twice that with the coefficient before.
func TestCoeffContext(t *testing.T) {
	seen := map[int]bool{}
	for k := 1; k < 64; k++ {
		for n := 1; n+k <= 64; n++ {
			for prev := range 2 {
				ctx := coeffContext(n, k, 1, 0, prev)
				if ctx < 0 || ctx >= numCoeffContexts {
					t.Fatalf("%d left at %d: context %d", n, k, ctx)
				}
				seen[ctx] = true
			}
		}
	}
	if len(seen) != numCoeffContexts {
		t.Errorf("%d contexts, want %d", len(seen), numCoeffContexts)
	}
	// A varblock of 4 blocks counts per block, rounding the coefficients
	// left up and the position down.
	if got, want := coeffContext(5, 11, 4, 2, 1), coeffContext(2, 2, 1, 0, 1); got != want {
		t.Errorf("5 left at 11 of 4 blocks: context %d, want %d", got, want)
	}
}

// TestNonZeroContext checks the contexts of the number of non-zero
// coefficients, one for each prediction below 8 and one for each pair
// from 8 to 64, 37 in all (Section 6.4.4).
func TestNonZeroContext(t *testing.T) {
	for _, tc := range []struct{ predicted, want int32 }{
		{0, 0}, {7, 7}, {8, 8}, {9, 8}, {10, 9}, {63, 35}, {64, 36}, {1000, 36},
	} {
		if got := nonZeroContext(tc.predicted); got != int(tc.want) {
			t.Errorf("prediction %d: context %d, want %d", tc.predicted, got, tc.want)
		}
	}
}

// TestBlockContext checks the context of the block context map of a
// varblock: the default map gives Y, X and B contexts of their own, and
// a coded map is indexed by the channel, Y first, the coefficient order,
// the range of the quantisation and the LF context.
func TestBlockContext(t *testing.T) {
	def := &blockContextMap{contextMap: defaultBlockContextMap[:], numContexts: 15, numLFContexts: 1}
	for _, tc := range []struct{ c, ord, want int }{{1, 0, 0}, {0, 0, 7}, {2, 0, 7}, {1, 3, 2}, {0, 12, 14}} {
		if got := def.context(tc.c, tc.ord, 7, 0); got != tc.want {
			t.Errorf("default map, channel %d, order %d: context %d, want %d", tc.c, tc.ord, got, tc.want)
		}
	}
	bc := &blockContextMap{qfThresholds: []uint32{3, 10}, numLFContexts: 2, contextMap: make([]uint8, 3*numOrders*3*2)}
	for i := range bc.contextMap {
		bc.contextMap[i] = uint8(i)
	}
	for _, tc := range []struct {
		c, ord int
		quant  int32
		lf     int
		want   int
	}{
		{1, 0, 3, 0, 0}, {1, 0, 4, 1, 3}, {1, 0, 11, 0, 4}, {0, 0, 1, 1, 79}, {2, 12, 256, 1, 233}, {0, 5, 10, 0, 6*(13+5) + 2},
	} {
		if got := bc.context(tc.c, tc.ord, tc.quant, tc.lf); got != tc.want {
			t.Errorf("channel %d, order %d, quantisation %d, LF context %d: context %d, want %d", tc.c, tc.ord, tc.quant, tc.lf, got, tc.want)
		}
	}
}

// TestPredictNonZeros checks the prediction of the number of non-zero
// coefficients of a block from those to the left and above it.
func TestPredictNonZeros(t *testing.T) {
	counts := []int32{
		4, 9, 0,
		7, 0, 0,
	}
	for _, tc := range []struct {
		x, y int
		want int32
	}{
		{0, 0, 32}, {1, 0, 4}, {2, 0, 9}, {0, 1, 4}, {1, 1, 8}, {2, 1, 0},
	} {
		nz := blockNonZeros{counts: counts, stride: 3, x: tc.x, y: tc.y, w: 1, h: 1}
		if got := nz.predict(); got != tc.want {
			t.Errorf("block %d, %d: prediction %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
	nz := blockNonZeros{counts: counts, stride: 3, x: 1, y: 0, w: 2, h: 2}
	nz.set(5)
	if want := []int32{4, 5, 5, 7, 5, 5}; !equalInt32(counts, want) {
		t.Errorf("counts %v, want %v", counts, want)
	}
}

func equalInt32(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
