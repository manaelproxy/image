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

package jxl

import "math"

// The conversion of the colour channels of an XYB frame to the colour
// encoding of the image headers, which a decoder that is not asked for
// another colour space outputs (Sneyers et al. 2025, Sections 4.1.2 and
// 4.2.1; OutputEncodingInfo::SetFromMetadata and SetColorEncoding in
// libjxl's lib/jxl/dec_xyb.cc, and the XYB and FromLinear stages that
// PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc adds). The
// inverse XYB transform gives linear sRGB; a matrix folded into it
// converts that to the linear RGB of the primaries and white point of the
// image, or to its luminance for a greyscale image, and the transfer
// function of the image then encodes each channel.

// An xybOutput converts the X, Y and B of a frame to the samples of the
// colour encoding of an image.
type xybOutput struct {
	// inverse is the inverse XYB transform of the image, whose matrix
	// gives the linear RGB of its primaries and white point, or its
	// luminance in each of the three channels for a greyscale image.
	inverse OpsinInverseMatrix
	// intensityTarget is that of the image, which is linear 1.
	intensityTarget float32
	// encode applies the transfer function of the image to linear light,
	// or is nil for a linear one.
	encode func(float32) float32
}

// CheckXYBOutput returns the UnsupportedError that Decode returns for the
// colour encoding of the image of headers h, when the image is XYB
// encoded and libjxl's decoder converts its colours to that encoding
// only with a colour management system, as newXYBOutput describes, or
// it is of the PQ or HLG transfer function; and nil otherwise, without
// decoding a frame.
func CheckXYBOutput(h *Headers) error {
	if !h.Metadata.XYBEncoded {
		return nil
	}
	_, err := newXYBOutput(h)
	return err
}

// newXYBOutput returns the conversion of the X, Y and B of a frame of the
// image of headers h to its colour encoding. It returns an
// UnsupportedError for a colour encoding that libjxl's decoder converts
// to only with a colour management system, or to linear sRGB instead
// (CanOutputToColorEncoding in lib/jxl/dec_xyb.cc): an ICC profile, the
// XYB or an unknown colour space, and greyscale of another white point
// than D65. The PQ and HLG transfer functions, of HDR images, are
// unsupported too.
func newXYBOutput(h *Headers) (*xybOutput, error) {
	m := &h.Metadata
	c := &m.Color
	switch {
	case c.WantICC:
		return nil, UnsupportedError("XYB image of an ICC profile")
	case c.ColorSpace != RGB && c.ColorSpace != Gray:
		return nil, UnsupportedError("XYB image of an XYB or unknown colour space")
	case c.ColorSpace == Gray && c.WhitePoint != D65:
		return nil, UnsupportedError("XYB greyscale image of another white point than D65")
	case !c.HaveGamma && c.TransferFunction == PQ:
		return nil, UnsupportedError("XYB image of the PQ transfer function")
	case !c.HaveGamma && c.TransferFunction == HLG:
		return nil, UnsupportedError("XYB image of the HLG transfer function")
	}
	o := &xybOutput{intensityTarget: m.ToneMapping.IntensityTarget}
	if h.Transform.OpsinInverse != nil {
		o.inverse = *h.Transform.OpsinInverse
	} else {
		o.inverse = defaultOpsinInverse
	}
	mat := mat3From32(o.inverse.Matrix)
	if c.ColorSpace == Gray {
		// The luminance of linear sRGB in each channel, whatever the
		// primaries of the colour encoding, which a greyscale image does
		// not use.
		lum := [3]float64{0.2126, 0.7152, 0.0722}
		mat = mat3{lum, lum, lum}.mul(mat)
	} else if c.Primaries != SRGBPrimaries || c.WhitePoint != D65 {
		toImage, ok := srgbToPrimaries(c)
		if !ok {
			return nil, UnsupportedError("primaries that do not convert from sRGB")
		}
		mat = toImage.mul(mat)
	}
	// Primaries of nearly collinear chromaticities convert to a matrix
	// too large for float32, which would make every sample infinite or
	// NaN.
	for i := range mat {
		for j := range mat[i] {
			v := float32(mat[i][j])
			if math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
				return nil, UnsupportedError("primaries that do not convert from sRGB")
			}
			o.inverse.Matrix[i][j] = v
		}
	}

	switch {
	case c.HaveGamma:
		o.encode = gammaEncoder(float64(c.Gamma) / gammaMul)
	case c.TransferFunction == SRGB:
		o.encode = encodeSRGB
	case c.TransferFunction == BT709:
		o.encode = encodeBT709
	case c.TransferFunction == DCI:
		o.encode = gammaEncoder(1 / 2.6)
	}
	return o, nil
}

