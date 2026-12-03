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

// The VarDCT encoder codes each 32 × 32 area of a frame, 4 × 4 blocks
// aligned to the groups, with the varblocks of one of a fixed set of
// partitions of it into DCT8, DCT16, DCT32 and the rectangular DCTs of
// two squares, DCT16x8, DCT8x16, DCT32x16 and DCT16x32 (Sneyers et al.
// 2025, Section 6.1), the one of least rate-distortion cost. The cost of
// a partition is the sum of those of its varblocks, each the squared
// error of its reconstructed coefficients plus a Lagrange multiplier
// times the bits of the tokens of its HF coefficients. The squared error
// is that of the HF coefficients after quantisation and of the lowest
// frequencies that the decoder derives from the quantised LF samples,
// scaled to that of the pixels, which the DCT keeps; that of each
// channel is in units of the step of the lowest HF coefficient of a DCT8
// of the channel, so that the multiplier, hfLambda, is one constant
// relative to the steps, a fixed function of the quantiser. The bits are
// counted in a fixed model, hfTokenBits, of the tokens that hfSymbols
// gives the varblock, not in the statistics of the image. The partitions
// are:
//
//   - each 16 × 16 quadrant of the area as one DCT16, two DCT16x8 side by
//     side, two DCT8x16 one above the other or four DCT8, whichever costs
//     least, independently of the others;
//   - the area as one DCT32, two DCT32x16 side by side or two DCT16x32
//     one above the other.
//
// A partition whose varblock would cross the edge of the blocks of the
// frame is not tried, and a varblock that lies wholly past it is left
// out, so that an area at the edge is still covered. Every candidate is
// tried, and nothing in the image is detected or classified to choose
// among them. Neither the AFV varblocks nor the DCT32x8 and DCT8x32,
// which would split an area into four strips, are written, for the
// reasons PATENTS.md gives.

// A placement is a varblock of a partition: its type and the position of
// its first block in the area or quadrant, in blocks.
type placement struct {
	t      TransformType
	dx, dy int
}

var (
	// quadrantPartitions are the partitions of a quadrant of 2 × 2
	// blocks.
	quadrantPartitions = [][]placement{
		{{DCT16, 0, 0}},
		{{DCT16x8, 0, 0}, {DCT16x8, 1, 0}},
		{{DCT8x16, 0, 0}, {DCT8x16, 0, 1}},
		{{DCT8, 0, 0}, {DCT8, 1, 0}, {DCT8, 0, 1}, {DCT8, 1, 1}},
	}
	// areaPartitions are the partitions of an area of 4 × 4 blocks
	// other than into its quadrants.
	areaPartitions = [][]placement{
		{{DCT32, 0, 0}},
		{{DCT32x16, 0, 0}, {DCT32x16, 2, 0}},
		{{DCT16x32, 0, 0}, {DCT16x32, 0, 2}},
	}
)

const (
	// areaBlocks is the size of an area, in blocks.
	areaBlocks = 4
	// hfLambda is the Lagrange multiplier of the cost of a varblock,
	// the squared error, in squared steps, that one bit is worth. It is
	// one constant, chosen on the benchmark corpus by the size of the
	// files at equal SSIM, the same for every image and quality; the
	// size changes by less than 0.5% from 0.5 to 1.2.
	hfLambda = 0.6
)

// A codedVarblock is a varblock as the encoder codes it: its quantised
// HF coefficients of X, Y and B, laid out as HFGroup holds them, and the
// LF samples of its blocks, row by row.
type codedVarblock struct {
	v  Varblock
	q  [3][]int32
	lf [3][]float32
}

