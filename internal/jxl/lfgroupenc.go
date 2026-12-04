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
	"errors"
	"math"
	"math/bits"
)

// maxLFSample bounds the magnitude of a quantised LF sample, so that the
// samples of a channel span at most 2^16 values, as the Modular encoder
// expects of its channels, and fit the Modular buffers of 16 bits that
// an image of level 5 declares.
const maxLFSample = 1<<15 - 1

// errLFRange is returned for an LF sample that the quantiser takes
// beyond maxLFSample, or that is not finite.
var errLFRange = errors.New("jxl: LF sample beyond the range of the quantiser")

// quantizeLF returns the quantised LF image of X, Y and B from the LF
// samples of their blocks, lf, with the steps that the quantiser q gives the default
// LF dequantisation factors (DequantDC in libjxl's
// lib/jxl/compressed_dc.cc dequantises them), each rounded to the nearest
// integer, without extra precision. X is quantised as it is, and B less
// the dequantised Y times the ratio that the default colour correlation
// of an XYB frame gives the LF image, 1, which the decoder adds back. It
// returns errLFRange for a sample beyond maxLFSample or that is not
// finite.
func quantizeLF(means *[3]Plane, q *quantizer) ([3]Channel, error) {
	var out [3]Channel
	steps := q.lfSteps(&defaultLFFactors)
	cfl := colorCorrelation{colorFactor: defaultColorFactor, baseB: 1}
	xRatio, bRatio := cfl.ratios(0, 0)
	for c := range out {
		out[c] = Channel{Width: means[c].Width, Height: means[c].Height, Pix: make([]int32, len(means[c].Pix))}
	}
	quantize := func(v, step float32) (int32, error) {
		r := math.Round(float64(v / step))
		if !(math.Abs(r) <= maxLFSample) {
			return 0, errLFRange
		}
		return int32(r), nil
	}
	var err error
	for i, y := range means[1].Pix {
		if out[1].Pix[i], err = quantize(y, steps[1]); err != nil {
			return out, err
		}
		// The decoder's dequantised Y, which it multiplies by the ratios.
		yq := float32(out[1].Pix[i]) * steps[1]
		if out[0].Pix[i], err = quantize(means[0].Pix[i]-float32(yq*xRatio), steps[0]); err != nil {
			return out, err
		}
		if out[2].Pix[i], err = quantize(means[2].Pix[i]-float32(yq*bRatio), steps[2]); err != nil {
			return out, err
		}
	}
	return out, nil
}

// writeLFGroup writes the section of LF group i of a VarDCT frame of
// layout d and chroma subsampling cs, whose quantised LF image of X, Y
// and B, or of Cb, Y and Cr, is lf, one sample for each block of the
// frame at the subsampling of the channel, and whose varblocks, all of
// quantisation quant, start at the blocks whose types, row by row, are
// not noVarblock, as decodeGroup reads it (ModularFrameDecoder::
// DecodeVarDCTDC and DecodeAcMetadata in libjxl's lib/jxl/dec_modular.cc
// read the streams): no extra precision; the region of the LF image as
// a Modular stream of Y, X and B; the Modular channels of the frame
// that the LF group codes, none in a frame without extra channels; and
// the HF metadata. Each stream is written with the fixed tree that makes
// it smallest and no transforms: the palettes that the Modular encoder
// tries take samples that are not negative, which those of the LF image
// may be.
//
// The HF metadata codes the number of varblocks that start in the LF
// group less 1, and four channels: the factors of the colour correlation
// of X and of B of each tile of the LF group, taken from tiles, those of
// the frame, the transform type and the quantisation less
// 1 of each varblock, in the raster order of their first blocks, and the
// sharpness of each block, 0, which no filter uses.
func writeLFGroup(w *bitWriter, d *FrameDimensions, cs ChromaSubsampling, i int, lf *[3]Channel, types []TransformType, tiles *colorTiles, quant int32) {
	gd := int(d.GroupDim)
	gx, gy := i%int(d.LFGroupsX), i/int(d.LFGroupsX)
	x0, y0 := gx*gd, gy*gd
	width := min(gd, int(d.BlocksX)-x0)
	height := min(gd, int(d.BlocksY)-y0)

	w.u(2, 0) // no extra precision
	var region [3]Channel
	largest := int32(0)
	for c := range region {
		src := &lf[c]
		hs, vs := cs.HShift(c), cs.VShift(c)
		cw, chh := width>>hs, height>>vs
		ch := Channel{Width: cw, Height: chh, Pix: make([]int32, cw*chh)}
		for y := range chh {
			copy(ch.Pix[y*cw:(y+1)*cw], src.Pix[((y0>>vs)+y)*src.Width+(x0>>hs):])
		}
		for _, v := range ch.Pix {
			largest = max(largest, v, -v)
		}
		region[lfOrder[c]] = ch
	}
	// The bits of the samples, a sign included, scale the cuts of the
	// fixed trees to their range.
	sampleBits := min(uint32(bits.Len32(uint32(largest)))+1, maxEncodedBits)
	lfStream := &transformed{stream: int32(d.lfStream(i)), bits: sampleBits, chans: region[:], index: make([]bool, 3)}
	w.append(lfStream.writeBest())

	blocks := width * height
	var starts []int32
	for y := range height {
		for _, t := range types[(y0+y)*int(d.BlocksX)+x0:][:width] {
			if t != noVarblock {
				starts = append(starts, int32(t))
			}
		}
	}
	count := len(starts)
	w.u(uint(bits.Len(uint(blocks-1))), uint64(count-1))
	tilesX := (width + colorTileBlocks - 1) / colorTileBlocks
	tilesY := (height + colorTileBlocks - 1) / colorTileBlocks
	varblocks := Channel{Width: count, Height: 2, Pix: make([]int32, 2*count)}
	copy(varblocks.Pix, starts)
	for j := range count {
		varblocks.Pix[count+j] = quant - 1
	}
	yToX := Channel{Width: tilesX, Height: tilesY, HShift: 3, VShift: 3, Pix: make([]int32, tilesX*tilesY)}
	yToB := Channel{Width: tilesX, Height: tilesY, HShift: 3, VShift: 3, Pix: make([]int32, tilesX*tilesY)}
	tx0, ty0 := x0/colorTileBlocks, y0/colorTileBlocks
	for y := range tilesY {
		row := (ty0+y)*tiles.tilesX + tx0
		copy(yToX.Pix[y*tilesX:(y+1)*tilesX], tiles.x[row:])
		copy(yToB.Pix[y*tilesX:(y+1)*tilesX], tiles.b[row:])
	}
	chans := []Channel{
		yToX,
		yToB,
		varblocks,
		{Width: width, Height: height, Pix: make([]int32, blocks)},
	}
	meta := &transformed{stream: int32(d.hfMetadataStream(i)), bits: 8, chans: chans, index: make([]bool, len(chans))}
	w.append(meta.writeBest())
}
