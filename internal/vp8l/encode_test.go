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

package vp8l

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"testing"

	xvp8l "golang.org/x/image/vp8l"

	"manael.org/x/image/internal/imagetest"
)

// roundTrip encodes m and decodes it with golang.org/x/image/vp8l, which was
// written independently of this package, and checks that every pixel,
// including the colour of fully transparent ones, comes back exactly.
func roundTrip(t *testing.T, m image.Image) []byte {
	t.Helper()
	data, err := Encode(m)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	got, err := xvp8l.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	d, err := imagetest.Compare(got, m, imagetest.CompareOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Mismatched != 0 {
		t.Fatalf("decoded image: %v", d)
	}
	return data
}

func TestEncodeCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			data := roundTrip(t, c.Image)
			b := c.Image.Bounds()
			t.Logf("%d bytes, %.3f bits/px", len(data), float64(8*len(data))/float64(b.Dx()*b.Dy()))
		})
	}
}

// TestEncodeHeader checks the header fields, RFC 9649, Section 3.4.
func TestEncodeHeader(t *testing.T) {
	for _, tc := range []struct {
		w, h  int
		alpha uint8
	}{
		{1, 1, 0xff},
		{1, 1, 0},
		{16384, 1, 0xff},
		{1, 16384, 0x80},
	} {
		t.Run(fmt.Sprintf("%dx%d-alpha%d", tc.w, tc.h, tc.alpha), func(t *testing.T) {
			m := image.NewNRGBA(image.Rect(0, 0, tc.w, tc.h))
			for i := 3; i < len(m.Pix); i += 4 {
				m.Pix[i] = tc.alpha
			}
			data := roundTrip(t, m)
			if data[0] != signature {
				t.Errorf("signature %#02x, want %#02x", data[0], signature)
			}
			bits := binary.LittleEndian.Uint32(data[1:])
			if w := int(bits&0x3fff) + 1; w != tc.w {
				t.Errorf("width %d, want %d", w, tc.w)
			}
			if h := int(bits>>14&0x3fff) + 1; h != tc.h {
				t.Errorf("height %d, want %d", h, tc.h)
			}
			wantAlpha := uint32(0)
			if tc.alpha != 0xff {
				wantAlpha = 1
			}
			if a := bits >> 28 & 1; a != wantAlpha {
				t.Errorf("alpha_is_used %d, want %d", a, wantAlpha)
			}
			if v := bits >> 29; v != 0 {
				t.Errorf("version %d, want 0", v)
			}
		})
	}
}

func TestEncodeDimensionLimits(t *testing.T) {
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, 0, 1),
		image.Rect(0, 0, 1, 0),
		image.Rect(0, 0, MaxDimension+1, 1),
		image.Rect(0, 0, 1, MaxDimension+1),
	} {
		if _, err := Encode(image.NewNRGBA(r)); err == nil {
			t.Errorf("Encode of a %dx%d image succeeded", r.Dx(), r.Dy())
		}
	}
}

// pattern returns a w × h image with n distinct colours, laid out so that
// each row differs from the one above.
func pattern(w, h, n int, transparent bool) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			k := (x*7 + y*13 + x*y) % n
			c := color.NRGBA{uint8(k * 37), uint8(k * 91), uint8(k * 53), 0xff}
			if transparent && k%3 == 0 {
				c.A = uint8(k)
			}
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// TestEncodeColorIndexing covers each pixel bundling width of RFC 9649,
// Section 3.5.4, Table 3, at its smallest and largest color count, and the
// first count past the color table, at widths that do and do not fill the
// last bundle.
func TestEncodeColorIndexing(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 16, 17, 256, 257} {
		for _, w := range []int{1, 7, 8, 9, 33} {
			t.Run(fmt.Sprintf("colors%d-width%d", n, w), func(t *testing.T) {
				roundTrip(t, pattern(w, 11, n, n%2 == 1))
			})
		}
	}
}

// TestEncodeHiddenColor checks that the colour of fully transparent pixels
// is kept.
func TestEncodeHiddenColor(t *testing.T) {
	m := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := 0; i < len(m.Pix); i += 4 {
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(i), uint8(i/3), uint8(i/7), 0
	}
	roundTrip(t, m)
}

