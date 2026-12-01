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

//go:build interop

package interop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
)

// jxlImageWant returns the channels that jxl.EncodeImage documents for
// m, and their bit depth: the colour of an *image.NRGBA, *image.NRGBA64,
// *image.NYCbCrA or *image.Paletted not multiplied by alpha, that of any
// other image multiplied by it, as its RGBA method returns it; one
// channel of colour if every pixel is grey and three otherwise; alpha
// only if a pixel is not opaque; and 8 bits if every sample is an 8-bit
// one multiplied by 257.
func jxlImageWant(m image.Image) (want [][]int32, bits uint32, associated bool) {
	b := m.Bounds()
	straight := false
	switch m.(type) {
	case *image.NRGBA, *image.NRGBA64, *image.NYCbCrA, *image.Paletted:
		straight = true
	}
	s := make([][]int32, 4)
	gray, opaque, deep := true, true, false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.At(x, y)
			r, g, bl, a := c.RGBA()
			if straight {
				switch c := c.(type) {
				case color.NRGBA:
					r, g, bl, a = uint32(c.R)*257, uint32(c.G)*257, uint32(c.B)*257, uint32(c.A)*257
				case color.NYCbCrA:
					r, g, bl, _ = c.YCbCr.RGBA()
					a = uint32(c.A) * 257
				default:
					n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
					r, g, bl, a = uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)
				}
			}
			for i, v := range []uint32{r, g, bl, a} {
				s[i] = append(s[i], int32(v))
				deep = deep || v%257 != 0
			}
			gray = gray && r == g && g == bl
			opaque = opaque && a == 0xffff
		}
	}
	want = s[:3]
	if gray {
		want = s[:1]
	}
	if !opaque {
		want = append(want, s[3])
	}
	bits = 16
	if !deep {
		bits = 8
		for _, p := range want {
			for i := range p {
				p[i] /= 257
			}
		}
	}
	return want, bits, !opaque && !straight
}

// jxlDeepImages returns 16-bit images made from the corpus images of at
// most 128 × 128 pixels whose samples need 16 bits: each colour and
// alpha shifted up and given low bits that vary, in greyscale, not
// multiplied by alpha, and multiplied by it.
func jxlDeepImages() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx()*b.Dy() > 128*128 {
			continue
		}
		low := func(x, y, i int) uint16 { return uint16((x*31 + y*17 + i*7) & 0xff) }
		var m image.Image
		switch src := c.Image.(type) {
		case *image.Gray:
			g := image.NewGray16(b)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					g.SetGray16(x, y, color.Gray16{uint16(src.GrayAt(x, y).Y)<<8 | low(x, y, 0)})
				}
			}
			m = g
		case *image.RGBA:
			p := image.NewRGBA64(b)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					v := src.RGBAAt(x, y)
					a := uint16(v.A)<<8 | low(x, y, 3)
					// The colour multiplied by alpha stays at most alpha.
					ch := func(c uint8, i int) uint16 { return min(uint16(c)<<8|low(x, y, i), a) }
					p.SetRGBA64(x, y, color.RGBA64{ch(v.R, 0), ch(v.G, 1), ch(v.B, 2), a})
				}
			}
			m = p
		default:
			n := image.NewNRGBA64(b)
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					v := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
					a := uint16(0xffff)
					if v.A != 255 {
						a = uint16(v.A)<<8 | low(x, y, 3)
					}
					n.SetNRGBA64(x, y, color.NRGBA64{uint16(v.R)<<8 | low(x, y, 0), uint16(v.G)<<8 | low(x, y, 1), uint16(v.B)<<8 | low(x, y, 2), a})
				}
			}
			m = n
		}
		cs = append(cs, imagetest.Case{Name: c.Name + "-16", Kind: c.Kind, Image: m})
	}
	return cs
}

// TestJXLEncodeImageDjxl encodes the corpus images with jxl.EncodeImage,
// as they are and, from those of at most 128 × 128 pixels, in 16 bits,
// and jxlLargeImage, which spans several LF groups, with a part of it at
// odd bounds. jxlinfo must read each file as the Go packages read it, and
// djxl must decode the samples that jxl.EncodeImage documents.
func TestJXLEncodeImageDjxl(t *testing.T) {
	large := jxlLargeImage(t)
	cases := append(imagetest.Corpus(), jxlDeepImages()...)
	cases = append(cases,
		imagetest.Case{Name: "large-2049x1187", Image: large},
		imagetest.Case{Name: "part-515x1031", Image: large.(*image.NRGBA).SubImage(image.Rect(1, 2, 1+515, 2+1031))},
	)
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			want, bits, associated := jxlImageWant(c.Image)
			var buf bytes.Buffer
			if err := jxl.EncodeImage(&buf, c.Image, nil); err != nil {
				t.Fatalf("EncodeImage: %v", err)
			}
			p, err := parseJXL(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			m := &p.headers.Metadata
			if m.BitDepth.BitsPerSample != bits {
				t.Errorf("%d bits, want %d", m.BitDepth.BitsPerSample, bits)
			}
			if n := len(m.ExtraChannels); n > 0 && m.ExtraChannels[0].AlphaAssociated != associated {
				t.Errorf("alpha associated %v, want %v", m.ExtraChannels[0].AlphaAssociated, associated)
			}
			b := c.Image.Bounds()
			checkJXLEncoded(t, buf.Bytes(), want, b.Dx(), b.Dy(), bits)
		})
	}
}

// TestJXLEncodeImageGroupsDjxl encodes a corpus image with alpha of odd
// bounds with jxl.EncodeImage in groups of each size, which djxl must
// decode as TestJXLEncodeImageDjxl checks.
func TestJXLEncodeImageGroupsDjxl(t *testing.T) {
	large := jxlLargeImage(t).(*image.NRGBA)
	b := large.Rect
	m := image.NewRGBA(b)
	for y := range b.Dy() {
		for x := range b.Dx() {
			v := large.NRGBAAt(x, y)
			v.A = uint8(255 - (x*3+y*5)%97)
			m.Set(x, y, v)
		}
	}
	part := m.SubImage(image.Rect(3, 1, 3+1029, 1+517))
	want, bits, _ := jxlImageWant(part)
	for _, dim := range []int{128, 256, 512, 1024} {
		t.Run(fmt.Sprint(dim), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := jxl.EncodeImage(&buf, part, &jxl.ModularOptions{GroupDim: dim}); err != nil {
				t.Fatalf("EncodeImage: %v", err)
			}
			p, err := parseJXL(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if got := p.frames[0].Dimensions.GroupDim; got != uint32(dim) {
				t.Fatalf("groups of %d", got)
			}
			checkJXLEncoded(t, buf.Bytes(), want, part.Bounds().Dx(), part.Bounds().Dy(), bits)
		})
	}
}
