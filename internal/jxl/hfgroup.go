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
	"math"
	"math/bits"
)

// An HFGroup holds the quantised HF coefficients of the varblocks of a
// group of a VarDCT frame, summed over the passes (Sneyers et al. 2025,
// Sections 6.4 and 9.2.1).
type HFGroup struct {
	// X0 and Y0 are the position of the group in the frame, in 8×8
	// blocks, and Width and Height its size, of at most a group in each
	// direction.
	X0, Y0, Width, Height int
	// Varblocks are the varblocks of the group, in the raster order of
	// their first block, as the LF group holds them.
	Varblocks []Varblock
	// Coeffs holds the coefficients of X, Y and B, or of Cb, Y and Cr in
	// a YCbCr frame. Each channel holds those of each varblock that it
	// codes, in the order of Varblocks: every varblock, but in a channel
	// that is subsampled, those whose first block is at a multiple of
	// the subsampling. A varblock of W × H blocks takes 64·W·H of them,
	// those of the matrix of 8·min(W, H) rows and 8·max(W, H) columns,
	// row by row, of which a varblock taller than wide is the transpose.
	// The lowest frequencies, the first min(W, H) rows of the first
	// max(W, H) columns, which the LF image gives, are 0.
	Coeffs [3][]int32
}

// newHFGroup returns group i of frame fr, with the varblocks that the LF
// group around it holds and room for their coefficients.
func (lf *LF) newHFGroup(fr *Frame, i int) *HFGroup {
	d := &fr.Dimensions
	gd := int(d.GroupDim)
	gb := gd / 8
	g := &HFGroup{X0: i % int(d.GroupsX) * gb, Y0: i / int(d.GroupsX) * gb}
	g.Width = min(gb, int(d.BlocksX)-g.X0)
	g.Height = min(gb, int(d.BlocksY)-g.Y0)
	lg := &lf.Groups[g.Y0/gd*int(d.LFGroupsX)+g.X0/gd]
	for y := g.Y0; y < g.Y0+g.Height; y++ {
		for x := g.X0; x < g.X0+g.Width; x++ {
			v := lg.Varblocks[lg.varblock[(y-lg.Y0)*lg.Width+x-lg.X0]]
			if v.X == x && v.Y == y {
				g.Varblocks = append(g.Varblocks, v)
			}
		}
	}
	cs := fr.Header.ChromaSubsampling
	for c := range g.Coeffs {
		n := 0
		for _, v := range g.Varblocks {
			if codes(cs, c, v) {
				bw, bh := v.Type.Blocks()
				n += 64 * bw * bh
			}
		}
		g.Coeffs[c] = make([]int32, n)
	}
	return g
}

// codes reports whether channel c, at chroma subsampling cs, codes the
// coefficients of varblock v: whether its first block is at a multiple
// of the subsampling of c.
func codes(cs ChromaSubsampling, c int, v Varblock) bool {
	return v.X&(1<<cs.HShift(c)-1) == 0 && v.Y&(1<<cs.VShift(c)-1) == 0
}

// hfChannels is the order in which a varblock codes its channels: Y,
// then X, then B.
var hfChannels = [3]int{1, 0, 2}

