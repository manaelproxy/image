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
	"encoding/binary"
	"image"
	"image/color"
	"io"
)

// FormatError reports that the input is not a valid VP8L bitstream.
type FormatError string

func (e FormatError) Error() string { return "vp8l: invalid format: " + string(e) }

// UnsupportedError reports that the input exceeds a limit of the decoder
// that RFC 9649 does not set.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "vp8l: unsupported: " + string(e) }

// errUnexpectedEOF is returned for a bitstream that ends before the image
// does.
var errUnexpectedEOF = io.ErrUnexpectedEOF

const (
	// headerSize is the size of the VP8L header: the signature, the two
	// 14-bit sizes, alpha_is_used and version_number, RFC 9649, Section
	// 3.4.
	headerSize = 5

	// tableBudget is the number of 4-byte prefix code table entries that
	// the decoding of one image may allocate, for the tables and the
	// prefix code groups that hold them, besides one per pixel: 16 MiB.
	// RFC 9649 lets an image have up to 65536 prefix code groups of five
	// codes each, and lets a few bits describe a code with a table of
	// thousands of entries, so tables are built only for the groups that
	// the image uses, and their total is bounded so that it stays in
	// proportion to the image. A stream from an encoder that chooses its
	// groups for compression stays far below it: cwebp at its most
	// thorough setting uses at most 15 groups on the test corpus.
	tableBudget = 1 << 22

	// groupEntries is the size of a prefixGroup on a 64-bit platform, 40
	// bytes for each of its prefixDecoders, in table entries of 4 bytes.
	groupEntries = numCodes * 40 / 4

	// minGroupBits is the fewest bits a prefix code group takes, which
	// bounds the number of groups by the bits left in the stream.
	minGroupBits = numCodes * minPrefixCodeBits
)

// DecodeConfig returns the colour model, color.NRGBAModel, and the
// dimensions of the VP8L bitstream data, the payload of a 'VP8L' chunk,
// from its header, RFC 9649, Section 3.4. It reads only the header.
func DecodeConfig(data []byte) (image.Config, error) {
	w, h, err := readHeader(data)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: w, Height: h}, nil
}

// Decode decodes the VP8L bitstream data, the payload of a 'VP8L' chunk:
// the header of RFC 9649, Section 3.4, followed by the image-stream of
// Section 3.8. Bytes after the end of the image are ignored.
//
// A bitstream that ends early returns io.ErrUnexpectedEOF, a malformed
// one a FormatError, and one whose prefix codes exceed the decoder's
// limit an UnsupportedError. Memory use is bounded by the size of the
// image that the header declares: 4 bytes per pixel for the image, and at
// most 8 bytes per pixel more, plus 16 MiB, for the prefix codes and the
// subresolution images, which round up to whole blocks. A caller therefore checks the size from
// DecodeConfig against its budget first.
func Decode(data []byte) (*image.NRGBA, error) {
	w, h, err := readHeader(data)
	if err != nil {
		return nil, err
	}
	pix, err := newDecoder(data[headerSize:], w, h).decode()
	if err != nil {
		return nil, err
	}
	return &image.NRGBA{Pix: pix, Stride: 4 * w, Rect: image.Rect(0, 0, w, h)}, nil
}

// DecodeAlpha decodes data, the content of an 'ALPH' chunk compressed
// with the WebP lossless format after its header byte, and returns the
// width × height alpha values in scan order, RFC 9649, Section 2.7.1.2:
// data is an image-stream of implicit dimensions, without the header, and
// the values are its green channel. It is the inverse of EncodeAlpha, and
// returns the same errors as Decode.
func DecodeAlpha(data []byte, width, height int) ([]uint8, error) {
	if width < 1 || height < 1 || width > MaxDimension || height > MaxDimension {
		return nil, FormatError("image size outside 1x1 to 16384x16384")
	}
	pix, err := newDecoder(data, width, height).decode()
	if err != nil {
		return nil, err
	}
	alpha := make([]uint8, width*height)
	for i := range alpha {
		alpha[i] = pix[4*i+1]
	}
	return alpha, nil
}

