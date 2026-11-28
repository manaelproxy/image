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
// Quality maps linearly onto the quantizer index, 100 to index 0 and 1 to
// index 127, so each step of quality is the same step in the
// specification's quantizer tables, whose step sizes grow from 4 to 157
// for DC and to 284 for AC coefficients (RFC 6386, Section 14.1). The loop
// filter level follows from the luma AC step size, since the edges between
// blocks grow with the quantization error.
func paramsForQuality(quality int) params {
	quality = min(max(quality, MinQuality), MaxQuality)
	q := ((MaxQuality-quality)*127 + (MaxQuality-MinQuality)/2) / (MaxQuality - MinQuality)
	return params{qIndex: q, filterLevel: filterLevelFor(q)}
}

// filterLevelFor returns the loop filter level for quantizer index q: a
// third of the luma AC step size, capped at the maximum of 63. Over the
// test corpus this is close to the level that maximizes the PSNR of the
// filtered luma at every quantizer index.
func filterLevelFor(q int) int {
	return min(int(acQLookup[q])/3, 63)
}

// Encode returns m encoded as a VP8 key frame, RFC 6386, at the given
// quality from MinQuality to MaxQuality; values out of range are clamped.
// Quality maps linearly onto the quantizer index, 100 to the finest and 1
// to the coarsest, so higher quality means a larger frame closer to m.
// Only the colour of m is coded, without premultiplication; its alpha, if
// any, is for the caller to code separately (RFC 9649, Section 2.7.1.2).
// The encoder uses alpha to code colour where it shows: chroma is
// subsampled with each pixel weighted by its alpha, and the colour of a
// pixel with alpha 0 is not kept, so that it costs nothing and does not
// spill into the visible pixels around it; next to visible pixels it takes
// their colour instead. An image whose alpha is the same value above 0
// everywhere is coded as if it were opaque.
//
// The frame is intra coded with the 16x16 luma and 8x8 chroma prediction
// modes of RFC 6386, Section 12, chosen per macroblock by the squared
// error of the prediction over the pixels whose alpha is not 0, and a
// single token partition.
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
	// skip is set when every coefficient is zero, and mb_skip_coeff is
	// then written instead of the residual, RFC 6386, Section 11.1.
	skip bool
	// coeffs holds the quantized coefficients in token order, that is
	// zigzag order (RFC 6386, Section 13): the Y2 block, the 16 Y blocks
	// in raster order (whose first coefficient lives in Y2 and is zero
	// here), and the 4 U and 4 V blocks in raster order.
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
	// cheaper to code than the error they add.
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
	level = min(level, 67+1<<11-1)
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
	return e, nil
}

