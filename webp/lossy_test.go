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

package webp

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/imagetest"
)

// encodeLossyFile encodes m with encodeLossy and writeContainer.
func encodeLossyFile(t *testing.T, m image.Image, quality int) (*stillImage, []byte) {
	t.Helper()
	s, err := encodeLossy(m, quality)
	if err != nil {
		t.Fatalf("encodeLossy: %v", err)
	}
	var buf bytes.Buffer
	if err := writeContainer(&buf, s); err != nil {
		t.Fatalf("writeContainer: %v", err)
	}
	return s, buf.Bytes()
}

// TestEncodeLossyCorpus decodes the lossy encoding of every corpus image
// with golang.org/x/image/webp. An opaque image must be written in the
// simple format and decode to *image.YCbCr; any other must carry its
// alpha, decode to *image.NYCbCrA, and keep every alpha value. Colour must
// pass the floors of the interoperability tests.
func TestEncodeLossyCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			s, data := encodeLossyFile(t, c.Image, 75)
			got, err := xwebp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			opaque := imagetest.Opaque(c.Image)
			switch got.(type) {
			case *image.YCbCr:
				if !opaque {
					t.Error("an image with alpha decoded without it")
				}
			case *image.NYCbCrA:
				if opaque {
					t.Error("an opaque image decoded with alpha")
				}
			default:
				t.Errorf("decoded to %T", got)
			}
			if opaque != (s.alpha == nil) {
				t.Errorf("opaque %v, but alpha chunk present %v", opaque, s.alpha != nil)
			}
			d, err := imagetest.Compare(got, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true})
			if err != nil {
				t.Fatal(err)
			}
			if d.MaxDelta[3] != 0 {
				t.Errorf("alpha differs by up to %d", d.MaxDelta[3])
			}
			psnr, err := imagetest.PSNR(c.Image, got)
			if err != nil {
				t.Fatal(err)
			}
			// golang.org/x/image/webp converts to RGB with the full-range
			// JFIF equations rather than the BT.601 ones of the encoder,
			// which costs 4 to 6 dB, so the floor is below the 22 dB of
			// the interoperability tests.
			if psnr < 18 {
				t.Errorf("PSNR %.2f dB, want at least 18 dB", psnr)
			}
			t.Logf("%d bytes, PSNR %.2f dB", len(data), psnr)
		})
	}
}

// TestEncodeLossyAlpha checks alpha that is entirely 0, entirely one other
// value and all 256 values, at sizes from one pixel, where the raw values
// are smaller than any compressed stream, upwards. Every alpha value must
// survive golang.org/x/image/webp.
func TestEncodeLossyAlpha(t *testing.T) {
	for _, tc := range []struct {
		name  string
		w, h  int
		alpha func(x, y int) uint8
		raw   bool
	}{
		{"1x1-half", 1, 1, func(int, int) uint8 { return 0x80 }, true},
		{"1x1-transparent", 1, 1, func(int, int) uint8 { return 0 }, true},
		{"2x2-distinct", 2, 2, func(x, y int) uint8 { return uint8(85 * (2*y + x)) }, true},
		{"transparent", 33, 17, func(int, int) uint8 { return 0 }, false},
		{"translucent", 33, 17, func(int, int) uint8 { return 0x40 }, false},
		{"all-values", 64, 4, func(x, y int) uint8 { return uint8(64*y + x) }, false},
		{"tall", 1, 300, func(_, y int) uint8 { return uint8(y) }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			for y := range tc.h {
				for x := range tc.w {
					m.SetNRGBA(x, y, color.NRGBA{uint8(9 * x), uint8(5 * y), 0x80, tc.alpha(x, y)})
				}
			}
			s, data := encodeLossyFile(t, m, 75)
			if raw := s.alpha.compression == alphaCompressionNone; raw != tc.raw {
				t.Errorf("raw alpha %v, want %v", raw, tc.raw)
			}
			got, err := xwebp.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			d, err := imagetest.Compare(got, m, imagetest.CompareOptions{IgnoreHiddenColor: true})
			if err != nil {
				t.Fatal(err)
			}
			if d.MaxDelta[3] != 0 {
				t.Errorf("alpha differs by up to %d", d.MaxDelta[3])
			}
		})
	}
}

// TestEncodeLossyPremultiplied checks that *image.RGBA, whose colour is
// premultiplied, is coded as the same straight colour as the
// *image.NRGBA that color.NRGBAModel converts it to.
func TestEncodeLossyPremultiplied(t *testing.T) {
	var src image.Image
	for _, c := range imagetest.Corpus() {
		if c.Name == "alpha-premultiplied" {
			src = c.Image
		}
	}
	rgba, ok := src.(*image.RGBA)
	if !ok {
		t.Fatalf("alpha-premultiplied is %T, want *image.RGBA", src)
	}
	nrgba := image.NewNRGBA(rgba.Rect)
	for y := rgba.Rect.Min.Y; y < rgba.Rect.Max.Y; y++ {
		for x := rgba.Rect.Min.X; x < rgba.Rect.Max.X; x++ {
			nrgba.Set(x, y, rgba.At(x, y))
		}
	}
	_, a := encodeLossyFile(t, rgba, 75)
	_, b := encodeLossyFile(t, nrgba, 75)
	if !bytes.Equal(a, b) {
		t.Error("the files differ")
	}
}
