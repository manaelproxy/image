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

// Package ycbcr converts between images and the Y′CbCr samples that an
// AV1 frame codes, by the matrix coefficients and range of ITU-T H.273
// (07/2024), Section 8.3, so that the samples mean what the colour
// description of the frame says they mean.
//
// FromImage converts an image.Image to the 8-bit planes that av1.Encode
// takes: 4:2:0 Y′CbCr, or a monochrome plane for a greyscale image, and
// the plane of the alpha auxiliary image (AVIF, Section 4.1) for an
// image that is not opaque.
//
// ToImage converts the other way, the 8-bit and 10-bit 4:2:0 and
// monochrome samples that the AV1 decoding process outputs, with the
// alpha image, straight or premultiplied, to the image types that
// README.md specifies for the AVIF decoder; Describe chooses the colour
// description that applies to them. ToImage keeps the samples as they
// are where the standard library's colour model reads them by the same
// equations, and returns an UnsupportedError for samples it would
// otherwise misread, such as those of an HDR transfer function.
//
// The arithmetic is in integers, and evaluates the equations of H.273
// exactly before rounding them as H.273 does, so the results are the
// same on every platform.
package ycbcr

import (
	"image"
	"image/color"
	"math"
)

// UnsupportedError reports a conversion that the package does not do.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "ycbcr: unsupported feature: " + string(e) }

// Values of MatrixCoefficients, H.273 Table 4, that the package converts
// with.
const (
	BT709     = 1 // Rec. ITU-R BT.709
	BT470BG   = 5 // Rec. ITU-R BT.601 625, functionally the same as BT601
	BT601     = 6 // Rec. ITU-R BT.601 525
	BT2020NCL = 9 // Rec. ITU-R BT.2020 non-constant luminance
)

// Format is how samples represent colour: the MatrixCoefficients and
// VideoFullRangeFlag of H.273, Section 8.3, which an AV1 sequence header
// codes as matrix_coefficients and color_range.
type Format struct {
	MatrixCoefficients uint8
	FullRange          bool
}

// MaxSize is the largest width and height that FromImage converts, that
// of an AV1 frame that av1.Encode encodes.
const MaxSize = 1 << 16

// kDen is the denominator of the constants KR and KB, which Table 4 gives
// to at most four decimal places.
const kDen = 10000

// coefficients returns KR and KB of H.273 Table 4 for mc, in units of
// 1/kDen, and whether the package converts with mc.
func coefficients(mc uint8) (kr, kb int64, ok bool) {
	switch mc {
	case BT709:
		return 2126, 722, true // KR = 0.2126, KB = 0.0722
	case BT470BG, BT601:
		return 2990, 1140, true // KR = 0.299, KB = 0.114
	case BT2020NCL:
		return 2627, 593, true // KR = 0.2627, KB = 0.0593
	}
	return 0, 0, false
}

