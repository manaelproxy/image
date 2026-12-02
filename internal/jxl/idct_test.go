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

// dctBasis returns the value at pixel i of the basis function of
// frequency k of the inverse DCT of n samples whose first coefficient is
// their mean: cos((2i + 1)kπ / 2n), times √2 for k > 0.
func dctBasis(n, k, i int) float64 {
	v := math.Cos(float64(2*i+1) * float64(k) * math.Pi / float64(2*n))
	if k > 0 {
		v *= math.Sqrt2
	}
	return v
}

// TestIDCT1D checks the inverse DCT of every size against the direct
// evaluation of its sum, on each basis vector and on random
// coefficients.
func TestIDCT1D(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	s := make([]float32, 2*maxDCTSize)
	for n := 1; n <= maxDCTSize; n *= 2 {
		inputs := [][]float32{}
		for k := range n {
			v := make([]float32, n)
			v[k] = 1
			inputs = append(inputs, v)
		}
		v := make([]float32, n)
		for k := range v {
			v[k] = rng.Float32()*2 - 1
		}
		inputs = append(inputs, v)
		for _, in := range inputs {
			got := append([]float32(nil), in...)
			idct1D(got, s)
			for i := range n {
				var want float64
				for k, c := range in {
					want += float64(c) * dctBasis(n, k, i)
				}
				if d := math.Abs(float64(got[i]) - want); d > 2e-5*math.Sqrt(float64(n)) {
					t.Fatalf("size %d, coefficients %v: pixel %d is %g, want %g", n, in[:min(n, 8)], i, got[i], want)
				}
			}
		}
	}
}

// varblockSizes are the sizes in pixels, rows and columns, of the
// varblocks of each DCT type.
func varblockSizes() [][2]int {
	var sizes [][2]int
	for t := range numTransformTypes {
		switch t {
		case Identity, DCT2, DCT4, DCT4x8, DCT8x4, AFV0, AFV1, AFV2, AFV3:
			continue
		}
		bx, by := t.Blocks()
		sizes = append(sizes, [2]int{8 * by, 8 * bx})
	}
	return sizes
}

// TestIDCT2D checks the inverse DCT of each size of varblock, square and
// rectangular, on random coefficients, against the direct evaluation of
// the sum of the products of the basis functions across and down, at
// every pixel up to 32 × 32 and at 256 random pixels of larger sizes:
// the coefficient at row a and column b of the matrix is of frequency a
// across and b down for a varblock as tall as wide or taller, and of a
// down and b across for a wider one.
func TestIDCT2D(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, size := range varblockSizes() {
		rows, cols := size[0], size[1]
		t.Run(fmt.Sprintf("%dx%d", rows, cols), func(t *testing.T) {
			small, large := min(rows, cols), max(rows, cols)
			c := make([]float32, rows*cols)
			for i := range c {
				// Coefficients that fall with the frequency, as they do in
				// an image, so that the pixels stay of the same magnitude.
				a, b := i/large, i%large
				c[i] = (rng.Float32()*2 - 1) / float32(1+a+b)
			}
			out := make([]float32, rows*cols)
			s := make([]float32, idctScratch(rows, cols))
			idct2D(append([]float32(nil), c...), rows, cols, out, cols, s)
			pixels := rows * cols
			if pixels > 32*32 {
				pixels = 256
			}
			for n := range pixels {
				r, q := n/cols, n%cols
				if pixels != rows*cols {
					r, q = rng.IntN(rows), rng.IntN(cols)
				}
				var want float64
				for a := range small {
					for b := range large {
						u, v := a, b // across, down
						if rows < cols {
							u, v = b, a
						}
						want += float64(c[a*large+b]) * dctBasis(cols, u, q) * dctBasis(rows, v, r)
					}
				}
				if d := math.Abs(float64(out[r*cols+q]) - want); d > 1e-4 {
					t.Fatalf("pixel %d, %d: %g, want %g", q, r, out[r*cols+q], want)
				}
			}
		})
	}
}

// basis4 returns the value at row r and column q of the basis function
// of the inverse DCT of 4 × 4 coefficients whose row a and column b are
// the frequencies across and down, as the coefficients of a square
// transform lie.
func basis4(a, b, r, q int) float64 { return dctBasis(4, a, q) * dctBasis(4, b, r) }

