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
	"errors"
	"image"
	"image/color"
	"math"
)

// Values of MatrixCoefficients, H.273 Table 4, that ToImage reads
// besides those that FromImage converts with.
const (
	// Identity is MC_IDENTITY, the identity matrix, by which the three
	// planes hold G, B and R (equations 48 to 50). The AV1 specification
	// (Section 6.4.2) allows it only for 4:4:4 samples.
	Identity = 0
	// Unspecified is MC_UNSPECIFIED, which ToImage reads as BT601.
	Unspecified = 2
)

// Values of TransferCharacteristics, H.273 Table 3, that ToImage does
// not convert from, and ToHDRImage does.
const (
	PQ  = 16 // SMPTE ST 2084, TC_SMPTE2084 in AV1
	HLG = 18 // ARIB STD-B67, TC_HLG in AV1
)

// Description is a colour description: the code points of H.273,
// Section 8, for the colour primaries, the transfer characteristics and
// the matrix coefficients, and the VideoFullRangeFlag. An AV1 sequence
// header codes it in color_config (AV1 specification, Section 5.5.2) as
// color_primaries, transfer_characteristics, matrix_coefficients and
// color_range, and a 'colr' box of colour_type 'nclx' as
// colour_primaries, transfer_characteristics, matrix_coefficients and
// full_range_flag. The code points of a 'colr' box are 16 bits, and
// those of a sequence header 8.
type Description struct {
	ColourPrimaries         uint16
	TransferCharacteristics uint16
	MatrixCoefficients      uint16
	FullRange               bool
}

// Describe returns the colour description that applies to the samples
// of an AVIF image item: colr, the 'nclx' colour information of the
// item, if it has one, and otherwise seq, the description in the
// sequence header of its AV1 data.
//
// The AVIF specification (v1.2.0, Sections 2.2.1 and 9.1.2) requires the
// 'av1C' property to match the sequence header but says nothing of how
// 'colr' relates to it, so the two may disagree. 'colr' is taken to win
// because it is the property of the item that describes its colour,
// which a file can change without changing the AV1 data, and because
// avifdec reads files the same way, as the interop tests check. When
// the item has no 'nclx' information, the sequence header applies: its
// color_range is coded whether a colour description is present or not,
// and its code points are then CP_UNSPECIFIED, TC_UNSPECIFIED and
// MC_UNSPECIFIED, the last of which ToImage reads as BT601, as
// image/color reads the samples of an *image.YCbCr and avifdec reads
// them too.
func Describe(seq Description, colr *Description) Description {
	if colr != nil {
		return *colr
	}
	return seq
}

// Planes are the decoded samples of an AV1 frame, as the decoding
// process outputs them (AV1 specification, Section 7.18): the luma
// plane, of Width by Height samples, and for a frame that is not
// monochrome the two chroma planes, each sample of which covers two
// luma samples in each direction that is subsampled: both for 4:2:0
// and monochrome frames, x alone for 4:2:2, and neither for 4:4:4. Sample (x, y) of the
// luma plane is Y[y*YStride+x], and of a chroma plane Cb[y*CStride+x]
// and Cr[y*CStride+x].
type Planes struct {
	Width, Height              int
	BitDepth                   int // 8, 10 or 12.
	Monochrome                 bool
	SubsamplingX, SubsamplingY bool
	Y, Cb, Cr                  []uint16
	YStride, CStride           int
}

// checkFormat reports planes whose dimensions or layout ToImage does
// not convert, without reading their samples.
func (p *Planes) checkFormat(what string) error {
	if p.Width <= 0 || p.Height <= 0 || p.Width > MaxSize || p.Height > MaxSize {
		return UnsupportedError(what + " size")
	}
	switch p.BitDepth {
	case 8, 10, 12:
	default:
		return errBadPlanes
	}
	// The AV1 decoding process outputs no other layout: color_config()
	// (Section 5.5.2) sets subsampling_y only with subsampling_x, and
	// both for a monochrome frame.
	if !p.SubsamplingX && p.SubsamplingY || p.Monochrome && !p.SubsamplingX {
		return errBadPlanes
	}
	return nil
}

