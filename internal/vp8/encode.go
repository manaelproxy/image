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

package vp8

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
)

// MaxDimension is the largest width or height of a VP8 frame: RFC 6386,
// Section 9.1, stores each in 14 bits.
const MaxDimension = 1<<14 - 1

// maxFirstPartitionSize is the largest first partition the 19-bit
// first_part_size field of the frame tag can describe, RFC 6386, Section
// 9.1.
const maxFirstPartitionSize = 1<<19 - 1

// Quality bounds, as in image/jpeg.
const (
	MinQuality = 1
	MaxQuality = 100
)

// params are the coding parameters of a frame.
type params struct {
	// qIndex is y_ac_qi, the frame's quantizer index from 0 (finest) to
	// 127 (coarsest), RFC 6386, Section 9.6. The other five quantizer
	// indices are equal to it.
	qIndex int
	// filterLevel is loop_filter_level, from 0 (off) to 63, RFC 6386,
	// Section 9.4. The normal filter is used, with sharpness 0.
	filterLevel int
}

// paramsForQuality returns the coding parameters for quality, clamped to
// MinQuality to MaxQuality.
//
// The quantizer index interpolates linearly between qualityKnots, so that
// from quality 10 up each quality setting reaches about the SSIM that
// libwebp's cwebp reaches with the same -q over the benchmark corpus, and
// DefaultQuality in package webp means what cwebp's default does. Below
// quality 10 the index falls more steeply to 127, the coarsest, at
// quality 1, where cwebp stops near index 100, so that the whole range of
// the specification's quantizer tables stays in reach (RFC 6386, Section
// 14.1, step sizes from 4 to 157 for DC and to 284 for AC coefficients).
// The loop filter level follows from the luma AC step size, since the
// edges between blocks grow with the quantization error.
func paramsForQuality(quality int) params {
	quality = min(max(quality, MinQuality), MaxQuality)
	k := 0
	for qualityKnots[k+1].quality < quality {
		k++
	}
	a, b := qualityKnots[k], qualityKnots[k+1]
	span := b.quality - a.quality
	q := (a.qIndex*(b.quality-quality) + b.qIndex*(quality-a.quality) + span/2) / span
	return params{qIndex: q, filterLevel: filterLevelFor(q)}
}

// qualityKnots are the quantizer indices at which paramsForQuality
// interpolates, in increasing order of quality. From quality 10 up, each
// is the median over the benchmark corpus of the index at which Encode
// reaches the SSIM, decoded by dwebp, that cwebp 1.6.0 reaches with the
// same -q, rounded; quality 75, the default of both, interpolates to
// index 24.
var qualityKnots = [...]struct{ quality, qIndex int }{
	{1, 127}, {10, 76}, {20, 64}, {30, 56}, {40, 48}, {50, 41},
	{60, 33}, {70, 28}, {80, 20}, {90, 7}, {100, 0},
}

// filterLevelFor returns the loop filter level for quantizer index q: a
// fifth of the luma AC step size, capped at the maximum of 63. Over the
// benchmark corpus, at equal SSIM against cwebp with every quantizer
// index, the divisors from 4 to 6 gave sizes within 0.2% of each other, 3
// gave output 0.7% larger and 2 larger still: the choice of levels by
// rate-distortion cost leaves less error at block edges than the dead
// zone alone did.
func filterLevelFor(q int) int {
	return min(int(acQLookup[q])/5, 63)
}

// Encode returns m encoded as a VP8 key frame, RFC 6386, at the given
// quality from MinQuality to MaxQuality; values out of range are clamped.
// Higher quality means a finer quantizer, 100 the finest and 1 the
// coarsest, and so a larger frame closer to m; from quality 10 up, a
// quality reaches about the SSIM that libwebp's cwebp reaches at the same
// setting.
// Only the colour of m is coded, without premultiplication; its alpha, if
// any, is for the caller to code separately (RFC 9649, Section 2.7.1.2).
// The encoder uses alpha to code colour where it shows: chroma is
// subsampled with each pixel weighted by its alpha, and the colour of a
// pixel with alpha 0 is not kept, so that it costs nothing and does not
// spill into the visible pixels around it; next to visible pixels it takes
// their colour instead. An image whose alpha is the same value above 0
// everywhere is coded as if it were opaque.
//
// The frame is intra coded, RFC 6386, Section 12, with a single token
// partition. Every choice is made by a rate-distortion cost, the squared
// error of the reconstruction plus the estimated bits weighted by the
// square of the quantizer step size. The luma of each macroblock is coded
// with each 16x16 mode and with B_PRED, each 4x4 subblock with its own
// mode, and keeps the one that costs least; each subblock takes, of the
// few modes whose predictions cost least, the one that costs least coded.
// The chroma is coded with each 8x8 mode and keeps the one that costs
// least. The level of each coefficient is chosen by the same cost, which
// drops the trailing coefficients that are worth less than their bits.
// Every squared error is taken over the pixels whose alpha is not 0.
func Encode(m image.Image, quality int) ([]byte, error) {
	e, err := newEncoder(m, paramsForQuality(quality))
	if err != nil {
		return nil, err
	}
	e.analyze()
	return e.frame()
}

