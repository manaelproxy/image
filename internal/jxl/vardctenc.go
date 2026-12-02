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

// The VarDCT encoder writes XYB VarDCT frames as DecodeLF, DecodeHF and
// ReconstructColor read them, with a deliberately restricted set of
// coding tools, for the reasons PATENTS.md gives: every varblock is a
// DCT8, every varblock of a frame has the same quantisation, the
// quantisation tables, coefficient orders and colour correlation are
// the defaults, none estimated from the image, and the frame has neither
// the Gabor-like transform nor the edge-preserving filter. This file
// writes the frame header, its table of contents and LfGlobal,
// lfgroupenc.go the LF groups, hfglobalenc.go HfGlobal and hfgroupenc.go
// the HF coefficients of the groups.

// writeVarDCTFrame writes the only frame of an XYB image of metadata m and
// the given size, whose X, Y and B are xyb, of size.Width × size.Height
// samples each: the header of vardctFrameHeader, its table of contents
// and the sections of encodeLF and encodeHF, quantised with q and with
// quantisation quant for every varblock. A frame of one section holds
// them one after another, and each section of a frame of several is
// padded to a byte boundary. It returns the errors of encodeLF and
// encodeHF, and an error for a section too large for the table of
// contents, having written nothing.
func writeVarDCTFrame(w *bitWriter, m *ImageMetadata, size Dimensions, xyb *[3]Plane, q quantizer, quant int32) error {
	f := vardctFrameHeader(m, size)
	d := f.dimensions()
	lf, err := encodeLF(xyb, &d, q, quant)
	if err != nil {
		return err
	}
	hf, err := encodeHF(xyb, &f, &d, q, quant)
	if err != nil {
		return err
	}
	sections := append(lf, hf...)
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
	head.frameHeader(&f, m, size)
	if err := writeTOC(&head, sizes, nil); err != nil {
		return err
	}
	w.append(&head)
	w.append(&body)
	return nil
}

// vardctFrameHeader returns the header of the only frame of an XYB image
// of metadata m and the given size: a VarDCT frame of one pass, groups of
// 256 and the default X and B quantisation scales, 3 and 2, that
// replaces the canvas and is the last, with neither restoration filter
// and the adaptive smoothing of its LF image left on, as a decoder
// applies it by default.
func vardctFrameHeader(m *ImageMetadata, size Dimensions) FrameHeader {
	f := losslessFrameHeader(m, size, 1)
	f.Encoding = VarDCT
	f.ColorTransform = ColorTransformXYB
	f.XQMScale, f.BQMScale = 3, 2
	return f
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

// writeVarDCTLFGlobal writes LfGlobal of an XYB VarDCT frame of an image
// without extra channels, as readLFGlobal and readVarDCT read it: the
// default LF dequantisation factors, the quantiser q, the default block
// context map and the default colour correlation, and no global tree.
// The global Modular stream of a frame without extra channels codes
// nothing, not even its group header.
func writeVarDCTLFGlobal(w *bitWriter, q quantizer) {
	w.bool(true) // the default LF dequantisation factors
	w.u32(globalScaleDist, q.globalScale)
	w.u32(quantLFDist, q.quantLF)
	w.bool(true)  // the default block context map
	w.bool(true)  // the default colour correlation
	w.bool(false) // no global tree
}

// encodeLF returns the LfGlobal section and the section of each LF group,
// in that order, of an XYB VarDCT frame of layout d, whose X, Y and B are
// xyb, of d.Width × d.Height samples each, quantised with q, and whose
// varblocks are each a DCT8 of quantisation quant: what DecodeLF reads.
// The sections are not padded, so that a frame of one section can code
// them one after another. It returns an error for a quantisation that
// checkQuantization rejects, and errLFRange for an LF sample that it
// quantises beyond maxLFSample or that is not finite.
func encodeLF(xyb *[3]Plane, d *FrameDimensions, q quantizer, quant int32) ([]*bitWriter, error) {
	if err := checkQuantization(q, quant); err != nil {
		return nil, err
	}
	var means [3]Plane
	for c := range means {
		means[c] = lfMeans(&xyb[c], d)
	}
	lf, err := quantizeLF(&means, &q)
	if err != nil {
		return nil, err
	}
	global := new(bitWriter)
	writeVarDCTLFGlobal(global, q)
	sections := []*bitWriter{global}
	for i := range int(d.NumLFGroups()) {
		w := new(bitWriter)
		writeLFGroup(w, d, i, &lf, quant)
		sections = append(sections, w)
	}
	return sections, nil
}