// FromImage converts m to 8-bit samples of format f, for av1.Encode. It
// returns an *image.Gray of luma samples if m's colour model is
// color.GrayModel or color.Gray16Model, and otherwise an *image.YCbCr
// with 4:2:0 subsampling. alpha is the plane of the alpha auxiliary
// image, or nil when m is opaque.
//
// The equations are those that H.273, Section 8.3, gives for these
// MatrixCoefficients: E′Y, E′PB and E′PR by equations 45 to 47, with KR
// and KB from Table 4, quantized by equations 30 to 32 in the
// limited range and 36 to 38 in the full range, with BitDepthY and
// BitDepthC 8. E′R, E′G and E′B are m's colour values, from 0 to 1, as
// they are: m is taken to be coded with the colour primaries and the
// transfer characteristics that the caller describes the samples with,
// and no other colour is converted. A chroma sample is the average of
// E′PB or E′PR over the two by two luma samples it covers, or over
// those of them that the image has at an odd width or height, before it
// is quantized. It is thus centred between them, which H.273, Section
// 8.7, calls Chroma420SampleLocType 1, and which an AV1 sequence header
// cannot code more precisely than CSP_UNKNOWN.
//
// alpha holds m's alpha rounded to 8 bits, in the full range that AVIF
// Section 4.1 requires of an alpha image, and the colour planes hold
// straight colour, not multiplied by alpha, since the file is written
// without a 'prem' reference. The colour of a premultiplied type such
// as *image.RGBA is divided by alpha as color.NRGBA64Model divides it,
// and that of a fully transparent pixel is black; the colour of
// *image.NRGBA and *image.NRGBA64 is read as it is stored. An image
// whose alpha is the maximum everywhere has no alpha image.
//
// An *image.YCbCr with 4:2:0 subsampling whose bounds start at even
// coordinates, converted to a full-range BT470BG or BT601 format, is
// returned as it is, since image/color defines its samples by those
// equations; so is an *image.Gray converted to the full range, and the
// colour planes and alpha of an *image.NYCbCrA by the same rule. The
// returned images then share m's pixels, and have m's bounds; otherwise
// their bounds are at the origin.
//
// FromImage returns an UnsupportedError for a nil image, for a format
// whose matrix coefficients are not BT709, BT470BG, BT601 or
// BT2020NCL, and for an image wider or higher than MaxSize or larger
// than an int can count the samples of.
func FromImage(m image.Image, f Format) (img image.Image, alpha *image.Gray, err error) {
	if m == nil {
		return nil, nil, UnsupportedError("nil image")
	}
	kr, kb, ok := coefficients(f.MatrixCoefficients)
	if !ok {
		return nil, nil, UnsupportedError("matrix coefficients")
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > MaxSize || h > MaxSize || uint64(w)*uint64(h) > math.MaxInt/2 {
		return nil, nil, UnsupportedError("image size")
	}
	jfif := f.FullRange && (f.MatrixCoefficients == BT470BG || f.MatrixCoefficients == BT601)
	even := b.Min.X%2 == 0 && b.Min.Y%2 == 0
	switch m := m.(type) {
	case *image.YCbCr:
		if jfif && even && m.SubsampleRatio == image.YCbCrSubsampleRatio420 {
			return m, nil, nil
		}
	case *image.NYCbCrA:
		if jfif && even && m.SubsampleRatio == image.YCbCrSubsampleRatio420 {
			if m.Opaque() {
				return &m.YCbCr, nil, nil
			}
			a := &image.Gray{Pix: m.A[m.AOffset(b.Min.X, b.Min.Y):], Stride: m.AStride, Rect: b}
			return &m.YCbCr, a, nil
		}
	case *image.Gray:
		if f.FullRange {
			return m, nil, nil
		}
	}
	c := converter{kr: kr, kg: kDen - kr - kb, kb: kb, full: f.FullRange}
	px := straight(m)
	if model := m.ColorModel(); model == color.GrayModel || model == color.Gray16Model {
		out := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			row := out.Pix[y*out.Stride : y*out.Stride+w]
			for x := range row {
				v, _, _, _ := px(b.Min.X+x, b.Min.Y+y)
				row[x] = c.luma(kDen * int64(v))
			}
		}
		return out, nil, nil
	}
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	if o, ok := m.(interface{ Opaque() bool }); !ok || !o.Opaque() {
		alpha = image.NewGray(image.Rect(0, 0, w, h))
	}
	cw := (w + 1) / 2
	sb, sr, n := make([]int64, cw), make([]int64, cw), make([]int64, cw)
	translucent := false
	for cy := range (h + 1) / 2 {
		clear(sb)
		clear(sr)
		clear(n)
		for y := 2 * cy; y < min(2*cy+2, h); y++ {
			yRow := out.Y[y*out.YStride : y*out.YStride+w]
			for x := range yRow {
				r, g, bl, a := px(b.Min.X+x, b.Min.Y+y)
				ny := c.kr*int64(r) + c.kg*int64(g) + c.kb*int64(bl)
				yRow[x] = c.luma(ny)
				// E′B − E′Y and E′R − E′Y of equations 46 and 47, in
				// units of 1/(kDen × 0xffff).
				sb[x/2] += kDen*int64(bl) - ny
				sr[x/2] += kDen*int64(r) - ny
				n[x/2]++
				if alpha != nil {
					a8 := uint8((a*0xff + 0x7fff) / 0xffff)
					alpha.Pix[y*alpha.Stride+x] = a8
					translucent = translucent || a8 != 0xff
				}
			}
		}
		cb, cr := out.Cb[cy*out.CStride:], out.Cr[cy*out.CStride:]
		for cx := range cw {
			cb[cx] = c.chroma(sb[cx], n[cx], c.kb)
			cr[cx] = c.chroma(sr[cx], n[cx], c.kr)
		}
	}
	if !translucent {
		alpha = nil
	}
	return out, alpha, nil
}