// macroblock is what the encoder records about a macroblock for writing
// it.
type macroblock struct {
	yMode, uvMode uint8
	// bModes holds the subblock modes of a B_PRED macroblock in raster
	// order, and for any other macroblock the subblock mode its luma mode
	// implies, which is what the contexts of the subblock modes to its
	// right and below take, RFC 6386, Section 11.3.
	bModes [16]uint8
	// skip is set when every coefficient is zero, and mb_skip_coeff is
	// then written instead of the residual, RFC 6386, Section 11.1.
	skip bool
	// coeffs holds the quantized coefficients in token order, that is
	// zigzag order (RFC 6386, Section 13): the Y2 block, the 16 Y blocks
	// in raster order, and the 4 U and 4 V blocks in raster order. The
	// first coefficient of a Y block lives in Y2 and is zero here, except
	// in a B_PRED macroblock, which has no Y2 block and leaves it zero
	// instead.
	coeffs [25][16]int16
}

// Indices of the blocks within macroblock.coeffs.
const (
	blockY2 = 0
	blockY  = 1
	blockU  = 17
	blockV  = 21
)

// quantizer holds the step sizes of one block type, RFC 6386, Section 14.1:
// index 0 for the DC coefficient, 1 for the AC coefficients.
type quantizer struct {
	step [2]int32
	// bias is added to a coefficient's magnitude before it is divided by
	// the step, in 1/256 of a step: less than half a step for AC
	// coefficients makes a dead zone that favours zeros, which are
	// cheaper to code than the error they add. quantizeBlock starts from
	// these levels and lowers them further where that costs less.
	bias [2]int32
}

// quantize returns the quantized level of coefficient c at index i (0 for
// DC) and its dequantized value.
func (q *quantizer) quantize(c int32, i int) (level, dequant int32) {
	k := min(i, 1)
	m := c
	if m < 0 {
		m = -m
	}
	level = (m*256 + q.bias[k]*q.step[k]) / (256 * q.step[k])
	// RFC 6386, Section 13.2: dct_cat6 carries 11 extra bits above its
	// base of 67.
	level = min(level, maxLevel)
	if c < 0 {
		level = -level
	}
	return level, level * q.step[k]
}

// encoder holds the state of encoding one frame.
type encoder struct {
	p        params
	width    int
	height   int
	mbw, mbh int // The frame size in macroblocks.

	// srcY, srcU and srcV are the image to encode, and recY, recU and recV
	// the encoder's reconstruction of the frame, identical to a
	// decoder's before loop filtering. Each covers whole macroblocks.
	srcY, srcU, srcV []uint8
	recY, recU, recV []uint8
	yStride          int
	uvStride         int

	// hidY and hidUV mark the luma pixels and chroma samples of srcY and
	// srcU or srcV that are fully transparent, whose value does not
	// matter. Each is nil when it marks nothing.
	hidY, hidUV []bool

	qY, qY2, qUV quantizer
	// lambda weighs rate against distortion in every choice of the
	// encoder: a cost is the squared error plus lambda/256 times the
	// bits, see rdCost.
	lambda int64

	mbs []macroblock
}

func newEncoder(m image.Image, p params) (*encoder, error) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 1 || h < 1 || w > MaxDimension || h > MaxDimension {
		return nil, fmt.Errorf("vp8: image size %dx%d is outside 1x1 to %dx%d", w, h, MaxDimension, MaxDimension)
	}
	e := &encoder{
		p:      p,
		width:  w,
		height: h,
		mbw:    (w + 15) / 16,
		mbh:    (h + 15) / 16,
	}
	e.yStride, e.uvStride = 16*e.mbw, 8*e.mbw
	ySize, uvSize := e.yStride*16*e.mbh, e.uvStride*8*e.mbh
	e.srcY, e.srcU, e.srcV = make([]uint8, ySize), make([]uint8, uvSize), make([]uint8, uvSize)
	e.recY, e.recU, e.recV = make([]uint8, ySize), make([]uint8, uvSize), make([]uint8, uvSize)
	e.mbs = make([]macroblock, e.mbw*e.mbh)
	e.toYCbCr(m)

	// RFC 6386, Section 14.1, with every delta of Section 9.6 zero: Y2 DC
	// is doubled, Y2 AC scaled by 155/100 with a minimum of 8, and the
	// chroma DC capped at 132.
	q := p.qIndex
	e.qY.step = [2]int32{dcQLookup[q], acQLookup[q]}
	e.qY2.step = [2]int32{2 * dcQLookup[q], max(acQLookup[q]*155/100, 8)}
	e.qUV.step = [2]int32{min(dcQLookup[q], 132), acQLookup[q]}
	for _, qq := range []*quantizer{&e.qY, &e.qY2, &e.qUV} {
		qq.bias = [2]int32{128, 96}
	}
	e.lambda = lambdaFor(e.qY.step[1])
	return e, nil
}

// lambdaFor returns the Lagrange multiplier of encoder.lambda for luma
// AC step size step. The squared error that quantizing with step s adds
// grows with s², so the error a bit is worth trading for grows with it
// too, and the multiplier is proportional to s².
func lambdaFor(step int32) int64 {
	return lambdaScale * int64(step) * int64(step)
}

