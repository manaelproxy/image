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

package interop

import (
	"image"
	"image/color"
	"io"

	"manael.org/x/image/internal/riff"
)

// encodeStoredWebP writes m as a lossless WebP file without compression:
// no transforms, no colour cache and no backward references, and every
// 8-bit channel coded with a fixed 8-bit prefix code. It is a fixture that
// checks the test harness on Go-encoded output with a bitstream simple
// enough to verify by hand, not an encoder to use.
func encodeStoredWebP(w io.Writer, m image.Image) error {
	b := m.Bounds()
	bw := &bitWriter{}

	// RFC 9649, Section 3.4: signature, 14-bit width and height minus one,
	// the alpha_is_used hint and a 3-bit version of 0.
	bw.write(0x2f, 8)
	bw.write(uint32(b.Dx()-1), 14)
	bw.write(uint32(b.Dy()-1), 14)
	alphaIsUsed := uint32(0)
	pix := make([]color.NRGBA, 0, b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			if c.A != 0xff {
				alphaIsUsed = 1
			}
			pix = append(pix, c)
		}
	}
	bw.write(alphaIsUsed, 1)
	bw.write(0, 3)

	bw.write(0, 1) // No transform, Section 3.8.2.
	bw.write(0, 1) // No colour cache, Section 3.6.2.3 and 3.8.2.
	bw.write(0, 1) // No meta prefix codes, Section 3.7.2.2.

	// The five prefix codes of Section 3.7.2.2: green with the 24 length
	// prefix symbols, red, blue, alpha, and distance.
	bw.writeFixed8Code(256 + 24)
	bw.writeFixed8Code(256)
	bw.writeFixed8Code(256)
	bw.writeFixed8Code(256)
	// A simple code (Section 3.7.2.1.1) with one 1-bit symbol, 0. The
	// distance code is never used.
	bw.write(1, 1)
	bw.write(0, 1)
	bw.write(0, 1)
	bw.write(0, 1)

	// Section 3.7.2.3: each pixel is a literal of green, red, blue and
	// alpha.
	for _, c := range pix {
		bw.writeSymbol8(c.G)
		bw.writeSymbol8(c.R)
		bw.writeSymbol8(c.B)
		bw.writeSymbol8(c.A)
	}

	chunk := riff.Chunk{ID: riff.FourCC{'V', 'P', '8', 'L'}, Data: [][]byte{bw.b}}
	return riff.WriteForm(w, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{chunk})
}

// bitWriter packs values least significant bit first, RFC 9649, Section
// 3.3.
type bitWriter struct {
	b     []byte
	nbits uint
}

func (w *bitWriter) write(v uint32, n uint) {
	for i := uint(0); i < n; i++ {
		if w.nbits%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (w.nbits % 8)
		w.nbits++
	}
}

// codeLengthCodeOrder is kCodeLengthCodeOrder, RFC 9649, Section 3.7.2.1.2.
var codeLengthCodeOrder = [19]int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// writeFixed8Code writes a normal prefix code (RFC 9649, Section
// 3.7.2.1.2) over an alphabet of n symbols in which symbols 0 to 255 have
// code length 8 and the rest are unused. With every 8-bit symbol at the
// same length, the canonical code of symbol s is s itself.
//
// The code lengths are themselves coded with a code-length code in which
// only lengths 0 and 8 occur, each with a 1-bit code: 0 for length 0 and 1
// for length 8, in canonical order.
func (w *bitWriter) writeFixed8Code(n int) {
	w.write(0, 1) // Normal code.
	// Code lengths are given up to the position of length 8 in
	// codeLengthCodeOrder, which is 11; 4 + 8 = 12 entries.
	const numCodeLengths = 12
	w.write(numCodeLengths-4, 4)
	for _, sym := range codeLengthCodeOrder[:numCodeLengths] {
		if sym == 0 || sym == 8 {
			w.write(1, 3)
		} else {
			w.write(0, 3)
		}
	}
	w.write(0, 1) // max_symbol is the alphabet size.
	for s := 0; s < n; s++ {
		if s < 256 {
			w.write(1, 1)
		} else {
			w.write(0, 1)
		}
	}
}

// writeSymbol8 writes symbol s of a code from writeFixed8Code. A prefix
// code is read one bit at a time starting from the first bit of the code,
// which for a canonical code is its most significant bit.
func (w *bitWriter) writeSymbol8(s uint8) {
	for i := 7; i >= 0; i-- {
		w.write(uint32(s>>i&1), 1)
	}
}
