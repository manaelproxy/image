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
	"math"
)

// The VarDCT encoder writes XYB VarDCT frames as DecodeLF, DecodeHF and
// ReconstructColor read them, with a deliberately restricted set of
// coding tools, for the reasons PATENTS.md gives: every varblock is a
// DCT of 8 to 32 pixels a side, of one or two squares, every varblock of
// a frame has the same quantisation, the quantisation tables are the
// defaults, none estimated from the image, the coefficient orders are
// sorted by the counts of non-zero coefficients of the frame, the colour
// correlation of each tile is fitted by robust least squares, and the
// frame has neither the Gabor-like transform nor the edge-preserving
// filter. This file writes the headers of an XYB image, the frame
// header, its table of contents and LfGlobal, fits the colour
// correlation of each tile, and maps a quality to the quantiser;
// varblockenc.go chooses the varblocks, idctenc.go transforms them,
// hfgroupenc.go quantises them and gives the symbols of their HF
// coefficients, lfgroupenc.go writes the LF groups, coefforderenc.go
// permutes the coefficient orders, hfglobalenc.go HfGlobal and the
// groups, and the Modular encoder the extra channels.

// writeVarDCTFrame writes a frame of header f, which vardctFrameHeader
// returns, of an XYB image of metadata m and the given size, whose X, Y
// and B are xyb, of size.Width × size.Height samples each, and whose
// extra channels, of the size of the image, are extra: the header, its
// table of contents and the sections of encodeLF and encodeHF, of the varblocks that quantizeHF
// chooses and quantises, quantised with q and with quantisation quant
// for every varblock, with the Modular streams of encodeExtraChannels
// written where each section codes them. patches, if not nil, is the
// patch dictionary LfGlobal codes first, before the LF factors. A frame
// of one section holds them one after another, and each section of a
// frame of several is padded to a byte boundary. It returns an error for
// a quantisation that checkQuantization rejects, the errors of
// quantizeHF, encodeLF and encodeHF, and an error for a section too
// large for the table of contents, having written nothing.
func writeVarDCTFrame(w *bitWriter, f *FrameHeader, m *ImageMetadata, size Dimensions, xyb *[3]Plane, extra []Channel, q quantizer, quant int32, patches *bitWriter) error {
	if err := checkQuantization(q, quant); err != nil {
		return err
	}
	d := f.dimensions()
	var tables [numQuantTables]quantEncoding // the defaults
	qf, err := quantizeHF(xyb, &d, frameDequantizer(f, q, &tables), q.lfSteps(&defaultLFFactors), quant)
	if err != nil {
		return err
	}
	lf, err := encodeLF(qf, &d, q, quant)
	if err != nil {
		return err
	}
	bc := defaultBlockContexts()
	hf, err := encodeHF(qf.groups, &d, f.ChromaSubsampling, &bc, nil)
	if err != nil {
		return err
	}
	sections := append(lf, hf...)
	// The patch dictionary is the first thing LfGlobal codes, before the
	// LF factors that encodeLF wrote at the start of the section.
	if patches != nil {
		pre := new(bitWriter)
		pre.append(patches)
		pre.append(sections[0])
		sections[0] = pre
	}
	// LfGlobal ends with the global tree and stream, and each group with
	// its stream after the final state of ANS (Sneyers et al. 2025,
	// Section 9.1.1); the LF groups code none of the channels of the
	// size of the frame.
	global, streams := encodeExtraChannels(extra, &d, encodedBits(m))
	sections[0].append(global)
	for i, s := range streams {
		if s != nil {
			sections[i].append(s)
		}
	}
	return writeFrameSections(w, f, m, size, sections)
}

