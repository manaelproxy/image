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
	"fmt"
	"image"
	"image/color"
	"slices"
)

const (
	// signature is the first byte of a VP8L bitstream, RFC 9649, Section
	// 3.4.
	signature = 0x2f

	// MaxDimension is the largest width or height of a VP8L image: each
	// is stored minus one in 14 bits, RFC 9649, Section 3.4.
	MaxDimension = 1 << 14

	// Block sizes of the predictor and color transform images, as
	// size_bits, RFC 9649, Sections 3.5.1 and 3.5.2.
	predictorBits      = 4
	colorTransformBits = 5

	// maxCacheBits is the largest color_cache_code_bits, RFC 9649,
	// Section 3.6.2.3.
	maxCacheBits = 11

	// colorCacheMultiplier is the multiplier of the color cache hash, RFC
	// 9649, Section 3.6.2.3.
	colorCacheMultiplier = 0x1e35a7bd
)

// Encode returns the VP8L bitstream of m, RFC 9649, Section 3: the header
// of Section 3.4 followed by the image-stream. It is the payload of a
// 'VP8L' chunk.
//
// The image is lossless: every pixel, converted to 8-bit non-premultiplied
// RGBA with color.NRGBAModel, is reproduced exactly by a decoder,
// including the red, green and blue of fully transparent pixels.
func Encode(m image.Image) ([]byte, error) {
	b := m.Bounds()
	width, height := b.Dx(), b.Dy()
	if width < 1 || height < 1 || width > MaxDimension || height > MaxDimension {
		return nil, fmt.Errorf("vp8l: image size %dx%d is outside 1x1 to %dx%d", width, height, MaxDimension, MaxDimension)
	}
	argb := toARGB(m)

	w := &bitWriter{}
	w.writeBits(signature, 8)
	w.writeBits(uint32(width-1), 14)
	w.writeBits(uint32(height-1), 14)
	// alpha_is_used SHOULD be 0 when every alpha value is 255.
	alphaIsUsed := uint32(0)
	for _, p := range argb {
		if alpha(p) != 0xff {
			alphaIsUsed = 1
			break
		}
	}
	w.writeBits(alphaIsUsed, 1)
	w.writeBits(0, 3) // version_number
	writeImageStream(w, argb, width, height, true)
	return w.bytes(), nil
}

// EncodeAlpha returns alpha, the width × height alpha values of an image in
// scan order, compressed with the WebP lossless format for an 'ALPH' chunk,
// RFC 9649, Section 2.7.1.2: an image-stream of implicit dimensions, with
// no header, whose green channel carries the values.
//
// The other channels are constant, red and blue 0 and alpha 255, so that
// their prefix codes have a single symbol and take no bits.
func EncodeAlpha(alpha []uint8, width, height int) ([]byte, error) {
	if width < 1 || height < 1 || width > MaxDimension || height > MaxDimension {
		return nil, fmt.Errorf("vp8l: image size %dx%d is outside 1x1 to %dx%d", width, height, MaxDimension, MaxDimension)
	}
	if len(alpha) != width*height {
		return nil, fmt.Errorf("vp8l: %d alpha values for a %dx%d image", len(alpha), width, height)
	}
	argb := make([]uint32, len(alpha))
	for i, a := range alpha {
		argb[i] = argbOf(0xff, 0, a, 0)
	}
	w := &bitWriter{}
	writeImageStream(w, argb, width, height, false)
	return w.bytes(), nil
}

// toARGB returns the pixels of m in scan order as ARGB values with
// non-premultiplied alpha.
func toARGB(m image.Image) []uint32 {
	b := m.Bounds()
	argb := make([]uint32, 0, b.Dx()*b.Dy())
	switch m := m.(type) {
	case *image.NRGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()]
			for k := 0; k < len(row); k += 4 {
				argb = append(argb, argbOf(row[k+3], row[k], row[k+1], row[k+2]))
			}
		}
	case *image.RGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()]
			for k := 0; k < len(row); k += 4 {
				argb = append(argb, unpremultiply(row[k], row[k+1], row[k+2], row[k+3]))
			}
		}
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
				argb = append(argb, argbOf(c.A, c.R, c.G, c.B))
			}
		}
	}
	return argb
}

// unpremultiply converts a premultiplied 8-bit color to ARGB with the
// arithmetic of color.NRGBAModel.
func unpremultiply(r, g, b, a uint8) uint32 {
	switch a {
	case 0xff:
		return argbOf(a, r, g, b)
	case 0:
		return 0
	}
	a16 := uint32(a) * 0x101
	f := func(c uint8) uint8 { return uint8(uint32(c) * 0x101 * 0xffff / a16 >> 8) }
	return argbOf(a, f(r), f(g), f(b))
}

