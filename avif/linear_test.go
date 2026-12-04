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
	"bytes"
	"errors"
	"image"
	"image/color"
	"reflect"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// decodeHDRFixture returns the HDRImage that DecodeHDR returns for the
// file name under testdata.
func decodeHDRFixture(t *testing.T, name string) *HDRImage {
	t.Helper()
	m, err := DecodeHDR(bytes.NewReader(readFixture(t, name)))
	if err != nil {
		t.Fatalf("DecodeHDR: %v", err)
	}
	return m
}

// opaque returns the colour of m, which has straight alpha, without it.
func opaque(m *image.NRGBA64) *image.NRGBA64 {
	out := image.NewNRGBA64(m.Rect)
	copy(out.Pix, m.Pix)
	for i := 6; i < len(out.Pix); i += 8 {
		out.Pix[i], out.Pix[i+1] = 0xff, 0xff
	}
	return out
}

// TestLinear checks that Linear converts the Pixels of the fixtures by
// the transfer function and primaries of their colour description, as
// internal/hdrcolor converts them, taking the colour of a translucent
// pixel without its alpha, and the errors it returns.
func TestLinear(t *testing.T) {
	for _, tc := range []struct {
		name    string
		convert func(src image.Image) (*hdrcolor.Image, error)
		p       Primaries
	}{
		{"pq-alpha-clli.avif", func(src image.Image) (*hdrcolor.Image, error) {
			return hdrcolor.FromPQ(src, hdrcolor.BT2100, 100)
		}, BT2100},
		{"hlg.avif", func(src image.Image) (*hdrcolor.Image, error) {
			return hdrcolor.FromHLG(src, hdrcolor.BT2100, 100, 2000)
		}, BT2100},
		{"p3-10bit-limited.avif", func(src image.Image) (*hdrcolor.Image, error) {
			return hdrcolor.FromSRGB(src, hdrcolor.DisplayP3)
		}, DisplayP3},
		{"opaque-420.avif", func(src image.Image) (*hdrcolor.Image, error) {
			return hdrcolor.FromSRGB(src, hdrcolor.BT709)
		}, BT709},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := decodeHDRFixture(t, tc.name)
			l, err := m.Linear(100, 2000)
			if err != nil {
				t.Fatal(err)
			}
			src := m.Pixels
			if n, ok := src.(*image.NRGBA64); ok {
				src = opaque(n)
			}
			want, err := tc.convert(src)
			if err != nil {
				t.Fatal(err)
			}
			if l.Primaries != tc.p || l.Rect != want.Rect || l.Stride != want.Stride || !reflect.DeepEqual(l.Pix, want.Pix) {
				t.Errorf("Linear returned %v samples of %v that are not those of internal/hdrcolor", l.Rect, l.Primaries)
			}
			if l.Bounds() != m.Pixels.Bounds() {
				t.Errorf("Bounds() = %v, want %v", l.Bounds(), m.Pixels.Bounds())
			}
			r, g, b := l.RGB(1, 2)
			if i := l.Stride*2 + 3; r != l.Pix[i] || g != l.Pix[i+1] || b != l.Pix[i+2] {
				t.Errorf("RGB(1, 2) = %g, %g, %g, not the samples at its offset", r, g, b)
			}
		})
	}

	m := decodeHDRFixture(t, "pq.avif")
	for _, bad := range [][2]float64{{0, 1000}, {203, 0}, {203, 1e8}, {1e8, 1000}} {
		if _, err := m.Linear(bad[0], bad[1]); err == nil {
			t.Errorf("Linear(%g, %g) succeeded", bad[0], bad[1])
		}
	}
	if _, err := (&HDRImage{}).Linear(ReferenceWhite, DefaultHLGPeak); err == nil {
		t.Error("Linear of an HDRImage without pixels succeeded")
	}
	if _, err := (&HDRImage{Pixels: image.NewNRGBA64(image.Rect(1, 1, 1, 4)), Color: m.Color}).Linear(ReferenceWhite, DefaultHLGPeak); err == nil {
		t.Error("Linear of empty pixels succeeded")
	}
	var ue UnsupportedError
	if _, err := decodeHDRFixture(t, "metadata.avif").Linear(ReferenceWhite, DefaultHLGPeak); !errors.As(err, &ue) {
		t.Errorf("Linear with an ICC profile returned %v, want an UnsupportedError", err)
	}
	m.Color.CICP.TransferCharacteristics = 1
	if _, err := m.Linear(ReferenceWhite, DefaultHLGPeak); !errors.As(err, &ue) {
		t.Errorf("Linear of the BT.709 transfer characteristics returned %v, want an UnsupportedError", err)
	}
}

