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
	"image/color"
	"math"
	"sync"
)

// srgbSegments is the number of linear segments of the table that
// FromSRGB converts samples of more than 8 bits with. With 4096 segments
// the error of the interpolation is below 3e-8, half a unit in the last
// place of a float32 near 1.0, because the second derivative of
// SRGBToLinear is below 3.1 on [0, 1] and the error of linear
// interpolation is at most h²/8 times it.
const srgbSegments = 4096

var srgbTables = sync.OnceValues(func() (*[256]float32, *[srgbSegments + 1]float64) {
	var t8 [256]float32
	for i := range t8 {
		t8[i] = float32(SRGBToLinear(float64(i) / 255))
	}
	var t [srgbSegments + 1]float64
	for i := range t {
		t[i] = SRGBToLinear(float64(i) / srgbSegments)
	}
	return &t8, &t
})

// srgbToLinearUnit is SRGBToLinear for v in [0, 1], by interpolation in
// the table above.
func srgbToLinearUnit(t *[srgbSegments + 1]float64, v float64) float32 {
	s := v * srgbSegments
	i := int(s)
	if i >= srgbSegments {
		return float32(t[srgbSegments])
	}
	if i < 0 {
		return 0
	}
	f := s - float64(i)
	return float32(t[i] + f*(t[i+1]-t[i]))
}

// YCbCrToRGB converts full-range 8-bit YCbCr to R'G'B' in [0, 1] without
// rounding to 8 bits in between: the conversion of JFIF, ITU-T T.871,
// Section 7, which image/color also uses and libultrahdr uses for the base
// image of an Ultra HDR file (p3YuvToRgb in gainmapmath.cpp). The result
// is clamped to [0, 1], as T.871 clamps it to [0, 255].
func YCbCrToRGB(y, cb, cr uint8) (r, g, b float64) {
	yy := float64(y)
	u := float64(cb) - 128
	v := float64(cr) - 128
	r = (yy + 1.402*v) / 255
	g = (yy - 0.344136*u - 0.714136*v) / 255
	b = (yy + 1.772*u) / 255
	return min(max(r, 0), 1), min(max(g, 0), 1), min(max(b, 0), 1)
}

// FromSRGB converts an image whose samples are encoded with the sRGB
// transfer function, the encoding of an SDR image in both sRGB and
// Display P3, to linear light relative to primaries p, with a sample of
// 1.0 at SDR white. Ultra HDR v1.1, "Use the gain map to create the
// adapted HDR rendition", applies a gain map to this linear version of the
// base image. Alpha is dropped, as the package documentation describes.
//
// It returns an UnsupportedError, before reading any pixel, for an image
// whose samples, 12 bytes per pixel, take more bytes than an int counts,
// and so do FromPQ and FromHLG.
//
// A *image.YCbCr, as image/jpeg returns, is converted to RGB without
// rounding to 8 bits first; see YCbCrToRGB. So is the colour of an
// *image.NYCbCrA, which is not premultiplied.
func FromSRGB(src image.Image, p Primaries) (*Image, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("hdrcolor: empty image")
	}
	if s, ok := src.(*image.NYCbCrA); ok {
		src = &s.YCbCr
	}
	if !p.Valid() {
		return nil, fmt.Errorf("hdrcolor: unknown primaries %d", p)
	}
	b := src.Bounds()
	m, err := NewChecked(b, p)
	if err != nil {
		return nil, err
	}
	t8, t := srgbTables()
	switch s := src.(type) {
	case *image.Gray:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			o := m.PixOffset(b.Min.X, y)
			row := s.Pix[s.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				v := t8[row[x]]
				m.Pix[o+3*x], m.Pix[o+3*x+1], m.Pix[o+3*x+2] = v, v, v
			}
		}
	case *image.NRGBA:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			o := m.PixOffset(b.Min.X, y)
			row := s.Pix[s.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				m.Pix[o+3*x] = t8[row[4*x]]
				m.Pix[o+3*x+1] = t8[row[4*x+1]]
				m.Pix[o+3*x+2] = t8[row[4*x+2]]
			}
		}
	case *image.YCbCr:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			o := m.PixOffset(b.Min.X, y)
			for x := b.Min.X; x < b.Max.X; x++ {
				c := s.COffset(x, y)
				r, g, bb := YCbCrToRGB(s.Y[s.YOffset(x, y)], s.Cb[c], s.Cr[c])
				i := o + 3*(x-b.Min.X)
				m.Pix[i] = srgbToLinearUnit(t, r)
				m.Pix[i+1] = srgbToLinearUnit(t, g)
				m.Pix[i+2] = srgbToLinearUnit(t, bb)
			}
		}
	default:
		for y := b.Min.Y; y < b.Max.Y; y++ {
			o := m.PixOffset(b.Min.X, y)
			for x := b.Min.X; x < b.Max.X; x++ {
				c := straight(src, x, y)
				i := o + 3*(x-b.Min.X)
				m.Pix[i] = srgbToLinearUnit(t, float64(c.R)/0xffff)
				m.Pix[i+1] = srgbToLinearUnit(t, float64(c.G)/0xffff)
				m.Pix[i+2] = srgbToLinearUnit(t, float64(c.B)/0xffff)
			}
		}
	}
	return m, nil
}

