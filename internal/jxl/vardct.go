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
	"fmt"
)

// LF is what the LfGlobal and LF group sections of a VarDCT frame code
// besides the Modular channels of the frame (Sneyers et al. 2025,
// Sections 6 and 9.1.1): the dequantised LF image, which holds the
// lowest frequency of each 8×8 block, and the metadata of the blocks,
// which say how the groups code and transform the HF coefficients.
type LF struct {
	// Groups holds the LF groups of the frame, in raster order.
	Groups []LFGroup

	lfGlobal
	// keepQuantLF is whether each LF group keeps its quantised LF image,
	// for the reconstruction of a JPEG file.
	keepQuantLF bool
}

// DecodeLF decodes the LfGlobal and LF group sections of the VarDCT
// frame fr, which ParseFrame read from codestream for the image of
// headers h (FrameDecoder::ProcessDCGlobal and ProcessDCGroup in
// libjxl's lib/jxl/dec_frame.cc). It decodes the Modular channels that
// these sections code too, for the stream to be read in order; the
// decoder of the groups will complete them.
//
// It returns a FormatError for a malformed section, io.ErrUnexpectedEOF
// when one ends early, and an UnsupportedError for a frame that the
// package cannot decode yet: one with patches, which are drawn from
// earlier frames, splines, which Decode draws, or noise, and one whose
// LF image is coded in an LF frame.
//
// Nothing is allocated for an LF group before its section is decoded:
// the samples of its streams as each channel is decoded, and its LF
// image, the metadata of its blocks and its varblocks, at most 43 bytes
// for each block of 64 pixels, once its streams are.
func DecodeLF(codestream []byte, h *Headers, fr *Frame) (*LF, error) {
	switch {
	case fr.Header.Flags&FlagPatches != 0:
		return nil, UnsupportedError("patches")
	case fr.Header.Flags&FlagSplines != 0:
		return nil, UnsupportedError("splines")
	}
	return decodeLF(codestream, h, fr, nil, false, nil)
}

// decodeLF decodes the LfGlobal and LF group sections of the VarDCT
// frame fr as DecodeLF does. A frame that uses an LF frame takes its LF
// image from lfImage, the X, Y and B of that LF frame, of one sample for
// each block of fr, and returns an UnsupportedError if lfImage is nil or
// of another size (FrameDecoder::ProcessDCGroup in libjxl's
// lib/jxl/dec_frame.cc and InitializePassesSharedState in
// lib/jxl/passes_state.cc). With keepQuantLF, each LF group keeps its
// quantised LF image too, 4 bytes for each sample, from which a JPEG file
// is reconstructed. The patch dictionary of a frame with patches is read
// and checked against the frames that refs holds, and is unsupported if
// refs is nil, as readLFGlobal says.
func decodeLF(codestream []byte, h *Headers, fr *Frame, lfImage *[3]Plane, keepQuantLF bool, refs *[4]reference) (*LF, error) {
	f := &fr.Header
	d := &fr.Dimensions
	if f.Encoding != VarDCT {
		return nil, errors.New("jxl: DecodeLF of a Modular frame")
	}
	if f.Flags&FlagUseLFFrame == 0 {
		lfImage = nil
	} else if lfImage == nil {
		return nil, UnsupportedError("frame that uses an LF frame")
	} else if !f.ChromaSubsampling.Is444() {
		// libjxl's encoder writes an LF frame only for a frame that does
		// not subsample chroma, whose LF image is not subsampled either.
		return nil, UnsupportedError("LF frame for a frame that subsamples chroma")
	} else {
		for _, p := range lfImage {
			if p.Width != int(d.BlocksX) || p.Height != int(d.BlocksY) {
				return nil, UnsupportedError(fmt.Sprintf("LF frame of %d×%d for a frame of %d×%d blocks", p.Width, p.Height, d.BlocksX, d.BlocksY))
			}
		}
	}
	g, err := readLFGlobal(codestream, h, fr, refs)
	if err != nil {
		return nil, err
	}
	lf := &LF{lfGlobal: *g, keepQuantLF: keepQuantLF}
	lf.Groups = make([]LFGroup, 0, min(d.NumLFGroups(), 1024))
	for i := range int(d.NumLFGroups()) {
		r, err := lf.modular.reader(fr.LFGroup(i))
		if err != nil {
			return nil, err
		}
		grp, err := lf.decodeGroup(r, h, fr, i, lfImage)
		if err != nil {
			return nil, err
		}
		lf.Groups = append(lf.Groups, *grp)
	}
	return lf, nil
}

