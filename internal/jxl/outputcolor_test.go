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

import (
	"math"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// TestEncodeTransfer checks the transfer functions against their
// definitions: sRGB against the inverse that internal/hdrcolor gives,
// BT.709 at the points of its definition, and a pure gamma, each with the
// handling of values near and below 0 that libjxl's decoder has: sRGB odd,
// BT.709 linear below 0.018 and the gamma 0 below 10^-5.
func TestEncodeTransfer(t *testing.T) {
	for _, v := range []float32{0.0031308, 0.004, 0.01, 0.18, 0.5, 0.9, 1, 1.5} {
		got := encodeSRGB(v)
		if back := hdrcolor.SRGBToLinear(float64(got)); math.Abs(back-float64(v)) > 1e-6*max(1, float64(v)) {
			t.Errorf("encodeSRGB(%v) = %v, which decodes to %v", v, got, back)
		}
	}
	for _, v := range []float32{0.003, 0, -0.003} {
		if got := encodeSRGB(v); got != v*12.92 {
			t.Errorf("encodeSRGB(%v) = %v, want %v", v, got, v*12.92)
		}
	}
	for _, v := range []float32{-0.004, -0.25, -1.5} {
		if got, want := encodeSRGB(v), -encodeSRGB(-v); got != want {
			t.Errorf("encodeSRGB(%v) = %v, want %v", v, got, want)
		}
	}

	// BT.709 is 4.5 × 0.018 = 0.081 at 0.018, and just above it 2.5 × 10^-4
	// more, which its rounded constants leave, and 1 at 1.
	if lo, hi := encodeBT709(0.018), encodeBT709(0.0180001); lo != float32(0.018)*4.5 || hi-lo < 2e-4 || hi-lo > 3e-4 {
		t.Errorf("encodeBT709 is %v at 0.018 and %v just above it", lo, hi)
	}
	if got := encodeBT709(1); math.Abs(float64(got)-1) > 1e-6 {
		t.Errorf("encodeBT709(1) = %v", got)
	}
	if got := encodeBT709(-0.5); got != -2.25 {
		t.Errorf("encodeBT709(-0.5) = %v, want -2.25", got)
	}

	gamma := gammaEncoder(1 / 2.2)
	for v, want := range map[float32]float32{0.25: float32(math.Pow(0.25, 1/2.2)), 1e-5: 0, -1: 0, 1: 1} {
		if got := gamma(v); math.Abs(float64(got-want)) > 1e-7 {
			t.Errorf("gamma 1/2.2 of %v = %v, want %v", v, got, want)
		}
	}
}

// TestMat3Inverse checks that a matrix times its inverse is the identity,
// and that a singular matrix has none.
func TestMat3Inverse(t *testing.T) {
	a := mat3{{2, -1, 0.5}, {0.25, 3, -1}, {1, 0.5, 4}}
	inv, ok := a.inverse()
	if !ok {
		t.Fatal("no inverse")
	}
	p := a.mul(inv)
	for i := range 3 {
		for j := range 3 {
			want := 0.0
			if i == j {
				want = 1
			}
			if math.Abs(p[i][j]-want) > 1e-12 {
				t.Fatalf("a × inverse = %v", p)
			}
		}
	}
	if _, ok := (mat3{{1, 2, 3}, {2, 4, 6}, {0, 1, 1}}).inverse(); ok {
		t.Error("a singular matrix has an inverse")
	}
}

// TestSRGBToPrimaries checks the matrix from linear sRGB to the linear
// RGB of other primaries and white points: the identity for sRGB, the
// matrix to Display P3 that CSS Color 4 gives, from which the sRGB
// primaries of libjxl and the rounding of the Bradford matrices, whose
// product is not quite the identity, move it by up to 2 × 10^-5, and
// white to white for any white point, which the Bradford adaptation
// keeps.
func TestSRGBToPrimaries(t *testing.T) {
	check := func(name string, got, want mat3, tolerance float64) {
		t.Helper()
		for i := range 3 {
			for j := range 3 {
				if math.Abs(got[i][j]-want[i][j]) > tolerance {
					t.Errorf("%s: %v, want %v", name, got, want)
					return
				}
			}
		}
	}
	m, ok := srgbToPrimaries(&srgb)
	if !ok {
		t.Fatal("no matrix for sRGB")
	}
	check("sRGB", m, mat3{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}, 1e-12)

	p3 := ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: P3Primaries}
	m, _ = srgbToPrimaries(&p3)
	// CSS Color 4, Section 10.4: the matrix from linear sRGB to XYZ and
	// the one from XYZ to linear Display P3, multiplied.
	check("Display P3", m, mat3{
		{0.8224621, 0.1775380, 0},
		{0.0331941, 0.9668058, 0},
		{0.0170827, 0.0723974, 0.9105199},
	}, 3e-5)

	for _, c := range []ColorEncoding{
		{ColorSpace: RGB, WhitePoint: DCIWhitePoint, Primaries: P3Primaries},
		{ColorSpace: RGB, WhitePoint: E, Primaries: BT2100Primaries},
		{
			ColorSpace: RGB, WhitePoint: CustomWhitePoint, White: Chromaticity{345670, 358510},
			Primaries: CustomPrimaries, Red: Chromaticity{640000, 330000}, Green: Chromaticity{210000, 710000}, Blue: Chromaticity{150000, 60000},
		},
	} {
		m, ok := srgbToPrimaries(&c)
		if !ok {
			t.Fatalf("no matrix for %+v", c)
		}
		if w := m.apply([3]float64{1, 1, 1}); math.Abs(w[0]-1) > 1e-6 || math.Abs(w[1]-1) > 1e-6 || math.Abs(w[2]-1) > 1e-6 {
			t.Errorf("%+v: white converts to %v", c, w)
		}
	}
}

