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

package imagetest

import (
	"math"
	"testing"
)

// points returns encodings whose sizes are scale times those of a fixed
// curve, at the SSIM values given in decibels.
func points(scale float64, dbs ...float64) []RatePoint {
	ps := make([]RatePoint, len(dbs))
	for i, q := range dbs {
		ps[i] = RatePoint{Bytes: int(math.Round(scale * 1000 * math.Exp(q/10))), SSIM: fromDB(q)}
	}
	return ps
}

func TestSizeRatio(t *testing.T) {
	const eps = 1e-3
	tests := []struct {
		name     string
		a, b     []RatePoint
		want     float64
		lo, hi   float64 // In decibels.
		wantFail bool
	}{
		{
			name: "same curve",
			a:    points(1, 10, 15, 20, 25),
			b:    points(1, 10, 15, 20, 25),
			want: 1, lo: 10, hi: 25,
		},
		{
			name: "a quarter larger",
			a:    points(1.25, 10, 15, 20, 25),
			b:    points(1, 10, 15, 20, 25),
			want: 1.25, lo: 10, hi: 25,
		},
		{
			name: "a fifth smaller",
			a:    points(0.8, 10, 15, 20, 25),
			b:    points(1, 10, 15, 20, 25),
			want: 0.8, lo: 10, hi: 25,
		},
		{
			// The curves are exponential in quality, so linear in the
			// logarithm of size, and sampling them at other qualities does
			// not change the ratio; only the shared range counts.
			name: "different samples and ranges",
			a:    points(1.5, 8, 13, 22, 30),
			b:    points(1, 12, 17, 19, 26, 29),
			want: 1.5, lo: 12, hi: 29,
		},
		{
			name: "unordered input",
			a:    points(2, 25, 10, 20, 15),
			b:    points(1, 15, 25, 10),
			want: 2, lo: 10, hi: 25,
		},
		{
			// An encoding that is larger than another but no better is off
			// the frontier and does not count.
			name: "dominated encodings",
			a: append(points(1.25, 10, 15, 20, 25),
				RatePoint{Bytes: 100000, SSIM: fromDB(12)},
				RatePoint{Bytes: int(math.Round(1250 * math.Exp(1.5))), SSIM: fromDB(11)}),
			b:    points(1, 10, 15, 20, 25),
			want: 1.25, lo: 10, hi: 25,
		},
		{
			name: "lossless encodings are left out",
			a:    append(points(1, 10, 20), RatePoint{Bytes: 1 << 30, SSIM: 1}),
			b:    points(1, 10, 20),
			want: 1, lo: 10, hi: 20,
		},
		{
			name:     "no shared range",
			a:        points(1, 10, 15),
			b:        points(1, 20, 25),
			wantFail: true,
		},
		{
			name:     "ranges that only touch",
			a:        points(1, 10, 15),
			b:        points(1, 15, 25),
			wantFail: true,
		},
		{
			name:     "one encoding",
			a:        points(1, 10),
			b:        points(1, 10, 15),
			wantFail: true,
		},
		{
			name:     "one encoding below SSIM 1",
			a:        []RatePoint{{Bytes: 100, SSIM: fromDB(10)}, {Bytes: 200, SSIM: 1}},
			b:        points(1, 10, 15),
			wantFail: true,
		},
		{
			name:     "no encodings",
			a:        points(1, 10, 15),
			b:        nil,
			wantFail: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ratio, lo, hi, err := SizeRatio(tt.a, tt.b)
			if tt.wantFail {
				if err == nil {
					t.Fatalf("SizeRatio = %v over %v to %v, want an error", ratio, lo, hi)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			// Sizes are rounded to whole bytes, which moves the ratio by
			// about 1/1000 at the smallest.
			if math.Abs(ratio-tt.want) > eps*tt.want {
				t.Errorf("ratio = %v, want %v", ratio, tt.want)
			}
			if math.Abs(toDB(lo)-tt.lo) > eps || math.Abs(toDB(hi)-tt.hi) > eps {
				t.Errorf("range = %v to %v dB, want %v to %v", toDB(lo), toDB(hi), tt.lo, tt.hi)
			}
		})
	}
}

// TestSizeRatioPiecewise checks the integration against a hand-computed
// case in which the difference of the curves is not constant.
func TestSizeRatioPiecewise(t *testing.T) {
	// Over 10 to 20 dB, a has the logarithmic sizes ln 1000 and ln 4000 and
	// b is ln 1000 throughout, a difference rising linearly from 0 to ln 4,
	// whose mean is ln 2.
	a := []RatePoint{{Bytes: 1000, SSIM: fromDB(10)}, {Bytes: 4000, SSIM: fromDB(20)}}
	b := []RatePoint{{Bytes: 999, SSIM: fromDB(5)}, {Bytes: 1000, SSIM: fromDB(30)}}
	ratio, _, _, err := SizeRatio(a, b)
	if err != nil {
		t.Fatal(err)
	}
	// b is not quite flat, which costs a little under 1/1000.
	if math.Abs(ratio-2) > 2e-3 {
		t.Errorf("ratio = %v, want 2", ratio)
	}
	inv, _, _, err := SizeRatio(b, a)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(ratio*inv-1) > 1e-12 {
		t.Errorf("SizeRatio(b, a) = %v, want 1/%v", inv, ratio)
	}
}
