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
	"math/bits"
)

// encodeHF returns the HfGlobal section and the section of each group, in
// that order, of the one pass of an XYB VarDCT frame of header f and
// layout d, whose X, Y and B are xyb, of d.Width × d.Height samples each,
// quantised with q, and whose varblocks are each a DCT8 of quantisation
// quant: what DecodeHF reads after the sections of encodeLF. quantizeHF
// quantises the coefficients, and hfSymbols gives their symbols, which
// one entropy code that HfGlobal holds codes in every group. The
// sections are not padded. It returns an error for a quantisation that
// checkQuantization rejects, and errHFRange for a coefficient that
// quantizeHF rejects.
//
// It allocates the quantised coefficients of the frame, 12 bytes for
// each pixel rounded up to whole blocks, and the symbols of one group at
// a time, at most 8 bytes for each of its coefficients, which it makes
// twice: once to count them and once to write them.
func encodeHF(xyb *[3]Plane, f *FrameHeader, d *FrameDimensions, q quantizer, quant int32) ([]*bitWriter, error) {
	if err := checkQuantization(q, quant); err != nil {
		return nil, err
	}
	var tables [numQuantTables]quantEncoding // the defaults
	groups, err := quantizeHF(xyb, d, frameDequantizer(f, q, &tables), quant)
	if err != nil {
		return nil, err
	}
	bc := defaultBlockContexts()
	numContexts := bc.numContexts * (numNonZeroContexts + numCoeffContexts)
	bins := make([]*valueBins, numContexts)
	for i := range groups {
		for _, s := range hfSymbols(&groups[i], &bc) {
			if bins[s.ctx] == nil {
				bins[s.ctx] = new(valueBins)
			}
			bins[s.ctx][valueBin(s.value)]++
		}
	}
	code := newSharedCode(numContexts, bins)

	global := new(bitWriter)
	writeHFGlobal(global, d, code)
	sections := []*bitWriter{global}
	for i := range groups {
		w := new(bitWriter)
		if !code.write(w, hfSymbols(&groups[i], &bc)) {
			return nil, errors.New("jxl: HF coefficient that the entropy code of the frame cannot code")
		}
		sections = append(sections, w)
	}
	return sections, nil
}

// writeHFGlobal writes HfGlobal of an XYB VarDCT frame of layout d and
// one pass, whose varblocks are DCT8s, as readHFGlobal reads it: the
// default quantisation tables, one set of histograms, in as many bits as
// the number of groups less 1 needs, no permuted coefficient orders, and
// code, the entropy code of the HF coefficients of every group.
func writeHFGlobal(w *bitWriter, d *FrameDimensions, code *sharedCode) {
	w.bool(true) // the default quantisation tables
	w.u(uint(bits.Len64(d.NumGroups()-1)), 0)
	w.u32(orderDist, 0) // the default coefficient orders
	w.append(code.code)
}
