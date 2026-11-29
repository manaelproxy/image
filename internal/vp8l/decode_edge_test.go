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
	"bytes"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strings"
	"testing"

	xvp8l "golang.org/x/image/vp8l"

	"manael.org/x/image/internal/imagetest"
)

// The tests below build bitstreams by hand with the encoder's bit writer
// and prefix codes, and compute the expected pixels with reference models
// written directly from RFC 9649 rather than with the decoder's own code.
// Where golang.org/x/image/vp8l accepts a stream it is used as a control.

// argbImage returns the width × height ARGB pixels argb as an
// *image.NRGBA.
func argbImage(argb []uint32, width, height int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, p := range argb {
		copy(m.Pix[4*i:], []byte{red(p), green(p), blue(p), alpha(p)})
	}
	return m
}

// checkDecode decodes data and requires the pixels of want; with control
// set, golang.org/x/image/vp8l must decode the same pixels.
func checkDecode(t *testing.T, data []byte, want image.Image, control bool) {
	t.Helper()
	got, err := Decode(data)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Fatalf("Decode: %v %v", d, err)
	}
	if !control {
		return
	}
	// golang.org/x/image/vp8l reads ahead, and may fail on a stream that
	// ends with the image.
	ctl, err := xvp8l.Decode(bytes.NewReader(append(bytes.Clone(data), make([]byte, 8)...)))
	if err != nil {
		t.Fatalf("golang.org/x/image/vp8l: %v", err)
	}
	if d, err := imagetest.Compare(ctl, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Fatalf("golang.org/x/image/vp8l: %v %v", d, err)
	}
}

// writeTestHeader writes the header of RFC 9649, Section 3.4.
func writeTestHeader(w *bitWriter, width, height int) {
	w.writeBits(signature, 8)
	w.writeBits(uint32(width-1), 14)
	w.writeBits(uint32(height-1), 14)
	w.writeBits(1, 1) // alpha_is_used
	w.writeBits(0, 3)
}

// flatCode returns a prefix code that can write every symbol of an
// alphabet of n symbols.
func flatCode(n int) *prefixCode {
	counts := make([]uint32, n)
	for i := range counts {
		counts[i] = 1
	}
	return newPrefixCode(counts)
}

// symbolCode returns a prefix code over an alphabet of n symbols that can
// write only the symbols syms.
func symbolCode(n int, syms ...int) *prefixCode {
	counts := make([]uint32, n)
	for _, s := range syms {
		counts[s]++
	}
	return newPrefixCode(counts)
}

// flatGroup returns a prefix code group that can write every symbol, for
// a color cache of cacheBits bits.
func flatGroup(cacheBits int) [numCodes]*prefixCode {
	green := 256 + numLengthCodes
	if cacheBits > 0 {
		green += 1 << cacheBits
	}
	return [numCodes]*prefixCode{flatCode(green), flatCode(256), flatCode(256), flatCode(256), flatCode(numDistanceCodes)}
}

// tokenStream returns a VP8L bitstream of a width × height image without
// transforms, coded as tokens with one prefix code group.
func tokenStream(width, height, cacheBits int, codes [numCodes]*prefixCode, tokens []token) []byte {
	w := &bitWriter{}
	writeTestHeader(w, width, height)
	w.writeBits(0, 1) // No transform.
	if cacheBits > 0 {
		w.writeBits(1, 1)
		w.writeBits(uint32(cacheBits), 4)
	} else {
		w.writeBits(0, 1)
	}
	w.writeBits(0, 1) // No meta prefix codes.
	for _, c := range codes {
		c.writeHeader(w)
	}
	writeTokens(w, tokens, width, [][numCodes]*prefixCode{codes}, nil)
	return w.bytes()
}

// referencePixels decodes tokens as RFC 9649, Sections 3.6.2 and 3.7.2.3,
// describe, for an image width pixels wide with a color cache of cacheBits
// bits: every pixel, whatever its origin, goes into the cache.
func referencePixels(tokens []token, width, cacheBits int) []uint32 {
	var out []uint32
	var cache []uint32
	if cacheBits > 0 {
		cache = make([]uint32, 1<<cacheBits)
	}
	emit := func(p uint32) {
		out = append(out, p)
		if cache != nil {
			cache[cacheIndex(p, cacheBits)] = p
		}
	}
	for _, t := range tokens {
		switch t.kind {
		case tokenLiteral:
			emit(t.value)
		case tokenCacheIndex:
			emit(cache[t.value])
		case tokenCopy:
			d := decodeDistance(t.value, width)
			for range t.length {
				emit(out[len(out)-d])
			}
		}
	}
	return out
}

// testRNG is a small deterministic generator for test data.
type testRNG uint64

func (r *testRNG) intn(n int) int {
	*r = *r*6364136223846793005 + 1442695040888963407
	return int(uint64(*r>>33) % uint64(n))
}

// channel returns a channel value that is often at the extremes, where
// clamping and wrapping happen.
func (r *testRNG) channel() uint8 {
	switch r.intn(4) {
	case 0:
		return []uint8{0, 1, 127, 128, 254, 255}[r.intn(6)]
	default:
		return uint8(r.intn(256))
	}
}

func (r *testRNG) pixel() uint32 {
	return argbOf(r.channel(), r.channel(), r.channel(), r.channel())
}

func TestDecodeHeader(t *testing.T) {
	for _, tc := range []struct{ w, h int }{{1, 1}, {16384, 1}, {1, 16384}, {16384, 16384}, {300, 7}} {
		w := &bitWriter{}
		writeTestHeader(w, tc.w, tc.h)
		cfg, err := DecodeConfig(w.bytes())
		if err != nil {
			t.Fatalf("DecodeConfig %dx%d: %v", tc.w, tc.h, err)
		}
		if cfg.Width != tc.w || cfg.Height != tc.h {
			t.Errorf("DecodeConfig %dx%d = %dx%d", tc.w, tc.h, cfg.Width, cfg.Height)
		}
	}

	data, err := Encode(pattern(5, 3, 7, true))
	if err != nil {
		t.Fatal(err)
	}
	for n := range headerSize {
		if _, err := DecodeConfig(data[:n]); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeConfig of %d bytes: %v, want io.ErrUnexpectedEOF", n, err)
		}
	}
	bad := bytes.Clone(data)
	bad[0] = 0x2e
	if _, err := Decode(bad); !isFormatError(err) {
		t.Errorf("Decode with signature %#x: %v, want a FormatError", bad[0], err)
	}
	for v := 1; v < 8; v++ {
		bad := bytes.Clone(data)
		bad[4] |= byte(v) << 5
		if _, err := Decode(bad); !isFormatError(err) {
			t.Errorf("Decode with version_number %d: %v, want a FormatError", v, err)
		}
		if _, err := DecodeConfig(bad); !isFormatError(err) {
			t.Errorf("DecodeConfig with version_number %d: %v, want a FormatError", v, err)
		}
	}
}

