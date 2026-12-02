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

// HF is what the HfGlobal section and the groups of a VarDCT frame code
// (Sneyers et al. 2025, Sections 6.4 and 9.2.1): the quantised HF
// coefficients of each varblock, summed over the passes, and the Modular
// channels of the frame, which the groups complete.
type HF struct {
	// Groups holds the groups of the frame, in raster order.
	Groups []HFGroup
	// Channels are the Modular channels of the frame, its extra
	// channels, decoded from every section that codes them, with the
	// transforms of LfGlobal undone.
	Channels []Channel

	// quantTables are the encodings of the quantisation tables.
	quantTables [numQuantTables]quantEncoding
}

// DecodeHF decodes the HfGlobal section and the groups of each pass of
// the VarDCT frame fr, whose LfGlobal and LF groups DecodeLF decoded to
// lf, from codestream, for the image of headers h (FrameDecoder::
// ProcessACGlobal and ProcessACGroup in libjxl's lib/jxl/dec_frame.cc).
// It completes the Modular channels of the frame that DecodeLF began, so
// it is called once for each lf.
//
// It returns a FormatError for a malformed section and
// io.ErrUnexpectedEOF when one ends early.
//
// What it allocates is bounded by the blocks and the groups of the
// frame: the coefficients of a group, 4 bytes each, as its section of
// the first pass is decoded, and for each pass the coefficient orders of
// the transform types that the varblocks use and a context map of up to
// 7,920 bytes for each set of histograms, of which there are at most
// twice the groups.
func DecodeHF(codestream []byte, h *Headers, fr *Frame, lf *LF) (*HF, error) {
	if fr.Header.Encoding != VarDCT {
		return nil, errors.New("jxl: DecodeHF of a Modular frame")
	}
	s := lf.modular
	r, err := s.reader(fr.HFGlobal())
	if err != nil {
		return nil, err
	}
	g, err := readHFGlobal(r, s, lf)
	if err != nil {
		return nil, err
	}
	hf := &HF{quantTables: g.quantTables}
	d := &fr.Dimensions
	hf.Groups = make([]HFGroup, 0, min(d.NumGroups(), 1024))
	for p := range int(fr.Header.Passes.NumPasses) {
		for i := range int(d.NumGroups()) {
			r, err := s.reader(fr.HFGroup(p, i))
			if err != nil {
				return nil, err
			}
			if p == 0 {
				hf.Groups = append(hf.Groups, *lf.newHFGroup(fr, i))
			}
			if err := g.decodeGroup(r, &hf.Groups[i], lf, fr, p); err != nil {
				return nil, err
			}
			if err := s.decodeGroup(r, p, i); err != nil {
				return nil, err
			}
		}
	}
	s.assemble()
	if hf.Channels, err = s.finish(); err != nil {
		return nil, err
	}
	return hf, nil
}

// hfGlobal is what the HfGlobal section of a VarDCT frame codes
// (ProcessACGlobal in libjxl's lib/jxl/dec_frame.cc).
type hfGlobal struct {
	quantTables [numQuantTables]quantEncoding
	// numHistograms is the number of sets of histograms of each pass,
	// of which each group selects one.
	numHistograms int
	// numContexts is the number of contexts of the block context map, and
	// passes the coefficient orders and the entropy code of each pass.
	numContexts int
	passes      []hfPass
}

// hfPass holds the coefficient orders and the entropy code of the HF
// coefficients of a pass.
type hfPass struct {
	orders *coeffOrders
	code   *entropyCode
}

// The contexts of the HF coefficients of each set of histograms are, for
// each context of the block context map, numNonZeroContexts contexts of
// the number of non-zero coefficients of a varblock and then, for each
// again, numCoeffContexts contexts of the coefficients (Sneyers et al.
// 2025, Section 6.4.4; BlockCtxMap::NumACContexts in libjxl's
// lib/jxl/ac_context.h).
const (
	numNonZeroContexts = 37
	numCoeffContexts   = 458
)

// readHFGlobal reads the HfGlobal section of the frame of s with r, after
// the LF groups that lf holds (ProcessACGlobal in libjxl's
// lib/jxl/dec_frame.cc): the quantisation tables, the number of sets of
// histograms less 1, in as many bits as the number of groups less 1
// needs, and for each pass its coefficient orders and the entropy code
// of its HF coefficients, of the contexts of every set. The weights of
// each quantisation table that a varblock of the frame uses are
// checked.
func readHFGlobal(r *bitReader, s *sectionDecoder, lf *LF) (*hfGlobal, error) {
	fr := s.fr
	var used uint32
	for i := range lf.Groups {
		for _, v := range lf.Groups[i].Varblocks {
			used |= 1 << v.Type
		}
	}

	g := &hfGlobal{numContexts: lf.blockCtx.numContexts}
	q := readQuantTables(r, s)
	if r.err != nil {
		return nil, r.err
	}
	g.quantTables = *q
	var checked uint32
	for t := range numTransformTypes {
		i := transformQuantTable[t]
		if used&(1<<t) == 0 || checked&(1<<i) != 0 {
			continue
		}
		checked |= 1 << i
		if err := g.quantTables[i].checkWeights(int(i)); err != nil {
			return nil, err
		}
	}

	g.numHistograms = 1 + int(r.u(uint(bits.Len64(fr.Dimensions.NumGroups()-1))))
	contexts := g.numHistograms * g.numContexts * (numNonZeroContexts + numCoeffContexts)
	g.passes = make([]hfPass, fr.Header.Passes.NumPasses)
	for p := range g.passes {
		if g.passes[p].orders = readCoeffOrders(r, used); r.err != nil {
			return nil, r.err
		}
		if g.passes[p].code = readEntropyCode(r, contexts, false); r.err != nil {
			return nil, r.err
		}
	}
	return g, nil
}
