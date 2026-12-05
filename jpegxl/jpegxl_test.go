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
	"image"
	"image/color"
	"math"
	"reflect"
	"testing"

	"manael.org/x/image/internal/jxl"
)

// TestFloatImage checks the accessors of FloatImage and the rounding and
// clamping of At and RGBA64At.
func TestFloatImage(t *testing.T) {
	r := image.Rect(-1, 2, 3, 4)
	m := NewFloatImage(r)
	if len(m.Pix) != 4*4*2 || m.Stride != 16 || m.Rect != r || m.Premultiplied {
		t.Fatalf("NewFloatImage = %d samples, stride %d, %v, premultiplied %t", len(m.Pix), m.Stride, m.Rect, m.Premultiplied)
	}
	if _, ok := image.Image(m).(image.RGBA64Image); !ok {
		t.Error("FloatImage is not an image.RGBA64Image")
	}
	nan := float32(math.NaN())
	m.SetFloat(0, 3, 0.5, 2, -1, 0.25)
	m.SetFloat(5, 3, 1, 1, 1, 1) // outside, ignored
	if r, g, b, a := m.FloatAt(0, 3); r != 0.5 || g != 2 || b != -1 || a != 0.25 {
		t.Errorf("FloatAt = %v %v %v %v", r, g, b, a)
	}
	if r, g, b, a := m.FloatAt(5, 3); r != 0 || g != 0 || b != 0 || a != 0 {
		t.Errorf("FloatAt outside = %v %v %v %v", r, g, b, a)
	}
	if i := m.PixOffset(0, 3); i != 16+4 {
		t.Errorf("PixOffset(0, 3) = %d", i)
	}

	if got, want := m.At(0, 3), (color.NRGBA64{R: 0x8000, G: 0xffff, B: 0, A: 0x4000}); got != want {
		t.Errorf("At = %v, want %v", got, want)
	}
	if got, want := m.RGBA64At(0, 3), color.RGBA64Model.Convert(color.NRGBA64{R: 0x8000, G: 0xffff, A: 0x4000}); got != want {
		t.Errorf("RGBA64At = %v, want %v", got, want)
	}
	if m.ColorModel() != color.NRGBA64Model {
		t.Error("ColorModel is not color.NRGBA64Model")
	}

	m.Premultiplied = true
	m.SetFloat(1, 3, 0.75, nan, 0.1, 0.5)
	want := color.RGBA64{R: 0x8000, G: 0, B: 0x199a, A: 0x8000}
	if got := m.At(1, 3); got != want {
		t.Errorf("premultiplied At = %v, want %v", got, want)
	}
	if got := m.RGBA64At(1, 3); got != want {
		t.Errorf("premultiplied RGBA64At = %v, want %v", got, want)
	}
	if m.ColorModel() != color.RGBA64Model {
		t.Error("premultiplied ColorModel is not color.RGBA64Model")
	}
	for _, c := range []struct {
		v    float32
		want uint16
	}{{0, 0}, {-0.5, 0}, {nan, 0}, {float32(math.Inf(1)), 0xffff}, {1, 0xffff}, {1.5, 0xffff}, {0.5, 0x8000}, {1.0 / 0xffff, 1}} {
		if got := unit16(c.v); got != c.want {
			t.Errorf("unit16(%v) = %#x, want %#x", c.v, got, c.want)
		}
	}
}

