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
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/bits"
	"reflect"
	"runtime"
	"slices"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// TestDecodeEncoded encodes every image of the corpus and its 16-bit
// versions at DefaultQuality and checks that Decode returns its frames as
// checkFile converts them from the encoder's reconstruction: of the same
// type, an *image.YCbCr, an *image.NYCbCrA or an *image.Gray, or an
// *image.NRGBA64 or an *image.Gray16 at 10 bits, with the same pixels,
// since the decoding process outputs exactly the reconstruction.
// DecodeConfig must report its colour model and size.
func TestDecodeEncoded(t *testing.T) {
	for _, c := range testCases() {
		t.Run(c.Name, func(t *testing.T) {
			e, err := encode(c.Image, nil)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := heif.Write(&buf, e.file); err != nil {
				t.Fatal(err)
			}
			want := checkFile(t, buf.Bytes(), c.Image, e)
			got := checkDecode(t, buf.Bytes())
			if err := sameImage(got, want); err != nil {
				t.Error(err)
			}
		})
	}
}

// checkDecode decodes data with Decode and DecodeConfig, and checks
// that they agree on the colour model and size and that the image's
// bounds start at the origin, and that DecodeFrameConfig reports the
// same colour model and a frame of at least as many pixels.
func checkDecode(t *testing.T, data []byte) image.Image {
	t.Helper()
	m, err := Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	c, err := DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	b := m.Bounds()
	if b.Min != (image.Point{}) {
		t.Errorf("bounds %v, want them at the origin", b)
	}
	if c.Width != b.Dx() || c.Height != b.Dy() || c.ColorModel != m.ColorModel() {
		t.Errorf("DecodeConfig %d × %d with %v, want %d × %d with the colour model of %T", c.Width, c.Height, c.ColorModel, b.Dx(), b.Dy(), m)
	}
	fc, err := DecodeFrameConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeFrameConfig: %v", err)
	}
	if fc.ColorModel != c.ColorModel || fc.Width*fc.Height < c.Width*c.Height {
		t.Errorf("DecodeFrameConfig %d × %d with %v, for an image of %d × %d with %v", fc.Width, fc.Height, fc.ColorModel, c.Width, c.Height, c.ColorModel)
	}
	return m
}

// sameImage reports how got differs from want in type, bounds or the
// 16-bit RGBA of any pixel.
func sameImage(got, want image.Image) error {
	if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", want) {
		return fmt.Errorf("%T, want %T", got, want)
	}
	b := got.Bounds()
	if b != want.Bounds() {
		return fmt.Errorf("bounds %v, want %v", b, want.Bounds())
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := got.At(x, y).RGBA()
			wr, wg, wb, wa := want.At(x, y).RGBA()
			if r != wr || g != wg || bl != wb || a != wa {
				return fmt.Errorf("pixel (%d, %d) is %v, want %v", x, y, got.At(x, y), want.At(x, y))
			}
		}
	}
	return nil
}

// TestDecodeRegistered checks that importing the package registers the
// "avif" format, so that image.Decode and image.DecodeConfig read the
// files that Encode writes.
func TestDecodeRegistered(t *testing.T) {
	data := encodeBytes(t, imagetest.Corpus()[11].Image, nil)
	m, name, err := image.Decode(bytes.NewReader(data))
	if err != nil || name != "avif" {
		t.Fatalf("image.Decode: format %q, %v; want \"avif\"", name, err)
	}
	want, err := Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := sameImage(m, want); err != nil {
		t.Errorf("image.Decode against Decode: %v", err)
	}
	if _, name, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || name != "avif" {
		t.Errorf("image.DecodeConfig: format %q, %v; want \"avif\"", name, err)
	}
}

// encodedFile returns the file that Encode writes for m at quality 50,
// as heif.Read reads it with its data, so that a test can change it and
// write it again with heif.Write.
func encodedFile(t *testing.T, m image.Image) *heif.File {
	t.Helper()
	f, err := heif.Read(bytes.NewReader(encodeBytes(t, m, &Options{Quality: 50})), heif.WithData)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// writeFile writes f with heif.Write.
func writeFile(t *testing.T, f *heif.File) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := heif.Write(&buf, f); err != nil {
		t.Fatalf("heif.Write: %v", err)
	}
	return buf.Bytes()
}

// alphaItem returns an item of the frame that av1.Encode codes for m,
// with the colour description c, as an alpha image of the file of an
// image of m's size.
func alphaItem(t *testing.T, m image.Image, c *av1.Color) *heif.Image {
	t.Helper()
	e, err := av1.Encode(m, &av1.Options{Quality: av1.MaxQuality, Color: c})
	if err != nil {
		t.Fatal(err)
	}
	a := item(e)
	return &a
}

// TestDecodeErrors checks that Decode, DecodeConfig and
// DecodeFrameConfig return the same kind of error for files that break
// a requirement of AVIF that they check, or that use a feature outside
// the package's scope.
func TestDecodeErrors(t *testing.T) {
	opaque := imagetest.Corpus()[1].Image // photo-rgba, 256 × 192
	alpha := imagetest.Corpus()[12].Image // alpha-ramp, 128 × 96
	gray := func(w, h int) *image.Gray { return image.NewGray(image.Rect(0, 0, w, h)) }
	const isFormat, isUnsupported, isEOF = 0, 1, 2
	for _, tc := range []struct {
		name   string
		data   func(t *testing.T) []byte
		reason int
	}{
		{"empty", func(*testing.T) []byte { return nil }, isEOF},
		{"truncated", func(t *testing.T) []byte {
			b := encodeBytes(t, opaque, nil)
			return b[:len(b)-1]
		}, isEOF},
		{"'clap' outside the image", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{clap(image.Rect(0, 0, 257, 100), 256, 192)}
			return writeFile(t, f)
		}, isFormat},
		{"'clap' not anchored at the top left", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{clap(image.Rect(28, 46, 228, 146), 256, 192)}
			return writeFile(t, f)
		}, isFormat},
		{"'clap' of a fractional size", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{{Kind: heif.CleanApertureTransform, Aperture: heif.CleanAperture{
				WidthN: 201, WidthD: 2, HeightN: 100, HeightD: 1, HorizOffN: -155, HorizOffD: 2, VertOffN: -46, VertOffD: 1,
			}}}
			return writeFile(t, f)
		}, isUnsupported},
		{"alpha image with other transformative properties", func(t *testing.T) []byte {
			f := encodedFile(t, alpha)
			f.Primary.Transforms = []heif.Transform{{Kind: heif.RotationTransform, Angle: 1}}
			f.Alpha.Transforms = []heif.Transform{{Kind: heif.RotationTransform, Angle: 3}}
			return writeFile(t, f)
		}, isUnsupported},
		{"PQ", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
			return writeFile(t, f)
		}, isUnsupported},
		{"YCgCo", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Color.MatrixCoefficients = 8
			return writeFile(t, f)
		}, isUnsupported},
		// AV1 allows the identity matrix only for 4:4:4 (Section 6.4.2),
		// but a 'colr' property overrides the sequence header.
		{"identity matrix of 4:2:0 samples", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Color.MatrixCoefficients = 0
			return writeFile(t, f)
		}, isUnsupported},
		{"'av1C' of another level", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Config.SeqLevelIdx0 = 5
			return writeFile(t, f)
		}, isFormat},
		{"'av1C' of 10 bits", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Config.HighBitdepth = true
			return writeFile(t, f)
		}, isFormat},
		{"'ispe' of another size", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Width++
			return writeFile(t, f)
		}, isFormat},
		{"item data cut inside an OBU", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Data = f.Primary.Data[:len(f.Primary.Data)-1]
			return writeFile(t, f)
		}, isFormat},
		{"item data without a frame", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			_, n, err := av1.ReadOBU(f.Primary.Data)
			if err != nil {
				t.Fatal(err)
			}
			f.Primary.Data = f.Primary.Data[:n]
			return writeFile(t, f)
		}, isFormat},
		{"alpha image in the limited range", func(t *testing.T) []byte {
			f := encodedFile(t, alpha)
			f.Alpha = alphaItem(t, gray(128, 96), &av1.Color{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2})
			return writeFile(t, f)
		}, isFormat},
		{"alpha image in colour", func(t *testing.T) []byte {
			// heif.Write takes 'av1C' to be monochrome, as heif.Read
			// requires, so the sequence header contradicts it.
			f := encodedFile(t, alpha)
			f.Alpha = alphaItem(t, image.NewYCbCr(image.Rect(0, 0, 128, 96), image.YCbCrSubsampleRatio420), nil)
			f.Alpha.Config.Monochrome = true
			return writeFile(t, f)
		}, isFormat},
		{"alpha frame of another size", func(t *testing.T) []byte {
			f := encodedFile(t, alpha)
			f.Alpha = alphaItem(t, gray(128, 98), nil)
			f.Alpha.Width, f.Alpha.Height = 128, 96
			return writeFile(t, f)
		}, isFormat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.data(t)
			m, err := Decode(bytes.NewReader(data))
			if m != nil {
				t.Errorf("Decode returned %T with an error", m)
			}
			_, cfgErr := DecodeConfig(bytes.NewReader(data))
			_, frameErr := DecodeFrameConfig(bytes.NewReader(data))
			var fe FormatError
			var ue UnsupportedError
			for _, e := range []struct {
				what string
				err  error
			}{{"Decode", err}, {"DecodeConfig", cfgErr}, {"DecodeFrameConfig", frameErr}} {
				var ok bool
				switch tc.reason {
				case isFormat:
					ok = errors.As(e.err, &fe)
				case isUnsupported:
					ok = errors.As(e.err, &ue)
				default:
					ok = e.err == io.ErrUnexpectedEOF
				}
				if !ok {
					t.Errorf("%s: %v (%T)", e.what, e.err, e.err)
				}
			}
		})
	}
}

