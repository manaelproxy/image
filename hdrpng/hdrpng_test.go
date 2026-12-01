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
	"bytes"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"testing"

	"manael.org/x/image/internal/apngtest"
	"manael.org/x/image/internal/hdrcolor"
)

func opaque(m *image.NRGBA64) *image.NRGBA64 {
	out := image.NewNRGBA64(m.Rect)
	copy(out.Pix, m.Pix)
	for i := 6; i < len(out.Pix); i += 8 {
		out.Pix[i], out.Pix[i+1] = 0xff, 0xff
	}
	return out
}

func TestSpace(t *testing.T) {
	ri := intent(Perceptual)
	tests := []struct {
		name  string
		color Color
		p     Primaries
		t     Transfer
		err   error
	}{
		{"none", Color{}, BT709, TransferSRGB, nil},
		{"BT.2100 PQ", Color{CICP: &CICP{9, 16, 0, true}}, BT2100, TransferPQ, nil},
		{"BT.2100 HLG", Color{CICP: &CICP{9, 18, 0, true}}, BT2100, TransferHLG, nil},
		{"BT.709 PQ", Color{CICP: &CICP{1, 16, 0, true}}, BT709, TransferPQ, nil},
		{"Display P3", Color{CICP: &CICP{12, 13, 0, true}}, DisplayP3, TransferSRGB, nil},
		{"cICP over the rest", Color{CICP: &CICP{9, 16, 0, true}, ICCProfile: testICC, SRGB: ri, Gamma: 45455, Chromaticities: chrm}, BT2100, TransferPQ, nil},
		{"sRGB over gAMA and cHRM", Color{SRGB: ri, Gamma: 100000, Chromaticities: bt2020}, BT709, TransferSRGB, nil},
		{"iCCP", Color{ICCProfile: testICC, SRGB: ri}, 0, 0, UnsupportedError("")},
		{"gAMA", Color{Gamma: 45455}, 0, 0, UnsupportedError("")},
		{"cHRM", Color{Chromaticities: chrm}, 0, 0, UnsupportedError("")},
		{"narrow range", Color{CICP: &CICP{9, 16, 0, false}}, 0, 0, UnsupportedError("")},
		{"BT.709 transfer", Color{CICP: &CICP{1, 1, 0, true}}, 0, 0, UnsupportedError("")},
		{"linear", Color{CICP: &CICP{1, 8, 0, true}}, 0, 0, UnsupportedError("")},
		{"unknown primaries", Color{CICP: &CICP{2, 16, 0, true}}, 0, 0, UnsupportedError("")},
		{"matrix", Color{CICP: &CICP{9, 16, 9, true}}, 0, 0, FormatError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, tf, err := tt.color.Space()
			if p != tt.p || tf != tt.t || reflect.TypeOf(err) != reflect.TypeOf(tt.err) {
				t.Errorf("Space() = %v, %v, %v, want %v, %v, %T", p, tf, err, tt.p, tt.t, tt.err)
			}
		})
	}
}

func TestLinear(t *testing.T) {
	b, _ := testFile(apngtest.Format{ColorType: 6, Depth: 16}, false, hlgChunk)
	m := decode(t, b)
	checkLinear(t, m)
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	// Alpha is dropped: the colour of each pixel is taken as stored.
	want, err := hdrcolor.FromHLG(opaque(m.Pixels.(*image.NRGBA64)), hdrcolor.BT2100, ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l.Pix, want.Pix) {
		t.Error("Linear of an image with alpha is not that of its colour")
	}
	for _, bad := range [][2]float64{{0, 1000}, {203, 0}, {203, 1e8}} {
		if _, err := m.Linear(bad[0], bad[1]); err == nil {
			t.Errorf("Linear(%g, %g) succeeded", bad[0], bad[1])
		}
	}
	if _, err := (&Image{}).Linear(ReferenceWhite, DefaultHLGPeak); err == nil {
		t.Error("Linear of an Image without pixels succeeded")
	}
	m.Color = Color{ICCProfile: testICC}
	if _, err := m.Linear(ReferenceWhite, DefaultHLGPeak); reflect.TypeOf(err) != reflect.TypeOf(UnsupportedError("")) {
		t.Errorf("Linear with an ICC profile returned %v, want an UnsupportedError", err)
	}
	// An SDR image has the same linear rendition as image/png's pixels in
	// sRGB, whatever its bit depth.
	sdr, _ := testFile(apngtest.Format{ColorType: 3, Depth: 2}, true, srgbChunk)
	checkLinear(t, decode(t, sdr))
}

// TestLinearPQRamp checks every 16-bit PQ code value against the EOTF of
// ITU-R BT.2100, Table 4, and that high bit depth alone is not HDR.
func TestLinearPQRamp(t *testing.T) {
	g := image.NewGray16(image.Rect(0, 0, 256, 256))
	for i := range 65536 {
		g.SetGray16(i%256, i/256, color.Gray16{uint16(i)})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, g); err != nil {
		t.Fatal(err)
	}
	sdr := decode(t, buf.Bytes())
	if _, tf, _ := sdr.Color.Space(); tf.HDR() {
		t.Errorf("a 16-bit image without colour chunks is %v, want SDR", tf)
	}
	b := apngtest.File(append([]chunk{apngtest.IHDR(256, 256, apngtest.Format{Depth: 16}), pqChunk},
		apngtest.IDAT(apngtest.ImageData(g, apngtest.Format{Depth: 16})), apngtest.IEND())...)
	m := decode(t, b)
	if _, tf, _ := m.Color.Space(); tf != TransferPQ || !tf.HDR() {
		t.Fatalf("transfer function %v, want PQ", tf)
	}
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 65536 {
		want := float32(hdrcolor.PQToLuminance(float64(i)/65535) / ReferenceWhite)
		if r, g, b := l.RGB(i%256, i/256); r != want || g != want || b != want {
			t.Fatalf("code value %d is (%g, %g, %g), want %g", i, r, g, b, want)
		}
	}
	if r, _, _ := l.RGB(255, 255); r != 10000/ReferenceWhite {
		t.Errorf("PQ peak is %g, want %g", r, 10000/ReferenceWhite)
	}
}
