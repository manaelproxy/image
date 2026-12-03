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

package av1

import (
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

func TestCos128(t *testing.T) {
	for angle := -256; angle < 512; angle++ {
		want := math.Round(4096 * math.Cos(float64(angle)*math.Pi/128))
		if got := cos128(angle); float64(got) != want {
			t.Errorf("cos128(%d) = %d, want %v", angle, got, want)
		}
		want = math.Round(4096 * math.Sin(float64(angle)*math.Pi/128))
		if got := sin128(angle); float64(got) != want {
			t.Errorf("sin128(%d) = %d, want %v", angle, got, want)
		}
	}
}

// floatInverse1D returns the inverse 1D transform kind of in, of length
// 1 << n, in floating point: sqrt(N / 2) times the orthonormal inverse
// DCT, ADST or identity, which is what Section 7.13.2 approximates in
// integers.
func floatInverse1D(in []int64, kind tx1D, n int) []float64 {
	size := 1 << n
	out := make([]float64, size)
	for k := range out {
		for m, v := range in {
			x := float64(v)
			switch {
			case kind == tx1Identity:
				if m == k {
					out[k] += math.Sqrt(float64(size)/2) * x
				}
			case kind == tx1DCT:
				c := 1.0
				if m == 0 {
					c = 1 / math.Sqrt2
				}
				out[k] += c * x * math.Cos(math.Pi*float64((2*k+1)*m)/float64(2*size))
			case n == 2:
				// The ADST4 is a DST-VII.
				out[k] += 2 * math.Sqrt2 / 3 * x * math.Sin(math.Pi*float64((2*m+1)*(k+1))/9)
			default:
				// The ADST8 and the ADST16 are DST-IVs.
				out[k] += x * math.Sin(math.Pi*float64((2*k+1)*(2*m+1))/float64(4*size))
			}
		}
	}
	return out
}

func TestInverse1DFloat(t *testing.T) {
	const amplitude = 1000
	rnd := rand.New(rand.NewPCG(1, 2))
	for _, kind := range []tx1D{tx1DCT, tx1ADST, tx1Identity} {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			// The constants are rounded to 1 / 4096, and each of the at
			// most n rounded stages a value passes adds up to 1 / 2.
			bound := float64(size*amplitude)/4096 + float64(n)
			for range 200 {
				in := make([]int64, size)
				for i := range in {
					in[i] = int64(rnd.IntN(2*amplitude+1) - amplitude)
				}
				got := slices.Clone(in)
				// A range this wide clamps nothing.
				refInverse1D(got, kind, n, 40)
				want := floatInverse1D(in, kind, n)
				for k := range got {
					if d := math.Abs(float64(got[k]) - want[k]); d > bound {
						t.Fatalf("kind %d, n %d, input %v: output %d is %d, want %.2f within %.2f", kind, n, in, k, got[k], want[k], bound)
					}
				}
			}
		}
	}
}

// TestTranspose1D checks that each refTranspose1D is the
// transpose of the inverse 1D transform: that <inverse(x), y> = <x, forward(y)> up to
// the rounding of each.
func TestTranspose1D(t *testing.T) {
	const amplitude = 1 << 12
	rnd := rand.New(rand.NewPCG(3, 4))
	for _, kind := range []tx1D{tx1DCT, tx1ADST, tx1Identity} {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			for range 50 {
				x := make([]int64, size)
				y := make([]int64, size)
				for i := range x {
					x[i] = int64(rnd.IntN(2*amplitude+1) - amplitude)
					y[i] = int64(rnd.IntN(2*amplitude+1) - amplitude)
				}
				ix, fy := slices.Clone(x), slices.Clone(y)
				refInverse1D(ix, kind, n, 40)
				refTranspose1D(fy, kind, n)
				var a, b float64
				for i := range x {
					a += float64(ix[i]) * float64(y[i])
					b += float64(x[i]) * float64(fy[i])
				}
				if d := math.Abs(a - b); d > float64(size)*amplitude*amplitude/256 {
					t.Fatalf("kind %d, n %d: <inverse(x), y> = %v, <x, forward(y)> = %v", kind, n, a, b)
				}
			}
		}
	}
}