// TestDecodeImageSequence checks that a file with the 'avis' brand of
// an image sequence returns an UnsupportedError rather than its first
// frame or its primary item.
func TestDecodeImageSequence(t *testing.T) {
	data := encodeBytes(t, imagetest.Corpus()[1].Image, nil)
	// The 'ftyp' box Encode writes lists 'avif', 'mif1' and 'miaf'
	// among its compatible_brands; the last becomes 'avis'.
	i := bytes.Index(data, []byte("miaf"))
	if i < 0 || i > 32 {
		t.Fatal("no 'miaf' brand in the 'ftyp' box")
	}
	copy(data[i:], "avis")
	var ue UnsupportedError
	if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &ue) {
		t.Errorf("Decode: %v, want an UnsupportedError", err)
	}
	if _, err := DecodeConfig(bytes.NewReader(data)); !errors.As(err, &ue) {
		t.Errorf("DecodeConfig: %v, want an UnsupportedError", err)
	}
}

// errReader returns err after the bytes of r.
type errReader struct {
	r   io.Reader
	err error
}

func (e *errReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if err == io.EOF {
		return n, e.err
	}
	return n, err
}

// TestDecodeReaderError checks that an error from the reader is
// returned as it is.
func TestDecodeReaderError(t *testing.T) {
	errRead := errors.New("read failed")
	data := encodeBytes(t, imagetest.Corpus()[1].Image, nil)
	for _, n := range []int{0, 20, len(data) / 2} {
		if _, err := Decode(&errReader{bytes.NewReader(data[:n]), errRead}); err != errRead {
			t.Errorf("Decode after %d bytes: %v, want %v", n, err, errRead)
		}
		if _, err := DecodeConfig(&errReader{bytes.NewReader(data[:n]), errRead}); err != errRead {
			t.Errorf("DecodeConfig after %d bytes: %v, want %v", n, err, errRead)
		}
	}
}

// TestDecodeColorModels checks the colour models that DecodeConfig
// reports for the files that Encode writes: those of *image.YCbCr,
// *image.NYCbCrA and *image.Gray.
func TestDecodeColorModels(t *testing.T) {
	for _, tc := range []struct {
		m    image.Image
		want color.Model
	}{
		{imagetest.Corpus()[1].Image, color.YCbCrModel},
		{imagetest.Corpus()[12].Image, color.NYCbCrAModel},
		{imagetest.Corpus()[3].Image, color.GrayModel},
	} {
		c, err := DecodeConfig(bytes.NewReader(encodeBytes(t, tc.m, nil)))
		if err != nil {
			t.Fatal(err)
		}
		if c.ColorModel != tc.want {
			t.Errorf("colour model of %T: %v, want %v", tc.m, c.ColorModel, tc.want)
		}
	}
}

// TestDecodeTransforms checks that Decode applies the transformative
// properties of the primary item, in their order of association, to the
// colour image and its alpha image: the image must be of the type that
// Decode returns for the file without them, with the pixels that
// transformRef places, DecodeConfig must report its size, and
// DecodeFrameConfig the size of the frame. The alpha
// image carries the same properties, as libavif writes them, or none.
func TestDecodeTransforms(t *testing.T) {
	irot := func(n uint8) heif.Transform { return heif.Transform{Kind: heif.RotationTransform, Angle: n} }
	imir := func(axis uint8) heif.Transform { return heif.Transform{Kind: heif.MirrorTransform, Axis: axis} }
	corpus := imagetest.Corpus()
	for _, c := range []imagetest.Case{corpus[2], corpus[3], corpus[12], corpus[14], corpus[21], corpus[23]} {
		b := c.Image.Bounds()
		w, h := b.Dx(), b.Dy()
		for _, tc := range []struct {
			name string
			ts   []heif.Transform
			ref  func(transformRef) transformRef
		}{
			{"crop", []heif.Transform{clap(image.Rect(0, 0, w-3, h/2+1), w, h)}, func(r transformRef) transformRef {
				return r.crop(image.Rect(0, 0, w-3, h/2+1))
			}},
			{"rotate 90", []heif.Transform{irot(1)}, func(r transformRef) transformRef { return r.rotate(1) }},
			{"rotate 180", []heif.Transform{irot(2)}, func(r transformRef) transformRef { return r.rotate(2) }},
			{"mirror top and bottom", []heif.Transform{imir(0)}, func(r transformRef) transformRef { return r.mirror(0) }},
			{"mirror left and right", []heif.Transform{imir(1)}, func(r transformRef) transformRef { return r.mirror(1) }},
			{"crop, rotate 270 and mirror left and right", []heif.Transform{clap(image.Rect(0, 0, w-1, h), w, h), irot(3), imir(1)}, func(r transformRef) transformRef {
				return r.crop(image.Rect(0, 0, w-1, h)).rotate(3).mirror(1)
			}},
			{"mirror before rotate", []heif.Transform{imir(0), irot(1)}, func(r transformRef) transformRef { return r.mirror(0).rotate(1) }},
		} {
			for _, alpha := range []string{"same", "none"} {
				t.Run(c.Name+"/"+tc.name+"/alpha "+alpha, func(t *testing.T) {
					f := encodedFile(t, c.Image)
					if alpha == "none" && f.Alpha == nil {
						t.Skip("no alpha image")
					}
					plain := checkDecode(t, writeFile(t, f))
					f.Primary.Transforms = tc.ts
					if f.Alpha != nil && alpha == "same" {
						f.Alpha.Transforms = tc.ts
					}
					data := writeFile(t, f)
					got := checkDecode(t, data)
					if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", plain) {
						t.Errorf("%T, want %T", got, plain)
					}
					if fc, err := DecodeFrameConfig(bytes.NewReader(data)); err != nil || fc.Width != w || fc.Height != h {
						t.Errorf("DecodeFrameConfig %d × %d, %v; want the frame of %d × %d", fc.Width, fc.Height, err, w, h)
					}
					ref := tc.ref(newTransformRef(w, h))
					if err := sameColors(got, ref.apply(plain)); err != nil {
						t.Error(err)
					}
				})
			}
		}
	}
}

// TestDecodeUncropped checks that a clean aperture that is not anchored
// at the top left of the image is applied when the file holds the
// un-cropped image as another item, as AVIF Section 2.2.3 allows, and
// that a 4:2:0 image cropped at an odd origin is returned with 4:4:4
// chroma, each pixel taking the chroma sample that covered it.
func TestDecodeUncropped(t *testing.T) {
	m := imagetest.Corpus()[2].Image // photo-ycbcr420, 256 × 192
	f := encodedFile(t, m)
	plain := checkDecode(t, writeFile(t, f))
	crop := image.Rect(31, 17, 200, 150)
	f.Primary.Transforms = []heif.Transform{clap(crop, 256, 192)}
	data := writeFile(t, f)
	var fe FormatError
	if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &fe) {
		t.Fatalf("Decode without the un-cropped image: %v, want a FormatError", err)
	}
	got := checkDecode(t, withUncropped(t, data))
	ycc, ok := got.(*image.YCbCr)
	if !ok || ycc.SubsampleRatio != image.YCbCrSubsampleRatio444 {
		t.Fatalf("%T, want a 4:4:4 *image.YCbCr", got)
	}
	if err := sameColors(got, newTransformRef(256, 192).crop(crop).apply(plain)); err != nil {
		t.Error(err)
	}
}

