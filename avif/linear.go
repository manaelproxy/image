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

package avif

import (
	"errors"
	"image"
	"strings"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
)

// Linear converts the Pixels of m to linear light, in the colour space
// that m.Color.Space returns, relative to the SDR white point, which is
// 1.0. sRGB samples are decoded with the sRGB transfer function, so that
// their white is 1.0. PQ carries absolute luminance, so a PQ sample
// becomes its luminance divided by white cd/m²; HLG carries scene light,
// which the HLG OOTF of ITU-R BT.2100, Table 5, renders for a display of
// nominal peak luminance peak cd/m², and the result is divided by white
// as well. ReferenceWhite and DefaultHLGPeak are the usual values. white
// and peak are from 1 to 10^7, and are checked whatever the transfer
// function.
//
// The result has the primaries that Space returns and is not clipped or
// tone-mapped: a PQ or HLG image goes above 1.0 where it is brighter than
// SDR white. A LinearImage has no alpha: the colour of each pixel is taken
// without it, the stored colour of an *image.NRGBA, *image.NRGBA64 or
// *image.NYCbCrA and the colour divided out of a premultiplied one
// otherwise, and m.Pixels keeps the alpha.
//
// Linear returns the error of Space for a colour description that it does
// not convert, and an UnsupportedError, before it reads a pixel, when the
// 12 bytes per pixel of the result would take more bytes than an int
// counts. It allocates those 12 bytes per pixel of m.Pixels and nothing
// in proportion to the image besides.
func (m *HDRImage) Linear(white, peak float64) (*LinearImage, error) {
	if m.Pixels == nil || m.Pixels.Bounds().Empty() {
		return nil, errors.New("avif: empty image")
	}
	if err := hdrcolor.CheckNits("white", white); err != nil {
		return nil, publicError(err)
	}
	if err := hdrcolor.CheckNits("peak", peak); err != nil {
		return nil, publicError(err)
	}
	p, t, err := m.Color.Space()
	if err != nil {
		return nil, err
	}
	var out *hdrcolor.Image
	switch t {
	case TransferSRGB:
		out, err = hdrcolor.FromSRGB(m.Pixels, hdrcolor.Primaries(p))
	case TransferPQ:
		out, err = hdrcolor.FromPQ(m.Pixels, hdrcolor.Primaries(p), white)
	case TransferHLG:
		out, err = hdrcolor.FromHLG(m.Pixels, hdrcolor.Primaries(p), white, peak)
	}
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: p}, nil
}

// LinearImage is an RGB image of linear-light samples, as HDRImage.Linear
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
// which the MaxLuminance of a MasteringDisplay or the MaxCLL of a
// ContentLightLevel may give.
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

// PQImage encodes m as PQ, as PQ does, and returns it as an HDRImage that
// EncodeHDR writes as an HDR AVIF image: its Pixels are the opaque
// *image.RGBA64 of PQ, and its Color.CICP holds the code points of ITU-T
// H.273 for m.Primaries, Table 2, and for PQ, 16 in Table 3, with the
// matrix coefficients that EncodeHDR codes the samples by, 9 for BT2100
// and 6 otherwise, in the full range, so that Color.Space returns
// m.Primaries and TransferPQ, and DecodeHDR returns the same Color for
// the file. It returns the number of samples it clipped, as PQ does. A
// caller that knows the mastering display or the light levels of the
// content adds them to Color.
func (m *LinearImage) PQImage(white float64) (*HDRImage, int, error) {
	out, n, err := m.PQ(white)
	if err != nil {
		return nil, 0, err
	}
	return hdrImage(out, m.Primaries, cicpPQ), n, nil
}

// HLGImage encodes m as HLG, as HLG does, and returns it as an HDRImage
// that EncodeHDR writes as an HDR AVIF image, as PQImage does, with the
// transfer characteristics of HLG, 18 in ITU-T H.273, Table 3, so that
// Color.Space returns m.Primaries and TransferHLG. It returns the number
// of samples it clipped, as HLG does.
func (m *LinearImage) HLGImage(white, peak float64) (*HDRImage, int, error) {
	out, n, err := m.HLG(white, peak)
	if err != nil {
		return nil, 0, err
	}
	return hdrImage(out, m.Primaries, cicpHLG), n, nil
}

// hdrImage returns the samples px, in the primaries p, which PQ or HLG
// has checked, and of the transfer characteristics tc of ITU-T H.273,
// Table 3, as an HDRImage with the colour description that EncodeHDR
// writes for them.
func hdrImage(px *image.RGBA64, p Primaries, tc uint16) *HDRImage {
	cp, mc := codePoints(p)
	return &HDRImage{Pixels: px, Color: Color{CICP: CICP{ColorPrimaries: cp, TransferCharacteristics: tc, MatrixCoefficients: mc, FullRange: true}}}
}

// publicError returns an error of internal/hdrcolor or internal/gainmap
// as one of the package.
func publicError(err error) error {
	if err == nil {
		return nil
	}
	var (
		ce hdrcolor.UnsupportedError
		gf gainmap.FormatError
		gu gainmap.UnsupportedError
	)
	switch {
	case errors.As(err, &ce):
		return UnsupportedError(ce)
	case errors.As(err, &gf):
		return FormatError(gf)
	case errors.As(err, &gu):
		return UnsupportedError(gu)
	}
	for _, prefix := range []string{"hdrcolor: ", "gainmap: "} {
		if s, ok := strings.CutPrefix(err.Error(), prefix); ok {
			return errors.New("avif: " + s)
		}
	}
	return err
}
