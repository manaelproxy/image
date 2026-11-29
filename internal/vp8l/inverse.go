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

import "encoding/binary"

// The decoder keeps pixels as image.NRGBA does, red, green, blue and alpha
// bytes in that order, so that the decoded image needs no conversion. Read
// as a little-endian 32-bit word, a pixel has red in the least
// significant byte and alpha in the most significant, so it differs from
// the ARGB value of RFC 9649, Section 3.2, only in that red and blue
// trade places; every operation of the format that does not single out
// red or blue works on either.

// loadPixel returns pixel i of pix.
func loadPixel(pix []byte, i int) uint32 { return binary.LittleEndian.Uint32(pix[4*i:]) }

// storePixel sets pixel i of pix to p.
func storePixel(pix []byte, i int, p uint32) { binary.LittleEndian.PutUint32(pix[4*i:], p) }

// swapRB converts between a pixel as the decoder keeps it and the ARGB
// value of RFC 9649, Section 3.2.
func swapRB(p uint32) uint32 { return p&0xff00ff00 | p>>16&0xff | p&0xff<<16 }

// addPixels adds a and b channel by channel, modulo 256.
func addPixels(a, b uint32) uint32 {
	return (a&0x00ff00ff+b&0x00ff00ff)&0x00ff00ff | (a&0xff00ff00+b&0xff00ff00)&0xff00ff00
}

// avg2 is Average2, RFC 9649, Section 3.5.1, on each channel: the common
// bits plus half the differing ones, which rounds down as (a + b) / 2
// does.
func avg2(a, b uint32) uint32 { return a&b + (a^b)&0xfefefefe>>1 }

// channelDistance returns the sum of the absolute differences of the
// channels of a and b.
func channelDistance(a, b uint32) int {
	n := 0
	for shift := 0; shift < 32; shift += 8 {
		n += abs(int(a>>shift&0xff) - int(b>>shift&0xff))
	}
	return n
}

// selectPixel is Select, RFC 9649, Section 3.5.1. The distance of the
// estimate L + T - TL from L is that of T from TL, and its distance from T
// that of L from TL.
func selectPixel(l, t, tl uint32) uint32 {
	if channelDistance(t, tl) < channelDistance(l, tl) {
		return l
	}
	return t
}

// clampFull is ClampAddSubtractFull, RFC 9649, Section 3.5.1, on each
// channel.
func clampFull(a, b, c uint32) uint32 {
	var p uint32
	for shift := 0; shift < 32; shift += 8 {
		v := int(a>>shift&0xff) + int(b>>shift&0xff) - int(c>>shift&0xff)
		p |= uint32(clamp255(v)) << shift
	}
	return p
}

// clampHalf is ClampAddSubtractHalf, RFC 9649, Section 3.5.1, on each
// channel. Go's integer division truncates toward zero, as C's does.
func clampHalf(a, b uint32) uint32 {
	var p uint32
	for shift := 0; shift < 32; shift += 8 {
		x, y := int(a>>shift&0xff), int(b>>shift&0xff)
		p |= uint32(clamp255(x+(x-y)/2)) << shift
	}
	return p
}

// inversePredictor inverts the predictor transform, RFC 9649, Section
// 3.5.1, on the width × height image in pix, whose blocks of 1 << sizeBits
// pixels take their prediction modes from the green of modes. The modes
// have been reduced to below numPredictors.
func inversePredictor(pix []byte, width, height, sizeBits int, modes []byte) {
	// The top row is predicted from the left, starting from black.
	l := uint32(0xff000000)
	for x := range width {
		l = addPixels(loadPixel(pix, x), l)
		storePixel(pix, x, l)
	}
	cols, _ := blockGrid(width, height, sizeBits)
	for y := 1; y < height; y++ {
		row := pix[4*y*width : 4*(y+1)*width]
		// top runs one pixel into row, so that the rightmost pixel finds
		// as its TR the leftmost pixel of its own row, as the
		// specification requires.
		top := pix[4*(y-1)*width : 4*y*width+4]
		// The leftmost column is predicted from the top.
		storePixel(row, 0, addPixels(loadPixel(row, 0), loadPixel(top, 0)))
		blockModes := modes[4*(y>>sizeBits)*cols:]
		for x := 1; x < width; {
			bx := x >> sizeBits
			end := min((bx+1)<<sizeBits, width)
			predictRun(blockModes[4*bx+1], row, top, x, end)
			x = end
		}
	}
}

