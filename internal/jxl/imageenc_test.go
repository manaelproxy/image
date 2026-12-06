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
	"bytes"
	"image"
	"image/color"
	"testing"

	"manael.org/x/image/internal/jxlcontainer"
)

// wantImage returns the samples that EncodeImage documents for m, read
// pixel by pixel with At, in 16 bits: red, green, blue and alpha, the
// colour not multiplied by alpha if straight is set.
func wantImage(m image.Image, straight bool) [4][]uint16 {
	b := m.Bounds()
	var s [4][]uint16
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.At(x, y)
			var v [4]uint32
			switch c := c.(type) {
			case color.NRGBA:
				if straight {
					v = [4]uint32{uint32(c.R) * 257, uint32(c.G) * 257, uint32(c.B) * 257, uint32(c.A) * 257}
					break
				}
				v[0], v[1], v[2], v[3] = c.RGBA()
			case color.NRGBA64:
				if straight {
					v = [4]uint32{uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)}
					break
				}
				v[0], v[1], v[2], v[3] = c.RGBA()
			case color.NYCbCrA:
				v[0], v[1], v[2], _ = c.YCbCr.RGBA()
				v[3] = uint32(c.A) * 257
			default:
				if straight {
					n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
					v = [4]uint32{uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)}
					break
				}
				v[0], v[1], v[2], v[3] = c.RGBA()
			}
			for i := range s {
				s[i] = append(s[i], uint16(v[i]))
			}
		}
	}
	return s
}

// encodedImage is what a file that EncodeImage or EncodeLossyImage wrote
// holds: its level, its headers and the image that Decode decodes from
// it, and its size in bytes.
type encodedImage struct {
	level   int
	headers *Headers
	img     *Image
	size    int
}

// encodeImage encodes m with EncodeImage and the options opts, and decodes
// the file it writes with decodeFile.
func encodeImage(t testing.TB, m image.Image, opts *ModularOptions) *encodedImage {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeImage(&buf, m, opts); err != nil {
		t.Fatalf("EncodeImage: %v", err)
	}
	return decodeFile(t, buf.Bytes())
}

// decodeFile decodes a file that an encoder of the package wrote, of a
// single frame, with jxlcontainer.Reader and Decode, and checks that it
// is a bare codestream at level 5 and in a container otherwise.
func decodeFile(t testing.TB, data []byte) *encodedImage {
	t.Helper()
	p, err := parseFile(data)
	if err != nil {
		t.Fatalf("parseFile: %v", err)
	}
	level := p.z.Level()
	if (p.z.Kind() == jxlcontainer.Naked) != (level == 5) {
		t.Errorf("a file of kind %v at level %d", p.z.Kind(), level)
	}
	switch len(p.frames) {
	case 1:
		f := &p.frames[0].Header
		if f.Type != RegularFrame || !f.IsLast || f.Flags&FlagPatches != 0 {
			t.Fatalf("frame of type %d, last %v, flags %#x", f.Type, f.IsLast, f.Flags)
		}
	case 2:
		// A still image may hold its repeated content in a reference
		// frame and draw it onto the one displayed frame.
		a, b := &p.frames[0].Header, &p.frames[1].Header
		if a.Type != ReferenceOnly || !a.SaveBeforeColorTransform || a.SaveAsReference != patchReferenceSlot || a.IsLast ||
			b.Type != RegularFrame || !b.IsLast || b.Flags&FlagPatches == 0 {
			t.Fatalf("frames of type %d/%v slot %d and %d/%v flags %#x", a.Type, a.IsLast, a.SaveAsReference, b.Type, b.IsLast, b.Flags)
		}
	default:
		t.Fatalf("%d frames", len(p.frames))
	}
	img, err := Decode(p.codestream, p.headers, level)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	return &encodedImage{level: level, headers: p.headers, img: img, size: len(data)}
}

// check checks that e holds the samples want of an image of the given
// size, in a greyscale or RGB colour space with or without alpha, of the
// given bits, the alpha associated or not, as the file needs level.
func (e *encodedImage) check(t *testing.T, want [4][]uint16, width, height int, gray, alpha, associated bool, bits uint32, level int) {
	t.Helper()
	chans := e.checkHeaders(t, want, width, height, gray, alpha, associated, bits, level)
	scale := uint16(1)
	if bits == 8 {
		scale = 257
	}
	for i, w := range chans {
		got := e.img.Channels[i].Int
		for j, v := range w {
			if got[j]*scale != v {
				t.Fatalf("channel %d: sample %d at (%d, %d), want %d", i, got[j], j%width, j/width, v/scale)
			}
		}
	}
}

