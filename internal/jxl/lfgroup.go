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
	"math/bits"
)

// An LFGroup is what the section of an LF group of a VarDCT frame codes
// besides the Modular channels of the frame: the LF image and the
// metadata of the blocks of the region of the frame that it covers
// (Sneyers et al. 2025, Section 9.1.1).
type LFGroup struct {
	// X0 and Y0 are the position of the region in the frame, in 8×8
	// blocks, and Width and Height its size, of at most the size of a
	// group in each direction.
	X0, Y0, Width, Height int
	// LF is the dequantised LF image of X, Y and B, or of Cb, Y and Cr in
	// a YCbCr frame, each at its chroma subsampling: one sample for each
	// block, or for each 2 blocks of a direction that is subsampled. X and
	// B include their prediction from Y in a frame that subsamples none.
	LF [3]Plane
	// Varblocks are the varblocks of the region, in the raster order of
	// their first block.
	Varblocks []Varblock
	// Sharpness is the sharpness of the edge-preserving filter for each
	// block, 0 to 7, row by row.
	Sharpness []uint8
	// YToX and YToB are the factors of the colour correlation of X and of
	// B for each tile of 8×8 blocks, row by row, TilesX across.
	YToX, YToB []int8
	TilesX     int

	// quantLF is the quantised LF image of X, Y and B, each at its chroma
	// subsampling, that the section codes, and lfShift its extra
	// precision, by which a sample is divided by 2^lfShift. They are
	// kept only for the reconstruction of a JPEG file, when the LF
	// groups are decoded with keepQuantLF set.
	quantLF [3][]int32
	lfShift uint32

	// lfContexts is the context of each block, row by row, that the
	// ranges of the block context map give its quantised LF samples.
	lfContexts []uint8
	// varblock is the index in Varblocks of the varblock that covers
	// each block, row by row.
	varblock []int32
}

// A Plane holds floating-point samples, row by row.
type Plane struct {
	Width, Height int
	Pix           []float32
}

// A Varblock is a block of 8×8 blocks or more that one transform codes
// (Sneyers et al. 2025, Section 6.1).
type Varblock struct {
	// X and Y are the position of its first, top left, block in the
	// frame, in 8×8 blocks.
	X, Y int
	// Type is its transform.
	Type TransformType
	// Quant is the quantisation of its HF coefficients, 1 to 256, in units
	// of the global scale.
	Quant int32
}

// A TransformType is the transform of a varblock (AcStrategyType in
// libjxl's lib/jxl/ac_strategy.h). A DCT named by two sizes has the first
// rows and the second columns.
type TransformType uint8

// The transform types, in the order of their codes.
const (
	DCT8 TransformType = iota
	Identity
	DCT2
	DCT4
	DCT16
	DCT32
	DCT16x8
	DCT8x16
	DCT32x8
	DCT8x32
	DCT32x16
	DCT16x32
	DCT4x8
	DCT8x4
	AFV0
	AFV1
	AFV2
	AFV3
	DCT64
	DCT64x32
	DCT32x64
	DCT128
	DCT128x64
	DCT64x128
	DCT256
	DCT256x128
	DCT128x256
	numTransformTypes
)

// transformBlocks is the number of 8×8 blocks that a varblock of each
// transform type covers across and down (AcStrategy::covered_blocks_x
// and covered_blocks_y in libjxl's lib/jxl/ac_strategy.h).
var transformBlocks = [numTransformTypes][2]uint8{
	{1, 1}, {1, 1}, {1, 1}, {1, 1}, {2, 2}, {4, 4}, {1, 2}, {2, 1}, {1, 4},
	{4, 1}, {2, 4}, {4, 2}, {1, 1}, {1, 1}, {1, 1}, {1, 1}, {1, 1}, {1, 1},
	{8, 8}, {4, 8}, {8, 4}, {16, 16}, {8, 16}, {16, 8}, {32, 32}, {16, 32}, {32, 16},
}

// Blocks returns the number of 8×8 blocks that a varblock of type t
// covers across and down.
func (t TransformType) Blocks() (x, y int) {
	b := transformBlocks[t]
	return int(b[0]), int(b[1])
}

const (
	// colorTileBlocks is the size of a tile of the colour correlation, in
	// blocks (kColorTileDimInBlocks in libjxl's
	// lib/jxl/chroma_from_luma.h).
	colorTileBlocks = 8
	// maxQuant is the largest quantisation of a block (Quantizer::kQuantMax
	// in libjxl's lib/jxl/quantizer.h).
	maxQuant = 256
	// numSharpness is the number of sharpnesses of the edge-preserving
	// filter (LoopFilter::kEpfSharpEntries in libjxl's
	// lib/jxl/loop_filter.h).
	numSharpness = 8
)