// withUncropped returns the file that heif.Write wrote, data, with a
// second item that is not hidden: an item of type 'av01' that shares
// the primary item's 'ispe' property and its data, as the un-cropped
// image of AVIF Section 2.2.3.
func withUncropped(t *testing.T, data []byte) []byte {
	t.Helper()
	// heif.Write writes item IDs 1 and 2 with an 'infe' box of version 2
	// for each, an 'iloc' box of version 0 with 4-byte offsets and
	// lengths and no base offset, and an 'ipma' box of version 0 with
	// 1-byte indices, the first property of the primary item being its
	// 'ispe'. Item 3 is added after them, and its data is the primary
	// item's extent.
	out := append([]byte(nil), data...)
	edit := func(box string, f func(payload []byte) []byte) {
		i := bytes.Index(out, []byte(box))
		if i < 4 {
			t.Fatalf("no %q box", box)
		}
		start := i - 4
		size := int(uint32(out[start])<<24 | uint32(out[start+1])<<16 | uint32(out[start+2])<<8 | uint32(out[start+3]))
		payload := f(append([]byte(nil), out[i+4:start+size]...))
		n := len(payload) + 8
		box8 := append([]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}, box...)
		grow := n - size
		out = append(out[:start:start], append(append(box8, payload...), out[start+size:]...)...)
		// Grow the boxes that contain this one: 'meta', and 'iprp' for
		// 'ipma'.
		for _, parent := range []string{"meta", "iprp"} {
			j := bytes.Index(out, []byte(parent)) - 4
			if j < 0 || j > start {
				continue
			}
			ps := int(uint32(out[j])<<24|uint32(out[j+1])<<16|uint32(out[j+2])<<8|uint32(out[j+3])) + grow
			out[j], out[j+1], out[j+2], out[j+3] = byte(ps>>24), byte(ps>>16), byte(ps>>8), byte(ps)
		}
	}
	edit("iinf", func(p []byte) []byte {
		p[5]++ // entry_count, 16 bits after the FullBox header
		return append(p, 0, 0, 0, 21, 'i', 'n', 'f', 'e', 2, 0, 0, 0, 0, 3, 0, 0, 'a', 'v', '0', '1', 0)
	})
	edit("ipma", func(p []byte) []byte {
		p[7]++ // entry_count, 32 bits after the FullBox header
		return append(p, 0, 3, 1, 1)
	})
	edit("iloc", func(p []byte) []byte {
		// Each entry is an item_ID, a data_reference_index and an
		// extent_count of 16 bits and an extent_offset and an
		// extent_length of 32. The 'mdat' box comes after the 'meta'
		// box, which grows by the 'infe' box, the 'ipma' entry and the
		// 'iloc' entry, so every offset moves by as much.
		const entry, grow = 14, 21 + 4 + 14
		p[7]++ // item_count, 16 bits after the FullBox header and sizes
		p = append(p, 0, 3)
		p = append(p, p[8+2:8+entry]...)
		for k := range int(p[7]) {
			e := p[8+entry*k+6:]
			off := int(uint32(e[0])<<24|uint32(e[1])<<16|uint32(e[2])<<8|uint32(e[3])) + grow
			e[0], e[1], e[2], e[3] = byte(off>>24), byte(off>>16), byte(off>>8), byte(off)
		}
		return p
	})
	return out
}

// largeItem returns an image item whose AV1 data declares a frame of
// width × height luma samples at bitDepth bits, without the tiles that
// would code it: the sequence and frame headers of the frame that
// av1.Encode codes for the small image m, with the size changed, and one
// byte of data for each tile. DecodeConfig parses the headers but
// decodes no tile, so it reads the item as a whole image.
func largeItem(t *testing.T, m image.Image, width, height, bitDepth int) heif.Image {
	t.Helper()
	e, err := av1.Encode(m, &av1.Options{Quality: 50})
	if err != nil {
		t.Fatal(err)
	}
	small, err := av1.ParseImage(e.Data)
	if err != nil {
		t.Fatal(err)
	}
	seq := *small.Sequence
	seq.FrameWidthBits = bits.Len(uint(width - 1))
	seq.FrameHeightBits = bits.Len(uint(height - 1))
	seq.MaxFrameWidth, seq.MaxFrameHeight = width, height
	seq.ColorConfig.BitDepth = bitDepth
	hdr := *small.Header
	hdr.UpscaledWidth, hdr.FrameWidth, hdr.FrameHeight = width, width, height
	hdr.RenderWidth, hdr.RenderHeight = width, height
	hdr.MiCols, hdr.MiRows = 2*((width+7)>>3), 2*((height+7)>>3)
	hdr.TileInfo = uniformTiles(hdr.MiCols, hdr.MiRows)

	seqPayload, err := av1.AppendSequenceHeader(nil, &seq)
	if err != nil {
		t.Fatal(err)
	}
	h := av1.OBUHeader{Type: av1.OBUFrame}
	payload, err := av1.AppendFrameHeader(nil, &seq, h, &hdr, false)
	if err != nil {
		t.Fatal(err)
	}
	tiles := make([][]byte, hdr.TileInfo.NumTiles())
	for i := range tiles {
		tiles[i] = []byte{0x80}
	}
	if payload, err = av1.AppendTileGroup(payload, &hdr, 0, tiles, true); err != nil {
		t.Fatal(err)
	}
	data := av1.AppendOBU(nil, av1.OBUHeader{Type: av1.OBUSequenceHeader}, seqPayload)
	return item(&av1.Encoded{Sequence: &seq, Data: av1.AppendOBU(data, h, payload)})
}

// uniformTiles returns the tile info of tile_info() (AV1 Section 5.9.15)
// for a frame of miCols × miRows mode info units in 64 × 64
// superblocks, with uniform_tile_spacing_flag set and as few tiles as
// MAX_TILE_WIDTH and MAX_TILE_AREA allow, each of whose sizes but the
// last's is coded in one byte.
func uniformTiles(miCols, miRows int) av1.TileInfo {
	const sbShift, maxTileWidthSb, maxTileAreaSb = 4, 4096 >> 6, 4096 * 2304 >> 12
	tileLog2 := func(blkSize, target int) int {
		k := 0
		for blkSize<<k < target {
			k++
		}
		return k
	}
	starts := func(n, log2, mi int) []int {
		size := (n + 1<<log2 - 1) >> log2
		var s []int
		for sb := 0; sb < n; sb += size {
			s = append(s, sb<<sbShift)
		}
		return append(s, mi)
	}
	sbCols, sbRows := (miCols+15)>>sbShift, (miRows+15)>>sbShift
	colsLog2 := tileLog2(maxTileWidthSb, sbCols)
	rowsLog2 := max(tileLog2(maxTileAreaSb, sbRows*sbCols)-colsLog2, 0)
	ti := av1.TileInfo{
		UniformSpacing: true, TileColsLog2: colsLog2, TileRowsLog2: rowsLog2,
		MiColStarts: starts(sbCols, colsLog2, miCols), MiRowStarts: starts(sbRows, rowsLog2, miRows),
	}
	ti.TileCols, ti.TileRows = len(ti.MiColStarts)-1, len(ti.MiRowStarts)-1
	if ti.NumTiles() > 1 {
		ti.TileSizeBytes = 1
	}
	return ti
}

// TestDecodeConfigLargestImage checks the check that the package
// documentation asks a caller decoding untrusted input to make before
// Decode: files of a few hundred bytes that declare a frame of 2²⁶ luma
// samples, the most that Decode decodes, report its size through
// DecodeFrameConfig, and the size of the image through DecodeConfig,
// without allocating for it, with an alpha image of the same size as
// well. A clean aperture of one pixel makes the image that small but not
// the frame. A frame of more samples returns the UnsupportedError of
// Decode from both too, so that the size DecodeFrameConfig reports never
// exceeds the limit.
func TestDecodeConfigLargestImage(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	gray := image.NewGray(image.Rect(0, 0, 16, 16))
	for _, tc := range []struct {
		name                    string
		width, height, bitDepth int
		color, alpha            image.Image
		crop                    bool
		model                   color.Model // nil for an UnsupportedError
	}{
		{"8-bit 8192 × 8192", 8192, 8192, 8, ycc, nil, false, color.YCbCrModel},
		{"10-bit 8192 × 8192 with alpha", 8192, 8192, 10, ycc, gray, false, color.NRGBA64Model},
		{"8-bit monochrome 65536 × 1024", 65536, 1024, 8, gray, nil, false, color.GrayModel},
		{"8-bit 8192 × 8192 cropped to 1 × 1", 8192, 8192, 8, ycc, gray, true, color.NYCbCrAModel},
		{"8-bit 8192 × 8193", 8192, 8193, 8, ycc, nil, false, nil},
		{"8-bit 65536 × 65536 with alpha", 65536, 65536, 8, ycc, gray, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := encodedFile(t, ycc)
			p := largeItem(t, tc.color, tc.width, tc.height, tc.bitDepth)
			f.Primary.Width, f.Primary.Height, f.Primary.Config, f.Primary.Data = p.Width, p.Height, p.Config, p.Data
			if tc.alpha != nil {
				a := largeItem(t, tc.alpha, tc.width, tc.height, tc.bitDepth)
				f.Alpha = &a
			}
			wantW, wantH := tc.width, tc.height
			if tc.crop {
				f.Primary.Transforms = []heif.Transform{clap(image.Rect(0, 0, 1, 1), tc.width, tc.height)}
				f.Alpha.Transforms = f.Primary.Transforms
				wantW, wantH = 1, 1
			}
			data := writeFile(t, f)

			for _, d := range []struct {
				name          string
				decode        func(io.Reader) (image.Config, error)
				width, height int
			}{
				{"DecodeConfig", DecodeConfig, wantW, wantH},
				{"DecodeFrameConfig", DecodeFrameConfig, tc.width, tc.height},
			} {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				c, err := d.decode(bytes.NewReader(data))
				runtime.ReadMemStats(&after)
				if tc.model == nil {
					var ue UnsupportedError
					if !errors.As(err, &ue) {
						t.Errorf("%s of %d bytes: %v, want an UnsupportedError", d.name, len(data), err)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s of %d bytes: %v", d.name, len(data), err)
				}
				if c.Width != d.width || c.Height != d.height || c.ColorModel != tc.model {
					t.Errorf("%s = %d × %d %v, want %d × %d %v", d.name, c.Width, c.Height, c.ColorModel, d.width, d.height, tc.model)
				}
				if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
					t.Errorf("%s allocated %d bytes for a %d-byte file", d.name, n, len(data))
				}
			}
			if tc.model == nil {
				var ue UnsupportedError
				if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &ue) {
					t.Errorf("Decode of %d bytes: %v, want an UnsupportedError", len(data), err)
				}
			}
		})
	}
}

