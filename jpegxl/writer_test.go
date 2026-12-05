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
	"image/draw"
	"image/jpeg"
	"io"
	"math"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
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

// sequenceAnimation returns the canvases of the corpus sequence s as an
// Animation, each frame converted by frame, of the duration of its frame
// in s, 1 ms for one of 0, which EncodeAll rejects.
func sequenceAnimation(s *imagetest.Sequence, frame func(i int, m *image.NRGBA) image.Image, loops int) *Animation {
	a := &Animation{LoopCount: loops}
	for i, c := range s.Canvases() {
		d := time.Duration(max(s.Frames[i].DurationMS, 1)) * time.Millisecond
		a.Frames = append(a.Frames, Frame{Image: frame(i, c), Duration: d})
	}
	return a
}

// convertImage returns m converted to an image of the type of n.
func convertImage(m image.Image, n draw.Image) image.Image {
	draw.Draw(n, n.Bounds(), m, m.Bounds().Min, draw.Src)
	return n
}

// encodeAllVariants are the frames that the tests of EncodeAll make of
// the canvases of the corpus sequences, of each colour form that it
// chooses between, and the colour model of the frames that DecodeAll
// returns for them, which the frames choose together.
var encodeAllVariants = []struct {
	name  string
	frame func(i int, m *image.NRGBA) image.Image
	model color.Model
}{
	{"nrgba", func(_ int, m *image.NRGBA) image.Image { return m }, color.NRGBAModel},
	{"rgba", func(_ int, m *image.NRGBA) image.Image {
		return convertImage(m, image.NewRGBA(m.Rect))
	}, color.RGBAModel},
	{"gray", func(_ int, m *image.NRGBA) image.Image {
		return convertImage(m, image.NewGray(m.Rect))
	}, color.GrayModel},
	// A grey frame among frames in colour, of 16 bits and with alpha,
	// whose bounds do not start at the origin.
	{"mixed", func(i int, m *image.NRGBA) image.Image {
		switch i % 3 {
		case 0:
			return convertImage(m, image.NewGray(m.Rect))
		case 1:
			return imagetest.Deep(m)
		}
		return m.SubImage(m.Rect).(*image.NRGBA)
	}, color.NRGBA64Model},
	// Opaque frames of colour multiplied by alpha with a frame of straight
	// colour, which needs no alpha channel.
	{"opaque", func(i int, m *image.NRGBA) image.Image {
		o := image.NewNRGBA(m.Rect)
		for j := range o.Pix {
			o.Pix[j] = m.Pix[j]
			if j%4 == 3 {
				o.Pix[j] = 0xff
			}
		}
		if i%2 == 0 {
			return convertImage(o, image.NewRGBA(m.Rect))
		}
		return o
	}, color.RGBAModel},
}