// lambdaScale is lambda/256 over the square of the step size, so that
// λ = 5/256 × s² ≈ 0.020 × s². It was chosen over the benchmark corpus by
// the size relative to cwebp at equal SSIM, with every quantizer index:
// the integers from 3 to 6 gave sizes within 0.6% of each other, smaller
// ones favouring the photographs and larger ones the illustrations and
// gradients, and 2 and 8 gave output 1% larger. A 4x4 VP8 coefficient is
// twice the orthonormal DCT coefficient, so the multiplier of 0.85 ×
// 2^((QP-12)/3) ≈ 0.136 × Qstep² usual in H.264 encoders would be about
// 0.034 × s² here, between 8 and 10 of lambdaScale, which gave output 1%
// and 2% larger than 5.
const lambdaScale = 5

// analyze chooses the prediction modes of every macroblock, quantizes its
// residual and reconstructs it, in raster order, so that each macroblock
// is predicted from the reconstruction a decoder will have.
func (e *encoder) analyze() {
	ctx := blockContexts{
		aboveY:  make([]bool, 4*e.mbw),
		aboveY2: make([]bool, e.mbw),
		aboveUV: make([]bool, 4*e.mbw),
	}
	for mby := range e.mbh {
		ctx.leftY, ctx.leftY2, ctx.leftUV = [4]bool{}, false, [4]bool{}
		for mbx := range e.mbw {
			mb := &e.mbs[mby*e.mbw+mbx]
			e.codeLuma(mb, mbx, mby, &ctx)
			e.codeChroma(mb, mbx, mby, &ctx)
			mb.skip = true
			for i := range mb.coeffs {
				for _, c := range mb.coeffs[i] {
					if c != 0 {
						mb.skip = false
					}
				}
			}
		}
	}
}

// blockContexts holds the non-zero contexts of the blocks, RFC 6386,
// Section 13.3, along the bottom of the macroblocks coded so far and the
// right of the one before in the row, as tokenize will track them, so that
// the rate of a block is estimated in the context it will be coded in. A
// block counts as non-zero when it has a non-zero coefficient, and a
// skipped macroblock has none, so the contexts do not depend on whether
// skipping is enabled.
type blockContexts struct {
	aboveY  []bool // 4 per macroblock column.
	aboveY2 []bool // 1 per macroblock column.
	// aboveUV holds 2 U and then 2 V contexts per macroblock column.
	aboveUV []bool
	leftY   [4]bool
	leftY2  bool
	leftUV  [4]bool // 2 U and then 2 V.
}

// rdCost returns the cost by which the encoder compares the ways of coding
// a block, for squared error dist and rate in 1/256 bit: dist + λ × bits
// with λ = lambda/256, in 1/65536. The rate is estimated with the default
// token probabilities of RFC 6386, Section 13.5, since the probabilities
// the frame is coded with are counted after every choice.
func (e *encoder) rdCost(dist int, rate uint32) int64 {
	return int64(dist)<<16 + e.lambda*int64(rate)
}

// Shifts that turn the squared error of a coefficient into the units of
// rdCost, 1/65536 of the squared error of the pixels it is spread over.
// The transforms are close to orthogonal, so the squared error of the
// coefficients is that of the pixels times the square of the transform's
// gain. fdct gives twice the orthonormal DCT, a gain of 2; fwht gives
// twice the orthonormal WHT of the DC coefficients, a gain of 4 from the
// pixels.
const (
	dctDistShift = 16 - 2
	whtDistShift = 16 - 4
)