func TestValidTransform(t *testing.T) {
	for _, tc := range []struct {
		txSz txSize
		typ  txType
		want bool
	}{
		{tx4x4, dctDCT, true},
		{tx4x4, hFlipADST, true},
		{tx16x16, flipADSTFlipADST, true},
		{tx16x4, adstFlipADST, true},
		{tx32x32, dctDCT, true},
		{tx32x32, idtx, true},
		{tx32x32, adstADST, false},
		{tx8x32, dctADST, true},
		{tx8x32, adstDCT, false},
		{tx64x64, dctDCT, true},
		{tx64x64, idtx, false},
		{tx64x16, hDCT, true},
		{tx64x16, vDCT, false},
		{txSizes, dctDCT, false},
		{tx4x4, txTypes, false},
	} {
		if got := validTransform(tc.txSz, tc.typ); got != tc.want {
			t.Errorf("validTransform(%d, %d) = %v, want %v", tc.txSz, tc.typ, got, tc.want)
		}
	}
}

// transformDims returns the width and height of txSz, and the number of
// coefficients it codes.
func transformDims(txSz txSize) (w, h, n int) {
	w, h = 1<<txWidthLog2[txSz], 1<<txHeightLog2[txSz]
	return w, h, min(w, 32) * min(h, 32)
}

// roundTripBound is how far inverseTransform(forwardTransform(x)) may be
// from x, for samples below 1 << bitDepth in magnitude: 2 for the
// rounding of the coefficients and of the inverse transform, and 2^-11
// of the largest sample for the small differences between the basis
// functions that the rounding of the constants to 1 / 4096 leaves.
func roundTripBound(bitDepth int) int32 {
	return 2 + (1<<bitDepth-1)>>11
}

// testResiduals returns residual blocks of w by h samples below 1 <<
// bitDepth in magnitude: random ones, and the extremes of a flat block
// and a checkerboard.
func testResiduals(rnd *rand.Rand, w, h, bitDepth int) [][]int32 {
	limit := int32(1)<<bitDepth - 1
	flat := make([]int32, w*h)
	negative := make([]int32, w*h)
	checker := make([]int32, w*h)
	for i := range flat {
		flat[i], negative[i] = limit, -limit
		checker[i] = limit
		if (i/w+i%w)&1 != 0 {
			checker[i] = -limit
		}
	}
	blocks := [][]int32{flat, negative, checker}
	for range 20 {
		b := make([]int32, w*h)
		for i := range b {
			b[i] = rnd.Int32N(2*limit+1) - limit
		}
		blocks = append(blocks, b)
	}
	return blocks
}

// TestTransformRoundTrip checks that forwardTransform followed by
// inverseTransform returns the residual within roundTripBound, for
// every size and type. A 64-point transform codes only the lowest 32
// frequencies, so its residuals are made from 32 by 32 coefficients.
func TestTransformRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(5, 6))
	for txSz := range txSizes {
		w, h, n := transformDims(txSz)
		for typ := range txTypes {
			if !validTransform(txSz, typ) {
				continue
			}
			for _, bitDepth := range []int{8, 10, 12} {
				var blocks [][]int32
				if w == 64 || h == 64 {
					for range 20 {
						coeffs := make([]int32, n)
						for i := range coeffs {
							coeffs[i] = (rnd.Int32N(201) - 100) << (bitDepth - 8)
						}
						b := make([]int32, w*h)
						inverseTransform(b, coeffs, txSz, typ, bitDepth, false)
						blocks = append(blocks, b)
					}
				} else {
					blocks = testResiduals(rnd, w, h, bitDepth)
				}
				coeffs := make([]int32, n)
				got := make([]int32, w*h)
				for _, residual := range blocks {
					forwardTransform(coeffs, residual, txSz, typ, false)
					inverseTransform(got, coeffs, txSz, typ, bitDepth, false)
					bound := roundTripBound(bitDepth)
					for i, v := range got {
						if d := v - residual[i]; d > bound || d < -bound {
							t.Fatalf("size %d, type %d, %d bits: sample %d is %d, want %d within %d", txSz, typ, bitDepth, i, v, residual[i], bound)
						}
					}
				}
			}
		}
	}
}

func TestWHTRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(7, 8))
	for range 1000 {
		for _, shift := range []uint{0, 2} {
			in := make([]int64, 4)
			for i := range in {
				in[i] = rnd.Int64N(1<<17) - 1<<16
			}
			got := slices.Clone(in)
			forwardWHT(got, shift)
			inverseWHT(got, shift)
			if !slices.Equal(got, in) {
				t.Fatalf("shift %d: %v returns as %v", shift, in, got)
			}
		}
	}
}

// TestLosslessRoundTrip checks that the Walsh-Hadamard transform returns
// every residual exactly, as lossless coding needs.
func TestLosslessRoundTrip(t *testing.T) {
	rnd := rand.New(rand.NewPCG(9, 10))
	for _, bitDepth := range []int{8, 10, 12} {
		blocks := testResiduals(rnd, 4, 4, bitDepth)
		for range 1000 {
			blocks = append(blocks, testResiduals(rnd, 4, 4, bitDepth)[3])
		}
		for typ := range txTypes {
			coeffs := make([]int32, 16)
			got := make([]int32, 16)
			for _, residual := range blocks {
				forwardTransform(coeffs, residual, tx4x4, typ, true)
				for _, c := range coeffs {
					// The quantizer of a lossless frame is 4.
					if c%4 != 0 {
						t.Fatalf("coefficients %v of %v are not multiples of 4", coeffs, residual)
					}
				}
				inverseTransform(got, coeffs, tx4x4, typ, bitDepth, true)
				if !slices.Equal(got, residual) {
					t.Fatalf("%d bits, type %d: %v returns as %v", bitDepth, typ, residual, got)
				}
			}
		}
	}
}

// checkNoOverflow checks that inverseTransform gives what the reference
// refInverseTransformOf gives in int32, the arithmetic of the
// specification, and in int64, so that no int32 has overflowed and
// unrolling the transforms has changed nothing.
func checkNoOverflow(t *testing.T, dequant []int32, txSz txSize, typ txType, bitDepth int, lossless bool) {
	t.Helper()
	w, h, _ := transformDims(txSz)
	got := make([]int32, w*h)
	inverseTransform(got, dequant, txSz, typ, bitDepth, lossless)
	want := make([]int32, w*h)
	refInverseTransformOf(want, dequant, txSz, typ, bitDepth, lossless)
	want64 := make([]int64, w*h)
	refInverseTransformOf(want64, dequant, txSz, typ, bitDepth, lossless)
	for i, v := range got {
		if v != want[i] || int64(v) != want64[i] {
			t.Fatalf("size %d, type %d, %d bits, lossless %v: sample %d is %d, want %d in int32 and %d in int64", txSz, typ, bitDepth, lossless, i, v, want[i], want64[i])
		}
	}
}