// chromaSize returns the width and height of the chroma planes of p.
func (p *Planes) chromaSize() (w, h int) {
	w, h = p.Width, p.Height
	if p.SubsamplingX {
		w = (w + 1) / 2
	}
	if p.SubsamplingY {
		h = (h + 1) / 2
	}
	return w, h
}

// checkSamples reports planes that are smaller than their dimensions
// say.
func (p *Planes) checkSamples() error {
	if !planeFits(p.Y, p.YStride, p.Width, p.Height) {
		return errBadPlanes
	}
	if !p.Monochrome {
		cw, ch := p.chromaSize()
		if !planeFits(p.Cb, p.CStride, cw, ch) || !planeFits(p.Cr, p.CStride, cw, ch) {
			return errBadPlanes
		}
	}
	return nil
}

// errBadPlanes reports planes that do not hold the samples that their
// fields describe, which the decoder never outputs.
var errBadPlanes = errors.New("ycbcr: planes do not match their dimensions")

// planeFits reports whether s holds h rows of w samples, stride apart.
func planeFits(s []uint16, stride, w, h int) bool {
	return len(s) >= w && stride >= w && h-1 <= (len(s)-w)/stride
}

// ToImage converts the decoded samples p of an AVIF image item, with
// the colour description d that Describe returns for it, to an image
// whose bounds are at the origin. alpha holds the samples of the item's
// alpha auxiliary image (AVIF, Section 4.1), or is nil if it has none,
// and premultiplied reports a 'prem' reference from the item to it
// (AVIF, Section 9.1.2): the colour values were multiplied by alpha
// before they were converted to Y′CbCr.
//
// The image is of the type that avif.Decode documents, which keeps the
// samples as they are only where the standard library's colour model
// reads them by the equations d says they were made with:
//
//   - 8-bit monochrome without alpha: an *image.Gray, holding the
//     samples as they are in the full range.
//   - 8-bit 4:2:0, 4:2:2 or 4:4:4 without alpha, or with straight alpha:
//     an *image.YCbCr, or an *image.NYCbCrA, of the same subsampling
//     ratio, holding the samples as they are when d is BT470BG, BT601 or
//     Unspecified in the full range, which image/color converts by the
//     same equations.
//   - 10-bit or 12-bit monochrome without alpha: an *image.Gray16.
//   - Otherwise, with no alpha or straight alpha, an *image.NRGBA, or an
//     *image.NRGBA64 for 10-bit and 12-bit samples; with premultiplied
//     alpha, an *image.RGBA, or an *image.RGBA64, whose colour values are
//     already multiplied by alpha, as those types hold them.
//
// The conversion is the inverse of the quantization of H.273, Section
// 8.3, by equation 36 to 38, or 30 to 32 in the limited range, with
// BitDepthY and BitDepthC p.BitDepth, giving E′Y, E′PB and E′PR, and
// then of equations 45 to 47, with KR and KB from Table 4, giving E′R,
// E′G and E′B. With the identity matrix, MC_IDENTITY, the planes hold
// G, B and R (equations 48 to 50), each of which is quantized as luma
// is, by equations 27 to 29, or 33 to 35 in the full range, and is
// converted back to E′G, E′B and E′R by the inverse of equation 30 or
// 36. Each is clipped to the range from 0 to 1 and rounded to
// the bit depth of the image, 8 or 16 bits, by Round of Section 5.4 and
// with the arithmetic in integers, so the result is the same on every
// platform. A monochrome plane is E′Y, which equations 45 to 47 make
// grey: E′R, E′G and E′B are all E′Y when both colour differences are
// 0. Each luma sample takes the chroma sample that covers it, which
// for an odd width or height is the last chroma sample, as image/color
// reads an *image.YCbCr; the chroma sample position that the sequence
// header may code is not used to interpolate.
//
// The primaries and transfer characteristics of d are not converted:
// the image holds the values as they are coded, for the caller to
// interpret, as for an image/png image without colour metadata.
//
// alpha must be a monochrome image of the size and bit depth of p, with
// full-range samples, as AVIF Section 4.1 requires of the alpha image
// (whose sequence header has color_range 1, which the caller checks).
// The alpha of the image is those samples, rounded to the bit depth of
// the image. With premultiplied alpha, a colour value that exceeds alpha
// after the conversion, as lossy coding can make it, is lowered to it,
// so that the image is a valid premultiplied image.
//
// ToImage returns an UnsupportedError for what it does not convert:
// the transfer characteristics PQ and HLG, which ToHDRImage converts,
// matrix coefficients other than BT709, BT470BG, BT601, BT2020NCL,
// Unspecified and Identity, such as YCgCo, ICtCp and the constant
// luminance matrices, Identity for subsampled chroma, which a 'colr'
// property can claim for 4:2:0 samples although the AV1 specification
// allows it only for 4:4:4, an alpha image of another size or bit
// depth, and an image larger than an int can count the bytes of.
func ToImage(p *Planes, d Description, alpha *Planes, premultiplied bool) (image.Image, error) {
	if err := checkTransfer(d); err != nil {
		return nil, err
	}
	return ToHDRImage(p, d, alpha, premultiplied)
}