// quantizeBlock quantizes the coefficients in, raster order, of a block of
// type t whose tokens start at position first, coded in context ctx, with
// q, into levels, token order, and their dequantized values into deq,
// raster order. It sets the levels before first to zero and leaves deq
// there alone. It returns the bits the levels take and whether any is
// non-zero, as blockCosts.cost does; shift is dctDistShift or
// whtDistShift.
//
// Each level starts at what quantizer.quantize gives it, and is then
// chosen by rdCost, the squared error of the coefficients standing for
// that of the pixels: first the position of the last non-zero level,
// those after it dropped, and then, from that position back to first,
// whether each non-zero level costs less one step closer to zero. A
// trailing coefficient is often worth less than the bits of its token,
// of the zeros before it, and of the end of block it moves.
func (e *encoder) quantizeBlock(in *[16]int32, q *quantizer, t, first, ctx int, shift uint, levels *[16]int16, deq *[16]int32) (uint32, bool) {
	// mag holds the magnitudes of the coefficients, m those of their
	// levels.
	var mag, step [16]int64
	var m [16]int16
	last := -1
	for i := first; i < 16; i++ {
		z := zigzag[i]
		level, _ := q.quantize(in[z], int(z))
		m[i] = int16(max(level, -level))
		mag[i] = int64(max(in[z], -in[z]))
		step[i] = int64(q.step[min(z, 1)])
		if level != 0 {
			last = i
		}
	}
	// sqErr returns the scaled squared error of position i at level
	// magnitude a.
	sqErr := func(i int, a int16) int64 {
		d := mag[i] - int64(a)*step[i]
		return d * d << shift
	}
	bc := defaultBlockCosts
	lambda := e.lambda
	prev := func(i int) int16 {
		if i == first {
			return 0
		}
		return m[i-1]
	}

	// rate is the cost of the levels, those of an empty block until the
	// levels are chosen.
	rate := bc.eob[t][coeffBands[first]][ctx]
	if last >= 0 {
		// The last position: the cost of keeping the levels up to each
		// non-zero one and dropping the rest, against dropping them
		// all, from the rate and squared error of the positions kept.
		// Ties keep more levels.
		var keptDist int64
		best, end := lambda*int64(rate), first
		var keptRate uint32
		for i := first; i <= last; i++ {
			keptRate += bc.term(t, first, ctx, i, prev(i), m[i])
			keptDist += sqErr(i, m[i]) - sqErr(i, 0)
			if m[i] == 0 {
				continue
			}
			r := keptRate + bc.eobAfter(t, i, m[i])
			if c := keptDist + lambda*int64(r); c <= best {
				best, end, rate = c, i+1, r
			}
		}
		for i := end; i < 16; i++ {
			m[i] = 0
		}
		last = end - 1

		// Each level one step closer to zero, from the last back. Only
		// the token of the level, and the context of the token after
		// it or the dct_eob that ends the block, change. Dropping the
		// last level is a choice of the last position, made above.
		for i := last; i >= first; i-- {
			a := m[i]
			if a == 0 || i == last && a == 1 {
				continue
			}
			p := prev(i)
			delta := int64(bc.term(t, first, ctx, i, p, a-1)) - int64(bc.term(t, first, ctx, i, p, a))
			if i < last {
				delta += int64(bc.term(t, first, ctx, i+1, a-1, m[i+1])) - int64(bc.term(t, first, ctx, i+1, a, m[i+1]))
			} else {
				delta += int64(bc.eobAfter(t, i, a-1)) - int64(bc.eobAfter(t, i, a))
			}
			if sqErr(i, a-1)-sqErr(i, a)+lambda*delta < 0 {
				m[i] = a - 1
				rate = uint32(int64(rate) + delta)
			}
		}
	}

	*levels = [16]int16{}
	for i := first; i < 16; i++ {
		z := zigzag[i]
		l := m[i]
		if in[z] < 0 {
			l = -l
		}
		levels[i] = l
		deq[z] = int32(l) * q.step[min(z, 1)]
	}
	return rate, last >= first
}

// codeLuma predicts, transforms, quantizes and reconstructs the luma of a
// macroblock, either as a whole, with a 16x16 mode, or as 16 subblocks
// with B_PRED, whichever costs less by rdCost, and updates ctx.
func (e *encoder) codeLuma(mb *macroblock, mbx, mby int, ctx *blockContexts) {
	var whole wholeLuma
	e.codeWholeLuma(&whole, mbx, mby, ctx)
	if e.codeSubblocks(mb, mbx, mby, ctx, whole.cost) {
		mb.yMode = predB
		mb.coeffs[blockY2] = [16]int16{}
		return
	}
	mb.yMode = whole.mode
	copy(mb.coeffs[:blockU], whole.coeffs[:])
	for i := range mb.bModes {
		mb.bModes[i] = impliedBMode[whole.mode]
	}
	x0, y0 := 16*mbx, 16*mby
	for r := range 16 {
		copy(e.recY[(y0+r)*e.yStride+x0:][:16], whole.rec[16*r:16*r+16])
	}
	copy(ctx.aboveY[4*mbx:4*mbx+4], whole.aboveNZ[:])
	ctx.leftY = whole.leftNZ
	ctx.aboveY2[mbx], ctx.leftY2 = whole.y2NZ, whole.y2NZ
}

// wholeLuma is the luma of a macroblock coded with a 16x16 mode.
type wholeLuma struct {
	mode uint8
	// coeffs are the Y2 and Y blocks of macroblock.coeffs.
	coeffs [blockU][16]int16
	// rec is the reconstruction, raster order.
	rec [256]uint8
	// aboveNZ, leftNZ and y2NZ are the non-zero contexts it leaves
	// below it and to its right.
	aboveNZ, leftNZ [4]bool
	y2NZ            bool
	cost            int64
}

// codeWholeLuma codes the luma of a macroblock into w with the 16x16 mode
// that costs least by rdCost, counting the bits of the mode, RFC 6386,
// Section 11.2. Ties go to the mode that comes first.
func (e *encoder) codeWholeLuma(w *wholeLuma, mbx, mby int, ctx *blockContexts) {
	var edges predEdges
	loadEdges(&edges, e.recY, e.yStride, 16*mbx, 16*mby, 16)
	var c wholeLuma
	for mode := range uint8(numPredModes) {
		e.codeWholeLumaWith(&c, &edges, mode, mbx, mby, ctx)
		if mode == 0 || c.cost < w.cost {
			*w = c
		}
	}
}

