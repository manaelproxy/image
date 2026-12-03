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
// bounds start at the origin.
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

// TestDecodeErrors checks that Decode and DecodeConfig return the same
// error for files that break a requirement of AVIF that they check, or
// that use a feature outside the package's scope.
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
		{"rotation", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{{Kind: heif.RotationTransform, Angle: 1}}
			return writeFile(t, f)
		}, isUnsupported},
		{"mirror", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{{Kind: heif.MirrorTransform}}
			return writeFile(t, f)
		}, isUnsupported},
		{"clean aperture", func(t *testing.T) []byte {
			f := encodedFile(t, opaque)
			f.Primary.Transforms = []heif.Transform{{Kind: heif.CleanApertureTransform, Aperture: heif.CleanAperture{
				WidthN: 100, WidthD: 1, HeightN: 100, HeightD: 1, HorizOffD: 1, VertOffD: 1,
			}}}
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
			var fe FormatError
			var ue UnsupportedError
			for _, e := range []struct {
				what string
				err  error
			}{{"Decode", err}, {"DecodeConfig", cfgErr}} {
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
