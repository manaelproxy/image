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

import "slices"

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

// subPixels subtracts b from a channel by channel, modulo 256.
func subPixels(a, b uint32) uint32 {
	return mapChannels(a, b, func(x, y uint8) uint8 { return x - y })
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

func average2(a, b uint32) uint32 {
	return mapChannels(a, b, func(x, y uint8) uint8 { return uint8((uint16(x) + uint16(y)) / 2) })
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

// residualCost is the cost by which prediction modes are compared: the sum
// of the magnitudes of the residual's channels, read as signed 8-bit
// values.
func residualCost(r uint32) int {
	n := 0
	for shift := 0; shift < 32; shift += 8 {
		n += abs(int(int8(r >> shift)))
	}
	return n
}

// blockGrid returns the number of columns and rows of blocks of 1 <<
// sizeBits pixels covering a width × height image, DIV_ROUND_UP in RFC
// 9649, Section 3.5.1.
func blockGrid(width, height, sizeBits int) (cols, rows int) {
	return (width + 1<<sizeBits - 1) >> sizeBits, (height + 1<<sizeBits - 1) >> sizeBits
}

// applyPredictor replaces argb, a width × height image, with its
// residuals under the predictor transform, RFC 9649, Section 3.5.1, and
// returns the predictor image. Each block of 1 << sizeBits pixels uses the
// mode whose residuals have the lowest residualCost.
func applyPredictor(argb []uint32, width, height, sizeBits int) []uint32 {
	cols, rows := blockGrid(width, height, sizeBits)
	modes := make([]uint32, cols*rows)
	for by := range rows {
		for bx := range cols {
			x0, y0 := bx<<sizeBits, by<<sizeBits
			x1, y1 := min(x0+1<<sizeBits, width), min(y0+1<<sizeBits, height)
			best, bestCost := 0, -1
			for mode := range numPredictors {
				cost := 0
				for y := max(y0, 1); y < y1; y++ {
					for x := max(x0, 1); x < x1; x++ {
						i := y*width + x
						cost += residualCost(subPixels(argb[i], predict(mode, argb, width, i)))
					}
				}
				if bestCost < 0 || cost < bestCost {
					best, bestCost = mode, cost
				}
			}
			// The mode is carried in the green channel; alpha is 255 by
			// convention.
			modes[by*cols+bx] = argbOf(0xff, 0, uint8(best), 0)
		}
	}

	// A prediction reads only pixels before the current one in scan
	// order, so working from the last pixel back keeps every neighbour
	// that is still to be read unchanged.
	for y := height - 1; y >= 0; y-- {
		for x := width - 1; x >= 0; x-- {
			i := y*width + x
			var pred uint32
			switch {
			case x == 0 && y == 0:
				// Section 3.5.1: the top-left pixel is predicted as
				// 0xff000000, the rest of the top row from L and the
				// rest of the leftmost column from T, whatever the mode.
				pred = 0xff000000
			case y == 0:
				pred = argb[i-1]
			case x == 0:
				pred = argb[i-width]
			default:
				mode := int(green(modes[(y>>sizeBits)*cols+x>>sizeBits]))
				pred = predict(mode, argb, width, i)
			}
			argb[i] = subPixels(argb[i], pred)
		}
	}
	return modes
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

// bestMultiplier chooses t for which the values ys[k] - (t * xs[k] >> 5)
// are smallest in magnitude. The least-squares fit gives a first estimate,
// which is checked against its neighbours and against 0.
func bestMultiplier(xs, ys []int8) int8 {
	var sxy, sxx int
	for k, x := range xs {
		sxy += int(x) * int(ys[k])
		sxx += int(x) * int(x)
	}
	if sxx == 0 {
		return 0
	}
	est := (32*sxy + sxx/2) / sxx
	if 32*sxy < 0 {
		est = (32*sxy - sxx/2) / sxx
	}
	cost := func(t int8) int {
		n := 0
		for k, x := range xs {
			n += abs(int(int8(int(ys[k]) - colorTransformDelta(t, x))))
		}
		return n
	}
	best := int8(0)
	bestCost := cost(0)
	for t := est - 2; t <= est+2; t++ {
		if t < -128 || t > 127 || t == 0 {
			continue
		}
		if c := cost(int8(t)); c < bestCost {
			best, bestCost = int8(t), c
		}
	}
	return best
}

// applyColorTransform applies the color transform, RFC 9649, Section
// 3.5.2, to argb, a width × height image, and returns the color transform
// image. Each block of 1 << sizeBits pixels gets its own element, fitted
// to the block's pixels by bestMultiplier.
func applyColorTransform(argb []uint32, width, height, sizeBits int) []uint32 {
	cols, rows := blockGrid(width, height, sizeBits)
	elements := make([]uint32, cols*rows)
	n := 1 << (2 * sizeBits)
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
			e.greenToRed = bestMultiplier(gs, rs)
			e.greenToBlue = bestMultiplier(gs, bs)
			for k, g := range gs {
				bs[k] = int8(int(bs[k]) - colorTransformDelta(e.greenToBlue, g))
			}
			e.redToBlue = bestMultiplier(rs, bs)

			for y := y0; y < y1; y++ {
				row := argb[y*width+x0 : y*width+x1]
				for k, p := range row {
					row[k] = e.forward(p)
				}
			}
			// Section 3.5.2: alpha 255, red_to_blue in red, green_to_blue
			// in green and green_to_red in blue.
			elements[by*cols+bx] = argbOf(0xff, uint8(e.redToBlue), uint8(e.greenToBlue), uint8(e.greenToRed))
		}
	}
	return elements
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
