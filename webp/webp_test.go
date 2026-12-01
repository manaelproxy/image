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

package webp

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"io"
	"sync"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// encode encodes m with Encode and o.
func encode(t testing.TB, m image.Image, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, o); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return buf.Bytes()
}

// decodeBoth decodes data with Decode and DecodeConfig and checks that
// they agree on the size and colour model.
func decodeBoth(t *testing.T, data []byte) image.Image {
	t.Helper()
	m, err := Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	c, err := DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeConfig: %v", err)
	}
	if b := m.Bounds(); b != image.Rect(0, 0, c.Width, c.Height) {
		t.Errorf("Decode bounds %v, DecodeConfig size %dx%d", b, c.Width, c.Height)
	}
	if c.ColorModel != m.ColorModel() {
		t.Errorf("DecodeConfig colour model %v, Decode %T with %v", c.ColorModel, m, m.ColorModel())
	}
	return m
}

// TestEncodeDecodeCorpus encodes every corpus image lossily and
// losslessly with Encode and decodes it with Decode. Lossless decoding
// must return the source exactly, colour under alpha 0 included, as an
// *image.NRGBA. Lossy decoding must keep alpha exactly and return an
// *image.YCbCr for an opaque source and an *image.NYCbCrA otherwise.
func TestEncodeDecodeCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			t.Run("lossless", func(t *testing.T) {
				got := decodeBoth(t, encode(t, c.Image, &Options{Lossless: true}))
				if _, ok := got.(*image.NRGBA); !ok {
					t.Errorf("decoded to %T, want *image.NRGBA", got)
				}
				d, err := imagetest.Compare(got, c.Image, imagetest.CompareOptions{})
				if err != nil {
					t.Fatal(err)
				}
				if d.Mismatched != 0 {
					t.Errorf("decoded image differs from the source: %v", d)
				}
			})
			t.Run("lossy", func(t *testing.T) {
				got := decodeBoth(t, encode(t, c.Image, nil))
				opaque := imagetest.Opaque(c.Image)
				switch got.(type) {
				case *image.YCbCr:
					if !opaque {
						t.Error("an image with alpha decoded without it")
					}
				case *image.NYCbCrA:
					if opaque {
						t.Error("an opaque image decoded with alpha")
					}
				default:
					t.Errorf("decoded to %T", got)
				}
				d, err := imagetest.Compare(got, c.Image, imagetest.CompareOptions{IgnoreHiddenColor: true})
				if err != nil {
					t.Fatal(err)
				}
				if d.MaxDelta[3] != 0 {
					t.Errorf("alpha differs by up to %d", d.MaxDelta[3])
				}
			})
		})
	}
}

// gradient returns a w × h image with distinct colours and the alpha
// alpha.
func gradient(w, h int, alpha uint8) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(7 * x), uint8(11 * y), uint8(x * y), alpha})
		}
	}
	return m
}

// TestEncodeOptions checks that nil options mean DefaultQuality, that
// Quality is clamped to 1 to 100, and that Lossless ignores Quality.
func TestEncodeOptions(t *testing.T) {
	m := gradient(40, 24, 0xff)
	same := func(name string, a, b *Options) {
		t.Run(name, func(t *testing.T) {
			if !bytes.Equal(encode(t, m, a), encode(t, m, b)) {
				t.Errorf("%+v and %+v encode differently", a, b)
			}
		})
	}
	same("nil", nil, &Options{Quality: DefaultQuality})
	same("zero", &Options{}, &Options{Quality: 1})
	same("negative", &Options{Quality: -20}, &Options{Quality: 1})
	same("above-100", &Options{Quality: 1000}, &Options{Quality: 100})
	same("lossless-ignores-quality", &Options{Lossless: true, Quality: 1}, &Options{Lossless: true, Quality: 100})

	t.Run("quality-matters", func(t *testing.T) {
		if bytes.Equal(encode(t, m, &Options{Quality: 10}), encode(t, m, &Options{Quality: 90})) {
			t.Error("qualities 10 and 90 encode the same")
		}
	})
}

