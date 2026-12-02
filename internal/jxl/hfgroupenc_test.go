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
	"math"
	"testing"
)

// TestDCT8 checks that idct2D inverts dct8 and that the first coefficient
// is the mean of the block, for a block inside a plane and one past its
// edges, whose pixels repeat the last column and row.
func TestDCT8(t *testing.T) {
	p := randomXYB(13, 11, 7)[1]
	for _, at := range [][2]int{{0, 0}, {8, 8}} {
		var c [64]float32
		dct8(&p, at[0], at[1], c[:])
		var px [64]float32
		coeffs := c
		idct2D(coeffs[:], 8, 8, px[:], 8, make([]float32, idctScratch(8, 8)))
		var mean float64
		for y := range 8 {
			for x := range 8 {
				want := p.Pix[min(at[1]+y, p.Height-1)*p.Width+min(at[0]+x, p.Width-1)]
				mean += float64(want) / 64
				if d := math.Abs(float64(px[y*8+x] - want)); d > 1e-6 {
					t.Errorf("block at %d, %d: pixel %d, %d is %g, want %g", at[0], at[1], x, y, px[y*8+x], want)
				}
			}
		}
		if d := math.Abs(float64(c[0]) - mean); d > 1e-6 {
			t.Errorf("block at %d, %d: first coefficient %g, mean %g", at[0], at[1], c[0], mean)
		}
	}
}