// writeImageStream writes argb, a width × height image, as an
// image-stream: transforms followed by the spatially coded image, RFC
// 9649, Section 3.8.1.
//
// The image is coded with the predictor transform, preceded by subtract
// green and followed by the color transform when colour is set. Those two
// transforms act between channels, and are of no use to an image whose
// only varying channel is green. An image of at most 256 colours is also
// coded with the color indexing transform alone, and the smaller of the
// two is written. argb is overwritten.
func writeImageStream(w *bitWriter, argb []uint32, width, height int, colour bool) {
	var indexed *bitWriter
	if colors := palette(argb); colors != nil {
		indexed = &bitWriter{}
		writeIndexedStream(indexed, argb, width, height, colors)
	}
	transformed := &bitWriter{}
	writeTransformedStream(transformed, argb, width, height, colour)
	if indexed != nil && indexed.bitLen() <= transformed.bitLen() {
		w.append(indexed)
	} else {
		w.append(transformed)
	}
}

// writeIndexedStream writes an image-stream with the color indexing
// transform for colors, RFC 9649, Section 3.5.4. argb is not modified.
func writeIndexedStream(w *bitWriter, argb []uint32, width, height int, colors []uint32) {
	w.writeBits(1, 1)
	w.writeBits(colorIndexingTransform, 2)
	w.writeBits(uint32(len(colors)-1), 8)
	// The color table is an image color_table_size pixels wide and one
	// high.
	writeImageData(w, colorTable(colors), len(colors), false)
	packed, packedWidth := applyColorIndexing(argb, width, height, colors)
	w.writeBits(0, 1) // No more transforms.
	writeImageData(w, packed, packedWidth, true)
}

// writeTransformedStream writes an image-stream with the subtract green,
// predictor and color transforms, RFC 9649, Sections 3.5.1 to 3.5.3, or
// with the predictor transform alone when colour is not set. They are
// written and applied in that order, and the decoder inverts them in
// reverse (Section 3.5). argb is overwritten.
func writeTransformedStream(w *bitWriter, argb []uint32, width, height int, colour bool) {
	if colour {
		w.writeBits(1, 1)
		w.writeBits(subtractGreenTransform, 2)
		subtractGreen(argb)
	}

	w.writeBits(1, 1)
	w.writeBits(predictorTransform, 2)
	w.writeBits(predictorBits-2, 3)
	cols, _ := blockGrid(width, height, predictorBits)
	writeImageData(w, applyPredictor(argb, width, height, predictorBits), cols, false)

	if colour {
		w.writeBits(1, 1)
		w.writeBits(colorTransform, 2)
		w.writeBits(colorTransformBits-2, 3)
		cols, _ = blockGrid(width, height, colorTransformBits)
		writeImageData(w, applyColorTransform(argb, width, height, colorTransformBits), cols, false)
	}

	w.writeBits(0, 1) // No more transforms.
	writeImageData(w, argb, width, true)
}

// Indices of the prefix codes in a prefix code group, RFC 9649, Section
// 3.7.2.
const (
	codeGreen = iota
	codeRed
	codeBlue
	codeAlpha
	codeDistance
	numCodes
)

// writeImageData writes argb, an image width pixels wide, as a spatially
// coded image when it is the ARGB image (isARGB) and as an entropy-coded
// image otherwise, RFC 9649, Section 3.8.3. Either way one prefix code
// group covers the whole image, so the meta prefix bit of the ARGB image
// is 0.
//
// The color cache size is the one, among no cache and every size the
// format allows, that makes the prefix codes and the coded pixels the
// smallest. The backward references are found once, before the cache is
// considered, and are not revised.
func writeImageData(w *bitWriter, argb []uint32, width int, isARGB bool) {
	tokens := backwardReferences(argb, width)
	base := histograms(tokens, 0)

	bestBits, bestCacheBits := -1, 0
	var bestCodes [numCodes]*prefixCode
	for cacheBits := 0; cacheBits <= maxCacheBits; cacheBits++ {
		hist := base
		if cacheBits > 0 {
			hist = cacheHistograms(base, tokens, argb, cacheBits)
		}
		var codes [numCodes]*prefixCode
		var header bitWriter
		n := 1 // color-cache-info
		if cacheBits > 0 {
			n += 4
		}
		for k := range codes {
			codes[k] = newPrefixCode(hist[k])
			codes[k].writeHeader(&header)
			n += codes[k].cost(hist[k])
		}
		n += header.bitLen()
		if bestBits < 0 || n < bestBits {
			bestBits, bestCacheBits, bestCodes = n, cacheBits, codes
		}
	}

	// Section 3.6.2.3: color-cache-info.
	if bestCacheBits > 0 {
		w.writeBits(1, 1)
		w.writeBits(uint32(bestCacheBits), 4)
		walkColorCache(tokens, argb, bestCacheBits, func(i int, k uint32) {
			tokens[i] = token{kind: tokenCacheIndex, value: k}
		})
	} else {
		w.writeBits(0, 1)
	}
	if isARGB {
		w.writeBits(0, 1) // Section 3.7.2.2: a single meta prefix code.
	}
	for _, c := range bestCodes {
		c.writeHeader(w)
	}
	writeTokens(w, tokens, &bestCodes)
}