// minNits and maxNits bound the luminance parameters, from darker than
// the white of any display to a thousand times the range of PQ, so that
// the samples converted with them stay finite.
const (
	minNits = 1.0
	maxNits = 1e7
)

// CheckNits returns an error unless the luminance parameter called name
// is in [minNits, maxNits], from 1 to 10^7 cd/m², the range that FromPQ,
// FromHLG, PQ and HLG take.
func CheckNits(name string, v float64) error {
	if !(v >= minNits && v <= maxNits) {
		return fmt.Errorf("hdrcolor: %s %g cd/m² is not in [%g, %g]", name, v, minNits, maxNits)
	}
	return nil
}

// straight returns the colour of the pixel at (x, y) of src without its
// alpha: the stored colour of an *image.NRGBA, *image.NRGBA64 or
// *image.NYCbCrA, whose colour is not premultiplied, and otherwise the
// colour that color.NRGBA64Model divides out of the premultiplied one,
// which a transparent pixel has none of.
func straight(src image.Image, x, y int) color.NRGBA64 {
	switch s := src.(type) {
	case *image.NYCbCrA:
		c := s.NYCbCrAAt(x, y)
		r, g, b, _ := c.YCbCr.RGBA()
		return color.NRGBA64{uint16(r), uint16(g), uint16(b), uint16(c.A) * 0x101}
	case *image.NRGBA:
		c := s.NRGBAAt(x, y)
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case *image.NRGBA64:
		return s.NRGBA64At(x, y)
	case *image.RGBA64:
		// image/png returns 16-bit truecolour without alpha as an
		// opaque *image.RGBA64, whose colour needs no division.
		if c := s.RGBA64At(x, y); c.A == 0xffff {
			return color.NRGBA64(c)
		}
	case *image.Gray16:
		v := s.Gray16At(x, y).Y
		return color.NRGBA64{v, v, v, 0xffff}
	}
	return color.NRGBA64Model.Convert(src.At(x, y)).(color.NRGBA64)
}

// signal returns the samples of the pixel at (x, y) of src as values in
// [0, 1], for the PQ and HLG conversions.
func signal(src image.Image, x, y int) [3]float64 {
	c := straight(src, x, y)
	return [3]float64{float64(c.R) / 0xffff, float64(c.G) / 0xffff, float64(c.B) / 0xffff}
}

// FromPQ converts an image whose samples are a PQ signal, ITU-R BT.2100,
// Table 4, to linear light relative to primaries p, with a sample of 1.0
// at white cd/m², ReferenceWhite being the usual value. white is from 1
// to 10^7. Alpha is dropped.
func FromPQ(src image.Image, p Primaries, white float64) (*Image, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("hdrcolor: empty image")
	}
	if !p.Valid() {
		return nil, fmt.Errorf("hdrcolor: unknown primaries %d", p)
	}
	if err := CheckNits("white", white); err != nil {
		return nil, err
	}
	b := src.Bounds()
	m, err := NewChecked(b, p)
	if err != nil {
		return nil, err
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			e := signal(src, x, y)
			i := m.PixOffset(x, y)
			for c := range 3 {
				m.Pix[i+c] = float32(PQToLuminance(e[c]) / white)
			}
		}
	}
	return m, nil
}

