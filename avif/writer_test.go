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
	"fmt"
	"image"
	"image/color"
	"image/draw"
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

// TestEncodeCorpus encodes every image of the corpus and its 16-bit
// versions at DefaultQuality and checks the file: heif.Read must return
// its items, with the size of the image, the bit depth and colour
// description that Encode documents, an alpha image exactly when the
// image is not opaque, and 'av1C' properties that match the sequence
// headers of the item data; and the frames that it holds, converted back
// to RGB, must be close to the image, with its alpha exact.
func TestEncodeCorpus(t *testing.T) {
	for _, c := range testCases() {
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

// testCases returns the images of testCorpus and the 16-bit versions of
// those of them smaller than the photograph of 750 × 562 pixels, as
// imagetest.Deep makes them, named "deep/" and the name of the image,
// which Encode codes at 10 bits. Under the race detector it leaves out
// the 16-bit versions of the images larger than 128 × 128 pixels, which
// would add a minute to the package's tests there; those left are grey,
// with straight and premultiplied alpha, and of odd sizes and bounds.
func testCases() []imagetest.Case {
	limit := 256 * 256
	if raceEnabled {
		limit = 128*128 + 1
	}
	cs := testCorpus()
	for _, c := range cs {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() < limit {
			c.Name, c.Image = "deep/"+c.Name, imagetest.Deep(c.Image)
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
	// The colour description says sRGB, or with an ICC profile leaves
	// the colour space to it.
	n := itemColor
	if len(e.file.Metadata.ICCProfile) != 0 {
		n.ColourPrimaries, n.TransferCharacteristics = 2, 2
	}
	return checkFileColor(t, data, src, e, bitDepth(src), n)
}

// checkFileColor checks data as checkFile does, for a colour image of
// depth bits whose colour description is n, alike in the 'colr' property
// and the sequence header, and returns its frames converted back to RGB
// by n, whatever its transfer characteristics.
func checkFileColor(t *testing.T, data []byte, src image.Image, e *encoded, depth int, n heif.NCLX) image.Image {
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
	// The alpha image holds the image's alpha rounded to the bit depth
	// of the frames, and is left out when that is the maximum
	// everywhere.
	maxSample := uint32(1)<<depth - 1
	alphaSample := func(x, y int) uint32 {
		_, _, _, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return (a*maxSample + 0x7fff) / 0xffff
	}
	opaque := true
	for y := range b.Dy() {
		for x := range b.Dx() {
			opaque = opaque && alphaSample(x, y) == maxSample
		}
	}
	if (f.Alpha == nil) != opaque || f.Premultiplied {
		t.Fatalf("alpha image %v, premultiplied %v, for an image opaque %v", f.Alpha != nil, f.Premultiplied, opaque)
	}
	s := checkItem(t, "colour", &f.Primary, b, e.color)
	if d := f.Primary.Config.BitDepth(); d != depth {
		t.Fatalf("%d-bit colour image for %T, want %d bits", d, src, depth)
	}
	d := ycbcr.Description(n)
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
		alpha = framePlanes(e.alpha)
	}
	got, err := ycbcr.ToHDRImage(framePlanes(e.color), d, alpha, false)
	if err != nil {
		t.Fatalf("ycbcr.ToHDRImage: %v", err)
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			// The alpha sample scaled to 16 bits, as ToImage scales it.
			g, want := uint32(color.Alpha16Model.Convert(got.At(x, y)).(color.Alpha16).A), (alphaSample(x, y)*0xffff+maxSample/2)/maxSample
			if g != want {
				t.Fatalf("alpha at (%d, %d) is %#04x, want %#04x", x, y, g, want)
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

// framePlanes returns the samples that the decoding process outputs for
// the frame e: its Samples, for a 10-bit frame, or the samples of its
// Reconstruction, for an 8-bit one.
func framePlanes(e *av1.Encoded) *ycbcr.Planes {
	if e.Samples != nil {
		return e.Samples
	}
	return planesOf(e.Reconstruction)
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
// the samples that the image is converted to: those of ycbcr.FromImage
// for an 8-bit image, and of ycbcr.ToPlanes at 10 bits for a 16-bit one.
func TestEncodeLossless(t *testing.T) {
	for _, c := range testCases() {
		t.Run(c.Name, func(t *testing.T) {
			e, err := encode(c.Image, &Options{Quality: 100})
			if err != nil {
				t.Fatal(err)
			}
			planes, alpha := convertedPlanes(t, c.Image)
			if !samePixels(framePlanes(e.color), planes) {
				t.Error("colour samples differ from those that the image is converted to")
			}
			if (alpha == nil) != (e.alpha == nil) {
				t.Fatalf("alpha image %v, the conversion's %v", e.alpha != nil, alpha != nil)
			}
			if alpha != nil && !samePixels(framePlanes(e.alpha), alpha) {
				t.Error("alpha samples differ from those that the image is converted to")
			}
		})
	}
}

// TestEncode16Bit checks that Encode codes the 16-bit image types at
// 10 bits and the others at 8, and that Decode returns a 16-bit image of
// the type that README.md specifies for 10-bit samples at every quality:
// an *image.Gray16 for an *image.Gray16, and an *image.NRGBA64 for an
// *image.NRGBA64 or *image.RGBA64, opaque or not, since the file holds
// straight colour.
func TestEncode16Bit(t *testing.T) {
	r := image.Rect(1, 2, 9, 9)
	gray, gray16 := image.NewGray(r), image.NewGray16(r)
	nrgba64, translucent, rgba64 := image.NewNRGBA64(r), image.NewNRGBA64(r), image.NewRGBA64(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := uint16(x*0x1f3d + y*0x0b71)
			gray.SetGray(x, y, color.Gray{Y: uint8(v >> 8)})
			gray16.SetGray16(x, y, color.Gray16{Y: v})
			nrgba64.SetNRGBA64(x, y, color.NRGBA64{R: v, G: ^v, B: v / 3, A: 0xffff})
			translucent.SetNRGBA64(x, y, color.NRGBA64{R: v, G: ^v, B: v / 3, A: v | 0x1000})
			a := v | 0x1000
			rgba64.SetRGBA64(x, y, color.RGBA64{R: min(v, a), G: min(^v, a), B: v / 3 % a, A: a})
		}
	}
	for _, tc := range []struct {
		name  string
		m     image.Image
		depth int
		want  string
		alpha bool
	}{
		{"Gray", gray, 8, "*image.Gray", false},
		{"Gray16", gray16, 10, "*image.Gray16", false},
		{"opaque NRGBA64", nrgba64, 10, "*image.NRGBA64", false},
		{"translucent NRGBA64", translucent, 10, "*image.NRGBA64", true},
		{"RGBA64", rgba64, 10, "*image.NRGBA64", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for q := av1.MinQuality; q <= av1.MaxQuality; q++ {
				o := &Options{Quality: q}
				e, err := encode(tc.m, o)
				if err != nil {
					t.Fatal(err)
				}
				if d := e.file.Primary.Config.BitDepth(); d != tc.depth {
					t.Fatalf("quality %d: %d-bit colour image, want %d bits", q, d, tc.depth)
				}
				if (e.alpha != nil) != tc.alpha {
					t.Fatalf("quality %d: alpha image %v, want %v", q, e.alpha != nil, tc.alpha)
				}
				data := encodeBytes(t, tc.m, o)
				want := checkFile(t, data, tc.m, e)
				got := checkDecode(t, data)
				if g := fmt.Sprintf("%T", got); g != tc.want {
					t.Fatalf("quality %d: Decode returned %s, want %s", q, g, tc.want)
				}
				if err := sameImage(got, want); err != nil {
					t.Fatalf("quality %d: %v", q, err)
				}
			}
		})
	}
}

// TestEncode16BitLossless checks that at quality 100 Decode returns a
// 16-bit image within the rounding to 10 bits of the image that Encode
// was given: the 16-bit versions of images of the corpus, greyscale,
// opaque, with straight alpha and with premultiplied alpha, scaled up so
// that the two by two pixels that a chroma sample covers are the same
// and 4:2:0 subsampling loses nothing. Each luma sample and colour
// difference is then within half a step of 10 bits of the image's, which
// puts E′R within (0.5 + 2 × (1 − KR) × 0.5) steps, E′G within (0.5 + (KR
// × (1 − KR) + KB × (1 − KB)) / KG) steps and E′B within (0.5 + 2 × (1 −
// KB) × 0.5) steps, at most 1.386 steps by the BT.601 constants, which
// the conversion to 16 bits rounds by half a step of 16 bits more. A
// grey value and alpha are within half a step of 10 bits and half a step
// of 16 bits, and alpha is the image's rounded to 10 bits exactly. An
// 8-bit frame would miss these bounds by four times, which is what the
// test checks that Encode does not code.
func TestEncode16BitLossless(t *testing.T) {
	const (
		step      = 65535.0 / 1023
		colourTol = 1.386*step + 0.5
		greyTol   = 0.5*step + 0.5
		maxSize   = 48
	)
	names := map[string]bool{"photo-gray": true, "odd-17x13": true, "alpha-ramp": true, "alpha-premultiplied": true, "alpha-binary": true}
	for _, c := range imagetest.Corpus() {
		if !names[c.Name] {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			src := doubled(imagetest.Deep(c.Image), maxSize)
			data := encodeBytes(t, src, &Options{Quality: 100})
			got, err := Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			b := src.Bounds()
			if got.Bounds().Size() != b.Size() {
				t.Fatalf("size %v, want %v", got.Bounds().Size(), b.Size())
			}
			_, grey := src.(*image.Gray16)
			for y := range b.Dy() {
				for x := range b.Dx() {
					// color.NRGBA64Model divides premultiplied colour by
					// alpha as Encode does.
					w := color.NRGBA64Model.Convert(src.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
					g := color.NRGBA64Model.Convert(got.At(x, y)).(color.NRGBA64)
					wa := math.Round(math.Round(float64(w.A)/step) * step)
					if float64(g.A) != wa {
						t.Fatalf("alpha at (%d, %d) is %#04x, want %#04x, %#04x rounded to 10 bits", x, y, g.A, uint16(wa), w.A)
					}
					tol := colourTol
					if grey {
						tol = greyTol
					}
					d := max(math.Abs(float64(g.R)-float64(w.R)), math.Abs(float64(g.G)-float64(w.G)), math.Abs(float64(g.B)-float64(w.B)))
					if d > tol {
						t.Fatalf("colour at (%d, %d) is %v, want %v within %.1f", x, y, g, w, tol)
					}
				}
			}
		})
	}
}

// doubled returns the top left n × n pixels of m, or fewer if m is
// smaller, each made two by two pixels of the same colour, in an image
// of m's type with bounds at the origin. m must be an *image.Gray16, an
// *image.NRGBA64 or an *image.RGBA64.
func doubled(m image.Image, n int) image.Image {
	b := m.Bounds()
	r := image.Rect(0, 0, 2*min(b.Dx(), n), 2*min(b.Dy(), n))
	var out draw.Image
	switch m.(type) {
	case *image.Gray16:
		out = image.NewGray16(r)
	case *image.NRGBA64:
		out = image.NewNRGBA64(r)
	case *image.RGBA64:
		out = image.NewRGBA64(r)
	default:
		panic(fmt.Sprintf("doubled of %T", m))
	}
	for y := range r.Dy() {
		for x := range r.Dx() {
			out.Set(x, y, m.At(b.Min.X+x/2, b.Min.Y+y/2))
		}
	}
	return out
}

// sampleFormat is the format of the samples that Encode codes, which
// its colour description declares.
var sampleFormat = ycbcr.Format{MatrixCoefficients: sequenceColor.MatrixCoefficients, FullRange: sequenceColor.FullRange}

// convertedPlanes returns the samples that Encode converts m to, and
// those of its alpha image, nil for none: those of ycbcr.FromImage for
// an 8-bit image, and of ycbcr.ToPlanes at 10 bits for a 16-bit one.
func convertedPlanes(t *testing.T, m image.Image) (planes, alpha *ycbcr.Planes) {
	t.Helper()
	if bitDepth(m) == 10 {
		planes, alpha, err := ycbcr.ToPlanes(m, sampleFormat, 10)
		if err != nil {
			t.Fatal(err)
		}
		return planes, alpha
	}
	p, a, err := ycbcr.FromImage(m, sampleFormat)
	if err != nil {
		t.Fatal(err)
	}
	planes = planesOf(p)
	if a != nil {
		alpha = planesOf(a)
	}
	return planes, alpha
}

// samePixels reports whether a and b, whose strides and origins may
// differ, hold the same samples.
func samePixels(a, b *ycbcr.Planes) bool {
	if a.Width != b.Width || a.Height != b.Height || a.BitDepth != b.BitDepth || a.Monochrome != b.Monochrome {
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

// hdrColors are colour descriptions that EncodeHDR writes, with the
// 'nclx' property that it writes for each: the code points of the
// primaries and transfer characteristics as they are given, and the
// matrix coefficients and range of its own conversion, whatever the
// CICP says, with HDR metadata, values for which ITU-T H.265 specifies no
// meaning among them, and an ICC profile.
var hdrColors = []struct {
	name  string
	color Color
	want  heif.NCLX
}{
	{"bt2100-pq-mdcv-clli", Color{
		CICP:              CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true},
		MasteringDisplay:  (*MasteringDisplay)(&testMasteringDisplay),
		ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
	}, heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}},
	{"bt2100-hlg-limited", Color{
		CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 1},
	}, heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 9, FullRange: true}},
	{"bt709-pq-unknown-mdcv", Color{
		CICP:              CICP{ColorPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 0, FullRange: true},
		MasteringDisplay:  &MasteringDisplay{MaxLuminance: 50000},
		ContentLightLevel: &ContentLightLevel{},
	}, heif.NCLX{ColourPrimaries: 1, TransferCharacteristics: 16, MatrixCoefficients: 6, FullRange: true}},
	{"p3-srgb-icc", Color{
		CICP:       CICP{ColorPrimaries: 12, TransferCharacteristics: 13, MatrixCoefficients: 9},
		ICCProfile: testICCProfile,
	}, heif.NCLX{ColourPrimaries: 12, TransferCharacteristics: 13, MatrixCoefficients: 6, FullRange: true}},
	{"p3-hlg", Color{
		CICP: CICP{ColorPrimaries: 12, TransferCharacteristics: 18, MatrixCoefficients: 6, FullRange: true},
	}, heif.NCLX{ColourPrimaries: 12, TransferCharacteristics: 18, MatrixCoefficients: 6, FullRange: true}},
}

// hdrSources returns images that TestEncodeHDR encodes: a translucent
// gradient of 16-bit samples, of odd size and bounds away from the
// origin, the same at 8 bits, which EncodeHDR codes at 10 bits all the
// same, a grey one, and but under the race detector, where they would add
// seconds, the first image of at most 128 × 128 pixels of each kind of
// the corpus.
func hdrSources() []imagetest.Case {
	m := image.NewNRGBA64(image.Rect(3, -2, 22, 9))
	g := image.NewGray16(image.Rect(-5, 1, 12, 14))
	for y := range 11 {
		for x := range 19 {
			m.SetNRGBA64(3+x, y-2, color.NRGBA64{uint16(3000 * x), uint16(5000 * y), 0x9000, uint16(0xffff - 2000*x)})
		}
	}
	for y := range 13 {
		for x := range 17 {
			g.SetGray16(x-5, y+1, color.Gray16{uint16(3851*x + 97*y)})
		}
	}
	m8 := image.NewNRGBA(m.Rect)
	draw.Draw(m8, m8.Rect, m, m.Rect.Min, draw.Src)
	cs := []imagetest.Case{{Name: "gradient", Image: m}, {Name: "gradient-8-bit", Image: m8}, {Name: "gray16", Image: g}}
	if raceEnabled {
		return cs
	}
	seen := map[imagetest.Kind]bool{}
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() <= 128*128 && !seen[c.Kind] {
			seen[c.Kind] = true
			cs = append(cs, c)
		}
	}
	return cs
}

// TestEncodeHDR encodes images in each of hdrColors with EncodeHDR, at
// DefaultQuality and losslessly, and checks the file as checkFile does,
// with 10-bit frames and the 'nclx' property that hdrColors gives, and
// with the 'mdcv' and 'clli' properties of the colour, field for field;
// DecodeHDR must return the frames converted back to R′G′B′, the same
// colour description and the metadata, and at quality 100 the frames
// must hold exactly the samples that ycbcr.ToPlanes converts the image
// to at 10 bits.
func TestEncodeHDR(t *testing.T) {
	for _, c := range hdrSources() {
		for _, hc := range hdrColors {
			for _, q := range []int{DefaultQuality, 100} {
				t.Run(fmt.Sprintf("%s/%s/q%d", c.Name, hc.name, q), func(t *testing.T) {
					src := &HDRImage{Pixels: c.Image, Color: hc.color, Exif: testExif, XMP: testXMP}
					o := &Options{Quality: q}
					var buf bytes.Buffer
					if err := EncodeHDR(&buf, src, o); err != nil {
						t.Fatal(err)
					}
					e, err := encodeHDR(src, o)
					if err != nil {
						t.Fatal(err)
					}
					want := checkFileColor(t, buf.Bytes(), c.Image, e, 10, hc.want)
					f, err := heif.Read(bytes.NewReader(buf.Bytes()), heif.HeadersOnly)
					if err != nil {
						t.Fatal(err)
					}
					if !reflect.DeepEqual(f.Primary.MasteringDisplay, (*heif.MasteringDisplay)(hc.color.MasteringDisplay)) ||
						!reflect.DeepEqual(f.Primary.ContentLightLevel, (*heif.ContentLightLevel)(hc.color.ContentLightLevel)) {
						t.Errorf("'mdcv' %+v and 'clli' %+v, want %+v and %+v", f.Primary.MasteringDisplay, f.Primary.ContentLightLevel,
							hc.color.MasteringDisplay, hc.color.ContentLightLevel)
					}
					got, err := DecodeHDR(bytes.NewReader(buf.Bytes()))
					if err != nil {
						t.Fatalf("DecodeHDR: %v", err)
					}
					if err := sameImage(got.Pixels, want); err != nil {
						t.Errorf("DecodeHDR against the reconstruction: %v", err)
					}
					wantColor := hc.color
					wantColor.CICP = CICP{ColorPrimaries: hc.want.ColourPrimaries, TransferCharacteristics: hc.want.TransferCharacteristics, MatrixCoefficients: hc.want.MatrixCoefficients, FullRange: hc.want.FullRange}
					if !reflect.DeepEqual(got.Color, wantColor) || !bytes.Equal(got.Exif, testExif) || !bytes.Equal(got.XMP, testXMP) {
						t.Errorf("DecodeHDR returned %s, Exif %q and XMP %q; want %s and the metadata given",
							describeColor(got.Color), got.Exif, got.XMP, describeColor(wantColor))
					}
					if q < 100 {
						return
					}
					planes, alpha, err := ycbcr.ToPlanes(c.Image, ycbcr.Format{MatrixCoefficients: uint8(hc.want.MatrixCoefficients), FullRange: true}, 10)
					if err != nil {
						t.Fatal(err)
					}
					if !samePixels(framePlanes(e.color), planes) || alpha != nil && !samePixels(framePlanes(e.alpha), alpha) {
						t.Error("lossless frames differ from the samples of ycbcr.ToPlanes")
					}
				})
			}
		}
	}
}

// TestEncodeHDRDecoded checks that what DecodeHDR returns for the HDR
// fixtures, which avifenc wrote, EncodeHDR writes again with the same
// colour description and metadata, but for the matrix coefficients and
// range, which are those of its own conversion, and that DecodeHDR reads
// that file back.
func TestEncodeHDRDecoded(t *testing.T) {
	for _, name := range []string{"pq-alpha-clli.avif", "hlg.avif", "p3-10bit-limited.avif"} {
		t.Run(name, func(t *testing.T) {
			m := decodeHDRFixture(t, name)
			var buf bytes.Buffer
			if err := EncodeHDR(&buf, m, nil); err != nil {
				t.Fatal(err)
			}
			got, err := DecodeHDR(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			want := m.Color
			want.CICP.MatrixCoefficients, want.CICP.FullRange = ycbcr.BT601, true
			if want.CICP.ColorPrimaries == cicpBT2020 {
				want.CICP.MatrixCoefficients = ycbcr.BT2020NCL
			}
			if !reflect.DeepEqual(got.Color, want) || !bytes.Equal(got.Exif, m.Exif) || !bytes.Equal(got.XMP, m.XMP) {
				t.Errorf("DecodeHDR returned %s, want %s", describeColor(got.Color), describeColor(want))
			}
			if got.Pixels.Bounds() != m.Pixels.Bounds() || got.Pixels.ColorModel() != m.Pixels.ColorModel() {
				t.Errorf("DecodeHDR returned %T of %v, want %T of %v", got.Pixels, got.Pixels.Bounds(), m.Pixels, m.Pixels.Bounds())
			}
		})
	}
}

// TestEncodeHDRErrors checks that EncodeHDR returns a FormatError or an
// UnsupportedError, as it documents, before writing anything, and the
// writer's error as it is.
func TestEncodeHDRErrors(t *testing.T) {
	px := image.NewNRGBA64(image.Rect(0, 0, 4, 4))
	pq := CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
	hdr := func(c Color) *HDRImage { return &HDRImage{Pixels: px, Color: c} }
	large := make([]byte, 1<<24+1)
	for _, tc := range []struct {
		name string
		m    *HDRImage
		o    *Options
		want error
	}{
		{"nil image", nil, nil, FormatError("")},
		{"nil pixels", &HDRImage{Color: Color{CICP: pq}}, nil, FormatError("")},
		{"empty pixels", &HDRImage{Pixels: image.NewNRGBA64(image.Rectangle{}), Color: Color{CICP: pq}}, nil, FormatError("")},
		{"too wide", &HDRImage{Pixels: sized(image.Rect(0, 0, 65537, 1)), Color: Color{CICP: pq}}, nil, FormatError("")},
		{"unspecified primaries", hdr(Color{CICP: CICP{ColorPrimaries: 2, TransferCharacteristics: 16}}), nil, UnsupportedError("")},
		{"primaries 4", hdr(Color{CICP: CICP{ColorPrimaries: 4, TransferCharacteristics: 16}}), nil, UnsupportedError("")},
		{"primaries 265", hdr(Color{CICP: CICP{ColorPrimaries: 265, TransferCharacteristics: 16}}), nil, UnsupportedError("")},
		{"unspecified transfer", hdr(Color{CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 2}}), nil, UnsupportedError("")},
		{"BT.709 transfer", hdr(Color{CICP: CICP{ColorPrimaries: 1, TransferCharacteristics: 1}}), nil, UnsupportedError("")},
		{"BT.2020 transfer", hdr(Color{CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 14}}), nil, UnsupportedError("")},
		{"transfer 272", hdr(Color{CICP: CICP{ColorPrimaries: 9, TransferCharacteristics: 272}}), nil, UnsupportedError("")},
		{"unspecified with an ICC profile", hdr(Color{CICP: CICP{ColorPrimaries: 2, TransferCharacteristics: 2}, ICCProfile: testICCProfile}), nil, UnsupportedError("")},
		{"mastering display of 5 cd/m² only", hdr(Color{CICP: pq, MasteringDisplay: &MasteringDisplay{MaxLuminance: 50000, MinLuminance: 50000}}), nil, FormatError("")},
		{"ICC profile in the options", hdr(Color{CICP: pq}), &Options{ICCProfile: testICCProfile}, FormatError("")},
		{"Exif in the options", hdr(Color{CICP: pq}), &Options{Exif: testExif}, FormatError("")},
		{"XMP in the options", hdr(Color{CICP: pq}), &Options{XMP: testXMP}, FormatError("")},
		{"Exif with JPEG's identifier", &HDRImage{Pixels: px, Color: Color{CICP: pq}, Exif: append([]byte("Exif\x00\x00"), testExif...)}, nil, FormatError("")},
		{"large ICC profile", hdr(Color{CICP: pq, ICCProfile: large}), nil, UnsupportedError("")},
		{"large XMP", &HDRImage{Pixels: px, Color: Color{CICP: pq}, XMP: large}, nil, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := EncodeHDR(&buf, tc.m, tc.o)
			if reflect.TypeOf(err) != reflect.TypeOf(tc.want) || buf.Len() != 0 {
				t.Errorf("EncodeHDR: %v (%T), %d bytes written; want a %T and none", err, err, buf.Len(), tc.want)
			}
		})
	}

	errWrite := errors.New("write failed")
	if err := EncodeHDR(failingWriter{errWrite}, hdr(Color{CICP: pq}), nil); err != errWrite {
		t.Errorf("EncodeHDR to a failing writer: %v, want %v", err, errWrite)
	}
}
