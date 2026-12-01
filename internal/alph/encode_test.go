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

package alph

import (
	"bytes"
	"image"
	"image/color"
	"io"
	"testing"

	xvp8l "golang.org/x/image/vp8l"

	"manael.org/x/image/internal/imagetest"
)

// decode returns the alpha values that d holds for a width × height image,
// decoded as golang.org/x/image/webp decodes an 'ALPH' chunk with
// compression: golang.org/x/image/vp8l reads the image-stream behind a
// synthesized VP8L header, and the values are its green channel.
func decode(t *testing.T, d *Data, width, height int) []uint8 {
	t.Helper()
	if d.Filtering != FilterNone {
		t.Fatalf("filtering method %d, want %d", d.Filtering, FilterNone)
	}
	switch d.Compression {
	case CompressionNone:
		return d.Bitstream
	case CompressionLossless:
	default:
		t.Fatalf("compression method %d", d.Compression)
	}
	bits := uint64(0x2f) | uint64(width-1)<<8 | uint64(height-1)<<22
	header := []byte{byte(bits), byte(bits >> 8), byte(bits >> 16), byte(bits >> 24), byte(bits >> 32)}
	m, err := xvp8l.Decode(io.MultiReader(bytes.NewReader(header), bytes.NewReader(d.Bitstream)))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	pix := m.(*image.NRGBA).Pix
	alpha := make([]uint8, len(pix)/4)
	for i := range alpha {
		alpha[i] = pix[4*i+1]
	}
	return alpha
}

// TestEncodeCorpus encodes the alpha of every corpus image that has one and
// checks that it decodes exactly.
func TestEncodeCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		a := Plane(c.Image)
		if a == nil {
			if !imagetest.Opaque(c.Image) {
				t.Errorf("%s: Plane returned nil for an image with alpha", c.Name)
			}
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			b := c.Image.Bounds()
			d, err := Encode(a, b.Dx(), b.Dy())
			if err != nil {
				t.Fatal(err)
			}
			if got := decode(t, d, b.Dx(), b.Dy()); !bytes.Equal(got, a) {
				t.Error("decoded alpha differs")
			}
			t.Logf("compression %d, %d bytes for %d values", d.Compression, len(d.Bitstream), len(a))
		})
	}
}

// TestEncodeRaw checks that values which compression does not make smaller
// are stored raw: a single value, and a few values without repetition.
func TestEncodeRaw(t *testing.T) {
	for _, a := range [][]uint8{{0x80}, {0, 0x55, 0xaa, 0xff}} {
		d, err := Encode(a, len(a), 1)
		if err != nil {
			t.Fatal(err)
		}
		if d.Compression != CompressionNone || !bytes.Equal(d.Bitstream, a) {
			t.Errorf("Encode(%v) = compression %d, %v; want raw", a, d.Compression, d.Bitstream)
		}
	}
	d, err := Encode(make([]uint8, 64*64), 64, 64)
	if err != nil {
		t.Fatal(err)
	}
	if d.Compression != CompressionLossless {
		t.Errorf("a transparent 64x64 plane is stored raw")
	}
}

func TestEncodeInvalid(t *testing.T) {
	if _, err := Encode(make([]uint8, 5), 2, 2); err == nil {
		t.Error("Encode of 5 values for 2x2 succeeded")
	}
}

// TestPlane checks the alpha of each image type, including types that
// Plane reads through color.NRGBAModel and a sub-image, and that an image
// whose 8-bit alpha is 255 everywhere has none.
func TestPlane(t *testing.T) {
	r := image.Rect(0, 0, 5, 3)
	want := make([]uint8, 15)
	for i := range want {
		want[i] = uint8(i * 18)
	}
	at := func(x, y int) uint8 { return want[y*5+x] }

	nrgba := image.NewNRGBA(r)
	rgba := image.NewRGBA(r)
	alpha := image.NewAlpha(r)
	nycc := image.NewNYCbCrA(r, image.YCbCrSubsampleRatio420)
	nrgba64 := image.NewNRGBA64(r)
	rgba64 := image.NewRGBA64(r)
	for y := range 3 {
		for x := range 5 {
			a := at(x, y)
			nrgba.SetNRGBA(x, y, color.NRGBA{200, 100, 50, a})
			rgba.SetRGBA(x, y, color.RGBA{a / 2, a / 3, 0, a})
			alpha.SetAlpha(x, y, color.Alpha{a})
			nycc.A[nycc.AOffset(x, y)] = a
			nrgba64.SetNRGBA64(x, y, color.NRGBA64{A: uint16(a)<<8 | uint16(a)})
			rgba64.SetRGBA64(x, y, color.RGBA64{A: uint16(a) << 8})
		}
	}
	for name, m := range map[string]image.Image{
		"nrgba": nrgba, "rgba": rgba, "alpha": alpha, "nycbcra": nycc,
		"nrgba64": nrgba64, "rgba64": rgba64,
	} {
		if got := Plane(m); !bytes.Equal(got, want) {
			t.Errorf("%s: Plane = %v, want %v", name, got, want)
		}
	}

	big := image.NewNRGBA(image.Rect(-2, -1, 8, 6))
	for i := range big.Pix {
		big.Pix[i] = 0xff
	}
	for y := range 3 {
		for x := range 5 {
			big.SetNRGBA(x, y, color.NRGBA{A: at(x, y)})
		}
	}
	if got := Plane(big.SubImage(r)); !bytes.Equal(got, want) {
		t.Errorf("sub-image: Plane = %v, want %v", got, want)
	}

	opaque := image.NewNRGBA64(r)
	for i := range opaque.Pix {
		opaque.Pix[i] = 0xff
	}
	// 16-bit alpha that rounds to 255 in 8 bits.
	opaque.SetNRGBA64(1, 1, color.NRGBA64{A: 0xff80})
	for name, m := range map[string]image.Image{
		"gray":    image.NewGray(r),
		"ycbcr":   image.NewYCbCr(r, image.YCbCrSubsampleRatio420),
		"nrgba64": opaque,
	} {
		if got := Plane(m); got != nil {
			t.Errorf("%s: Plane = %v, want nil", name, got)
		}
	}
}
