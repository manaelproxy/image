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
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// testCorpus returns the corpus images that the tests encode: all of
// them, or under the race detector those smaller than its photograph.
func testCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); !raceEnabled || b.Dx()*b.Dy() < 256*256 {
			cs = append(cs, c)
		}
	}
	return cs
}

// wantModel returns the colour model of the image that Decode returns
// for the file that Encode writes of m: greyscale when every pixel is
// grey and opaque, RGBA when it is opaque or its colour is multiplied by
// alpha, and NRGBA otherwise, of 16 bits when a sample is not an 8-bit
// one multiplied by 257 and of 8 otherwise.
func wantModel(m image.Image) color.Model {
	b := m.Bounds()
	gray, opaque, deep := true, true, false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := m.At(x, y)
			r, g, bl, a := c.RGBA()
			if n, ok := c.(color.NRGBA); ok {
				r, g, bl = uint32(n.R)*0x101, uint32(n.G)*0x101, uint32(n.B)*0x101
			} else if _, ok := m.(*image.Paletted); ok || isStraight(m) {
				n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
				r, g, bl = uint32(n.R), uint32(n.G), uint32(n.B)
			}
			gray = gray && r == g && g == bl
			opaque = opaque && a == 0xffff
			deep = deep || r%0x101 != 0 || g%0x101 != 0 || bl%0x101 != 0 || a%0x101 != 0
		}
	}
	switch {
	case gray && opaque && deep:
		return color.Gray16Model
	case gray && opaque:
		return color.GrayModel
	case (opaque || !isStraight(m)) && deep:
		return color.RGBA64Model
	case opaque || !isStraight(m):
		return color.RGBAModel
	case deep:
		return color.NRGBA64Model
	}
	return color.NRGBAModel
}

// isStraight reports whether the colour of m is not multiplied by alpha.
func isStraight(m image.Image) bool {
	if g, ok := m.(generic); ok {
		m = g.Image
	}
	switch m.(type) {
	case *image.NRGBA, *image.NRGBA64, *image.NYCbCrA, *image.Paletted:
		return true
	}
	return false
}

// TestEncodeLossless encodes the corpus losslessly and checks that Decode
// returns its pixels exactly, in the colour model that wantModel gives,
// and the colour of transparent pixels of an image whose colour is not
// multiplied by alpha.
func TestEncodeLossless(t *testing.T) {
	for _, c := range testCorpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := Encode(&buf, c.Image, &Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			m, err := Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if want := wantModel(c.Image); m.ColorModel() != want {
				t.Errorf("colour model %v, want %v", m.ColorModel(), want)
			}
			b := c.Image.Bounds()
			if m.Bounds() != image.Rect(0, 0, b.Dx(), b.Dy()) {
				t.Fatalf("bounds %v for an image of %v", m.Bounds(), b)
			}
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					want, got := c.Image.At(x, y), m.At(x-b.Min.X, y-b.Min.Y)
					if isStraight(c.Image) {
						// The colour of transparent pixels is kept too.
						if w, g := nrgba64(want), nrgba64(got); w != g {
							t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, g, w)
						}
						continue
					}
					r0, g0, b0, a0 := want.RGBA()
					r1, g1, b1, a1 := got.RGBA()
					if [4]uint32{r0, g0, b0, a0} != [4]uint32{r1, g1, b1, a1} {
						t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, got, want)
					}
				}
			}
		})
	}
}

// nrgba64 returns the colour c of an image whose colour is not
// multiplied by alpha in 16 bits, transparent colour included, which
// color.NRGBA64Model makes 0.
func nrgba64(c color.Color) color.NRGBA64 {
	switch c := c.(type) {
	case color.NRGBA:
		return color.NRGBA64{uint16(c.R) * 0x101, uint16(c.G) * 0x101, uint16(c.B) * 0x101, uint16(c.A) * 0x101}
	case color.NRGBA64:
		return c
	case color.NYCbCrA:
		r, g, b, _ := c.YCbCr.RGBA()
		return color.NRGBA64{uint16(r), uint16(g), uint16(b), uint16(c.A) * 0x101}
	}
	return color.NRGBA64Model.Convert(c).(color.NRGBA64)
}