// writeFrameSections writes the frame of header f, of an image of
// metadata m and the given size, whose sections are sections, in the
// order of the table of contents: the frame header, the table of
// contents and the sections. A frame of one section holds them one after
// another, and each section of a frame of several is padded to a byte
// boundary. It returns an error for a section too large for the table of
// contents, having written nothing.
func writeFrameSections(w *bitWriter, f *FrameHeader, m *ImageMetadata, size Dimensions, sections []*bitWriter) error {
	d := f.dimensions()
	var body bitWriter
	var sizes []uint32
	if tocEntries(&d, 1) == 1 {
		for _, s := range sections {
			body.append(s)
		}
		body.pad()
		sizes = []uint32{uint32(min(uint64(len(body.b)), maxSectionSize+1))}
	} else {
		for _, s := range sections {
			s.pad()
			sizes = append(sizes, uint32(min(uint64(len(s.b)), maxSectionSize+1)))
			body.append(s)
		}
	}
	// A size past maxSectionSize stays past it, for writeTOC to reject.
	var head bitWriter
	head.frameHeader(f, m, size)
	if err := writeTOC(&head, sizes, nil); err != nil {
		return err
	}
	w.append(&head)
	w.append(&body)
	return nil
}

// encodeExtraChannels returns what the Modular streams of an XYB VarDCT
// frame of layout d code of its extra channels extra, each of the size
// of the frame and of at most bits bits, losslessly, as the Modular
// encoder codes them in a frame of the same groups (ModularFrameDecoder
// in libjxl's lib/jxl/dec_modular.cc reads them): what LfGlobal codes
// after the colour correlation, the global tree of the frame, if it has
// one, and the global stream, and the stream of each other section, by
// its index in Frame.Sections, or nil for a section that codes none.
// Nothing is padded. The global stream of a frame without extra channels
// codes nothing, not even its group header, and that of a frame of one
// group codes every channel; a frame of several groups codes each
// channel in the groups, which groupEncoder writes.
func encodeExtraChannels(extra []Channel, d *FrameDimensions, bits uint32) (*bitWriter, []*bitWriter) {
	if len(extra) != 0 && d.NumGroups() != 1 {
		e := &groupEncoder{chans: extra, bits: bits}
		return e.streams(d)
	}
	global := new(bitWriter)
	global.bool(false) // no global tree
	if len(extra) != 0 {
		stream, _ := chooseStream(extra, 0, 0, bits, false)
		global.append(stream)
	}
	return global, nil
}

// vardctFrameHeader returns the header of the only frame of an XYB image
// of metadata m and the given size, or of a frame of an animation once
// its duration is set and, but for the last, IsLast is cleared: a
// VarDCT frame of one pass, groups of 256 and the default X and B
// quantisation scales, 3 and 2, that replaces the canvas and is the
// last, with neither restoration filter and the adaptive smoothing of
// its LF image left on, as a decoder applies it by default.
func vardctFrameHeader(m *ImageMetadata, size Dimensions) FrameHeader {
	f := losslessFrameHeader(m, size, 1)
	f.Encoding = VarDCT
	f.ColorTransform = ColorTransformXYB
	f.XQMScale, f.BQMScale = 3, 2
	return f
}

// maxGlobalScale is the largest global scale that LfGlobal codes.
const maxGlobalScale = 8193 + 1<<16 - 1

// encodeXYBImage returns a bare codestream of the headers h of an XYB
// image and its only frame, which writeXYBFrame writes from the linear R,
// G and B rgb, of the size of the image each and with 1 the white of its
// intensity target, converted to XYB in place, and from its extra
// channels extra, with the quantiser q and quantisation quant, after the
// headers that writeXYBHeaders writes. It returns the errors of
// writeVarDCTFrame.
func encodeXYBImage(h *Headers, rgb *[3]Plane, extra []Channel, q quantizer, quant int32) ([]byte, error) {
	var w bitWriter
	writeXYBHeaders(&w, h)
	f := vardctFrameHeader(&h.Metadata, h.Size)
	if err := writeXYBFrame(&w, h, &f, rgb, extra, q, quant); err != nil {
		return nil, err
	}
	return w.b, nil
}

// writeXYBHeaders writes the headers h of an XYB image: the signature,
// the size, the metadata and the default inverse XYB transform, as
// ParseHeaders reads them (Sneyers et al. 2025, Section 3.1), padded to
// a byte boundary.
func writeXYBHeaders(w *bitWriter, h *Headers) {
	w.u(8, uint64(signature[0]))
	w.u(8, uint64(signature[1]))
	w.size(h.Size)
	w.metadata(h.Metadata)
	w.transform(CustomTransformData{}, true)
	w.pad()
}

