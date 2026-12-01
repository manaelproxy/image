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

import "testing"

// TestTransforms checks that the forward transforms invert the decoder's
// inverse transforms up to rounding.
func TestTransforms(t *testing.T) {
	s := uint32(7)
	rnd := func(n int32) int32 {
		s = s*1664525 + 1013904223
		return int32(s>>8)%(2*n+1) - n
	}
	for range 2000 {
		var in, coeffs, out [16]int32
		for i := range in {
			in[i] = rnd(255)
		}
		fdct(&in, &coeffs)
		idct(&coeffs, &out)
		for i := range in {
			if d := out[i] - in[i]; d < -1 || d > 1 {
				t.Fatalf("DCT of %v: inverse %v", in, out)
			}
		}

		for i := range in {
			in[i] = rnd(2040)
		}
		fwht(&in, &coeffs)
		iwht(&coeffs, &out)
		for i := range in {
			if d := out[i] - in[i]; d < -1 || d > 1 {
				t.Fatalf("WHT of %v: inverse %v", in, out)
			}
		}
	}
}