// FromHLG converts an image whose samples are an HLG signal, ITU-R
// BT.2100, Table 5, to linear light relative to primaries p, with a sample
// of 1.0 at white cd/m². The HLG OOTF renders the scene light for a
// display of nominal peak luminance peak, with its luminance taken from
// the primaries p; ReferenceWhite on a 1000 cd/m² display is the usual
// choice, as BT.2408 places it. white and peak are from 1 to 10^7. Alpha
// is dropped.
func FromHLG(src image.Image, p Primaries, white, peak float64) (*Image, error) {
	if src == nil || src.Bounds().Empty() {
		return nil, errors.New("hdrcolor: empty image")
	}
	if !p.Valid() {
		return nil, fmt.Errorf("hdrcolor: unknown primaries %d", p)
	}
	if err := CheckNits("white", white); err != nil {
		return nil, err
	}
	if err := CheckNits("peak", peak); err != nil {
		return nil, err
	}
	lum := p.Luminance()
	b := src.Bounds()
	m, err := NewChecked(b, p)
	if err != nil {
		return nil, err
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			e := signal(src, x, y)
			for c := range 3 {
				e[c] = HLGInverseOETF(e[c])
			}
			fd := hlgOOTF(e, lum, peak)
			i := m.PixOffset(x, y)
			for c := range 3 {
				m.Pix[i+c] = float32(fd[c] / white)
			}
		}
	}
	return m, nil
}

// Transfer names the transfer function of the samples that FromFunc
// converts.
type Transfer uint8

// The transfer functions that FromFunc converts from.
const (
	// Linear samples are linear light already.
	Linear Transfer = iota + 1
	// SRGB is the sRGB transfer function, as FromSRGB decodes it.
	SRGB
	// PQ is the PQ signal of ITU-R BT.2100, Table 4, as FromPQ decodes it.
	PQ
	// HLG is the HLG signal of ITU-R BT.2100, Table 5, as FromHLG decodes
	// it.
	HLG
)

// FromFunc converts the image of bounds r, whose samples rgb returns for
// each pixel, without alpha, as values of which 1.0 is the largest of the
// signal, from transfer function t to linear light relative to primaries
// p, as FromSRGB, FromPQ and FromHLG convert an image.Image: for samples
// that no image/color type holds, such as floating-point ones. Linear and
// sRGB samples are not clamped, so that values below 0 and above 1.0
// survive, sRGB ones decoded by SRGBToLinear, which extends the transfer
// function to them; PQ and HLG signals are clamped to [0, 1], the domain
// of their functions. A NaN sample, and an infinite linear or sRGB one,
// gives a result that is not finite, which the methods of Image then
// reject. white and peak are checked as FromPQ and FromHLG check them,
// whatever t is.
func FromFunc(r image.Rectangle, p Primaries, t Transfer, white, peak float64, rgb func(x, y int) [3]float64) (*Image, error) {
	if r.Empty() {
		return nil, errors.New("hdrcolor: empty image")
	}
	if !p.Valid() {
		return nil, fmt.Errorf("hdrcolor: unknown primaries %d", p)
	}
	if t < Linear || t > HLG {
		return nil, fmt.Errorf("hdrcolor: unknown transfer function %d", t)
	}
	if err := CheckNits("white", white); err != nil {
		return nil, err
	}
	if err := CheckNits("peak", peak); err != nil {
		return nil, err
	}
	m, err := NewChecked(r, p)
	if err != nil {
		return nil, err
	}
	lum := p.Luminance()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		o := m.PixOffset(r.Min.X, y)
		for x := r.Min.X; x < r.Max.X; x++ {
			e := rgb(x, y)
			switch t {
			case SRGB:
				for c := range e {
					e[c] = SRGBToLinear(e[c])
				}
			case PQ:
				for c := range e {
					e[c] = PQToLuminance(e[c]) / white
				}
			case HLG:
				for c := range e {
					e[c] = HLGInverseOETF(e[c])
				}
				e = hlgOOTF(e, lum, peak)
				for c := range e {
					e[c] /= white
				}
			}
			i := o + 3*(x-r.Min.X)
			m.Pix[i], m.Pix[i+1], m.Pix[i+2] = float32(e[0]), float32(e[1]), float32(e[2])
		}
	}
	return m, nil
}

