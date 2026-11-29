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

package vp8l

import (
	"math"
	"slices"
)

// Transform types, RFC 9649, Section 3.5, Table 1.
const (
	predictorTransform     = 0
	colorTransform         = 1
	subtractGreenTransform = 2
	colorIndexingTransform = 3
)

// Pixels are ARGB values, alpha in the most significant byte, as in RFC
// 9649, Section 3.3.

func alpha(p uint32) uint8 { return uint8(p >> 24) }
func red(p uint32) uint8   { return uint8(p >> 16) }
func green(p uint32) uint8 { return uint8(p >> 8) }
func blue(p uint32) uint8  { return uint8(p) }

func argbOf(a, r, g, b uint8) uint32 {
	return uint32(a)<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b)
}

// mapChannels applies f to each channel of a and b.
func mapChannels(a, b uint32, f func(x, y uint8) uint8) uint32 {
	return argbOf(f(alpha(a), alpha(b)), f(red(a), red(b)), f(green(a), green(b)), f(blue(a), blue(b)))
}

// Masks of the top bit and of the low seven bits of each channel.
const (
	channelTops = 0x80808080
	channelLows = 0x7f7f7f7f
)

// subPixels subtracts b from a channel by channel, modulo 256. The low
// seven bits of each channel are subtracted with the top bit of a set, so
// that no channel borrows from the next, and the top bit of each channel
// is then corrected: modulo 2 it is the top bit of a, less that of b, less
// the borrow from the bits below.
func subPixels(a, b uint32) uint32 {
	return (a | channelTops) - (b & channelLows) ^ (a^^b)&channelTops
}

// subtractGreen applies the subtract green transform, RFC 9649, Section
// 3.5.3, the inverse of AddGreenToBlueAndRed.
func subtractGreen(argb []uint32) {
	for i, p := range argb {
		g := green(p)
		argb[i] = argbOf(alpha(p), red(p)-g, g, blue(p)-g)
	}
}

// numPredictors is the number of prediction modes, RFC 9649, Section
// 3.5.1, Table 2.
const numPredictors = 14