// quantizer holds the global scale of the quantisation of a VarDCT frame
// and the quantisation of its LF image (QuantizerParams in libjxl's
// lib/jxl/quantizer.h).
type quantizer struct {
	globalScale, quantLF uint32
}

// globalScaleDenominator is the denominator of the global scale of the
// quantisation (kGlobalScaleDenom in libjxl's lib/jxl/quantizer.h).
const globalScaleDenominator = 1 << 16

// lfSteps returns the step of the quantisation of the LF image of each
// of X, Y and B, from the dequantisation factors of the LF image
// factors, computed as Quantizer::RecomputeFromGlobalScale and
// GetDcStep in libjxl's lib/jxl/quantizer.h compute them, in the same
// precision.
func (q *quantizer) lfSteps(factors *[3]float32) [3]float32 {
	invGlobalScale := float32(float64(globalScaleDenominator) / float64(q.globalScale))
	invQuantLF := invGlobalScale / float32(q.quantLF)
	var steps [3]float32
	for c, f := range factors {
		steps[c] = invQuantLF * f
	}
	return steps
}

// numOrders is the number of coefficient orders, one for each group of
// transform types that share one (kNumOrders in libjxl's
// lib/jxl/coeff_order_fwd.h).
const numOrders = 13

// blockContextMap maps the channel, the coefficient order, the
// quantisation and the LF image of a block to the context of its HF
// coefficients (Sneyers et al. 2025, Section 6.2; BlockCtxMap in libjxl's
// lib/jxl/ac_context.h).
type blockContextMap struct {
	// lfThresholds split the quantised LF samples of each of X, Y and B
	// into ranges, and qfThresholds the quantisation of a block.
	lfThresholds [3][]int32
	qfThresholds []uint32
	// contextMap maps the channel, the order, the range of the
	// quantisation and that of the LF samples to one of numContexts
	// contexts. numLFContexts is the number of combinations of the
	// ranges of the LF samples.
	contextMap    []uint8
	numContexts   int
	numLFContexts int
}

// defaultBlockContextMap is the context map that a frame has unless it
// codes another (BlockCtxMap::kDefaultCtxMap in libjxl's
// lib/jxl/ac_context.h): one context for each channel and order but
// those of the transforms of 16×16 and larger, which share one.
var defaultBlockContextMap = [3 * numOrders]uint8{
	0, 1, 2, 2, 3, 3, 4, 5, 6, 6, 6, 6, 6,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
}

// defaultBlockContexts returns the block context map that a frame has
// unless it codes another: defaultBlockContextMap, of 15 contexts, with
// neither thresholds of the LF samples nor of the quantisation.
func defaultBlockContexts() blockContextMap {
	return blockContextMap{contextMap: defaultBlockContextMap[:], numContexts: 15, numLFContexts: 1}
}

// Distributions of the fields of LfGlobal of a VarDCT frame, from
// QuantizerParams::VisitFields in libjxl's lib/jxl/quantizer.cc, from
// lib/jxl/entropy_coder.h and from lib/jxl/chroma_from_luma.h.
var (
	globalScaleDist = [4]dist{bitsOffset(11, 1), bitsOffset(11, 2049), bitsOffset(12, 4097), bitsOffset(16, 8193)}
	quantLFDist     = [4]dist{val(16), bitsOffset(5, 1), bitsOffset(8, 1), bitsOffset(16, 1)}
	lfThresholdDist = [4]dist{bitsOffset(4, 0), bitsOffset(8, 16), bitsOffset(16, 272), bitsOffset(32, 65808)}
	qfThresholdDist = [4]dist{bitsOffset(2, 0), bitsOffset(3, 4), bitsOffset(5, 12), bitsOffset(8, 44)}
	colorFactorDist = [4]dist{val(defaultColorFactor), val(256), bitsOffset(8, 2), bitsOffset(16, 258)}
)

const (
	// maxBlockContexts bounds the combinations of the ranges of the
	// quantisation and of the LF samples, and maxBlockClusters the
	// contexts that they map to (DecodeBlockCtxMap in libjxl's
	// lib/jxl/entropy_coder.cc).
	maxBlockContexts = 64
	maxBlockClusters = 16
)

// colorCorrelation holds how X and B are predicted from Y (Sneyers et al.
// 2025, Section 6.3; ColorCorrelation in libjxl's
// lib/jxl/chroma_from_luma.h): the ratio of X to Y is baseX plus a factor
// divided by colorFactor, and that of B to Y baseB plus one, where the
// factors are yToXLF and yToBLF for the LF image and those of each tile
// of 64×64 pixels for the HF coefficients.
type colorCorrelation struct {
	colorFactor    uint32
	baseX, baseB   float32
	yToXLF, yToBLF int32
	// allDefault is whether LfGlobal codes the all_default bit of the
	// colour correlation, which libjxl's decoder takes to predict B from
	// Y in any frame (ColorCorrelation in lib/jxl/chroma_from_luma.h).
	allDefault bool
}