// TestEncodeBounds checks the image sizes Encode accepts, and that an
// image whose bounds do not start at the origin is encoded as its pixels.
func TestEncodeBounds(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    image.Image
	}{
		{"nil", nil},
		{"empty", image.NewNRGBA(image.Rectangle{})},
		{"zero-width", image.NewNRGBA(image.Rect(0, 0, 0, 5))},
		{"zero-height", image.NewNRGBA(image.Rect(3, 3, 9, 3))},
		{"width-too-large", image.NewGray(image.Rect(0, 0, maxDimension+1, 1))},
		{"height-too-large", image.NewGray(image.Rect(0, 0, 1, maxDimension+1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, o := range []*Options{nil, {Lossless: true}} {
				var buf bytes.Buffer
				err := Encode(&buf, tc.m, o)
				var fe FormatError
				if !errors.As(err, &fe) {
					t.Errorf("Encode(%+v) error = %v, want a FormatError", o, err)
				}
				if buf.Len() != 0 {
					t.Errorf("Encode(%+v) wrote %d bytes", o, buf.Len())
				}
			}
		})
	}

	t.Run("largest", func(t *testing.T) {
		m := image.NewGray(image.Rect(0, 0, maxDimension, 1))
		for _, o := range []*Options{nil, {Lossless: true}} {
			got := decodeBoth(t, encode(t, m, o))
			if got.Bounds() != m.Bounds() {
				t.Errorf("Encode(%+v) decoded to bounds %v", o, got.Bounds())
			}
		}
	})

	t.Run("offset", func(t *testing.T) {
		big := gradient(50, 40, 0x80)
		sub := big.SubImage(image.Rect(7, 9, 30, 33))
		moved := image.NewNRGBA(image.Rect(0, 0, 23, 24))
		for y := range 24 {
			for x := range 23 {
				moved.Set(x, y, sub.At(x+7, y+9))
			}
		}
		for _, o := range []*Options{nil, {Lossless: true}} {
			if !bytes.Equal(encode(t, sub, o), encode(t, moved, o)) {
				t.Errorf("Encode(%+v) of a sub-image differs from its pixels at the origin", o)
			}
		}
	})
}

// failingWriter accepts n bytes and then fails.
type failingWriter struct {
	n   int
	err error
}

func (w *failingWriter) Write(p []byte) (int, error) {
	if len(p) > w.n {
		k := w.n
		w.n = 0
		return k, w.err
	}
	w.n -= len(p)
	return len(p), nil
}

// TestEncodeWriterError checks that an error from the writer is returned
// as is, wherever in the file it happens.
func TestEncodeWriterError(t *testing.T) {
	errWrite := errors.New("write failed")
	m := gradient(64, 48, 0x80)
	for _, o := range []*Options{nil, {Lossless: true}} {
		size := len(encode(t, m, o))
		for _, n := range []int{0, 1, 12, 30, size / 2, size - 1} {
			if err := Encode(&failingWriter{n: n, err: errWrite}, m, o); err != errWrite {
				t.Errorf("Encode(%+v) failing after %d bytes: error = %v, want %v", o, n, err, errWrite)
			}
		}
	}
}

// TestImageDecode checks that importing the package registers WebP with
// the image package, with Decode and DecodeConfig: image.Decode returns
// what Decode returns, and the UnsupportedError of Decode for an animated
// file. The test binary does not link golang.org/x/image/webp, whose
// registration would otherwise come first.
func TestImageDecode(t *testing.T) {
	for _, o := range []*Options{nil, {Lossless: true}} {
		for _, alpha := range []uint8{0xff, 0x40} {
			data := encode(t, gradient(9, 5, alpha), o)
			m, format, err := image.Decode(bytes.NewReader(data))
			if err != nil || format != "webp" {
				t.Fatalf("image.Decode = %v, %q, want format \"webp\"", err, format)
			}
			c, format, err := image.DecodeConfig(bytes.NewReader(data))
			if err != nil || format != "webp" {
				t.Fatalf("image.DecodeConfig = %v, %q, want format \"webp\"", err, format)
			}
			want := decodeBoth(t, data)
			if m.Bounds() != image.Rect(0, 0, c.Width, c.Height) || c.ColorModel != want.ColorModel() {
				t.Errorf("image.Decode bounds %v, image.DecodeConfig %dx%d %v", m.Bounds(), c.Width, c.Height, c.ColorModel)
			}
			if d, err := imagetest.Compare(m, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
				t.Errorf("image.Decode returned %T, Decode %T: %v %v", m, want, d, err)
			}
		}
	}

	seq := imagetest.Sequences()[0]
	anim := sequenceFile(t, &seq, color.NRGBA{}, 0)
	var ue UnsupportedError
	if _, _, err := image.Decode(bytes.NewReader(anim)); !errors.As(err, &ue) {
		t.Errorf("image.Decode of an animated file: error = %v (%T), want an UnsupportedError", err, err)
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(anim)); !errors.As(err, &ue) {
		t.Errorf("image.DecodeConfig of an animated file: error = %v (%T), want an UnsupportedError", err, err)
	}
}

// errorReader returns data and then err.
type errorReader struct {
	data []byte
	err  error
}

func (r *errorReader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}

// checkDecodeError checks that err is one of the errors Decode documents.
func checkDecodeError(t *testing.T, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Errorf("error %v (%T) is not io.ErrUnexpectedEOF, a FormatError or an UnsupportedError", err, err)
	}
}

