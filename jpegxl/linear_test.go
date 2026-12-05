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

package jpegxl

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// linearColor returns the colour encoding of RGB of primaries p and
// transfer function tf with the D65 white point.
func linearColor(p ColorPrimaries, tf TransferFunction) Color {
	return Color{ColorSpace: ColorSpaceRGB, WhitePoint: WhitePointD65, ColorPrimaries: p, TransferFunction: tf}
}

// TestLinearIntegers checks Linear on the types of image/color for the
// linear transfer function, which takes the colour as it is, divided out
// of premultiplied colour, and for PQ, which internal/hdrcolor converts.
func TestLinearIntegers(t *testing.T) {
	m := image.NewRGBA64(image.Rect(2, 1, 4, 2))
	m.SetRGBA64(2, 1, color.RGBA64{R: 0x4000, G: 0x2000, B: 0, A: 0x8000})
	m.SetRGBA64(3, 1, color.RGBA64{R: 0xffff, G: 0x8000, B: 0x1000, A: 0xffff})
	h := &HDRImage{Pixels: m, Color: linearColor(ColorPrimariesBT2100, TransferFunctionLinear)}
	l, err := h.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if l.Rect != m.Rect || l.Primaries != BT2100 || l.Bounds() != m.Rect {
		t.Fatalf("Linear returned %v of %v", l.Rect, l.Primaries)
	}
	for _, c := range []struct {
		x       int
		r, g, b float64
	}{{2, 0x8000, 0x4000, 0}, {3, 0xffff, 0x8000, 0x1000}} {
		gr, gg, gb := l.RGB(c.x, 1)
		for i, v := range []float32{gr, gg, gb} {
			if want := [3]float64{c.r, c.g, c.b}[i] / 0xffff; math.Abs(float64(v)-want) > 1e-4 {
				t.Errorf("(%d, 1) channel %d: %v, want %v", c.x, i, v, want)
			}
		}
	}

	h.Color = linearColor(ColorPrimariesBT2100, TransferFunctionPQ)
	l, err = h.Linear(100, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := hdrcolor.FromPQ(m, hdrcolor.BT2100, 100)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range ref.Pix {
		if l.Pix[i] != v {
			t.Fatalf("PQ sample %d: %v, want %v", i, l.Pix[i], v)
		}
	}
}

// TestLinearFloat checks Linear on a FloatImage of premultiplied colour:
// the colour divided by the alpha, 0 for a transparent pixel, and the
// transfer function applied without clamping linear and sRGB samples.
func TestLinearFloat(t *testing.T) {
	f := NewFloatImage(image.Rect(0, 0, 3, 1))
	f.Premultiplied = true
	f.SetFloat(0, 0, 1, 0.25, -0.125, 0.5)
	f.SetFloat(1, 0, 0.5, 0.5, 0.5, 0)
	f.SetFloat(2, 0, 3, 1.5, 0.75, 1)
	h := &HDRImage{Pixels: f}
	for _, tc := range []struct {
		tf   TransferFunction
		conv func(float64) float64
	}{
		{TransferFunctionLinear, func(v float64) float64 { return v }},
		{TransferFunctionSRGB, hdrcolor.SRGBToLinear},
		{TransferFunctionPQ, func(v float64) float64 { return hdrcolor.PQToLuminance(v) / ReferenceWhite }},
	} {
		h.Color = linearColor(ColorPrimariesSRGB, tc.tf)
		l, err := h.Linear(ReferenceWhite, DefaultHLGPeak)
		if err != nil {
			t.Fatal(err)
		}
		for x, want := range [][3]float64{{2, 0.5, -0.25}, {0, 0, 0}, {3, 1.5, 0.75}} {
			gr, gg, gb := l.RGB(x, 0)
			for c, v := range []float32{gr, gg, gb} {
				if w := tc.conv(want[c]); math.Abs(float64(v)-w) > 1e-6*math.Abs(w)+1e-7 {
					t.Errorf("transfer function %d, (%d, 0) channel %d: %v, want %v", tc.tf, x, c, v, w)
				}
			}
		}
	}

	// HLG renders grey of signal v at peak·E^1.2 for a peak of 1000
	// cd/m², E the inverse of the OETF.
	g := NewFloatImage(image.Rect(0, 0, 1, 1))
	g.SetFloat(0, 0, 0.75, 0.75, 0.75, 1)
	h = &HDRImage{Pixels: g, Color: linearColor(ColorPrimariesBT2100, TransferFunctionHLG)}
	l, err := h.Linear(ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	want := 1000 * math.Pow(hdrcolor.HLGInverseOETF(0.75), 1.2) / ReferenceWhite
	if r, _, _ := l.RGB(0, 0); math.Abs(float64(r)-want) > 1e-5*want {
		t.Errorf("HLG grey: %v, want %v", r, want)
	}
}

// TestLinearErrors checks the errors of Linear and of the methods of
// LinearImage, as errors of the package.
func TestLinearErrors(t *testing.T) {
	f := NewFloatImage(image.Rect(0, 0, 1, 1))
	srgb := linearColor(ColorPrimariesSRGB, TransferFunctionSRGB)
	for _, tc := range []struct {
		name        string
		m           *HDRImage
		white, peak float64
	}{
		{"nil", &HDRImage{Color: srgb}, ReferenceWhite, DefaultHLGPeak},
		{"empty", &HDRImage{Pixels: NewFloatImage(image.Rectangle{}), Color: srgb}, ReferenceWhite, DefaultHLGPeak},
		{"white", &HDRImage{Pixels: f, Color: srgb}, 0.5, DefaultHLGPeak},
		{"peak", &HDRImage{Pixels: f, Color: srgb}, ReferenceWhite, math.Inf(1)},
	} {
		_, err := tc.m.Linear(tc.white, tc.peak)
		if err == nil || !strings.HasPrefix(err.Error(), "jpegxl: ") {
			t.Errorf("%s: Linear returned %v, want an error of the package", tc.name, err)
		}
	}
	icc := &HDRImage{Pixels: f, Color: Color{ICCProfile: []byte("profile")}}
	if _, err := icc.Linear(ReferenceWhite, DefaultHLGPeak); err != UnsupportedError("colour space of an ICC profile") {
		t.Errorf("Linear of an ICC profile returned %v", err)
	}

	f.SetFloat(0, 0, float32(math.NaN()), 0, 0, 1)
	l, err := (&HDRImage{Pixels: f, Color: srgb}).Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if v, _, _ := l.RGB(0, 0); !math.IsNaN(float64(v)) {
		t.Fatalf("NaN sample converted to %v", v)
	}
	for name, err := range map[string]error{
		"ConvertPrimaries": l.ConvertPrimaries(BT2100),
		"ToneMap":          l.ToneMap(4),
		"SRGB":             second(l.SRGB()),
		"PQ":               second(l.PQ(ReferenceWhite)),
		"HLG":              second(l.HLG(ReferenceWhite, DefaultHLGPeak)),
	} {
		if err == nil || !strings.HasPrefix(err.Error(), "jpegxl: ") {
			t.Errorf("%s of a NaN sample returned %v, want an error of the package", name, err)
		}
	}
	if err := publicError(hdrcolor.UnsupportedError("x")); err != UnsupportedError("x") {
		t.Errorf("publicError returned %v", err)
	}
	if err := publicError(errors.New("other")); err.Error() != "other" {
		t.Errorf("publicError returned %v", err)
	}
}

// second returns the error of a method that returns an image, a count and
// an error.
func second(_ *image.RGBA64, _ int, err error) error { return err }

// TestLinearImageMethods checks that the methods of LinearImage convert
// as those of internal/hdrcolor do.
func TestLinearImageMethods(t *testing.T) {
	l := &LinearImage{Pix: []float32{0.5, 2, 0.25, 0, 0.1, 1}, Stride: 6, Rect: image.Rect(0, 0, 2, 1), Primaries: DisplayP3}
	ref := l.internal()
	for name, pair := range map[string][2]func() (*image.RGBA64, int, error){
		"SRGB": {l.SRGB, ref.SRGB},
		"PQ":   {func() (*image.RGBA64, int, error) { return l.PQ(100) }, func() (*image.RGBA64, int, error) { return ref.PQ(100) }},
		"HLG":  {func() (*image.RGBA64, int, error) { return l.HLG(100, 600) }, func() (*image.RGBA64, int, error) { return ref.HLG(100, 600) }},
	} {
		got, gn, gerr := pair[0]()
		want, wn, werr := pair[1]()
		if gerr != nil || werr != nil || gn != wn || string(got.Pix) != string(want.Pix) {
			t.Errorf("%s differs from internal/hdrcolor: %d clipped, %v; want %d, %v", name, gn, gerr, wn, werr)
		}
	}
	if err := l.ConvertPrimaries(BT2100); err != nil || l.Primaries != BT2100 {
		t.Errorf("ConvertPrimaries: %v, primaries %v", err, l.Primaries)
	}
	if err := l.ToneMap(10); err != nil {
		t.Errorf("ToneMap: %v", err)
	}
	if err := l.ToneMap(0); err == nil {
		t.Error("ToneMap of headroom 0 returned no error")
	}
}