// TestSpace checks the primaries and transfer functions that Color.Space
// recognises, and the colour encodings that it rejects.
func TestSpace(t *testing.T) {
	base := Color{ColorSpace: ColorSpaceRGB, WhitePoint: WhitePointD65, ColorPrimaries: ColorPrimariesSRGB, TransferFunction: TransferFunctionSRGB}
	for _, tc := range []struct {
		name string
		set  func(*Color)
		p    Primaries
		tf   Transfer
		err  string
	}{
		{"sRGB", func(*Color) {}, BT709, TransferSRGB, ""},
		{"Display P3", func(c *Color) { c.ColorPrimaries = ColorPrimariesP3 }, DisplayP3, TransferSRGB, ""},
		{"BT.2100 PQ", func(c *Color) { c.ColorPrimaries, c.TransferFunction = ColorPrimariesBT2100, TransferFunctionPQ }, BT2100, TransferPQ, ""},
		{"BT.2100 HLG", func(c *Color) { c.ColorPrimaries, c.TransferFunction = ColorPrimariesBT2100, TransferFunctionHLG }, BT2100, TransferHLG, ""},
		{"linear", func(c *Color) { c.TransferFunction = TransferFunctionLinear }, BT709, TransferLinear, ""},
		{"grey", func(c *Color) { c.ColorSpace, c.ColorPrimaries = ColorSpaceGray, 0 }, BT709, TransferSRGB, ""},
		{"ICC", func(c *Color) { c.ICCProfile = []byte("profile") }, 0, 0, "colour space of an ICC profile"},
		{"XYB", func(c *Color) { c.ColorSpace = ColorSpaceXYB }, 0, 0, "colour space 2"},
		{"unknown", func(c *Color) { c.ColorSpace = ColorSpaceUnknown }, 0, 0, "colour space 3"},
		{"DCI white", func(c *Color) { c.WhitePoint = WhitePointDCI }, 0, 0, "white point 11"},
		{"custom white", func(c *Color) { c.WhitePoint, c.White = WhitePointCustom, Chromaticity{312700, 329000} }, 0, 0, "white point 2"},
		{"custom primaries", func(c *Color) { c.ColorPrimaries = ColorPrimariesCustom }, 0, 0, "colour primaries 2"},
		{"gamma", func(c *Color) { c.Gamma, c.TransferFunction = 4545455, 0 }, 0, 0, "transfer function of gamma 0.4545455"},
		{"BT.709", func(c *Color) { c.TransferFunction = TransferFunctionBT709 }, 0, 0, "transfer function 1"},
		{"DCI", func(c *Color) { c.TransferFunction = TransferFunctionDCI }, 0, 0, "transfer function 17"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.set(&c)
			p, tf, err := c.Space()
			if tc.err != "" {
				if err != UnsupportedError(tc.err) {
					t.Errorf("Space = %v, %v, %v, want an UnsupportedError for %s", p, tf, err, tc.err)
				}
				return
			}
			if err != nil || p != tc.p || tf != tc.tf {
				t.Errorf("Space = %v, %v, %v, want %v, %v", p, tf, err, tc.p, tc.tf)
			}
		})
	}
	for tf, want := range map[Transfer]string{TransferSRGB: "sRGB", TransferLinear: "linear", TransferPQ: "PQ", TransferHLG: "HLG", 0: "unknown"} {
		if got := tf.String(); got != want {
			t.Errorf("Transfer(%d).String() = %q, want %q", tf, got, want)
		}
		if got := tf.HDR(); got != (tf == TransferPQ || tf == TransferHLG) {
			t.Errorf("Transfer(%d).HDR() = %t", tf, got)
		}
	}
	if BT2100.String() != "BT.2100" || Primaries(0).String() != "unknown" {
		t.Errorf("Primaries.String() = %q, %q", BT2100.String(), Primaries(0).String())
	}
}

// TestColorOf checks the Color that colorOf returns for colour encodings
// of the fields, custom and of an ICC profile.
func TestColorOf(t *testing.T) {
	hd := baseHeaders(t, 1, 1)
	e := &hd.Metadata.Color
	*e = jxl.ColorEncoding{
		ColorSpace: jxl.RGB, WhitePoint: jxl.CustomWhitePoint, White: jxl.Chromaticity{X: 310000, Y: 330000},
		Primaries: jxl.CustomPrimaries,
		Red:       jxl.Chromaticity{X: 640000, Y: 330000}, Green: jxl.Chromaticity{X: 300000, Y: 600000}, Blue: jxl.Chromaticity{X: 150000, Y: 60000},
		HaveGamma: true, Gamma: 4545455, RenderingIntent: jxl.Absolute,
	}
	hd.Metadata.ToneMapping = jxl.ToneMapping{IntensityTarget: 4000, MinNits: 0.5, RelativeToMaxDisplay: true, LinearBelow: 0.25}
	want := Color{
		ColorSpace: ColorSpaceRGB, WhitePoint: WhitePointCustom, White: Chromaticity{310000, 330000},
		ColorPrimaries: ColorPrimariesCustom,
		Red:            Chromaticity{640000, 330000}, Green: Chromaticity{300000, 600000}, Blue: Chromaticity{150000, 60000},
		Gamma: 4545455, RenderingIntent: RenderingIntentAbsolute,
		ToneMapping: ToneMapping{IntensityTarget: 4000, MinNits: 0.5, LinearBelow: 0.25, RelativeToMaxDisplay: true},
	}
	if got := colorOf(hd); !reflect.DeepEqual(got, want) {
		t.Errorf("colorOf = %+v, want %+v", got, want)
	}

	*e = jxl.ColorEncoding{ColorSpace: jxl.Gray, WhitePoint: jxl.D65, Primaries: jxl.SRGBPrimaries, TransferFunction: jxl.Linear}
	want = Color{ColorSpace: ColorSpaceGray, WhitePoint: WhitePointD65, TransferFunction: TransferFunctionLinear, ToneMapping: want.ToneMapping}
	if got := colorOf(hd); !reflect.DeepEqual(got, want) {
		t.Errorf("colorOf greyscale = %+v, want %+v", got, want)
	}

	*e = jxl.ColorEncoding{WantICC: true, ColorSpace: jxl.RGB}
	hd.ICC = []byte("profile")
	want = Color{ICCProfile: hd.ICC, ColorSpace: ColorSpaceRGB, ToneMapping: want.ToneMapping}
	if got := colorOf(hd); !reflect.DeepEqual(got, want) {
		t.Errorf("colorOf ICC = %+v, want %+v", got, want)
	}
}