// readHeader checks the header of RFC 9649, Section 3.4, and returns the
// image size.
func readHeader(data []byte) (width, height int, err error) {
	if len(data) < headerSize {
		return 0, 0, errUnexpectedEOF
	}
	if data[0] != signature {
		return 0, 0, FormatError("missing VP8L signature")
	}
	bits := binary.LittleEndian.Uint32(data[1:])
	width = int(bits&(1<<14-1)) + 1
	height = int(bits>>14&(1<<14-1)) + 1
	// bits>>28&1 is alpha_is_used, a hint that does not affect decoding.
	if v := bits >> 29; v != 0 {
		return 0, 0, FormatError("version_number is not 0")
	}
	return width, height, nil
}

// decoder decodes one image-stream.
type decoder struct {
	br            bitReader
	codes         codeReader
	width, height int
}

func newDecoder(data []byte, width, height int) *decoder {
	d := &decoder{br: bitReader{data: data}, width: width, height: height}
	d.codes.budget = tableBudget + width*height
	return d
}

// decode decodes the image-stream. Any error once the stream has run out
// is reported as its truncation: the zero bits read past its end may well
// make no sense.
func (d *decoder) decode() ([]byte, error) {
	pix, err := d.decodeImageStream()
	if err != nil && d.br.overrun() {
		return nil, errUnexpectedEOF
	}
	return pix, err
}

// transform is a transform read from the stream, RFC 9649, Section 3.5,
// with the data its inverse needs.
type transform struct {
	kind uint32
	// width is the width of the image that the transform applies to.
	// The color indexing transform turns it into packedWidth.
	width       int
	sizeBits    int
	data        []byte // Predictor or color transform image.
	colorTable  *[maxPaletteSize]uint32
	widthBits   int
	packedWidth int
}

// decodeImageStream decodes an image-stream, RFC 9649, Section 3.8.1:
// the transforms and the spatially coded image. It returns the image as
// NRGBA pixels, 4 bytes each in scan order.
func (d *decoder) decodeImageStream() ([]byte, error) {
	var transforms []transform
	var seen [4]bool
	width := d.width
	// Section 3.5: each transform may be used once only, which bounds
	// their number at four.
	for d.br.readBits(1) == 1 {
		t := transform{kind: d.br.readBits(2), width: width}
		if seen[t.kind] {
			return nil, FormatError("transform used more than once")
		}
		seen[t.kind] = true
		switch t.kind {
		case predictorTransform, colorTransform:
			// Sections 3.5.1 and 3.5.2.
			t.sizeBits = int(d.br.readBits(3)) + 2
			cols, rows := blockGrid(width, d.height, t.sizeBits)
			data, err := d.decodeEntropyCodedImage(cols, rows)
			if err != nil {
				return nil, err
			}
			if t.kind == predictorTransform {
				// Section 3.5.1 defines modes 0 to 13 only, and says
				// nothing of a green of 14 or more. Such a stream is
				// decoded, as dwebp decodes it, rather than rejected:
				// the mode is the low four bits of the green, and modes
				// 14 and 15 predict as mode 0 does.
				for i := 1; i < len(data); i += 4 {
					if data[i] &= 0xf; data[i] >= numPredictors {
						data[i] = 0
					}
				}
			}
			t.data = data
		case subtractGreenTransform:
			// Section 3.5.3: no data.
		case colorIndexingTransform:
			// Section 3.5.4.
			size := int(d.br.readBits(8)) + 1
			data, err := d.decodeEntropyCodedImage(size, 1)
			if err != nil {
				return nil, err
			}
			// The table is subtraction-coded; entries past its size
			// stay transparent black.
			t.colorTable = new([maxPaletteSize]uint32)
			prev := uint32(0)
			for i := range size {
				prev = addPixels(prev, loadPixel(data, i))
				t.colorTable[i] = prev
			}
			t.widthBits = bundleBits(size)
			t.packedWidth = (width + 1<<t.widthBits - 1) >> t.widthBits
			width = t.packedWidth
		}
		transforms = append(transforms, t)
	}

	// The image buffer is as large as the final image, which no
	// transform makes narrower than the coded one.
	pix, err := d.decodeImageData(width, d.height, true, d.width*d.height)
	if err != nil {
		return nil, err
	}
	// Section 3.5: the inverse transforms are applied last one first.
	for i := len(transforms) - 1; i >= 0; i-- {
		t := &transforms[i]
		switch t.kind {
		case predictorTransform:
			inversePredictor(pix, t.width, d.height, t.sizeBits, t.data)
		case colorTransform:
			inverseColorTransform(pix, t.width, d.height, t.sizeBits, t.data)
		case subtractGreenTransform:
			addGreen(pix[:4*t.width*d.height])
		case colorIndexingTransform:
			inverseColorIndexing(pix, t.width, d.height, t.packedWidth, t.widthBits, t.colorTable)
		}
	}
	return pix, nil
}