// analyze chooses the prediction modes of every macroblock, quantizes its
// residual and reconstructs it, in raster order, so that each macroblock
// is predicted from the reconstruction a decoder will have.
func (e *encoder) analyze() {
	for mby := range e.mbh {
		for mbx := range e.mbw {
			mb := &e.mbs[mby*e.mbw+mbx]
			e.codeLuma(mb, mbx, mby)
			e.codeChroma(mb, mbx, mby)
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

// bestMode returns the prediction mode for the n×n blocks at (x, y) of the
// one or two planes in src whose sum of squared errors against src is the
// smallest, predicting from rec, and fills pred with its prediction for
// each plane. Positions marked in hid, if it is not nil, are left out of
// the sum. Ties go to the mode written with the fewest bits, which comes
// first.
func bestMode(src, rec [][]uint8, hid []bool, stride, x, y, n int, pred [][]uint8) int {
	var edges [2]predEdges
	for i := range src {
		loadEdges(&edges[i], rec[i], stride, x, y, n)
	}
	var tmp [256]uint8
	best, bestErr := -1, 0
	for mode := range numPredModes {
		sse := 0
		for i := range src {
			predict(tmp[:], &edges[i], mode, n)
			for r := range n {
				off := (y+r)*stride + x
				row := src[i][off:]
				for c := range n {
					if hid != nil && hid[off+c] {
						continue
					}
					d := int(row[c]) - int(tmp[r*n+c])
					sse += d * d
				}
			}
		}
		if best < 0 || sse < bestErr {
			best, bestErr = mode, sse
		}
	}
	for i := range src {
		predict(pred[i], &edges[i], best, n)
	}
	return best
}

// codeLuma predicts, transforms, quantizes and reconstructs the luma of a
// macroblock. The 16 DC coefficients go through the Y2 block, RFC 6386,
// Section 13 and Section 14.3.
func (e *encoder) codeLuma(mb *macroblock, mbx, mby int) {
	x0, y0 := 16*mbx, 16*mby
	var pred [256]uint8
	mb.yMode = uint8(bestMode([][]uint8{e.srcY}, [][]uint8{e.recY}, e.hidY, e.yStride, x0, y0, 16, [][]uint8{pred[:]}))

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
	for i, z := range zigzag {
		level, deq := e.qY2.quantize(y2[z], int(z))
		mb.coeffs[blockY2][i] = int16(level)
		y2deq[z] = deq
	}
	iwht(&y2deq, &dcRec)

	for b := range 16 {
		var deq, res [16]int32
		deq[0] = dcRec[b]
		for i := 1; i < 16; i++ {
			z := zigzag[i]
			level, d := e.qY.quantize(coeffs[b][z], int(z))
			mb.coeffs[blockY+b][i] = int16(level)
			deq[z] = d
		}
		idct(&deq, &res)
		bx, by := 4*(b%4), 4*(b/4)
		for r := range 4 {
			for c := range 4 {
				e.recY[(y0+by+r)*e.yStride+x0+bx+c] = clamp255(int(pred[(by+r)*16+bx+c]) + int(res[4*r+c]))
			}
		}
	}
}

// codeChroma does for the chroma of a macroblock what codeLuma does for
// its luma. Both chroma planes share a prediction mode, RFC 6386, Section
// 12.2.
func (e *encoder) codeChroma(mb *macroblock, mbx, mby int) {
	x0, y0 := 8*mbx, 8*mby
	var predU, predV [64]uint8
	src := [][]uint8{e.srcU, e.srcV}
	rec := [][]uint8{e.recU, e.recV}
	pred := [][]uint8{predU[:], predV[:]}
	mb.uvMode = uint8(bestMode(src, rec, e.hidUV, e.uvStride, x0, y0, 8, pred))

	for p := range 2 {
		for b := range 4 {
			bx, by := 4*(b%2), 4*(b/2)
			var res, coeffs, deq [16]int32
			for r := range 4 {
				for c := range 4 {
					res[4*r+c] = int32(src[p][(y0+by+r)*e.uvStride+x0+bx+c]) - int32(pred[p][(by+r)*8+bx+c])
				}
			}
			fillHidden(&res, e.hidUV, e.uvStride, x0+bx, y0+by)
			fdct(&res, &coeffs)
			for i, z := range zigzag {
				level, d := e.qUV.quantize(coeffs[z], int(z))
				mb.coeffs[blockU+4*p+b][i] = int16(level)
				deq[z] = d
			}
			idct(&deq, &res)
			for r := range 4 {
				for c := range 4 {
					rec[p][(y0+by+r)*e.uvStride+x0+bx+c] = clamp255(int(pred[p][(by+r)*8+bx+c]) + int(res[4*r+c]))
				}
			}
		}
	}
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
	for i := range e.mbs {
		mb := &e.mbs[i]
		if skipEnabled {
			fp.putBool(mb.skip, probSkipFalse)
		}
		putKFYMode(fp, mb.yMode)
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

// putKFYMode writes a 16x16 luma mode with kf_ymode_tree, RFC 6386,
// Section 11.2: DC_PRED is "100", V_PRED "101", H_PRED "110" and TM_PRED
// "111"; "0" would be B_PRED.
func putKFYMode(e *boolEncoder, mode uint8) {
	e.putBool(true, kfYModeProbs[0])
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
func putUVMode(e *boolEncoder, mode uint8) {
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