func isFormatError(err error) bool {
	var fe FormatError
	return errors.As(err, &fe)
}

// TestDecodeSizes round-trips the smallest images, single rows and
// columns, and the largest width and height.
func TestDecodeSizes(t *testing.T) {
	for _, tc := range []struct{ w, h int }{{1, 1}, {1, 2}, {2, 1}, {1, 37}, {37, 1}, {MaxDimension, 1}, {1, MaxDimension}} {
		t.Run(fmt.Sprintf("%dx%d", tc.w, tc.h), func(t *testing.T) {
			m := pattern(tc.w, tc.h, 300, true)
			data, err := Encode(m)
			if err != nil {
				t.Fatal(err)
			}
			checkDecode(t, data, m, true)
		})
	}
}

// TestDecodeSimpleCodes covers the simple code length code, RFC 9649,
// Section 3.7.2.1.1: two symbols, one symbol in 1 and in 8 bits, and a
// duplicated symbol, which makes a single leaf.
func TestDecodeSimpleCodes(t *testing.T) {
	w := &bitWriter{}
	writeTestHeader(w, 4, 1)
	w.writeBits(0, 1) // No transform.
	w.writeBits(0, 1) // No color cache.
	w.writeBits(0, 1) // No meta prefix codes.
	// Green: symbols 0x80 and 0x40, the larger first; canonical order
	// gives 0x40 the code 0.
	w.writeBits(1, 1)
	w.writeBits(1, 1)
	w.writeBits(1, 1)
	w.writeBits(0x80, 8)
	w.writeBits(0x40, 8)
	// Red: the single symbol 1, in 1 bit.
	w.writeBits(1, 1)
	w.writeBits(0, 1)
	w.writeBits(0, 1)
	w.writeBits(1, 1)
	// Blue: the single symbol 0x33, in 8 bits.
	w.writeBits(1, 1)
	w.writeBits(0, 1)
	w.writeBits(1, 1)
	w.writeBits(0x33, 8)
	// Alpha: 0xff twice.
	w.writeBits(1, 1)
	w.writeBits(1, 1)
	w.writeBits(1, 1)
	w.writeBits(0xff, 8)
	w.writeBits(0xff, 8)
	// Distance: the single symbol 0, in 1 bit.
	w.writeBits(1, 1)
	w.writeBits(0, 1)
	w.writeBits(0, 1)
	w.writeBits(0, 1)
	// Four literals: only the green code takes a bit.
	for _, b := range []uint32{1, 0, 0, 1} {
		w.writeBits(b, 1)
	}
	want := []uint32{0xff018033, 0xff014033, 0xff014033, 0xff018033}
	// golang.org/x/image/vp8l gives the code 0 to the symbol sent first,
	// so it is no control here; dwebp agrees with the canonical order, as
	// TestVP8LSimpleCodeOrder in internal/interop checks.
	checkDecode(t, w.bytes(), argbImage(want, 4, 1), false)
}

// TestDecodeSingleLeaf covers normal code length codes with a single
// nonzero length, which code a symbol in no bits, RFC 9649, Section
// 3.7.2.1, and the empty prefix code, which is invalid.
func TestDecodeSingleLeaf(t *testing.T) {
	for _, length := range []uint8{1, 2, 15} {
		t.Run(fmt.Sprintf("length%d", length), func(t *testing.T) {
			codes := flatGroup(0)
			lengths := make([]uint8, 256+numLengthCodes)
			lengths[0x7f] = length
			codes[codeGreen] = &prefixCode{lengths: lengths, codes: make([]uint16, len(lengths)), nbits: make([]uint8, len(lengths))}
			for k := 1; k < numCodes; k++ {
				n := 256
				if k == codeDistance {
					n = numDistanceCodes
				}
				lengths := make([]uint8, n)
				lengths[k] = length
				codes[k] = &prefixCode{lengths: lengths, codes: make([]uint16, n), nbits: make([]uint8, n)}
			}
			tokens := make([]token, 6)
			want := make([]uint32, 6)
			for i := range tokens {
				tokens[i] = token{kind: tokenLiteral, value: argbOf(3, 1, 0x7f, 2)}
				want[i] = tokens[i].value
			}
			checkDecode(t, tokenStream(3, 2, 0, codes, tokens), argbImage(want, 3, 2), length == 1)
		})
	}
}

// TestDecodeTokens decodes pseudo-random sequences of literals, color
// cache codes and backward references, with each color cache size and
// both kinds of distance code, RFC 9649, Sections 3.6.2.2 and 3.6.2.3.
func TestDecodeTokens(t *testing.T) {
	for _, cacheBits := range []int{0, 1, 4, 11} {
		for _, width := range []int{1, 7, 64} {
			t.Run(fmt.Sprintf("cache%d-width%d", cacheBits, width), func(t *testing.T) {
				rng := testRNG(cacheBits*100 + width)
				palette := []uint32{0xff000000, 0, 0x80ff8000, 0xffffffff, 0x12345678, 0xff102030}
				height := 40
				n := width * height
				var tokens []token
				for pos := 0; pos < n; {
					switch k := rng.intn(10); {
					case k < 4 || pos == 0:
						tokens = append(tokens, token{kind: tokenLiteral, value: palette[rng.intn(len(palette))]})
						pos++
					case k < 6 && cacheBits > 0:
						tokens = append(tokens, token{kind: tokenCacheIndex, value: uint32(rng.intn(1 << cacheBits))})
						pos++
					default:
						length := 1 + rng.intn(min(n-pos, 30))
						var code uint32
						if k < 8 {
							code = uint32(1 + rng.intn(numNeighbourCodes))
						} else {
							code = uint32(numNeighbourCodes + 1 + rng.intn(pos))
						}
						if decodeDistance(code, width) > pos {
							continue
						}
						tokens = append(tokens, token{kind: tokenCopy, length: uint16(length), value: code})
						pos += length
					}
				}
				want := referencePixels(tokens, width, cacheBits)
				checkDecode(t, tokenStream(width, height, cacheBits, flatGroup(cacheBits), tokens), argbImage(want, width, height), true)
			})
		}
	}
}

