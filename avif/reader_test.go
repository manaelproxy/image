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
	"io"
	"sync"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/imagetest"
)

// TestDecodeEncoded encodes every image of the corpus at DefaultQuality
// and checks that Decode returns its frames as checkFile converts them
// from the encoder's reconstruction: of the same type, an *image.YCbCr,
// an *image.NYCbCrA or an *image.Gray, with the same pixels, since the
// decoding process outputs exactly the reconstruction. DecodeConfig must
// report its colour model and size.
func TestDecodeEncoded(t *testing.T) {
	for _, c := range testCorpus() {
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
	f, err := heif.Read(bytes.NewReader(encodeBytes(t, m, &Options{Quality: 50})), true)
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

// TestConcurrentDecode runs Decode from several goroutines at once on
// the same files, and checks that each call returns the image that a
// call on its own returns. The package keeps no mutable state, which
// `go test -race` checks here.
func TestConcurrentDecode(t *testing.T) {
	corpus := imagetest.Corpus()
	var files [][]byte
	var want []image.Image
	for _, m := range []image.Image{corpus[3].Image, corpus[11].Image, corpus[len(corpus)-1].Image} {
		data := encodeBytes(t, m, nil)
		d, err := Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		files, want = append(files, data), append(want, d)
	}
	const workers = 4
	errs := make(chan error, workers*len(files))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i, data := range files {
				m, err := Decode(bytes.NewReader(data))
				if err == nil {
					err = sameImage(m, want[i])
				}
				if err != nil {
					errs <- err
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
