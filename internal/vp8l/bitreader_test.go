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

package vp8l

import (
	"math"
	"testing"
)

// TestBitsLeft checks the count of unread bits on streams too large for
// eight times their length to fit in a 32-bit int, which no test can
// allocate on such a platform.
func TestBitsLeft(t *testing.T) {
	for _, tc := range []struct {
		n, pos int
		nbits  uint
		want   int64
	}{
		{0, 0, 0, 0},
		{11, 8, 13, 37},
		{11, 16, 0, -40},
		{1 << 28, 0, 0, 1 << 31},
		{1 << 28, 8, 56, 1<<31 - 8},
		{math.MaxInt32, 0, 0, 8 * math.MaxInt32},
		{math.MaxInt32, math.MaxInt32, 0, 0},
	} {
		if got := bitsLeft(tc.n, tc.pos, tc.nbits); got != tc.want {
			t.Errorf("bitsLeft(%d, %d, %d) = %d, want %d", tc.n, tc.pos, tc.nbits, got, tc.want)
		}
	}
}
