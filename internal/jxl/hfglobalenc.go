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
// that order, of the one pass of a VarDCT frame of layout d and chroma
// subsampling cs whose groups, with their varblocks and quantised HF
// coefficients, are groups, and whose block context map is bc, which
// has no thresholds: what DecodeHF reads after the sections of encodeLF.
// HfGlobal codes the RAW quantisation table raw for DCT8, or the default
// tables if raw is nil. The coefficients are coded in the orders that
// permuteOrders gives, and hfSymbols gives their symbols, which one
// entropy code that HfGlobal holds codes in every group. The sections
// are not padded.
//
// It allocates the symbols of one group at a time, at most 8 bytes for
// each of its coefficients, which it makes twice: once to count them and
// once to write them.
func encodeHF(groups []HFGroup, d *FrameDimensions, cs ChromaSubsampling, bc *blockContextMap, raw *rawQuantTable) ([]*bitWriter, error) {
	perms := permuteOrders(groups, cs)
	orders := perms.orders()
	numContexts := bc.numContexts * (numNonZeroContexts + numCoeffContexts)
	bins := make([]*valueBins, numContexts)
	for i := range groups {
		for _, s := range hfSymbols(&groups[i], bc, orders, cs) {
			if bins[s.ctx] == nil {
				bins[s.ctx] = new(valueBins)
			}
			bins[s.ctx][valueBin(s.value)]++
		}
	}
	code := newSharedCode(numContexts, bins)

	global := new(bitWriter)
	writeHFGlobal(global, d, raw, perms, code)
	sections := []*bitWriter{global}
	for i := range groups {
		w := new(bitWriter)
		if !code.write(w, hfSymbols(&groups[i], bc, orders, cs)) {
			return nil, errors.New("jxl: HF coefficient that the entropy code of the frame cannot code")
		}
		sections = append(sections, w)
	}
	return sections, nil
}

// writeHFGlobal writes HfGlobal of a VarDCT frame of layout d and one
// pass as readHFGlobal reads it: the quantisation tables, the default
// tables of every transform type or, if raw is not nil, raw for DCT8 and
// the default tables of the others; one set of histograms, in as many
// bits as the number of groups less 1 needs; the coefficient orders that
// perms permutes; and code, the entropy code of the HF coefficients of
// every group.
func writeHFGlobal(w *bitWriter, d *FrameDimensions, raw *rawQuantTable, perms *orderPermutations, code *sharedCode) {
	if raw == nil {
		w.bool(true) // the default quantisation tables
	} else {
		w.bool(false)
		raw.write(w, d)
		for range numQuantTables - 1 {
			w.u(3, quantLibrary)
		}
	}
	w.u(uint(bits.Len64(d.NumGroups()-1)), 0)
	writeCoeffOrders(w, perms)
	w.append(code.code)
}
