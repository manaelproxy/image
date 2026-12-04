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

// TestF16Truncated checks that f16Truncated drops the bits of a value
// beyond the precision of binary16, as libjxl's F16Coder::Write does,
// for normal and subnormal values, and that reading the result gives
// the value with those bits dropped.
func TestF16Truncated(t *testing.T) {
	tests := []struct {
		f    float32
		want uint16
	}{
		{0, 0},
		{1, 0x3c00},
		{-2, 0xc000},
		{1.0 / 2040, 0x1004},
		{1 + 1.0/2048, 0x3c00}, // half a unit, dropped rather than rounded
		{1 + 3.0/2048, 0x3c01},
		{65504, 0x7bff},
		{65535, 0x7bff},
		{1.0 / (1 << 14), 0x0400},
		{1.0 / (1 << 15), 0x0200}, // subnormal
		{3.0 / (1 << 24), 0x0003}, // the least subnormals
		{1.0 / (1 << 25), 0},
		{-1.0 / (1 << 26), 0x8000},
	}
	for _, tt := range tests {
		got := f16Truncated(tt.f)
		if got != tt.want {
			t.Errorf("f16Truncated(%g) = %#04x, want %#04x", tt.f, got, tt.want)
		}
		if e, ok := f16Encode(tt.f); ok && e != got {
			t.Errorf("f16Truncated(%g) = %#04x, exact encoding %#04x", tt.f, got, e)
		}
	}
	r := newBitReader([]byte{byte(f16Truncated(1.0 / 2040)), byte(f16Truncated(1.0/2040) >> 8)})
	if got := r.f16(); math.Abs(float64(got)-1.0/2040) > 1e-8 {
		t.Errorf("1/2040 read back as %g", got)
	}
}