// writeXYBFrame writes the frame of header f of an XYB image of headers
// h, which writeVarDCTFrame writes from the linear R, G and B rgb, of the
// size of the image each and with 1 the white of its intensity target,
// converted to XYB in place, and from its extra channels extra, with the
// quantiser q and quantisation quant. It returns the errors of
// writeVarDCTFrame.
func writeXYBFrame(w *bitWriter, h *Headers, f *FrameHeader, rgb *[3]Plane, extra []Channel, q quantizer, quant int32) error {
	m := &h.Metadata
	linearToXYB(rgb, m.ToneMapping.IntensityTarget)
	return writeVarDCTFrame(w, f, m, h.Size, rgb, extra, q, quant, nil)
}

// errQuantizer is returned for a quantiser that the encoder cannot write.
var errQuantizer = errors.New("jxl: quantiser that cannot be coded")

// checkQuantization returns an error for a quantiser q whose fields are
// out of the range of their coding, or for a quantisation of the
// varblocks that is not from 1 to maxQuant.
func checkQuantization(q quantizer, quant int32) error {
	if q.globalScale == 0 || !u32Fits(globalScaleDist, q.globalScale) ||
		q.quantLF == 0 || !u32Fits(quantLFDist, q.quantLF) {
		return errQuantizer
	}
	if quant < 1 || quant > maxQuant {
		return fmt.Errorf("jxl: quantisation %d of a varblock", quant)
	}
	return nil
}

// writeVarDCTLFGlobal writes LfGlobal of an XYB VarDCT frame up to its
// Modular streams, as readLFGlobal and readVarDCT read it: the default
// LF dequantisation factors, the quantiser q, the default block context
// map and the default colour correlation, whose colour factor of 84,
// which gives the factors of the tiles their steps, made the files
// smaller on the benchmark corpus than finer ones did.
// encodeExtraChannels gives the rest.
func writeVarDCTLFGlobal(w *bitWriter, q quantizer) {
	w.bool(true) // the default LF dequantisation factors
	w.u32(globalScaleDist, q.globalScale)
	w.u32(quantLFDist, q.quantLF)
	w.bool(true) // the default block context map
	w.bool(true) // the default colour correlation
}

// colorTiles holds the factors of the colour correlation of X and of B
// of each tile of colorTileBlocks × colorTileBlocks blocks of a frame,
// tilesX across, row by row, as the HF metadata codes them.
type colorTiles struct {
	tilesX int
	x, b   []int32
}

// Constants of fitTile, each chosen once on the benchmark corpus with
// BenchmarkJXLSize, the same for every tile, image and quality.
const (
	// colorRidge is the weight, in squared steps, with which fitTile
	// pulls the ratios of a tile towards those of the default colour
	// correlation: the fit takes it as that much more of a dequantised Y
	// whose X and B the default ratios predict exactly. A tile whose Y
	// holds little keeps the default factors, which the decoder
	// predicts better than a ratio fitted to a few coefficients, and
	// whose HF metadata codes them in fewer bits.
	colorRidge = 128
	// colorHuberSteps is the error, in steps, beyond which fitTile
	// weighs an error by its magnitude rather than its square, and
	// colorFitIterations the number of times it fits the ratio again
	// with the weights of the errors of the ratio before.
	colorHuberSteps    = 0.25
	colorFitIterations = 4
)