// TestInverseTransformLimits checks that coefficients at the limits of
// the range that Section 7.12.3 clips them to, and beyond it, overflow
// nothing.
func TestInverseTransformLimits(t *testing.T) {
	rnd := rand.New(rand.NewPCG(11, 12))
	for _, bitDepth := range []int{8, 10, 12} {
		hi, lo := int32(1)<<(7+bitDepth)-1, -int32(1)<<(7+bitDepth)
		for txSz := range txSizes {
			_, _, n := transformDims(txSz)
			tw := min(1<<txWidthLog2[txSz], 32)
			patterns := []func(i int) int32{
				func(int) int32 { return hi },
				func(int) int32 { return lo },
				func(i int) int32 { return [2]int32{hi, lo}[i%tw&1] },
				func(i int) int32 { return [2]int32{hi, lo}[i/tw&1] },
				func(i int) int32 { return [2]int32{hi, lo}[(i/tw+i%tw)&1] },
				func(int) int32 { return [2]int32{hi, lo}[rnd.IntN(2)] },
				func(i int) int32 { return [2]int32{math.MaxInt32, math.MinInt32}[i&1] },
				func(i int) int32 {
					if i == 0 {
						return hi
					}
					return 0
				},
			}
			for typ := range txTypes {
				if !validTransform(txSz, typ) {
					continue
				}
				for _, p := range patterns {
					dequant := make([]int32, n)
					for i := range dequant {
						dequant[i] = p(i)
					}
					checkNoOverflow(t, dequant, txSz, typ, bitDepth, false)
					if txSz == tx4x4 {
						checkNoOverflow(t, dequant, txSz, typ, bitDepth, true)
					}
				}
			}
		}
	}
}

func TestInverseTransformZero(t *testing.T) {
	for txSz := range txSizes {
		w, h, n := transformDims(txSz)
		for typ := range txTypes {
			if !validTransform(txSz, typ) {
				continue
			}
			residual := slices.Repeat([]int32{1}, w*h)
			inverseTransform(residual, make([]int32, n), txSz, typ, 8, false)
			if slices.ContainsFunc(residual, func(v int32) bool { return v != 0 }) {
				t.Errorf("size %d, type %d: zero coefficients give %v", txSz, typ, residual)
			}
		}
	}
}

func TestTransformPanics(t *testing.T) {
	for _, tc := range []struct {
		name string
		f    func()
	}{
		{"invalid type", func() { inverseTransform(make([]int32, 1024), make([]int32, 1024), tx32x32, adstADST, 8, false) }},
		{"lossless 8x8", func() { inverseTransform(make([]int32, 64), make([]int32, 64), tx8x8, dctDCT, 8, true) }},
		{"short residual", func() { inverseTransform(make([]int32, 15), make([]int32, 16), tx4x4, dctDCT, 8, false) }},
		{"forward invalid type", func() { forwardTransform(make([]int32, 1024), make([]int32, 4096), tx64x64, idtx, false) }},
		{"forward short coefficients", func() { forwardTransform(make([]int32, 15), make([]int32, 16), tx4x4, dctDCT, false) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("no panic")
				}
			}()
			tc.f()
		})
	}
}

// BenchmarkInverseTransform measures inverseTransformScratch at each size, on
// the coefficients of a random residual, cycling through the types that
// are valid at the size.
func BenchmarkInverseTransform(b *testing.B) {
	rnd := rand.New(rand.NewPCG(17, 18))
	for txSz := range txSizes {
		w, h, n := transformDims(txSz)
		var types []txType
		for typ := range txTypes {
			if validTransform(txSz, typ) {
				types = append(types, typ)
			}
		}
		coeffs := make([]int32, n)
		forwardTransform(coeffs, testResiduals(rnd, w, h, 8)[3], txSz, dctDCT, false)
		b.Run(fmt.Sprintf("%dx%d", w, h), func(b *testing.B) {
			var x [64 * 64]int64
			residual := make([]int32, w*h)
			i := 0
			for b.Loop() {
				inverseTransformScratch(&x, residual, coeffs, txSz, types[i%len(types)], 8, false)
				i++
			}
		})
	}
}