// maxDecodeBytes is the most that Decode allocates for each pixel of the
// frame with its sides rounded up to multiples of 128, besides the file
// and the copies of its data, and maxDecodeFixed what it allocates
// besides, as the package documentation states: up to 48 bytes per pixel
// for the colour frame and 24 for the alpha frame, which is monochrome,
// and 512 KiB for each, which TestDecodeMemory in internal/av1 checks on
// the monochrome and 4:2:0 frames that take the most and
// TestAV1DecodeArgonMemory in internal/interop on frames of every
// subsampling, 8 bytes per pixel for the conversion, 8 for the copy that a
// transformative property makes, and 4 MiB for the container, which
// TestReadLargestMeta in internal/heif checks.
const (
	maxDecodeBytes = 48 + 24 + 8 + 8
	maxDecodeFixed = 2*512<<10 + 4<<20
)

// TestDecodeMemory checks maxDecodeBytes and maxDecodeFixed on the files
// under testdata, which avifenc wrote with each conversion, alpha, 10
// bits, film grain, tiles and the transformative properties, and on
// those that Encode writes for the images of the corpus with alpha.
func TestDecodeMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("measures allocations, which the race detector adds to")
	}
	files := map[string][]byte{}
	for _, fx := range fixtures {
		if fx.typ != "" {
			files[fx.name] = readFixture(t, fx.name)
		}
	}
	for _, c := range testCorpus() {
		if c.Kind == imagetest.Alpha {
			files[c.Name] = encodeBytes(t, c.Image, nil)
		}
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Decode(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			c, err := DecodeFrameConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			pixels := uint64((c.Width+127)&^127) * uint64((c.Height+127)&^127)
			n := after.TotalAlloc - before.TotalAlloc
			if n > maxDecodeBytes*pixels+maxDecodeFixed+2*uint64(len(data)) {
				t.Errorf("Decode allocated %d bytes for a %d-byte file and %d pixels of the frame rounded up to superblocks, want at most %d per pixel and %d more", n, len(data), pixels, maxDecodeBytes, maxDecodeFixed)
			}
		})
	}
}

// TestDecodeAll checks that DecodeAll returns each fixture as one frame,
// the image that Decode returns, played once, with the configuration that
// DecodeConfig returns and the metadata that avifenc wrote.
func TestDecodeAll(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			data := readFixture(t, fx.name)
			a, err := DecodeAll(bytes.NewReader(data))
			if fx.typ == "" {
				var ue UnsupportedError
				if !errors.As(err, &ue) {
					t.Errorf("DecodeAll: %v, want an UnsupportedError", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			m := checkDecode(t, data)
			c, _ := DecodeConfig(bytes.NewReader(data))
			if a.Config != c || len(a.Frames) != 1 || a.LoopCount != 1 || a.Frames[0].Duration != 0 {
				t.Fatalf("DecodeAll returned %+v with %d frames and loop count %d, want %+v and one frame of duration 0, played once",
					a.Config, len(a.Frames), a.LoopCount, c)
			}
			if err := sameImage(a.Frames[0].Image, m); err != nil {
				t.Error(err)
			}
			want := fixtureMetadata[fx.name]
			if !bytes.Equal(a.ICCProfile, want.ICCProfile) || !bytes.Equal(a.Exif, want.Exif) || !bytes.Equal(a.XMP, want.XMP) {
				t.Errorf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, want %q, %q and %q",
					a.ICCProfile, a.Exif, a.XMP, want.ICCProfile, want.Exif, want.XMP)
			}
		})
	}
}

// TestDecodeAllMetadataErrors checks that DecodeAll returns the errors of
// the metadata items as the package's own error types, for a file whose
// image Decode reads.
func TestDecodeAllMetadataErrors(t *testing.T) {
	data := readFixture(t, "metadata.avif")
	// The 'iloc' entry of the Exif item, item 2: one extent of 24 bytes.
	entry := []byte{0, 2, 0, 0, 0, 1}
	i := bytes.Index(data, entry)
	if i < 0 || bytes.Count(data, entry) != 1 {
		t.Fatal("no unique 'iloc' entry for the Exif item")
	}
	for _, tc := range []struct {
		name   string
		length uint32
		offset uint32
		want   error
	}{
		{"Exif larger than 16 MiB", 1<<24 + 5, 6, UnsupportedError("")},
		{"exif_tiff_header_offset past the end", 24, 21, FormatError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Clone(data)
			binary.BigEndian.PutUint32(b[i+10:], tc.length)
			off := binary.BigEndian.Uint32(b[i+6:])
			binary.BigEndian.PutUint32(b[off:], tc.offset)
			if _, err := Decode(bytes.NewReader(b)); err != nil {
				t.Fatalf("Decode: %v", err)
			}
			_, err := DecodeAll(bytes.NewReader(b))
			if fmt.Sprintf("%T", err) != fmt.Sprintf("%T", tc.want) {
				t.Errorf("DecodeAll: %v (%T), want a %T", err, err, tc.want)
			}
		})
	}
}

// readSequence returns the image sequence of the fixture name, with
// samples that a test may change without changing the others.
func readSequence(t *testing.T, name string) *heif.Sequence {
	t.Helper()
	f, err := heif.Read(bytes.NewReader(readFixture(t, name)), heif.WithSequence)
	if err != nil || f.Sequence == nil {
		t.Fatalf("heif.Read: %+v, %v", f, err)
	}
	s := f.Sequence
	s.Color.Samples = slices.Clone(s.Color.Samples)
	if s.Alpha != nil {
		s.Alpha.Samples = slices.Clone(s.Alpha.Samples)
	}
	return s
}

// TestDecodeAllSequenceWriter checks that DecodeAll returns the frames of
// the fixtures that writeSequence writes again as it returns those of
// the fixtures, so that TestDecodeAllSequenceErrors changes nothing but
// what it means to.
func TestDecodeAllSequenceWriter(t *testing.T) {
	for _, fx := range sequenceFixtures {
		t.Run(fx.name, func(t *testing.T) {
			want, err := DecodeAll(bytes.NewReader(readFixture(t, fx.name)))
			if err != nil {
				t.Fatal(err)
			}
			got, err := DecodeAll(bytes.NewReader(writeSequence(readSequence(t, fx.name))))
			if err != nil {
				t.Fatal(err)
			}
			if got.LoopCount != want.LoopCount || len(got.Frames) != len(want.Frames) {
				t.Fatalf("loop count %d and %d frames, want %d and %d", got.LoopCount, len(got.Frames), want.LoopCount, len(want.Frames))
			}
			for i := range got.Frames {
				if err := sameImage(got.Frames[i].Image, want.Frames[i].Image); err != nil || got.Frames[i].Duration != want.Frames[i].Duration {
					t.Errorf("frame %d of duration %v, want %v: %v", i, got.Frames[i].Duration, want.Frames[i].Duration, err)
				}
			}
		})
	}
}