// fitTile sets the factors of the colour correlation of the tile whose
// first block is at tx, ty from vbs, the varblocks chosen for it, and
// quantises their X and B again with them, which hfEncoder chose and
// quantised with the default ratios (Sneyers et al. 2025, Section 6.3).
// Y, which the decoder does not predict, is quantised as it was.
//
// For each of X and B, the ratio r to Y minimises
//
//	Σ_k ρ((c_k − r·ŷ_k) / s_k) + colorRidge · (r − r₀)²
//
// over the HF coefficients c_k of the channel in the varblocks, ŷ_k the
// dequantised Y at the same position, which the decoder multiplies by
// the ratio, s_k the step of the channel at it, so that each error is
// counted in steps, as quantisation counts it, and r₀ the ratio of the
// default colour correlation. ρ is Huber's loss, the square of an error
// up to colorHuberSteps and linear beyond it, so that the few large
// coefficients, whose quantisation error the ratio hardly changes, do
// not pull the ratio away from the many small ones that the dead zone
// sets to 0, whose error is all that the ratio leaves of them. The
// ratio is found by iteratively reweighted least squares from r₀: each
// of colorFitIterations steps solves the weighted least squares
//
//	r = (Σ_k w_k·c_k·ŷ_k / s_k² + colorRidge·r₀) / (Σ_k w_k·ŷ_k² / s_k² + colorRidge)
//
// with w_k = min(1, colorHuberSteps / |e_k|) for the error e_k, in
// steps, of the ratio of the step before. colorFactorOf rounds the
// ratio to the nearest factor of a byte that the HF metadata codes. It
// returns errHFRange for a coefficient beyond maxHFCoefficient or that
// is not finite.
func (e *hfEncoder) fitTile(tx, ty int, vbs []codedVarblock) error {
	// The HF coefficients of X and B and the dequantised Y of the
	// varblocks, one after another.
	off := 0
	for i := range vbs {
		cv := &vbs[i]
		bw, bh := cv.v.Type.Blocks()
		size := 64 * bw * bh
		steps, err := e.stepsOf(cv.v.Type)
		if err != nil {
			return err
		}
		// The quantised Y is 0 at the lowest frequencies, which are left
		// to the LF image, and so is the dequantised Y.
		yRec := e.fit[1][off : off+size]
		for k, q := range cv.q[1] {
			yRec[k] = e.dq.bias(1, q) * steps[1][k]
		}
		for _, c := range [...]int{0, 2} {
			forwardDCT(&e.xyb[c], 8*cv.v.X, 8*cv.v.Y, 8*bh, 8*bw, e.fit[c][off:off+size], e.fitScratch)
		}
		off += size
	}
	tile := ty/colorTileBlocks*e.tiles.tilesX + tx/colorTileBlocks
	factors := [3]*int32{&e.tiles.x[tile], nil, &e.tiles.b[tile]}
	bases := [3]float32{e.cfl.baseX, 0, e.cfl.baseB}
	for _, c := range [...]int{0, 2} {
		r0 := float64(bases[c])
		r := r0
		for range colorFitIterations {
			var cy, yy float64
			off := 0
			for i := range vbs {
				size := len(vbs[i].q[c])
				steps, err := e.stepsOf(vbs[i].v.Type)
				if err != nil {
					return err
				}
				st, coeffs, yRec := steps[c], e.fit[c][off:off+size], e.fit[1][off:off+size]
				for k, y := range yRec {
					if y == 0 {
						continue
					}
					s, v, y := float64(st[k]), float64(coeffs[k]), float64(y)
					w := 1 / (s * s)
					if d := math.Abs(v-r*y) / s; d > colorHuberSteps {
						w *= colorHuberSteps / d
					}
					cy += w * v * y
					yy += w * y * y
				}
				off += size
			}
			r = (cy + colorRidge*r0) / (yy + colorRidge)
		}
		*factors[c] = colorFactorOf(r, r0, &e.cfl)
	}
	xRatio, bRatio := e.cfl.ratios(e.tiles.x[tile], e.tiles.b[tile])
	ratios := [3]float32{xRatio, 0, bRatio}
	off = 0
	for i := range vbs {
		cv := &vbs[i]
		bw, bh := cv.v.Type.Blocks()
		size := 64 * bw * bh
		small, large := min(bw, bh), max(bw, bh)
		w := 8 * large
		steps, err := e.stepsOf(cv.v.Type)
		if err != nil {
			return err
		}
		yRec := e.fit[1][off : off+size]
		for _, c := range [...]int{0, 2} {
			coeffs, q, st := e.fit[c][off:off+size], cv.q[c], steps[c]
			// The lowest frequencies, the first large of each of the
			// first small rows, are left as they are, at 0.
			for a := range 8 * small {
				k := a * w
				if a < small {
					k += large
				}
				if _, err := e.quantize(c, ratios[c], coeffs[k:(a+1)*w], q[k:(a+1)*w], st[k:(a+1)*w], yRec[k:(a+1)*w]); err != nil {
					return err
				}
			}
		}
		off += size
	}
	return nil
}