// TestEncodeAllLossless writes the canvases of each sequence of the corpus
// with EncodeAll losslessly, as each variant of encodeAllVariants, played
// once, without end and three times, and checks that DecodeAll returns
// every frame of the image size with its pixels exactly, in the colour
// model of the variant, the colour of transparent pixels included when
// the colour is straight, of its duration, and the loop count.
func TestEncodeAllLossless(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for k, v := range encodeAllVariants {
			loops := []int{1, 0, 3}[k%3]
			t.Run(s.Name+"/"+v.name, func(t *testing.T) {
				t.Parallel()
				a := sequenceAnimation(&s, v.frame, loops)
				var buf bytes.Buffer
				if err := EncodeAll(&buf, a, &Options{Lossless: true}); err != nil {
					t.Fatal(err)
				}
				got, err := DecodeAll(bytes.NewReader(buf.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				if got.LoopCount != loops || len(got.Frames) != len(a.Frames) {
					t.Fatalf("%d frames played %d times, want %d played %d times", len(got.Frames), got.LoopCount, len(a.Frames), loops)
				}
				if want := (image.Config{ColorModel: v.model, Width: s.Width, Height: s.Height}); got.Config != want {
					t.Errorf("Config %+v, want %+v", got.Config, want)
				}
				straight := v.model == color.NRGBAModel || v.model == color.NRGBA64Model
				for i, f := range got.Frames {
					if f.Duration != a.Frames[i].Duration {
						t.Errorf("frame %d of duration %v, want %v", i, f.Duration, a.Frames[i].Duration)
					}
					if f.Image.ColorModel() != v.model {
						t.Errorf("frame %d of colour model %v, want %v", i, f.Image.ColorModel(), v.model)
					}
					m := a.Frames[i].Image
					b := m.Bounds()
					for y := b.Min.Y; y < b.Max.Y; y++ {
						for x := b.Min.X; x < b.Max.X; x++ {
							want, g := m.At(x, y), f.Image.At(x-b.Min.X, y-b.Min.Y)
							if straight {
								if w, g := nrgba64(want), nrgba64(g); w != g {
									t.Fatalf("frame %d: pixel (%d, %d) is %v, want %v", i, x, y, g, w)
								}
								continue
							}
							r0, g0, b0, a0 := want.RGBA()
							r1, g1, b1, a1 := g.RGBA()
							if [4]uint32{r0, g0, b0, a0} != [4]uint32{r1, g1, b1, a1} {
								t.Fatalf("frame %d: pixel (%d, %d) is %v, want %v", i, x, y, g, want)
							}
						}
					}
				}
			})
		}
	}
}

// TestEncodeAllLossy writes the canvases of each sequence of the corpus
// with EncodeAll at quality 90, as each variant of encodeAllVariants, and
// checks that DecodeAll returns every frame in the colour model of the
// variant, of its duration, with its alpha exactly and a PSNR of at
// least 25 dB against the frame, and the loop count.
func TestEncodeAllLossy(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, v := range encodeAllVariants {
			t.Run(s.Name+"/"+v.name, func(t *testing.T) {
				t.Parallel()
				a := sequenceAnimation(&s, v.frame, 2)
				var buf bytes.Buffer
				if err := EncodeAll(&buf, a, &Options{Quality: 90}); err != nil {
					t.Fatal(err)
				}
				got, err := DecodeAll(bytes.NewReader(buf.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				if got.LoopCount != 2 || len(got.Frames) != len(a.Frames) {
					t.Fatalf("%d frames played %d times, want %d played twice", len(got.Frames), got.LoopCount, len(a.Frames))
				}
				for i, f := range got.Frames {
					if f.Duration != a.Frames[i].Duration {
						t.Errorf("frame %d of duration %v, want %v", i, f.Duration, a.Frames[i].Duration)
					}
					if f.Image.ColorModel() != v.model {
						t.Errorf("frame %d of colour model %v, want %v", i, f.Image.ColorModel(), v.model)
					}
					m := a.Frames[i].Image
					b := m.Bounds()
					for y := b.Min.Y; y < b.Max.Y; y++ {
						for x := b.Min.X; x < b.Max.X; x++ {
							_, _, _, a0 := m.At(x, y).RGBA()
							_, _, _, a1 := f.Image.At(x-b.Min.X, y-b.Min.Y).RGBA()
							if a0 != a1 {
								t.Fatalf("frame %d: alpha %d at (%d, %d), want %d", i, a1, x, y, a0)
							}
						}
					}
					if psnr, err := imagetest.PSNR(m, f.Image); err != nil || psnr < 25 {
						t.Errorf("frame %d: PSNR %.1f dB, %v", i, psnr, err)
					}
				}
			})
		}
	}
}

// TestEncodeAllRegions writes with EncodeAll, losslessly and at quality
// 90, an animation of frames made from the first canvas of the first
// sequence of the corpus that change nothing, one pixel, only the alpha
// of a block and two opposite corners, which EncodeAll codes over the
// pixel at the top left, that pixel, that block and the whole image, and
// checks that DecodeAll returns the reconstruction that the frames leave
// on the canvas: the pixels of every frame exactly when lossless; and
// when lossy, the alpha exactly, a PSNR of at least 25 dB against the
// frame, and outside the region that changed, the pixels of the frame
// before as DecodeAll returned them.
func TestEncodeAllRegions(t *testing.T) {
	s := imagetest.Sequences()[0]
	base := s.Canvases()[0]
	w, h := base.Rect.Dx(), base.Rect.Dy()
	if w < 8 || h < 8 {
		t.Fatalf("canvas of %dx%d", w, h)
	}
	a := &Animation{}
	add := func(edit func(m *image.NRGBA)) {
		m := image.NewNRGBA(base.Rect)
		copy(m.Pix, base.Pix)
		if edit != nil {
			edit(m)
		}
		base = m
		a.Frames = append(a.Frames, Frame{Image: m, Duration: 50 * time.Millisecond})
	}
	px := image.Pt(w/2, h/3)
	block := image.Rect(1, h/2, w/4+1, h/2+3)
	regions := []image.Rectangle{
		base.Rect,
		image.Rect(0, 0, 1, 1),
		{Min: px, Max: px.Add(image.Pt(1, 1))},
		block,
		base.Rect,
	}
	add(nil)
	add(nil)
	add(func(m *image.NRGBA) { m.Pix[m.PixOffset(px.X, px.Y)] ^= 0x80 })
	add(func(m *image.NRGBA) {
		for y := block.Min.Y; y < block.Max.Y; y++ {
			for x := block.Min.X; x < block.Max.X; x++ {
				m.Pix[m.PixOffset(x, y)+3] ^= 0x40
			}
		}
	})
	add(func(m *image.NRGBA) {
		m.Pix[m.PixOffset(0, 0)+1] ^= 1
		m.Pix[m.PixOffset(w-1, h-1)+2] ^= 1
	})
	for _, lossless := range []bool{true, false} {
		t.Run(map[bool]string{true: "lossless", false: "lossy"}[lossless], func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := EncodeAll(&buf, a, &Options{Lossless: lossless, Quality: 90}); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Frames) != len(a.Frames) {
				t.Fatalf("%d frames, want %d", len(got.Frames), len(a.Frames))
			}
			for i, f := range got.Frames {
				m := a.Frames[i].Image
				for y := range h {
					for x := range w {
						want, have := nrgba64(m.At(x, y)), nrgba64(f.Image.At(x, y))
						switch {
						case lossless:
							if have != want {
								t.Fatalf("frame %d: pixel (%d, %d) is %v, want %v", i, x, y, have, want)
							}
						case have.A != want.A:
							t.Fatalf("frame %d: alpha %d at (%d, %d), want %d", i, have.A, x, y, want.A)
						case i > 0 && !image.Pt(x, y).In(regions[i]):
							if before := nrgba64(got.Frames[i-1].Image.At(x, y)); have != before {
								t.Fatalf("frame %d: pixel (%d, %d) outside %v is %v, want %v of the frame before", i, x, y, regions[i], have, before)
							}
						}
					}
				}
				if psnr, err := imagetest.PSNR(m, f.Image); err != nil || psnr < 25 {
					t.Errorf("frame %d: PSNR %.1f dB, %v", i, psnr, err)
				}
			}
		})
	}
}