// TestEncodeLongRuns covers backward references of the maximum length and
// over the whole width of the distance codes.
func TestEncodeLongRuns(t *testing.T) {
	t.Run("solid", func(t *testing.T) {
		m := image.NewNRGBA(image.Rect(0, 0, 3000, 7))
		for i := range m.Pix {
			m.Pix[i] = 0x40
		}
		roundTrip(t, m)
	})
	t.Run("repeated-rows", func(t *testing.T) {
		// Noise rows repeated after a gap, so references reach far back.
		m := image.NewNRGBA(image.Rect(0, 0, 5000, 300))
		r := uint32(1)
		for y := range 300 {
			for x := range 5000 {
				if y%100 == 0 {
					r = r*1664525 + 1013904223
					m.Pix[m.PixOffset(x, y)+0] = uint8(r >> 24)
					m.Pix[m.PixOffset(x, y)+1] = uint8(r >> 16)
					m.Pix[m.PixOffset(x, y)+2] = uint8(r >> 8)
					m.Pix[m.PixOffset(x, y)+3] = 0xff
				} else {
					copy(m.Pix[m.PixOffset(x, y):][:4], m.Pix[m.PixOffset(x, y/100*100):][:4])
				}
			}
		}
		roundTrip(t, m)
	})
	t.Run("beyond-window", func(t *testing.T) {
		// More pixels than the ring of chain links holds. The last rows
		// repeat the first ones from further back than any distance code
		// reaches, and the rows between repeat them from within reach.
		const w, h = 1100, 1000
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		r := uint32(1)
		for y := range h {
			for x := range w {
				o := m.PixOffset(x, y)
				switch {
				case y < 40:
					r = r*1664525 + 1013904223
					m.Pix[o], m.Pix[o+1], m.Pix[o+2], m.Pix[o+3] = uint8(r>>24), uint8(r>>16), uint8(r>>8), 0xff
				case y >= h-40:
					copy(m.Pix[o:o+4], m.Pix[m.PixOffset(x, y-(h-40)):])
				default:
					copy(m.Pix[o:o+4], m.Pix[m.PixOffset(x, y%40):])
				}
			}
		}
		roundTrip(t, m)
	})
}

// TestEncodeImageTypes checks the conversion of every image type the
// encoder reads, against color.NRGBAModel.
func TestEncodeImageTypes(t *testing.T) {
	src := pattern(23, 17, 1000, true)
	rgba := image.NewRGBA(src.Bounds())
	gray := image.NewGray(src.Bounds())
	paletted := image.NewPaletted(src.Bounds(), color.Palette{color.Black, color.White, color.NRGBA{1, 2, 3, 4}})
	for y := range 17 {
		for x := range 23 {
			rgba.Set(x, y, src.At(x, y))
			gray.Set(x, y, src.At(x, y))
			paletted.SetColorIndex(x, y, uint8((x+y)%3))
		}
	}
	for name, m := range map[string]image.Image{
		"nrgba":    src,
		"rgba":     rgba,
		"gray":     gray,
		"paletted": paletted,
		"sub":      src.SubImage(image.Rect(3, 2, 20, 15)),
		"sub-rgba": rgba.SubImage(image.Rect(3, 2, 20, 15)),
	} {
		t.Run(name, func(t *testing.T) { roundTrip(t, m) })
	}
}

// TestUnpremultiply checks the conversion of *image.RGBA against
// color.NRGBAModel for every alpha and a spread of colour values.
func TestUnpremultiply(t *testing.T) {
	for a := range 256 {
		for c := 0; c <= a; c += 1 + a/16 {
			in := color.RGBA{uint8(c), uint8(c / 2), uint8(a - c), uint8(a)}
			want := color.NRGBAModel.Convert(in).(color.NRGBA)
			got := unpremultiply(in.R, in.G, in.B, in.A)
			if got != argbOf(want.A, want.R, want.G, want.B) {
				t.Fatalf("unpremultiply(%v) = %#08x, want %v", in, got, want)
			}
		}
	}
}

func FuzzEncode(f *testing.F) {
	f.Add(uint8(3), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add(uint8(1), []byte{0, 0, 0, 0})
	f.Add(uint8(16), bytes.Repeat([]byte{0xff, 0, 0x80, 0x7f}, 64))
	f.Fuzz(func(t *testing.T, width uint8, pix []byte) {
		w := int(width)%64 + 1
		h := len(pix) / 4 / w
		if h == 0 || h > 64 {
			return
		}
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		copy(m.Pix, pix)
		roundTrip(t, m)
	})
}