// decodeGroup decodes LF group i of frame fr, for the image of headers
// h, with r, the reader of its section, in the order that the section
// codes it (ProcessDCGroup in libjxl's lib/jxl/dec_frame.cc): the LF
// image, the Modular channels of the frame that the LF group codes, and
// the metadata of its blocks. A frame that uses an LF frame codes no LF
// image, which is then the region of lfImage, and every block takes the
// first context of the ranges of the LF samples, as libjxl's decoder
// fills them with zeros (InitializePassesSharedState in
// lib/jxl/passes_state.cc).
func (lf *LF) decodeGroup(r *bitReader, h *Headers, fr *Frame, i int, lfImage *[3]Plane) (*LFGroup, error) {
	d := &fr.Dimensions
	gd := int(d.GroupDim)
	gx, gy := i%int(d.LFGroupsX), i/int(d.LFGroupsX)
	g := &LFGroup{X0: gx * gd, Y0: gy * gd}
	g.Width = min(gd, int(d.BlocksX)-g.X0)
	g.Height = min(gd, int(d.BlocksY)-g.Y0)
	bitDepth := int(h.Metadata.BitDepth.BitsPerSample)
	if lfImage != nil {
		for c, p := range lfImage {
			g.LF[c] = Plane{Width: g.Width, Height: g.Height, Pix: make([]float32, g.Width*g.Height)}
			for y := range g.Height {
				copy(g.LF[c].Pix[y*g.Width:(y+1)*g.Width], p.Pix[(g.Y0+y)*p.Width+g.X0:])
			}
		}
		g.lfContexts = make([]uint8, g.Width*g.Height)
	} else if err := lf.decodeLF(r, g, &fr.Header, d.lfStream(i), bitDepth); err != nil {
		return nil, err
	}
	if err := lf.modular.decodeLFGroup(r, i); err != nil {
		return nil, err
	}
	if err := lf.decodeHFMetadata(r, g, fr, d.hfMetadataStream(i), bitDepth); err != nil {
		return nil, err
	}
	return g, nil
}

// decodeLF decodes the LF image of LF group g of a frame with header f,
// a Modular stream with the given index, and dequantises it
// (ModularFrameDecoder::DecodeVarDCTDC in libjxl's lib/jxl/dec_modular.cc
// and DequantDC in lib/jxl/compressed_dc.cc). The stream is preceded by
// 2 bits of extra precision, which divides the steps of the quantisation
// by up to 8, and codes Y, X and B, in that order, each at its chroma
// subsampling.
func (lf *LF) decodeLF(r *bitReader, g *LFGroup, f *FrameHeader, stream uint64, bitDepth int) error {
	extra := r.u(2)
	cs := f.ChromaSubsampling
	var chans [3]Channel
	for c := range 3 {
		ch := &chans[lfOrder[c]]
		ch.Width, ch.Height = g.Width>>cs.HShift(c), g.Height>>cs.VShift(c)
	}
	q, err := decodeSectionStream(r, chans[:], bitDepth, stream, lf.modular.tree, lf.modular.code)
	if err != nil {
		return err
	}
	if lf.keepQuantLF {
		for c := range 3 {
			g.quantLF[c] = q[lfOrder[c]].Pix
		}
		g.lfShift = extra
	}

	// Each sample is its quantised value times its step, and, when no
	// channel is subsampled, X and B add Y times their ratio to it.
	steps := lf.quant.lfSteps(&lf.lfFactors)
	mul := 1 / float32(uint32(1)<<extra)
	var src [3][]int32
	for c := range 3 {
		qc := &q[lfOrder[c]]
		src[c] = qc.Pix
		g.LF[c] = Plane{Width: qc.Width, Height: qc.Height, Pix: make([]float32, len(qc.Pix))}
		step := steps[c] * mul
		for j, v := range qc.Pix {
			g.LF[c].Pix[j] = float32(v) * step
		}
	}
	if cs.Is444() {
		x, b := lf.cfl.ratios(lf.cfl.yToXLF, lf.cfl.yToBLF)
		y := g.LF[1].Pix
		for j, v := range y {
			g.LF[0].Pix[j] += float32(v * x)
			g.LF[2].Pix[j] += float32(v * b)
		}
	}

	// The context of each block from the ranges of its quantised LF
	// samples: that of X, then of B, then of Y, in mixed radix.
	bc := &lf.blockCtx
	g.lfContexts = make([]uint8, g.Width*g.Height)
	if bc.numLFContexts <= 1 {
		return nil
	}
	for y := range g.Height {
		for x := range g.Width {
			var bucket [3]int
			for c := range 3 {
				v := src[c][(y>>cs.VShift(c))*g.LF[c].Width+x>>cs.HShift(c)]
				for _, t := range bc.lfThresholds[c] {
					if v > t {
						bucket[c]++
					}
				}
			}
			ctx := bucket[0]
			ctx = ctx*(len(bc.lfThresholds[2])+1) + bucket[2]
			ctx = ctx*(len(bc.lfThresholds[1])+1) + bucket[1]
			g.lfContexts[y*g.Width+x] = uint8(ctx)
		}
	}
	return nil
}

