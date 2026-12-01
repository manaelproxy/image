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

package vp8

import (
	"math"
	"testing"
)

// TestBlockCosts checks that the cost tables by which the encoder
// estimates the rate of a block add up what a tokenWriter coding it with
// the default probabilities does, over blocks with runs of zeros and
// magnitudes in every token class, for every block type, start position
// and context.
func TestBlockCosts(t *testing.T) {
	seed := uint64(1)
	next := func() uint64 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return seed
	}
	for n := range 2000 {
		var coeffs [16]int16
		for i := range coeffs {
			r := next()
			switch r % 4 {
			case 0, 1:
				// Zero.
			case 2:
				coeffs[i] = int16(r>>8%5) - 2
			default:
				coeffs[i] = int16(int(r>>8%(2*maxLevel+1)) - maxLevel)
			}
		}
		// Cut the block short at a random position, so that it ends in
		// dct_eob at every position.
		for i := int(next() % 17); i < 16; i++ {
			coeffs[i] = 0
		}
		for typ := range numBlockTypes {
			for first := range 2 {
				for ctx := range numContexts {
					w := tokenWriter{probs: &defaultCoeffProbs}
					wantNZ := w.putBlock(&coeffs, typ, first, ctx)
					got, gotNZ := defaultBlockCosts.cost(&coeffs, typ, first, ctx)
					if got != w.cost || gotNZ != wantNZ {
						t.Fatalf("block %d %v, type %d, first %d, context %d: cost %d, %v, want %d, %v", n, coeffs, typ, first, ctx, got, gotNZ, w.cost, wantNZ)
					}
				}
			}
		}
	}
}

func TestLog2Fixed(t *testing.T) {
	for x := uint32(1); x <= 1<<16; x++ {
		want := math.Log2(float64(x)) * 65536
		if got := float64(log2Fixed(x)); got > want+1e-6 || got < want-2 {
			t.Fatalf("log2Fixed(%d) = %v, want %v rounded down", x, got, want)
		}
	}
}

func TestProbFromCounts(t *testing.T) {
	for _, tc := range []struct {
		n0, n1 uint32
		want   uint8
	}{
		{1, 0, 255}, {0, 1, 1}, {1, 1, 128}, {3, 1, 192}, {1, 1000000, 1},
	} {
		if got := probFromCounts(tc.n0, tc.n1); got != tc.want {
			t.Errorf("probFromCounts(%d, %d) = %d, want %d", tc.n0, tc.n1, got, tc.want)
		}
	}
}