// An hfEncoder quantises the varblocks of the X, Y and B of a frame,
// xyb, of blocksX × blocksY blocks, all of quantisation quant, with the
// steps of dq, and chooses them by their cost.
type hfEncoder struct {
	xyb              *[3]Plane
	blocksX, blocksY int
	dq               *dequantizer
	quant            int32
	// muls scales the weights of the quantisation tables of each
	// channel to its steps, ratios are those of the default colour
	// correlation, and weights scale the squared error of each channel
	// to squared steps.
	muls, ratios [3]float32
	weights      [3]float64
	// cfl is the colour correlation of the frame, the default, and
	// tiles the factors of its tiles, which fitTile sets.
	cfl   colorCorrelation
	tiles colorTiles
	// fit holds the HF coefficients of X, the dequantised Y and the HF
	// coefficients of B of the varblocks of a tile, which fitTile fits,
	// and fitScratch the scratch of their DCT.
	fit        [3][]float32
	fitScratch []float32
	// steps holds the steps of each transform type, as it is first
	// used.
	steps [numTransformTypes]*[3][]float32
	// lfSteps are the steps of the LF image of each channel.
	lfSteps [3]float32
	// x0 and y0 are the first block of the area being chosen, and rows
	// holds, for each channel and each width of a varblock, 8, 16 and
	// 32, the DCTs of rowDCTs of the rows of the area in segments of that
	// width, which the varblocks tried share.
	x0, y0 int
	rows   [3][3][]float32
	// coeffs and yRec hold the DCT of a varblock and its dequantised
	// Y, lfRec and llf its dequantised LF samples and the lowest
	// frequencies that the decoder derives from them, and scratch the
	// scratch of the DCT.
	coeffs  [3][]float32
	yRec    []float32
	lfRec   [3][maxEncodedBlocks]float32
	llf     []float32
	scratch []float32
	// ints and floats hold the coefficients and LF samples of the
	// varblocks tried in an area, which alloc gives out, candidates
	// those of the partition being tried and quads those of the best
	// partitions of the quadrants of an area.
	ints              []int32
	floats            []float32
	candidates, quads []codedVarblock
	// keptInts and keptFloats hold the coefficients and LF samples of
	// the varblocks chosen in a row of tiles of a group, which keep
	// copies there, so that the buffers of alloc are free again after
	// each area.
	keptInts   []int32
	keptFloats []float32
}

// maxEncodedBlocks is the number of blocks of the largest varblock that
// the encoder writes, a DCT32.
const maxEncodedBlocks = areaBlocks * areaBlocks

// newHFEncoder returns the encoder of the varblocks of xyb, a frame of
// layout d, of quantisation quant with the steps of dq, whose LF image
// has the steps lfSteps. The squared error of the coefficients of each
// channel, which code means with the factors of fdct1D, is multiplied by
// the pixels of the varblock, which gives that of its pixels, and
// divided by 64 times the square of the step of the lowest HF
// coefficient of a DCT8 of the channel, at 1 in its matrix: the squared
// error of the orthonormal DCT8 in units of that step.
func newHFEncoder(xyb *[3]Plane, d *FrameDimensions, dq *dequantizer, lfSteps [3]float32, quant int32) (*hfEncoder, error) {
	e := &hfEncoder{
		xyb: xyb, blocksX: int(d.BlocksX), blocksY: int(d.BlocksY), dq: dq, quant: quant, lfSteps: lfSteps,
		yRec:    make([]float32, 64*maxEncodedBlocks),
		llf:     make([]float32, 64*maxEncodedBlocks),
		scratch: make([]float32, 3*8*areaBlocks),
	}
	scale := dq.invGlobalScale / float32(quant)
	e.muls = [3]float32{scale * dq.xMul, scale, scale * dq.bMul}
	e.cfl = colorCorrelation{colorFactor: defaultColorFactor, baseB: 1}
	xRatio, bRatio := e.cfl.ratios(0, 0)
	e.ratios = [3]float32{xRatio, 0, bRatio}
	tilesX := (e.blocksX + colorTileBlocks - 1) / colorTileBlocks
	tilesY := (e.blocksY + colorTileBlocks - 1) / colorTileBlocks
	e.tiles = colorTiles{tilesX: tilesX, x: make([]int32, tilesX*tilesY), b: make([]int32, tilesX*tilesY)}
	for c := range e.fit {
		e.fit[c] = make([]float32, 64*colorTileBlocks*colorTileBlocks)
	}
	e.fitScratch = make([]float32, fdctScratch(8*areaBlocks, 8*areaBlocks))
	rowBlocks := int(d.GroupDim) / 8 * colorTileBlocks
	e.keptInts = make([]int32, 0, 3*64*rowBlocks)
	e.keptFloats = make([]float32, 0, 3*rowBlocks)
	for c := range e.coeffs {
		e.coeffs[c] = make([]float32, 64*maxEncodedBlocks)
		for i := range e.rows[c] {
			e.rows[c][i] = make([]float32, 64*maxEncodedBlocks)
		}
	}
	s, err := e.stepsOf(DCT8)
	if err != nil {
		return nil, err
	}
	for c := range e.weights {
		e.weights[c] = 1 / (64 * float64(s[c][1]) * float64(s[c][1]))
	}
	return e, nil
}