// TestDecodeAllSequenceErrors checks the errors that DecodeAll returns
// for image sequences whose AV1 samples break what AV1-ISOBMFF and AVIF
// require of a track, or that it does not decode, and that
// DecodeAllConfig returns the same error for those that DecodeAll finds
// before it decodes a frame, and reports the others' frames.
func TestDecodeAllSequenceErrors(t *testing.T) {
	other := readSequence(t, "sequence-monochrome.avif").Color.Samples[0]
	for _, tc := range []struct {
		name string
		edit func(s *heif.Sequence)
		want error
		// config reports an error that DecodeAll finds before it
		// decodes a frame, which DecodeAllConfig returns too.
		config bool
	}{
		{"first sample not a sync sample", func(s *heif.Sequence) { s.Color.Samples[0].Sync = false }, FormatError(""), true},
		{"sync sample without a sequence header", func(s *heif.Sequence) { s.Color.Samples[1].Sync = true }, FormatError(""), false},
		{"sync sample without a key frame", func(s *heif.Sequence) {
			// The temporal delimiter and the sequence header of the
			// first sample, before the inter frame of the second.
			first, second := s.Color.Samples[0].Data, s.Color.Samples[1].Data
			o, n, err := av1.ReadOBU(first[2:])
			if err != nil || o.Header.Type != av1.OBUSequenceHeader || !bytes.HasPrefix(second, []byte{0x12, 0}) {
				panic(fmt.Sprintf("first sample of %+v, %v", o.Header, err))
			}
			s.Color.Samples[1] = heif.Sample{Data: slices.Concat(first[:2+n], second[2:]), Duration: s.Color.Samples[1].Duration, Sync: true}
		}, FormatError(""), false},
		{"sequence header that changes", func(s *heif.Sequence) {
			s.Color.Samples[1].Data, s.Color.Samples[1].Sync = other.Data, true
		}, FormatError(""), false},
		{"'av1C' of another level", func(s *heif.Sequence) { s.Color.Config.SeqLevelIdx0++ }, FormatError(""), true},
		{"sample entry larger than the frames", func(s *heif.Sequence) { s.Color.Width++; s.Alpha.Width++ }, FormatError(""), true},
		{"sample of no frame", func(s *heif.Sequence) { s.Color.Samples[1].Data = []byte{0x12, 0} }, FormatError(""), false},
		{"OBU past the end of a sample", func(s *heif.Sequence) {
			d := s.Color.Samples[1].Data
			s.Color.Samples[1].Data = d[:len(d)-1]
		}, FormatError(""), false},
		{"alpha sample of no frame", func(s *heif.Sequence) { s.Alpha.Samples[2].Data = []byte{0x12, 0} }, FormatError(""), false},
		{"alpha first sample not a sync sample", func(s *heif.Sequence) { s.Alpha.Samples[0].Sync = false }, FormatError(""), true},
		{"sample of two frames", func(s *heif.Sequence) {
			// The sample of the third, without its temporal delimiter.
			third := s.Color.Samples[2].Data
			if !bytes.HasPrefix(third, []byte{0x12, 0}) {
				panic("sample without a temporal delimiter")
			}
			s.Color.Samples[1].Data = slices.Concat(s.Color.Samples[1].Data, third[2:])
		}, UnsupportedError(""), false},
		{"alpha samples of other durations", func(s *heif.Sequence) { s.Alpha.Samples[1].Duration++ }, UnsupportedError(""), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := readSequence(t, "sequence-alpha.avif")
			tc.edit(s)
			data := writeSequence(s)
			_, err := DecodeAll(bytes.NewReader(data))
			if reflect.TypeOf(err) != reflect.TypeOf(tc.want) {
				t.Errorf("DecodeAll: %v (%T), want a %T", err, err, tc.want)
			}
			c, cerr := DecodeAllConfig(bytes.NewReader(data))
			switch {
			case tc.config && cerr != err:
				t.Errorf("DecodeAllConfig: %v, want the error of DecodeAll, %v", cerr, err)
			case !tc.config && cerr != nil:
				t.Errorf("DecodeAllConfig: %v, want the frames that DecodeAll would decode", cerr)
			case !tc.config && c.Frames != len(s.Color.Samples):
				t.Errorf("DecodeAllConfig reported %d frames, want %d", c.Frames, len(s.Color.Samples))
			}
		})
	}
}

// TestDecodeAllSequenceSmallerFrame checks that DecodeAll returns an
// UnsupportedError for a frame smaller than the sample entry, which AV1
// allows, with frame_size_override_flag (Section 5.9.2), below the
// maximum size of the sequence header, which AV1-ISOBMFF Section 2.2.4
// requires the sample entry to be, but which would not be of the size of
// the Animation, and that DecodeAllConfig returns it too. The sequence is the first sample of
// sequence-monochrome.avif, its key frame, with a maximum 16 samples
// wider than the frame, and without its alpha track.
func TestDecodeAllSequenceSmallerFrame(t *testing.T) {
	s := readSequence(t, "sequence-monochrome.avif")
	s.Alpha = nil
	sm := s.Color.Samples[0]
	tu, err := av1.ParseTemporalUnit(sm.Data, nil)
	if err != nil || len(tu.Frames) != 1 {
		t.Fatalf("ParseTemporalUnit: %+v, %v", tu, err)
	}
	seq := *tu.Sequence
	seq.MaxFrameWidth += 16
	for seq.MaxFrameWidth > 1<<seq.FrameWidthBits {
		seq.FrameWidthBits++
	}
	hdr := *tu.Frames[0].Header
	hdr.FrameSizeOverride = true
	payload, err := av1.AppendSequenceHeader(nil, &seq)
	if err != nil {
		t.Fatal(err)
	}
	data := av1.AppendOBU(nil, av1.OBUHeader{Type: av1.OBUSequenceHeader}, payload)
	frame := av1.OBUHeader{Type: av1.OBUFrame}
	payload, err = av1.AppendFrameHeader(nil, &seq, frame, &hdr, false)
	if err != nil {
		t.Fatal(err)
	}
	var tiles [][]byte
	for _, tl := range tu.Frames[0].Tiles {
		tiles = append(tiles, tl.Data)
	}
	if payload, err = av1.AppendTileGroup(payload, &hdr, 0, tiles, true); err != nil {
		t.Fatal(err)
	}
	s.Color.Samples = []heif.Sample{{Data: av1.AppendOBU(data, frame, payload), Duration: sm.Duration, Sync: true}}
	s.Color.Width = uint32(seq.MaxFrameWidth)
	file := writeSequence(s)
	_, err = DecodeAll(bytes.NewReader(file))
	var ue UnsupportedError
	if !errors.As(err, &ue) {
		t.Errorf("DecodeAll: %v (%T), want an UnsupportedError", err, err)
	}
	// The first sample is checked before any frame is decoded.
	if _, cerr := DecodeAllConfig(bytes.NewReader(file)); cerr != err {
		t.Errorf("DecodeAllConfig: %v, want the error of DecodeAll, %v", cerr, err)
	}
	// The same sample in a sample entry of the size of its frame breaks
	// what AV1-ISOBMFF requires of the sample entry.
	s.Color.Width -= 16
	_, err = DecodeAll(bytes.NewReader(writeSequence(s)))
	var fe FormatError
	if !errors.As(err, &fe) {
		t.Errorf("DecodeAll with a sample entry of the frame's size: %v (%T), want a FormatError", err, err)
	}
}

// TestDecodeAllSequenceTruncated checks that DecodeAll and
// DecodeAllConfig return io.ErrUnexpectedEOF for every prefix of an
// image sequence.
func TestDecodeAllSequenceTruncated(t *testing.T) {
	data := readFixture(t, "sequence-alpha.avif")
	for n := range len(data) {
		if _, err := DecodeAll(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Fatalf("DecodeAll of %d bytes of %d: %v", n, len(data), err)
		}
		if _, err := DecodeAllConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Fatalf("DecodeAllConfig of %d bytes of %d: %v", n, len(data), err)
		}
	}
}

// allConfigOf returns the AnimationConfig that DecodeAllConfig must
// return for data, of which DecodeAll returned a: the Config and the
// number of frames of a, and as the pixels of the frames those of the
// frame that DecodeFrameConfig reports for a still file, which Decode
// reads, or the number of frames times their size for a sequence.
func allConfigOf(data []byte, a *Animation) AnimationConfig {
	c := AnimationConfig{Config: a.Config, Frames: len(a.Frames), FramePixels: len(a.Frames) * a.Config.Width * a.Config.Height}
	if fc, err := DecodeFrameConfig(bytes.NewReader(data)); err == nil {
		c.FramePixels = fc.Width * fc.Height
	}
	return c
}

// TestDecodeAllConfig checks that DecodeAllConfig describes what
// DecodeAll returns for each file under testdata, still or a sequence,
// or returns the same error for the files that DecodeAll does not read.
func TestDecodeAllConfig(t *testing.T) {
	var names []string
	for _, fx := range fixtures {
		names = append(names, fx.name)
	}
	for _, fx := range sequenceFixtures {
		names = append(names, fx.name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			a, err := DecodeAll(bytes.NewReader(data))
			c, cerr := DecodeAllConfig(bytes.NewReader(data))
			if err != nil {
				if cerr != err {
					t.Errorf("DecodeAllConfig: %v, want the error of DecodeAll, %v", cerr, err)
				}
				return
			}
			if cerr != nil {
				t.Fatalf("DecodeAllConfig: %v", cerr)
			}
			if want := allConfigOf(data, a); c != want {
				t.Errorf("DecodeAllConfig = %+v, want %+v", c, want)
			}
		})
	}
}

