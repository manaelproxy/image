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
// TestEncodeCorpus describes, with the metadata of e, and returns its
// frames converted back to RGB.
func checkFile(t *testing.T, data []byte, src image.Image, e *encoded) image.Image {
	t.Helper()
	f, err := heif.Read(bytes.NewReader(data), heif.WithMetadata)
	if err != nil {
		t.Fatalf("heif.Read: %v", err)
	}
	md := e.file.Metadata
	for _, m := range []*[]byte{&md.ICCProfile, &md.Exif, &md.XMP} {
		if len(*m) == 0 {
			*m = nil
		}
	}
	if !reflect.DeepEqual(f.Metadata, md) {
		t.Fatalf("metadata %q, want %q", f.Metadata, md)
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
	s := checkItem(t, "colour", &f.Primary, b, e.color)
	// The colour description says sRGB, or with an ICC profile leaves
	// the colour space to it, and gives the matrix and range alike in
	// the 'colr' property and the sequence header.
	n, d := itemColor, ycbcr.Description{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	if md.ICCProfile != nil {
		n.ColourPrimaries, n.TransferCharacteristics = 2, 2
		d.ColourPrimaries, d.TransferCharacteristics = 2, 2
	}
	if f.Primary.Color == nil || *f.Primary.Color != n {
		t.Fatalf("colour description %+v, want %+v", f.Primary.Color, n)
	}
	cc := &s.ColorConfig
	if !cc.ColorDescriptionPresent || cc.ColorPrimaries != uint8(n.ColourPrimaries) || cc.TransferCharacteristics != uint8(n.TransferCharacteristics) ||
		cc.MatrixCoefficients != uint8(n.MatrixCoefficients) || !cc.ColorRange {
		t.Fatalf("sequence header colour description %+v, want that of %+v", cc, n)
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
// configuration OBUs. It returns the sequence header.
func checkItem(t *testing.T, what string, m *heif.Image, b image.Rectangle, e *av1.Encoded) *av1.SequenceHeader {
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
	return s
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

// testICCProfile, testExif and testXMP are metadata that Encode writes
// without parsing them.
var (
	testICCProfile = []byte("an ICC profile, which is not parsed")
	testExif       = []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")
	testXMP        = []byte(`<?xpacket begin="\ufeff" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`)
)

// TestEncodeMetadata encodes an opaque image, a greyscale one and one
// with alpha with each combination of metadata, and checks the file as TestEncodeCorpus does,
// with its metadata and the colour description that goes with an ICC
// profile, and that DecodeAll returns the metadata byte for byte, nil
// for what was not given, with the image that Decode returns. The frames
// do not depend on the metadata but for the colour description of the
// sequence header, which an ICC profile changes.
func TestEncodeMetadata(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if c.Name != "odd-ycbcr420-15x9" && c.Name != "gradient-gray-vertical" && c.Name != "alpha-binary" {
			continue
		}
		for _, tc := range []struct {
			name           string
			icc, exif, xmp []byte
		}{
			{"none", nil, nil, nil},
			{"empty", []byte{}, []byte{}, []byte{}},
			{"all", testICCProfile, testExif, testXMP},
			{"ICC profile", testICCProfile, nil, nil},
			{"Exif", nil, testExif, nil},
			{"little-endian Exif", nil, []byte("II*\x00\x08\x00\x00\x00"), nil},
			{"XMP", nil, nil, testXMP},
		} {
			t.Run(c.Name+"/"+tc.name, func(t *testing.T) {
				o := &Options{Quality: 60, ICCProfile: tc.icc, Exif: tc.exif, XMP: tc.xmp}
				e, err := encode(c.Image, o)
				if err != nil {
					t.Fatal(err)
				}
				data := encodeBytes(t, c.Image, o)
				var buf bytes.Buffer
				if err := heif.Write(&buf, e.file); err != nil || !bytes.Equal(buf.Bytes(), data) {
					t.Fatalf("Encode wrote another file than encode lays out: %v", err)
				}
				checkFile(t, data, c.Image, e)
				a, err := DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("DecodeAll: %v", err)
				}
				nilIfEmpty := func(b []byte) []byte {
					if len(b) == 0 {
						return nil
					}
					return b
				}
				if !reflect.DeepEqual(a.ICCProfile, nilIfEmpty(tc.icc)) || !reflect.DeepEqual(a.Exif, nilIfEmpty(tc.exif)) || !reflect.DeepEqual(a.XMP, nilIfEmpty(tc.xmp)) {
					t.Errorf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q",
						a.ICCProfile, a.Exif, a.XMP, tc.icc, tc.exif, tc.xmp)
				}
				m, err := Decode(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("Decode: %v", err)
				}
				if len(a.Frames) != 1 {
					t.Fatalf("DecodeAll returned %d frames, want 1", len(a.Frames))
				}
				if err := sameImage(a.Frames[0].Image, m); err != nil {
					t.Errorf("DecodeAll against Decode: %v", err)
				}
				if len(tc.icc) == 0 {
					plain, err := encode(c.Image, &Options{Quality: 60})
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(e.color.Data, plain.color.Data) {
						t.Error("the colour frame differs from the one encoded without metadata")
					}
				}
			})
		}
	}
}

// TestEncodeMetadataErrors checks that Encode returns a FormatError for
// Exif without a byte-order mark, such as Exif with JPEG's identifier,
// and an UnsupportedError for an item of more than 16 MiB, before
// writing anything.
func TestEncodeMetadataErrors(t *testing.T) {
	m := imagetest.Corpus()[1].Image
	large := make([]byte, 1<<24+1)
	for _, tc := range []struct {
		name string
		o    *Options
		want error
	}{
		{"Exif with JPEG's identifier", &Options{Exif: append([]byte("Exif\x00\x00"), testExif...)}, FormatError("")},
		{"Exif of a byte", &Options{Exif: []byte("M")}, FormatError("")},
		{"Exif with a byte-order mark of TIFF but not 42", &Options{Exif: []byte("MM\x00+")}, FormatError("")},
		{"large ICC profile", &Options{ICCProfile: large}, UnsupportedError("")},
		{"large Exif", &Options{Exif: append([]byte("II*\x00"), large...)}, UnsupportedError("")},
		{"large XMP", &Options{XMP: large}, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := Encode(&buf, m, tc.o)
			if reflect.TypeOf(err) != reflect.TypeOf(tc.want) || buf.Len() != 0 {
				t.Errorf("Encode: %v (%T), %d bytes written; want a %T and none", err, err, buf.Len(), tc.want)
			}
		})
	}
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

// TestEncodeMaxGoroutines checks that Encode writes the same file with
// Options.MaxGoroutines 1, 3 or negative as without it, for a photograph
// of 256x192 pixels given an alpha ramp, whose colour and alpha frames
// each have three rows of four superblocks, which up to two goroutines
// search.
func TestEncodeMaxGoroutines(t *testing.T) {
	src := imagetest.Corpus()[1].Image
	b := src.Bounds()
	m := image.NewNRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(src.At(x, y)).(color.NRGBA)
			c.A = uint8(x - b.Min.X)
			m.SetNRGBA(x, y, c)
		}
	}
	want := encodeBytes(t, m, nil)
	for _, n := range []int{1, 3, -1} {
		if got := encodeBytes(t, m, &Options{Quality: DefaultQuality, MaxGoroutines: n}); !bytes.Equal(got, want) {
			t.Errorf("Encode with MaxGoroutines %d differs from Encode without it", n)
		}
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