// codeWholeLumaWith codes the luma of a macroblock into w with 16x16 mode
// mode, predicting from edges. The 16 DC coefficients go through the Y2
// block, RFC 6386, Section 13 and Section 14.3.
func (e *encoder) codeWholeLumaWith(w *wholeLuma, edges *predEdges, mode uint8, mbx, mby int, ctx *blockContexts) {
	x0, y0 := 16*mbx, 16*mby
	var pred [256]uint8
	predict(pred[:], edges, int(mode), 16)
	w.mode = mode

	var coeffs [16][16]int32
	var dc [16]int32
	for b := range 16 {
		bx, by := 4*(b%4), 4*(b/4)
		var res [16]int32
		for r := range 4 {
			for c := range 4 {
				res[4*r+c] = int32(e.srcY[(y0+by+r)*e.yStride+x0+bx+c]) - int32(pred[(by+r)*16+bx+c])
			}
		}
		fillHidden(&res, e.hidY, e.yStride, x0+bx, y0+by)
		fdct(&res, &coeffs[b])
		dc[b] = coeffs[b][0]
	}

	var y2, y2deq, dcRec [16]int32
	fwht(&dc, &y2)
	rate, nz := e.quantizeBlock(&y2, &e.qY2, blockTypeY2, 0, ctxOf(ctx.aboveY2[mbx], ctx.leftY2), whtDistShift, &w.coeffs[blockY2], &y2deq)
	rate += kfYModeCosts[mode]
	w.y2NZ = nz
	iwht(&y2deq, &dcRec)

	copy(w.aboveNZ[:], ctx.aboveY[4*mbx:])
	w.leftNZ = ctx.leftY
	for b := range 16 {
		c, r := b%4, b/4
		var deq, res [16]int32
		bits, nz := e.quantizeBlock(&coeffs[b], &e.qY, blockTypeYAfterY2, 1, ctxOf(w.aboveNZ[c], w.leftNZ[r]), dctDistShift, &w.coeffs[blockY+b], &deq)
		rate += bits
		w.aboveNZ[c], w.leftNZ[r] = nz, nz
		deq[0] = dcRec[b]
		idct(&deq, &res)
		bx, by := 4*c, 4*r
		for r := range 4 {
			for c := range 4 {
				i := (by+r)*16 + bx + c
				w.rec[i] = clamp255(int(pred[i]) + int(res[4*r+c]))
			}
		}
	}

	dist := 0
	for r := range 16 {
		off := (y0+r)*e.yStride + x0
		for c := range 16 {
			if e.hidY == nil || !e.hidY[off+c] {
				d := int(e.srcY[off+c]) - int(w.rec[16*r+c])
				dist += d * d
			}
		}
	}
	w.cost = e.rdCost(dist, rate)
}

// numCandidates is the number of subblock modes that codeSubblocks codes
// in full, out of the numBModes whose predictions it ranks. Over the
// benchmark corpus, coding all 10 gave output 0.3% smaller than coding 4
// in 55% more time, and coding 3 gave output 0.9% larger.
const numCandidates = 4

// subblockCandidates predicts the 4x4 luma subblock at (x, y) from edges
// with every subblock mode, into preds, and returns the numCandidates
// modes whose predictions cost least by rdCost, counting their squared
// error and the bits of the mode, modeCosts. Ties go to the mode that
// comes first.
func (e *encoder) subblockCandidates(preds *[numBModes][16]uint8, edges *subblockEdges, modeCosts *[numBModes]uint32, x, y int) [numCandidates]uint8 {
	var costs [numBModes]int64
	for mode := range uint8(numBModes) {
		predictSubblock(preds[mode][:], 4, edges, mode)
		dist := 0
		for r := range 4 {
			off := (y+r)*e.yStride + x
			for c := range 4 {
				if e.hidY == nil || !e.hidY[off+c] {
					d := int(e.srcY[off+c]) - int(preds[mode][4*r+c])
					dist += d * d
				}
			}
		}
		costs[mode] = e.rdCost(dist, modeCosts[mode])
	}
	var out [numCandidates]uint8
	var taken [numBModes]bool
	for i := range out {
		best := -1
		for m, c := range costs {
			if !taken[m] && (best < 0 || c < costs[best]) {
				best = m
			}
		}
		out[i], taken[best] = uint8(best), true
	}
	return out
}