// decodeEntropyCodedImage decodes a subresolution image, an
// entropy-coded-image of RFC 9649, Section 3.8.3.
func (d *decoder) decodeEntropyCodedImage(width, height int) ([]byte, error) {
	return d.decodeImageData(width, height, false, width*height)
}

// prefixGroup is a prefix code group, RFC 9649, Section 3.7.2, indexed by
// codeGreen to codeDistance.
type prefixGroup [numCodes]prefixDecoder

// decodeImageData decodes a width × height image, RFC 9649, Section 3.8.3:
// a spatially coded image, which may have an entropy image, if isARGB is
// set, and an entropy-coded image otherwise. It returns the pixels in a
// buffer of size pixels, at least width × height.
func (d *decoder) decodeImageData(width, height int, isARGB bool, size int) ([]byte, error) {
	br := &d.br
	// Section 3.6.2.3: color-cache-info.
	cacheBits := 0
	if br.readBits(1) == 1 {
		cacheBits = int(br.readBits(4))
		if cacheBits < 1 || cacheBits > maxCacheBits {
			return nil, FormatError("color cache size outside 1 to 11 bits")
		}
	}

	// Section 3.7.2.2: meta prefix codes. Without an entropy image, a
	// single group covers the image, as if the image were one block.
	prefixBits := 14
	entropyWidth := 1
	var entropy []uint16
	numGroups := 1
	if isARGB && br.readBits(1) == 1 {
		prefixBits = int(br.readBits(3)) + 2
		var rows int
		entropyWidth, rows = blockGrid(width, height, prefixBits)
		img, err := d.decodeEntropyCodedImage(entropyWidth, rows)
		if err != nil {
			return nil, err
		}
		// Section 3.7.2.2.2: the meta prefix code is the red and green
		// of each pixel, and there are as many groups as the largest
		// code plus one.
		entropy = make([]uint16, entropyWidth*rows)
		maxCode := 0
		for i := range entropy {
			m := uint16(img[4*i])<<8 | uint16(img[4*i+1])
			entropy[i] = m
			maxCode = max(maxCode, int(m))
		}
		numGroups = maxCode + 1
	}
	// Every group is in the stream, so the stream bounds their number.
	if int64(numGroups)*minGroupBits > br.remaining() {
		return nil, errUnexpectedEOF
	}

	// Section 3.7.2.2.2: read the groups. Only those that the entropy
	// image refers to are built, numbered in order of first use; the
	// others are checked and dropped.
	var index []int32
	numUsed := 1
	if entropy != nil {
		index = make([]int32, numGroups)
		for i := range index {
			index[i] = -1
		}
		numUsed = 0
		for i, m := range entropy {
			if index[m] < 0 {
				index[m] = int32(numUsed)
				numUsed++
			}
			entropy[i] = uint16(index[m])
		}
	}
	// The groups are charged to the table budget too.
	cost := numUsed * groupEntries
	if cost > d.codes.budget {
		return nil, UnsupportedError("prefix codes exceed the decoder's memory limit")
	}
	d.codes.budget -= cost
	groups := make([]prefixGroup, numUsed)
	alphabet := [numCodes]int{256 + numLengthCodes, 256, 256, 256, numDistanceCodes}
	if cacheBits > 0 {
		alphabet[codeGreen] += 1 << cacheBits
	}
	for i := range numGroups {
		var g *prefixGroup
		if index == nil {
			g = &groups[0]
		} else if k := index[i]; k >= 0 {
			g = &groups[k]
		}
		for c := range numCodes {
			var code *prefixDecoder
			if g != nil {
				code = &g[c]
			}
			if err := d.codes.readPrefixCode(br, alphabet[c], code); err != nil {
				return nil, err
			}
		}
		if br.overrun() {
			return nil, errUnexpectedEOF
		}
	}

	pix := make([]byte, 4*size)
	if err := d.decodePixels(pix[:4*width*height], width, groups, entropy, entropyWidth, prefixBits, cacheBits); err != nil {
		return nil, err
	}
	return pix, nil
}

