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
	"fmt"
	"image"
	"io"

	"manael.org/x/image/internal/vp8l"
)

// FormatError reports that the input is not a valid 'ALPH' chunk.
type FormatError string

func (e FormatError) Error() string { return "alph: invalid format: " + string(e) }

// maxDimension is the largest width or height of a WebP image: the VP8X
// canvas and the VP8 frame both hold it in 14 bits, RFC 9649, Section 2.7,
// and RFC 6386, Section 9.1.
const maxDimension = 1<<14 - 1

// Decode decodes data, the content of an 'ALPH' chunk, RFC 9649, Section
// 2.7.1.2, for a width × height frame, and returns the width × height
// alpha values in scan order. The size is that of the VP8 frame the chunk
// accompanies, which is decoded first, so that the plane is never larger
// than the frame: the chunk itself does not record a size.
//
// The header byte is read as Section 2.7.1.2 defines it. The Reserved bits
// are ignored, as the section requires of a reader. Preprocessing is a
// hint that the section does not require a decoder to act on, and level
// reduction is not undone; its two undefined values are rejected, as are
// the two undefined compression methods. The values that follow are the
// width × height raw bytes, exactly, or a VP8L image-stream without a
// header, whose green channel holds them, and the filtering method is
// undone on either.
//
// Data that ends before the values do returns io.ErrUnexpectedEOF, and a
// malformed header or raw data longer than the plane a FormatError. The
// VP8L image-stream returns the errors of vp8l.DecodeAlpha. Memory use is
// bounded by the size of the plane: raw data is checked against it before
// anything is allocated, and vp8l.DecodeAlpha bounds its own.
func Decode(data []byte, width, height int) ([]uint8, error) {
	if width < 1 || height < 1 || width > maxDimension || height > maxDimension {
		return nil, FormatError(fmt.Sprintf("plane size %dx%d outside 1x1 to 16383x16383", width, height))
	}
	if len(data) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	// Figure 10: Rsv in the two most significant bits, then P, F and C.
	header := data[0]
	compression := header & 3
	filtering := header >> 2 & 3
	if p := header >> 4 & 3; p > PreprocessingLevelReduction {
		return nil, FormatError(fmt.Sprintf("undefined preprocessing %d", p))
	}

	var alpha []uint8
	switch n := width * height; compression {
	case CompressionNone:
		switch raw := data[1:]; {
		case len(raw) < n:
			return nil, io.ErrUnexpectedEOF
		case len(raw) > n:
			return nil, FormatError(fmt.Sprintf("%d bytes of raw alpha for %d values", len(raw), n))
		default:
			alpha = make([]uint8, n)
			copy(alpha, raw)
		}
	case CompressionLossless:
		var err error
		if alpha, err = vp8l.DecodeAlpha(data[1:], width, height); err != nil {
			return nil, err
		}
	default:
		return nil, FormatError(fmt.Sprintf("undefined compression method %d", compression))
	}
	unfilter(alpha, width, filtering)
	return alpha, nil
}

// unfilter undoes the filtering method of Section 2.7.1.2 in place on the
// width-wide rows of alpha. Each value is the sum, modulo 256, of the
// decoded value and a predictor from its left neighbour A, its top
// neighbour B and its top-left neighbour C: A, B or clip(A + B - C). The
// value at (0, 0) is predicted by 0, the others of the top row by A and
// those of the left column by B, whatever the method.
func unfilter(alpha []uint8, width int, method uint8) {
	if method == FilterNone {
		return
	}
	for x := 1; x < width; x++ {
		alpha[x] += alpha[x-1]
	}
	for y := width; y < len(alpha); y += width {
		top, row := alpha[y-width:y], alpha[y:y+width]
		row[0] += top[0]
		switch method {
		case FilterHorizontal:
			for x := 1; x < width; x++ {
				row[x] += row[x-1]
			}
		case FilterVertical:
			for x := 1; x < width; x++ {
				row[x] += top[x]
			}
		case FilterGradient:
			for x := 1; x < width; x++ {
				row[x] += clip(int(row[x-1]) + int(top[x]) - int(top[x-1]))
			}
		}
	}
}

// clip limits v to 0 to 255, Section 2.7.1.2.
func clip(v int) uint8 {
	return uint8(min(max(v, 0), 0xff))
}

// Combine returns frame with alpha, a plane that Decode returned for the
// frame's size, as an *image.NYCbCrA. It shares the frame's planes and
// alpha rather than copying them.
func Combine(frame *image.YCbCr, alpha []uint8) (*image.NYCbCrA, error) {
	b := frame.Rect
	if len(alpha) != b.Dx()*b.Dy() {
		return nil, fmt.Errorf("alph: %d alpha values for a %dx%d frame", len(alpha), b.Dx(), b.Dy())
	}
	return &image.NYCbCrA{YCbCr: *frame, A: alpha, AStride: b.Dx()}, nil
}
