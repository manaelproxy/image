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

func TestWeightedArithmetic(t *testing.T) {
	for _, tt := range []struct {
		x    uint64
		max  uint32
		want uint32
	}{
		{0, 13, 4 + 13<<24},
		{0, 0, 4},
		{63, 12, 4 + 12*524288>>1},
		{1<<32 - 1, 15, 4 + 15*262144>>26},
	} {
		if got := errorWeight(tt.x, tt.max); got != tt.want {
			t.Errorf("errorWeight(%d, %d) = %d, want %d", tt.x, tt.max, got, tt.want)
		}
	}
	// Weights of 16 each are scaled to 4, and (7 + 4 × 80) / 16 rounds
	// down.
	p := [4]int64{8, 16, 24, 32}
	if got := weightedAverage(&p, [4]uint32{16, 16, 16, 16}); got != 20 {
		t.Errorf("weightedAverage = %d, want 20", got)
	}
	if got := weightedAverage(&[4]int64{-800, 0, 0, 0}, [4]uint32{16, 0, 0, 0}); got != -800 {
		t.Errorf("weightedAverage = %d, want -800", got)
	}
	// The first sample of a channel is predicted as 0, and its error
	// is then the property of the sample after it.
	s := newWPState(&defaultWPHeader, 3)
	if pred, maxErr := s.predict(0, 0, 0, 0, 0, 0, 0); pred != 0 || maxErr != 0 {
		t.Fatalf("predict = %d, %d", pred, maxErr)
	}
	s.update(5, 0, 0)
	if _, maxErr := s.predict(1, 0, 5, 5, 5, 5, 5); maxErr != -40 {
		t.Errorf("error of the first sample %d, want -40", maxErr)
	}
}
