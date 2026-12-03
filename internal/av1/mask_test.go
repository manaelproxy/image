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

import "testing"

// TestWedgeMask checks the wedge mask process against WedgeMasks as
// refWedgeMasks writes initialise_wedge_mask_table() of Section
// 7.11.3.11, for every block size that Wedge_Bits gives wedges, wedge
// sign and wedge index, and that the two signs of a wedge weight each
// sample by 64 between them.
func TestWedgeMask(t *testing.T) {
	ref := refWedgeMasks()
	for bSize := range blockSizes {
		if wedgeBits[bSize] == 0 {
			if _, ok := ref[bSize]; ok {
				t.Errorf("block size %d has wedges", bSize)
			}
			continue
		}
		w, h := blockWidth(bSize), blockHeight(bSize)
		for wedge := range wedgeTypes {
			for sign := range 2 {
				got := wedgeMask(bSize, sign, wedge)
				if len(got) != w*h {
					t.Fatalf("block size %d, sign %d, wedge %d: %d samples, want %d", bSize, sign, wedge, len(got), w*h)
				}
				other := wedgeMask(bSize, 1-sign, wedge)
				for i := range h {
					for j := range w {
						if v := int(got[i*w+j]); v != ref[bSize][sign][wedge][i][j] {
							t.Fatalf("block size %d, sign %d, wedge %d: Mask[ %d ][ %d ] = %d, want %d", bSize, sign, wedge, i, j, v, ref[bSize][sign][wedge][i][j])
						}
						if got[i*w+j]+other[i*w+j] != 64 {
							t.Fatalf("block size %d, wedge %d: the signs weight %d, %d by %d and %d", bSize, wedge, j, i, got[i*w+j], other[i*w+j])
						}
					}
				}
			}
		}
	}
}