// TestXYBOutput checks the conversion of X, Y and B to the colour
// encoding of an image: the default inverse XYB transform for sRGB, the
// luminance of linear sRGB in each channel for greyscale, scaled by the
// intensity target, and the colour encodings that are unsupported.
func TestXYBOutput(t *testing.T) {
	h := xyb()
	h.Metadata.Color = srgb
	h.Transform = CustomTransformData{}
	o, err := newXYBOutput(h)
	if err != nil {
		t.Fatal(err)
	}
	if o.inverse != defaultOpsinInverse {
		t.Errorf("inverse XYB transform %+v for sRGB, want the default", o.inverse)
	}

	// A sample of X, Y and B converted by the default transform, with the
	// intensity target of 255, gives linear sRGB, which the matrix for
	// greyscale mixes into its luminance.
	pixel := func(o *xybOutput) [3]float32 {
		var p [3]Plane
		for c, v := range []float32{0.01, 0.5, 0.4} {
			p[c] = Plane{Width: 1, Height: 1, Pix: []float32{v}}
		}
		o.convert(&p)
		return [3]float32{p[0].Pix[0], p[1].Pix[0], p[2].Pix[0]}
	}
	lin := *o
	lin.encode = nil
	rgb := pixel(&lin)
	if got, want := pixel(o)[1], encodeSRGB(rgb[1]); got != want {
		t.Errorf("G of sRGB %v, want %v", got, want)
	}
	gray := *h
	gray.Metadata.Color.ColorSpace = Gray
	gray.Metadata.Color.TransferFunction = Linear
	gray.Metadata.ToneMapping.IntensityTarget = 510
	g, err := newXYBOutput(&gray)
	if err != nil {
		t.Fatal(err)
	}
	want := (0.2126*float64(rgb[0]) + 0.7152*float64(rgb[1]) + 0.0722*float64(rgb[2])) / 2
	for c, v := range pixel(g) {
		if math.Abs(float64(v)-want) > 1e-6 {
			t.Errorf("channel %d of grey %v, want %v", c, v, want)
		}
	}

	for _, tt := range []struct {
		name string
		set  func(*ColorEncoding)
		want string
	}{
		{"ICC", func(c *ColorEncoding) { c.WantICC = true }, "XYB image of an ICC profile"},
		{"XYB", func(c *ColorEncoding) { c.ColorSpace = XYB }, "XYB image of an XYB or unknown colour space"},
		{"unknown", func(c *ColorEncoding) { c.ColorSpace = UnknownColorSpace }, "XYB image of an XYB or unknown colour space"},
		{"grey-D50", func(c *ColorEncoding) {
			c.ColorSpace, c.WhitePoint, c.White = Gray, CustomWhitePoint, Chromaticity{345670, 358510}
		}, "XYB greyscale image of another white point than D65"},
		// Primaries on a line, of chromaticities that binary fractions
		// give exactly, so that their determinant is 0 however the
		// products are rounded or fused.
		{"collinear-primaries", func(c *ColorEncoding) {
			c.Primaries, c.Red, c.Green, c.Blue = CustomPrimaries, Chromaticity{250000, 250000}, Chromaticity{500000, 500000}, Chromaticity{125000, 125000}
		}, "primaries that do not convert from sRGB"},
		{"white-y-0", func(c *ColorEncoding) {
			c.WhitePoint, c.White = CustomWhitePoint, Chromaticity{300000, 0}
		}, "primaries that do not convert from sRGB"},
		{"PQ", func(c *ColorEncoding) { c.TransferFunction = PQ }, "XYB image of the PQ transfer function"},
		{"HLG", func(c *ColorEncoding) { c.TransferFunction = HLG }, "XYB image of the HLG transfer function"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := xyb()
			h.Metadata.Color = srgb
			tt.set(&h.Metadata.Color)
			if _, err := newXYBOutput(h); err != UnsupportedError(tt.want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, tt.want)
			}
			if err := CheckXYBOutput(h); err != UnsupportedError(tt.want) {
				t.Errorf("CheckXYBOutput returned %v, want an UnsupportedError for %s", err, tt.want)
			}
			// An image that is not XYB encoded is not converted.
			h.Metadata.XYBEncoded = false
			if err := CheckXYBOutput(h); err != nil {
				t.Errorf("CheckXYBOutput returned %v for an image that is not XYB encoded", err)
			}
		})
	}
	if err := CheckXYBOutput(h); err != nil {
		t.Errorf("CheckXYBOutput returned %v for sRGB", err)
	}
}
