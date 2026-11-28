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

package alph

import (
	"image"
	"image/color"

	"manael.org/x/image/internal/vp8l"
)

// Filtering methods, RFC 9649, Section 2.7.1.2.
const (
	FilterNone       = 0
	FilterHorizontal = 1
	FilterVertical   = 2
	FilterGradient   = 3
)

// Compression methods, RFC 9649, Section 2.7.1.2.
const (
	CompressionNone     = 0
	CompressionLossless = 1
)

// Preprocessing values, RFC 9649, Section 2.7.1.2.
const (
	PreprocessingNone           = 0
	PreprocessingLevelReduction = 1
)

// Data is the content of an 'ALPH' chunk produced by Encode. Its
// Preprocessing is always PreprocessingNone, and its Filtering is always
// FilterNone.
type Data struct {
	Filtering   uint8 // F: one of the Filter constants.
	Compression uint8 // C: one of the Compression constants.
	// Bitstream follows the header byte: the width × height filtered
	// values in scan order with CompressionNone, or a VP8L image-stream
	// without a header with CompressionLossless.
	Bitstream []byte
}

// Plane returns the 8-bit non-premultiplied alpha of m in scan order, as
// color.NRGBAModel converts it, or nil if every value is 255. An opaque m
// needs no 'ALPH' chunk: RFC 9649, Section 2.7, writes an opaque lossy
// image in the simple format, which has none.
func Plane(m image.Image) []uint8 {
	if o, ok := m.(interface{ Opaque() bool }); ok && o.Opaque() {
		return nil
	}
	b := m.Bounds()
	a := make([]uint8, 0, b.Dx()*b.Dy())
	switch m := m.(type) {
	case *image.NRGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()]
			for k := 3; k < len(row); k += 4 {
				a = append(a, row[k])
			}
		}
	case *image.RGBA:
		// Premultiplication leaves alpha as it is.
		for y := b.Min.Y; y < b.Max.Y; y++ {
			row := m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()]
			for k := 3; k < len(row); k += 4 {
				a = append(a, row[k])
			}
		}
	case *image.NYCbCrA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			a = append(a, m.A[m.AOffset(b.Min.X, y):][:b.Dx()]...)
		}
	case *image.Alpha:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			a = append(a, m.Pix[m.PixOffset(b.Min.X, y):][:b.Dx()]...)
		}
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				a = append(a, color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA).A)
			}
		}
	}
	for _, v := range a {
		if v != 0xff {
			return a
		}
	}
	return nil
}

// Encode returns the 'ALPH' chunk content for alpha, the width × height
// values from Plane: the values compressed with the WebP lossless format,
// or the raw values when compression does not make them smaller, as for a
// tiny image.
//
// No filtering method is applied. Those of RFC 9649, Section 2.7.1.2
// predict a value from its left, top or top-left neighbours, and the
// predictor transform of the lossless format (Section 3.5.1) already
// chooses among predictors from the same neighbours, block by block, while
// its color indexing transform (Section 3.5.4), which suits the few
// distinct values of a typical alpha channel, codes the values themselves
// better than their residuals. Trying each filtering method would cost a
// further lossless encoding of the plane each, for little gain over the
// test corpus.
func Encode(alpha []uint8, width, height int) (*Data, error) {
	bs, err := vp8l.EncodeAlpha(alpha, width, height)
	if err != nil {
		return nil, err
	}
	if len(bs) >= len(alpha) {
		return &Data{Filtering: FilterNone, Compression: CompressionNone, Bitstream: alpha}, nil
	}
	return &Data{Filtering: FilterNone, Compression: CompressionLossless, Bitstream: bs}, nil
}