// TestDecodeLongCopies covers backward references of the maximum length,
// 4096, and the largest distances.
func TestDecodeLongCopies(t *testing.T) {
	const width, height = 1500, 800
	n := width * height
	tokens := []token{{kind: tokenLiteral, value: 0xff00ff00}, {kind: tokenLiteral, value: 0x80123456}}
	pos := 2
	for pos < maxDistance {
		l := min(maxCopyLength, n-pos)
		tokens = append(tokens, token{kind: tokenCopy, length: uint16(l), value: 2 + numNeighbourCodes})
		pos += l
	}
	tokens = append(tokens, token{kind: tokenLiteral, value: 0xffabcdef})
	pos++
	for pos < n {
		l := min(maxCopyLength, n-pos)
		tokens = append(tokens, token{kind: tokenCopy, length: uint16(l), value: maxDistance + numNeighbourCodes})
		pos += l
	}
	want := referencePixels(tokens, width, 0)
	checkDecode(t, tokenStream(width, height, 0, flatGroup(0), tokens), argbImage(want, width, height), true)
}

// forwardPredict applies the predictor transform to argb, a width ×
// height image, as RFC 9649, Section 3.5.1, defines it, with the mode
// that modes gives each block of 1 << sizeBits pixels, and returns the
// residuals.
func forwardPredict(argb []uint32, width, height, sizeBits int, modes []int) []uint32 {
	cols, _ := blockGrid(width, height, sizeBits)
	res := make([]uint32, len(argb))
	for i, p := range argb {
		x, y := i%width, i/width
		var pred uint32
		switch {
		case i == 0:
			pred = 0xff000000
		case y == 0:
			pred = argb[i-1]
		case x == 0:
			pred = argb[i-width]
		default:
			pred = predict(modes[(y>>sizeBits)*cols+x>>sizeBits], argb, width, i)
		}
		res[i] = subPixels(p, pred)
	}
	return res
}

// predictorStream returns a VP8L bitstream of argb with the predictor
// transform and the given block modes.
func predictorStream(argb []uint32, width, height, sizeBits int, modes []int) []byte {
	return predictorStreamAs(argb, width, height, sizeBits, modes, modes)
}

// predictorStreamAs is predictorStream with the green of each block given
// separately from the mode that its residuals are computed with.
func predictorStreamAs(argb []uint32, width, height, sizeBits int, modes, greens []int) []byte {
	w := &bitWriter{}
	writeTestHeader(w, width, height)
	w.writeBits(1, 1)
	w.writeBits(predictorTransform, 2)
	w.writeBits(uint32(sizeBits-2), 3)
	cols, _ := blockGrid(width, height, sizeBits)
	img := make([]uint32, len(greens))
	for i, g := range greens {
		img[i] = argbOf(0xff, 0, uint8(g), 0)
	}
	writeImageData(w, img, cols, false)
	w.writeBits(0, 1)
	writeImageData(w, forwardPredict(argb, width, height, sizeBits, modes), width, true)
	return w.bytes()
}

// TestDecodePredictorModes covers every prediction mode of RFC 9649,
// Section 3.5.1, Table 2, alone and mixed, on images with the border
// cases: one row, one column, and widths and heights that leave partial
// blocks.
func TestDecodePredictorModes(t *testing.T) {
	sizes := []struct{ w, h int }{{1, 1}, {1, 9}, {9, 1}, {2, 2}, {13, 9}, {33, 17}}
	for _, size := range sizes {
		for _, sizeBits := range []int{2, 3} {
			for mode := -1; mode < numPredictors; mode++ {
				name := fmt.Sprintf("%dx%d-bits%d-mode%d", size.w, size.h, sizeBits, mode)
				if mode < 0 {
					name = fmt.Sprintf("%dx%d-bits%d-mixed", size.w, size.h, sizeBits)
				}
				t.Run(name, func(t *testing.T) {
					rng := testRNG(size.w*1000 + size.h*10 + sizeBits + mode)
					argb := make([]uint32, size.w*size.h)
					for i := range argb {
						argb[i] = rng.pixel()
					}
					cols, rows := blockGrid(size.w, size.h, sizeBits)
					modes := make([]int, cols*rows)
					for i := range modes {
						if mode < 0 {
							modes[i] = (i*5 + 3) % numPredictors
						} else {
							modes[i] = mode
						}
					}
					checkDecode(t, predictorStream(argb, size.w, size.h, sizeBits, modes), argbImage(argb, size.w, size.h), true)
				})
			}
		}
	}
}

// TestDecodePredictorModesPastTable covers a predictor image whose green
// is 14 or more, which RFC 9649, Section 3.5.1, leaves undefined: as dwebp
// does, the low four bits select the mode and modes 14 and 15 predict as
// mode 0 does. TestVP8LPredictorModesPastTable in internal/interop checks
// the same against dwebp.
func TestDecodePredictorModesPastTable(t *testing.T) {
	const width, height, sizeBits = 9, 6, 2
	for _, g := range []int{14, 15, 16, 17, 29, 30, 31, 0x80, 0xfd, 0xff} {
		t.Run(fmt.Sprintf("green%d", g), func(t *testing.T) {
			mode := g & 0xf
			if mode >= numPredictors {
				mode = 0
			}
			rng := testRNG(g)
			argb := make([]uint32, width*height)
			for i := range argb {
				argb[i] = rng.pixel()
			}
			cols, rows := blockGrid(width, height, sizeBits)
			modes, greens := make([]int, cols*rows), make([]int, cols*rows)
			for i := range modes {
				modes[i], greens[i] = mode, g
			}
			// golang.org/x/image/vp8l also takes the low four bits, but
			// decodes modes 14 and 15 differently.
			data := predictorStreamAs(argb, width, height, sizeBits, modes, greens)
			checkDecode(t, data, argbImage(argb, width, height), g&0xf < numPredictors)
		})
	}
}