// stepsOf returns the steps of the HF coefficients of each channel of a
// varblock of type t: the weight of its quantisation table at each
// position, scaled by the global scale divided by the quantisation and,
// for X and B, by their scales.
func (e *hfEncoder) stepsOf(t TransformType) (*[3][]float32, error) {
	if s := e.steps[t]; s != nil {
		return s, nil
	}
	m, err := e.dq.matrix(t)
	if err != nil {
		return nil, err
	}
	bw, bh := t.Blocks()
	size := 64 * bw * bh
	s := new([3][]float32)
	for c := range s {
		s[c] = make([]float32, size)
		for k := range size {
			s[c][k] = m[c*size+k] * e.muls[c]
		}
	}
	e.steps[t] = s
	return s, nil
}

// alloc returns n int32 and m float32 from the buffers of the varblocks
// of an area, which reset returns to.
func (e *hfEncoder) alloc(n, m int) ([]int32, []float32) {
	if len(e.ints)+n > cap(e.ints) {
		e.ints = make([]int32, 0, max(2*cap(e.ints), n, 1<<16))
	}
	if len(e.floats)+m > cap(e.floats) {
		e.floats = make([]float32, 0, max(2*cap(e.floats), m, 1<<10))
	}
	i, f := len(e.ints), len(e.floats)
	e.ints, e.floats = e.ints[:i+n], e.floats[:f+m]
	q, lf := e.ints[i:i+n:i+n], e.floats[f:f+m:f+m]
	clear(q)
	return q, lf
}

// reset makes the buffers of alloc free for the varblocks of the next
// area: those that it returned before are no longer used.
func (e *hfEncoder) reset() {
	e.ints, e.floats = e.ints[:0], e.floats[:0]
}

// keep returns cv with its coefficients and LF samples copied from the
// buffers of alloc to those of the varblocks chosen in a row of tiles,
// which resetKept makes free again. Those hold every block of a row of
// tiles of a group once, so they never grow.
func (e *hfEncoder) keep(cv codedVarblock) codedVarblock {
	for c := range cv.q {
		i, f := len(e.keptInts), len(e.keptFloats)
		e.keptInts = append(e.keptInts, cv.q[c]...)
		e.keptFloats = append(e.keptFloats, cv.lf[c]...)
		cv.q[c] = e.keptInts[i:len(e.keptInts):len(e.keptInts)]
		cv.lf[c] = e.keptFloats[f:len(e.keptFloats):len(e.keptFloats)]
	}
	return cv
}

// resetKept makes the buffers of keep free for the varblocks of the next
// row of tiles: those that it returned before are no longer used.
func (e *hfEncoder) resetKept() {
	e.keptInts, e.keptFloats = e.keptInts[:0], e.keptFloats[:0]
}