// average2 is Average2, RFC 9649, Section 3.5.1, channel by channel:
// (x + y) / 2 is x & y, the bits both have, plus half of x ^ y, the bits
// only one has, and the low bit of each channel of x ^ y is dropped before
// the shift so that it does not move into the channel below.
func average2(a, b uint32) uint32 {
	return a&b + (a^b)&0xfefefefe>>1
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// selectPredictor is Select, RFC 9649, Section 3.5.1.
func selectPredictor(l, t, tl uint32) uint32 {
	var pl, pt int
	for shift := 0; shift < 32; shift += 8 {
		lc, tc, tlc := int(uint8(l>>shift)), int(uint8(t>>shift)), int(uint8(tl>>shift))
		est := lc + tc - tlc
		pl += abs(est - lc)
		pt += abs(est - tc)
	}
	if pl < pt {
		return l
	}
	return t
}

func clamp255(v int) uint8 {
	return uint8(min(max(v, 0), 255))
}

// clampAddSubtractFull is ClampAddSubtractFull, RFC 9649, Section 3.5.1.
func clampAddSubtractFull(a, b, c uint32) uint32 {
	var p uint32
	for shift := 0; shift < 32; shift += 8 {
		v := int(uint8(a>>shift)) + int(uint8(b>>shift)) - int(uint8(c>>shift))
		p |= uint32(clamp255(v)) << shift
	}
	return p
}

// clampAddSubtractHalf is ClampAddSubtractHalf, RFC 9649, Section 3.5.1.
// Go's integer division truncates toward zero, as C's does.
func clampAddSubtractHalf(a, b uint32) uint32 {
	return mapChannels(a, b, func(x, y uint8) uint8 {
		return clamp255(int(x) + (int(x)-int(y))/2)
	})
}

// predictAll sets p[mode] to predict(mode, argb, width, i) for every
// mode, sharing the averages that several modes use.
func predictAll(argb []uint32, width, i int, p *[numPredictors]uint32) {
	l := argb[i-1]
	t := argb[i-width]
	tl := argb[i-width-1]
	tr := argb[i-width+1]
	p[0] = 0xff000000
	p[1] = l
	p[2] = t
	p[3] = tr
	p[4] = tl
	p[5] = average2(average2(l, tr), t)
	p[6] = average2(l, tl)
	p[7] = average2(l, t)
	p[8] = average2(tl, t)
	p[9] = average2(t, tr)
	p[10] = average2(p[6], p[9])
	p[11] = selectPredictor(l, t, tl)
	p[12] = clampAddSubtractFull(l, t, tl)
	p[13] = clampAddSubtractHalf(p[7], tl)
}

// predict returns the prediction of the given mode for the pixel at index
// i, x columns into its row, from its neighbours in argb, RFC 9649,
// Section 3.5.1, Table 2. It is not called for the top row or the leftmost
// column, which have predictions of their own.
//
// TR is read at i-width+1. For the rightmost column that is the leftmost
// pixel of the current row, which is the pixel the specification uses
// there instead.
func predict(mode int, argb []uint32, width, i int) uint32 {
	l := argb[i-1]
	t := argb[i-width]
	tl := argb[i-width-1]
	tr := argb[i-width+1]
	switch mode {
	case 0:
		return 0xff000000
	case 1:
		return l
	case 2:
		return t
	case 3:
		return tr
	case 4:
		return tl
	case 5:
		return average2(average2(l, tr), t)
	case 6:
		return average2(l, tl)
	case 7:
		return average2(l, t)
	case 8:
		return average2(tl, t)
	case 9:
		return average2(t, tr)
	case 10:
		return average2(average2(l, tl), average2(t, tr))
	case 11:
		return selectPredictor(l, t, tl)
	case 12:
		return clampAddSubtractFull(l, t, tl)
	default: // 13
		return clampAddSubtractHalf(average2(l, t), tl)
	}
}

// blockGrid returns the number of columns and rows of blocks of 1 <<
// sizeBits pixels covering a width × height image, DIV_ROUND_UP in RFC
// 9649, Section 3.5.1.
func blockGrid(width, height, sizeBits int) (cols, rows int) {
	return (width + 1<<sizeBits - 1) >> sizeBits, (height + 1<<sizeBits - 1) >> sizeBits
}

// fixedPrediction returns the prediction that Section 3.5.1 gives the
// pixel at (x, y) whatever its block's mode, and false for a pixel that
// is predicted by the mode: the top-left pixel is predicted as
// 0xff000000, the rest of the top row from L and the rest of the leftmost
// column from T.
func fixedPrediction(argb []uint32, width, x, y int) (uint32, bool) {
	switch {
	case x == 0 && y == 0:
		return 0xff000000, true
	case y == 0:
		return argb[y*width+x-1], true
	case x == 0:
		return argb[(y-1)*width], true
	}
	return 0, false
}

// choosePredictors chooses a prediction mode for each block of 1 <<
// sizeBits pixels of argb, a width × height image, and returns the
// predictor image of RFC 9649, Section 3.5.1, and the estimated bits of
// the residuals and of the modes. argb is not modified.
//
// The blocks are visited in scan order, and each takes the mode whose
// residuals take the fewest bits by the histograms of the residuals of the
// blocks before it, channel by channel, as entropy.go describes. The mode
// itself is counted the same way among the modes chosen before it, since
// the predictor image is coded too. The estimate returned is that of the
// histograms once every block is counted.
func choosePredictors(argb []uint32, width, height, sizeBits int) (modes []uint32, bits float64) {
	t := log2Table()
	cols, rows := blockGrid(width, height, sizeBits)
	modes = make([]uint32, cols*rows)
	residuals := newPixelModels()
	modeModel := newSymbolModel(uniformPrior(numPredictors))

	// A channel that holds the value of 0xff000000 throughout, such as
	// alpha in an opaque image, has residual 0 under every mode, so only
	// the others are compared.
	type channel struct {
		log2  []float64
		shift uint
	}
	var channels []channel
	for _, c := range []struct {
		code  int
		shift uint
	}{{codeGreen, 8}, {codeRed, 16}, {codeBlue, 0}, {codeAlpha, 24}} {
		for _, p := range argb {
			if uint8(p>>c.shift) != uint8(uint32(0xff000000)>>c.shift) {
				channels = append(channels, channel{residuals[c.code].log2, c.shift})
				break
			}
		}
	}

	// res[mode] holds the residuals of the block under each mode.
	var res [numPredictors][]uint32
	n := min(1<<sizeBits, width) * min(1<<sizeBits, height) // Pixels in a block.
	for mode := range res {
		res[mode] = make([]uint32, 0, n)
	}
	for by := range rows {
		for bx := range cols {
			x0, y0 := bx<<sizeBits, by<<sizeBits
			x1, y1 := min(x0+1<<sizeBits, width), min(y0+1<<sizeBits, height)
			var gains [numPredictors]float64
			for mode := range res {
				res[mode] = res[mode][:0]
				gains[mode] = modeModel.log2[mode]
			}
			// The pixels of the top row and the left column have
			// predictions of their own, and are counted below.
			var pred [numPredictors]uint32
			for y := max(y0, 1); y < y1; y++ {
				for x := max(x0, 1); x < x1; x++ {
					i := y*width + x
					predictAll(argb, width, i, &pred)
					for mode, p := range pred {
						r := subPixels(argb[i], p)
						g := 0.0
						for _, c := range channels {
							g += c.log2[uint8(r>>c.shift)]
						}
						gains[mode] += g
						res[mode] = append(res[mode], r)
					}
				}
			}
			best := 0
			for mode, g := range gains {
				if g > gains[best] {
					best = mode
				}
			}
			bestRes := res[best]
			modeModel.add(t, best)
			for _, r := range bestRes {
				residuals.add(t, r)
			}
			if x0 == 0 || y0 == 0 {
				for y := y0; y < y1; y++ {
					for x := x0; x < x1; x++ {
						if pred, ok := fixedPrediction(argb, width, x, y); ok {
							residuals.add(t, subPixels(argb[y*width+x], pred))
						}
					}
				}
			}
			// The mode is carried in the green channel; alpha is 255 by
			// convention.
			modes[by*cols+bx] = argbOf(0xff, 0, uint8(best), 0)
		}
	}
	return modes, residuals.bits() + modeModel.bits()
}

// applyPredictor replaces argb, a width × height image, with its
// residuals under the predictor transform, RFC 9649, Section 3.5.1, with
// the modes of the predictor image modes for blocks of 1 << sizeBits
// pixels.
func applyPredictor(argb []uint32, width, height, sizeBits int, modes []uint32) {
	cols, _ := blockGrid(width, height, sizeBits)
	// A prediction reads only pixels before the current one in scan
	// order, so working from the last pixel back keeps every neighbour
	// that is still to be read unchanged.
	for y := height - 1; y >= 0; y-- {
		for x := width - 1; x >= 0; x-- {
			i := y*width + x
			pred, ok := fixedPrediction(argb, width, x, y)
			if !ok {
				mode := int(green(modes[(y>>sizeBits)*cols+x>>sizeBits]))
				pred = predict(mode, argb, width, i)
			}
			argb[i] = subPixels(argb[i], pred)
		}
	}
}

// colorTransformElement is ColorTransformElement, RFC 9649, Section
// 3.5.2.
type colorTransformElement struct {
	greenToRed, greenToBlue, redToBlue int8
}

// colorTransformDelta is ColorTransformDelta, RFC 9649, Section 3.5.2.
func colorTransformDelta(t, c int8) int {
	return int(t) * int(c) >> 5
}

// forward applies the color transform of RFC 9649, Section 3.5.2, to p.
func (e colorTransformElement) forward(p uint32) uint32 {
	r, g, b := int8(red(p)), int8(green(p)), int8(blue(p))
	newRed := int(r) - colorTransformDelta(e.greenToRed, g)
	newBlue := int(b) - colorTransformDelta(e.greenToBlue, g) - colorTransformDelta(e.redToBlue, r)
	return argbOf(alpha(p), uint8(newRed), green(p), uint8(newBlue))
}

// multiplierEstimate returns the least-squares estimate of the
// multiplier t for which the values ys[k] - (t * xs[k] >> 5) are smallest
// in magnitude, and 0 when every xs[k] is 0.
func multiplierEstimate(xs, ys []int8) int {
	var sxy, sxx int
	for k, x := range xs {
		sxy += int(x) * int(ys[k])
		sxx += int(x) * int(x)
	}
	if sxx == 0 {
		return 0
	}
	if sxy < 0 {
		return (32*sxy - sxx/2) / sxx
	}
	return (32*sxy + sxx/2) / sxx
}

// multiplierCandidates is how far either side of its least-squares
// estimate a multiplier is searched.
const multiplierCandidates = 2

// chooseMultiplier returns the multiplier m for which the values ys[k] -
// (m * xs[k] >> 5) take the fewest bits by values, the model of the
// channel they are coded in, counting m itself by multipliers, the model
// of the multipliers chosen before it. It tries 0 and the integers near
// the least-squares estimate.
func chooseMultiplier(xs, ys []int8, values, multipliers *symbolModel) int8 {
	gain := func(m int8) float64 {
		g := multipliers.log2[uint8(m)]
		for k, x := range xs {
			g += values.log2[uint8(int(ys[k])-colorTransformDelta(m, x))]
		}
		return g
	}
	best := int8(0)
	bestGain := gain(0)
	est := multiplierEstimate(xs, ys)
	for m := est - multiplierCandidates; m <= est+multiplierCandidates; m++ {
		if m < math.MinInt8 || m > math.MaxInt8 || m == 0 {
			continue
		}
		if g := gain(int8(m)); g > bestGain {
			best, bestGain = int8(m), g
		}
	}
	return best
}

// chooseColorTransform chooses a color transform element for each block
// of 1 << sizeBits pixels of argb, a width × height image, and returns the
// color transform image of RFC 9649, Section 3.5.2, and the estimated bits
// of the red and blue channels of the transformed image and of the
// elements. argb is not modified.
//
// The blocks are visited in scan order. Each multiplier in turn,
// green_to_red, green_to_blue and then red_to_blue on the blue that
// green_to_blue leaves, takes the value whose transformed channel takes
// the fewest bits by the estimate in entropy.go, among the pixels of the
// blocks before it, counting the multiplier among those chosen before it.
func chooseColorTransform(argb []uint32, width, height, sizeBits int) (elements []uint32, bits float64) {
	t := log2Table()
	cols, rows := blockGrid(width, height, sizeBits)
	elements = make([]uint32, cols*rows)
	prior := residualPrior()
	reds, blues := newSymbolModel(prior), newSymbolModel(prior)
	// Section 3.5.2: the element is stored with red_to_blue in red,
	// green_to_blue in green and green_to_red in blue.
	redToBlue := newSymbolModel(uniformPrior(256))
	greenToBlue := newSymbolModel(uniformPrior(256))
	greenToRed := newSymbolModel(uniformPrior(256))
	n := min(1<<sizeBits, width) * min(1<<sizeBits, height) // Pixels in a block.
	rs, gs, bs := make([]int8, 0, n), make([]int8, 0, n), make([]int8, 0, n)
	for by := range rows {
		for bx := range cols {
			x0, y0 := bx<<sizeBits, by<<sizeBits
			x1, y1 := min(x0+1<<sizeBits, width), min(y0+1<<sizeBits, height)
			rs, gs, bs = rs[:0], gs[:0], bs[:0]
			for y := y0; y < y1; y++ {
				for _, p := range argb[y*width+x0 : y*width+x1] {
					rs = append(rs, int8(red(p)))
					gs = append(gs, int8(green(p)))
					bs = append(bs, int8(blue(p)))
				}
			}
			var e colorTransformElement
			e.greenToRed = chooseMultiplier(gs, rs, reds, greenToRed)
			e.greenToBlue = chooseMultiplier(gs, bs, blues, greenToBlue)
			for k, g := range gs {
				bs[k] = int8(int(bs[k]) - colorTransformDelta(e.greenToBlue, g))
			}
			e.redToBlue = chooseMultiplier(rs, bs, blues, redToBlue)

			for k, r := range rs {
				reds.add(t, int(uint8(int(r)-colorTransformDelta(e.greenToRed, gs[k]))))
				blues.add(t, int(uint8(int(bs[k])-colorTransformDelta(e.redToBlue, r))))
			}
			redToBlue.add(t, int(uint8(e.redToBlue)))
			greenToBlue.add(t, int(uint8(e.greenToBlue)))
			greenToRed.add(t, int(uint8(e.greenToRed)))
			elements[by*cols+bx] = argbOf(0xff, uint8(e.redToBlue), uint8(e.greenToBlue), uint8(e.greenToRed))
		}
	}
	bits = reds.bits() + blues.bits() + redToBlue.bits() + greenToBlue.bits() + greenToRed.bits()
	return elements, bits
}

// applyColorTransform applies the color transform, RFC 9649, Section
// 3.5.2, to argb, a width × height image, with the elements of the color
// transform image elements for blocks of 1 << sizeBits pixels.
func applyColorTransform(argb []uint32, width, height, sizeBits int, elements []uint32) {
	cols, _ := blockGrid(width, height, sizeBits)
	for y := range height {
		row := argb[y*width : (y+1)*width]
		for x, p := range row {
			q := elements[(y>>sizeBits)*cols+x>>sizeBits]
			e := colorTransformElement{redToBlue: int8(red(q)), greenToBlue: int8(green(q)), greenToRed: int8(blue(q))}
			row[x] = e.forward(p)
		}
	}
}

// maxPaletteSize is the largest color table, RFC 9649, Section 3.5.4.
const maxPaletteSize = 256

// palette returns the distinct colours of argb in increasing order, or nil
// if there are more than maxPaletteSize.
func palette(argb []uint32) []uint32 {
	seen := make(map[uint32]struct{}, maxPaletteSize+1)
	for _, p := range argb {
		if _, ok := seen[p]; !ok {
			if len(seen) == maxPaletteSize {
				return nil
			}
			seen[p] = struct{}{}
		}
	}
	colors := make([]uint32, 0, len(seen))
	for p := range seen {
		colors = append(colors, p)
	}
	slices.Sort(colors)
	return colors
}

// bundleBits returns width_bits for a color table of n entries, RFC 9649,
// Section 3.5.4, Table 3.
func bundleBits(n int) int {
	switch {
	case n <= 2:
		return 3
	case n <= 4:
		return 2
	case n <= 16:
		return 1
	}
	return 0
}

// applyColorIndexing replaces each pixel of argb, a width × height image,
// by its index in colors, and bundles the indices as RFC 9649, Section
// 3.5.4 describes. It returns the packed image and its width.
func applyColorIndexing(argb []uint32, width, height int, colors []uint32) ([]uint32, int) {
	index := make(map[uint32]uint8, len(colors))
	for i, c := range colors {
		index[c] = uint8(i)
	}
	wb := bundleBits(len(colors))
	packedWidth := (width + 1<<wb - 1) >> wb
	bitsPerPixel := 8 >> wb
	packed := make([]uint32, packedWidth*height)
	for y := range height {
		row := packed[y*packedWidth : (y+1)*packedWidth]
		for x, p := range argb[y*width : (y+1)*width] {
			// The pixel at x goes into the green channel of the packed
			// pixel x >> wb, the first one of a bundle in the least
			// significant bits.
			row[x>>wb] |= uint32(index[p]) << (8 + (x&(1<<wb-1))*bitsPerPixel)
		}
		for k := range row {
			row[k] |= 0xff000000
		}
	}
	return packed, packedWidth
}

// colorTable returns the color table as it is coded, RFC 9649, Section
// 3.5.4: each entry less the previous one, channel by channel.
func colorTable(colors []uint32) []uint32 {
	t := make([]uint32, len(colors))
	prev := uint32(0)
	for i, c := range colors {
		t[i] = subPixels(c, prev)
		prev = c
	}
	return t
}