// TestEncodeAllDurations checks that EncodeAll rounds each duration to the
// nearest millisecond, which DecodeAll returns, and writes the largest
// duration and loop count that the codestream holds.
func TestEncodeAllDurations(t *testing.T) {
	m := image.NewGray(image.Rect(0, 0, 3, 2))
	durations := []time.Duration{
		time.Millisecond / 2, 1499999 * time.Nanosecond, 1500 * time.Microsecond,
		time.Hour, math.MaxUint32*time.Millisecond + time.Millisecond/2 - 1,
	}
	// The largest loop count that both JPEG XL and int hold.
	a := &Animation{LoopCount: int(min(uint64(math.MaxUint32), uint64(math.MaxInt)))}
	for _, d := range durations {
		a.Frames = append(a.Frames, Frame{Image: m, Duration: d})
	}
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, nil); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if got.LoopCount != a.LoopCount {
		t.Errorf("LoopCount %d, want %d", got.LoopCount, a.LoopCount)
	}
	want := []time.Duration{time.Millisecond, time.Millisecond, 2 * time.Millisecond, time.Hour, math.MaxUint32 * time.Millisecond}
	var gotDurations []time.Duration
	for _, f := range got.Frames {
		gotDurations = append(gotDurations, f.Duration)
	}
	if !slices.Equal(gotDurations, want) {
		t.Errorf("durations %v, want %v", gotDurations, want)
	}
}

