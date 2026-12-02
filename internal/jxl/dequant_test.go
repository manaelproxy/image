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
	"math/rand/v2"
	"testing"
)

// TestBias checks the biases of the dequantisation: 0 is kept, ±1 take
// the bias of the channel, and any other value moves towards 0 by the
// numerator divided by it.
func TestBias(t *testing.T) {
	dq := &dequantizer{biases: [4]float32{0.9, 0.8, 0.7, 0.5}}
	for _, tc := range []struct {
		c    int
		q    int32
		want float32
	}{
		{0, 0, 0}, {0, 1, 0.9}, {1, 1, 0.8}, {2, -1, -0.7},
		{1, 2, 1.75}, {1, -2, -1.75}, {2, 5, 4.9}, {0, -100, -99.995},
	} {
		if got := dq.bias(tc.c, tc.q); math.Abs(float64(got-tc.want)) > 1e-6 {
			t.Errorf("bias(%d, %d) = %g, want %g", tc.c, tc.q, got, tc.want)
		}
	}
}

// TestDequantize dequantises the coefficients of a DCT16 with the
// library's table, a global scale and X and B scales of their own, and
// checks each against the product of its bias, its weight and the scales,
// with X and B adding Y times their ratios; and those of a channel that
// does not code the varblock, which are 0 but for that of Y.
func TestDequantize(t *testing.T) {
	var tables [numQuantTables]quantEncoding
	dq := &dequantizer{invGlobalScale: 2, xMul: 0.8, bMul: 1.25, biases: defaultQuantBiases, tables: &tables}
	v := Varblock{Type: DCT16, Quant: 4}
	const size = 256
	var q [3][]int32
	for c := range q {
		q[c] = make([]int32, size)
		for k := range q[c] {
			q[c][k] = int32((k*7+c*3)%9) - 4
		}
	}
	w, err := libraryQuantTables[4].weights(4)
	if err != nil {
		t.Fatal(err)
	}
	var out [3][]float32
	for c := range out {
		out[c] = make([]float32, size)
	}
	if err := dq.dequantize(v, q, 0.5, -0.25, &out); err != nil {
		t.Fatal(err)
	}
	muls := [3]float64{2.0 / 4 * 0.8, 2.0 / 4, 2.0 / 4 * 1.25}
	ratios := [3]float64{0.5, 0, -0.25}
	for k := range size {
		y := float64(dq.bias(1, q[1][k])) / float64(w[size+k]) * muls[1]
		for c := range 3 {
			want := float64(dq.bias(c, q[c][k]))/float64(w[c*size+k])*muls[c] + ratios[c]*y
			if c == 1 {
				want = y
			}
			if got := float64(out[c][k]); math.Abs(got-want) > 1e-6*max(1, math.Abs(want)) {
				t.Fatalf("channel %d, coefficient %d: %g, want %g", c, k, got, want)
			}
		}
	}

	// Without X: only Y times its ratio.
	q[0] = nil
	if err := dq.dequantize(v, q, 0.5, -0.25, &out); err != nil {
		t.Fatal(err)
	}
	for k := range size {
		if want := 0.5 * out[1][k]; math.Abs(float64(out[0][k]-want)) > 1e-6 {
			t.Fatalf("X of a varblock it does not code, coefficient %d: %g, want %g", k, out[0][k], want)
		}
	}
}

// TestLFBases checks the factors of the lowest frequencies against those
// of libjxl's DCTResampleScales in lib/jxl/dct_scales.h, of which they
// are the formula: the value for a frequency divided by that of the DCT
// whose first coefficient is the mean.
func TestLFBases(t *testing.T) {
	for _, tc := range []struct {
		n, f int
		want float64
	}{
		{1, 0, 1},
		{2, 1, 1.108937353592731823},
		{4, 1, 1.025760096781116015},
		{4, 3, 1.270559368765487251},
		{8, 7, 1.3944898413647777},
		{16, 1, 1.0015830492062623},
		{32, 1, 1.0003954307206069},
	} {
		b := lfBasis(tc.n)
		for j := range tc.n {
			dct := 1 / float64(tc.n)
			if tc.f > 0 {
				dct = math.Sqrt2 / float64(tc.n) * math.Cos(float64((2*j+1)*tc.f)*math.Pi/float64(2*tc.n))
			}
			if math.Abs(dct) < 1e-3 {
				continue
			}
			if got := float64(b[tc.f*tc.n+j]) / dct; math.Abs(got-tc.want) > 1e-5 {
				t.Errorf("side %d, frequency %d, block %d: factor %g, want %g", tc.n, tc.f, j, got, tc.want)
			}
		}
	}
}

// TestLowestFrequencies checks, for each DCT of more than one block, that
// the inverse DCT of the lowest frequencies that lowestFrequencies
// derives from random LF samples, every other coefficient 0, has the
// samples as the means of its blocks.
func TestLowestFrequencies(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	for tt := range numTransformTypes {
		bw, bh := tt.Blocks()
		if bw*bh == 1 {
			continue
		}
		t.Run(transformNames[tt], func(t *testing.T) {
			const stride = 40
			lf := make([]float32, stride*bh)
			for i := range lf {
				lf[i] = rng.Float32()*2 - 1
			}
			rows, cols := 8*bh, 8*bw
			c := make([]float32, rows*cols)
			lowestFrequencies(tt, lf, stride, c)
			for i, v := range c {
				if a, b := i/max(cols, rows), i%max(cols, rows); (a >= min(bw, bh) || b >= max(bw, bh)) && v != 0 {
					t.Fatalf("coefficient %d, %d is %g, not a lowest frequency", a, b, v)
				}
			}
			out := make([]float32, rows*cols)
			idct2D(c, rows, cols, out, cols, make([]float32, idctScratch(rows, cols)))
			for by := range bh {
				for bx := range bw {
					var mean float64
					for y := range 8 {
						for x := range 8 {
							mean += float64(out[(8*by+y)*cols+8*bx+x]) / 64
						}
					}
					if want := float64(lf[by*stride+bx]); math.Abs(mean-want) > 1e-4 {
						t.Fatalf("block %d, %d: mean %g, want %g", bx, by, mean, want)
					}
				}
			}
		})
	}

	// A varblock of one block takes its sample.
	c := make([]float32, 64)
	lowestFrequencies(AFV2, []float32{0.25}, 1, c)
	if c[0] != 0.25 {
		t.Errorf("AFV2: lowest frequency %g, want 0.25", c[0])
	}
}