// convert converts the X, Y and B of p, in place, to the samples of the
// colour encoding of the image: the inverse XYB transform to linear
// light, and then its transfer function. For a greyscale image, the three
// channels are equal.
func (o *xybOutput) convert(p *[3]Plane) {
	xybToLinear(p, &o.inverse, o.intensityTarget)
	if o.encode == nil {
		return
	}
	for c := range p {
		pix := p[c].Pix
		for i, v := range pix {
			pix[i] = o.encode(v)
		}
	}
}

// encodeSRGB applies the transfer function of sRGB to linear light v
// (CSS Color 4, Section 19, gam_sRGB; the FromLinear stage of libjxl's
// lib/jxl/render_pipeline/stage_from_linear.cc). As in libjxl, which
// builds that stage with JXL_HIGH_PRECISION unless told otherwise, the
// function is odd: a negative value is encoded as its magnitude is, and
// keeps its sign, which only floating-point samples show, since integers
// clamp it to 0. A magnitude of at most 0.0031308 is multiplied by 12.92.
// libjxl approximates the power by a rational polynomial,
// TF_SRGB::EncodedFromDisplay in lib/jxl/cms/transfer_functions-inl.h,
// which this computes exactly.
func encodeSRGB(v float32) float32 {
	a := math.Abs(float64(v))
	if a <= 0.0031308 {
		return v * 12.92
	}
	return float32(math.Copysign(1.055*math.Pow(a, 1/2.4)-0.055, float64(v)))
}

// encodeBT709 applies the transfer function of ITU-R BT.709, Table 1, item
// 1.2, to linear light v, as libjxl's TF_709 in
// lib/jxl/cms/transfer_functions-inl.h applies it: a value of at most
// 0.018, negative ones included, is multiplied by 4.5.
func encodeBT709(v float32) float32 {
	if v <= 0.018 {
		return v * 4.5
	}
	return float32(1.099*math.Pow(float64(v), 0.45) - 0.099)
}

// gammaEncoder returns the function that raises linear light to the power
// gamma, a value of at most 10^-5, negative ones included, to 0, as
// OpGamma in libjxl's lib/jxl/render_pipeline/stage_from_linear.cc does
// for a pure gamma and for DCI, whose gamma is 1 / 2.6.
func gammaEncoder(gamma float64) func(float32) float32 {
	return func(v float32) float32 {
		if v <= 1e-5 {
			return 0
		}
		return float32(math.Pow(float64(v), gamma))
	}
}

// A mat3 is a 3 × 3 matrix, row by row.
type mat3 [3][3]float64

// mat3From32 returns m in float64.
func mat3From32(m [3][3]float32) mat3 {
	var out mat3
	for i := range m {
		for j := range m[i] {
			out[i][j] = float64(m[i][j])
		}
	}
	return out
}

// mul returns a × b.
func (a mat3) mul(b mat3) mat3 {
	var out mat3
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				out[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return out
}

// apply returns a × v.
func (a mat3) apply(v [3]float64) [3]float64 {
	var out [3]float64
	for i := range 3 {
		for k := range 3 {
			out[i] += a[i][k] * v[k]
		}
	}
	return out
}

// inverse returns the inverse of a, and false if a is singular or its
// inverse is not finite.
func (a mat3) inverse() (mat3, bool) {
	var out mat3
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) -
		a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) +
		a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	if det == 0 {
		return out, false
	}
	for i := range 3 {
		for j := range 3 {
			// The cofactor of a[j][i], from the rows and columns after it,
			// cyclically, which gives its sign.
			r0, r1 := (j+1)%3, (j+2)%3
			c0, c1 := (i+1)%3, (i+2)%3
			out[i][j] = (a[r0][c0]*a[r1][c1] - a[r0][c1]*a[r1][c0]) / det
			if math.IsNaN(out[i][j]) || math.IsInf(out[i][j], 0) {
				return out, false
			}
		}
	}
	return out, true
}

// xy is a CIE xy chromaticity.
type xy struct{ x, y float64 }

// float returns c, in millionths, as a chromaticity.
func (c Chromaticity) float() xy { return xy{float64(c.X) / 1e6, float64(c.Y) / 1e6} }