// TestDecodeColorTransform covers the color transform of RFC 9649, Section
// 3.5.2, with random elements, including the extreme multipliers, so that
// the products wrap.
func TestDecodeColorTransform(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1, 1}, {7, 5}, {40, 19}} {
		for _, sizeBits := range []int{2, 4} {
			t.Run(fmt.Sprintf("%dx%d-bits%d", size.w, size.h, sizeBits), func(t *testing.T) {
				rng := testRNG(size.w + size.h + sizeBits)
				argb := make([]uint32, size.w*size.h)
				for i := range argb {
					argb[i] = rng.pixel()
				}
				cols, rows := blockGrid(size.w, size.h, sizeBits)
				elements := make([]colorTransformElement, cols*rows)
				img := make([]uint32, len(elements))
				for i := range elements {
					e := colorTransformElement{int8(rng.channel()), int8(rng.channel()), int8(rng.channel())}
					elements[i] = e
					img[i] = argbOf(0xff, uint8(e.redToBlue), uint8(e.greenToBlue), uint8(e.greenToRed))
				}
				res := make([]uint32, len(argb))
				for i, p := range argb {
					x, y := i%size.w, i/size.w
					res[i] = elements[(y>>sizeBits)*cols+x>>sizeBits].forward(p)
				}
				w := &bitWriter{}
				writeTestHeader(w, size.w, size.h)
				w.writeBits(1, 1)
				w.writeBits(colorTransform, 2)
				w.writeBits(uint32(sizeBits-2), 3)
				writeImageData(w, img, cols, false)
				w.writeBits(0, 1)
				writeImageData(w, res, size.w, true)
				checkDecode(t, w.bytes(), argbImage(argb, size.w, size.h), true)
			})
		}
	}
}

// TestDecodeColorIndexing covers the color indexing transform, RFC 9649,
// Section 3.5.4, at each pixel bundling width, with color tables of the
// sizes at the edges of Table 3 and widths that leave the last bundle
// partly filled.
func TestDecodeColorIndexing(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 16, 17, 256} {
		for _, width := range []int{1, 7, 8, 9, 33} {
			t.Run(fmt.Sprintf("colors%d-width%d", n, width), func(t *testing.T) {
				m := pattern(width, 11, n, n%2 == 1)
				argb := toARGB(m)
				w := &bitWriter{}
				writeTestHeader(w, width, 11)
				writeIndexedStream(w, argb, width, 11, palette(argb))
				checkDecode(t, w.bytes(), m, true)
			})
		}
	}
}

// TestDecodeColorIndexOutOfRange checks that an index past the color
// table decodes as transparent black, RFC 9649, Section 3.5.4.
func TestDecodeColorIndexOutOfRange(t *testing.T) {
	for _, tc := range []struct {
		size, widthBits int
		indices         []uint8
	}{
		{3, 2, []uint8{0, 1, 2, 3, 3, 2, 1}},
		{20, 0, []uint8{0, 19, 20, 200, 255, 5, 1}},
	} {
		t.Run(fmt.Sprintf("size%d", tc.size), func(t *testing.T) {
			colors := make([]uint32, tc.size)
			for i := range colors {
				colors[i] = argbOf(0xff, uint8(10*i+1), uint8(i), 0x80)
			}
			width := len(tc.indices)
			packedWidth := (width + 1<<tc.widthBits - 1) >> tc.widthBits
			packed := make([]uint32, packedWidth)
			want := make([]uint32, width)
			for x, k := range tc.indices {
				packed[x>>tc.widthBits] |= 0xff000000 | uint32(k)<<(8+(x&(1<<tc.widthBits-1))*(8>>tc.widthBits))
				if int(k) < tc.size {
					want[x] = colors[k]
				}
			}
			w := &bitWriter{}
			writeTestHeader(w, width, 1)
			w.writeBits(1, 1)
			w.writeBits(colorIndexingTransform, 2)
			w.writeBits(uint32(tc.size-1), 8)
			writeImageData(w, colorTable(colors), tc.size, false)
			w.writeBits(0, 1)
			writeImageData(w, packed, packedWidth, true)
			checkDecode(t, w.bytes(), argbImage(want, width, 1), false)
		})
	}
}

// TestDecodeTransformOrder covers transforms in orders other than the
// encoder's: transforms after color indexing apply to the bundled image,
// whose width is reduced, and color indexing after subtract green indexes
// the transformed colours, RFC 9649, Section 3.5.
func TestDecodeTransformOrder(t *testing.T) {
	const width, height = 13, 6
	m := pattern(width, height, 3, true)
	argb := toARGB(m)

	t.Run("color-indexing-then-predictor", func(t *testing.T) {
		colors := palette(argb)
		packed, packedWidth := applyColorIndexing(argb, width, height, colors)
		modes := []int{11, 13}
		w := &bitWriter{}
		writeTestHeader(w, width, height)
		w.writeBits(1, 1)
		w.writeBits(colorIndexingTransform, 2)
		w.writeBits(uint32(len(colors)-1), 8)
		writeImageData(w, colorTable(colors), len(colors), false)
		w.writeBits(1, 1)
		w.writeBits(predictorTransform, 2)
		w.writeBits(0, 3)
		cols, _ := blockGrid(packedWidth, height, 2)
		if cols*2 != len(modes) {
			t.Fatalf("%d predictor blocks, want %d", cols*2, len(modes))
		}
		img := make([]uint32, len(modes))
		for i, mode := range modes {
			img[i] = argbOf(0xff, 0, uint8(mode), 0)
		}
		writeImageData(w, img, cols, false)
		w.writeBits(0, 1)
		writeImageData(w, forwardPredict(packed, packedWidth, height, 2, modes), packedWidth, true)
		checkDecode(t, w.bytes(), m, true)
	})

	t.Run("subtract-green-then-color-indexing", func(t *testing.T) {
		sg := bytes.Clone(argbBytes(argb))
		green := bytesARGB(sg)
		subtractGreen(green)
		colors := palette(green)
		packed, packedWidth := applyColorIndexing(green, width, height, colors)
		w := &bitWriter{}
		writeTestHeader(w, width, height)
		w.writeBits(1, 1)
		w.writeBits(subtractGreenTransform, 2)
		w.writeBits(1, 1)
		w.writeBits(colorIndexingTransform, 2)
		w.writeBits(uint32(len(colors)-1), 8)
		writeImageData(w, colorTable(colors), len(colors), false)
		w.writeBits(0, 1)
		writeImageData(w, packed, packedWidth, true)
		checkDecode(t, w.bytes(), m, true)
	})
}

// argbBytes and bytesARGB copy ARGB pixels to and from bytes, so that a
// test can clone them.
func argbBytes(argb []uint32) []byte {
	b := make([]byte, 4*len(argb))
	for i, p := range argb {
		b[4*i], b[4*i+1], b[4*i+2], b[4*i+3] = byte(p), byte(p>>8), byte(p>>16), byte(p>>24)
	}
	return b
}

func bytesARGB(b []byte) []uint32 {
	argb := make([]uint32, len(b)/4)
	for i := range argb {
		argb[i] = uint32(b[4*i]) | uint32(b[4*i+1])<<8 | uint32(b[4*i+2])<<16 | uint32(b[4*i+3])<<24
	}
	return argb
}