const (
	// defaultColorFactor is the color factor that a frame has unless it
	// codes another (kDefaultColorFactor in libjxl's
	// lib/jxl/chroma_from_luma.h).
	defaultColorFactor = 84
	// maxBaseCorrelation bounds the magnitude of baseX and baseB
	// (ColorCorrelation::DecodeDC in lib/jxl/chroma_from_luma.cc).
	maxBaseCorrelation = 4
)

// ratios returns the ratios of X and of B to Y for the factors x and b,
// computed as ColorCorrelation::YtoXRatio and YtoBRatio in libjxl's
// lib/jxl/chroma_from_luma.h compute them, in the same precision.
func (c *colorCorrelation) ratios(x, b int32) (float32, float32) {
	scale := 1 / float32(c.colorFactor)
	return c.baseX + float32(float32(x)*scale), c.baseB + float32(float32(b)*scale)
}

// readVarDCT reads the fields of LfGlobal of a VarDCT frame after the
// dequantisation factors of the LF image (DecodeGlobalDCInfo in libjxl's
// lib/jxl/dec_frame.cc): the quantiser, the block context map and the
// colour correlation of the LF image.
func (g *lfGlobal) readVarDCT(r *bitReader) {
	// QuantizerParams, whose fields are at least 1.
	g.quant = quantizer{globalScale: r.u32(globalScaleDist), quantLF: r.u32(quantLFDist)}

	// The block context map (DecodeBlockCtxMap in
	// lib/jxl/entropy_coder.cc): an all_default bit, or up to 15
	// thresholds of the quantised LF samples of each channel and 15 of
	// the quantisation, and a context map of their combinations.
	bc := &g.blockCtx
	bc.numLFContexts = 1
	if r.bool() {
		*bc = defaultBlockContexts()
	} else {
		for c := range bc.lfThresholds {
			n := r.u(4)
			bc.numLFContexts *= int(n) + 1
			for range n {
				bc.lfThresholds[c] = append(bc.lfThresholds[c], unpackSigned(r.u32(lfThresholdDist)))
			}
		}
		n := r.u(4)
		for range n {
			bc.qfThresholds = append(bc.qfThresholds, r.u32(qfThresholdDist)+1)
		}
		if r.err != nil {
			return
		}
		contexts := bc.numLFContexts * (len(bc.qfThresholds) + 1)
		if contexts > maxBlockContexts {
			r.invalid("block context map of %d contexts", contexts)
			return
		}
		bc.contextMap = make([]uint8, 3*numOrders*contexts)
		bc.numContexts = readContextMap(r, bc.contextMap)
		if r.err == nil && bc.numContexts > maxBlockClusters {
			r.invalid("block context map of %d clusters", bc.numContexts)
			return
		}
	}

	// The colour correlation of the LF image (ColorCorrelation::DecodeDC
	// in lib/jxl/chroma_from_luma.cc): an all_default bit, or the colour
	// factor, the base correlations of X and B, each at most 4 in
	// magnitude, and the factors of the LF image, a byte each, biased by
	// 128. B is predicted from Y by default in every frame, XYB or not:
	// libjxl's decoder creates the map of the colour correlation with
	// its default for XYB (InitializePassesSharedState in
	// lib/jxl/passes_state.cc and ColorCorrelationMap::Create), and only
	// its encoder of JPEG files, which writes the colour correlation
	// out, asks for none.
	g.cfl = colorCorrelation{colorFactor: defaultColorFactor, baseB: 1}
	if r.bool() {
		g.cfl.allDefault = true
		return
	}
	c := &g.cfl
	c.colorFactor = r.u32(colorFactorDist)
	c.baseX = r.f16()
	if r.err == nil && (c.baseX > maxBaseCorrelation || c.baseX < -maxBaseCorrelation) {
		r.invalid("base correlation of X %g", c.baseX)
		return
	}
	c.baseB = r.f16()
	if r.err == nil && (c.baseB > maxBaseCorrelation || c.baseB < -maxBaseCorrelation) {
		r.invalid("base correlation of B %g", c.baseB)
		return
	}
	c.yToXLF = int32(r.u(8)) - 128
	c.yToBLF = int32(r.u(8)) - 128
}
