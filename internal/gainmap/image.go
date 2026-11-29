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

package gainmap

import (
	"errors"
	"fmt"
	"image"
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
// [0, 1].
type Image struct {
	Pix       []float32
	Stride    int
	Rect      image.Rectangle
	Primaries Primaries
}

// NewImage returns an Image of the given bounds and primaries, with every
// sample 0.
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

// check reports whether the image is one the package can read: non-empty,
// with known primaries, and with Pix and Stride large enough for its
// bounds, so that indexing it cannot panic.
func (m *Image) check() error {
	if m == nil {
		return errors.New("gainmap: nil image")
	}
	if m.Rect.Empty() {
		return errors.New("gainmap: empty image")
	}
	if !m.Primaries.valid() {
		return fmt.Errorf("gainmap: unknown primaries %d", m.Primaries)
	}
	w, h := m.Rect.Dx(), m.Rect.Dy()
	if m.Stride < 3*w || int64(m.Stride)*int64(h-1)+3*int64(w) > int64(len(m.Pix)) {
		return fmt.Errorf("gainmap: %d samples with stride %d cannot hold a %dx%d image", len(m.Pix), m.Stride, w, h)
	}
	return nil
}