// metaStream returns a VP8L bitstream of a width × height image whose
// entropy image, for blocks of 1 << prefixBits pixels, holds metaCodes.
// Group k codes every pixel as the literal colors[k], and groups without
// a colour are written as single-symbol codes; badGroup, if not negative,
// is written with an incomplete code instead.
func metaStream(width, height, prefixBits int, metaCodes []int, colors map[int]uint32, badGroup int) []byte {
	w := &bitWriter{}
	writeTestHeader(w, width, height)
	w.writeBits(0, 1) // No transform.
	w.writeBits(0, 1) // No color cache.
	w.writeBits(1, 1) // Meta prefix codes.
	w.writeBits(uint32(prefixBits-2), 3)
	cols, _ := blockGrid(width, height, prefixBits)
	img := make([]uint32, len(metaCodes))
	numGroups := 0
	for i, m := range metaCodes {
		img[i] = argbOf(0xff, uint8(m>>8), uint8(m), 0)
		numGroups = max(numGroups, m+1)
	}
	writeImageData(w, img, cols, false)
	for k := range numGroups {
		c := colors[k]
		if k == badGroup {
			lengths := make([]uint8, 256+numLengthCodes)
			lengths[0], lengths[1] = 1, 2
			(&prefixCode{lengths: lengths}).writeHeader(w)
		} else {
			symbolCode(256+numLengthCodes, int(green(c))).writeHeader(w)
		}
		symbolCode(256, int(red(c))).writeHeader(w)
		symbolCode(256, int(blue(c))).writeHeader(w)
		symbolCode(256, int(alpha(c))).writeHeader(w)
		symbolCode(numDistanceCodes).writeHeader(w)
	}
	// Every symbol takes no bits.
	return append(w.bytes(), make([]byte, 8)...)
}

// TestDecodeMetaPrefixCodes covers the entropy image, RFC 9649, Section
// 3.7.2.2: groups chosen block by block, meta prefix codes that use the
// red channel, and groups that no block uses, which must still be valid.
func TestDecodeMetaPrefixCodes(t *testing.T) {
	const width, height, prefixBits = 10, 7, 2
	cols, rows := blockGrid(width, height, prefixBits)
	metaCodes := make([]int, cols*rows)
	for i := range metaCodes {
		metaCodes[i] = []int{0, 2, 0x103, 2, 0}[i%5]
	}
	colors := map[int]uint32{0: 0xff102030, 2: 0x80405060, 0x103: 0x00a0b0c0}
	want := make([]uint32, width*height)
	for i := range want {
		x, y := i%width, i/width
		want[i] = colors[metaCodes[(y>>prefixBits)*cols+x>>prefixBits]]
	}
	checkDecode(t, metaStream(width, height, prefixBits, metaCodes, colors, -1), argbImage(want, width, height), true)

	if _, err := Decode(metaStream(width, height, prefixBits, metaCodes, colors, 1)); !isFormatError(err) {
		t.Errorf("Decode with an incomplete code in an unused group: %v, want a FormatError", err)
	}

	t.Run("many-groups", func(t *testing.T) {
		const width, height, prefixBits = 128, 125, 2
		cols, rows := blockGrid(width, height, prefixBits)
		metaCodes := make([]int, cols*rows)
		colors := map[int]uint32{}
		for i := range metaCodes {
			k := i * 7 % 1000
			metaCodes[i] = k
			colors[k] = argbOf(uint8(k), uint8(k>>8), uint8(k*3), uint8(k*5))
		}
		want := make([]uint32, width*height)
		for i := range want {
			x, y := i%width, i/width
			want[i] = colors[metaCodes[(y>>prefixBits)*cols+x>>prefixBits]]
		}
		checkDecode(t, metaStream(width, height, prefixBits, metaCodes, colors, -1), argbImage(want, width, height), true)
	})
}

// TestDecodeAlpha round-trips alpha planes through EncodeAlpha and
// DecodeAlpha, RFC 9649, Section 2.7.1.2.
func TestDecodeAlpha(t *testing.T) {
	for _, n := range []int{1, 2, 3, 5, 16, 17, 256} {
		for _, w := range []int{1, 7, 64} {
			t.Run(fmt.Sprintf("values%d-width%d", n, w), func(t *testing.T) {
				h := 13
				alpha := make([]uint8, w*h)
				for i := range alpha {
					x, y := i%w, i/w
					alpha[i] = uint8((x*7 + y*13 + x*y) % n * 255 / max(n-1, 1))
				}
				stream, err := EncodeAlpha(alpha, w, h)
				if err != nil {
					t.Fatal(err)
				}
				got, err := DecodeAlpha(stream, w, h)
				if err != nil {
					t.Fatalf("DecodeAlpha: %v", err)
				}
				if !bytes.Equal(got, alpha) {
					t.Fatal("decoded alpha differs")
				}
			})
		}
	}
	for _, size := range []struct{ w, h int }{{0, 1}, {1, 0}, {MaxDimension + 1, 1}, {1, MaxDimension + 1}} {
		if _, err := DecodeAlpha([]byte{0}, size.w, size.h); !isFormatError(err) {
			t.Errorf("DecodeAlpha %dx%d: %v, want a FormatError", size.w, size.h, err)
		}
	}
}

// TestDecodeTruncated checks that every proper prefix of a bitstream is
// reported as io.ErrUnexpectedEOF: the last byte that an encoder writes
// holds at least one bit of the image.
func TestDecodeTruncated(t *testing.T) {
	images := map[string]image.Image{
		"pattern": pattern(23, 17, 1000, true),
		"indexed": pattern(9, 5, 3, false),
		"1x1":     pattern(1, 1, 1, true),
		"solid":   pattern(300, 20, 1, false),
	}
	for _, c := range imagetest.Corpus() {
		if c.Name == "photo-rgba" || c.Name == "alpha-ramp" {
			images[c.Name] = c.Image
		}
	}
	for name, m := range images {
		t.Run(name, func(t *testing.T) {
			data, err := Encode(m)
			if err != nil {
				t.Fatal(err)
			}
			prefixes := imagetest.Truncations(data)
			if len(data) <= 400 {
				prefixes = nil
				for n := range len(data) {
					prefixes = append(prefixes, data[:n:n])
				}
			}
			for _, p := range prefixes {
				if _, err := Decode(p); err != io.ErrUnexpectedEOF {
					t.Errorf("Decode of %d of %d bytes: %v, want io.ErrUnexpectedEOF", len(p), len(data), err)
				}
			}
		})
	}
	t.Run("alpha", func(t *testing.T) {
		alpha := make([]uint8, 300)
		for i := range alpha {
			alpha[i] = uint8(i * i)
		}
		stream, err := EncodeAlpha(alpha, 30, 10)
		if err != nil {
			t.Fatal(err)
		}
		for n := range len(stream) {
			if _, err := DecodeAlpha(stream[:n], 30, 10); err != io.ErrUnexpectedEOF {
				t.Errorf("DecodeAlpha of %d of %d bytes: %v, want io.ErrUnexpectedEOF", n, len(stream), err)
			}
		}
	})
}

