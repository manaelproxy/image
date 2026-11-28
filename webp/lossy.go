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
	"image"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/vp8"
)

// encodeLossy encodes m as a lossy still image at quality, from
// vp8.MinQuality to vp8.MaxQuality and clamped to it: a VP8 key frame of its colour and, when
// some alpha is below 255, an 'ALPH' chunk that keeps the alpha exactly,
// RFC 9649, Section 2.7.1.2. writeContainer writes an image without alpha
// in the simple format and one with alpha in the extended format.
//
// WebP codes colour without premultiplication. The colour of an
// *image.RGBA or other premultiplied image is divided by its alpha, as
// color.NRGBAModel does, and the colour of fully transparent pixels is not
// kept.
func encodeLossy(m image.Image, quality int) (*stillImage, error) {
	frame, err := vp8.Encode(m, quality)
	if err != nil {
		return nil, err
	}
	b := m.Bounds()
	s := &stillImage{width: b.Dx(), height: b.Dy(), bitstream: frame}
	if a := alph.Plane(m); a != nil {
		d, err := alph.Encode(a, b.Dx(), b.Dy())
		if err != nil {
			return nil, err
		}
		s.alpha = &alphaData{
			preprocessing: alphaPreprocessingNone,
			filtering:     d.Filtering,
			compression:   d.Compression,
			bitstream:     d.Bitstream,
		}
	}
	return s, nil
}