// TestDecodeTruncated checks that every proper prefix of a valid file
// returns io.ErrUnexpectedEOF, and that an error from the reader is
// returned as is.
func TestDecodeTruncated(t *testing.T) {
	errRead := errors.New("read failed")
	files := map[string][]byte{
		"lossy":          encode(t, gradient(30, 20, 0xff), nil),
		"lossy-alpha":    encode(t, gradient(30, 20, 0x80), nil),
		"lossless-alpha": encode(t, gradient(30, 20, 0x80), &Options{Lossless: true}),
	}
	// A file whose bitstream chunk has an odd size, and so ends with a
	// padding byte that Decode does not need.
	for w := 1; files["odd-bitstream"] == nil; w++ {
		data := encode(t, gradient(w, 3, 0xff), &Options{Lossless: true})
		if cs := chunksOf(t, data); len(cs[0].data)%2 != 0 {
			files["odd-bitstream"] = data
		}
	}
	for name, data := range files {
		t.Run(name, func(t *testing.T) {
			cs := chunksOf(t, data)
			complete := len(data) - len(cs[len(cs)-1].data)%2
			for n := range len(data) {
				_, err := Decode(bytes.NewReader(data[:n]))
				if n >= complete {
					if err != nil {
						t.Errorf("Decode without the final padding byte: %v", err)
					}
					continue
				}
				if err != io.ErrUnexpectedEOF {
					t.Errorf("Decode of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
				}
				if _, err := Decode(&errorReader{data[:n], errRead}); err != errRead {
					t.Errorf("Decode failing after %d bytes: error = %v, want %v", n, err, errRead)
				}
			}
			// DecodeConfig stops at the bitstream header, so only
			// prefixes before its end are truncated for it.
			for n := range riffHeaderSize + chunkHeaderSize + vp8lHeaderSize {
				if _, err := DecodeConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
					t.Errorf("DecodeConfig of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, err)
				}
			}
		})
	}
}

// TestDecodeMalformed feeds truncated and corrupted files to Decode and
// DecodeConfig, which must return without panicking and, on failure, with
// one of the documented errors.
func TestDecodeMalformed(t *testing.T) {
	for name, data := range map[string][]byte{
		"lossy":          encode(t, gradient(40, 30, 0xff), nil),
		"lossy-alpha":    encode(t, gradient(40, 30, 0x80), nil),
		"lossless":       encode(t, gradient(40, 30, 0xff), &Options{Lossless: true}),
		"lossless-alpha": encode(t, gradient(40, 30, 0x80), &Options{Lossless: true}),
	} {
		t.Run(name, func(t *testing.T) {
			variants := append(imagetest.Truncations(data), imagetest.Mutations(data, 7, 300)...)
			for _, v := range variants {
				if _, err := Decode(bytes.NewReader(v)); err != nil {
					checkDecodeError(t, err)
				}
				if _, err := DecodeConfig(bytes.NewReader(v)); err != nil {
					checkDecodeError(t, err)
				}
			}
		})
	}
}

// fuzzMaxPixels is the largest image FuzzDecode decodes. A header of a
// few dozen bytes can declare 16383x16383 pixels, which take a gigabyte
// and seconds to decode, so the fuzz target decodes only images within a
// pixel budget, as a server would. The headers of a larger image are
// still checked by DecodeConfig.
const fuzzMaxPixels = 1 << 18

// TestConcurrentUse runs Encode, Decode, DecodeConfig, DecodeAll and
// EncodeAll from several goroutines at once on the same source images and
// files, and checks that each call gives the result that a call on its own
// gives. The package keeps no mutable state between calls, which `go test
// -race` checks here.
func TestConcurrentUse(t *testing.T) {
	type job struct {
		src  image.Image
		o    *Options
		want []byte
	}
	var jobs []job
	for _, c := range imagetest.Corpus()[:4] {
		for _, o := range []*Options{nil, {Lossless: true}} {
			jobs = append(jobs, job{c.Image, o, encode(t, c.Image, o)})
		}
	}
	seq := imagetest.Sequences()[2]
	anim := sequenceFile(t, &seq, color.NRGBA{}, 0)
	a, err := DecodeAll(bytes.NewReader(anim))
	if err != nil {
		t.Fatal(err)
	}
	canvases := collectCanvases(t, a)
	lossless := &Options{Lossless: true}
	encoded := encodeAll(t, a, lossless)

	const workers = 4
	errs := make(chan error, workers*(len(jobs)+len(canvases)+1))
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for _, j := range jobs {
				var buf bytes.Buffer
				if err := Encode(&buf, j.src, j.o); err != nil {
					errs <- err
					continue
				}
				if !bytes.Equal(buf.Bytes(), j.want) {
					errs <- errors.New("concurrent Encode wrote a different file")
				}
				if _, err := DecodeConfig(bytes.NewReader(j.want)); err != nil {
					errs <- err
				}
				if _, err := Decode(bytes.NewReader(j.want)); err != nil {
					errs <- err
				}
			}
			a, err := DecodeAll(bytes.NewReader(anim))
			if err != nil {
				errs <- err
				return
			}
			for i, c := range a.Canvases() {
				if !bytes.Equal(c.Pix, canvases[i].Pix) {
					errs <- errors.New("concurrent DecodeAll and Canvases gave a different canvas")
				}
			}
			var buf bytes.Buffer
			if err := EncodeAll(&buf, a, lossless); err != nil {
				errs <- err
			} else if !bytes.Equal(buf.Bytes(), encoded) {
				errs <- errors.New("concurrent EncodeAll wrote a different file")
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}