// TestEncodeAllMetadata checks that EncodeAll writes the ICC profile, Exif
// and XMP of the Animation as Encode writes those of Options, which
// DecodeAll returns, and the file of each as Encode writes it.
func TestEncodeAllMetadata(t *testing.T) {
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
		name           string
		m              image.Image
		lossless       bool
		icc, exif, xmp []byte
		kind           jxlcontainer.Kind
		level          int
	}{
		{"bare", m8, false, nil, nil, nil, jxlcontainer.Naked, 5},
		{"icc", m8, true, icc, nil, nil, jxlcontainer.Naked, 5},
		{"exif-xmp", m8, false, nil, exif, xmp, jxlcontainer.Boxed, 5},
		{"level-10-icc-exif", m16, true, icc, exif, nil, jxlcontainer.Boxed, 10},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := &Animation{Frames: []Frame{{Image: c.m, Duration: time.Second}, {Image: m8, Duration: time.Second}}, ICCProfile: c.icc, Exif: c.exif, XMP: c.xmp}
			var buf bytes.Buffer
			if err := EncodeAll(&buf, a, &Options{Lossless: c.lossless}); err != nil {
				t.Fatal(err)
			}
			z, err := jxlcontainer.NewReader(bytes.NewReader(buf.Bytes()), true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadAll(z); err != nil {
				t.Fatal(err)
			}
			if z.Kind() != c.kind || z.Level() != c.level {
				t.Errorf("kind %v and level %d, want %v and %d", z.Kind(), z.Level(), c.kind, c.level)
			}
			got, err := DecodeAll(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.ICCProfile, c.icc) || !bytes.Equal(got.Exif, c.exif) || !bytes.Equal(got.XMP, c.xmp) {
				t.Errorf("DecodeAll returned ICC %q, Exif %q and XMP %q", got.ICCProfile, got.Exif, got.XMP)
			}
		})
	}
}

// TestEncodeAllErrors checks the errors that EncodeAll returns before it
// writes anything.
func TestEncodeAllErrors(t *testing.T) {
	small := image.NewGray(image.Rect(0, 0, 2, 2))
	frames := func(fs ...Frame) *Animation { return &Animation{Frames: fs} }
	f := Frame{Image: small, Duration: time.Second}
	type errorCase struct {
		name string
		a    *Animation
		o    *Options
		want error
	}
	cases := []errorCase{
		{"nil", nil, nil, FormatError("nil animation")},
		{"no-frames", &Animation{}, nil, FormatError("animation without frames")},
		{"nil-image", frames(f, Frame{Duration: time.Second}), nil, FormatError("frame 1: nil image")},
		{"empty", frames(Frame{Image: image.NewRGBA(image.Rect(3, 3, 3, 9)), Duration: time.Second}), nil, FormatError("frame 0 of no pixels")},
		{"size", frames(f, Frame{Image: image.NewGray(image.Rect(1, 1, 3, 4)), Duration: time.Second}), nil, FormatError("frame 1 of 2x3, not the size of the first frame, 2x2")},
		{"wide", frames(Frame{Image: hugeImage{image.Rect(0, 0, maxDimension+1, 1)}, Duration: time.Second}), nil, UnsupportedError("frame size 262145x1 beyond the size that level 5 allows")},
		{"pixels", frames(Frame{Image: hugeImage{image.Rect(0, 0, maxDimension, maxPixels/maxDimension+1)}, Duration: time.Second}), nil, UnsupportedError("frame size 262144x1025 beyond the size that level 5 allows")},
		{"negative-duration", frames(f, Frame{Image: small, Duration: -time.Millisecond}), nil, FormatError("frame 1: negative duration -1ms")},
		{"zero-duration", frames(Frame{Image: small}), nil, FormatError("frame 0: duration 0s rounds to 0 ms")},
		{"rounds-to-zero", frames(Frame{Image: small, Duration: time.Millisecond/2 - 1}), nil, FormatError("frame 0: duration 499.999µs rounds to 0 ms")},
		{"long-duration", frames(Frame{Image: small, Duration: math.MaxUint32*time.Millisecond + time.Millisecond/2}), nil, FormatError("frame 0: duration 1193h2m47.2955s is more than 4294967295 ms")},
		{"negative-loops", &Animation{Frames: []Frame{f}, LoopCount: -1}, nil, FormatError("loop count -1 outside 0 to 4294967295")},
		{"options-icc", frames(f), &Options{Lossless: true, ICCProfile: []byte("profile")}, FormatError("metadata in the Options of EncodeAll, which writes that of the Animation")},
		{"options-exif", frames(f), &Options{Exif: []byte("MM\x00*")}, FormatError("metadata in the Options of EncodeAll, which writes that of the Animation")},
		{"options-xmp", frames(f), &Options{XMP: []byte("<x/>")}, FormatError("metadata in the Options of EncodeAll, which writes that of the Animation")},
		{"exif-identifier", &Animation{Frames: []Frame{f}, Exif: []byte("Exif\x00\x00MM\x00*")}, nil, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")},
		{"icc-lossy", &Animation{Frames: []Frame{f}, ICCProfile: []byte("profile")}, nil, UnsupportedError("ICC profile with lossy coding, which converts the colour to XYB")},
		{"icc-large", &Animation{Frames: []Frame{f}, ICCProfile: make([]byte, maxMetadataSize+1)}, &Options{Lossless: true}, UnsupportedError("ICC profile of 16777217 bytes, more than 16 MiB")},
		{"xmp-large", &Animation{Frames: []Frame{f}, XMP: make([]byte, maxMetadataSize+1)}, nil, UnsupportedError("XMP of 16777217 bytes, more than 16 MiB")},
		{"frames", &Animation{Frames: make([]Frame, maxEncodedFrames+1)}, nil, UnsupportedError("animation of more than 65536 frames")},
	}
	if strconv.IntSize == 64 {
		// A variable, since the constant overflows int where it is 32 bits.
		loops := uint64(math.MaxUint32) + 1
		cases = append(cases, errorCase{"large-loops", &Animation{Frames: []Frame{f}, LoopCount: int(loops)}, nil, FormatError("loop count 4294967296 outside 0 to 4294967295")})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var w countWriter
			if err := EncodeAll(&w, c.a, c.o); err != c.want {
				t.Errorf("EncodeAll: %v, want %v", err, c.want)
			}
			if w.written != 0 {
				t.Errorf("EncodeAll wrote %d bytes", w.written)
			}
		})
	}
}