// normalCode writes a normal code length code by hand, RFC 9649, Section
// 3.7.2.1.2: the code-length code lengths cl in kCodeLengthCodeOrder, as
// many as needed, the max_symbol field if maxSymbol is not 0, and the
// code-length symbols with their extra bits.
func normalCode(w *bitWriter, cl [numCodeLengthCodes]uint8, maxSymbol int, tokens []codeLengthToken) {
	n := numCodeLengthCodes
	for n > 4 && cl[codeLengthCodeOrder[n-1]] == 0 {
		n--
	}
	w.writeBits(0, 1)
	w.writeBits(uint32(n-4), 4)
	for _, s := range codeLengthCodeOrder[:n] {
		w.writeBits(uint32(cl[s]), 3)
	}
	if maxSymbol == 0 {
		w.writeBits(0, 1)
	} else {
		w.writeBits(1, 1)
		w.writeBits(7, 3) // length_nbits = 16
		w.writeBits(uint32(maxSymbol-2), 16)
	}
	clc := &prefixCode{lengths: cl[:], codes: canonicalCodes(cl[:]), nbits: cl[:]}
	for _, t := range tokens {
		clc.writeSymbol(w, int(t.symbol))
		switch t.symbol {
		case repeatPrevious:
			w.writeBits(uint32(t.extra), 2)
		case repeatZero:
			w.writeBits(uint32(t.extra), 3)
		case repeatZeroLong:
			w.writeBits(uint32(t.extra), 7)
		}
	}
}

// greenStream returns a bitstream of len(greens) × 1 pixels whose green
// code is written by green, with single-symbol codes for the other
// channels, followed by the literals written by pixels.
func greenStream(width int, green, pixels func(w *bitWriter)) []byte {
	w := &bitWriter{}
	writeTestHeader(w, width, 1)
	w.writeBits(0, 1)
	w.writeBits(0, 1)
	w.writeBits(0, 1)
	green(w)
	for range numCodes - 1 {
		symbolCode(256).writeHeader(w)
	}
	if pixels != nil {
		pixels(w)
	}
	return append(w.bytes(), make([]byte, 16)...)
}

// writeEightBitSymbols writes greens with a code in which every literal has
// length 8, so that the code of a value is the value itself, first bit
// most significant.
func writeEightBitSymbols(greens []uint8) func(w *bitWriter) {
	return func(w *bitWriter) {
		for _, g := range greens {
			for i := 7; i >= 0; i-- {
				w.writeBits(uint32(g>>i&1), 1)
			}
		}
	}
}

// TestDecodeCodeLengths covers the reading of normal code length codes,
// RFC 9649, Section 3.7.2.1.2: the repeat codes, code 16 before any
// nonzero length, max_symbol, and invalid lengths.
func TestDecodeCodeLengths(t *testing.T) {
	// Code-length symbols 0, 1, 2, 16, 17 and 18 at lengths that make a
	// complete code.
	var cl [numCodeLengthCodes]uint8
	cl[0], cl[16], cl[1], cl[2], cl[17], cl[18] = 2, 2, 3, 3, 3, 3

	// Code 16 before any nonzero length repeats 8: 64 runs of 4 give
	// symbols 0 to 255 length 8.
	var eights []codeLengthToken
	for range 256 / 4 {
		eights = append(eights, codeLengthToken{repeatPrevious, 1})
	}
	tokens := func(ts ...codeLengthToken) []codeLengthToken {
		return append(append([]codeLengthToken(nil), eights...), ts...)
	}
	greens := []uint8{0x5a, 0xa5, 0x00, 0xff}
	want := make([]uint32, len(greens))
	for i, g := range greens {
		want[i] = argbOf(0, 0, g, 0)
	}

	t.Run("repeat-codes", func(t *testing.T) {
		data := greenStream(len(greens), func(w *bitWriter) {
			normalCode(w, cl, 0, tokens(codeLengthToken{repeatZeroLong, numLengthCodes - 11}))
		}, writeEightBitSymbols(greens))
		checkDecode(t, data, argbImage(want, len(greens), 1), true)
	})
	t.Run("repeat-codes-short", func(t *testing.T) {
		// The 24 zero lengths as runs of 17 and literal zeros.
		data := greenStream(len(greens), func(w *bitWriter) {
			normalCode(w, cl, 0, tokens(codeLengthToken{repeatZero, 7}, codeLengthToken{repeatZero, 7},
				codeLengthToken{repeatZero, 0}, codeLengthToken{0, 0}))
		}, writeEightBitSymbols(greens))
		checkDecode(t, data, argbImage(want, len(greens), 1), true)
	})
	t.Run("max-symbol", func(t *testing.T) {
		// max_symbol 65 stops after the 64 runs and one zero: the
		// lengths not reached are 0, and the bits after are pixels.
		data := greenStream(len(greens), func(w *bitWriter) {
			normalCode(w, cl, 65, tokens(codeLengthToken{0, 0}))
		}, writeEightBitSymbols(greens))
		checkDecode(t, data, argbImage(want, len(greens), 1), true)
	})

	var overCL [numCodeLengthCodes]uint8
	overCL[0], overCL[8], overCL[16] = 1, 1, 1
	var emptyCL [numCodeLengthCodes]uint8
	for name, tc := range map[string]struct {
		cl        [numCodeLengthCodes]uint8
		maxSymbol int
		tokens    []codeLengthToken
		want      string
	}{
		"max-symbol-past-alphabet":         {cl, 256 + numLengthCodes + 1, tokens(), "max_symbol"},
		"repeat-past-alphabet":             {cl, 0, tokens(codeLengthToken{repeatZeroLong, numLengthCodes - 10}), "past the end of the alphabet"},
		"incomplete":                       {cl, 0, append(eights[:63:63], codeLengthToken{repeatZeroLong, numLengthCodes + 4 - 11}), "incomplete"},
		"over-subscribed":                  {cl, 0, append(eights[:63:63], codeLengthToken{1, 0}, codeLengthToken{repeatZeroLong, numLengthCodes + 3 - 11}), "over-subscribed"},
		"empty":                            {cl, 0, []codeLengthToken{{repeatZeroLong, 127}, {repeatZeroLong, 127}, {repeatZero, 1}}, "empty"},
		"over-subscribed-code-length-code": {overCL, 0, nil, "over-subscribed"},
		"empty-code-length-code":           {emptyCL, 0, nil, "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			data := greenStream(1, func(w *bitWriter) { normalCode(w, tc.cl, tc.maxSymbol, tc.tokens) }, nil)
			if _, err := Decode(data); !isFormatError(err) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Decode: %v, want a FormatError about %q", err, tc.want)
			}
		})
	}
}