// TestEncodeLossy encodes the corpus at a low and a high quality and the
// default, and checks that Decode returns an image of the colour model
// that wantModel gives with its alpha exactly, and its colour within a
// PSNR that grows with the quality.
func TestEncodeLossy(t *testing.T) {
	for _, c := range testCorpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			var last float64
			for _, o := range []*Options{{Quality: 30}, nil, {Quality: 95}} {
				var buf bytes.Buffer
				if err := Encode(&buf, c.Image, o); err != nil {
					t.Fatal(err)
				}
				m, err := Decode(&buf)
				if err != nil {
					t.Fatal(err)
				}
				if want := wantModel(c.Image); m.ColorModel() != want {
					t.Errorf("%+v: colour model %v, want %v", o, m.ColorModel(), want)
				}
				b := c.Image.Bounds()
				var sum float64
				for y := b.Min.Y; y < b.Max.Y; y++ {
					for x := b.Min.X; x < b.Max.X; x++ {
						want := color.RGBA64Model.Convert(c.Image.At(x, y)).(color.RGBA64)
						got := color.RGBA64Model.Convert(m.At(x-b.Min.X, y-b.Min.Y)).(color.RGBA64)
						if got.A != want.A {
							t.Fatalf("%+v: alpha %d at (%d, %d), want %d", o, got.A, x, y, want.A)
						}
						for _, d := range []float64{
							float64(got.R) - float64(want.R), float64(got.G) - float64(want.G), float64(got.B) - float64(want.B),
						} {
							sum += d * d
						}
					}
				}
				mse := sum / float64(3*b.Dx()*b.Dy())
				psnr := 10 * math.Log10(65535*65535/max(mse, 1e-9))
				if psnr < 20 || psnr < last-0.5 {
					t.Errorf("%+v: PSNR %.1f dB, after %.1f dB at a lower quality", o, psnr, last)
				}
				last = psnr
			}
		})
	}
}