// cacheIndex is the color cache index of p, RFC 9649, Section 3.6.2.3.
func cacheIndex(p uint32, cacheBits int) uint32 {
	return colorCacheMultiplier * p >> (32 - cacheBits)
}

// walkColorCache keeps a color cache of 1 << cacheBits entries over
// tokens, literals and copies of argb, and calls hit for each literal
// tokens[i] that is found in it at index k. The cache is kept as the
// decoder keeps it, RFC 9649, Section 3.6.2.3: it starts as zeros and
// every pixel, literal or copied, is inserted in stream order.
func walkColorCache(tokens []token, argb []uint32, cacheBits int, hit func(i int, k uint32)) {
	cache := make([]uint32, 1<<cacheBits)
	pos := 0
	for i, t := range tokens {
		switch t.kind {
		case tokenLiteral:
			k := cacheIndex(t.value, cacheBits)
			if cache[k] == t.value {
				hit(i, k)
			} else {
				cache[k] = t.value
			}
			pos++
		case tokenCopy:
			for _, p := range argb[pos : pos+int(t.length)] {
				cache[cacheIndex(p, cacheBits)] = p
			}
			pos += int(t.length)
		}
	}
}

// cacheHistograms returns the histograms of tokens, whose histograms
// without a color cache are base, once the literals found in a color cache
// of 1 << cacheBits entries are replaced by cache indices.
func cacheHistograms(base [numCodes][]uint32, tokens []token, argb []uint32, cacheBits int) [numCodes][]uint32 {
	var h [numCodes][]uint32
	for k := range h {
		h[k] = slices.Clone(base[k])
	}
	h[codeGreen] = append(h[codeGreen], make([]uint32, 1<<cacheBits)...)
	walkColorCache(tokens, argb, cacheBits, func(i int, k uint32) {
		p := tokens[i].value
		h[codeGreen][green(p)]--
		h[codeRed][red(p)]--
		h[codeBlue][blue(p)]--
		h[codeAlpha][alpha(p)]--
		h[codeGreen][256+numLengthCodes+k]++
	})
	return h
}

// histograms counts the symbols of each prefix code that tokens use. The
// green alphabet holds 256 literals, 24 length prefix codes and the color
// cache indices, RFC 9649, Section 3.7.2.1.2.
func histograms(tokens []token, cacheBits int) [numCodes][]uint32 {
	var h [numCodes][]uint32
	cacheSize := 0
	if cacheBits > 0 {
		cacheSize = 1 << cacheBits
	}
	h[codeGreen] = make([]uint32, 256+numLengthCodes+cacheSize)
	h[codeRed] = make([]uint32, 256)
	h[codeBlue] = make([]uint32, 256)
	h[codeAlpha] = make([]uint32, 256)
	h[codeDistance] = make([]uint32, numDistanceCodes)
	for _, t := range tokens {
		switch t.kind {
		case tokenLiteral:
			h[codeGreen][green(t.value)]++
			h[codeRed][red(t.value)]++
			h[codeBlue][blue(t.value)]++
			h[codeAlpha][alpha(t.value)]++
		case tokenCacheIndex:
			h[codeGreen][256+numLengthCodes+t.value]++
		case tokenCopy:
			lc, _, _ := prefixEncode(uint32(t.length))
			h[codeGreen][256+lc]++
			dc, _, _ := prefixEncode(t.value)
			h[codeDistance][dc]++
		}
	}
	return h
}

// writeTokens writes the LZ77-coded image, RFC 9649, Section 3.7.2.3.
func writeTokens(w *bitWriter, tokens []token, codes *[numCodes]*prefixCode) {
	for _, t := range tokens {
		switch t.kind {
		case tokenLiteral:
			codes[codeGreen].writeSymbol(w, int(green(t.value)))
			codes[codeRed].writeSymbol(w, int(red(t.value)))
			codes[codeBlue].writeSymbol(w, int(blue(t.value)))
			codes[codeAlpha].writeSymbol(w, int(alpha(t.value)))
		case tokenCacheIndex:
			codes[codeGreen].writeSymbol(w, 256+numLengthCodes+int(t.value))
		case tokenCopy:
			lc, n, extra := prefixEncode(uint32(t.length))
			codes[codeGreen].writeSymbol(w, 256+int(lc))
			w.writeBits(extra, uint(n))
			dc, n, extra := prefixEncode(t.value)
			codes[codeDistance].writeSymbol(w, int(dc))
			w.writeBits(extra, uint(n))
		}
	}
}