// whitePoint returns the white point of colour encoding c
// (ColorEncoding::GetWhitePoint in libjxl's
// lib/jxl/cms/color_encoding_cms.h).
func (c *ColorEncoding) whitePoint() xy {
	switch c.WhitePoint {
	case CustomWhitePoint:
		return c.White.float()
	case DCIWhitePoint:
		return xy{0.314, 0.351}
	case E:
		return xy{1.0 / 3, 1.0 / 3}
	}
	return xy{0.3127, 0.3290}
}

// primaries returns the red, green and blue primaries of colour encoding
// c (ColorEncoding::GetPrimaries in lib/jxl/cms/color_encoding_cms.h,
// whose sRGB primaries differ from those of ITU-R BT.709 in the sixth
// decimal place).
func (c *ColorEncoding) primaries() [3]xy {
	switch c.Primaries {
	case CustomPrimaries:
		return [3]xy{c.Red.float(), c.Green.float(), c.Blue.float()}
	case BT2100Primaries:
		return [3]xy{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}}
	case P3Primaries:
		return [3]xy{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}
	}
	return [3]xy{{0.639998686, 0.330010138}, {0.300003784, 0.600003357}, {0.150002046, 0.059997204}}
}

// primariesToXYZ returns the matrix from the linear RGB of primaries p and
// white point w to CIE XYZ, which takes white, 1 in each channel, to w of
// luminance 1 (PrimariesToXYZ in libjxl's lib/jxl/cms/jxl_cms_internal.h),
// and false if p are on a line.
func primariesToXYZ(p [3]xy, w xy) (mat3, bool) {
	var prim mat3
	for i, c := range p {
		prim[0][i], prim[1][i], prim[2][i] = c.x, c.y, 1-c.x-c.y
	}
	inv, ok := prim.inverse()
	if !ok {
		return mat3{}, false
	}
	s := inv.apply([3]float64{w.x / w.y, 1, (1 - w.x - w.y) / w.y})
	for i := range prim {
		for j := range prim[i] {
			prim[i][j] *= s[j]
		}
	}
	return prim, true
}

// The Bradford transform and its inverse, as libjxl gives them (kBradford
// and kBradfordInv in lib/jxl/cms/jxl_cms_internal.h).
var (
	bradford    = mat3{{0.8951, 0.2664, -0.1614}, {-0.7502, 1.7135, 0.0367}, {0.0389, -0.0685, 1.0296}}
	bradfordInv = mat3{{0.9869929, -0.1470543, 0.1599627}, {0.4323053, 0.5183603, 0.0492912}, {-0.0085287, 0.0400428, 0.9684867}}
)

// adaptToD50 returns the matrix that adapts CIE XYZ of white point w to
// D50 by the Bradford transform (AdaptToXYZD50 in libjxl's
// lib/jxl/cms/jxl_cms_internal.h), and false if w has no response in a
// cone.
func adaptToD50(w xy) (mat3, bool) {
	lms := bradford.apply([3]float64{w.x / w.y, 1, (1 - w.x - w.y) / w.y})
	lms50 := bradford.apply([3]float64{0.96422, 1, 0.82521})
	var a mat3
	for i := range 3 {
		if lms[i] == 0 {
			return mat3{}, false
		}
		a[i][i] = lms50[i] / lms[i]
	}
	return bradfordInv.mul(a.mul(bradford)), true
}

// srgbToPrimaries returns the matrix from linear sRGB to the linear RGB
// of the primaries and white point of colour encoding c, through CIE XYZ
// adapted to D50 (OutputEncodingInfo::SetColorEncoding in libjxl's
// lib/jxl/dec_xyb.cc), and false if c has none that convert.
func srgbToPrimaries(c *ColorEncoding) (mat3, bool) {
	d65 := xy{0.3127, 0.3290}
	srgb := (&ColorEncoding{Primaries: SRGBPrimaries}).primaries()
	srgbToXYZ, ok1 := primariesToXYZ(srgb, d65)
	srgbAdapt, ok2 := adaptToD50(d65)
	w := c.whitePoint()
	toXYZ, ok3 := primariesToXYZ(c.primaries(), w)
	adapt, ok4 := adaptToD50(w)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return mat3{}, false
	}
	fromD50, ok := adapt.mul(toXYZ).inverse()
	if !ok {
		return mat3{}, false
	}
	return fromD50.mul(srgbAdapt.mul(srgbToXYZ)), true
}