// checkHeaders checks the headers and the level of e as check does, and
// that e holds a channel of the size of the image for each channel that
// the samples want code, which it returns: one of grey or three of
// colour, and then the alpha.
func (e *encodedImage) checkHeaders(t *testing.T, want [4][]uint16, width, height int, gray, alpha, associated bool, bits uint32, level int) [][]uint16 {
	t.Helper()
	m := &e.headers.Metadata
	if e.level != level {
		t.Errorf("level %d, want %d", e.level, level)
	}
	if got := e.headers.Size; got != (Dimensions{uint32(width), uint32(height)}) {
		t.Fatalf("size %v, want %d×%d", got, width, height)
	}
	if got := m.Color.ColorSpace == Gray; got != gray {
		t.Errorf("greyscale %v, want %v", got, gray)
	}
	if m.BitDepth.BitsPerSample != bits {
		t.Errorf("%d bits, want %d", m.BitDepth.BitsPerSample, bits)
	}
	if got := len(m.ExtraChannels) == 1; got != alpha || len(m.ExtraChannels) > 1 {
		t.Fatalf("extra channels %+v, want alpha %v", m.ExtraChannels, alpha)
	}
	if alpha {
		ec := m.ExtraChannels[0]
		if ec.Type != Alpha || ec.BitDepth != m.BitDepth || ec.AlphaAssociated != associated {
			t.Errorf("alpha channel %+v, want %d bits, associated %v", ec, bits, associated)
		}
	}
	var chans [][]uint16
	if gray {
		chans = append(chans, want[0])
	} else {
		chans = append(chans, want[:3]...)
	}
	if alpha {
		chans = append(chans, want[3])
	}
	if len(e.img.Channels) != len(chans) {
		t.Fatalf("%d channels, want %d", len(e.img.Channels), len(chans))
	}
	for i, w := range chans {
		if got := e.img.Channels[i].Int; len(got) != len(w) {
			t.Fatalf("channel %d of %d samples, want %d", i, len(got), len(w))
		}
	}
	return chans
}

// opaqueGray is an opaque image whose colour model is not one of the
// standard library's, of the grey levels of an *image.Gray read with At.
type opaqueGray struct{ *image.Gray }

func (opaqueGray) ColorModel() color.Model {
	return color.ModelFunc(func(c color.Color) color.Color { return c })
}

func TestEncodeImage(t *testing.T) {
	r := image.Rect(-3, 2, 14, 11)
	gray := image.NewGray(r)
	gray16 := image.NewGray16(r)
	deepGray := image.NewGray16(r)
	opaque := image.NewNRGBA(r)
	nrgba := image.NewNRGBA(r)
	grayAlpha := image.NewNRGBA(r)
	rgba := image.NewRGBA(r)
	nrgba64 := image.NewNRGBA64(r)
	deepNRGBA64 := image.NewNRGBA64(r)
	rgba64 := image.NewRGBA64(r)
	alpha := image.NewAlpha(r)
	nycbcra := image.NewNYCbCrA(r, image.YCbCrSubsampleRatio420)
	ycbcr := image.NewYCbCr(r, image.YCbCrSubsampleRatio444)
	pal := color.Palette{color.NRGBA{10, 20, 30, 0}, color.NRGBA{200, 100, 50, 128}, color.RGBA{60, 60, 60, 120}, color.Gray{77}}
	paletted := image.NewPaletted(r, pal)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			k := uint8((x+3)*29 + y*53)
			v := uint16(k)<<8 | uint16(x*7+y)
			gray.SetGray(x, y, color.Gray{k})
			gray16.SetGray16(x, y, color.Gray16{uint16(k) * 257})
			deepGray.SetGray16(x, y, color.Gray16{v})
			opaque.SetNRGBA(x, y, color.NRGBA{k, k ^ 0x55, k + 9, 255})
			// The colour of every pixel, those of alpha 0 included.
			nrgba.SetNRGBA(x, y, color.NRGBA{k, k ^ 0x55, k + 9, k / 3 * 2})
			grayAlpha.SetNRGBA(x, y, color.NRGBA{k, k, k, k ^ 0xf0})
			a := k / 2
			rgba.SetRGBA(x, y, color.RGBA{a / 3, a / 2, a, a})
			nrgba64.SetNRGBA64(x, y, color.NRGBA64{uint16(k) * 257, 257, 0, uint16(k^0x0f) * 257})
			deepNRGBA64.SetNRGBA64(x, y, color.NRGBA64{v, v ^ 0x1234, 0, 0xffff - v})
			rgba64.SetRGBA64(x, y, color.RGBA64{v / 3, v / 2, v / 4, v})
			alpha.SetAlpha(x, y, color.Alpha{k})
			paletted.SetColorIndex(x, y, k%4)
			ycbcr.Y[ycbcr.YOffset(x, y)] = k
			ycbcr.Cb[ycbcr.COffset(x, y)] = k ^ 0x33
			ycbcr.Cr[ycbcr.COffset(x, y)] = 128
			nycbcra.Y[nycbcra.YOffset(x, y)] = k
			nycbcra.A[nycbcra.AOffset(x, y)] = k ^ 0x81
		}
	}
	for i := range nycbcra.Cb {
		nycbcra.Cb[i], nycbcra.Cr[i] = uint8(i*13), uint8(i*7)
	}
	cases := []struct {
		name               string
		m                  image.Image
		straight           bool
		gray, alpha, assoc bool
		bits               uint32
		level              int
	}{
		{"gray", gray, false, true, false, false, 8, 5},
		{"gray16-8bit", gray16, false, true, false, false, 8, 5},
		{"gray16", deepGray, false, true, false, false, 16, 10},
		{"nrgba-opaque", opaque, true, false, false, false, 8, 5},
		{"nrgba", nrgba, true, false, true, false, 8, 5},
		{"nrgba-gray", grayAlpha, true, true, true, false, 8, 5},
		{"rgba", rgba, false, false, true, true, 8, 5},
		{"nrgba64-8bit", nrgba64, true, false, true, false, 8, 5},
		{"nrgba64", deepNRGBA64, true, false, true, false, 16, 10},
		{"rgba64", rgba64, false, false, true, true, 16, 10},
		{"alpha", alpha, false, true, true, true, 8, 5},
		{"paletted", paletted, true, false, true, false, 16, 10},
		{"nycbcra", nycbcra, true, false, true, false, 16, 10},
		{"ycbcr", ycbcr, false, false, false, false, 16, 10},
		{"custom-gray", opaqueGray{gray}, false, true, false, false, 8, 5},
		{"subimage", nrgba.SubImage(image.Rect(0, 3, 7, 4)), true, false, true, false, 8, 5},
		{"pixel", rgba.SubImage(image.Rect(5, 5, 6, 6)), false, false, true, true, 8, 5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := c.m.Bounds()
			want := wantImage(c.m, c.straight)
			e := encodeImage(t, c.m, nil)
			e.check(t, want, b.Dx(), b.Dy(), c.gray, c.alpha, c.assoc, c.bits, c.level)
		})
	}
}