// converter quantizes E′Y, E′PB and E′PR with the constants of one
// format.
type converter struct {
	kr, kg, kb int64 // KR, 1 − KR − KB and KB, in units of 1/kDen.
	full       bool
}

// unit is the denominator of E′Y for colour values from 0 to 0xffff and
// constants in units of 1/kDen.
const unit = kDen * 0xffff

// luma returns Y for E′Y = ny / unit by equation 36, or 30 in the
// limited range. ny is from 0 to unit, so Y needs no clipping, and the
// argument of Round is not negative, where Round(x) of H.273, Section
// 5.4, is Floor(x + 0.5).
func (c *converter) luma(ny int64) uint8 {
	if c.full {
		return uint8(roundDiv(255*ny, unit))
	}
	return uint8(roundDiv(219*ny+16*unit, unit))
}

// chroma returns Cb for E′PB, or Cr for E′PR, by equation 37 or 38, or
// 31 or 32 in the limited range, where the colour difference is the
// average of n differences of E′B − E′Y, or E′R − E′Y, whose sum is
// sum / unit, and k is KB, or KR. Equations 46 and 47 divide each by
// 2 × (1 − k), so E′P is sum / (n × 2 × (kDen − k) × 0xffff), from −0.5
// to 0.5. The argument of Round is thus not negative, and Clip1C clips
// only the 256 that 255 × 0.5 + 128 rounds to in the full range.
func (c *converter) chroma(sum, n, k int64) uint8 {
	d := n * 2 * (kDen - k) * 0xffff
	if c.full {
		return uint8(min(roundDiv(255*sum+128*d, d), 255))
	}
	return uint8(roundDiv(224*sum+128*d, d))
}

// roundDiv returns Round(p / q) for p >= 0 and q > 0.
func roundDiv(p, q int64) int64 { return (2*p + q) / (2 * q) }

// straight returns a function that reads the straight colour and alpha
// of m at (x, y), each from 0 to 0xffff.
func straight(m image.Image) func(x, y int) (r, g, b, a uint32) {
	switch m := m.(type) {
	case *image.NRGBA:
		return func(x, y int) (r, g, b, a uint32) {
			i := m.PixOffset(x, y)
			s := m.Pix[i : i+4 : i+4]
			return uint32(s[0]) * 0x101, uint32(s[1]) * 0x101, uint32(s[2]) * 0x101, uint32(s[3]) * 0x101
		}
	case *image.NRGBA64:
		return func(x, y int) (r, g, b, a uint32) {
			c := m.NRGBA64At(x, y)
			return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
		}
	case image.RGBA64Image:
		return func(x, y int) (r, g, b, a uint32) {
			c := m.RGBA64At(x, y)
			return unpremultiply(uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A))
		}
	}
	return func(x, y int) (r, g, b, a uint32) {
		return unpremultiply(m.At(x, y).RGBA())
	}
}

// unpremultiply divides premultiplied colour by alpha as
// color.NRGBA64Model does.
func unpremultiply(r, g, b, a uint32) (uint32, uint32, uint32, uint32) {
	switch a {
	case 0xffff:
		return r, g, b, a
	case 0:
		return 0, 0, 0, 0
	}
	return r * 0xffff / a, g * 0xffff / a, b * 0xffff / a, a
}