// TestDecodeAllConfigLargestSequence checks the check that the package
// documentation asks a caller decoding untrusted image sequences to make
// before DecodeAll: a file of a thousand samples of a few hundred bytes,
// each a key frame of 2²⁶ luma samples, the most that DecodeAll decodes,
// with an alpha track of the same frames as well, reports them through
// DecodeAllConfig, which allocates in proportion to the file and to the
// number of samples, for the sample tables, and not to the frames. Where an int is 32 bits, the pixels of the frames together
// are more than it counts, and DecodeAllConfig and DecodeAll return an
// UnsupportedError for them.
func TestDecodeAllConfigLargestSequence(t *testing.T) {
	// The sizes are variables, so that the pixels of the frames, which
	// overflow an int of 32 bits, are not a constant that would not
	// compile there.
	n, width, height := 1000, 8192, 8192
	ycc := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	gray := image.NewGray(image.Rect(0, 0, 16, 16))
	track := func(m image.Image, bitDepth int) heif.Track {
		p := largeItem(t, m, width, height, bitDepth)
		tr := heif.Track{Width: uint32(width), Height: uint32(height), Config: p.Config, Timescale: 30, Samples: make([]heif.Sample, n)}
		for i := range tr.Samples {
			tr.Samples[i] = heif.Sample{Data: p.Data, Duration: 1, Sync: true}
		}
		return tr
	}
	for _, tc := range []struct {
		name     string
		bitDepth int
		alpha    bool
		model    color.Model
	}{
		{"8-bit", 8, false, color.YCbCrModel},
		{"10-bit with alpha", 10, true, color.NRGBA64Model},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &heif.Sequence{Color: track(ycc, tc.bitDepth), LoopCount: 1}
			if tc.alpha {
				a := track(gray, tc.bitDepth)
				s.Alpha = &a
			}
			data := writeSequence(s)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeAllConfig(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if uint64(n)*uint64(width)*uint64(height) > math.MaxInt {
				var ue UnsupportedError
				if !errors.As(err, &ue) {
					t.Errorf("DecodeAllConfig of %d frames of %d × %d: %v, want an UnsupportedError", n, width, height, err)
				}
				if _, err := DecodeAll(bytes.NewReader(data)); !errors.As(err, &ue) {
					t.Errorf("DecodeAll of %d frames of %d × %d: %v, want an UnsupportedError", n, width, height, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("DecodeAllConfig of %d bytes: %v", len(data), err)
			}
			want := AnimationConfig{Config: image.Config{ColorModel: tc.model, Width: width, Height: height}, Frames: n, FramePixels: n * width * height}
			if c != want {
				t.Errorf("DecodeAllConfig = %+v, want %+v", c, want)
			}
			if got := after.TotalAlloc - before.TotalAlloc; !raceEnabled && got > uint64(2*len(data)+maxFrameFixed*n+1<<16) {
				t.Errorf("DecodeAllConfig allocated %d bytes for a %d-byte file of %d samples", got, len(data), n)
			}
		})
	}
}

// maxFrameBytes is the most that DecodeAll holds for each pixel of the
// frames that DecodeAllConfig reports, and maxFrameFixed what it holds
// besides for each frame, as the package documentation states: 8 bytes
// per pixel for an *image.NRGBA64 or an *image.RGBA64, and what the
// allocator rounds them up to, and for each frame the Frame, the
// header of its image and the entries of the sample tables.
const (
	maxFrameBytes = 10
	maxFrameFixed = 512
)

// TestDecodeAllMemory checks maxFrameBytes and maxFrameFixed on the
// files under testdata, still and sequences, measuring what DecodeAll
// holds once it returns, after a collection, besides the copies of the
// metadata, which are no larger than the file, and heapNoise. It also checks that
// DecodeAll allocates, for each frame, no more than Decode would to decode
// and convert it, maxDecodeBytes and maxDecodeFixed without the 8 bytes
// per pixel of a transformative property, which a sequence does not
// have, and besides the file and the 4 MiB of the container.
func TestDecodeAllMemory(t *testing.T) {
	if raceEnabled {
		t.Skip("measures allocations, which the race detector adds to")
	}
	var names []string
	for _, fx := range fixtures {
		if fx.typ != "" {
			names = append(names, fx.name)
		}
	}
	for _, fx := range sequenceFixtures {
		names = append(names, fx.name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			c, err := DecodeAllConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			// The first call sets up what the decoder initialises
			// once, which the second does not count.
			if _, err := DecodeAll(bytes.NewReader(data)); err != nil {
				t.Fatal(err)
			}
			var before, after runtime.MemStats
			collect()
			runtime.ReadMemStats(&before)
			a, err := DecodeAll(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			total := after.TotalAlloc - before.TotalAlloc
			collect()
			runtime.ReadMemStats(&after)
			held := int64(after.HeapAlloc) - int64(before.HeapAlloc)
			runtime.KeepAlive(a)
			if limit := int64(maxFrameBytes*c.FramePixels + maxFrameFixed*c.Frames + len(data) + heapNoise); held > limit {
				t.Errorf("DecodeAll holds %d bytes for %d frames of %d pixels together, want at most %d", held, c.Frames, c.FramePixels, limit)
			}
			w, h := (c.Config.Width+127)&^127, (c.Config.Height+127)&^127
			if fc, err := DecodeFrameConfig(bytes.NewReader(data)); err == nil {
				w, h = (fc.Width+127)&^127, (fc.Height+127)&^127
			}
			perFrame := (maxDecodeBytes-8)*uint64(w)*uint64(h) + maxDecodeFixed - 4<<20
			if limit := uint64(c.Frames)*perFrame + 4<<20 + 2*uint64(len(data)); total > limit {
				t.Errorf("DecodeAll allocated %d bytes for %d frames of %d × %d pixels rounded up to superblocks, want at most %d", total, c.Frames, w, h, limit)
			}
		})
	}
}

// heapNoise is what the heap may grow by between two measurements
// without the code under test, for the runtime's own allocations.
const heapNoise = 16 << 10

// collect runs the garbage collector twice, so that what the first
// collection moves to the victim cache of a sync.Pool is freed too, and
// the heap holds only what is reachable.
func collect() {
	runtime.GC()
	runtime.GC()
}

// TestDecodeAllSequenceBounded checks that DecodeAll rejects samples
// that would make it hold more than the frames that DecodeAllConfig
// reports, before it decodes them: a sample whose sequence header
// declares larger frames than the first sample's, as a sample that is not
// a sync sample, which DecodeAll does not parse as one, and as a second
// sequence header after the frame of the first sample, each followed by a
// key frame of 2048 × 2048 samples, whose samples alone would take
// 12 MiB, and a sample that repeats its key frame a hundred times, whose
// frames would take about 17 MiB to decode.
func TestDecodeAllSequenceBounded(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 16, 16), image.YCbCrSubsampleRatio420)
	large := largeItem(t, ycc, 2048, 2048, 8).Data
	for _, tc := range []struct {
		name string
		edit func(s *heif.Sequence)
		want error
	}{
		{"larger sequence header in a sample that is not a sync sample", func(s *heif.Sequence) {
			s.Color.Samples[1].Data, s.Color.Samples[1].Sync = large, false
		}, FormatError("")},
		{"larger sequence header after the frame of the first sample", func(s *heif.Sequence) {
			s.Color.Samples[0].Data = slices.Concat(s.Color.Samples[0].Data, large)
		}, FormatError("")},
		{"key frame repeated in a sample", func(s *heif.Sequence) {
			// The temporal delimiter and the sequence header of the
			// first sample, before the key frame that is repeated.
			first := s.Color.Samples[0].Data
			_, n, err := av1.ReadOBU(first[2:])
			if err != nil {
				panic(err)
			}
			head, frame := first[:2+n], first[2+n:]
			s.Color.Samples[0].Data = slices.Concat(head, bytes.Repeat(frame, 100))
		}, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := readSequence(t, "sequence-alpha.avif")
			tc.edit(s)
			data := writeSequence(s)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := DecodeAll(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if reflect.TypeOf(err) != reflect.TypeOf(tc.want) {
				t.Errorf("DecodeAll: %v (%T), want a %T", err, err, tc.want)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 8<<20 {
				t.Errorf("DecodeAll allocated %d bytes, as if it decoded the frames", n)
			}
		})
	}
}

// testMasteringDisplay is a mastering display of BT.2020 primaries in
// the order green, blue, red that ITU-T H.265 recommends, with the D65
// white point and a luminance from 0.005 to 1000 cd/m².
var testMasteringDisplay = heif.MasteringDisplay{
	Primaries:    [3][2]uint16{{8500, 39850}, {6550, 2300}, {35400, 14600}},
	WhitePoint:   [2]uint16{15635, 16450},
	MaxLuminance: 10000000,
	MinLuminance: 50,
}