// predictRun inverts prediction mode for the pixels x0 to x1 - 1 of row,
// x0 at least 1, whose row above is top, Table 2 of RFC 9649, Section
// 3.5.1.
func predictRun(mode byte, row, top []byte, x0, x1 int) {
	l := loadPixel(row, x0-1)
	switch mode {
	case 0:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), 0xff000000))
		}
		return
	case 1:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), l)
			storePixel(row, x, l)
		}
	case 2:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), loadPixel(top, x)))
		}
	case 3:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), loadPixel(top, x+1)))
		}
	case 4:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), loadPixel(top, x-1)))
		}
	case 5:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), avg2(avg2(l, loadPixel(top, x+1)), loadPixel(top, x)))
			storePixel(row, x, l)
		}
	case 6:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), avg2(l, loadPixel(top, x-1)))
			storePixel(row, x, l)
		}
	case 7:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), avg2(l, loadPixel(top, x)))
			storePixel(row, x, l)
		}
	case 8:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), avg2(loadPixel(top, x-1), loadPixel(top, x))))
		}
	case 9:
		for x := x0; x < x1; x++ {
			storePixel(row, x, addPixels(loadPixel(row, x), avg2(loadPixel(top, x), loadPixel(top, x+1))))
		}
	case 10:
		for x := x0; x < x1; x++ {
			pred := avg2(avg2(l, loadPixel(top, x-1)), avg2(loadPixel(top, x), loadPixel(top, x+1)))
			l = addPixels(loadPixel(row, x), pred)
			storePixel(row, x, l)
		}
	case 11:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), selectPixel(l, loadPixel(top, x), loadPixel(top, x-1)))
			storePixel(row, x, l)
		}
	case 12:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), clampFull(l, loadPixel(top, x), loadPixel(top, x-1)))
			storePixel(row, x, l)
		}
	case 13:
		for x := x0; x < x1; x++ {
			l = addPixels(loadPixel(row, x), clampHalf(avg2(l, loadPixel(top, x)), loadPixel(top, x-1)))
			storePixel(row, x, l)
		}
	}
}

// inverseColorTransform inverts the color transform, RFC 9649, Section
// 3.5.2, on the width × height image in pix, whose blocks of 1 << sizeBits
// pixels take their ColorTransformElement from elements: red_to_blue in
// red, green_to_blue in green and green_to_red in blue.
func inverseColorTransform(pix []byte, width, height, sizeBits int, elements []byte) {
	cols, _ := blockGrid(width, height, sizeBits)
	for y := range height {
		row := pix[4*y*width : 4*(y+1)*width]
		rowElements := elements[4*(y>>sizeBits)*cols:]
		for x := 0; x < width; {
			bx := x >> sizeBits
			end := min((bx+1)<<sizeBits, width)
			e := rowElements[4*bx:]
			redToBlue, greenToBlue, greenToRed := int(int8(e[0])), int(int8(e[1])), int(int8(e[2]))
			for ; x < end; x++ {
				p := row[4*x:][:3]
				g := int(int8(p[1]))
				r := p[0] + uint8(greenToRed*g>>5)
				p[2] += uint8(greenToBlue*g>>5) + uint8(redToBlue*int(int8(r))>>5)
				p[0] = r
			}
		}
	}
}

// addGreen inverts the subtract green transform, AddGreenToBlueAndRed in
// RFC 9649, Section 3.5.3, on the pixels in pix.
func addGreen(pix []byte) {
	for i := 0; i+4 <= len(pix); i += 4 {
		p := pix[i : i+3]
		p[0] += p[1]
		p[2] += p[1]
	}
}

// inverseColorIndexing inverts the color indexing transform, RFC 9649,
// Section 3.5.4: it replaces the packedWidth × height image of bundled
// indices at the start of pix with the width × height image of their
// colours from table, in place.
func inverseColorIndexing(pix []byte, width, height, packedWidth, widthBits int, table *[maxPaletteSize]uint32) {
	if widthBits == 0 {
		for i := range width * height {
			storePixel(pix, i, table[pix[4*i+1]])
		}
		return
	}
	// Each packed pixel holds 1 << widthBits indices of bitsPerIndex
	// bits in its green, the first in the least significant bits. The
	// image is expanded from its end, so that no packed pixel is
	// overwritten before its last index has been read.
	bitsPerIndex := 8 >> widthBits
	indexMask := byte(1<<bitsPerIndex - 1)
	xMask := 1<<widthBits - 1
	for y := height - 1; y >= 0; y-- {
		packed := pix[4*y*packedWidth : 4*(y+1)*packedWidth]
		for x := width - 1; x >= 0; x-- {
			g := packed[4*(x>>widthBits)+1]
			k := g >> ((x & xMask) * bitsPerIndex) & indexMask
			storePixel(pix, y*width+x, table[k])
		}
	}
}
