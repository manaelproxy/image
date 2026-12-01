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

func TestSmoothTendency(t *testing.T) {
	for _, tt := range []struct{ b, a, n, want int64 }{
		// Increasing: (4b - 3n - a) / 12, rounded to the nearest.
		{0, 10, 20, -6},
		// Decreasing, the same negated.
		{20, 10, 0, 6},
		// Limited so that the samples stay between b and n.
		{10, 10, 40, -1},
		{0, 2, 40, -5},
		{40, 38, 0, 5},
		{0, 30, 31, -2},
		{0, 10, 11, -2},
		// A local extremum, or a step, has no tendency.
		{0, 10, 5, 0},
		{10, 0, 5, 0},
		{-5, -5, -5, 0},
	} {
		if got := smoothTendency(tt.b, tt.a, tt.n); got != tt.want {
			t.Errorf("smoothTendency(%d, %d, %d) = %d, want %d", tt.b, tt.a, tt.n, got, tt.want)
		}
	}
}