// TestEncodeAllWriterError checks that EncodeAll returns an error of the
// writer as it is, for a bare codestream and a container.
func TestEncodeAllWriterError(t *testing.T) {
	want := errors.New("writer error")
	m := image.NewGray(image.Rect(0, 0, 4, 4))
	for _, xmp := range [][]byte{nil, []byte("<x/>")} {
		a := &Animation{Frames: []Frame{{Image: m, Duration: time.Second}, {Image: m, Duration: time.Second}}, XMP: xmp}
		for _, n := range []int{0, 10} {
			if err := EncodeAll(&countWriter{n: n, err: want}, a, nil); err != want {
				t.Errorf("EncodeAll with XMP %q after %d bytes: %v", xmp, n, err)
			}
		}
	}
}

// testJPEG returns the JPEG file that image/jpeg writes of m at quality
// 90.
func testJPEG(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: 90}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// TestRecompressJPEG recompresses the JPEG files that image/jpeg writes
// of the corpus images. RecompressJPEG must write what jxl.RecompressJPEG
// writes, which the tests of internal/jxl check that a decoder writes the
// JPEG file again from, and Decode must decode it to an image of the size
// of the JPEG file, except that a file of a greyscale image, which holds
// a quantisation table that no component uses, returns an
// UnsupportedError without anything written.
func TestRecompressJPEG(t *testing.T) {
	for _, c := range testCorpus() {
		t.Run(c.Name, func(t *testing.T) {
			data := testJPEG(t, c.Image)
			var buf bytes.Buffer
			err := RecompressJPEG(&buf, bytes.NewReader(data))
			if c.Image.ColorModel() == color.GrayModel {
				var ue UnsupportedError
				if !errors.As(err, &ue) || buf.Len() != 0 {
					t.Fatalf("RecompressJPEG of a greyscale image: %v, %d bytes written", err, buf.Len())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			j, err := jpegdata.Decode(data, maxJPEGBlocks)
			if err != nil {
				t.Fatal(err)
			}
			var want bytes.Buffer
			if err := jxl.RecompressJPEG(&want, j); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(buf.Bytes(), want.Bytes()) {
				t.Fatal("RecompressJPEG wrote another file than jxl.RecompressJPEG")
			}
			m, err := Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			if b := m.Bounds(); b.Dx() != c.Image.Bounds().Dx() || b.Dy() != c.Image.Bounds().Dy() {
				t.Errorf("Decode returned an image of %v, want the size of %v", b, c.Image.Bounds())
			}
		})
	}
}

// jpegSegment returns a JPEG segment of the given marker code and payload.
func jpegSegment(marker byte, payload []byte) []byte {
	n := len(payload) + 2
	return append([]byte{0xff, marker, byte(n >> 8), byte(n)}, payload...)
}

// TestRecompressJPEGMetadata checks that DecodeAll returns the Exif and
// the XMP of the APP1 segments of a recompressed JPEG file, and that
// Decode turns the image by the orientation of the Exif, 6.
func TestRecompressJPEGMetadata(t *testing.T) {
	exif := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 1, 0x12, 0, 3, 0, 0, 0, 1, 0, 6, 0, 0, 0, 0, 0, 0}
	xmp := []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
	jpg := testJPEG(t, corpusImage(t, "odd-17x13"))
	data := slices.Concat(jpg[:2],
		jpegSegment(0xe1, append([]byte("Exif\x00\x00"), exif...)),
		jpegSegment(0xe1, append([]byte("http://ns.adobe.com/xap/1.0/\x00"), xmp...)),
		jpg[2:])
	var buf bytes.Buffer
	if err := RecompressJPEG(&buf, bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	a, err := DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if a.ICCProfile != nil || !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp) {
		t.Errorf("DecodeAll returned an ICC profile of %d bytes, Exif %q and XMP %q, want none, %q and %q", len(a.ICCProfile), a.Exif, a.XMP, exif, xmp)
	}
	if b := a.Frames[0].Image.Bounds(); b.Dx() != 13 || b.Dy() != 17 {
		t.Errorf("image of %v, want 13 × 17, turned by the orientation", b)
	}
}

// TestRecompressJPEGErrors checks the errors that RecompressJPEG returns
// for a file that it does not recompress, without writing anything, and
// that it rejects a frame header of more than 2^28 pixels before it
// allocates the coefficients.
func TestRecompressJPEGErrors(t *testing.T) {
	jpg := testJPEG(t, corpusImage(t, "odd-17x13"))
	// A frame header of one component of 65535 × 4097 samples, 2^28 + 61439
	// pixels, which no scan follows.
	large := []byte{0xff, 0xd8, 0xff, 0xc0, 0, 11, 8, 0x10, 0x01, 0xff, 0xff, 1, 1, 0x11, 0}
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("missing SOI marker")},
		{"not-jpeg", []byte("\x89PNG\r\n\x1a\n"), FormatError("missing SOI marker")},
		{"truncated", jpg[:len(jpg)/2], io.ErrUnexpectedEOF},
		{"gray", testJPEG(t, corpusImage(t, "photo-gray")), UnsupportedError("JPEG quantisation table that no component uses")},
		{"pixels", large, UnsupportedError("JPEG image of 65535x4097 pixels, more than 2^28")},
	} {
		t.Run(c.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			var w countWriter
			err := RecompressJPEG(&w, bytes.NewReader(c.data))
			runtime.ReadMemStats(&after)
			if err != c.want {
				t.Errorf("RecompressJPEG: %v, want %v", err, c.want)
			}
			if w.written != 0 {
				t.Errorf("RecompressJPEG wrote %d bytes", w.written)
			}
			// The coefficients of the large frame would take 512 MiB.
			if n := after.TotalAlloc - before.TotalAlloc; c.name == "pixels" && n > 1<<20 {
				t.Errorf("RecompressJPEG allocated %d bytes", n)
			}
		})
	}
}

// TestRecompressJPEGReadWriteError checks that RecompressJPEG returns an
// error of the reader or of the writer as it is.
func TestRecompressJPEGReadWriteError(t *testing.T) {
	data := testJPEG(t, corpusImage(t, "odd-17x13"))
	want := errors.New("reader error")
	if err := RecompressJPEG(io.Discard, &errReader{r: bytes.NewReader(data), err: want}); err != want {
		t.Errorf("RecompressJPEG with a reader error: %v", err)
	}
	want = errors.New("writer error")
	for _, n := range []int{0, 10} {
		if err := RecompressJPEG(&countWriter{n: n, err: want}, bytes.NewReader(data)); err != want {
			t.Errorf("RecompressJPEG with a writer error after %d bytes: %v", n, err)
		}
	}
}
