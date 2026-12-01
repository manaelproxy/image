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
	"math"
	"reflect"
	"sync"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// minPSNR is the lowest PSNR, over premultiplied RGB, that Encode may
// reach at DefaultQuality on an image of the corpus. It catches gross
// errors, such as a swapped chroma plane, not weak compression, which
// the benchmarks in internal/interop measure: the lowest the encoder
// reaches is about 25 dB, on alpha-binary and illustration-paletted,
// whose saturated edges 4:2:0 subsampling blurs, while the photographs
// reach about 40 dB.
const minPSNR = 22

// TestEncodeCorpus encodes every image of the corpus at DefaultQuality
// and checks the file: heif.Read must return its items, with the size of
// the image, the colour description that Encode documents, an alpha
// image exactly when the image is not opaque, and 'av1C' properties that
// match the sequence headers of the item data; and the frames that it
// holds, converted back to RGB, must be close to the image, with its
// alpha exact.
func TestEncodeCorpus(t *testing.T) {
	for _, c := range testCorpus() {
		t.Run(c.Name, func(t *testing.T) {
			e, err := encode(c.Image, nil)
			if err != nil {
				t.Fatal(err)
			}
			// What Encode writes is e.file, which TestEncodeQuality and
			// FuzzEncode check; writing it here saves coding it twice.
			var buf bytes.Buffer
			if err := heif.Write(&buf, e.file); err != nil {
				t.Fatal(err)
			}
			got := checkFile(t, buf.Bytes(), c.Image, e)
			psnr, err := imagetest.PSNR(c.Image, got)
			if err != nil {
				t.Fatal(err)
			}
			if psnr < minPSNR {
				t.Errorf("PSNR %.2f dB, want at least %d dB", psnr, minPSNR)
			}
		})
	}
}

// testCorpus returns the corpus that the tests encode: all of it, or
// under the race detector without the photograph of 750 × 562 pixels,
// which alone would take most of a minute to encode there. The images
// left run the AV1 encoder's goroutines under the detector all the same,
// and the runs without it check the photograph.
func testCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); !raceEnabled || b.Dx()*b.Dy() < 256*256 {
			cs = append(cs, c)
		}
	}
	return cs
}

// checkFile checks that data is the file of e, made from src, as
// TestEncodeCorpus describes, and returns its frames converted back to
// RGB.
func checkFile(t *testing.T, data []byte, src image.Image, e *encoded) image.Image {
	t.Helper()
	f, err := heif.Read(bytes.NewReader(data), true)
	if err != nil {
		t.Fatalf("heif.Read: %v", err)
	}
	b := src.Bounds()
	// The alpha image holds the image's alpha rounded to 8 bits, and is
	// left out when that is 255 everywhere.
	alpha8 := func(x, y int) uint8 {
		_, _, _, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return uint8((a*0xff + 0x7fff) / 0xffff)
	}
	opaque := true
	for y := range b.Dy() {
		for x := range b.Dx() {
			opaque = opaque && alpha8(x, y) == 0xff
		}
	}
	if (f.Alpha == nil) != opaque || f.Premultiplied {
		t.Fatalf("alpha image %v, premultiplied %v, for an image opaque %v", f.Alpha != nil, f.Premultiplied, opaque)
	}
	checkItem(t, "colour", &f.Primary, b, e.color)
	if f.Primary.Color == nil || *f.Primary.Color != itemColor {
		t.Fatalf("colour description %+v, want %+v", f.Primary.Color, itemColor)
	}
	gray := src.ColorModel() == color.GrayModel || src.ColorModel() == color.Gray16Model
	if f.Primary.Config.Monochrome != gray {
		t.Fatalf("monochrome %v for colour model %T", f.Primary.Config.Monochrome, src.ColorModel())
	}
	var alpha *ycbcr.Planes
	if f.Alpha != nil {
		checkItem(t, "alpha", f.Alpha, b, e.alpha)
		if !f.Alpha.Config.Monochrome || f.Alpha.Config.BitDepth() != f.Primary.Config.BitDepth() {
			t.Fatalf("alpha image monochrome %v at %d bits", f.Alpha.Config.Monochrome, f.Alpha.Config.BitDepth())
		}
		if !e.alpha.Sequence.ColorConfig.ColorRange {
			t.Fatal("alpha image in the limited range")
		}
		alpha = planesOf(e.alpha.Reconstruction)
	}
	d := ycbcr.Description{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	got, err := ycbcr.ToImage(planesOf(e.color.Reconstruction), d, alpha, false)
	if err != nil {
		t.Fatalf("ycbcr.ToImage: %v", err)
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			g, want := color.AlphaModel.Convert(got.At(x, y)).(color.Alpha).A, alpha8(x, y)
			if g != want {
				t.Fatalf("alpha at (%d, %d) is %d, want %d", x, y, g, want)
			}
		}
	}
	return got
}