// decodePixels decodes the LZ77-coded pixels of an image width pixels
// wide into pix, RFC 9649, Section 3.7.2.3, with the prefix code group
// that entropy, an image entropyWidth wide of group indices for blocks of
// 1 << prefixBits pixels, gives each pixel, and a color cache of 1 <<
// cacheBits entries if cacheBits is not 0.
func (d *decoder) decodePixels(pix []byte, width int, groups []prefixGroup, entropy []uint16, entropyWidth, prefixBits, cacheBits int) error {
	br := &d.br
	n := len(pix) / 4
	var cache []uint32
	cacheShift := uint(32 - cacheBits)
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
	// cached is the number of pixels inserted into the cache so far;
	// pixels are inserted only when the cache is next read, which keeps
	// it as Section 3.6.2.3 does.
	cached := 0
	blockMask := 1<<prefixBits - 1
	g := &groups[0]
	pos, x, y := 0, 0, 0
	for pos < n {
		if entropy != nil && x&blockMask == 0 {
			g = &groups[entropy[(y>>prefixBits)*entropyWidth+x>>prefixBits]]
		}
		s := br.readSymbol(&g[codeGreen])
		switch {
		case s < 256:
			// Section 3.6.2.1: a literal, green first.
			r := br.readSymbol(&g[codeRed])
			b := br.readSymbol(&g[codeBlue])
			a := br.readSymbol(&g[codeAlpha])
			storePixel(pix, pos, r|s<<8|b<<16|a<<24)
		case s < 256+numLengthCodes:
			// Section 3.6.2.2: a backward reference.
			length := d.prefixValue(s - 256)
			distCode := d.prefixValue(br.readSymbol(&g[codeDistance]))
			var dist int
			if distCode > numNeighbourCodes {
				dist = distCode - numNeighbourCodes
			} else {
				// Section 3.6.2.2.1: distance mapping.
				o := neighbourOffsets[distCode-1]
				dist = max(int(o[0])+int(o[1])*width, 1)
			}
			if dist > pos {
				return FormatError("backward reference before the start of the image")
			}
			if length > n-pos {
				return FormatError("backward reference past the end of the image")
			}
			copyPixels(pix, pos, dist, length)
			pos += length
			x += length
			if x >= width {
				y += x / width
				x %= width
				if br.overrun() {
					return errUnexpectedEOF
				}
			}
			// The copy may end inside a block, whose group the next
			// pixel uses.
			if entropy != nil && pos < n {
				g = &groups[entropy[(y>>prefixBits)*entropyWidth+x>>prefixBits]]
			}
			continue
		default:
			// Section 3.6.2.3: a color cache index. The cache is
			// brought up to date first.
			k := int(s) - 256 - numLengthCodes
			if cache == nil || k >= len(cache) {
				// The alphabet holds no such symbol without a cache,
				// so this is unreachable; it guards the index.
				return FormatError("color cache index without a color cache")
			}
			for ; cached < pos; cached++ {
				p := loadPixel(pix, cached)
				cache[colorCacheMultiplier*swapRB(p)>>cacheShift] = p
			}
			storePixel(pix, pos, cache[k])
		}
		pos++
		x++
		if x == width {
			x = 0
			y++
			if br.overrun() {
				return errUnexpectedEOF
			}
		}
	}
	if br.overrun() {
		return errUnexpectedEOF
	}
	return nil
}

// prefixValue reads the extra bits of LZ77 prefix code code and returns
// the length or distance value, RFC 9649, Section 3.6.2.2.
func (d *decoder) prefixValue(code uint32) int {
	if code < 4 {
		return int(code) + 1
	}
	extraBits := (code - 2) >> 1
	offset := (2 + code&1) << extraBits
	return int(offset+d.br.readBits(uint(extraBits))) + 1
}

// copyPixels copies length pixels starting dist pixels before pos to pos,
// in scan order, so that a copy that overlaps itself repeats the pixels
// it has copied.
func copyPixels(pix []byte, pos, dist, length int) {
	dst := pix[4*pos : 4*(pos+length)]
	src := 4 * (pos - dist)
	if dist >= length {
		copy(dst, pix[src:])
		return
	}
	// Copy dist pixels at a time, each chunk from pixels already in
	// place.
	for len(dst) > 0 {
		k := copy(dst[:min(len(dst), 4*dist)], pix[src:])
		dst = dst[k:]
		src += k
	}
}
