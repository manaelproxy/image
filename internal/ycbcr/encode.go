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

package ycbcr

import (
	"image"
	"image/color"
	"math"
)

// Format is how samples represent colour: the MatrixCoefficients and
// VideoFullRangeFlag of H.273, Section 8.3, which an AV1 sequence header
// codes as matrix_coefficients and color_range.
type Format struct {
	MatrixCoefficients uint8
	FullRange          bool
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
	c, err := newConverter(m, f, 8)
	if err != nil {
		return nil, nil, err
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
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
	if gray(m) {
		out := image.NewGray(image.Rect(0, 0, w, h))
		convertGray(&c, m, plane[uint8]{out.Pix, out.Stride})
		return out, nil, nil
	}
	out := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	var a plane[uint8]
	if !opaque(m) {
		alpha = image.NewGray(image.Rect(0, 0, w, h))
		a = plane[uint8]{alpha.Pix, alpha.Stride}
	}
	if !convertColor(&c, m, plane[uint8]{out.Y, out.YStride}, plane[uint8]{out.Cb, out.CStride}, plane[uint8]{out.Cr, out.CStride}, a) {
		alpha = nil
	}
	return out, alpha, nil
}

// ToPlanes converts m to samples of format f of bitDepth bits, 8 or 10,
// for av1.EncodePlanes, by the equations that FromImage converts with,
// at that bit depth: BitDepthY and BitDepthC are bitDepth, and each
// sample is rounded once, from m's colour values, which are 16 bits in
// image/color, to bitDepth bits. p holds the luma plane of a monochrome
// frame if m's colour model is color.GrayModel or color.Gray16Model, and
// otherwise 4:2:0 planes. alpha holds the plane of the alpha auxiliary
// image, monochrome and of bitDepth bits, in which m's alpha is rounded
// to bitDepth bits, or is nil when m is opaque, as in FromImage. The
// planes are new, never m's pixels, with strides of their width.
//
// ToPlanes returns an UnsupportedError for a bit depth other than 8 or
// 10, and for what FromImage returns one for.
func ToPlanes(m image.Image, f Format, bitDepth int) (p, alpha *Planes, err error) {
	if bitDepth != 8 && bitDepth != 10 {
		return nil, nil, UnsupportedError("bit depth")
	}
	c, err := newConverter(m, f, bitDepth)
	if err != nil {
		return nil, nil, err
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	mono := gray(m)
	p = makePlanes(w, h, bitDepth, mono)
	if mono {
		convertGray(&c, m, plane[uint16]{p.Y, p.YStride})
		return p, nil, nil
	}
	var a plane[uint16]
	if !opaque(m) {
		alpha = makePlanes(w, h, bitDepth, true)
		a = plane[uint16]{alpha.Y, alpha.YStride}
	}
	if !convertColor(&c, m, plane[uint16]{p.Y, p.YStride}, plane[uint16]{p.Cb, p.CStride}, plane[uint16]{p.Cr, p.CStride}, a) {
		alpha = nil
	}
	return p, alpha, nil
}

// makePlanes returns zeroed planes of w × h samples of bitDepth bits,
// 4:2:0 or monochrome, with strides of their width.
func makePlanes(w, h, bitDepth int, mono bool) *Planes {
	p := &Planes{Width: w, Height: h, BitDepth: bitDepth, Monochrome: mono, SubsamplingX: true, SubsamplingY: true,
		Y: make([]uint16, w*h), YStride: w}
	if !mono {
		cw, ch := (w+1)/2, (h+1)/2
		p.Cb, p.Cr, p.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
	}
	return p
}

// gray reports whether m is converted to a monochrome frame, as an
// image of a greyscale colour model is.
func gray(m image.Image) bool {
	model := m.ColorModel()
	return model == color.GrayModel || model == color.Gray16Model
}

// opaque reports whether m says that it is opaque, so that it needs no
// alpha plane. An image that cannot say gets one, which convertColor
// drops if every alpha sample is the maximum.
func opaque(m image.Image) bool {
	o, ok := m.(interface{ Opaque() bool })
	return ok && o.Opaque()
}

// sample is the type of the samples that a conversion writes: uint8
// for FromImage, and uint16 for ToPlanes.
type sample interface{ ~uint8 | ~uint16 }

// plane is a plane of samples that a conversion writes, whose row y
// starts at pix[y*stride]. A plane with nil pix is absent.
type plane[T sample] struct {
	pix    []T
	stride int
}

// convertGray writes the luma samples of m to y, by equation 36, or 30
// in the limited range, alone: E′R, E′G and E′B of a grey image are
// equal, so E′Y is any of them.
func convertGray[T sample](c *converter, m image.Image, y plane[T]) {
	b := m.Bounds()
	w := b.Dx()
	px := straight(m)
	for j := range b.Dy() {
		row := y.pix[j*y.stride : j*y.stride+w]
		for x := range row {
			v, _, _, _ := px(b.Min.X+x, b.Min.Y+j)
			row[x] = T(c.luma(kDen * int64(v)))
		}
	}
}

// convertColor writes the 4:2:0 samples of m to luma, cb and cr, and its
// alpha to alpha, unless alpha is absent. It reports whether any alpha
// sample it wrote is below the maximum.
func convertColor[T sample](c *converter, m image.Image, luma, cb, cr, alpha plane[T]) (translucent bool) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	px := straight(m)
	cw := (w + 1) / 2
	sb, sr, n := make([]int64, cw), make([]int64, cw), make([]int64, cw)
	for cy := range (h + 1) / 2 {
		clear(sb)
		clear(sr)
		clear(n)
		for y := 2 * cy; y < min(2*cy+2, h); y++ {
			yRow := luma.pix[y*luma.stride : y*luma.stride+w]
			for x := range yRow {
				r, g, bl, a := px(b.Min.X+x, b.Min.Y+y)
				ny := c.kr*int64(r) + c.kg*int64(g) + c.kb*int64(bl)
				yRow[x] = T(c.luma(ny))
				// E′B − E′Y and E′R − E′Y of equations 46 and 47, in
				// units of 1/(kDen × 0xffff).
				sb[x/2] += kDen*int64(bl) - ny
				sr[x/2] += kDen*int64(r) - ny
				n[x/2]++
				if alpha.pix != nil {
					v := c.alpha(a)
					alpha.pix[y*alpha.stride+x] = T(v)
					translucent = translucent || v != c.maxSample
				}
			}
		}
		cbRow, crRow := cb.pix[cy*cb.stride:], cr.pix[cy*cr.stride:]
		for cx := range cw {
			cbRow[cx] = T(c.chroma(sb[cx], n[cx], c.kb))
			crRow[cx] = T(c.chroma(sr[cx], n[cx], c.kr))
		}
	}
	return translucent
}

// converter quantizes E′Y, E′PB and E′PR with the constants of one
// format at one bit depth.
type converter struct {
	kr, kg, kb int64 // KR, 1 − KR − KB and KB, in units of 1/kDen.
	full       bool
	maxSample  int64 // 2^n − 1, the largest sample of n bits.
	scale      int64 // 2^(n − 8), which scales the limited range.
}

// newConverter checks m and f as FromImage documents and returns the
// converter of f at bitDepth bits.
func newConverter(m image.Image, f Format, bitDepth int) (converter, error) {
	if m == nil {
		return converter{}, UnsupportedError("nil image")
	}
	kr, kb, ok := coefficients(f.MatrixCoefficients)
	if !ok {
		return converter{}, UnsupportedError("matrix coefficients")
	}
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > MaxSize || h > MaxSize || uint64(w)*uint64(h) > math.MaxInt/2 {
		return converter{}, UnsupportedError("image size")
	}
	return converter{
		kr: kr, kg: kDen - kr - kb, kb: kb, full: f.FullRange,
		maxSample: 1<<bitDepth - 1, scale: 1 << (bitDepth - 8),
	}, nil
}

// unit is the denominator of E′Y for colour values from 0 to 0xffff and
// constants in units of 1/kDen.
const unit = kDen * 0xffff

// luma returns Y for E′Y = ny / unit by equation 36, or 30 in the
// limited range. ny is from 0 to unit, so Y needs no clipping, and the
// argument of Round is not negative, where Round(x) of H.273, Section
// 5.4, is Floor(x + 0.5).
func (c *converter) luma(ny int64) int64 {
	if c.full {
		return roundDiv(c.maxSample*ny, unit)
	}
	return roundDiv(c.scale*(219*ny+16*unit), unit)
}

// chroma returns Cb for E′PB, or Cr for E′PR, by equation 37 or 38, or
// 31 or 32 in the limited range, where the colour difference is the
// average of n differences of E′B − E′Y, or E′R − E′Y, whose sum is
// sum / unit, and k is KB, or KR. Equations 46 and 47 divide each by
// 2 × (1 − k), so E′P is sum / (n × 2 × (kDen − k) × 0xffff), from −0.5
// to 0.5. The argument of Round is thus not negative, and Clip1C clips
// only the 2^n that (2^n − 1) × 0.5 + 2^(n − 1) rounds to in the full
// range.
func (c *converter) chroma(sum, n, k int64) int64 {
	d := n * 2 * (kDen - k) * 0xffff
	if c.full {
		return min(roundDiv(c.maxSample*sum+(c.maxSample+1)/2*d, d), c.maxSample)
	}
	return roundDiv(c.scale*(224*sum+128*d), d)
}

// alpha returns the alpha a, from 0 to 0xffff, rounded to an alpha
// sample in the full range.
func (c *converter) alpha(a uint32) int64 {
	return (int64(a)*c.maxSample + 0x7fff) / 0xffff
}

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
