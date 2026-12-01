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

package vp8l

import (
	"bytes"
	"fmt"
	"image"
	"slices"
	"testing"

	xvp8l "golang.org/x/image/vp8l"

	"manael.org/x/image/internal/imagetest"
)

// lcg returns a generator of pseudo-random 32-bit values.
func lcg(seed uint32) func() uint32 {
	return func() uint32 {
		seed = seed*1664525 + 1013904223
		return seed
	}
}

// TestChannelArithmetic checks subPixels and average2, which work on the
// four channels at once, against the same arithmetic channel by channel.
func TestChannelArithmetic(t *testing.T) {
	next := lcg(1)
	edges := []uint32{0, 0xffffffff, 0x80808080, 0x7f7f7f7f, 0x01010101, 0xfefefefe, 0x00ff00ff, 0xff00ff00}
	check := func(a, b uint32) {
		want := mapChannels(a, b, func(x, y uint8) uint8 { return x - y })
		if got := subPixels(a, b); got != want {
			t.Fatalf("subPixels(%#08x, %#08x) = %#08x, want %#08x", a, b, got, want)
		}
		want = mapChannels(a, b, func(x, y uint8) uint8 { return uint8((uint16(x) + uint16(y)) / 2) })
		if got := average2(a, b); got != want {
			t.Fatalf("average2(%#08x, %#08x) = %#08x, want %#08x", a, b, got, want)
		}
	}
	for _, a := range edges {
		for _, b := range edges {
			check(a, b)
		}
	}
	for range 1 << 20 {
		check(next(), next())
	}
}

// TestPredictAll checks that predictAll gives every mode the prediction
// of predict.
func TestPredictAll(t *testing.T) {
	const width, height = 9, 7
	next := lcg(2)
	argb := make([]uint32, width*height)
	for i := range argb {
		argb[i] = next()
	}
	var p [numPredictors]uint32
	for y := 1; y < height; y++ {
		for x := 1; x < width; x++ {
			i := y*width + x
			predictAll(argb, width, i, &p)
			for mode, got := range p {
				if want := predict(mode, argb, width, i); got != want {
					t.Errorf("(%d, %d) mode %d: predictAll gives %#08x, predict %#08x", x, y, mode, got, want)
				}
			}
		}
	}
}

// TestMultiplierEstimate checks the least-squares estimate, including on
// the largest block, 512 × 512, of the largest magnitudes, whose sums do
// not fit in 32 bits.
func TestMultiplierEstimate(t *testing.T) {
	const n = 1 << (2 * maxSizeBits)
	fill := func(v int8) []int8 {
		s := make([]int8, n)
		for i := range s {
			s[i] = v
		}
		return s
	}
	for _, c := range []struct {
		name   string
		xs, ys []int8
		want   int
	}{
		{"zero", []int8{0, 0}, []int8{5, -3}, 0},
		{"equal", []int8{10, -20, 30}, []int8{10, -20, 30}, 32},
		{"half", []int8{40, -20}, []int8{20, -10}, 16},
		{"negative", []int8{40, -20}, []int8{-20, 10}, -16},
		{"128x128-64", fill(64)[:128*128], fill(64)[:128*128], 32},
		{"largest-equal", fill(-128), fill(-128), 32},
		{"largest-opposite", fill(-128), fill(127), -32},
	} {
		if got := multiplierEstimate(c.xs, c.ys); got != c.want {
			t.Errorf("%s: multiplierEstimate = %d, want %d", c.name, got, c.want)
		}
	}
}

// TestTransformCombinations writes an image with and without subtract
// green, and with the predictor and color transforms at each block size
// or left out, and checks that both decoders reproduce it. The image is
// not a multiple of any block size.
func TestTransformCombinations(t *testing.T) {
	var m image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" {
			m = c.Image.(*image.RGBA).SubImage(image.Rect(0, 0, 67, 45))
		}
	}
	b := m.Bounds()
	width, height := b.Dx(), b.Dy()
	src := toARGB(m)
	// Each size of either transform, with the other left out and at the
	// smallest size, and the two left out together.
	type sizes struct{ predictor, color int }
	combinations := []sizes{{0, 0}}
	for sb := minSizeBits; sb <= maxSizeBits; sb++ {
		combinations = append(combinations, sizes{sb, 0}, sizes{sb, minSizeBits}, sizes{0, sb}, sizes{minSizeBits, sb})
	}
	for _, sg := range []bool{false, true} {
		for _, c := range combinations {
			pb, cb := c.predictor, c.color
			t.Run(fmt.Sprintf("sg%v-pred%d-color%d", sg, pb, cb), func(t *testing.T) {
				work := slices.Clone(src)
				plan := transformPlan{subtractGreen: sg}
				if sg {
					subtractGreen(work)
				}
				if pb >= minSizeBits {
					plan.predictorBits = pb
					plan.predictors, _ = choosePredictors(work, width, height, pb)
					applyPredictor(work, width, height, pb, plan.predictors)
				}
				if cb >= minSizeBits {
					plan.colorBits = cb
					plan.elements, _ = chooseColorTransform(work, width, height, cb)
				}
				w := &bitWriter{}
				w.writeBits(signature, 8)
				w.writeBits(uint32(width-1), 14)
				w.writeBits(uint32(height-1), 14)
				w.writeBits(0, 1)
				w.writeBits(0, 3)
				writeTransformedStream(w, slices.Clone(src), width, height, plan)
				data := w.bytes()

				got, err := Decode(data)
				if err != nil {
					t.Fatalf("Decode: %v", err)
				}
				if d, err := imagetest.Compare(got, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Fatalf("Decode: %v %v", d, err)
				}
				ctl, err := xvp8l.Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("golang.org/x/image/vp8l: %v", err)
				}
				if d, err := imagetest.Compare(ctl, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Fatalf("golang.org/x/image/vp8l: %v %v", d, err)
				}
			})
		}
	}
}
