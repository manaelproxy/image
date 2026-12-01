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
	"image"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// coeffBitsChooser is randomChooser, which checks the count of
// coeffCosts.coeffBits against estimatedCoeffBits for the levels of every
// transform block it chooses, and records the transform sizes and types
// it checked, by plane type.
type coeffBitsChooser struct {
	randomChooser
	t         *testing.T
	costs     *coeffCosts
	defaults  *cdfs
	ctxLevels [(32 + ctxPad) * ctxStride]uint8
	seen      map[[3]int]bool
}

func (c *coeffBitsChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	typ := c.randomChooser.quantize(t, p, x, y, txSz, types, quant)
	n := min(int(txWidth[txSz]), 32) * min(int(txHeight[txSz]), 32)
	levels := quant[:n]
	want := estimatedCoeffBits(t, c.defaults, p, x, y, txSz, typ, levels)
	ctx := t.levelContexts()
	txTypes := slices.Clone(t.f.txTypes)
	if got := c.costs.coeffBits(t, &c.ctxLevels, p, x, y, txSz, typ, levels); got != want {
		c.t.Fatalf("plane %d, %d × %d, transform type %d, eob %d: counted %d, coeffs() estimates %d, in 1/costScale bit",
			p, txWidth[txSz], txHeight[txSz], typ, eobOf(txSz, typ, levels), got, want)
	}
	after := t.levelContexts()
	if !slices.EqualFunc(ctx[:], after[:], slices.Equal) || !slices.Equal(txTypes, t.f.txTypes) {
		c.t.Fatal("coeffBits changed the contexts or TxTypes")
	}
	c.seen[[3]int{b2i(p > 0), int(txSz), int(typ)}] = true
	return typ
}

// levelContexts returns copies of the contexts that coeffs() reads and
// sets for the next transform blocks.
func (t *tileCoder) levelContexts() [12][]uint8 {
	var out [12][]uint8
	for p := range 3 {
		for i, ctx := range [...][]uint8{t.aboveLevel[p], t.aboveDc[p], t.leftLevel[p], t.leftDc[p]} {
			out[4*p+i] = slices.Clone(ctx)
		}
	}
	return out
}

// eobOf returns the eob that coeffs() codes levels with.
func eobOf(txSz txSize, typ txType, levels []int32) int {
	scan := getScan(txSz, typ)
	for c := len(scan) - 1; c >= 0; c-- {
		if levels[scan[c]] != 0 {
			return c + 1
		}
	}
	return 0
}

// estimatedCoeffBits returns the bits that coeffs() counts while t.est
// is set with the CDFs defaults, coding levels with the transform type
// typ for the transform block of plane at x, y of size txSz, and sets
// back what coding them changed.
func estimatedCoeffBits(t *tileCoder, defaults *cdfs, p, x, y int, txSz txSize, typ txType, levels []int32) uint64 {
	saved := t.levelContexts()
	txTypes := slices.Clone(t.f.txTypes)
	cdf, est, bits, wantType, planeTxType := t.cdf, t.est, t.bits, t.wantType, t.planeTxType
	t.cdf, t.est, t.bits, t.wantType = defaults, true, 0, typ
	copy(t.want[:], levels)
	t.coeffs(p, x, y, txSz)
	got := t.bits
	t.cdf, t.est, t.bits, t.wantType, t.planeTxType = cdf, est, bits, wantType, planeTxType
	copy(t.f.txTypes, txTypes)
	for p := range 3 {
		for i, ctx := range [...][]uint8{t.aboveLevel[p], t.aboveDc[p], t.leftLevel[p], t.leftDc[p]} {
			copy(ctx, saved[4*p+i])
		}
	}
	return got
}

// TestCoeffBits checks that coeffCosts.coeffBits counts the same bits
// for the levels of a transform block as coeffs() estimates with the
// default CDFs, which the encoder's search counted with before, over the
// random partitions, modes, transform types and levels of randomChooser,
// at a base_q_idx in each range of the default CDFs of the coefficients
// and losslessly, and that it checked every transform size with every
// type that a luma block can code it with.
func TestCoeffBits(t *testing.T) {
	src := imagetest.Corpus()[1].Image // photo-rgba
	img := toYCbCr420(src.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(0, 0, 200, 140)))
	seen := make(map[[3]int]bool)
	for _, q := range []uint8{0, 1, 40, 100, 200} {
		defaults := newDefaultCDFs(q)
		costs := newCoeffCosts(defaults)
		for seed := range uint64(16) {
			c := &coeffBitsChooser{
				randomChooser: randomChooser{r: rand.New(rand.NewPCG(seed, 5))},
				t:             t, costs: costs, defaults: defaults, seen: seen,
			}
			if _, err := encode(img, encodeParams{baseQIdx: q, choose: func(*source) blockChooser { return c }}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for txSz := range txSizes {
		types := lumaTxTypes[txSetDCTOnly]
		if txSizeSqrUp[txSz] <= tx32x32 {
			types = lumaTxTypes[getTxSet(txSz, false, false)]
		}
		for _, typ := range types {
			if !seen[[3]int{0, int(txSz), int(typ)}] {
				t.Errorf("%d × %d luma with transform type %d not checked", txWidth[txSz], txHeight[txSz], typ)
			}
		}
	}
}