// code returns the varblock of type t whose first block is at bx, by, in
// the area that chooseArea last took the DCTs of the rows of,
// quantised, and its cost: the DCT of its columns completes that of the
// varblock. Each HF coefficient of each channel, Y first, is divided by
// its step, X and B less the dequantised Y times the ratios of the
// default colour correlation, which fitTile replaces with those of the
// tile once its varblocks are chosen, and rounded to the nearest
// integer, or to 0 below hfZeroThreshold (Sneyers et al. 2025, Sections
// 6.3 and 6.4.1). Its lowest frequencies are left to the LF samples of
// its blocks, whose error after quantizeLF quantises them, as the
// decoder derives the lowest frequencies from them, is part of the cost,
// but for the adaptive smoothing of the LF image. It returns errHFRange
// for a coefficient beyond maxHFCoefficient or that is not finite.
func (e *hfEncoder) code(t TransformType, bx, by int) (codedVarblock, float64, error) {
	bw, bh := t.Blocks()
	rows, cols := 8*bh, 8*bw
	size := rows * cols
	small, large := min(bw, bh), max(bw, bh)
	steps, err := e.stepsOf(t)
	if err != nil {
		return codedVarblock{}, 0, err
	}
	ints, floats := e.alloc(3*size, 3*bw*bh)
	cv := codedVarblock{v: Varblock{X: bx, Y: by, Type: t, Quant: e.quant}}
	var cost float64
	for _, c := range hfChannels {
		coeffs := e.coeffs[c][:size]
		const stride = 8 * areaBlocks
		r := e.rows[c][bits.TrailingZeros(uint(bw))]
		columnDCTs(r[8*(by-e.y0)*stride+8*(bx-e.x0):], stride, rows, cols, coeffs, e.scratch)
		lf := floats[c*bw*bh : (c+1)*bw*bh]
		cv.lf[c] = lf
		lowestFrequenciesToLF(t, coeffs, lf, bw)
		// The LF samples as quantizeLF quantises them and the decoder
		// dequantises them, X and B adding the dequantised Y times
		// their ratios.
		rec := e.lfRec[c][:bw*bh]
		for j, v := range lf {
			var pred float32
			if c != 1 {
				pred = e.ratios[c] * e.lfRec[1][j]
			}
			rec[j] = float32(math.Round(float64((v-pred)/e.lfSteps[c])))*e.lfSteps[c] + pred
		}
		lowestFrequencies(t, rec, bw, e.llf[:size])

		q := ints[c*size : (c+1)*size]
		cv.q[c] = q
		st := steps[c]
		var sse float64
		// The lowest frequencies are the first large of each of the
		// first small rows of the matrix, of 8·large columns.
		w := 8 * large
		for a := range 8 * small {
			k := a * w
			if a < small {
				for ; k < a*w+large; k++ {
					d := float64(coeffs[k] - e.llf[k])
					sse += d * d
				}
			}
			s, err := e.quantize(c, e.ratios[c], coeffs[k:(a+1)*w], q[k:(a+1)*w], st[k:(a+1)*w], e.yRec[k:(a+1)*w])
			if err != nil {
				return codedVarblock{}, 0, err
			}
			sse += s
		}
		cost += e.weights[c]*float64(size)*sse + hfLambda*hfTokenBits(q, t)
	}
	return cv, cost, nil
}

// quantize writes to q the HF coefficients coeffs of channel c quantised
// with the steps st, as code describes, and returns their squared error.
// yRec holds the dequantised Y at the same positions, which X and B less
// ratio times it, and which quantize writes for Y.
func (e *hfEncoder) quantize(c int, ratio float32, coeffs []float32, q []int32, st, yRec []float32) (float64, error) {
	var sse float64
	for k, v := range coeffs {
		if c != 1 {
			v -= ratio * yRec[k]
		}
		x := float64(v / st[k])
		var r float64
		if !(math.Abs(x) < hfZeroThreshold) {
			r = math.Round(x)
		}
		if !(math.Abs(r) <= maxHFCoefficient) {
			return 0, errHFRange
		}
		q[k] = int32(r)
		rec := e.dq.bias(c, q[k]) * st[k]
		if c == 1 {
			yRec[k] = rec
		}
		d := float64(v - rec)
		sse += d * d
	}
	return sse, nil
}

// hfTokenBits returns the bits that the fixed model of the encoder counts
// for the tokens of the quantised HF coefficients q of a channel of a
// varblock of type t, as hfSymbols gives them: the number of its
// non-zero coefficients, and its coefficients in the natural order up to
// the last non-zero one. The model is the mean bits of the tokens of
// each kind, and of the raw bits after them, that the DCT8 varblocks of
// the benchmark corpus took at qualities from 20 to 90, each token in
// its context at the frequencies of the tokens of its frame, fitted by
// functions of the logarithm of their values: a count of 0 costs
// zeroCountBits, and a count n > 0 countBits + countSlope log2(n); a
// coefficient of 0 zeroCoefficientBits, one of magnitude 1 oneBits, and
// one of magnitude m > 1 nonZeroBits + nonZeroSlope log2(m).
func hfTokenBits(q []int32, t TransformType) float64 {
	const (
		zeroCountBits = 0.3
		countBits     = 2
		countSlope    = 0.8
		oneBits       = 2.85
		nonZeroBits   = 1.75
		nonZeroSlope  = 1.35
	)
	nonZeros := 0
	for _, v := range q {
		if v != 0 {
			nonZeros++
		}
	}
	if nonZeros == 0 {
		return zeroCountBits
	}
	b := countBits + countSlope*log2(uint32(nonZeros))
	order := encoderOrder(t)
	bw, bh := t.Blocks()
	for k := bw * bh; nonZeros > 0; k++ {
		switch v := q[order[k]]; v {
		case 0:
			b += zeroCoefficientBits
			continue
		case 1, -1:
			b += oneBits
		default:
			b += nonZeroBits + nonZeroSlope*log2(uint32(max(v, -v)))
		}
		nonZeros--
	}
	return b
}