// decodeGroup decodes the HF coefficients that group g codes in pass p of
// frame fr, whose LF groups lf holds, with r, the reader of its section,
// and adds them to those of the passes before, shifted by the shift of
// the pass (Sneyers et al. 2025, Sections 6.4.3, 6.4.4 and 9.2.1;
// DecodeGroup and DecodeACVarBlock in libjxl's lib/jxl/dec_group.cc).
// The section selects a set of histograms, in as many bits as their
// number less 1 needs, and then codes each varblock in raster order of
// its first block, each channel that codes it in turn, Y first. Its
// symbols end with the final ANS state, before the Modular channels of
// the frame that the group codes in the pass.
func (hg *hfGlobal) decodeGroup(r *bitReader, g *HFGroup, lf *LF, fr *Frame, p int) error {
	set := 0
	if n := bits.Len(uint(hg.numHistograms - 1)); n > 0 {
		set = int(r.u(uint(n)))
	}
	if r.err == nil && set >= hg.numHistograms {
		r.invalid("histogram set %d of %d", set, hg.numHistograms)
	}
	if r.err != nil {
		return r.err
	}
	pass := &hg.passes[p]
	bd := &blockDecoder{
		r: r, d: newSymbolDecoder(r, pass.code, 0), orders: pass.orders, bc: &lf.blockCtx,
		ctxOffset: set * hg.numContexts * (numNonZeroContexts + numCoeffContexts),
		shift:     uint(fr.Header.Passes.Shift[p]),
	}

	// The number of non-zero coefficients of each block of each channel,
	// at its subsampling, of the varblocks decoded so far in the pass.
	cs := fr.Header.ChromaSubsampling
	var nonZeros [3][]int32
	var strides [3]int
	for c := range nonZeros {
		strides[c] = (g.Width + 1<<cs.HShift(c) - 1) >> cs.HShift(c)
		nonZeros[c] = make([]int32, strides[c]*((g.Height+1<<cs.VShift(c)-1)>>cs.VShift(c)))
	}

	d := &fr.Dimensions
	gd := int(d.GroupDim)
	var offsets [3]int
	for _, v := range g.Varblocks {
		lg := &lf.Groups[v.Y/gd*int(d.LFGroupsX)+v.X/gd]
		lfCtx := int(lg.lfContexts[(v.Y-lg.Y0)*lg.Width+v.X-lg.X0])
		bw, bh := v.Type.Blocks()
		for _, c := range hfChannels {
			if !codes(cs, c, v) {
				continue
			}
			n := 64 * bw * bh
			nz := blockNonZeros{
				counts: nonZeros[c], stride: strides[c],
				x: (v.X - g.X0) >> cs.HShift(c), y: (v.Y - g.Y0) >> cs.VShift(c), w: bw, h: bh,
			}
			if err := bd.decodeVarblock(g.Coeffs[c][offsets[c]:offsets[c]+n], v, c, lfCtx, &nz); err != nil {
				return err
			}
			offsets[c] += n
		}
	}
	bd.d.checkFinalState(r)
	return r.err
}

// blockDecoder decodes the HF coefficients of the varblocks of a group in
// a pass with d, in the coefficient orders and with the block context
// map of the frame, in the contexts of a set of histograms from
// ctxOffset, and adds them shifted by shift.
type blockDecoder struct {
	r         *bitReader
	d         *symbolDecoder
	orders    *coeffOrders
	bc        *blockContextMap
	ctxOffset int
	shift     uint
}

// blockNonZeros locates a varblock of w × h blocks at x, y in the numbers
// of non-zero coefficients of the blocks of a channel of its group,
// counts, stride to a row.
type blockNonZeros struct {
	counts     []int32
	stride     int
	x, y, w, h int
}

// predict returns the prediction of the number of non-zero coefficients
// of each block of the varblock from those of the blocks to the left and
// above its first block, the mean of both rounded up, either alone at an
// edge of the group, and 32 for its first block (Sneyers et al. 2025,
// Section 6.4.4; PredictFromTopAndLeft in libjxl's
// lib/jxl/entropy_coder.h).
func (nz *blockNonZeros) predict() int32 {
	at := nz.y*nz.stride + nz.x
	switch {
	case nz.x == 0 && nz.y == 0:
		return 32
	case nz.x == 0:
		return nz.counts[at-nz.stride]
	case nz.y == 0:
		return nz.counts[at-1]
	}
	return (nz.counts[at-nz.stride] + nz.counts[at-1] + 1) / 2
}

// set gives each block of the varblock the share n of its non-zero
// coefficients.
func (nz *blockNonZeros) set(n int32) {
	for y := nz.y; y < nz.y+nz.h; y++ {
		for x := nz.x; x < nz.x+nz.w; x++ {
			nz.counts[y*nz.stride+x] = n
		}
	}
}

// decodeVarblock decodes the HF coefficients of channel c of varblock v,
// whose LF image gives the LF context lfCtx, and adds them to coeffs
// (DecodeACVarBlock in libjxl's lib/jxl/dec_group.cc). It reads the
// number of its non-zero coefficients, at most the coefficients but the
// lowest frequencies, in a context of the prediction of nz, and then the
// coefficients in its coefficient order, after the lowest frequencies,
// each in a context of its position, of the non-zero coefficients left
// and of whether the coefficient before was 0, until none is left.
func (bd *blockDecoder) decodeVarblock(coeffs []int32, v Varblock, c, lfCtx int, nz *blockNonZeros) error {
	r := bd.r
	covered := nz.w * nz.h
	logCovered := uint(bits.TrailingZeros(uint(covered)))
	size := 64 * covered
	ord := transformOrder[v.Type]
	order := bd.orders[ord][c]
	blockCtx := bd.bc.context(c, int(ord), v.Quant, lfCtx)
	numCtx := bd.bc.numContexts

	predicted := nz.predict()
	nonZeros := int(bd.d.readUint(r, bd.ctxOffset+nonZeroContext(predicted)*numCtx+blockCtx))
	if r.err != nil {
		return r.err
	}
	if nonZeros > size-covered {
		r.invalid("%d non-zero HF coefficients in a varblock of %d", nonZeros, size-covered)
		return r.err
	}
	nz.set(int32((nonZeros + covered - 1) >> logCovered))

	histo := bd.ctxOffset + numCtx*numNonZeroContexts + numCoeffContexts*blockCtx
	prev := 1
	if nonZeros > size/16 {
		prev = 0
	}
	for k := covered; k < size && nonZeros > 0; k++ {
		if nonZeros > size-k {
			r.invalid("%d non-zero HF coefficients left for %d", nonZeros, size-k)
			return r.err
		}
		ctx := histo + coeffContext(nonZeros, k, covered, logCovered, prev)
		u := bd.d.readUint(r, ctx)
		if r.err != nil {
			return r.err
		}
		if u != 0 {
			at := order[k]
			sum := int64(coeffs[at]) + int64(unpackSigned(u))<<bd.shift
			if sum < math.MinInt32 || sum > math.MaxInt32 {
				r.invalid("HF coefficient %d of more than 32 bits", sum)
				return r.err
			}
			coeffs[at] = int32(sum)
			prev = 1
			nonZeros--
		} else {
			prev = 0
		}
	}
	if nonZeros != 0 {
		r.invalid("%d non-zero HF coefficients left at the end of a varblock", nonZeros)
	}
	return r.err
}