// lfOrder is the channel of the stream of the LF image, and of the
// stream of a Modular frame in XYB, that codes each of X, Y and B: Y
// comes first.
var lfOrder = [3]int{1, 0, 2}

// decodeHFMetadata decodes the metadata of the blocks of LF group g of
// frame fr, a Modular stream with the given index
// (ModularFrameDecoder::DecodeAcMetadata in libjxl's
// lib/jxl/dec_modular.cc). The stream is preceded by the number of
// varblocks less 1, in as many bits as the number of blocks of the LF
// group needs, and codes four channels: the factors of the colour
// correlation of X and of B for each tile, the transform type and the
// quantisation of each varblock, in raster order of their first block,
// and the sharpness of each block.
func (lf *LF) decodeHFMetadata(r *bitReader, g *LFGroup, fr *Frame, stream uint64, bitDepth int) error {
	blocks := g.Width * g.Height
	count := int(r.u(uint(bits.Len(uint(blocks-1))))) + 1
	g.TilesX = (g.Width + colorTileBlocks - 1) / colorTileBlocks
	tilesY := (g.Height + colorTileBlocks - 1) / colorTileBlocks
	chans := []Channel{
		{Width: g.TilesX, Height: tilesY, HShift: 3, VShift: 3},
		{Width: g.TilesX, Height: tilesY, HShift: 3, VShift: 3},
		{Width: count, Height: 2},
		{Width: g.Width, Height: g.Height},
	}
	m, err := decodeSectionStream(r, chans, bitDepth, stream, lf.modular.tree, lf.modular.code)
	if err != nil {
		return err
	}

	// The factors of the colour correlation, clamped to a byte.
	g.YToX, g.YToB = make([]int8, len(m[0].Pix)), make([]int8, len(m[1].Pix))
	for j := range g.YToX {
		g.YToX[j] = int8(min(max(m[0].Pix[j], -128), 127))
		g.YToB[j] = int8(min(max(m[1].Pix[j], -128), 127))
	}

	// Each block not covered by a varblock before it in raster order
	// starts the next varblock, which must lie within the LF group, not
	// cross the edge of a group, not cover a block that another covers,
	// and be a single block in a frame that subsamples chroma. Its
	// quantisation is clamped to 1 to 256.
	g.Sharpness = make([]uint8, blocks)
	g.Varblocks = make([]Varblock, 0, min(count, blocks))
	g.varblock = make([]int32, blocks)
	for j := range g.varblock {
		g.varblock[j] = -1
	}
	gb := int(fr.Dimensions.GroupDim) / 8
	is444 := fr.Header.ChromaSubsampling.Is444()
	types, quants := m[2].Pix[:count], m[2].Pix[count:]
	for y := range g.Height {
		for x := range g.Width {
			s := m[3].Pix[y*g.Width+x]
			if s < 0 || s >= numSharpness {
				return FormatError(fmt.Sprintf("sharpness %d", s))
			}
			g.Sharpness[y*g.Width+x] = uint8(s)
			if g.varblock[y*g.Width+x] >= 0 {
				continue
			}
			n := len(g.Varblocks)
			if n >= count {
				return FormatError(fmt.Sprintf("more than the %d varblocks coded", count))
			}
			t := types[n]
			if t < 0 || t >= int32(numTransformTypes) {
				return FormatError(fmt.Sprintf("transform type %d", t))
			}
			tt := TransformType(t)
			bw, bh := tt.Blocks()
			if (bw > 1 || bh > 1) && !is444 {
				return FormatError(fmt.Sprintf("transform type %d with chroma subsampling", t))
			}
			fx, fy := g.X0+x, g.Y0+y
			if x+bw > g.Width || (fx/gb+1)*gb < fx+bw {
				return FormatError(fmt.Sprintf("varblock of type %d across the edge at block %d", t, fx))
			}
			if y+bh > g.Height || (fy/gb+1)*gb < fy+bh {
				return FormatError(fmt.Sprintf("varblock of type %d across the edge at block row %d", t, fy))
			}
			for by := y; by < y+bh; by++ {
				for bx := x; bx < x+bw; bx++ {
					if g.varblock[by*g.Width+bx] >= 0 {
						return FormatError(fmt.Sprintf("varblocks overlap at block %d, %d", g.X0+bx, g.Y0+by))
					}
					g.varblock[by*g.Width+bx] = int32(n)
				}
			}
			g.Varblocks = append(g.Varblocks, Varblock{X: fx, Y: fy, Type: tt, Quant: 1 + min(max(quants[n], 0), maxQuant-1)})
		}
	}
	return nil
}
