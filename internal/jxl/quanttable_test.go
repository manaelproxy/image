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

// constBands returns distance bands of one band, v, for every channel.
func constBands(v float32) distanceBands {
	b := distanceBands{n: 1}
	for c := range b.bands {
		b.bands[c][0] = v
	}
	return b
}

// expectWeights builds the 8 × 8 weights of each channel that f gives
// each coefficient at x, y.
func expectWeights(f func(c, x, y int) float32) []float32 {
	w := make([]float32, 3*64)
	for c := range 3 {
		for y := range 8 {
			for x := range 8 {
				w[c*64+y*8+x] = f(c, x, y)
			}
		}
	}
	return w
}

// TestQuantWeights checks the weights of the tables of 8 × 8 varblocks
// of each parametrised mode, against the layout of each mode built here
// region by region, and those of RAW tables.
func TestQuantWeights(t *testing.T) {
	in := func(x, y, x0, x1, y0, y1 int) bool { return x >= x0 && x < x1 && y >= y0 && y < y1 }
	afv := quantEncoding{mode: quantAFV, bands: constBands(5), afvBands: constBands(7)}
	for c := range afv.afv {
		afv.afv[c] = [9]float32{11, 12, 13, 14, 15, 16 + float32(c), 0, 0, 0}
	}
	raw := quantEncoding{mode: quantRAW, rawDen: 0.5, raw: make([]int32, 192)}
	for i := range raw.raw {
		raw.raw[i] = int32(i + 1)
	}
	for _, tc := range []struct {
		name  string
		e     quantEncoding
		table int
		want  func(c, x, y int) float32
	}{
		{"identity", quantEncoding{mode: quantIdentity, identity: [3][3]float32{{1, 2, 3}, {4, 5, 6}, {7, 8, 9}}}, 1,
			func(c, x, y int) float32 {
				switch {
				case x+y == 1:
					return float32(3*c + 2)
				case x == 1 && y == 1:
					return float32(3*c + 3)
				}
				return float32(3*c + 1)
			}},
		{"DCT2", quantEncoding{mode: quantDCT2, dct2: [3][6]float32{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}, {13, 14, 15, 16, 17, 18}}}, 2,
			func(c, x, y int) float32 {
				b := float32(6 * c)
				switch {
				case x == 0 && y == 0:
					return 0xbad
				case in(x, y, 0, 2, 0, 2):
					if x == 1 && y == 1 {
						return b + 2
					}
					return b + 1
				case in(x, y, 2, 4, 2, 4):
					return b + 4
				case in(x, y, 0, 4, 0, 4):
					return b + 3
				case in(x, y, 4, 8, 4, 8):
					return b + 6
				}
				return b + 5
			}},
		{"DCT4", quantEncoding{mode: quantDCT4, bands: constBands(8), dct4Mul: [3][2]float32{{2, 4}, {2, 4}, {2, 4}}}, 3,
			func(c, x, y int) float32 {
				switch {
				case x+y == 1:
					return 4
				case x == 1 && y == 1:
					return 2
				}
				return 8
			}},
		{"DCT4x8", quantEncoding{mode: quantDCT4x8, bands: constBands(8), dct4x8Mul: [3]float32{2, 4, 8}}, 9,
			func(c, x, y int) float32 {
				if x == 0 && y == 1 {
					return 8 / float32(int(2)<<c)
				}
				return 8
			}},
		{"AFV", afv, 10,
			func(c, x, y int) float32 {
				switch {
				case x == 0 && y == 0:
					return 1
				case x == 0 && y == 1:
					return 11
				case x == 1 && y == 0:
					return 12
				case x == 0 && y == 2:
					return 13
				case x == 2 && y == 0:
					return 14
				case x == 2 && y == 2:
					return 15
				case y%2 == 1:
					return 5
				case x%2 == 1:
					return 7
				}
				return 16 + float32(c) // the bands are all the same
			}},
		{"DCT", quantEncoding{mode: quantDCT, bands: constBands(3)}, 0, func(c, x, y int) float32 { return 3 }},
		{"RAW", raw, 0, func(c, x, y int) float32 { return 1 / (0.5 * float32(c*64+y*8+x+1)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.e.weights(tc.table)
			if err != nil {
				t.Fatal(err)
			}
			want := expectWeights(tc.want)
			for i := range want {
				if math.Abs(float64(got[i]-want[i])) > 1e-5*float64(want[i]) {
					t.Fatalf("weight %d of channel %d: %g, want %g", i%64, i/64, got[i], want[i])
				}
			}
			if err := tc.e.checkWeights(tc.table); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestBandWeights checks the interpolation of distance bands over a
// table of 8 × 16 coefficients: the lowest frequency takes the first
// band, the highest one, at √2 of the scaled distance, all but the last,
// and a coefficient between them the geometric mean of the bands around
// it in proportion to its distance.
func TestBandWeights(t *testing.T) {
	b := distanceBands{n: 3}
	for c := range b.bands {
		// 64, then 64 × 2, then 128 / 4.
		b.bands[c] = [maxDistanceBands]float32{64, 1, -3}
	}
	w := make([]float32, 3*8*16)
	if err := bandWeights(w, 8, 16, &b); err != nil {
		t.Fatal(err)
	}
	scale := 2 / (math.Sqrt2 + 1e-6)
	at := func(x, y int) float64 {
		d := math.Hypot(float64(x)*scale/15, float64(y)*scale/7)
		bands := []float64{64, 128, 32}
		j := int(d)
		return bands[j] * math.Pow(bands[j+1]/bands[j], d-float64(j))
	}
	for _, xy := range [][2]int{{0, 0}, {15, 0}, {0, 7}, {15, 7}, {5, 3}, {9, 6}} {
		x, y := xy[0], xy[1]
		for c := range 3 {
			got := float64(w[c*128+y*16+x])
			if want := at(x, y); math.Abs(got-want) > 1e-4*want {
				t.Errorf("channel %d, %d, %d: %g, want %g", c, x, y, got, want)
			}
		}
	}
	if got := w[16*7+15]; math.Abs(float64(got)-32) > 1e-3 {
		t.Errorf("highest frequency %g, want about 32", got)
	}
}

// TestLibraryQuantTables checks that every table of the library gives
// weights between 10^-8 and 10^8, as a coded table must, the lowest
// frequency of each DCT the first of its distance bands, and the
// dequantisation matrix of each their reciprocals.
func TestLibraryQuantTables(t *testing.T) {
	for i := range libraryQuantTables {
		e := &quantEncoding{mode: quantLibrary}
		w, err := e.weights(i)
		if err != nil {
			t.Fatalf("table %d: %v", i, err)
		}
		size := 64 * int(quantTableBlocks[i][0]) * int(quantTableBlocks[i][1])
		if len(w) != 3*size {
			t.Fatalf("table %d: %d weights, want %d", i, len(w), 3*size)
		}
		for j, v := range w {
			if !(v >= almostZero && v < 1/almostZero) {
				t.Fatalf("table %d: weight %d is %g", i, j, v)
			}
		}
		if lib := &libraryQuantTables[i]; lib.mode == quantDCT {
			for c := range 3 {
				if w[c*size] != lib.bands.bands[c][0] {
					t.Errorf("table %d, channel %d: lowest frequency %g, want %g", i, c, w[c*size], lib.bands.bands[c][0])
				}
			}
		}
		m, err := e.dequantMatrix(i)
		if err != nil {
			t.Fatal(err)
		}
		for j := range m {
			if m[j] != 1/w[j] {
				t.Fatalf("table %d: dequantisation %d is %g, want 1/%g", i, j, m[j], w[j])
			}
		}
	}
	// The DCT8 table: the first bands of X, Y and B.
	w, _ := (&quantEncoding{}).weights(0)
	if w[0] != 3150 || w[64] != 560 || w[128] != 512 {
		t.Errorf("DCT8 lowest frequencies %g, %g and %g, want 3150, 560 and 512", w[0], w[64], w[128])
	}
}