// zeroCoefficientBits is the bits that hfTokenBits counts for a
// coefficient of 0 coded before the last non-zero one.
const zeroCoefficientBits = 0.75

// log2 returns the base-2 logarithm of v, which is at least 1, as a
// piecewise linear function between the powers of 2.
func log2(v uint32) float64 {
	n := bits.Len32(v) - 1
	return float64(n) + float64(v-1<<n)/float64(uint32(1)<<n)
}

// encoderTypes are the transform types that the encoder writes.
var encoderTypes = []TransformType{DCT8, DCT16, DCT32, DCT16x8, DCT8x16, DCT32x16, DCT16x32}

// encoderOrders holds the natural coefficient order of each transform
// type that the encoder writes, by its coefficient order.
var encoderOrders = func() [numOrders][]uint32 {
	var o [numOrders][]uint32
	for _, t := range encoderTypes {
		o[transformOrder[t]] = naturalOrder(t)
	}
	return o
}()

// encoderOrder returns the natural coefficient order of a type that the
// encoder writes.
func encoderOrder(t TransformType) []uint32 { return encoderOrders[transformOrder[t]] }

// codePartition appends to e.candidates the varblocks of partition p of
// the area or quadrant whose first block is at x0, y0, and returns their
// cost, or false if a varblock of it would cross the edge of the frame.
// A varblock wholly past the edge is left out.
func (e *hfEncoder) codePartition(p []placement, x0, y0 int) (float64, bool, error) {
	var cost float64
	for _, pl := range p {
		x, y := x0+pl.dx, y0+pl.dy
		if x >= e.blocksX || y >= e.blocksY {
			continue
		}
		bw, bh := pl.t.Blocks()
		if x+bw > e.blocksX || y+bh > e.blocksY {
			return 0, false, nil
		}
		cv, c, err := e.code(pl.t, x, y)
		if err != nil {
			return 0, false, err
		}
		e.candidates = append(e.candidates, cv)
		cost += c
	}
	return cost, true, nil
}

// choose appends to dst the varblocks of the partition of least cost of
// partitions, of the area or quadrant whose first block is at x0, y0,
// and returns them and its cost, infinite if none can be tried. The
// earliest of partitions of equal cost is kept.
func (e *hfEncoder) choose(partitions [][]placement, x0, y0 int, dst []codedVarblock) ([]codedVarblock, float64, error) {
	n := len(dst)
	best := math.Inf(1)
	for _, p := range partitions {
		e.candidates = e.candidates[:0]
		cost, ok, err := e.codePartition(p, x0, y0)
		if err != nil {
			return nil, 0, err
		}
		if ok && cost < best {
			best = cost
			dst = append(dst[:n], e.candidates...)
		}
	}
	return dst, best, nil
}

// chooseArea appends to dst the varblocks of the area whose first block
// is at x0, y0, of the partition of least cost, as described above: the
// best partitions of its quadrants, unless one of the area as a whole
// costs less.
func (e *hfEncoder) chooseArea(x0, y0 int, dst []codedVarblock) ([]codedVarblock, error) {
	e.x0, e.y0 = x0, y0
	const size = 8 * areaBlocks
	for c := range e.rows {
		for i, r := range e.rows[c] {
			rowDCTs(&e.xyb[c], 8*x0, 8*y0, size, size, 8<<i, r, e.scratch)
		}
	}
	n := len(dst)
	var quadCost float64
	for qy := range 2 {
		for qx := range 2 {
			x, y := x0+2*qx, y0+2*qy
			if x >= e.blocksX || y >= e.blocksY {
				continue
			}
			var cost float64
			var err error
			dst, cost, err = e.choose(quadrantPartitions, x, y, dst)
			if err != nil {
				return nil, err
			}
			quadCost += cost
		}
	}
	e.quads = append(e.quads[:0], dst[n:]...)
	dst, cost, err := e.choose(areaPartitions, x0, y0, dst[:n])
	if err != nil {
		return nil, err
	}
	if !(cost < quadCost) {
		dst = append(dst[:n], e.quads...)
	}
	return dst, nil
}