// TestInverse1DReference checks that inverse1D gives what the reference
// refInverse1D gives, in int32 and in int64, for inputs within the r
// bits that inverseTransform clips them to, at each r it uses and for
// the unit impulses of 2^24 that buildForwardGains transforms at an r
// of 62: random ones, ones at the limits, which make H clamp, small
// ones and impulses. A 64-point DCT has zeros beyond its first 32
// inputs.
func TestInverse1DReference(t *testing.T) {
	rnd := rand.New(rand.NewPCG(13, 14))
	for _, kind := range []tx1D{tx1DCT, tx1ADST, tx1Identity} {
		for n := 2; n <= kind.maxLog2(); n++ {
			size := 1 << n
			inputs := min(size, 32)
			for _, r := range []uint{16, 18, 20, 62} {
				hi := int64(1)<<(r-1) - 1
				lo := -hi - 1
				if r == 62 {
					lo, hi = -1<<24, 1<<24
				}
				var cases [][]int64
				for k := range inputs {
					for _, v := range []int64{lo, hi} {
						impulse := make([]int64, size)
						impulse[k] = v
						cases = append(cases, impulse)
					}
				}
				for range 300 {
					in := make([]int64, size)
					for i := range inputs {
						switch len(cases) % 3 {
						case 0:
							in[i] = lo + rnd.Int64N(hi-lo+1)
						case 1:
							in[i] = [2]int64{lo, hi}[rnd.IntN(2)]
						default:
							in[i] = rnd.Int64N(1025) - 512
						}
					}
					cases = append(cases, in)
				}
				for _, in := range cases {
					var got [64]int64
					copy(got[:], in)
					inverse1D(&got, kind, n, r)
					want := slices.Clone(in)
					refInverse1D(want, kind, n, r)
					if !slices.Equal(got[:size], want) {
						t.Fatalf("kind %d, n %d, r %d, input %v: got %v, want %v", kind, n, r, in, got[:size], want)
					}
					if r > 32 {
						continue
					}
					want32 := make([]int32, size)
					for i, v := range in {
						want32[i] = int32(v)
					}
					refInverse1D(want32, kind, n, r)
					for i, v := range want32 {
						if int64(v) != got[i] {
							t.Fatalf("kind %d, n %d, r %d, input %v: output %d is %d, want %d in int32", kind, n, r, in, i, got[i], v)
						}
					}
				}
			}
		}
	}
}

// TestForwardGainsReference checks that forwardGains, which inverse1D
// computes, holds the gains that the reference refInverse1D gives for
// each output that a transform codes.
func TestForwardGainsReference(t *testing.T) {
	for kind := tx1DCT; kind <= tx1Identity; kind++ {
		for n := 2; n <= kind.maxLog2(); n++ {
			got, want := forwardGains[kind][n], refForwardGains[kind][n]
			if !slices.Equal(got, want[:min(len(want), 32)]) {
				t.Errorf("kind %d, n %d: gains %v, want %v", kind, n, got, want)
			}
		}
	}
}

// TestInverseTransformReference checks inverseTransform against the
// reference refInverseTransformOf for random coefficients at every
// size, type and bit depth, lossless included: small ones, as a coded
// block has, ones up to the limits of step 1f of Section 7.12.3, ones
// over the whole int32 range, which it clips, and blocks where only a
// few are nonzero, so that whole rows are zero.
// TestInverseTransformLimits checks the coefficients at the limits.
func TestInverseTransformReference(t *testing.T) {
	rnd := rand.New(rand.NewPCG(15, 16))
	for _, bitDepth := range []int{8, 10, 12} {
		maxCoeff := int32(1) << (7 + bitDepth)
		values := []func() int32{
			func() int32 { return rnd.Int32N(257) - 128 },
			func() int32 { return rnd.Int32N(2*maxCoeff) - maxCoeff },
			func() int32 { return int32(rnd.Uint32()) },
		}
		for txSz := range txSizes {
			_, _, n := transformDims(txSz)
			for typ := range txTypes {
				if !validTransform(txSz, typ) {
					continue
				}
				for k := range 4 * len(values) {
					value := values[k%len(values)]
					dequant := make([]int32, n)
					if k/len(values)%2 == 0 {
						for i := range dequant {
							dequant[i] = value()
						}
					} else {
						for range 1 + rnd.IntN(4) {
							dequant[rnd.IntN(n)] = value()
						}
					}
					checkNoOverflow(t, dequant, txSz, typ, bitDepth, false)
					if txSz == tx4x4 {
						checkNoOverflow(t, dequant, txSz, typ, bitDepth, true)
					}
				}
			}
		}
	}
}
