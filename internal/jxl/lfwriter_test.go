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

import "testing"

// testVarDCT is a VarDCT frame of an XYB image whose LfGlobal and LF
// group sections encode writes, for DecodeLF, and, if hf is set, its
// HfGlobal and groups, for DecodeHF; otherwise they are empty.
type testVarDCT struct {
	h *Headers
	f FrameHeader
	// lfFactors are the dequantisation factors of the LF image, coded
	// times 128 as F16, or the default ones for nil.
	lfFactors *[3]float32
	quant     quantizer
	// blockCtx writes the block context map, or its all_default bit for
	// nil, and cfl the colour correlation, or its all_default bit.
	blockCtx func(w *bitWriter)
	cfl      *colorCorrelation
	groups   []testLFGroup
	hf       *testHF
}

// testLFGroup is what the section of an LF group codes. Each stream has
// a tree of one leaf that predicts 0, so that its residuals are its
// samples.
type testLFGroup struct {
	extra uint32
	// lf holds the quantised LF image of X, Y and B, which the stream
	// codes as Y, X and B.
	lf [3]Channel
	// count is the number of varblocks coded, less 1, and types and
	// quants their transform types and quantisations, of at least count
	// + 1 each.
	count         uint32
	types, quants []int32
	sharpness     []int32
	ytox, ytob    []int32
}

// encode returns the codestream of v with what ParseHeaders and
// ParseFrame read of it.
func (v *testVarDCT) encode(t testing.TB) ([]byte, *Headers, *Frame) {
	t.Helper()
	cs := encodeHeaders(v.h)
	h, err := ParseHeaders(cs, 5)
	if err != nil {
		t.Fatal(err)
	}
	d := v.f.dimensions()

	var lf bitWriter
	lf.bool(v.lfFactors == nil)
	if v.lfFactors != nil {
		for _, f := range v.lfFactors {
			lf.f16(f * 128)
		}
	}
	lf.u32(globalScaleDist, v.quant.globalScale)
	lf.u32(quantLFDist, v.quant.quantLF)
	lf.bool(v.blockCtx == nil)
	if v.blockCtx != nil {
		v.blockCtx(&lf)
	}
	lf.bool(v.cfl == nil)
	if c := v.cfl; c != nil {
		lf.u32(colorFactorDist, c.colorFactor)
		lf.f16(c.baseX)
		lf.f16(c.baseB)
		lf.u(8, uint64(c.yToXLF+128))
		lf.u(8, uint64(c.yToBLF+128))
	}
	lf.bool(false) // no global tree; no extra channels to code

	sections := []*bitWriter{&lf}
	for i, g := range v.groups {
		var w bitWriter
		w.u(2, uint64(g.extra))
		w.modularStream(t, nil, []testNode{leaf(0)}, residuals(0, concat(g.lf[1].Pix, g.lf[0].Pix, g.lf[2].Pix)...), uint32(g.lf[1].Width))
		gd := int(d.GroupDim)
		gx, gy := i%int(d.LFGroupsX), i/int(d.LFGroupsX)
		blocks := min(gd, int(d.BlocksX)-gx*gd) * min(gd, int(d.BlocksY)-gy*gd)
		w.u(uint(bitsFor(blocks-1)), uint64(g.count))
		// The widest channel gives the row width of LZ77.
		n := int(g.count) + 1
		widest := uint32(max(n, min(gd, int(d.BlocksX)-gx*gd)))
		w.modularStream(t, nil, []testNode{leaf(0)}, residuals(0, concat(g.ytox, g.ytob, g.types[:n], g.quants[:n], g.sharpness)...), widest)
		sections = append(sections, &w)
	}
	if len(sections) != 1+int(d.NumLFGroups()) {
		t.Fatalf("%d LF groups for a frame of %d", len(v.groups), d.NumLFGroups())
	}
	if v.hf != nil {
		sections = append(sections, v.hf.sections(t, &d, v.f.Passes.NumPasses)...)
	}

	var out bitWriter
	out.frameHeader(&v.f, &h.Metadata, h.Size)
	if tocEntries(&d, v.f.Passes.NumPasses) == 1 {
		// One section, which codes the sections one after another.
		var all bitWriter
		for _, s := range sections {
			all.append(s)
		}
		all.pad()
		out.toc(uint32(len(all.b)))
		out.append(&all)
	} else {
		var sizes []uint32
		for _, s := range sections {
			s.pad()
			sizes = append(sizes, uint32(len(s.b)))
		}
		for range tocEntries(&d, v.f.Passes.NumPasses) - uint64(len(sections)) {
			sizes = append(sizes, 0)
		}
		out.toc(sizes...)
		for _, s := range sections {
			out.append(s)
		}
	}
	cs = append(cs, out.b...)
	fr, err := ParseFrame(cs, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	return cs, h, fr
}

// bitsFor returns the number of bits of v.
func bitsFor(v int) int {
	n := 0
	for ; v > 0; v >>= 1 {
		n++
	}
	return n
}

// concat returns the samples of each of vs in turn.
func concat(vs ...[]int32) []int32 {
	var out []int32
	for _, v := range vs {
		out = append(out, v...)
	}
	return out
}
