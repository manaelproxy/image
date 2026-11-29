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

package webp

import (
	"fmt"
	"image"
	"io"

	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

// DefaultQuality is the quality Encode uses when it is given nil options,
// as in image/jpeg.
const DefaultQuality = 75

// Options are the encoding parameters.
type Options struct {
	// Quality ranges from 1 to 100 inclusive, higher is better, as in
	// jpeg.Options. A value outside that range is clamped to it, so the
	// zero value means 1. It is ignored when Lossless is set.
	Quality int
	// Lossless selects the lossless format of RFC 9649, Section 3, which
	// keeps every pixel exactly, instead of the lossy VP8 format.
	Lossless bool
}

// FormatError reports that the input is not a valid WebP image, or that
// Encode or EncodeAll was given an image or animation that WebP cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "webp: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid WebP file that uses a
// feature outside the package's scope, such as animation.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "webp: unsupported feature: " + string(e) }

// Encode writes the image m to w in WebP format. A nil o encodes lossily
// at DefaultQuality.
//
// m may be from 1x1 to 16383x16383 pixels, and its bounds need not start at
// the origin; a nil image or one of any other size returns a FormatError
// before anything is written. Alpha is kept exactly in both formats, and an
// image whose alpha is 255 everywhere is written without an alpha channel.
// The lossless format also keeps the colour of fully transparent pixels;
// the lossy format replaces it. The colour of a premultiplied image, such
// as *image.RGBA, is divided by its alpha first, as color.NRGBAModel does.
//
// The file holds one still image and no metadata, in the layout RFC 9649
// recommends for it: the simple lossy format (Section 2.5) for an opaque
// lossy image, the extended format with an 'ALPH' chunk (Section 2.7) for a
// lossy image with alpha, and the simple lossless format (Section 2.6) for
// a lossless one. An error from w is returned as is.
func Encode(w io.Writer, m image.Image, o *Options) error {
	if m == nil {
		return FormatError("nil image")
	}
	b := m.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxDimension || b.Dy() > maxDimension {
		return FormatError(fmt.Sprintf("image size %dx%d is outside 1x1 to %dx%d", b.Dx(), b.Dy(), maxDimension, maxDimension))
	}

	quality, lossless := o.settings()
	s, err := encodeImage(m, quality, lossless)
	if err != nil {
		return err
	}
	return writeContainer(w, s)
}

// settings returns the quality and the format that o selects, with the
// quality clamped to its range.
func (o *Options) settings() (quality int, lossless bool) {
	if o == nil {
		return DefaultQuality, false
	}
	return min(max(o.Quality, vp8.MinQuality), vp8.MaxQuality), o.Lossless
}

// encodeImage encodes m, whose size has been checked, as a still image in
// the format that quality and lossless select.
func encodeImage(m image.Image, quality int, lossless bool) (*stillImage, error) {
	if !lossless {
		return encodeLossy(m, quality)
	}
	bitstream, err := vp8l.Encode(m)
	if err != nil {
		return nil, err
	}
	b := m.Bounds()
	return &stillImage{width: b.Dx(), height: b.Dy(), lossless: true, bitstream: bitstream}, nil
}