// basis48 returns the value at row r and column q of the basis function
// of the inverse DCT of 4 rows and 8 columns of the coefficient at row a,
// the frequency down, and column b, across; or, if tall, of 8 rows and 4
// columns of the coefficient at row a, across, and column b, down.
func basis48(a, b, r, q int, tall bool) float64 {
	if tall {
		return dctBasis(4, a, q) * dctBasis(8, b, r)
	}
	return dctBasis(4, a, r) * dctBasis(8, b, q)
}

// smallTransform evaluates directly the pixels of a varblock of an 8 × 8
// transform other than the DCT from its coefficients c, each term of
// each part of the block as the transform defines it, with the lowest
// frequencies of the parts as subDCs and the AFV transform give them.
func smallTransform(tt TransformType, c []float32) [64]float64 {
	var p [64]float64
	at := func(i int) float64 { return float64(c[i]) }
	dcs := [4]float64{
		at(0) + at(1) + at(8) + at(9),
		at(0) + at(1) - at(8) - at(9),
		at(0) - at(1) + at(8) - at(9),
		at(0) - at(1) - at(8) + at(9),
	}
	switch tt {
	case Identity:
		// Each part: the pixel at 1, 1 is the mean less a sixteenth of the
		// differences, and every other pixel adds its difference to it,
		// that at 0, 0 the difference at 1, 1.
		for y := range 2 {
			for x := range 2 {
				diff := func(iy, ix int) float64 { return at((y+2*iy)*8 + x + 2*ix) }
				var sum float64
				for i := 1; i < 16; i++ {
					sum += diff(i/4, i%4)
				}
				mid := dcs[2*y+x] - sum/16
				for iy := range 4 {
					for ix := range 4 {
						v := mid + diff(iy, ix)
						switch {
						case iy == 1 && ix == 1:
							v = mid
						case iy == 0 && ix == 0:
							v = mid + diff(1, 1)
						}
						p[(4*y+iy)*8+4*x+ix] = v
					}
				}
			}
		}
	case DCT2:
		// Three levels of Haar transforms: pixel r, q sums each
		// coefficient of each level with the signs of the bits of r and q
		// at that level.
		for r := range 8 {
			for q := range 8 {
				v := at(0)
				for l := range 3 {
					h := 1 << l // the size of the quadrants of the level
					sy, sx := r>>(2-l), q>>(2-l)
					py, px := sy>>1, sx>>1 // the position in the quadrant
					sign := func(b int) float64 { return float64(1 - 2*b) }
					v += at(py*8+h+px) * sign(sy&1) // across
					v += at((py+h)*8+px) * sign(sx&1)
					v += at((py+h)*8+h+px) * sign(sy&1) * sign(sx&1)
				}
				p[r*8+q] = v
			}
		}
	case DCT4:
		for y := range 2 {
			for x := range 2 {
				for r := range 4 {
					for q := range 4 {
						v := dcs[2*y+x]
						for i := 1; i < 16; i++ {
							a, b := i/4, i%4
							v += at((y+2*a)*8+x+2*b) * basis4(a, b, r, q)
						}
						p[(4*y+r)*8+4*x+q] = v
					}
				}
			}
		}
	case DCT4x8, DCT8x4:
		tall := tt == DCT8x4
		for i := range 2 {
			dc := at(0) + at(8)
			if i == 1 {
				dc = at(0) - at(8)
			}
			for r := range 8 {
				for q := range 8 {
					pr, pq := r, q-4*i // the pixel in the half
					if !tall {
						pr, pq = r-4*i, q
					}
					if pr < 0 || pq < 0 || pr >= 4 && !tall || pq >= 4 && tall {
						continue
					}
					v := dc
					for k := 1; k < 32; k++ {
						a, b := k/8, k%8
						v += at((i+2*a)*8+b) * basis48(a, b, pr, pq, tall)
					}
					p[r*8+q] = v
				}
			}
		}
	default: // AFV0 to AFV3
		ax, ay := int(tt-AFV0)&1, int(tt-AFV0)/2
		for r := range 8 {
			for q := range 8 {
				inCorner, in4 := r/4 == ay && q/4 == ax, r/4 == ay
				var v float64
				switch {
				case inCorner:
					// Mirrored for the corner of the kind to be at 0, 0.
					sr, sq := r%4, q%4
					if ay == 1 {
						sr = 3 - sr
					}
					if ax == 1 {
						sq = 3 - sq
					}
					v = (at(0) + at(8) + at(1)) * 4 * float64(afvBasis[0][sr*4+sq])
					for i := 1; i < 16; i++ {
						v += at(i/4*16+i%4*2) * float64(afvBasis[i][sr*4+sq])
					}
				case in4:
					v = at(0) + at(8) - at(1)
					for i := 1; i < 16; i++ {
						v += at(i/4*16+i%4*2+1) * basis4(i/4, i%4, r%4, q%4)
					}
				default:
					v = at(0) - at(8)
					for k := 1; k < 32; k++ {
						v += at((1+2*(k/8))*8+k%8) * basis48(k/8, k%8, r%4, q, false)
					}
				}
				p[r*8+q] = v
			}
		}
	}
	return p
}

