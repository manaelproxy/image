//go:build interop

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
)

// EncodeBaseQIdx is Encode at the quantizer index baseQIdx rather than
// at the one that a quality setting maps onto, so that internal/interop
// can check and measure the encoder at any index. It is built only with
// the interop build tag.
func EncodeBaseQIdx(img image.Image, baseQIdx uint8) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx})
}

// EncodeVaried is Encode at baseQIdx with the partitions, the modes, the
// angle deltas, the skip flags and the transform types chosen at random
// from seed, rather than by their error, and the residual of each
// transform block quantized as Encode quantizes it. It lets
// internal/interop check against the reference decoder the block and
// transform sizes, the scans and the syntax that Encode's own choices
// do not reach. It is built only with the interop build tag.
func EncodeVaried(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}}
	}})
}

// variedChooser makes the choices of EncodeVaried.
type variedChooser struct {
	r     *rand.Rand
	quant *predChooser
}

func (c *variedChooser) partition(_ *tileCoder, _, _ int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	var ps []partition
	for p := range numPartitions {
		if validPartition(p, bSize, hasRows, hasCols) {
			ps = append(ps, p)
		}
	}
	return ps[c.r.IntN(len(ps))], false
}

func (c *variedChooser) modes(t *tileCoder) {
	b := &t.b
	b.skip = c.r.IntN(5) == 0
	b.yMode = predMode(c.r.IntN(intraModes))
	b.uvMode = predMode(c.r.IntN(intraModes))
	b.angleDeltaY = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
	b.angleDeltaUV = c.r.IntN(2*maxAngleDelta+1) - maxAngleDelta
}

func (c *variedChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	typ := types[c.r.IntN(len(types))]
	return c.quant.quantize(t, p, x, y, txSz, []txType{typ}, quant)
}
