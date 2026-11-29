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
	"math"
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

func TestLog2Count(t *testing.T) {
	tab := log2Table()
	for _, x := range []uint32{1, 2, 3, log2TableSize - 1, log2TableSize, log2TableSize + 1, 12345, 1<<20 - 1, 1 << 20, 1<<28 + 12345, math.MaxUint32} {
		got, want := log2Count(tab, x), math.Log2(float64(x))
		if d := want - got; d < 0 || d > 1e-3 {
			t.Errorf("log2Count(%d) = %v, want %v", x, got, want)
		}
	}
}

func TestEntropyBits(t *testing.T) {
	for _, c := range []struct {
		h    []uint32
		want float64
	}{
		{nil, 0},
		{[]uint32{0, 0}, 0},
		{[]uint32{0, 7, 0}, 0},
		{[]uint32{1, 1, 1, 1}, 8},
		{[]uint32{2, 1, 1}, 6},
		{[]uint32{3, 1}, 4*2 - 3*math.Log2(3)},
	} {
		if got := entropyBits(c.h); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("entropyBits(%v) = %v, want %v", c.h, got, c.want)
		}
	}
	// A histogram of one value takes exactly no bits, however large its
	// count, so that a constant channel ties with leaving it alone.
	for _, n := range []uint32{1, 3, log2TableSize + 7, 1<<20 + 3, 1<<28 - 1} {
		h := make([]uint32, 256)
		h[0x7b] = n
		if got := entropyBits(h); got != 0 {
			t.Errorf("entropyBits of %d copies of one value = %v, want 0", n, got)
		}
	}
}

// TestSymbolModel checks that a model counts on from its prior and leaves
// the prior out of its estimate.
func TestSymbolModel(t *testing.T) {
	tab := log2Table()
	m := newSymbolModel(residualPrior())
	if m.counts[0] != 1<<priorBits || m.counts[1] != 1<<(priorBits-1) || m.counts[0xff] != 1<<(priorBits-1) || m.counts[0x80] != 1 {
		t.Fatalf("prior: %v", m.counts)
	}
	for _, v := range []int{5, 5, 5, 9} {
		m.add(tab, v)
	}
	if want := math.Log2(float64(1 + 3)); m.log2[5] != want {
		t.Errorf("log2[5] = %v, want %v", m.log2[5], want)
	}
	if got, want := m.bits(), entropyBits([]uint32{3, 1}); math.Abs(got-want) > 1e-9 {
		t.Errorf("bits() = %v, want %v", got, want)
	}
}

// TestSearchSizes checks the order of the search, where it stops, and how
// it breaks ties.
func TestSearchSizes(t *testing.T) {
	all := sizeRange{minSizeBits, maxSizeBits}
	for _, c := range []struct {
		name     string
		r        sizeRange
		none     float64
		bits     map[int]float64
		want     int
		wantBits float64
		tried    []int
	}{
		{"smallest", all, 100, map[int]float64{2: 50, 3: 60}, 2, 50, []int{2, 3}},
		{"middle", all, 100, map[int]float64{2: 50, 3: 40, 4: 30, 5: 35}, 4, 30, []int{2, 3, 4, 5}},
		{"ties-to-larger", all, 100, map[int]float64{2: 50, 3: 50, 4: 50, 5: 51}, 4, 50, []int{2, 3, 4, 5}},
		{"ties-then-lower", all, 100, map[int]float64{2: 50, 3: 50, 4: 20, 5: 20, 6: 20, 7: 20, 8: 20, 9: 20}, 9, 20, []int{2, 3, 4, 5, 6, 7, 8, 9}},
		{"none-wins", all, 10, map[int]float64{2: 50, 3: 40, 4: 30, 5: 20, 6: 15, 7: 12, 8: 11, 9: 10}, 0, 10, []int{2, 3, 4, 5, 6, 7, 8, 9}},
		{"late-start", all, 30, map[int]float64{2: 50, 3: 40, 4: 25, 5: 26}, 4, 25, []int{2, 3, 4, 5}},
		{"range", sizeRange{3, 4}, 100, map[int]float64{3: 50, 4: 40}, 4, 40, []int{3, 4}},
		{"empty", sizeRange{}, 100, nil, 0, 100, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var tried []int
			got, v, bits := searchSizes(c.r, c.none, func(sb int) (int, float64) {
				tried = append(tried, sb)
				return sb * 10, c.bits[sb]
			})
			if got != c.want || bits != c.wantBits || got != 0 && v != got*10 || !slices.Equal(tried, c.tried) {
				t.Errorf("searchSizes = (%d, %d, %v) after trying %v, want (%d, %v) after %v", got, v, bits, tried, c.want, c.wantBits, c.tried)
			}
		})
	}
}

func TestAllSizes(t *testing.T) {
	for _, c := range []struct {
		width, height, hi int
	}{
		{1, 1, minSizeBits},
		{4, 4, 2},
		{5, 1, 3},
		{256, 64, 8},
		{257, 64, 9},
		{MaxDimension, 3, maxSizeBits},
	} {
		if got := allSizes(c.width, c.height); got != (sizeRange{minSizeBits, c.hi}) {
			t.Errorf("allSizes(%d, %d) = %v, want hi %d", c.width, c.height, got, c.hi)
		}
	}
}

// TestPlanTransforms checks choices that follow from the estimate for
// images whose best transforms are known.
func TestPlanTransforms(t *testing.T) {
	const width, height = 48, 40
	fill := func(f func(x, y int) uint32) []uint32 {
		argb := make([]uint32, width*height)
		for y := range height {
			for x := range width {
				argb[y*width+x] = f(x, y)
			}
		}
		return argb
	}
	next := lcg(3)
	for _, c := range []struct {
		name string
		argb []uint32
		want func(transformPlan) bool
	}{
		// A single colour takes no bits as it is.
		{"solid", fill(func(x, y int) uint32 { return 0xff336699 }),
			func(p transformPlan) bool { return p.predictorBits == 0 && p.colorBits == 0 }},
		// Every row is the same ramp, which mode 2, T, predicts exactly at
		// every block size, so the largest size wins the tie.
		{"rows", fill(func(x, y int) uint32 { return argbOf(0xff, uint8(3*x), uint8(5*x), uint8(7*x)) }),
			func(p transformPlan) bool {
				return p.predictorBits == allSizes(width, height).hi && len(p.predictors) == 1 && green(p.predictors[0]) == 2
			}},
		// Subtract green leaves nothing in red and blue for the color
		// transform to remove.
		{"gray", fill(func(x, y int) uint32 { v := uint8(next() >> 24); return argbOf(0xff, v, v, v) }),
			func(p transformPlan) bool { return p.subtractGreen && p.colorBits == 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			src := slices.Clone(c.argb)
			p := planTransforms(c.argb, width, height, true)
			if !slices.Equal(c.argb, src) {
				t.Fatal("planTransforms modified its input")
			}
			if !c.want(p) {
				t.Errorf("plan: subtract green %v, predictor size_bits %d, color size_bits %d", p.subtractGreen, p.predictorBits, p.colorBits)
			}
		})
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