// codeSubblocks codes the luma of a macroblock as B_PRED, RFC 6386,
// Section 12.3, into mb and the reconstruction, and reports whether it
// costs less than limit, in which case it updates ctx. Each subblock in
// raster order is coded with each of the numCandidates subblock modes that
// subblockCandidates ranks first, takes the one with the least cost by
// rdCost, counting the bits of the mode in the context of the subblocks
// above and to its left, Section 11.3, and is reconstructed before the
// next is predicted from it. The residual of every subblock is coded in a
// Y block of its own, beginning at the DC coefficient, Section 13. The
// search stops as soon as the cost reaches limit, leaving mb and the
// reconstruction of the macroblock for the caller to overwrite.
func (e *encoder) codeSubblocks(mb *macroblock, mbx, mby int, ctx *blockContexts, limit int64) bool {
	x0, y0 := 16*mbx, 16*mby
	var aboveNZ, leftNZ [4]bool
	copy(aboveNZ[:], ctx.aboveY[4*mbx:])
	leftNZ = ctx.leftY
	// Outside the frame the contexts of the subblock modes are B_DC_PRED.
	var aboveB, leftB [4]uint8
	if mby > 0 {
		copy(aboveB[:], e.mbs[(mby-1)*e.mbw+mbx].bModes[12:])
	}
	if mbx > 0 {
		left := &e.mbs[mby*e.mbw+mbx-1]
		for r := range leftB {
			leftB[r] = left.bModes[4*r+3]
		}
	}

	cost := e.rdCost(0, kfYModeCosts[predB])
	for b := range 16 {
		bx, by := b%4, b/4
		x, y := x0+4*bx, y0+4*by
		var edges subblockEdges
		loadSubblockEdges(&edges, e.recY, e.yStride, e.mbw, mbx, mby, b)
		modeCosts := &bModeCosts[aboveB[bx]][leftB[by]]
		tokenCtx := ctxOf(aboveNZ[bx], leftNZ[by])

		var best struct {
			mode   uint8
			levels [16]int16
			rec    [16]uint8
			nz     bool
			cost   int64
		}
		best.cost = -1
		var preds [numBModes][16]uint8
		candidates := e.subblockCandidates(&preds, &edges, modeCosts, x, y)
		for _, mode := range candidates {
			pred := &preds[mode]
			var rec [16]uint8
			var res, coeffs, deq [16]int32
			for r := range 4 {
				for c := range 4 {
					res[4*r+c] = int32(e.srcY[(y+r)*e.yStride+x+c]) - int32(pred[4*r+c])
				}
			}
			fillHidden(&res, e.hidY, e.yStride, x, y)
			fdct(&res, &coeffs)
			var levels [16]int16
			bits, nz := e.quantizeBlock(&coeffs, &e.qY, blockTypeYWithDC, 0, tokenCtx, dctDistShift, &levels, &deq)
			if nz {
				idct(&deq, &res)
			} else {
				res = [16]int32{}
			}
			dist := 0
			for r := range 4 {
				off := (y+r)*e.yStride + x
				for c := range 4 {
					v := clamp255(int(pred[4*r+c]) + int(res[4*r+c]))
					rec[4*r+c] = v
					if e.hidY == nil || !e.hidY[off+c] {
						d := int(e.srcY[off+c]) - int(v)
						dist += d * d
					}
				}
			}
			if c := e.rdCost(dist, modeCosts[mode]+bits); best.cost < 0 || c < best.cost {
				best.mode, best.levels, best.rec, best.nz, best.cost = mode, levels, rec, nz, c
			}
		}

		cost += best.cost
		if cost >= limit {
			return false
		}
		for r := range 4 {
			copy(e.recY[(y+r)*e.yStride+x:][:4], best.rec[4*r:4*r+4])
		}
		mb.bModes[b] = best.mode
		mb.coeffs[blockY+b] = best.levels
		aboveB[bx], leftB[by] = best.mode, best.mode
		aboveNZ[bx], leftNZ[by] = best.nz, best.nz
	}
	copy(ctx.aboveY[4*mbx:4*mbx+4], aboveNZ[:])
	ctx.leftY = leftNZ
	return true
}

// codedChroma is the chroma of a macroblock coded with one mode.
type codedChroma struct {
	mode uint8
	// coeffs are the U and V blocks of macroblock.coeffs.
	coeffs [8][16]int16
	// rec is the reconstruction of U and V, raster order.
	rec [2][64]uint8
	// aboveNZ and leftNZ are the non-zero contexts it leaves below it
	// and to its right, 2 U and then 2 V.
	aboveNZ, leftNZ [4]bool
	cost            int64
}

// codeChroma predicts, transforms, quantizes and reconstructs the chroma
// of a macroblock with the 8x8 mode that costs least by rdCost, counting
// the bits of the mode, RFC 6386, Section 11.4, and updates ctx. Both
// chroma planes share the mode, Section 12.2. Ties go to the mode that
// comes first.
func (e *encoder) codeChroma(mb *macroblock, mbx, mby int, ctx *blockContexts) {
	x0, y0 := 8*mbx, 8*mby
	var edges [2]predEdges
	loadEdges(&edges[0], e.recU, e.uvStride, x0, y0, 8)
	loadEdges(&edges[1], e.recV, e.uvStride, x0, y0, 8)
	var best, c codedChroma
	for mode := range uint8(numPredModes) {
		e.codeChromaWith(&c, &edges, mode, mbx, mby, ctx)
		if mode == 0 || c.cost < best.cost {
			best = c
		}
	}
	mb.uvMode = best.mode
	copy(mb.coeffs[blockU:], best.coeffs[:])
	for p, rec := range [2][]uint8{e.recU, e.recV} {
		for r := range 8 {
			copy(rec[(y0+r)*e.uvStride+x0:][:8], best.rec[p][8*r:8*r+8])
		}
	}
	copy(ctx.aboveUV[4*mbx:4*mbx+4], best.aboveNZ[:])
	ctx.leftUV = best.leftNZ
}

