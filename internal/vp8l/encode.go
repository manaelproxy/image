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
	"math/bits"
	"slices"
)

const (
	// signature is the first byte of a VP8L bitstream, RFC 9649, Section
	// 3.4.
	signature = 0x2f

	// MaxDimension is the largest width or height of a VP8L image: each
	// is stored minus one in 14 bits, RFC 9649, Section 3.4.
	MaxDimension = 1 << 14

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
// The image is coded with the transforms that planTransforms chooses,
// among which subtract green and the color transform are considered only
// when colour is set: they act between channels, and are of no use to an
// image whose only varying channel is green. An image of at most 256
// colours is also coded with the color indexing transform alone, and the
// smaller of the two is written. argb is overwritten.
func writeImageStream(w *bitWriter, argb []uint32, width, height int, colour bool) {
	var indexed *bitWriter
	if colors := palette(argb); colors != nil {
		indexed = &bitWriter{}
		writeIndexedStream(indexed, argb, width, height, colors)
	}
	transformed := &bitWriter{}
	writeTransformedStream(transformed, argb, width, height, planTransforms(argb, width, height, colour))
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

// transformPlan is the set of transforms an image-stream is coded with
// when it is not color indexed.
type transformPlan struct {
	subtractGreen bool
	// predictorBits is the size_bits of the predictor transform, and 0
	// when it is not applied; predictors is its predictor image.
	predictorBits int
	predictors    []uint32
	// colorBits is the size_bits of the color transform, and 0 when it
	// is not applied; elements is its color transform image.
	colorBits int
	elements  []uint32
}

// Range of size_bits, RFC 9649, Sections 3.5.1 and 3.5.2: ReadBits(3) + 2.
const (
	minSizeBits = 2
	maxSizeBits = 9
)

// planTransforms chooses the transforms for argb, a width × height image,
// and the block sizes of the predictor and color transform images (RFC
// 9649, Sections 3.5.1 and 3.5.2), by the estimate of entropy.go: the
// bits of the transformed image and of those images. argb is not
// modified.
//
// The predictor transform is chosen first, on the image after subtract
// green when colour is set, and then the color transform on its
// residuals; for each, searchSizes tries the block sizes, and the
// transform is left out if no size lowers the estimate. Subtract green is
// then left out too if the image takes fewer bits without it, with the
// same predictor modes and the color transform at the block size already
// chosen. Choosing the modes again without subtract green, or searching
// the sizes again, would double the time for a gain that is seldom
// there.
func planTransforms(argb []uint32, width, height int, colour bool) transformPlan {
	work := slices.Clone(argb)
	if colour {
		subtractGreen(work)
	}
	plan := transformPlan{subtractGreen: colour}
	raw := channelBits(work)
	plan.predictorBits, plan.predictors, _ = searchSizes(allSizes(width, height), raw[0]+raw[1]+raw[2]+raw[3],
		func(sizeBits int) ([]uint32, float64) { return choosePredictors(work, width, height, sizeBits) })
	if !colour {
		return plan
	}

	// colorStage applies the predictor transform to work and chooses the
	// color transform for the residuals, returning its estimate together
	// with that of the green and alpha residuals, which the color
	// transform leaves as they are. The modes chosen with subtract green
	// are used for both, so the bits of the predictor image are left out.
	colorStage := func(work []uint32, sizes sizeRange) (sizeBits int, elements []uint32, bits float64) {
		if plan.predictorBits > 0 {
			applyPredictor(work, width, height, plan.predictorBits, plan.predictors)
		}
		residual := channelBits(work)
		rb := residual[codeRed] + residual[codeBlue]
		sizeBits, elements, bits = searchSizes(sizes, rb,
			func(sizeBits int) ([]uint32, float64) { return chooseColorTransform(work, width, height, sizeBits) })
		return sizeBits, elements, bits + residual[codeGreen] + residual[codeAlpha]
	}
	var bits float64
	plan.colorBits, plan.elements, bits = colorStage(work, allSizes(width, height))

	sizes := sizeRange{plan.colorBits, plan.colorBits}
	if plan.colorBits == 0 {
		sizes = sizeRange{} // Empty: the transform is left out again.
	}
	colorBits, elements, altBits := colorStage(slices.Clone(argb), sizes)
	if altBits < bits {
		plan.subtractGreen, plan.colorBits, plan.elements = false, colorBits, elements
	}
	return plan
}

// sizeRange is a range of size_bits to search, from lo to hi. The zero
// value holds no size.
type sizeRange struct{ lo, hi int }

// allSizes returns the range of size_bits for a width × height image, up
// to the first size whose single block covers the image: a larger block
// gives the same transform image.
func allSizes(width, height int) sizeRange {
	return sizeRange{minSizeBits, min(maxSizeBits, max(minSizeBits, bits.Len(uint(max(width, height)-1))))}
}

// searchSizes returns the size_bits in r for which choose returns the
// fewest bits, with what choose returns for it, or 0 and bits if none
// returns fewer than bits, which leaving the transform out takes. The
// sizes are tried from the smallest up, and once one has returned fewer
// bits the search stops at the first that returns more than the best so
// far. A larger size wins a tie, since its image is smaller than the
// estimate counts, and leaving the transform out wins a tie with any
// size.
func searchSizes[T any](r sizeRange, bits float64, choose func(sizeBits int) (T, float64)) (int, T, float64) {
	best := 0
	var result T
	for sb := max(r.lo, minSizeBits); sb <= r.hi; sb++ {
		v, n := choose(sb)
		if n < bits || best != 0 && n == bits {
			best, result, bits = sb, v, n
		} else if best != 0 {
			break
		}
	}
	return best, result, bits
}

// writeTransformedStream writes an image-stream with the transforms of
// plan, in the order subtract green, predictor and color transform, RFC
// 9649, Sections 3.5.1 to 3.5.3. They are applied in that order, and the
// decoder inverts them in reverse (Section 3.5). argb is overwritten.
func writeTransformedStream(w *bitWriter, argb []uint32, width, height int, plan transformPlan) {
	if plan.subtractGreen {
		w.writeBits(1, 1)
		w.writeBits(subtractGreenTransform, 2)
		subtractGreen(argb)
	}
	if plan.predictorBits > 0 {
		w.writeBits(1, 1)
		w.writeBits(predictorTransform, 2)
		w.writeBits(uint32(plan.predictorBits-minSizeBits), 3)
		cols, _ := blockGrid(width, height, plan.predictorBits)
		applyPredictor(argb, width, height, plan.predictorBits, plan.predictors)
		writeImageData(w, plan.predictors, cols, false)
	}
	if plan.colorBits > 0 {
		w.writeBits(1, 1)
		w.writeBits(colorTransform, 2)
		w.writeBits(uint32(plan.colorBits-minSizeBits), 3)
		cols, _ := blockGrid(width, height, plan.colorBits)
		applyColorTransform(argb, width, height, plan.colorBits, plan.elements)
		writeImageData(w, plan.elements, cols, false)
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
// image otherwise, RFC 9649, Section 3.8.3. Only the ARGB image may have
// an entropy image and several prefix code groups (Section 3.7.2.2);
// chooseEntropyImage decides whether it does.
//
// The color cache size is the one, among no cache and every size the
// format allows, that makes the prefix codes and the coded pixels the
// smallest with a single prefix code group. The backward references are
// found once, before the cache and the groups are considered, and are not
// revised.
func writeImageData(w *bitWriter, argb []uint32, width int, isARGB bool) {
	tokens := backwardReferences(argb, width)
	cacheBits := chooseCacheBits(tokens, argb)
	if cacheBits > 0 {
		walkColorCache(tokens, argb, cacheBits, func(i int, k uint32) {
			tokens[i] = token{kind: tokenCacheIndex, value: k}
		})
	}
	var meta *entropyImage
	var codes [][numCodes]*prefixCode
	if isARGB {
		meta, codes = chooseEntropyImage(tokens, width, len(argb)/width, cacheBits)
	} else {
		codes, _ = groupCodes([][numCodes][]uint32{histograms(tokens, cacheBits)})
	}
	writeCodedImage(w, tokens, width, cacheBits, isARGB, meta, codes)
}

// writeCodedImage writes tokens, the LZ77-coded image width pixels wide
// with a color cache of 1 << cacheBits entries, 0 for none, as the image
// data of RFC 9649, Section 3.8.3, coded with codes: the ARGB image
// (isARGB) with the entropy image meta, or with a single group if meta is
// nil, and an entropy-coded image, which has a single group, otherwise.
func writeCodedImage(w *bitWriter, tokens []token, width, cacheBits int, isARGB bool, meta *entropyImage, codes [][numCodes]*prefixCode) {
	// Section 3.6.2.3: color-cache-info.
	if cacheBits > 0 {
		w.writeBits(1, 1)
		w.writeBits(uint32(cacheBits), 4)
	} else {
		w.writeBits(0, 1)
	}
	if isARGB {
		// Section 3.7.2.2: the meta prefix bit and the entropy image.
		if meta == nil {
			w.writeBits(0, 1)
		} else {
			w.writeBits(1, 1)
			w.writeBits(uint32(meta.bits-minSizeBits), 3)
			writeImageData(w, meta.pixels(), meta.cols, false)
		}
	}
	// Section 3.7.2.2.2: the prefix codes of each group in turn.
	for g := range codes {
		for _, c := range codes[g] {
			c.writeHeader(w)
		}
	}
	writeTokens(w, tokens, width, codes, meta)
}

// chooseCacheBits returns the color_cache_code_bits, 0 for no cache, with
// which tokens, the LZ77-coded image argb, take the fewest bits in a
// single prefix code group.
func chooseCacheBits(tokens []token, argb []uint32) int {
	base := histograms(tokens, 0)
	bestBits, bestCacheBits := -1, 0
	for cacheBits := 0; cacheBits <= maxCacheBits; cacheBits++ {
		hist := base
		if cacheBits > 0 {
			hist = cacheHistograms(base, tokens, argb, cacheBits)
		}
		n := 1 // color-cache-info
		if cacheBits > 0 {
			n += 4
		}
		_, bits := groupCodes([][numCodes][]uint32{hist})
		n += bits
		if bestBits < 0 || n < bestBits {
			bestBits, bestCacheBits = n, cacheBits
		}
	}
	return bestCacheBits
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
	return groupHistograms(tokens, nil, 1, cacheBits)[0]
}

// writeTokens writes the LZ77-coded image, RFC 9649, Section 3.7.2.3,
// an image width pixels wide, coding each token with the codes of its
// group in the entropy image meta, or with codes[0] when meta is nil.
func writeTokens(w *bitWriter, tokens []token, width int, codes [][numCodes]*prefixCode, meta *entropyImage) {
	c := groupCursor{e: meta, width: width}
	for _, t := range tokens {
		g := &codes[c.next(t)]
		switch t.kind {
		case tokenLiteral:
			g[codeGreen].writeSymbol(w, int(green(t.value)))
			g[codeRed].writeSymbol(w, int(red(t.value)))
			g[codeBlue].writeSymbol(w, int(blue(t.value)))
			g[codeAlpha].writeSymbol(w, int(alpha(t.value)))
		case tokenCacheIndex:
			g[codeGreen].writeSymbol(w, 256+numLengthCodes+int(t.value))
		case tokenCopy:
			lc, n, extra := prefixEncode(uint32(t.length))
			g[codeGreen].writeSymbol(w, 256+int(lc))
			w.writeBits(extra, uint(n))
			dc, n, extra := prefixEncode(t.value)
			g[codeDistance].writeSymbol(w, int(dc))
			w.writeBits(extra, uint(n))
		}
	}
}