// context returns the context of the block context map of channel c of
// a varblock of coefficient order ord and quantisation quant whose LF
// samples give the LF context lfCtx (Sneyers et al. 2025, Section 6.4.4;
// BlockCtxMap::Context in libjxl's lib/jxl/ac_context.h): the map is
// indexed by the channel, Y first, the order, the range of the
// quantisation among the thresholds and the LF context, in mixed radix.
func (bc *blockContextMap) context(c, ord int, quant int32, lfCtx int) int {
	qfCtx := 0
	for _, t := range bc.qfThresholds {
		if uint32(quant) > t {
			qfCtx++
		}
	}
	idx := hfChannelIndex[c]*numOrders + ord
	idx = idx*(len(bc.qfThresholds)+1) + qfCtx
	return int(bc.contextMap[idx*bc.numLFContexts+lfCtx])
}

// hfChannelIndex is the index of each of X, Y and B in the block context
// map.
var hfChannelIndex = [3]int{1, 0, 2}

// nonZeroContext returns the context, among numNonZeroContexts, of the
// number of non-zero coefficients of a varblock predicted to be
// predicted, at most 64 (BlockCtxMap::NonZeroContext in libjxl's
// lib/jxl/ac_context.h): one for each prediction below 8, and one for
// each 2 above.
func nonZeroContext(predicted int32) int {
	p := int(min(predicted, 64))
	if p < 8 {
		return p
	}
	return 4 + p/2
}

// coeffContext returns the context, among numCoeffContexts, of the
// coefficient at position k of the coefficient order of a varblock of
// covered blocks, 2^logCovered, with nonZeros non-zero coefficients left
// to decode, of which prev says whether the one before was non-zero
// (Sneyers et al. 2025, Section 6.4.4; ZeroDensityContext in libjxl's
// lib/jxl/ac_context.h). The position and the non-zero coefficients left
// are those of one block, and the two give one of 229 contexts.
func coeffContext(nonZeros, k, covered int, logCovered uint, prev int) int {
	n := (nonZeros + covered - 1) >> logCovered
	k >>= logCovered
	return (int(coeffNonZeroContext[n])+int(coeffPositionContext[k]))*2 + prev
}

// coeffPositionContext is the context of a position in the coefficient
// order of a block, from 1 to 63 (kCoeffFreqContext in libjxl's
// lib/jxl/ac_context.h), and coeffNonZeroContext the offset of the
// contexts of a number of non-zero coefficients left, from 1 to 63
// (kCoeffNumNonzeroContext): position 0 and no coefficients left have
// none.
var (
	coeffPositionContext = [64]uint8{
		0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14,
		15, 15, 16, 16, 17, 17, 18, 18, 19, 19, 20, 20, 21, 21, 22, 22,
		23, 23, 23, 23, 24, 24, 24, 24, 25, 25, 25, 25, 26, 26, 26, 26,
		27, 27, 27, 27, 28, 28, 28, 28, 29, 29, 29, 29, 30, 30, 30, 30,
	}
	coeffNonZeroContext = [64]uint8{
		0, 0, 31, 62, 62, 93, 93, 93, 93, 123, 123, 123, 123,
		152, 152, 152, 152, 152, 152, 152, 152, 180, 180, 180, 180, 180,
		180, 180, 180, 180, 180, 180, 180, 206, 206, 206, 206, 206, 206,
		206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206,
		206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206, 206,
	}
)