// codeChromaWith codes the chroma of a macroblock into out with mode mode,
// predicting each plane from its edges.
func (e *encoder) codeChromaWith(out *codedChroma, edges *[2]predEdges, mode uint8, mbx, mby int, ctx *blockContexts) {
	x0, y0 := 8*mbx, 8*mby
	out.mode = mode
	copy(out.aboveNZ[:], ctx.aboveUV[4*mbx:])
	out.leftNZ = ctx.leftUV
	rate := uvModeCosts[mode]
	dist := 0
	for p, src := range [2][]uint8{e.srcU, e.srcV} {
		var pred [64]uint8
		predict(pred[:], &edges[p], int(mode), 8)
		for b := range 4 {
			bc, br := b%2, b/2
			bx, by := 4*bc, 4*br
			var res, coeffs, deq [16]int32
			for r := range 4 {
				for c := range 4 {
					res[4*r+c] = int32(src[(y0+by+r)*e.uvStride+x0+bx+c]) - int32(pred[(by+r)*8+bx+c])
				}
			}
			fillHidden(&res, e.hidUV, e.uvStride, x0+bx, y0+by)
			fdct(&res, &coeffs)
			a, l := &out.aboveNZ[2*p+bc], &out.leftNZ[2*p+br]
			bits, nz := e.quantizeBlock(&coeffs, &e.qUV, blockTypeUV, 0, ctxOf(*a, *l), dctDistShift, &out.coeffs[4*p+b], &deq)
			rate += bits
			*a, *l = nz, nz
			if nz {
				idct(&deq, &res)
			} else {
				res = [16]int32{}
			}
			for r := range 4 {
				off := (y0+by+r)*e.uvStride + x0 + bx
				for cc := range 4 {
					v := clamp255(int(pred[(by+r)*8+bx+cc]) + int(res[4*r+cc]))
					out.rec[p][(by+r)*8+bx+cc] = v
					if e.hidUV == nil || !e.hidUV[off+cc] {
						d := int(src[off+cc]) - int(v)
						dist += d * d
					}
				}
			}
		}
	}
	out.cost = e.rdCost(dist, rate)
}

// fillHidden replaces the residual of each position of the 4x4 block at
// (x, y) that hid marks with the mean residual of the block's other
// positions, rounded to the nearest integer, or with 0 when the whole
// block is hidden. hid may be nil, when nothing is hidden.
//
// The value under a hidden position is not seen, so it is chosen to make
// the residual cheap and harmless: a block that is entirely hidden costs
// no coefficients, and filling the rest of a block with the mean of its
// visible residuals moves no energy into the AC coefficients, which would
// otherwise ring into the visible pixels when quantized.
func fillHidden(res *[16]int32, hid []bool, stride, x, y int) {
	if hid == nil {
		return
	}
	var sum, n int32
	for r := range 4 {
		for c := range 4 {
			if !hid[(y+r)*stride+x+c] {
				sum += res[4*r+c]
				n++
			}
		}
	}
	if n == 16 {
		return
	}
	mean := int32(0)
	if n > 0 {
		// Rounded half away from zero.
		if sum >= 0 {
			mean = (2*sum + n) / (2 * n)
		} else {
			mean = -((-2*sum + n) / (2 * n))
		}
	}
	for r := range 4 {
		for c := range 4 {
			if hid[(y+r)*stride+x+c] {
				res[4*r+c] = mean
			}
		}
	}
}

var errFirstPartitionTooLarge = errors.New("vp8: first partition exceeds the 19-bit size field")

// frame writes the analyzed frame: the uncompressed data chunk of RFC
// 6386, Section 9.1, the first partition with the frame header and the
// macroblock headers, and one token partition.
func (e *encoder) frame() ([]byte, error) {
	probs, updated := e.tokenProbs()

	skipEnabled, probSkipFalse := false, uint8(0)
	if n := e.countSkipped(); n > 0 {
		skipEnabled = true
		probSkipFalse = probFromCounts(uint32(len(e.mbs)-n), uint32(n))
	}

	// The frame header, RFC 6386, Section 19.2.
	fp := newBoolEncoder()
	fp.putLiteral(0, 1) // color_space: BT.601, Section 9.2.
	fp.putLiteral(0, 1) // clamping_type: the decoder clamps, Section 9.2.
	fp.putLiteral(0, 1) // segmentation_enabled, Section 9.3.
	fp.putLiteral(0, 1) // filter_type: normal, Section 9.4.
	fp.putLiteral(uint32(e.p.filterLevel), 6)
	fp.putLiteral(0, 3) // sharpness_level.
	fp.putLiteral(0, 1) // loop_filter_adj_enable.
	fp.putLiteral(0, 2) // log2_nbr_of_dct_partitions: one partition.
	fp.putLiteral(uint32(e.p.qIndex), 7)
	for range 5 {
		fp.putLiteral(0, 1) // No quantizer index deltas, Section 9.6.
	}
	fp.putLiteral(0, 1) // refresh_entropy_probs: this frame only.
	e.writeTokenProbUpdates(fp, &probs, &updated)
	if skipEnabled {
		fp.putLiteral(1, 1) // mb_no_skip_coeff.
		fp.putLiteral(uint32(probSkipFalse), 8)
	} else {
		fp.putLiteral(0, 1)
	}

	// The macroblock headers, Section 19.3. A key frame has no
	// segment_id when the segmentation map is not updated, and codes the
	// modes with the fixed probabilities of Sections 11.2 and 11.4.
	// The subblock modes are coded in the context of the subblocks above
	// and to the left, Section 11.3, B_DC_PRED outside the frame.
	for i := range e.mbs {
		mb := &e.mbs[i]
		if skipEnabled {
			fp.putBool(mb.skip, probSkipFalse)
		}
		putKFYMode(fp, mb.yMode)
		if mb.yMode == predB {
			mbx, mby := i%e.mbw, i/e.mbw
			for b, m := range mb.bModes {
				bx, by := b%4, b/4
				var above, left uint8
				switch {
				case by > 0:
					above = mb.bModes[b-4]
				case mby > 0:
					above = e.mbs[i-e.mbw].bModes[12+bx]
				}
				switch {
				case bx > 0:
					left = mb.bModes[b-1]
				case mbx > 0:
					left = e.mbs[i-1].bModes[4*by+3]
				}
				putBMode(fp, &kfBModeProbs[above][left], m)
			}
		}
		putUVMode(fp, mb.uvMode)
	}
	first := fp.finish()
	if len(first) > maxFirstPartitionSize {
		return nil, errFirstPartitionTooLarge
	}

	tp := newBoolEncoder()
	e.tokenize(&tokenWriter{enc: tp, probs: &probs}, skipEnabled)
	tokens := tp.finish()

	// The uncompressed data chunk, Section 9.1: the frame tag (a key
	// frame, version 0, shown, and the size of the first partition), the
	// start code, and the dimensions with no upscaling.
	out := make([]byte, 0, 10+len(first)+len(tokens))
	tag := uint32(0) | 0<<1 | 1<<4 | uint32(len(first))<<5
	out = append(out, byte(tag), byte(tag>>8), byte(tag>>16))
	out = append(out, 0x9d, 0x01, 0x2a)
	out = binary.LittleEndian.AppendUint16(out, uint16(e.width))
	out = binary.LittleEndian.AppendUint16(out, uint16(e.height))
	out = append(out, first...)
	out = append(out, tokens...)
	return out, nil
}