// ToHDRImage converts p as ToImage does, and to the same image, but for
// any transfer characteristics, PQ and HLG among them: the image holds
// the non-linear signal E′R, E′G and E′B, or E′Y, as ToImage does for
// SDR, which a caller that knows the transfer characteristics converts
// to light. It returns the errors of ToImage but for the transfer
// characteristics.
func ToHDRImage(p *Planes, d Description, alpha *Planes, premultiplied bool) (image.Image, error) {
	k, c, err := plan(p, d, alpha, premultiplied)
	if err != nil {
		return nil, err
	}
	if err := p.checkSamples(); err != nil {
		return nil, err
	}
	if alpha != nil {
		if err := alpha.checkSamples(); err != nil {
			return nil, err
		}
	}
	w, h := p.Width, p.Height
	switch k {
	case kindGray:
		return c.gray(p), nil
	case kindGray16:
		return c.gray16(p), nil
	case kindYCbCr:
		return toYCbCr(p), nil
	case kindNYCbCrA:
		a := &image.NYCbCrA{YCbCr: *toYCbCr(p), A: make([]uint8, w*h), AStride: w}
		for y := range h {
			for x, v := range alpha.Y[y*alpha.YStride : y*alpha.YStride+w] {
				a.A[y*w+x] = uint8(min(v, 0xff))
			}
		}
		return a, nil
	}
	return c.rgb(p, alpha, k == kindRGBA || k == kindRGBA64), nil
}

// ColorModel returns the colour model of the image that ToImage returns
// for planes of the format of p, with the colour description d, alpha
// planes of the format of alpha, or none if it is nil, and
// premultiplied, and the error that ToImage returns for what it does
// not convert. It reads only the fields of p and alpha other than their
// samples, which may be nil, so that a caller learns the type of the
// image, or that it cannot be converted, before decoding the samples.
func ColorModel(p *Planes, d Description, alpha *Planes, premultiplied bool) (color.Model, error) {
	if err := checkTransfer(d); err != nil {
		return nil, err
	}
	return HDRColorModel(p, d, alpha, premultiplied)
}

// HDRColorModel returns the colour model of the image that ToHDRImage
// returns, as ColorModel does for ToImage, and the errors of ToHDRImage.
func HDRColorModel(p *Planes, d Description, alpha *Planes, premultiplied bool) (color.Model, error) {
	k, _, err := plan(p, d, alpha, premultiplied)
	if err != nil {
		return nil, err
	}
	return k.model(), nil
}

// kind is the type of image that ToImage returns.
type kind int

const (
	kindGray kind = iota
	kindGray16
	kindYCbCr
	kindNYCbCrA
	kindNRGBA
	kindNRGBA64
	kindRGBA
	kindRGBA64
)

// model returns the colour model of the images of kind k.
func (k kind) model() color.Model {
	return [...]color.Model{
		kindGray: color.GrayModel, kindGray16: color.Gray16Model,
		kindYCbCr: color.YCbCrModel, kindNYCbCrA: color.NYCbCrAModel,
		kindNRGBA: color.NRGBAModel, kindNRGBA64: color.NRGBA64Model,
		kindRGBA: color.RGBAModel, kindRGBA64: color.RGBA64Model,
	}[k]
}

