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
	"slices"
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

// EncodeVariedIntraTools is EncodeVaried with enable_filter_intra and
// enable_intra_edge_filter set, so that every directional prediction is
// made with the intra edge filter, and with filter intra and chroma from
// luma chosen at random in the blocks that can code them. It is built
// only with the interop build tag.
func EncodeVariedIntraTools(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, filterIntra: true, edgeFilter: true, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, intraTools: true}
	}})
}

// EncodeVariedScreenContent is EncodeVaried with allow_screen_content_tools
// and allow_intrabc set, and with palettes of random colours and index
// maps, and intra block copy with random motion vectors, chosen at
// random in the blocks that can code them. It is built only with the
// interop build tag.
func EncodeVariedScreenContent(img image.Image, baseQIdx uint8, seed uint64) (*Encoded, error) {
	return encode(img, encodeParams{baseQIdx: baseQIdx, intrabc: true, choose: func(src *source) blockChooser {
		return &variedChooser{r: rand.New(rand.NewPCG(seed, 0)), quant: &predChooser{src: src}, screenContent: true}
	}})
}

// IntraToolUse counts what a frame that DecodeFrame decodes uses of the
// intra prediction tools: the blocks that use filter intra, those whose
// chroma uses chroma from luma, the transform blocks predicted with a
// directional mode while the intra edge filter is enabled, the blocks
// with a palette, and those that use intra block copy.
type IntraToolUse struct {
	FilterIntra, CFL, EdgeFilter, Palette, IntraBC int
}

// DecodeFrame decodes the tiles of the 8-bit frame hdr, 4:2:0 or
// monochrome, with the tile syntax of this package, and returns the
// frame as it stands before the loop filter, CDEF and loop restoration,
// which this package does not apply yet: an *image.YCbCr or an
// *image.Gray of the frame's size. It is built only with the interop
// build tag.
func DecodeFrame(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile) (image.Image, IntraToolUse, error) {
	cc := &seq.ColorConfig
	if cc.BitDepth != 8 || !cc.MonoChrome && (!cc.SubsamplingX || !cc.SubsamplingY) {
		return nil, IntraToolUse{}, UnsupportedError("frame other than 8-bit 4:2:0 or monochrome")
	}
	var u intraToolUse
	f, err := decodeTilesWith(seq, hdr, tiles, func(t *tileCoder) { t.uses = &u })
	if err != nil {
		return nil, IntraToolUse{}, err
	}
	return f.image(hdr.UpscaledWidth, hdr.FrameHeight), IntraToolUse{
		FilterIntra: u.filterIntra, CFL: u.cfl, EdgeFilter: u.edgeFilter, Palette: u.palette, IntraBC: u.intrabc,
	}, nil
}

// variedChooser makes the choices of EncodeVaried,
// EncodeVariedIntraTools and EncodeVariedScreenContent.
type variedChooser struct {
	r     *rand.Rand
	quant *predChooser
	// intraTools chooses filter intra and chroma from luma too, and
	// screenContent palettes and intra block copy.
	intraTools, screenContent bool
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
	if c.screenContent {
		c.screenContentModes(t)
	}
	if !c.intraTools {
		return
	}
	// filter_intra_mode_info() codes filter intra only for DC_PRED, and
	// only in a block of up to 32 × 32 samples, which it checks.
	if t.f.seq.EnableFilterIntra && c.r.IntN(3) == 0 {
		b.yMode, b.useFilterIntra = dcPred, true
		b.filterIntraMode = filterIntraMode(c.r.IntN(intraFilterModes))
	}
	if t.cflAllowed() && c.r.IntN(3) == 0 {
		b.uvMode = uvCflPred
		for b.cflAlphaU == 0 && b.cflAlphaV == 0 {
			b.cflAlphaU, b.cflAlphaV = c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize, c.r.IntN(2*cflAlphabetSize+1)-cflAlphabetSize
		}
	}
}

func (c *variedChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	typ := types[c.r.IntN(len(types))]
	return c.quant.quantize(t, p, x, y, txSz, []txType{typ}, quant)
}

// screenContentModes gives the current block intra block copy, with a
// motion vector chosen at random among those that is_mv_valid() allows,
// or palettes of random colours with random colour index maps, where the
// block can code them.
func (c *variedChooser) screenContentModes(t *tileCoder) {
	b := &t.b
	r := c.r
	if r.IntN(3) == 0 {
		pred := t.predMV()
		for range 64 {
			y := t.miRowStart*4 + r.IntN((b.miRow-t.miRowStart)*4+1)
			x := t.miColStart*4 + r.IntN((t.miColEnd-t.miColStart)*4)
			b.mv = motionVector{int32(y-b.miRow*4) * 8, int32(x-b.miCol*4) * 8}
			d0, d1 := b.mv[0]-pred[0], b.mv[1]-pred[1]
			if t.isMVValid() && max(d0, -d0) <= 1<<14 && max(d1, -d1) <= 1<<14 {
				b.useIntrabc = true
				return
			}
		}
	}
	if !t.paletteAllowed() {
		return
	}
	bw, bh := blockWidth(b.miSize), blockHeight(b.miSize)
	colorMap := func(m *[paletteMapStride * 64]uint8, n, w, h int) {
		for i := range h {
			for j := range w {
				v := uint8(r.IntN(n))
				if j > 0 && r.IntN(2) == 0 {
					v = m[i*paletteMapStride+j-1]
				}
				m[i*paletteMapStride+j] = v
			}
		}
	}
	palette := func(n int, distinct bool) (p [paletteColors]uint16) {
		var colors []uint16
		for len(colors) < n {
			if c := uint16(r.IntN(256)); !distinct || !slices.Contains(colors, c) {
				colors = append(colors, c)
			}
		}
		slices.Sort(colors)
		copy(p[:], colors)
		return p
	}
	if r.IntN(3) == 0 {
		b.yMode = dcPred
		b.paletteSizeY = 2 + r.IntN(paletteColors-1)
		b.paletteColors[0] = palette(b.paletteSizeY, true)
		colorMap(&t.colorMap[0], b.paletteSizeY, bw, bh)
	}
	if b.hasChroma && r.IntN(3) == 0 {
		b.uvMode = dcPred
		b.paletteSizeUV = 2 + r.IntN(paletteColors-1)
		b.paletteColors[1] = palette(b.paletteSizeUV, false)
		b.paletteColors[2] = palette(b.paletteSizeUV, false)
		b.paletteDeltaV = r.IntN(2) == 0
		colorMap(&t.colorMap[1], b.paletteSizeUV, max(bw>>t.f.subX, 4), max(bh>>t.f.subY, 4))
	}
}