// encode returns an opaque *image.RGBA64 of m's bounds whose samples are
// f of each pixel, quantised to 16 bits, and the number of samples that f
// clipped. It returns an error for a sample that is NaN or infinite, which
// no signal can carry and which clipping would turn into a colour.
func (m *Image) encode(f func(s [3]float64) ([3]float64, int)) (*image.RGBA64, int, error) {
	if err := m.Check(); err != nil {
		return nil, 0, err
	}
	out := image.NewRGBA64(m.Rect)
	clipped := 0
	for y := range m.Rect.Dy() {
		row := m.row(y)
		o := out.PixOffset(m.Rect.Min.X, m.Rect.Min.Y+y)
		for i := 0; i < len(row); i += 3 {
			var s [3]float64
			for c := range 3 {
				s[c] = float64(row[i+c])
				if !Finite(s[c]) {
					return nil, 0, m.notFinite(s[c], i, y)
				}
			}
			e, n := f(s)
			clipped += n
			for c := range 3 {
				v := uint16(min(max(e[c], 0), 1)*0xffff + 0.5)
				out.Pix[o+2*c], out.Pix[o+2*c+1] = uint8(v>>8), uint8(v)
			}
			out.Pix[o+6], out.Pix[o+7] = 0xff, 0xff
			o += 8
		}
	}
	return out, clipped, nil
}

// clip clamps v to [lo, hi] and reports whether it changed it.
func clip(v, lo, hi float64) (float64, int) {
	switch {
	case v < lo:
		return lo, 1
	case v > hi:
		return hi, 1
	}
	return v, 0
}

// SRGB converts m to SDR: each sample is clipped to [0, 1], the range of
// SDR from black to SDR white, and encoded with LinearToSRGB, in m's
// primaries. It returns the image and the number of samples it clipped,
// which is 0 only when m fits SDR exactly. Nothing is tone-mapped: a
// caller that wants to keep the highlights of an HDR rendition calls
// ToneMap first, and one that wants other primaries ConvertPrimaries.
func (m *Image) SRGB() (*image.RGBA64, int, error) {
	return m.encode(func(s [3]float64) ([3]float64, int) {
		n := 0
		for c := range 3 {
			var k int
			s[c], k = clip(s[c], 0, 1)
			n += k
			s[c] = LinearToSRGB(s[c])
		}
		return s, n
	})
}

// PQ converts m to a PQ signal, ITU-R BT.2100, Table 4, in m's primaries,
// with a sample of 1.0 at white cd/m²; ReferenceWhite is the usual value,
// and white is from 1 to 10^7. Samples whose luminance is negative or
// above 10000 cd/m², the range of PQ, are clipped, and their number
// returned. BT.2100 pairs PQ with its own primaries, so a caller
// producing BT.2100 PQ calls ConvertPrimaries first.
func (m *Image) PQ(white float64) (*image.RGBA64, int, error) {
	if err := CheckNits("white", white); err != nil {
		return nil, 0, err
	}
	return m.encode(func(s [3]float64) ([3]float64, int) {
		n := 0
		for c := range 3 {
			var k int
			s[c], k = clip(s[c]*white, 0, pqPeak)
			n += k
			s[c] = LuminanceToPQ(s[c])
		}
		return s, n
	})
}

// HLG converts m to an HLG signal, ITU-R BT.2100, Table 5, in m's
// primaries, with a sample of 1.0 at white cd/m², rendered by the inverse
// of the HLG OOTF for a display of nominal peak luminance peak. Negative
// samples, and scene light above the range of the OETF, are clipped, and
// their number returned. ReferenceWhite on a 1000 cd/m² display is the
// usual choice, as in libultrahdr; white and peak are from 1 to 10^7.
func (m *Image) HLG(white, peak float64) (*image.RGBA64, int, error) {
	if err := CheckNits("white", white); err != nil {
		return nil, 0, err
	}
	if err := CheckNits("peak", peak); err != nil {
		return nil, 0, err
	}
	if err := m.Check(); err != nil {
		return nil, 0, err
	}
	lum := m.Primaries.Luminance()
	return m.encode(func(s [3]float64) ([3]float64, int) {
		var k [3]int
		for c := range 3 {
			s[c], k[c] = clip(s[c], 0, math.Inf(1))
			s[c] *= white
		}
		e := hlgInverseOOTF(s, lum, peak)
		n := 0
		for c := range 3 {
			var kc int
			e[c], kc = clip(e[c], 0, 1)
			n += max(k[c], kc)
			e[c] = HLGOETF(e[c])
		}
		return e, n
	})
}