// hugeImage is an image whose bounds are too large for the samples of a
// LinearImage to be counted, and whose pixels must not be read.
type hugeImage struct{ t *testing.T }

func (m hugeImage) ColorModel() color.Model { return color.NRGBA64Model }
func (m hugeImage) Bounds() image.Rectangle { return image.Rect(0, 0, 1<<30, 1<<30) }
func (m hugeImage) At(x, y int) color.Color {
	m.t.Fatal("Linear read a pixel of an image too large to convert")
	return nil
}

// TestLinearTooLarge checks that Linear returns an UnsupportedError,
// before it reads a pixel, for an image whose samples would take more
// bytes than an int counts.
func TestLinearTooLarge(t *testing.T) {
	m := &HDRImage{Pixels: hugeImage{t}, Color: Color{CICP: CICP{9, 16, 9, true}}}
	var ue UnsupportedError
	if _, err := m.Linear(ReferenceWhite, DefaultHLGPeak); !errors.As(err, &ue) {
		t.Errorf("Linear: %v, want an UnsupportedError", err)
	}
}

// TestLinearSDRRendition checks the explicit path from an HDR image to
// SDR, ToneMap, ConvertPrimaries and SRGB, and that PQ and HLG encode the
// linear rendition again, PQ giving back the samples of a PQ image within
// rounding.
func TestLinearSDRRendition(t *testing.T) {
	m := decodeHDRFixture(t, "pq-alpha-clli.avif")
	l, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	pq, n, err := l.PQ(ReferenceWhite)
	if err != nil || n != 0 {
		t.Fatalf("PQ: %d clipped, %v", n, err)
	}
	src := m.Pixels.(*image.NRGBA64)
	for y := range src.Rect.Dy() {
		for x := range src.Rect.Dx() {
			c, w := pq.RGBA64At(x, y), src.NRGBA64At(x, y)
			if d := max(diff(c.R, w.R), diff(c.G, w.G), diff(c.B, w.B)); d > 1 {
				t.Fatalf("pixel (%d, %d) is %v after PQ, want the colour of %v", x, y, c, w)
			}
		}
	}
	headroom := float64(m.Color.ContentLightLevel.MaxCLL) / ReferenceWhite
	if err := l.ToneMap(headroom); err != nil {
		t.Fatal(err)
	}
	if err := l.ConvertPrimaries(BT709); err != nil {
		t.Fatal(err)
	}
	if l.Primaries != BT709 {
		t.Errorf("Primaries %v after ConvertPrimaries", l.Primaries)
	}
	if out, _, err := l.SRGB(); err != nil || !out.Opaque() || out.Rect != src.Rect {
		t.Errorf("SRGB returned %v, %v", out.Rect, err)
	}
	if _, _, err := l.HLG(ReferenceWhite, DefaultHLGPeak); err != nil {
		t.Error(err)
	}
	if err := l.ToneMap(0.5); err == nil {
		t.Error("ToneMap(0.5) succeeded")
	}
	if err := l.ConvertPrimaries(0); err == nil || l.Primaries != BT709 {
		t.Errorf("ConvertPrimaries(0): %v, primaries %v", err, l.Primaries)
	}
	if _, _, err := l.PQ(0); err == nil {
		t.Error("PQ(0) succeeded")
	}
}

func diff(a, b uint16) int { return max(int(a)-int(b), int(b)-int(a)) }

// TestPublicError checks that the errors of internal/hdrcolor are
// returned as the package's own.
func TestPublicError(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct{ in, want error }{
		{hdrcolor.UnsupportedError("a"), UnsupportedError("a")},
		{errors.New("hdrcolor: b"), errors.New("avif: b")},
		{other, other},
		{nil, nil},
	} {
		if got := publicError(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("publicError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
