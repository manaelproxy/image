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
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// dctTypes are the DCT varblocks of every size, from DCT8 to DCT256x128.
var dctTypes = []TransformType{
	DCT8, DCT16, DCT32, DCT16x8, DCT8x16, DCT32x8, DCT8x32, DCT32x16, DCT16x32,
	DCT64, DCT64x32, DCT32x64, DCT128, DCT128x64, DCT64x128, DCT256, DCT256x128, DCT128x256,
}

// TestFDCT1D compares fdct1D with the sums that it computes, in float64,
// for every size from 1 to maxDCTSize.
func TestFDCT1D(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for n := 1; n <= maxDCTSize; n *= 2 {
		v := make([]float32, n)
		for i := range v {
			v[i] = rng.Float32()*2 - 1
		}
		got := append([]float32(nil), v...)
		fdct1D(got, make([]float32, 2*n))
		for k := range n {
			var want float64
			for i, x := range v {
				f := 1 / float64(n)
				if k > 0 {
					f = math.Sqrt2 / float64(n) * math.Cos(float64((2*i+1)*k)*math.Pi/float64(2*n))
				}
				want += float64(x) * f
			}
			if d := math.Abs(float64(got[k]) - want); d > 1e-5 {
				t.Errorf("size %d: coefficient %d is %g, want %g", n, k, got[k], want)
			}
		}
	}
}

// TestForwardDCT checks that idct2D inverts forwardDCT for every DCT
// varblock, from blocks inside a plane and past its edges, whose pixels
// repeat the last column and row, that the first coefficient is the mean
// of the pixels.
func TestForwardDCT(t *testing.T) {
	p := randomXYB(300, 260, 3)[1]
	for _, tt := range dctTypes {
		bw, bh := tt.Blocks()
		rows, cols := 8*bh, 8*bw
		for _, at := range [][2]int{{0, 0}, {280, 248}} {
			t.Run(fmt.Sprintf("type %d at %d, %d", tt, at[0], at[1]), func(t *testing.T) {
				c := make([]float32, rows*cols)
				forwardDCT(&p, at[0], at[1], rows, cols, c, make([]float32, fdctScratch(rows, cols)))
				px := make([]float32, rows*cols)
				coeffs := append([]float32(nil), c...)
				idct2D(coeffs, rows, cols, px, cols, make([]float32, idctScratch(rows, cols)))
				var mean float64
				for y := range rows {
					for x := range cols {
						want := p.Pix[min(at[1]+y, p.Height-1)*p.Width+min(at[0]+x, p.Width-1)]
						mean += float64(want)
						if d := math.Abs(float64(px[y*cols+x] - want)); d > 1e-5 {
							t.Fatalf("pixel %d, %d is %g, want %g", x, y, px[y*cols+x], want)
						}
					}
				}
				mean /= float64(rows * cols)
				if d := math.Abs(float64(c[0]) - mean); d > 1e-6 {
					t.Errorf("first coefficient %g, mean %g", c[0], mean)
				}
			})
		}
	}
}

// TestLowestFrequenciesToLF checks, for every DCT varblock, that
// lowestFrequencies derives from the LF samples of lowestFrequenciesToLF
// the lowest frequencies that they were taken from, and that the samples
// are the means of the blocks of the image that the lowest frequencies
// alone give, within the rounding of float32, which grows with the
// samples.
func TestLowestFrequenciesToLF(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, tt := range dctTypes {
		bw, bh := tt.Blocks()
		rows, cols := 8*bh, 8*bw
		small, large := min(bw, bh), max(bw, bh)
		c := make([]float32, rows*cols)
		for k := range c {
			if k/(8*large) < small && k%(8*large) < large {
				c[k] = rng.Float32()*2 - 1
			}
		}
		lf := make([]float32, bw*bh)
		lowestFrequenciesToLF(tt, c, lf, bw)

		got := make([]float32, rows*cols)
		lowestFrequencies(tt, lf, bw, got)
		px := make([]float32, rows*cols)
		idct2D(append([]float32(nil), c...), rows, cols, px, cols, make([]float32, idctScratch(rows, cols)))
		for k := range c {
			if d := math.Abs(float64(got[k] - c[k])); d > 1e-5 {
				t.Errorf("type %d: lowest frequency %d is %g, want %g", tt, k, got[k], c[k])
			}
		}
		for by := range bh {
			for bx := range bw {
				var mean float64
				for y := range 8 {
					for x := range 8 {
						mean += float64(px[(8*by+y)*cols+8*bx+x]) / 64
					}
				}
				if d := math.Abs(float64(lf[by*bw+bx]) - mean); d > 1e-4*max(1, math.Abs(mean)) {
					t.Errorf("type %d: LF sample of block %d, %d is %g, the mean is %g", tt, bx, by, lf[by*bw+bx], mean)
				}
			}
		}
	}
}