// checkTransfer returns the UnsupportedError of ToImage for the transfer
// characteristics of d that it does not convert from: PQ and HLG, whose
// signal would be read as SDR.
func checkTransfer(d Description) error {
	switch d.TransferCharacteristics {
	case PQ:
		return UnsupportedError("PQ transfer characteristics")
	case HLG:
		return UnsupportedError("HLG transfer characteristics")
	}
	return nil
}

// plan checks the format of p and alpha and the colour description d as
// ToHDRImage does, without reading the samples, and returns the kind of
// image that ToHDRImage converts them to with the inverse that it
// converts with.
func plan(p *Planes, d Description, alpha *Planes, premultiplied bool) (kind, *inverse, error) {
	if err := p.checkFormat("image"); err != nil {
		return 0, nil, err
	}
	mc := d.MatrixCoefficients
	if mc == Unspecified {
		mc = BT601
	}
	identity := mc == Identity && !p.Monochrome
	var kr, kb int64
	switch {
	case identity && (p.SubsamplingX || p.SubsamplingY):
		return 0, nil, UnsupportedError("identity matrix coefficients with subsampled chroma")
	case identity:
	default:
		var ok bool
		if mc <= math.MaxUint8 {
			kr, kb, ok = coefficients(uint8(mc))
		}
		if !ok {
			return 0, nil, UnsupportedError("matrix coefficients")
		}
	}
	if alpha != nil {
		if err := alpha.checkFormat("alpha image"); err != nil {
			return 0, nil, err
		}
		if alpha.Width != p.Width || alpha.Height != p.Height {
			return 0, nil, UnsupportedError("alpha image of another size")
		}
		if alpha.BitDepth != p.BitDepth {
			return 0, nil, UnsupportedError("alpha image of another bit depth")
		}
	}
	premultiplied = premultiplied && alpha != nil
	if uint64(p.Width)*uint64(p.Height) > math.MaxInt/8 {
		return 0, nil, UnsupportedError("image size")
	}
	c := newInverse(p.BitDepth, kr, kb, d.FullRange)
	c.identity = identity
	jfif := d.FullRange && mc != BT709 && mc != BT2020NCL && !identity
	wide := p.BitDepth > 8
	switch {
	case p.Monochrome && alpha == nil && wide:
		return kindGray16, c, nil
	case p.Monochrome && alpha == nil:
		return kindGray, c, nil
	case !wide && !premultiplied && !p.Monochrome && jfif && alpha == nil:
		return kindYCbCr, c, nil
	case !wide && !premultiplied && !p.Monochrome && jfif:
		return kindNYCbCrA, c, nil
	case wide && premultiplied:
		return kindRGBA64, c, nil
	case wide:
		return kindNRGBA64, c, nil
	case premultiplied:
		return kindRGBA, c, nil
	}
	return kindNRGBA, c, nil
}

// toYCbCr copies 8-bit 4:2:0, 4:2:2 or 4:4:4 planes to an *image.YCbCr
// of the same subsampling ratio.
func toYCbCr(p *Planes) *image.YCbCr {
	w, h := p.Width, p.Height
	ratio := image.YCbCrSubsampleRatio444
	switch {
	case p.SubsamplingY:
		ratio = image.YCbCrSubsampleRatio420
	case p.SubsamplingX:
		ratio = image.YCbCrSubsampleRatio422
	}
	m := image.NewYCbCr(image.Rect(0, 0, w, h), ratio)
	copy8(m.Y, m.YStride, p.Y, p.YStride, w, h)
	cw, ch := p.chromaSize()
	copy8(m.Cb, m.CStride, p.Cb, p.CStride, cw, ch)
	copy8(m.Cr, m.CStride, p.Cr, p.CStride, cw, ch)
	return m
}

func copy8(dst []uint8, dstStride int, src []uint16, srcStride, w, h int) {
	for y := range h {
		row := dst[y*dstStride : y*dstStride+w]
		for x, v := range src[y*srcStride : y*srcStride+w] {
			row[x] = uint8(min(v, 0xff))
		}
	}
}