// TestDecodeInvalid checks that malformed bitstreams return a FormatError,
// or io.ErrUnexpectedEOF where the stream is too short for what it
// declares.
func TestDecodeInvalid(t *testing.T) {
	pad := func(b []byte) []byte { return append(b, make([]byte, 64)...) }
	single := func(w *bitWriter) {
		for range numCodes {
			symbolCode(256).writeHeader(w)
		}
	}
	start := func(width, height int) *bitWriter {
		w := &bitWriter{}
		writeTestHeader(w, width, height)
		return w
	}
	type invalid struct {
		data []byte
		want string
	}
	formatErrors := map[string]invalid{
		"copy-before-start": {pad(tokenStream(2, 2, 0, flatGroup(0), []token{{kind: tokenCopy, length: 1, value: 1}})), "before the start"},
		"copy-past-end": {pad(tokenStream(2, 2, 0, flatGroup(0), []token{
			{kind: tokenLiteral, value: 1}, {kind: tokenCopy, length: 4, value: 1 + numNeighbourCodes}})), "past the end"},
		"far-copy-before-start": {pad(tokenStream(2, 2, 0, flatGroup(0), []token{
			{kind: tokenLiteral, value: 1}, {kind: tokenCopy, length: 1, value: 2 + numNeighbourCodes}})), "before the start"},
	}
	for _, bits := range []uint32{0, 12, 15} {
		w := start(1, 1)
		w.writeBits(0, 1)
		w.writeBits(1, 1)
		w.writeBits(bits, 4)
		formatErrors[fmt.Sprintf("color-cache-bits-%d", bits)] = invalid{pad(w.bytes()), "color cache size"}
	}
	for _, kind := range []uint32{predictorTransform, colorTransform, subtractGreenTransform, colorIndexingTransform} {
		w := start(1, 1)
		for range 2 {
			w.writeBits(1, 1)
			w.writeBits(kind, 2)
			switch kind {
			case predictorTransform, colorTransform:
				w.writeBits(0, 3)
				w.writeBits(0, 1) // No color cache.
				single(w)
			case colorIndexingTransform:
				w.writeBits(0, 8)
				w.writeBits(0, 1)
				single(w)
			}
		}
		formatErrors[fmt.Sprintf("transform-%d-twice", kind)] = invalid{pad(w.bytes()), "more than once"}
	}
	for _, syms := range [][]int{{numDistanceCodes}, {numDistanceCodes, 0xff}, {0xc8, 0xc8}} {
		// A distance code given as a simple code whose every symbol is
		// past the 40 of its alphabet, which leaves it empty.
		formatErrors[fmt.Sprintf("simple-symbols-%v-past-alphabet", syms)] = invalid{pad(simpleDistanceStream(syms, false)), "empty prefix code"}
	}
	for name, tc := range formatErrors {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(tc.data); !isFormatError(err) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Decode: %v, want a FormatError about %q", err, tc.want)
			}
		})
	}

	t.Run("groups-past-end", func(t *testing.T) {
		// One entropy pixel declares 65536 prefix code groups, which
		// the stream is far too short to hold.
		data := metaStream(4, 4, 2, []int{0xffff}, nil, -1)
		if _, err := Decode(data[:200]); err != io.ErrUnexpectedEOF {
			t.Errorf("Decode: %v, want io.ErrUnexpectedEOF", err)
		}
	})
	t.Run("trailing-data", func(t *testing.T) {
		m := pattern(5, 4, 9, true)
		data, err := Encode(m)
		if err != nil {
			t.Fatal(err)
		}
		checkDecode(t, append(data, 0xde, 0xad, 0xbe, 0xef), m, true)
	})
}

// simpleDistanceStream returns a VP8L bitstream of a 3 × 1 image whose
// distance code is a simple code length code, RFC 9649, Section
// 3.7.2.1.1, of the symbols syms, which may lie outside its alphabet. The
// other codes give every pixel the green 0x10, red 0x20, blue 0x30 and
// alpha 0x40. With backRef set, the last two pixels are a backward reference
// with the distance symbol 1, the left neighbour; otherwise all three are
// literals and the distance code is not used.
func simpleDistanceStream(syms []int, backRef bool) []byte {
	w := &bitWriter{}
	writeTestHeader(w, 3, 1)
	w.writeBits(0, 1) // No transform.
	w.writeBits(0, 1) // No color cache.
	w.writeBits(0, 1) // No meta prefix codes.
	green := flatCode(256 + numLengthCodes)
	green.writeHeader(w)
	for _, s := range []uint32{0x20, 0x30, 0x40} {
		w.writeBits(1, 1)
		w.writeBits(0, 1)
		w.writeBits(1, 1)
		w.writeBits(s, 8)
	}
	w.writeBits(1, 1)
	w.writeBits(uint32(len(syms)-1), 1)
	w.writeBits(1, 1)
	for _, s := range syms {
		w.writeBits(uint32(s), 8)
	}
	green.writeSymbol(w, 0x10)
	if backRef {
		// Length prefix symbol 1, a length of 2 with no extra bits;
		// the distance code, a single leaf, takes no bits.
		green.writeSymbol(w, 256+1)
	} else {
		green.writeSymbol(w, 0x10)
		green.writeSymbol(w, 0x10)
	}
	return w.bytes()
}

