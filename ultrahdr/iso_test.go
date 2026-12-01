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

package ultrahdr

import (
	"math"
	"testing"
)

func TestToFraction(t *testing.T) {
	for _, tc := range []struct {
		v      float64
		signed bool
		want   fraction
	}{
		{0, true, fraction{0, 1}},
		{0.5, false, fraction{1, 2}},
		{-0.25, true, fraction{-1, 4}},
		{1.0 / 64, true, fraction{1, 64}},
		{3, false, fraction{3, 1}},
		{1.0 / 3, false, fraction{1, 3}},
		{math.MaxInt32, true, fraction{math.MaxInt32, 1}},
		{-math.MaxInt32, true, fraction{-math.MaxInt32, 1}},
		{math.MinInt32, true, fraction{math.MinInt32, 1}},
		{math.MinInt32 + 0.75, true, fraction{math.MinInt32 + 1, 1}},
		{math.MaxUint32, false, fraction{math.MaxUint32, 1}},
		{1e-12, false, fraction{0, 1}},
		{3e-10, false, fraction{1, 3333333333}},
	} {
		got, ok := toFraction(tc.v, tc.signed)
		if !ok || got != tc.want {
			t.Errorf("toFraction(%g, %v) = %v, %v; want %v", tc.v, tc.signed, got, ok, tc.want)
		}
	}
	for _, tc := range []struct {
		v      float64
		signed bool
	}{
		{-1, false}, {math.MaxInt32 + 1, true}, {math.MinInt32 - 1, true}, {math.MaxUint32 + 1, false},
		{math.NaN(), true}, {math.Inf(1), false},
	} {
		if got, ok := toFraction(tc.v, tc.signed); ok {
			t.Errorf("toFraction(%g, %v) = %v, want no fraction", tc.v, tc.signed, got)
		}
	}
	// Any value is held within the spacing of fractions of the field:
	// 1/(2·(2^32-1)) below 1, and a relative 2^-31 above it.
	for _, v := range []float64{math.Pi, -math.E, 1e-7 / 203, 0.1, 12345.678, -1234567.891, 2.5e9} {
		f, ok := toFraction(v, v < 0 || math.Abs(v) < math.MaxInt32)
		if !ok {
			t.Fatalf("toFraction(%g) failed", v)
		}
		if e := math.Abs(f.float() - v); e > 0.5/math.MaxUint32*max(1, math.Abs(v)*2) {
			t.Errorf("toFraction(%g) = %d/%d, off by %g", v, f.n, f.d, e)
		}
	}
}