// inverse converts samples of one bit depth, matrix and range back to
// colour values. With L the least common multiple of the luma and
// chroma scales, E′Y is ny / L and E′PB and E′PR are npb / L and npr /
// L, and the colour values are numerators over den = L × kDen × KG.
type inverse struct {
	yOff, cOff int64 // The luma and chroma offsets.
	ySc        int64 // The luma scale.
	yMul, cMul int64 // L divided by the luma and chroma scales.
	kr, kg, kb int64 // KR, 1 − KR − KB and KB, in units of 1/kDen.
	den        int64
	maxSample  int64 // 2^n − 1, which every sample is taken to be at most.
	// identity is set for the identity matrix, by which each plane is
	// one colour component quantized as luma, and kr, kb, kg and den
	// are unused.
	identity bool
}

// newInverse returns the inverse of the quantization of H.273, Section
// 8.3, for samples of bitDepth bits: Y = (2^n − 1) × E′Y and Cb =
// (2^n − 1) × E′PB + 2^(n−1) in the full range (equations 36 and 37),
// and Y = (219 × E′Y + 16) × 2^(n−8) and Cb = (224 × E′PB + 128) ×
// 2^(n−8) in the limited range (equations 30 and 31), Cr as Cb.
func newInverse(bitDepth int, kr, kb int64, full bool) *inverse {
	s := int64(1) << (bitDepth - 8)
	c := &inverse{kr: kr, kg: kDen - kr - kb, kb: kb, maxSample: 1<<bitDepth - 1}
	var cSc int64
	if full {
		c.ySc, cSc = c.maxSample, c.maxSample
		c.cOff = 1 << (bitDepth - 1)
	} else {
		c.ySc, cSc = 219*s, 224*s
		c.yOff, c.cOff = 16*s, 128*s
	}
	l := c.ySc * cSc / gcd(c.ySc, cSc)
	c.yMul, c.cMul = l/c.ySc, l/cSc
	c.den = l * kDen * c.kg
	return c
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// quantize returns Round(Q × num / den) clipped to the range from 0 to
// q, the colour value num / den clipped to the range from 0 to 1 and
// scaled to q. Clipping first keeps the product within an int64: den
// is at most about 5.7 × 10^13, for 12-bit samples in the limited range
// with BT.709, so 2 × num × q, with q at most 0xffff, is below 2^63.
func (c *inverse) quantize(num, q int64) int64 {
	if num <= 0 {
		return 0
	}
	if num >= c.den {
		return q
	}
	return roundDiv(num*q, c.den)
}

// luma returns E′Y as a numerator over den for the luma sample v.
func (c *inverse) luma(v uint16) int64 {
	return (min(int64(v), c.maxSample) - c.yOff) * c.yMul * kDen * c.kg
}

// grey returns E′Y for a luma sample, clipped and scaled to q, by the
// inverse of equation 36, or 30 in the limited range, alone.
func (c *inverse) grey(v uint16, q int64) int64 {
	n := min(int64(v), c.maxSample) - c.yOff
	if n <= 0 {
		return 0
	}
	if n >= c.ySc {
		return q
	}
	return roundDiv(n*q, c.ySc)
}

// gray converts an 8-bit monochrome plane to an *image.Gray.
func (c *inverse) gray(p *Planes) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, p.Width, p.Height))
	for y := range p.Height {
		row := m.Pix[y*m.Stride : y*m.Stride+p.Width]
		for x, v := range p.Y[y*p.YStride : y*p.YStride+p.Width] {
			row[x] = uint8(c.grey(v, 0xff))
		}
	}
	return m
}

// gray16 converts a 10-bit or 12-bit monochrome plane to an
// *image.Gray16.
func (c *inverse) gray16(p *Planes) *image.Gray16 {
	m := image.NewGray16(image.Rect(0, 0, p.Width, p.Height))
	for y := range p.Height {
		row := m.Pix[y*m.Stride : y*m.Stride+2*p.Width]
		for x, v := range p.Y[y*p.YStride : y*p.YStride+p.Width] {
			g := c.grey(v, 0xffff)
			row[2*x], row[2*x+1] = uint8(g>>8), uint8(g)
		}
	}
	return m
}

