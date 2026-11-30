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

// forwardTestResiduals returns residual blocks of w by h samples for
// comparing forwardTransform with the reference: those of
// testResiduals at each bit depth, and random ones over the whole range
// of an int32, which forwardTransform clips to maxForwardInput.
func forwardTestResiduals(rnd *rand.Rand, w, h int) [][]int32 {
	var blocks [][]int32
	for _, bitDepth := range []int{8, 10, 12} {
		blocks = append(blocks, testResiduals(rnd, w, h, bitDepth)...)
	}
	for _, limit := range []int64{maxForwardInput, math.MaxInt32} {
		for range 5 {
			b := make([]int32, w*h)
			for i := range b {
				b[i] = int32(rnd.Int64N(2*limit+1) - limit)
			}
			blocks = append(blocks, b)
		}
	}
	return blocks
}

// TestForwardTransformReference checks that forwardTransform gives the
// coefficients of the reference forward transform for every size and
// type, and losslessly for TX_4X4.
func TestForwardTransformReference(t *testing.T) {
	rnd := rand.New(rand.NewPCG(11, 12))
	for txSz := range txSizes {
		w, h, n := transformDims(txSz)
		blocks := forwardTestResiduals(rnd, w, h)
		for typ := range txTypes {
			if !validTransform(txSz, typ) {
				continue
			}
			for _, lossless := range []bool{false, true} {
				if lossless && txSz != tx4x4 {
					continue
				}
				got, want := make([]int32, n), make([]int32, n)
				for _, residual := range blocks {
					forwardTransform(got, residual, txSz, typ, lossless)
					refForwardTransform(want, residual, txSz, typ, lossless)
					if !slices.Equal(got, want) {
						t.Fatalf("size %d, type %d, lossless %v: %v transforms to %v, want %v", txSz, typ, lossless, residual, got, want)
					}
				}
			}
		}
	}
}

// BenchmarkForwardTransform measures forwardTransform at each size, over
// the transform types valid there in turn, on residuals of 8-bit video.
func BenchmarkForwardTransform(b *testing.B) {
	rnd := rand.New(rand.NewPCG(13, 14))
	for txSz := range txSizes {
		w, h, n := transformDims(txSz)
		var types []txType
		for typ := range txTypes {
			if validTransform(txSz, typ) {
				types = append(types, typ)
			}
		}
		residual := testResiduals(rnd, w, h, 8)[3]
		b.Run(fmt.Sprintf("%dx%d", w, h), func(b *testing.B) {
			var x [64 * 64]int64
			coeffs := make([]int32, n)
			i := 0
			for b.Loop() {
				forwardTransformScratch(&x, coeffs, residual, txSz, types[i%len(types)], false)
				i++
			}
		})
	}
}
