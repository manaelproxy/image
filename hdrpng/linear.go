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

package hdrpng

import (
	"fmt"
	"image"

	"manael.org/x/image/internal/hdrcolor"
)

// LinearImage is an RGB image of linear-light samples, as Image.Linear
// returns it. Pix holds three float32 samples per pixel, red, green and
// blue, in rows of Stride samples; the pixel at (x, y) starts at
// Pix[(y-Rect.Min.Y)*Stride+(x-Rect.Min.X)*3].
//
// A sample is relative to the SDR white point, which is 1.0, and to the
// primaries that Primaries names. It is not limited to [0, 1]: an HDR
// image goes above 1.0 where it is brighter than SDR white.
type LinearImage struct {
	Pix       []float32
	Stride    int
	Rect      image.Rectangle
	Primaries Primaries
}

// Bounds returns the image's bounds.
func (m *LinearImage) Bounds() image.Rectangle { return m.Rect }

// RGB returns the samples of the pixel at (x, y), or zeros outside the
// bounds.
func (m *LinearImage) RGB(x, y int) (r, g, b float32) {
	return m.internal().RGB(x, y)
}

func (m *LinearImage) internal() *hdrcolor.Image {
	return &hdrcolor.Image{Pix: m.Pix, Stride: m.Stride, Rect: m.Rect, Primaries: hdrcolor.Primaries(m.Primaries)}
}

// ConvertPrimaries converts the samples of m, in place, to the primaries
// p, and sets m.Primaries. Colours outside the gamut of p get negative
// samples, and are kept rather than clipped. It returns an error, and
// changes nothing, for a sample that is NaN or infinite or that the
// conversion takes beyond the range of float32.
func (m *LinearImage) ConvertPrimaries(p Primaries) error {
	if err := hdrcolor.ConvertPrimaries(m.internal(), hdrcolor.Primaries(p)); err != nil {
		return publicError(err)
	}
	m.Primaries = p
	return nil
}

// ToneMap compresses the samples of m, in place, from black to a peak of
// headroom times SDR white into the range of SDR, so that SRGB keeps the
// highlights below that peak rather than clip them. headroom is the ratio
// of the peak luminance of the content to that of SDR white, from 1 to
// 10^7, such as 1000/ReferenceWhite for content mastered to 1000 cd/m²,
// which the MaxLuminance of an mDCV chunk or the MaxCLL of a cLLI chunk
// may give.
//
// The curve is the global operator of Reinhard et al. (2002): the
// luminance Y of each pixel becomes Y·(1 + Y/headroom²)/(1 + Y), and its
// channels are scaled with it, which keeps its chromaticity. It maps the
// peak to 1.0, leaves the shadows nearly as they are, and is the same for
// every image: it reads no metadata. A headroom of 1 changes nothing.
// ToneMap clips nothing: a channel of a saturated colour can stay above
// 1.0, and one outside the gamut below 0.
//
// The SDR rendition of an HDR image is ToneMap, ConvertPrimaries to the
// primaries of the SDR image, then SRGB, which clips what remains and
// counts it. ToneMap returns an error, and changes nothing, for a headroom
// outside its range or a sample that is NaN or infinite.
func (m *LinearImage) ToneMap(headroom float64) error {
	return publicError(hdrcolor.ToneMap(m.internal(), headroom))
}

// SRGB encodes m as SDR, in its primaries: each sample is clipped to
// [0, 1], from black to SDR white, and encoded with the sRGB transfer
// function. It returns the image and the number of samples it clipped.
// Nothing is tone-mapped; ToneMap does that first.
func (m *LinearImage) SRGB() (*image.RGBA64, int, error) {
	out, n, err := m.internal().SRGB()
	return out, n, publicError(err)
}

// PQ encodes m as a PQ signal, ITU-R BT.2100, Table 4, in its primaries,
// with a sample of 1.0 at white cd/m², ReferenceWhite being the usual
// value. Samples outside the range of PQ, below 0 or above 10000 cd/m²,
// are clipped, and their number returned.
func (m *LinearImage) PQ(white float64) (*image.RGBA64, int, error) {
	out, n, err := m.internal().PQ(white)
	return out, n, publicError(err)
}

// HLG encodes m as an HLG signal, ITU-R BT.2100, Table 5, in its
// primaries, with a sample of 1.0 at white cd/m², rendered by the inverse
// of the HLG OOTF for a display of nominal peak luminance peak, usually
// ReferenceWhite and DefaultHLGPeak. Samples that the signal cannot carry
// are clipped, and their number returned.
func (m *LinearImage) HLG(white, peak float64) (*image.RGBA64, int, error) {
	out, n, err := m.internal().HLG(white, peak)
	return out, n, publicError(err)
}

// PQImage encodes m as PQ, as PQ does, and returns it as an Image that
// Encode writes as an HDR PNG image: its Pixels are the opaque
// *image.RGBA64 of PQ, which png.Encode writes as 16-bit truecolour, and
// its Color is a cICP chunk, PNG Third Edition, Section 11.3.2.6, of the
// code points of ITU-T H.273 for m.Primaries, Table 2, and for PQ, 16 in
// Table 3, with matrix coefficients 0 and full range, so that Color.Space
// returns m.Primaries and TransferPQ. It returns the number of samples it
// clipped, as PQ does. A caller that knows the mastering display or the
// light levels of the content adds them to Color.
func (m *LinearImage) PQImage(white float64) (*Image, int, error) {
	out, n, err := m.PQ(white)
	if err != nil {
		return nil, 0, err
	}
	return encoded(out, m.Primaries, cicpPQ), n, nil
}

// HLGImage encodes m as HLG, as HLG does, and returns it as an Image that
// Encode writes as an HDR PNG image, as PQImage does, with the transfer
// function of HLG, 18 in ITU-T H.273, Table 3, so that Color.Space
// returns m.Primaries and TransferHLG. It returns the number of samples
// it clipped, as HLG does.
func (m *LinearImage) HLGImage(white, peak float64) (*Image, int, error) {
	out, n, err := m.HLG(white, peak)
	if err != nil {
		return nil, 0, err
	}
	return encoded(out, m.Primaries, cicpHLG), n, nil
}

// encoded returns the samples m, in the primaries p and of the transfer
// function whose code point in ITU-T H.273, Table 3, is tf, as an Image
// with the cICP chunk that describes them.
func encoded(m *image.RGBA64, p Primaries, tf uint8) *Image {
	return &Image{Pixels: m, Color: Color{CICP: &CICP{ColorPrimaries: cicpPrimaries(p), TransferFunction: tf, FullRange: true}}}
}

// cicpPrimaries returns the code point of ITU-T H.273, Table 2, for p,
// which PQ and HLG have checked.
func cicpPrimaries(p Primaries) uint8 {
	switch p {
	case BT709:
		return cicpBT709
	case DisplayP3:
		return cicpDisplayP3
	case BT2100:
		return cicpBT2020
	}
	panic(fmt.Sprintf("hdrpng: primaries %d", p))
}