// hdrFile returns the file that Encode writes for a translucent 10-bit
// image, with an 'nclx' property of the transfer characteristics tc, and
// the HDR metadata of the 'mdcv' and 'clli' properties if hdr is set.
func hdrFile(t *testing.T, tc uint16, hdr bool) []byte {
	t.Helper()
	m := image.NewNRGBA64(image.Rect(0, 0, 19, 11))
	for y := range 11 {
		for x := range 19 {
			m.SetNRGBA64(x, y, color.NRGBA64{uint16(3000 * x), uint16(5000 * y), 0x9000, uint16(0xffff - 2000*x)})
		}
	}
	f := encodedFile(t, m)
	f.Primary.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: tc, MatrixCoefficients: 9, FullRange: true}
	if hdr {
		md := testMasteringDisplay
		f.Primary.MasteringDisplay = &md
		f.Primary.ContentLightLevel = &heif.ContentLightLevel{MaxCLL: 1000, MaxFALL: 400}
	}
	return writeFile(t, f)
}

// TestDecodeHDR checks that DecodeHDR returns, for the PQ and HLG
// transfer characteristics, the image that Decode returns for the same
// samples described as sRGB, with the colour description and HDR
// metadata of the file, and that Decode, DecodeConfig and
// DecodeFrameConfig still return an UnsupportedError for them.
func TestDecodeHDR(t *testing.T) {
	want, err := Decode(bytes.NewReader(hdrFile(t, 13, false)))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []uint16{16, 18} {
		t.Run(fmt.Sprint("transfer characteristics ", tc), func(t *testing.T) {
			data := hdrFile(t, tc, true)
			m, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("DecodeHDR: %v", err)
			}
			if err := sameImage(m.Pixels, want); err != nil {
				t.Errorf("DecodeHDR: %v", err)
			}
			wantColor := Color{
				CICP:              CICP{ColorPrimaries: 9, TransferCharacteristics: tc, MatrixCoefficients: 9, FullRange: true},
				MasteringDisplay:  (*MasteringDisplay)(&testMasteringDisplay),
				ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
			}
			if !reflect.DeepEqual(m.Color, wantColor) {
				t.Errorf("Color %s, want %s", describeColor(m.Color), describeColor(wantColor))
			}
			if m.Exif != nil || m.XMP != nil {
				t.Errorf("Exif %q and XMP %q, want none", m.Exif, m.XMP)
			}
			c, err := DecodeHDRConfig(bytes.NewReader(data))
			if err != nil || c.Config != (image.Config{ColorModel: want.ColorModel(), Width: 19, Height: 11}) ||
				c.FrameWidth != 19 || c.FrameHeight != 11 || !reflect.DeepEqual(c.Color, wantColor) {
				t.Errorf("DecodeHDRConfig: %+v, %v", c, err)
			}
			var ue UnsupportedError
			for _, d := range []struct {
				name string
				err  error
			}{
				{"Decode", second(Decode(bytes.NewReader(data)))},
				{"DecodeConfig", second(DecodeConfig(bytes.NewReader(data)))},
				{"DecodeFrameConfig", second(DecodeFrameConfig(bytes.NewReader(data)))},
			} {
				if !errors.As(d.err, &ue) {
					t.Errorf("%s: %v, want an UnsupportedError", d.name, d.err)
				}
			}
		})
	}
}