// TestEncodeQuality checks that a nil *Options encodes at DefaultQuality,
// that a quality out of range is clamped to it, and that Lossless
// ignores the quality.
func TestEncodeQuality(t *testing.T) {
	m := imagetest.Corpus()[1].Image // photo-rgba
	encode := func(o *Options) []byte {
		var buf bytes.Buffer
		if err := Encode(&buf, m, o); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	for _, pair := range [][2]*Options{
		{nil, {Quality: DefaultQuality}},
		{{Quality: 0}, {Quality: 1}},
		{{Quality: -5}, {Quality: 1}},
		{{Quality: 101}, {Quality: 100}},
		{{Lossless: true}, {Lossless: true, Quality: 50}},
	} {
		if !bytes.Equal(encode(pair[0]), encode(pair[1])) {
			t.Errorf("%+v and %+v encode differently", pair[0], pair[1])
		}
	}
	if bytes.Equal(encode(&Options{Quality: 50}), encode(&Options{Quality: 90})) {
		t.Error("qualities 50 and 90 encode the same")
	}
}

// TestEncodeContainer checks the file that Encode writes: the bare
// codestream of level 5, or a container with the Exif and XMP boxes
// before the codestream and a 'jxll' box of level 10 for a codestream
// that needs it, with the ICC profile in the codestream.
func TestEncodeContainer(t *testing.T) {
	m8 := image.NewNRGBA(image.Rect(0, 0, 5, 4))
	m16 := image.NewNRGBA64(m8.Rect)
	for i := range m8.Pix {
		m8.Pix[i] = uint8(i * 11)
	}
	for i := range m16.Pix {
		m16.Pix[i] = uint8(i * 11)
	}
	exif, xmp, icc := []byte("MM\x00*exif"), []byte("<x:xmpmeta/>"), []byte("an ICC profile")
	for _, c := range []struct {
		name  string
		m     image.Image
		o     *Options
		kind  jxlcontainer.Kind
		level int
		boxes []jxlcontainer.Box
	}{
		{"bare", m8, nil, jxlcontainer.Naked, 5, nil},
		{"icc", m8, &Options{Lossless: true, ICCProfile: icc}, jxlcontainer.Naked, 5, nil},
		{"empty-metadata", m8, &Options{Exif: []byte{}, XMP: []byte{}}, jxlcontainer.Naked, 5, nil},
		{"exif-xmp", m8, &Options{Exif: exif, XMP: xmp}, jxlcontainer.Boxed, 5, []jxlcontainer.Box{
			{Type: jxlcontainer.TypeExif, Data: append([]byte{0, 0, 0, 0}, exif...)},
			{Type: jxlcontainer.TypeXML, Data: xmp},
		}},
		{"xmp", m8, &Options{XMP: xmp}, jxlcontainer.Boxed, 5, []jxlcontainer.Box{{Type: jxlcontainer.TypeXML, Data: xmp}}},
		{"level-10", m16, &Options{Lossless: true}, jxlcontainer.Boxed, 10, nil},
		{"level-10-exif", m16, &Options{Lossless: true, Exif: exif}, jxlcontainer.Boxed, 10, []jxlcontainer.Box{
			{Type: jxlcontainer.TypeExif, Data: append([]byte{0, 0, 0, 0}, exif...)},
		}},
		{"lossy-16-alpha", m16, nil, jxlcontainer.Boxed, 10, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Encode(&buf, c.m, c.o); err != nil {
				t.Fatal(err)
			}
			z, err := jxlcontainer.NewReader(bytes.NewReader(buf.Bytes()), true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(z); err != nil {
				t.Fatal(err)
			}
			if z.Kind() != c.kind || z.Level() != c.level || fmt.Sprint(z.Boxes()) != fmt.Sprint(c.boxes) {
				t.Errorf("kind %v, level %d and boxes %v, want %v, %d and %v", z.Kind(), z.Level(), z.Boxes(), c.kind, c.level, c.boxes)
			}
			a, err := DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if c.o != nil && (!bytes.Equal(a.ICCProfile, c.o.ICCProfile) || !bytes.Equal(a.Exif, c.o.Exif) || !bytes.Equal(a.XMP, c.o.XMP)) {
				t.Errorf("DecodeAll returned ICC %q, Exif %q and XMP %q", a.ICCProfile, a.Exif, a.XMP)
			}
		})
	}
}

// hugeImage is an image of a size that Encode rejects before it reads a
// pixel.
type hugeImage struct{ r image.Rectangle }

func (m hugeImage) ColorModel() color.Model { return color.RGBAModel }
func (m hugeImage) Bounds() image.Rectangle { return m.r }
func (m hugeImage) At(x, y int) color.Color { panic("a pixel was read") }

// countWriter counts the bytes written to it, and returns err once it has
// accepted n of them.
type countWriter struct {
	written, n int
	err        error
}

func (w *countWriter) Write(p []byte) (int, error) {
	if w.written+len(p) > w.n && w.err != nil {
		k := w.n - w.written
		w.written = w.n
		return k, w.err
	}
	w.written += len(p)
	return len(p), nil
}

// TestEncodeErrors checks the errors that Encode returns before it writes
// anything.
func TestEncodeErrors(t *testing.T) {
	small := image.NewGray(image.Rect(0, 0, 2, 2))
	type errorCase struct {
		name string
		m    image.Image
		o    *Options
		want error
	}
	cases := []errorCase{
		{"nil", nil, nil, FormatError("nil image")},
		{"empty", image.NewRGBA(image.Rect(3, 3, 3, 9)), nil, FormatError("image of no pixels")},
		{"wide", hugeImage{image.Rect(0, 0, maxDimension+1, 1)}, nil, UnsupportedError("image size 262145x1 beyond the size that level 5 allows")},
		{"tall", hugeImage{image.Rect(-5, 0, 0, maxDimension+1)}, nil, UnsupportedError("image size 5x262145 beyond the size that level 5 allows")},
		{"pixels", hugeImage{image.Rect(0, 0, maxDimension, maxPixels/maxDimension+1)}, nil, UnsupportedError("image size 262144x1025 beyond the size that level 5 allows")},
		{"exif-identifier", small, &Options{Exif: []byte("Exif\x00\x00MM\x00*")}, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")},
		{"exif-short", small, &Options{Exif: []byte("MM")}, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")},
		{"icc-lossy", small, &Options{ICCProfile: []byte("profile")}, UnsupportedError("ICC profile with lossy coding, which converts the colour to XYB")},
		{"icc-large", small, &Options{Lossless: true, ICCProfile: make([]byte, maxMetadataSize+1)}, UnsupportedError("ICC profile of 16777217 bytes, more than 16 MiB")},
		{"exif-large", small, &Options{Exif: append([]byte("II*\x00"), make([]byte, maxMetadataSize-3)...)}, UnsupportedError("Exif of 16777217 bytes, more than 16 MiB")},
		{"xmp-large", small, &Options{XMP: make([]byte, maxMetadataSize+1)}, UnsupportedError("XMP of 16777217 bytes, more than 16 MiB")},
	}
	if strconv.IntSize == 32 {
		// An image within level 5 of more samples than an int of 32 bits
		// counts the bytes of, rejected before a pixel is read.
		big := hugeImage{image.Rect(0, 0, 1<<14, 1<<13)}
		want := UnsupportedError("image too large for the address space")
		cases = append(cases, errorCase{"address-space-lossy", big, nil, want}, errorCase{"address-space-lossless", big, &Options{Lossless: true}, want})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var w countWriter
			if err := Encode(&w, c.m, c.o); err != c.want {
				t.Errorf("Encode: %v, want %v", err, c.want)
			}
			if w.written != 0 {
				t.Errorf("Encode wrote %d bytes", w.written)
			}
		})
	}

	// Metadata of 16 MiB is written.
	exif := append([]byte("II*\x00"), make([]byte, maxMetadataSize-4)...)
	var w countWriter
	if err := Encode(&w, small, &Options{Exif: exif, XMP: make([]byte, maxMetadataSize)}); err != nil {
		t.Errorf("Encode with metadata of 16 MiB: %v", err)
	}
}

// TestEncodeWriterError checks that Encode returns an error of the writer
// as it is, for a bare codestream and a container.
func TestEncodeWriterError(t *testing.T) {
	want := errors.New("writer error")
	m := image.NewGray(image.Rect(0, 0, 4, 4))
	for _, o := range []*Options{nil, {XMP: []byte("<x/>")}} {
		for _, n := range []int{0, 10} {
			if err := Encode(&countWriter{n: n, err: want}, m, o); err != want {
				t.Errorf("Encode with %+v after %d bytes: %v", o, n, err)
			}
		}
	}
}

// TestEncodeICCGray checks that with an ICC profile the image is coded
// as greyscale exactly when its colour model is greyscale, so that the
// caller can give a profile of the kind that the image is coded with.
func TestEncodeICCGray(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 3, 3))
	rgba := image.NewRGBA(gray.Rect)
	for i := range rgba.Pix {
		rgba.Pix[i] = 0x80
	}
	for _, c := range []struct {
		m    image.Image
		want jxl.ColorSpace
	}{{gray, jxl.Gray}, {rgba, jxl.RGB}} {
		var buf bytes.Buffer
		if err := Encode(&buf, c.m, &Options{Lossless: true, ICCProfile: []byte("profile")}); err != nil {
			t.Fatal(err)
		}
		h, err := jxl.ParseHeaders(buf.Bytes(), 5)
		if err != nil {
			t.Fatal(err)
		}
		if cs := h.Metadata.Color.ColorSpace; cs != c.want || !h.Metadata.Color.WantICC {
			t.Errorf("%T coded in colour space %d, want %d with an ICC profile", c.m, cs, c.want)
		}
	}
}