// colorFactorOf returns the factor of a byte, of the colour correlation
// cfl, of the ratio r of a channel whose base is base: (r − base) ·
// colorFactor rounded to the nearest integer and clamped to -128 to 127,
// or 0, the default, if it is not a number.
func colorFactorOf(r, base float64, cfl *colorCorrelation) int32 {
	f := math.Round((r - base) * float64(cfl.colorFactor))
	if math.IsNaN(f) {
		return 0
	}
	return int32(min(max(f, -128), 127))
}

// encodeLF returns the LfGlobal section, up to its Modular streams, and
// the section of each LF group, in that order, of an XYB VarDCT frame of
// layout d, quantised with q, whose LF image and varblocks, each of
// quantisation quant, quantizeHF gives as qf: what DecodeLF reads. The
// sections are not padded, so that a frame of one section can code them
// one after another. It returns errLFRange for an LF sample that it
// quantises beyond maxLFSample or that is not finite.
func encodeLF(qf *quantizedFrame, d *FrameDimensions, q quantizer, quant int32) ([]*bitWriter, error) {
	lf, err := quantizeLF(&qf.lf, &q)
	if err != nil {
		return nil, err
	}
	global := new(bitWriter)
	writeVarDCTLFGlobal(global, q)
	sections := []*bitWriter{global}
	for i := range int(d.NumLFGroups()) {
		w := new(bitWriter)
		writeLFGroup(w, d, ChromaSubsampling{}, i, &lf, qf.types, &qf.tiles, quant)
		sections = append(sections, w)
	}
	return sections, nil
}

// Constants of qualityQuantizer.
const (
	// lfQuantization is the LF quantisation of every frame, which the
	// global scale divides, so that the steps of the LF image scale with
	// it alone.
	lfQuantization = 128
	// hfStepPerDistance is the ratio of the scale of the steps of the HF
	// coefficients to the distance, and lfStepPerDistance and
	// lfStepExponent give that of the LF image.
	hfStepPerDistance = 1.0
	lfStepPerDistance = 0.75
	lfStepExponent    = 0.85
)

// qualityDistance returns the distance of a quality from 1 to 100, the
// error that the encoder aims at, in multiples of a just noticeable
// difference, as libjxl maps the quality of cjxl -q to it
// (JxlEncoderDistanceFromQuality in lib/jxl/encode.cc), so that a quality
// means about what it means to cjxl: 0.1 at 100, growing by 0.09 for each
// step below it down to 30, where it is 6.4, and 6.4 + 2.5^((30 −
// quality) / 5) / 6.25 below 30, 38.9 at 1.
func qualityDistance(quality int) float64 {
	if quality >= 30 {
		return 0.1 + float64(100-quality)*0.09
	}
	return 6.4 + math.Pow(2.5, float64(30-quality)/5)/6.25
}

// qualityQuantizer returns the quantiser of the frame and the quantisation
// of every varblock for a quality from 1 to 100, which qualityDistance
// maps to a distance d. The steps of the HF coefficients are the weights
// of the default quantisation tables scaled by s_HF = hfStepPerDistance ·
// d, and those of the LF image the default LF dequantisation factors
// scaled by s_LF = lfStepPerDistance · d^lfStepExponent, which grows more
// slowly, since an error of the LF image spreads over a whole block. The
// decoder scales them by 2^16 / (G · Q) and 2^16 / (G · L), for the
// global scale G, the quantisation Q of the varblocks and the LF
// quantisation L (Sneyers et al. 2025, Section 6.3). L is
// lfQuantization, G is 2^16 / (L · s_LF) and Q is L · s_LF / s_HF, each
// rounded to the nearest integer: as the quality falls, G does not rise
// and Q does not rise, so that no step falls. The output then shrinks and
// its error grows as the quality falls, but for the rounding of a
// coefficient that a coarser step may bring nearer by chance.
func qualityQuantizer(quality int) (quantizer, int32) {
	d := qualityDistance(quality)
	hf := hfStepPerDistance * d
	lf := lfStepPerDistance * math.Pow(d, lfStepExponent)
	g := math.Round(globalScaleDenominator / (lfQuantization * lf))
	quant := math.Round(lfQuantization * lf / hf)
	q := quantizer{
		globalScale: uint32(min(max(g, 1), maxGlobalScale)),
		quantLF:     lfQuantization,
	}
	return q, int32(min(max(quant, 1), maxQuant))
}