func (e *encoder) countSkipped() int {
	n := 0
	for i := range e.mbs {
		if e.mbs[i].skip {
			n++
		}
	}
	return n
}

// boolWriter takes boolean decisions with their probabilities: a
// boolEncoder writes them, and a modeCost adds up their cost.
type boolWriter interface {
	putBool(b bool, prob uint8)
}

// modeCost adds up the cost of the decisions put to it, in 1/256 bit.
type modeCost struct {
	cost uint32
}

func (m *modeCost) putBool(b bool, prob uint8) {
	m.cost += bitCost(b, prob)
}

// kfYModeCosts[m] is the cost in 1/256 bit of luma mode m of a key frame,
// RFC 6386, Section 11.2.
var kfYModeCosts = func() (t [numPredModes + 1]uint32) {
	for m := range uint8(len(t)) {
		var c modeCost
		putKFYMode(&c, m)
		t[m] = c.cost
	}
	return t
}()

// uvModeCosts[m] is the cost in 1/256 bit of chroma mode m of a key frame,
// RFC 6386, Section 11.4.
var uvModeCosts = func() (t [numPredModes]uint32) {
	for m := range uint8(len(t)) {
		var c modeCost
		putUVMode(&c, m)
		t[m] = c.cost
	}
	return t
}()

// bModeCosts[a][l][m] is the cost in 1/256 bit of subblock mode m of a
// key frame whose subblocks above and to the left have modes a and l,
// RFC 6386, Section 11.3.
var bModeCosts = func() (t [numBModes][numBModes][numBModes]uint32) {
	for a := range numBModes {
		for l := range numBModes {
			for m := range uint8(numBModes) {
				var c modeCost
				putBMode(&c, &kfBModeProbs[a][l], m)
				t[a][l][m] = c.cost
			}
		}
	}
	return t
}()

// putKFYMode writes a luma mode with kf_ymode_tree, RFC 6386, Section
// 11.2: B_PRED is "0", DC_PRED "100", V_PRED "101", H_PRED "110" and
// TM_PRED "111".
func putKFYMode(e boolWriter, mode uint8) {
	e.putBool(mode != predB, kfYModeProbs[0])
	if mode == predB {
		return
	}
	if mode == predDC || mode == predV {
		e.putBool(false, kfYModeProbs[1])
		e.putBool(mode == predV, kfYModeProbs[2])
	} else {
		e.putBool(true, kfYModeProbs[1])
		e.putBool(mode == predTM, kfYModeProbs[3])
	}
}

// putUVMode writes a chroma mode with uv_mode_tree, RFC 6386, Section
// 11.4: DC_PRED is "0", V_PRED "10", H_PRED "110" and TM_PRED "111".
func putUVMode(e boolWriter, mode uint8) {
	e.putBool(mode != predDC, kfUVModeProbs[0])
	if mode == predDC {
		return
	}
	e.putBool(mode != predV, kfUVModeProbs[1])
	if mode == predV {
		return
	}
	e.putBool(mode == predTM, kfUVModeProbs[2])
}

// putBMode writes a subblock mode with bmode_tree, RFC 6386, Section 11.2,
// whose node probabilities p are listed in the order of the tree's even
// indices.
func putBMode(e boolWriter, p *[numBModes - 1]uint8, m uint8) {
	e.putBool(m != bDC, p[0])
	if m == bDC {
		return
	}
	e.putBool(m != bTM, p[1])
	if m == bTM {
		return
	}
	e.putBool(m != bVE, p[2])
	if m == bVE {
		return
	}
	right := m == bLD || m == bVL || m == bHD || m == bHU
	e.putBool(right, p[3])
	if !right {
		e.putBool(m != bHE, p[4])
		if m != bHE {
			e.putBool(m == bVR, p[5])
		}
		return
	}
	e.putBool(m != bLD, p[6])
	if m == bLD {
		return
	}
	e.putBool(m != bVL, p[7])
	if m == bVL {
		return
	}
	e.putBool(m == bHU, p[8])
}