// transformNames are the names of the transform types, for the names of
// tests.
var transformNames = [numTransformTypes]string{
	"DCT8", "Identity", "DCT2", "DCT4", "DCT16", "DCT32", "DCT16x8", "DCT8x16", "DCT32x8",
	"DCT8x32", "DCT32x16", "DCT16x32", "DCT4x8", "DCT8x4", "AFV0", "AFV1", "AFV2", "AFV3",
	"DCT64", "DCT64x32", "DCT32x64", "DCT128", "DCT128x64", "DCT64x128", "DCT256",
	"DCT256x128", "DCT128x256",
}

// TestSmallTransforms checks the transforms of 8 × 8 blocks other than
// the DCT, on each coefficient alone and on random coefficients, against
// the direct evaluation of smallTransform, and that the mean of the
// pixels of each is its lowest frequency, as it is of a DCT.
func TestSmallTransforms(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	s := make([]float32, idctScratch(8, 8))
	for _, tt := range []TransformType{Identity, DCT2, DCT4, DCT4x8, DCT8x4, AFV0, AFV1, AFV2, AFV3} {
		t.Run(transformNames[tt], func(t *testing.T) {
			var inputs [][]float32
			for k := range 64 {
				c := make([]float32, 64)
				c[k] = 1
				inputs = append(inputs, c)
			}
			for range 4 {
				c := make([]float32, 64)
				for k := range c {
					c[k] = rng.Float32()*2 - 1
				}
				inputs = append(inputs, c)
			}
			for _, c := range inputs {
				want := smallTransform(tt, c)
				out := make([]float32, 8*9)
				transformToPixels(tt, append([]float32(nil), c...), out, 9, s)
				var mean float64
				for i, w := range want {
					got := out[i/8*9+i%8]
					if math.Abs(float64(got)-w) > 1e-5 {
						t.Fatalf("coefficients %v: pixel %d, %d is %g, want %g", c[:16], i%8, i/8, got, w)
					}
					mean += float64(got) / 64
				}
				if math.Abs(mean-float64(c[0])) > 1e-5 {
					t.Fatalf("coefficients %v: mean %g, want %g", c[:16], mean, c[0])
				}
				for y := range 8 {
					if out[y*9+8] != 0 {
						t.Fatalf("pixel written past the block on row %d", y)
					}
				}
			}
		})
	}
}

// TestAFVBasis checks that the basis of the corner of an AFV block is
// orthonormal and that its first function is flat.
func TestAFVBasis(t *testing.T) {
	for j := range afvBasis {
		for k := range afvBasis {
			var dot float64
			for i := range 16 {
				dot += float64(afvBasis[j][i]) * float64(afvBasis[k][i])
			}
			want := 0.0
			if j == k {
				want = 1
			}
			if math.Abs(dot-want) > 1e-6 {
				t.Errorf("functions %d and %d: product %g, want %g", j, k, dot, want)
			}
		}
	}
	for i, v := range afvBasis[0] {
		if v != 0.25 {
			t.Errorf("first function at %d is %g, want 0.25", i, v)
		}
	}
}