// checkItem checks that m is the item of the frame e for an image of
// bounds b: its size, its data, and its 'av1C' property, whose fields
// must be those of the sequence header in the data, without
// configuration OBUs.
func checkItem(t *testing.T, what string, m *heif.Image, b image.Rectangle, e *av1.Encoded) {
	t.Helper()
	if int(m.Width) != b.Dx() || int(m.Height) != b.Dy() {
		t.Fatalf("%s item of %dx%d, want %dx%d", what, m.Width, m.Height, b.Dx(), b.Dy())
	}
	if !bytes.Equal(m.Data, e.Data) {
		t.Fatalf("%s item data differs from the frame's", what)
	}
	obu, _, err := av1.ReadOBU(m.Data)
	if err != nil || obu.Header.Type != av1.OBUSequenceHeader {
		t.Fatalf("%s item: first OBU of type %d, %v; want a sequence header", what, obu.Header.Type, err)
	}
	s, err := av1.ParseSequenceHeader(obu.Payload)
	if err != nil {
		t.Fatalf("%s item: %v", what, err)
	}
	cc := &s.ColorConfig
	want := heif.AV1Config{
		SeqProfile: s.Profile, SeqLevelIdx0: s.OperatingPoints[0].SeqLevelIdx, SeqTier0: s.OperatingPoints[0].SeqTier == 1,
		HighBitdepth: cc.BitDepth > 8, TwelveBit: cc.BitDepth == 12, Monochrome: cc.MonoChrome,
		ChromaSubsamplingX: cc.SubsamplingX, ChromaSubsamplingY: cc.SubsamplingY, ChromaSamplePosition: cc.ChromaSamplePosition,
	}
	if !reflect.DeepEqual(m.Config, want) {
		t.Fatalf("%s item 'av1C' %+v, want %+v from the sequence header", what, m.Config, want)
	}
	if s.MaxFrameWidth != b.Dx() || s.MaxFrameHeight != b.Dy() {
		t.Fatalf("%s sequence header of %dx%d, want %dx%d", what, s.MaxFrameWidth, s.MaxFrameHeight, b.Dx(), b.Dy())
	}
}

// planesOf returns the samples of an 8-bit frame's reconstruction, an
// *image.YCbCr with 4:2:0 subsampling or an *image.Gray, as the planes
// that ycbcr.ToImage converts.
func planesOf(m image.Image) *ycbcr.Planes {
	widen := func(s []uint8) []uint16 {
		d := make([]uint16, len(s))
		for i, v := range s {
			d[i] = uint16(v)
		}
		return d
	}
	b := m.Bounds()
	p := &ycbcr.Planes{Width: b.Dx(), Height: b.Dy(), BitDepth: 8, SubsamplingX: true, SubsamplingY: true}
	switch m := m.(type) {
	case *image.YCbCr:
		p.Y, p.Cb, p.Cr, p.YStride, p.CStride = widen(m.Y), widen(m.Cb), widen(m.Cr), m.YStride, m.CStride
	case *image.Gray:
		p.Monochrome, p.Y, p.YStride = true, widen(m.Pix), m.Stride
	default:
		panic("reconstruction of an unexpected type")
	}
	return p
}

// TestEncodeLossless checks that at quality 100 the frames hold exactly
// the samples that ycbcr.FromImage converts the image to.
func TestEncodeLossless(t *testing.T) {
	for _, c := range testCorpus() {
		t.Run(c.Name, func(t *testing.T) {
			e, err := encode(c.Image, &Options{Quality: 100})
			if err != nil {
				t.Fatal(err)
			}
			planes, alpha, err := ycbcr.FromImage(c.Image, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true})
			if err != nil {
				t.Fatal(err)
			}
			if !samePixels(planesOf(e.color.Reconstruction), planesOf(planes)) {
				t.Error("colour samples differ from those of ycbcr.FromImage")
			}
			if (alpha == nil) != (e.alpha == nil) {
				t.Fatalf("alpha image %v, ycbcr.FromImage's %v", e.alpha != nil, alpha != nil)
			}
			if alpha != nil && !samePixels(planesOf(e.alpha.Reconstruction), planesOf(alpha)) {
				t.Error("alpha samples differ from those of ycbcr.FromImage")
			}
		})
	}
}

// samePixels reports whether a and b, whose strides and origins may
// differ, hold the same samples.
func samePixels(a, b *ycbcr.Planes) bool {
	if a.Width != b.Width || a.Height != b.Height || a.Monochrome != b.Monochrome {
		return false
	}
	same := func(p, q []uint16, ps, qs, w, h int) bool {
		for y := range h {
			if !reflect.DeepEqual(p[y*ps:y*ps+w], q[y*qs:y*qs+w]) {
				return false
			}
		}
		return true
	}
	if !same(a.Y, b.Y, a.YStride, b.YStride, a.Width, a.Height) {
		return false
	}
	if a.Monochrome {
		return true
	}
	cw, ch := (a.Width+1)/2, (a.Height+1)/2
	return same(a.Cb, b.Cb, a.CStride, b.CStride, cw, ch) && same(a.Cr, b.Cr, a.CStride, b.CStride, cw, ch)
}

