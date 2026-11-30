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

package hdrcolor

import (
	"errors"
	"fmt"
	"image"
	"math"
	"math/bits"
)

// ReferenceWhite is the luminance, in cd/m², of the SDR white point that a
// sample value of 1.0 stands for when an Image is converted to or from PQ
// or HLG: the HDR Reference White of ITU-R BT.2100, Table 10, note 10a,
// and ITU-R BT.2408, Section 2.1, which libultrahdr also uses
// (kSdrWhiteNits in gainmapmath.h). BT.2408, Table 1, places it at a PQ
// signal of 58% and an HLG signal of 75% on a 1000 cd/m² display.
const ReferenceWhite = 203.0

// Image is an RGB image of linear-light samples. Pix holds three float32
// samples per pixel, red, green and blue, in rows of Stride samples; the
// pixel at (x, y) starts at Pix[(y-Rect.Min.Y)*Stride+(x-Rect.Min.X)*3].
//
// A sample is relative to the SDR white point, which is 1.0, and to the
// red, green and blue primaries that Primaries names. It is not limited to
// [0, 1]. An Image has no alpha channel.
type Image struct {
	Pix       []float32
	Stride    int
	Rect      image.Rectangle
	Primaries Primaries
}

// UnsupportedError reports an image that the package does not convert
// because a buffer for it would take more bytes than an int counts.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "hdrcolor: unsupported feature: " + string(e) }

// MaxBuffer is the largest buffer, in bytes, that the package allocates,
// and the limit that its callers pass to CheckBuffer: the largest that an
// int counts, 2 GiB - 1 where an int is 32 bits. Buffers are sized with
// int arithmetic, which overflows beyond it, so every buffer sized from an
// image's bounds is checked before it is allocated. Where an int is 64
// bits, no image that can be held in memory is that large.
const MaxBuffer = math.MaxInt

// CheckBuffer returns an UnsupportedError when a buffer of size bytes for
// each of w × h pixels takes more than limit bytes, or when w or h is
// negative, as Dx and Dy are for bounds whose width or height overflows
// an int. The product is computed in 128 bits, so that it cannot overflow
// for any w, h and size.
func CheckBuffer(w, h, size int, limit uint64) error {
	if w < 0 || h < 0 {
		return UnsupportedError(fmt.Sprintf("image of %dx%d pixels", w, h))
	}
	hi, n := bits.Mul64(uint64(w), uint64(h))
	if hi == 0 {
		hi, n = bits.Mul64(n, uint64(size))
	}
	if hi != 0 || n > limit {
		return UnsupportedError(fmt.Sprintf("%dx%d image, whose buffer of %d bytes per pixel takes more than %d bytes", w, h, size, limit))
	}
	return nil
}

// SampleSize is the size in bytes of the three float32 samples of a pixel
// of an Image.
const SampleSize = 3 * 4

// NewChecked returns NewImage(r, p), or an UnsupportedError for bounds
// whose samples take more than MaxBuffer bytes, which NewImage would panic
// on. The conversions to an Image allocate it with NewChecked, so that an
// image too large for an int, which a decoder can return where an int is
// 32 bits, is rejected before any of its pixels is read.
func NewChecked(r image.Rectangle, p Primaries) (*Image, error) {
	if err := CheckBuffer(r.Dx(), r.Dy(), SampleSize, MaxBuffer); err != nil {
		return nil, err
	}
	return NewImage(r, p), nil
}

// NewImage returns an Image of the given bounds and primaries, with every
// sample 0. Like image.NewRGBA, it panics for bounds whose samples take
// more bytes than an int counts; NewChecked checks them first.
func NewImage(r image.Rectangle, p Primaries) *Image {
	w, h := r.Dx(), r.Dy()
	if w < 0 || h < 0 {
		w, h = 0, 0
	}
	return &Image{Pix: make([]float32, 3*w*h), Stride: 3 * w, Rect: r, Primaries: p}
}

// Bounds returns the image's bounds.
func (m *Image) Bounds() image.Rectangle { return m.Rect }

// PixOffset returns the index in Pix of the red sample of the pixel at
// (x, y).
func (m *Image) PixOffset(x, y int) int {
	return (y-m.Rect.Min.Y)*m.Stride + (x-m.Rect.Min.X)*3
}

// RGB returns the samples of the pixel at (x, y), or zeros outside the
// bounds.
func (m *Image) RGB(x, y int) (r, g, b float32) {
	if !(image.Point{x, y}.In(m.Rect)) {
		return 0, 0, 0
	}
	i := m.PixOffset(x, y)
	s := m.Pix[i : i+3 : i+3]
	return s[0], s[1], s[2]
}

// SetRGB sets the samples of the pixel at (x, y), if it is within the
// bounds.
func (m *Image) SetRGB(x, y int, r, g, b float32) {
	if !(image.Point{x, y}.In(m.Rect)) {
		return
	}
	i := m.PixOffset(x, y)
	s := m.Pix[i : i+3 : i+3]
	s[0], s[1], s[2] = r, g, b
}

// Check reports whether the image is one that can be read: non-empty,
// with known primaries, and with Pix and Stride large enough for its
// bounds, so that indexing it cannot panic. It does not read the samples;
// the functions that need them finite check them as they read them.
func (m *Image) Check() error {
	if m == nil {
		return errors.New("hdrcolor: nil image")
	}
	if m.Rect.Empty() {
		return errors.New("hdrcolor: empty image")
	}
	if !m.Primaries.Valid() {
		return fmt.Errorf("hdrcolor: unknown primaries %d", m.Primaries)
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	if m.Stride < 3*w || int64(m.Stride)*int64(h-1)+3*int64(w) > int64(len(m.Pix)) {
		return fmt.Errorf("hdrcolor: %d samples with stride %d cannot hold a %dx%d image", len(m.Pix), m.Stride, w, h)
	}
	return nil
}

// row returns the samples of row y of m, counted from the top of its
// bounds.
func (m *Image) row(y int) []float32 {
	return m.Pix[y*m.Stride : y*m.Stride+3*m.Rect.Dx()]
}

// Finite reports whether v is neither NaN nor infinite.
func Finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// notFinite returns the error for a sample v of m that is NaN or
// infinite, at index i of row y.
func (m *Image) notFinite(v float64, i, y int) error {
	return fmt.Errorf("hdrcolor: sample %g at (%d, %d) is not finite", v, m.Rect.Min.X+i/3, m.Rect.Min.Y+y)
}

// checkFinite returns an error for the first sample of m that is NaN or
// infinite. A NaN is no colour, and an infinite sample no light, so the
// functions that change samples in place reject them before they change
// any.
func (m *Image) checkFinite() error {
	for y := range m.Rect.Dy() {
		for i, v := range m.row(y) {
			if !Finite(float64(v)) {
				return m.notFinite(float64(v), i, y)
			}
		}
	}
	return nil
}