// TestDecodeHDRSequenceHeader checks that DecodeHDR takes the colour
// description of the sequence header when the item has no 'nclx'
// property, and that of the property when it has one.
func TestDecodeHDRSequenceHeader(t *testing.T) {
	m := image.NewYCbCr(image.Rect(0, 0, 9, 5), image.YCbCrSubsampleRatio420)
	for i := range m.Y {
		m.Y[i] = uint8(29 * i)
	}
	e, err := av1.Encode(m, &av1.Options{Quality: 80, Color: &av1.Color{ColorPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 9}})
	if err != nil {
		t.Fatal(err)
	}
	f := &heif.File{Primary: item(e)}
	hlg := CICP{ColorPrimaries: 9, TransferCharacteristics: 18, MatrixCoefficients: 9}
	if got, err := DecodeHDR(bytes.NewReader(writeFile(t, f))); err != nil || got.Color.CICP != hlg {
		t.Errorf("DecodeHDR without 'nclx': %+v, %v; want %+v", got.Color.CICP, err, hlg)
	}
	f.Primary.Color = &heif.NCLX{ColourPrimaries: 12, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
	pq := CICP{ColorPrimaries: 12, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
	if got, err := DecodeHDR(bytes.NewReader(writeFile(t, f))); err != nil || got.Color.CICP != pq {
		t.Errorf("DecodeHDR with 'nclx': %+v, %v; want %+v", got.Color.CICP, err, pq)
	}
}

// TestDecodeHDRConfigTransforms checks that DecodeHDRConfig reports the
// size of the image after its transformative properties, as
// DecodeConfig does, and that of the frame before them, as
// DecodeFrameConfig does.
func TestDecodeHDRConfigTransforms(t *testing.T) {
	for _, name := range []string{"crop-420.avif", "rotate-mirror-420.avif", "alpha-transforms.avif"} {
		t.Run(name, func(t *testing.T) {
			data := readFixture(t, name)
			c, err := DecodeHDRConfig(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			want, _ := DecodeConfig(bytes.NewReader(data))
			frame, _ := DecodeFrameConfig(bytes.NewReader(data))
			if c.Config != want || c.FrameWidth != frame.Width || c.FrameHeight != frame.Height {
				t.Errorf("DecodeHDRConfig: %+v and frame %d × %d, want %+v and %d × %d", c.Config, c.FrameWidth, c.FrameHeight, want, frame.Width, frame.Height)
			}
			m, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if b := m.Pixels.Bounds(); b.Dx() != want.Width || b.Dy() != want.Height {
				t.Errorf("DecodeHDR returned %v", b)
			}
		})
	}
}

// TestDecodeHDRErrors checks that DecodeHDR and DecodeHDRConfig return
// the errors of Decode for a malformed 'mdcv' or 'clli' property, which
// Decode and DecodeConfig return too, and for what Decode does not
// convert but the transfer characteristics, and an UnsupportedError for
// an image sequence.
func TestDecodeHDRErrors(t *testing.T) {
	// rename returns data with the first box of type from renamed to.
	rename := func(data []byte, from, to string) []byte {
		out := bytes.Clone(data)
		i := bytes.Index(out, []byte(from))
		if i < 0 {
			t.Fatalf("no %q box", from)
		}
		copy(out[i:], to)
		return out
	}
	hdr := hdrFile(t, 16, true)
	identity := encodedFile(t, image.NewGray(image.Rect(0, 0, 4, 4)))
	identity.Primary.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 0, FullRange: true}
	tests := []struct {
		name string
		data []byte
		kind string // "format", "unsupported" or "eof"
		sdr  bool   // whether Decode returns the same error
	}{
		// An 'mdcv' property of the 4 bytes of 'clli' after the first.
		{"'mdcv' of 4 bytes", rename(hdr, "clli", "mdcv"), "format", true},
		{"'clli' of 24 bytes", rename(hdr, "mdcv", "clli"), "format", true},
		{"matrix coefficients 0", writeFile(t, identity), "unsupported", false},
		{"image sequence", readFixture(t, "sequence-alpha.avif"), "unsupported", true},
		{"truncated", hdr[:len(hdr)-1], "eof", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fe FormatError
			var ue UnsupportedError
			check := func(what string, err error) {
				t.Helper()
				var ok bool
				switch tt.kind {
				case "format":
					ok = errors.As(err, &fe)
				case "unsupported":
					ok = errors.As(err, &ue)
				case "eof":
					ok = err == io.ErrUnexpectedEOF
				}
				if !ok {
					t.Errorf("%s: %v, want a %s error", what, err, tt.kind)
				}
			}
			_, err := DecodeHDR(bytes.NewReader(tt.data))
			check("DecodeHDR", err)
			_, cfgErr := DecodeHDRConfig(bytes.NewReader(tt.data))
			check("DecodeHDRConfig", cfgErr)
			if fmt.Sprint(err) != fmt.Sprint(cfgErr) {
				t.Errorf("DecodeHDR: %v, but DecodeHDRConfig: %v", err, cfgErr)
			}
			if tt.sdr {
				check("Decode", second(Decode(bytes.NewReader(tt.data))))
				check("DecodeConfig", second(DecodeConfig(bytes.NewReader(tt.data))))
			}
		})
	}
}

// testGainMapMetadata is the metadata of the gain maps of gainMapFile.
var testGainMapMetadata = imagetest.GainMapMetadata{
	GainMapMin:     [3]float64{-0.5, -0.5, -0.5},
	GainMapMax:     [3]float64{2, 2, 2},
	Gamma:          [3]float64{1, 1, 1},
	OffsetSDR:      [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
	OffsetHDR:      [3]float64{1.0 / 64, 1.0 / 64, 1.0 / 64},
	HDRCapacityMin: 0,
	HDRCapacityMax: 2,
}

// gainMapFile returns, as heif.Read reads it with heif.WithGainMap, a
// file of a 32 × 24 colour image with a gain map of the grey image gm,
// coded with the ISO 21496-1 metadata of testGainMapMetadata.
func gainMapFile(t *testing.T, gm image.Image) *heif.File {
	t.Helper()
	f := encodedFile(t, colourTile(32, 24)(0, 0))
	f.GainMap = &heif.GainMap{Image: encodedFile(t, gm).Primary, Metadata: imagetest.ISO21496(testGainMapMetadata, true)}
	return f
}

// TestDecodeGainMap checks that DecodeGainMap returns the image that
// Decode returns as the base image, with the colour description that
// DecodeHDR returns, the gain map as Decode would return it as the
// primary item, transformed with the base image, its metadata, and the
// colour description of the alternate rendition, the default of libavif
// when the 'tmap' item has none.
func TestDecodeGainMap(t *testing.T) {
	gm := grayTile(16, 12)(0, 0)
	rotated := []heif.Transform{{Kind: heif.RotationTransform, Angle: 1}, {Kind: heif.MirrorTransform, Axis: 1}}
	for _, c := range []struct {
		name   string
		change func(f *heif.File)
		alt    Color
	}{
		{"defaults", func(*heif.File) {}, Color{CICP: CICP{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2, FullRange: true}}},
		{"alternate colour", func(f *heif.File) {
			md := testMasteringDisplay
			f.GainMap.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9}
			f.GainMap.MasteringDisplay = &md
			f.GainMap.ContentLightLevel = &heif.ContentLightLevel{MaxCLL: 1000, MaxFALL: 400}
			f.GainMap.ICCProfile = []byte("an ICC profile")
		}, Color{
			CICP:              CICP{ColorPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9},
			MasteringDisplay:  (*MasteringDisplay)(&testMasteringDisplay),
			ContentLightLevel: &ContentLightLevel{MaxCLL: 1000, MaxFALL: 400},
			ICCProfile:        []byte("an ICC profile"),
		}},
		{"transformed", func(f *heif.File) {
			f.Primary.Transforms = rotated
			f.GainMap.Image.Transforms = rotated
		}, Color{CICP: CICP{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2, FullRange: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := gainMapFile(t, gm)
			c.change(h)
			g, err := decodeGainMap(h)
			if err != nil {
				t.Fatal(err)
			}
			if g.GainMapError != nil {
				t.Fatalf("GainMapError: %v", g.GainMapError)
			}
			base := *h
			base.GainMap = nil
			data := writeFile(t, &base)
			want := checkDecode(t, data)
			if err := sameImage(g.Base, want); err != nil {
				t.Errorf("base image: %v", err)
			}
			hdr, err := DecodeHDR(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g.Color, hdr.Color) {
				t.Errorf("Color %s, want %s", describeColor(g.Color), describeColor(hdr.Color))
			}
			gmFile := encodedFile(t, gm)
			gmFile.Primary.Transforms = h.GainMap.Image.Transforms
			if err := sameImage(g.GainMap, checkDecode(t, writeFile(t, gmFile))); err != nil {
				t.Errorf("gain map: %v", err)
			}
			md := testGainMapMetadata
			wantMD := &GainMapMetadata{
				GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
				OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
				HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
				UseBaseColorSpace: true,
			}
			if !reflect.DeepEqual(g.Metadata, wantMD) {
				t.Errorf("Metadata %+v, want %+v", g.Metadata, wantMD)
			}
			if !reflect.DeepEqual(g.Alternate, c.alt) {
				t.Errorf("Alternate %s, want %s", describeColor(g.Alternate), describeColor(c.alt))
			}
		})
	}
}

// TestDecodeGainMapNone checks that DecodeGainMap returns a file without
// a gain map as Decode does, with no gain map and no error, and that HDR
// then returns ErrNoGainMap.
func TestDecodeGainMapNone(t *testing.T) {
	data := readFixture(t, "opaque-420.avif")
	g, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err := sameImage(g.Base, checkDecode(t, data)); err != nil {
		t.Errorf("base image: %v", err)
	}
	if g.GainMap != nil || g.Metadata != nil || g.GainMapError != nil {
		t.Errorf("gain map %T, metadata %v, error %v; want none", g.GainMap, g.Metadata, g.GainMapError)
	}
	if _, err := g.HDR(4); err != ErrNoGainMap {
		t.Errorf("HDR: %v, want ErrNoGainMap", err)
	}
}

// TestDecodeGainMapErrors checks that DecodeGainMap returns the base
// image, without a gain map and with the error in GainMapError, for a
// gain map that it does not apply, and the error of Decode for a primary
// item that Decode does not read.
func TestDecodeGainMapErrors(t *testing.T) {
	gm := grayTile(16, 12)(0, 0)
	const (
		format = iota
		unsupported
		other
	)
	for _, c := range []struct {
		name   string
		gm     image.Image
		change func(t *testing.T, f *heif.File)
		kind   int
	}{
		{"error of heif.Read", gm, func(t *testing.T, f *heif.File) {
			f.GainMap, f.GainMapError = nil, heif.UnsupportedError("a 'tmap' item of version 1")
		}, unsupported},
		{"bytes after the metadata", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Metadata = append(f.GainMap.Metadata, 0)
		}, format},
		{"truncated metadata", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Metadata = f.GainMap.Metadata[:len(f.GainMap.Metadata)-1]
		}, format},
		{"metadata of minimum version 1", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Metadata[1] = 1
		}, unsupported},
		{"invalid metadata", gm, func(t *testing.T, f *heif.File) {
			md := testGainMapMetadata
			md.Gamma = [3]float64{}
			f.GainMap.Metadata = imagetest.ISO21496(md, true)
		}, format},
		{"metadata of an HDR base image", gm, func(t *testing.T, f *heif.File) {
			md := testGainMapMetadata
			md.HDRCapacityMin, md.HDRCapacityMax = 2, 0
			f.GainMap.Metadata = imagetest.ISO21496(md, true)
		}, unsupported},
		{"transforms of the primary item only", gm, func(t *testing.T, f *heif.File) {
			f.Primary.Transforms = []heif.Transform{{Kind: heif.RotationTransform, Angle: 1}}
		}, unsupported},
		{"transforms of the gain map only", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Image.Transforms = []heif.Transform{{Kind: heif.MirrorTransform, Axis: 0}}
		}, unsupported},
		{"clean aperture of a smaller gain map", gm, func(t *testing.T, f *heif.File) {
			f.Primary.Transforms = []heif.Transform{clap(image.Rect(0, 0, 16, 12), 32, 24)}
			f.GainMap.Image.Transforms = f.Primary.Transforms
		}, unsupported},
		{"larger gain map", grayTile(48, 36)(0, 0), func(*testing.T, *heif.File) {}, unsupported},
		{"gain map of another aspect ratio", grayTile(16, 16)(0, 0), func(*testing.T, *heif.File) {}, format},
		{"gain map frame larger than the primary item's", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Image = *gridOf(t, 1, 1, 48, 36, 32, 24, grayTile(48, 36))
		}, unsupported},
		{"gain map image that does not decode", gm, func(t *testing.T, f *heif.File) {
			f.GainMap.Image.Data = f.GainMap.Image.Data[:len(f.GainMap.Image.Data)/2]
		}, other},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := gainMapFile(t, c.gm)
			c.change(t, h)
			g, err := decodeGainMap(h)
			if err != nil {
				t.Fatalf("decodeGainMap: %v", err)
			}
			if g.Base == nil || g.GainMap != nil || g.Metadata != nil {
				t.Errorf("base %T, gain map %T, metadata %v; want the base image alone", g.Base, g.GainMap, g.Metadata)
			}
			var fe FormatError
			var ue UnsupportedError
			switch {
			case g.GainMapError == nil:
				t.Error("no GainMapError")
			case c.kind == format && !errors.As(g.GainMapError, &fe):
				t.Errorf("GainMapError %v, want a FormatError", g.GainMapError)
			case c.kind == unsupported && !errors.As(g.GainMapError, &ue):
				t.Errorf("GainMapError %v, want an UnsupportedError", g.GainMapError)
			}
			if _, err := g.HDR(4); err != ErrNoGainMap {
				t.Errorf("HDR: %v, want ErrNoGainMap", err)
			}
		})
	}
	t.Run("primary item that Decode does not read", func(t *testing.T) {
		h := gainMapFile(t, gm)
		h.Primary.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
		var ue UnsupportedError
		if _, err := decodeGainMap(h); !errors.As(err, &ue) {
			t.Errorf("decodeGainMap: %v, want the UnsupportedError of Decode", err)
		}
	})
}