// TestEncodeImageTransparent checks that EncodeImage keeps the colour of
// fully transparent pixels of an image whose colour is not multiplied by
// alpha, and codes the colour 0 for those of one whose colour is.
func TestEncodeImageTransparent(t *testing.T) {
	n := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	copy(n.Pix, []uint8{12, 34, 56, 0, 255, 128, 1, 0})
	e := encodeImage(t, n, nil)
	want := [][]uint16{{12, 255}, {34, 128}, {56, 1}, {0, 0}}
	for i, w := range want {
		if got := e.img.Channels[i].Int; !equal16(got, w) {
			t.Errorf("NRGBA channel %d: %v, want %v", i, got, w)
		}
	}
	if e.headers.Metadata.ExtraChannels[0].AlphaAssociated {
		t.Error("NRGBA with associated alpha")
	}

	r := image.NewRGBA(image.Rect(0, 0, 2, 1))
	copy(r.Pix, []uint8{0, 0, 0, 0, 10, 20, 30, 40})
	e = encodeImage(t, r, nil)
	want = [][]uint16{{0, 10}, {0, 20}, {0, 30}, {0, 40}}
	for i, w := range want {
		if got := e.img.Channels[i].Int; !equal16(got, w) {
			t.Errorf("RGBA channel %d: %v, want %v", i, got, w)
		}
	}
	if !e.headers.Metadata.ExtraChannels[0].AlphaAssociated {
		t.Error("RGBA with unassociated alpha")
	}
}

func equal16(a, b []uint16) bool {
	return bytes.Equal(u16Bytes(a), u16Bytes(b))
}

func u16Bytes(s []uint16) []byte {
	b := make([]byte, 0, 2*len(s))
	for _, v := range s {
		b = append(b, byte(v>>8), byte(v))
	}
	return b
}

// TestLinearRGB checks that linearRGB gives the same light for a sample
// of 8 bits and for that sample multiplied by 257 in 16 bits, the grey
// of a greyscale image in each of R, G and B, and the ends and the
// linear segment of the transfer function of sRGB.
func TestLinearRGB(t *testing.T) {
	m8 := &ImageMetadata{BitDepth: BitDepth{BitsPerSample: 8}}
	m16 := &ImageMetadata{BitDepth: BitDepth{BitsPerSample: 16}}
	var g8, g16 Channel
	for v := range 256 {
		g8.Pix = append(g8.Pix, int32(v))
		g16.Pix = append(g16.Pix, int32(v)*257)
	}
	g8.Width, g8.Height, g16.Width, g16.Height = 256, 1, 256, 1
	a, b := linearRGB(m8, []Channel{g8}), linearRGB(m16, []Channel{g16})
	for c := range a {
		for i := range a[c].Pix {
			if a[c].Pix[i] != b[c].Pix[i] || a[c].Pix[i] != a[0].Pix[i] {
				t.Fatalf("channel %d: %g for %d of 8 bits, %g of 16, %g in channel 0", c, a[c].Pix[i], i, b[c].Pix[i], a[0].Pix[i])
			}
		}
	}
	if p := a[0].Pix; p[0] != 0 || p[255] != 1 || p[10] != float32(10.0/255/12.92) {
		t.Errorf("linear %g, %g and %g for 0, 255 and 10", p[0], p[255], p[10])
	}
}
