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

// newTestHFEncoder returns an hfEncoder of the XYB xyb, a frame of one
// group, at the given quality.
func newTestHFEncoder(t *testing.T, xyb *[3]Plane, quality int) *hfEncoder {
	t.Helper()
	h, _ := varDCTHeaders(uint32(xyb[0].Width), uint32(xyb[0].Height))
	f := vardctFrameHeader(&h.Metadata, h.Size)
	d := f.dimensions()
	q, quant := qualityQuantizer(quality)
	var tables [numQuantTables]quantEncoding
	e, err := newHFEncoder(xyb, &d, frameDequantizer(&f, q, &tables), q.lfSteps(&defaultLFFactors), quant)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// partitionCost returns the cost of partition p of the area or quadrant
// whose first block is at x0, y0, or +Inf if it cannot be tried.
func partitionCost(t *testing.T, e *hfEncoder, p []placement, x0, y0 int) float64 {
	t.Helper()
	e.candidates = e.candidates[:0]
	cost, ok, err := e.codePartition(p, x0, y0)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return math.Inf(1)
	}
	return cost
}

// TestChooseArea checks that chooseArea chooses, for each area of images
// smooth and noisy, at fine and coarse qualities, and at the edges of
// frames of odd sizes, the partition of least cost among every
// combination of the partitions of its quadrants and every partition of
// the area as a whole, and that its varblocks cover each block of the
// area within the frame once.
func TestChooseArea(t *testing.T) {
	for _, c := range []struct {
		width, height int
		smooth        bool
	}{
		{32, 32, true}, {32, 32, false}, {24, 20, true}, {40, 9, false}, {13, 27, true},
	} {
		for _, quality := range []int{20, 90} {
			t.Run(fmt.Sprintf("%dx%d smooth %v quality %d", c.width, c.height, c.smooth, quality), func(t *testing.T) {
				var xyb [3]Plane
				if c.smooth {
					xyb = smoothXYB(c.width, c.height)
				} else {
					xyb = randomXYB(c.width, c.height, uint64(quality))
				}
				e := newTestHFEncoder(t, &xyb, quality)
				for y0 := 0; y0 < e.blocksY; y0 += areaBlocks {
					for x0 := 0; x0 < e.blocksX; x0 += areaBlocks {
						checkArea(t, e, x0, y0)
					}
				}
			})
		}
	}
}

// checkArea checks the choice of chooseArea for the area of e whose
// first block is at x0, y0, as TestChooseArea describes.
func checkArea(t *testing.T, e *hfEncoder, x0, y0 int) {
	t.Helper()
	e.reset()
	got, err := e.chooseArea(x0, y0, nil)
	if err != nil {
		t.Fatal(err)
	}
	covered := make(map[[2]int]int)
	var gotCost float64
	for _, cv := range got {
		_, c, err := e.code(cv.v.Type, cv.v.X, cv.v.Y)
		if err != nil {
			t.Fatal(err)
		}
		gotCost += c
		bw, bh := cv.v.Type.Blocks()
		for y := cv.v.Y; y < cv.v.Y+bh; y++ {
			for x := cv.v.X; x < cv.v.X+bw; x++ {
				covered[[2]int{x, y}]++
			}
		}
	}
	for y := y0; y < min(y0+areaBlocks, e.blocksY); y++ {
		for x := x0; x < min(x0+areaBlocks, e.blocksX); x++ {
			if n := covered[[2]int{x, y}]; n != 1 {
				t.Errorf("area at %d, %d: block %d, %d covered %d times", x0, y0, x, y, n)
			}
			delete(covered, [2]int{x, y})
		}
	}
	if len(covered) != 0 {
		t.Errorf("area at %d, %d: varblocks cover blocks %v outside it", x0, y0, covered)
	}

	best := math.Inf(1)
	for _, p := range areaPartitions {
		best = min(best, partitionCost(t, e, p, x0, y0))
	}
	var quads float64
	for qy := range 2 {
		for qx := range 2 {
			x, y := x0+2*qx, y0+2*qy
			if x >= e.blocksX || y >= e.blocksY {
				continue
			}
			q := math.Inf(1)
			for _, p := range quadrantPartitions {
				q = min(q, partitionCost(t, e, p, x, y))
			}
			quads += q
		}
	}
	best = min(best, quads)
	if math.Abs(gotCost-best) > 1e-9*best {
		t.Errorf("area at %d, %d: varblocks %v of cost %g, the least is %g", x0, y0, got, gotCost, best)
	}
}

// smoothXYB returns the XYB of an image of linear RGB of width × height
// pixels that varies slowly and without noise.
func smoothXYB(width, height int) [3]Plane {
	var p [3]Plane
	for c := range p {
		p[c] = Plane{Width: width, Height: height, Pix: make([]float32, width*height)}
		for y := range height {
			for x := range width {
				p[c].Pix[y*width+x] = float32(0.3 + 0.2*math.Sin(0.05*float64(x+2*y)+float64(c)))
			}
		}
	}
	linearToXYB(&p, 255)
	return p
}

// TestChooseVarblocksByContent checks that the encoder codes a smooth
// image of 64 × 64 pixels with varblocks larger than DCT8 only, and
// white noise mostly with DCT8s.
func TestChooseVarblocksByContent(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	var noise [3]Plane
	for c := range noise {
		noise[c] = Plane{Width: 64, Height: 64, Pix: make([]float32, 64*64)}
		for j := range noise[c].Pix {
			noise[c].Pix[j] = rng.Float32()
		}
	}
	linearToXYB(&noise, 255)
	for _, c := range []struct {
		name  string
		xyb   [3]Plane
		large bool
	}{
		{"smooth", smoothXYB(64, 64), true},
		{"noise", noise, false},
	} {
		h, _ := varDCTHeaders(64, 64)
		f := vardctFrameHeader(&h.Metadata, h.Size)
		d := f.dimensions()
		q, quant := qualityQuantizer(75)
		var tables [numQuantTables]quantEncoding
		qf, err := quantizeHF(&c.xyb, &d, frameDequantizer(&f, q, &tables), q.lfSteps(&defaultLFFactors), quant)
		if err != nil {
			t.Fatal(err)
		}
		dct8s := 0
		for _, v := range qf.groups[0].Varblocks {
			if v.Type == DCT8 {
				dct8s++
			}
		}
		if n := len(qf.groups[0].Varblocks); c.large && dct8s != 0 || !c.large && 2*dct8s < n {
			t.Errorf("%s: %d of %d varblocks are DCT8s", c.name, dct8s, n)
		}
	}
}

// TestHFTokenBits checks the fixed model of the bits of the tokens of a
// varblock on coefficients chosen by hand.
func TestHFTokenBits(t *testing.T) {
	q := make([]int32, 64)
	if got := hfTokenBits(q, DCT8); got != 0.3 {
		t.Errorf("no coefficients: %g bits", got)
	}
	order := encoderOrder(DCT8)
	q[order[1]], q[order[3]], q[order[4]] = 1, -4, 2
	// A count of 3, then 1, 0, −4 and 2.
	want := 2 + 0.8*log2(3) + 2.85 + 0.75 + (1.75 + 1.35*2) + (1.75 + 1.35*1)
	if got := hfTokenBits(q, DCT8); math.Abs(got-want) > 1e-12 {
		t.Errorf("%g bits, want %g", got, want)
	}
	if got := log2(3); got != 1.5 {
		t.Errorf("log2(3) = %g, want 1.5", got)
	}
}