// TestEncodeQuality checks that nil options mean DefaultQuality and that
// a quality out of range is clamped, as Options documents.
func TestEncodeQuality(t *testing.T) {
	m := imagetest.Corpus()[1].Image
	for _, tc := range []struct{ got, want *Options }{
		{nil, &Options{Quality: DefaultQuality}},
		{&Options{}, &Options{Quality: 1}},
		{&Options{Quality: -5}, &Options{Quality: 1}},
		{&Options{Quality: 101}, &Options{Quality: 100}},
		{&Options{Quality: math.MaxInt}, &Options{Quality: 100}},
	} {
		if got, want := encodeBytes(t, m, tc.got), encodeBytes(t, m, tc.want); !bytes.Equal(got, want) {
			t.Errorf("Encode with %+v differs from Encode with %+v", tc.got, tc.want)
		}
	}
	if bytes.Equal(encodeBytes(t, m, &Options{Quality: 30}), encodeBytes(t, m, &Options{Quality: 90})) {
		t.Error("Encode wrote the same file at qualities 30 and 90")
	}
}

func encodeBytes(t testing.TB, m image.Image, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, o); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sized is an image of any bounds that holds no pixels, so that a size
// can be checked without allocating it.
type sized image.Rectangle

func (s sized) ColorModel() color.Model { return color.NRGBAModel }
func (s sized) Bounds() image.Rectangle { return image.Rectangle(s) }
func (s sized) At(x, y int) color.Color { return color.NRGBA{} }

// TestEncodeErrors checks that Encode returns a FormatError for a nil
// image and one of a size outside 1x1 to 65536x65536, and where an int
// is 32 bits an UnsupportedError for the largest image, before writing
// anything, and the writer's error as it is.
func TestEncodeErrors(t *testing.T) {
	for _, m := range []image.Image{
		nil,
		sized(image.Rect(0, 0, 0, 0)),
		sized(image.Rect(3, 3, 3, 10)),
		sized(image.Rect(0, 0, 65537, 1)),
		sized(image.Rect(-1, 0, 65536, 1)),
		sized(image.Rect(0, 0, 1, 1<<20)),
		image.NewUniform(color.White),
	} {
		var buf bytes.Buffer
		err := Encode(&buf, m, nil)
		var fe FormatError
		if !errors.As(err, &fe) || buf.Len() != 0 {
			t.Errorf("Encode of %v: error %v, %d bytes written; want a FormatError and none", m, err, buf.Len())
		}
	}

	// Where an int is 32 bits, the AV1 encoder's frame of an image this
	// large holds more bytes than an int counts.
	if math.MaxInt == math.MaxInt32 {
		var buf bytes.Buffer
		err := Encode(&buf, sized(image.Rect(0, 0, 65536, 65536)), nil)
		var ue UnsupportedError
		if !errors.As(err, &ue) || buf.Len() != 0 {
			t.Errorf("Encode of 65536x65536 pixels: error %v, %d bytes written; want an UnsupportedError and none", err, buf.Len())
		}
	}

	errWrite := errors.New("write failed")
	m := imagetest.Corpus()[11].Image // with alpha
	if err := Encode(failingWriter{errWrite}, m, nil); err != errWrite {
		t.Errorf("Encode to a failing writer: %v, want %v", err, errWrite)
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

// TestConvertError checks that the internal packages' errors are
// returned as the package's own types, and other errors as they are.
func TestConvertError(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct{ in, want error }{
		{av1.FormatError("a"), FormatError("a")},
		{heif.FormatError("b"), FormatError("b")},
		{av1.UnsupportedError("c"), UnsupportedError("c")},
		{heif.UnsupportedError("d"), UnsupportedError("d")},
		{ycbcr.UnsupportedError("e"), UnsupportedError("e")},
		{other, other},
		{nil, nil},
	} {
		if got := convertError(tc.in); got != tc.want {
			t.Errorf("convertError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// TestConcurrentUse runs Encode from several goroutines at once on the
// same images, and checks that each call writes the file that a call on
// its own writes. The package keeps no mutable state, which `go test
// -race` checks here.
func TestConcurrentUse(t *testing.T) {
	corpus := imagetest.Corpus()
	srcs := []image.Image{corpus[3].Image, corpus[11].Image, corpus[len(corpus)-1].Image}
	want := make([][]byte, len(srcs))
	for i, m := range srcs {
		want[i] = encodeBytes(t, m, nil)
	}
	const workers = 4
	errs := make(chan error, workers*len(srcs))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i, m := range srcs {
				var buf bytes.Buffer
				if err := Encode(&buf, m, nil); err != nil {
					errs <- err
				} else if !bytes.Equal(buf.Bytes(), want[i]) {
					errs <- errors.New("concurrent Encode wrote a different file")
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