// rgb converts p, with alpha if it is not nil, to an *image.NRGBA or
// *image.NRGBA64, or to an *image.RGBA or *image.RGBA64 if the colour
// is premultiplied.
func (c *inverse) rgb(p *Planes, alpha *Planes, premultiplied bool) image.Image {
	w, h := p.Width, p.Height
	r := image.Rect(0, 0, w, h)
	var pix []uint8
	var stride int
	var out image.Image
	wide := p.BitDepth > 8
	switch {
	case wide && premultiplied:
		m := image.NewRGBA64(r)
		pix, stride, out = m.Pix, m.Stride, m
	case wide:
		m := image.NewNRGBA64(r)
		pix, stride, out = m.Pix, m.Stride, m
	case premultiplied:
		m := image.NewRGBA(r)
		pix, stride, out = m.Pix, m.Stride, m
	default:
		m := image.NewNRGBA(r)
		pix, stride, out = m.Pix, m.Stride, m
	}
	q := int64(0xff)
	if wide {
		q = 0xffff
	}
	// The terms of equations 45 to 47 that the colour differences add
	// to E′R, E′G and E′B, in units of 1/den per unit of npr or npb.
	rCr := 2 * (kDen - c.kr) * c.kg
	bCb := 2 * (kDen - c.kb) * c.kg
	gCr := 2 * c.kr * (kDen - c.kr)
	gCb := 2 * c.kb * (kDen - c.kb)
	// The shifts from a luma position to the chroma sample that covers
	// it.
	var shX, shY int
	if p.SubsamplingX {
		shX = 1
	}
	if p.SubsamplingY {
		shY = 1
	}
	for y := range h {
		yRow := p.Y[y*p.YStride : y*p.YStride+w]
		var cbRow, crRow []uint16
		if !p.Monochrome {
			cbRow = p.Cb[y>>shY*p.CStride:]
			crRow = p.Cr[y>>shY*p.CStride:]
		}
		var aRow []uint16
		if alpha != nil {
			aRow = alpha.Y[y*alpha.YStride : y*alpha.YStride+w]
		}
		out := pix[y*stride:]
		var dr, dg, db int64
		for x, v := range yRow {
			var rv, gv, bv int64
			if c.identity {
				// Equations 48 to 50: Cr, Y and Cb are R, G and B.
				rv, gv, bv = c.grey(crRow[x], q), c.grey(v, q), c.grey(cbRow[x], q)
			} else {
				if cbRow != nil && x&(1<<shX-1) == 0 {
					npb := (min(int64(cbRow[x>>shX]), c.maxSample) - c.cOff) * c.cMul
					npr := (min(int64(crRow[x>>shX]), c.maxSample) - c.cOff) * c.cMul
					dr, dg, db = rCr*npr, -gCr*npr-gCb*npb, bCb*npb
				}
				ny := c.luma(v)
				rv, gv, bv = c.quantize(ny+dr, q), c.quantize(ny+dg, q), c.quantize(ny+db, q)
			}
			a := q
			if aRow != nil {
				a = c.alphaValue(aRow[x], q)
				if premultiplied {
					rv, gv, bv = min(rv, a), min(gv, a), min(bv, a)
				}
			}
			if wide {
				s := out[8*x : 8*x+8 : 8*x+8]
				s[0], s[1], s[2], s[3] = uint8(rv>>8), uint8(rv), uint8(gv>>8), uint8(gv)
				s[4], s[5], s[6], s[7] = uint8(bv>>8), uint8(bv), uint8(a>>8), uint8(a)
			} else {
				s := out[4*x : 4*x+4 : 4*x+4]
				s[0], s[1], s[2], s[3] = uint8(rv), uint8(gv), uint8(bv), uint8(a)
			}
		}
	}
	return out
}

// alphaValue returns the full-range alpha sample v scaled to q.
func (c *inverse) alphaValue(v uint16, q int64) int64 {
	return roundDiv(min(int64(v), c.maxSample)*q, c.maxSample)
}