// TestDecodeSimpleCodePastAlphabet covers a simple code length code with a
// symbol outside its alphabet, which only the distance alphabet allows and
// which RFC 9649, Section 3.7.2.1.1, leaves undefined: as dwebp does, the
// symbol is ignored, so that the code keeps its other symbol. A code with
// no symbol left is rejected, in TestDecodeInvalid.
// TestVP8LSimpleCodePastAlphabet in internal/interop checks both against
// dwebp; golang.org/x/image/vp8l rejects these streams, so it is no
// control here.
func TestDecodeSimpleCodePastAlphabet(t *testing.T) {
	want := argbImage([]uint32{argbOf(0x40, 0x20, 0x10, 0x30), argbOf(0x40, 0x20, 0x10, 0x30), argbOf(0x40, 0x20, 0x10, 0x30)}, 3, 1)
	for _, tc := range []struct {
		syms    []int
		backRef bool
	}{
		{[]int{0, 0xc8}, false},
		{[]int{5, numDistanceCodes}, false},
		{[]int{numDistanceCodes, 5}, false},
		{[]int{1, 0xc8}, true},
		{[]int{1, numDistanceCodes}, true},
		{[]int{numDistanceCodes + 1, 1}, true},
	} {
		t.Run(fmt.Sprintf("%v-backref-%t", tc.syms, tc.backRef), func(t *testing.T) {
			checkDecode(t, simpleDistanceStream(tc.syms, tc.backRef), want, false)
		})
	}
}

// TestBitsLeft checks the count of unread bits on streams too large for
// eight times their length to fit in a 32-bit int, which no test can
// allocate on such a platform.
func TestBitsLeft(t *testing.T) {
	for _, tc := range []struct {
		n, pos int
		nbits  uint
		want   int64
	}{
		{0, 0, 0, 0},
		{11, 8, 13, 37},
		{11, 16, 0, -40},
		{1 << 28, 0, 0, 1 << 31},
		{1 << 28, 8, 56, 1<<31 - 8},
		{math.MaxInt32, 0, 0, 8 * math.MaxInt32},
		{math.MaxInt32, math.MaxInt32, 0, 0},
	} {
		if got := bitsLeft(tc.n, tc.pos, tc.nbits); got != tc.want {
			t.Errorf("bitsLeft(%d, %d, %d) = %d, want %d", tc.n, tc.pos, tc.nbits, got, tc.want)
		}
	}
}

// TestPrefixDecoder checks the two-level decoding tables against the
// canonical codes that the encoder writes, for codes up to the longest
// length and the largest alphabet.
func TestPrefixDecoder(t *testing.T) {
	for _, n := range []int{2, 3, 19, 40, 256, maxAlphabetSize} {
		for _, skew := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("symbols%d-skew%d", n, skew), func(t *testing.T) {
				// Counts that fall off geometrically give long codes.
				counts := make([]uint32, n)
				for i := range counts {
					counts[i] = 1 + uint32(1<<30>>min(30, i*skew))
				}
				c := buildPrefixCode(counts, maxCodeLength)
				w := &bitWriter{}
				for s := range n {
					c.writeSymbol(w, s)
				}
				for s := n - 1; s >= 0; s-- {
					c.writeSymbol(w, s)
				}
				var dec prefixDecoder
				sorted := make([]uint16, n)
				budget := 1 << 20
				if err := buildDecoder(c.lengths, &dec, sorted, &budget); err != nil {
					t.Fatal(err)
				}
				br := &bitReader{data: w.bytes()}
				for k := range 2 * n {
					want := k
					if k >= n {
						want = 2*n - 1 - k
					}
					if got := br.readSymbol(&dec); int(got) != want {
						t.Fatalf("symbol %d decoded as %d", want, got)
					}
				}
				if br.overrun() {
					t.Error("read past the end")
				}
			})
		}
	}
}

// TestPrefixDecoderBudget checks that a table larger than the remaining
// budget is refused with an UnsupportedError, and that the budget is
// charged.
func TestPrefixDecoderBudget(t *testing.T) {
	lengths := make([]uint8, 256)
	for i := range lengths {
		lengths[i] = 8
	}
	sorted := make([]uint16, 256)
	budget := 255
	var c prefixDecoder
	var ue UnsupportedError
	if err := buildDecoder(lengths, &c, sorted, &budget); !errors.As(err, &ue) {
		t.Errorf("buildDecoder within a budget of 255: %v, want an UnsupportedError", err)
	}
	budget = 300
	if err := buildDecoder(lengths, &c, sorted, &budget); err != nil || budget != 300-256 {
		t.Errorf("buildDecoder within a budget of 300: %v, budget left %d", err, budget)
	}
}

// fuzzMaxPixels bounds the images that the fuzz targets decode, so that a
// header declaring a huge image does not slow the search down.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		data, err := Encode(c.Image)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	for _, m := range []image.Image{pattern(9, 5, 3, true), pattern(17, 6, 300, true), pattern(40, 2, 1, false)} {
		data, err := Encode(m)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add(predictorStream([]uint32{1, 2, 3, 4, 5, 6}, 3, 2, 2, []int{11}))
	f.Add(metaStream(10, 7, 2, []int{0, 2, 3, 2, 0, 1}, map[int]uint32{0: 1, 1: 2, 2: 3, 3: 4}, -1))
	f.Add(tokenStream(7, 5, 3, flatGroup(3), []token{{kind: tokenLiteral, value: 9}, {kind: tokenCacheIndex, value: 2}, {kind: tokenCopy, length: 30, value: 1}}))
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := DecodeConfig(data)
		if err != nil {
			if _, err2 := Decode(data); err2 == nil {
				t.Fatalf("Decode succeeded where DecodeConfig failed: %v", err)
			}
			return
		}
		if cfg.Width*cfg.Height > fuzzMaxPixels {
			return
		}
		m, err := Decode(data)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("Decode: undocumented error %v", err)
			}
			return
		}
		if b := m.Bounds(); b.Dx() != cfg.Width || b.Dy() != cfg.Height || len(m.Pix) != 4*cfg.Width*cfg.Height {
			t.Fatalf("Decode returned %v with %d bytes, DecodeConfig %dx%d", b, len(m.Pix), cfg.Width, cfg.Height)
		}
	})
}

func FuzzDecodeAlpha(f *testing.F) {
	for _, n := range []int{1, 3, 17, 256} {
		alpha := make([]uint8, 11*7)
		for i := range alpha {
			alpha[i] = uint8(i * 37 % n)
		}
		stream, err := EncodeAlpha(alpha, 11, 7)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint16(11), uint16(7), stream)
	}
	f.Fuzz(func(t *testing.T, width, height uint16, data []byte) {
		w, h := int(width%MaxDimension)+1, int(height%MaxDimension)+1
		if w*h > fuzzMaxPixels {
			return
		}
		alpha, err := DecodeAlpha(data, w, h)
		if err == nil && len(alpha) != w*h {
			t.Fatalf("DecodeAlpha returned %d values for %dx%d", len(alpha), w, h)
		}
	})
}
