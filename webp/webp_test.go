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
	"reflect"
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

// stillSeeds returns still files that reach each path of Decode: the
// simple lossy and lossless formats, and the extended format with a
// lossless bitstream, with an 'ALPH' chunk that a lossless bitstream
// ignores, and with compressed and raw 'ALPH' chunks under each filtering
// method.
func stillSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	seeds := [][]byte{
		encode(tb, gradient(17, 9, 0xff), nil),
		encode(tb, gradient(17, 9, 0x80), &Options{Lossless: true}),
	}
	lossless := chunksOf(tb, encode(tb, gradient(17, 9, 0x80), &Options{Lossless: true}))[0]
	seeds = append(seeds, riffFile(vp8xChunk(0, 17, 9), lossless))

	// Two alpha values in 2x2 pixels are coded raw, and a 17x9 gradient
	// compressed.
	small := gradient(2, 2, 0x80)
	small.SetNRGBA(1, 1, color.NRGBA{A: 0x20})
	for _, tc := range []struct {
		m           *image.NRGBA
		compression byte
	}{
		{gradient(17, 9, 0x80), alphaCompressionLossless},
		{small, alphaCompressionNone},
	} {
		cs := chunksOf(tb, encode(tb, tc.m, nil))
		if len(cs) != 3 || cs[1].id != "ALPH" || cs[1].data[0]&3 != tc.compression {
			tb.Fatalf("%v image encoded to unexpected chunks", tc.m.Bounds())
		}
		for filter := range byte(4) {
			alpha := bytes.Clone(cs[1].data)
			alpha[0] = alpha[0]&^0x0c | filter<<2
			seeds = append(seeds, riffFile(cs[0], chunk{"ALPH", alpha}, cs[2]))
		}
		if tc.compression == alphaCompressionLossless {
			seeds = append(seeds, riffFile(cs[0], cs[1], lossless))
		}
	}
	return seeds
}

// FuzzDecode checks that Decode and DecodeConfig neither panic nor return
// undocumented errors, that they agree whenever Decode succeeds, and that
// DecodeAll then returns the same image as its one frame.
func FuzzDecode(f *testing.F) {
	for _, seed := range stillSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cerr := DecodeConfig(bytes.NewReader(data))
		if cerr != nil {
			checkDecodeError(t, cerr)
		} else if c.Width*c.Height > fuzzMaxPixels {
			return
		}
		m, err := Decode(bytes.NewReader(data))
		if err != nil {
			checkDecodeError(t, err)
			return
		}
		if cerr != nil {
			t.Fatalf("Decode succeeded, DecodeConfig failed: %v", cerr)
		}
		if m.Bounds() != image.Rect(0, 0, c.Width, c.Height) || m.ColorModel() != c.ColorModel {
			t.Fatalf("Decode returned %T with bounds %v, DecodeConfig %dx%d %v", m, m.Bounds(), c.Width, c.Height, c.ColorModel)
		}
		a, err := DecodeAll(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("Decode succeeded, DecodeAll failed: %v", err)
		}
		if len(a.Frames) != 1 {
			t.Fatalf("DecodeAll returned %d frames for a still file", len(a.Frames))
		}
		if got := a.Frames[0].Image; reflect.TypeOf(got) != reflect.TypeOf(m) {
			t.Fatalf("DecodeAll returned %T, Decode %T", got, m)
		} else if d, err := imagetest.Compare(got, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Fatalf("DecodeAll and Decode returned different images: %v %v", d, err)
		}
	})
}

// fuzzImage returns an image of the kind that kind selects, w pixels wide
// and with bounds starting at (x0, y0), whose pixels come from pix, or nil
// if pix is too short for one row. NRGBA keeps colour under alpha 0, RGBA
// is made valid premultiplied colour, and YCbCr and Paletted take their
// samples and palette from pix as they are.
func fuzzImage(kind uint8, w, x0, y0 int, pix []byte) image.Image {
	rect := func(h int) image.Rectangle { return image.Rect(x0, y0, x0+w, y0+h) }
	switch kind % 5 {
	case 0:
		h := min(len(pix)/(4*w), 64)
		if h == 0 {
			return nil
		}
		m := image.NewNRGBA(rect(h))
		copy(m.Pix, pix)
		return m
	case 1:
		h := min(len(pix)/(4*w), 64)
		if h == 0 {
			return nil
		}
		m := image.NewRGBA(rect(h))
		copy(m.Pix, pix)
		for i := 0; i < len(m.Pix); i += 4 {
			a := m.Pix[i+3]
			m.Pix[i], m.Pix[i+1], m.Pix[i+2] = min(m.Pix[i], a), min(m.Pix[i+1], a), min(m.Pix[i+2], a)
		}
		return m
	case 2:
		h := min(len(pix)/w, 64)
		if h == 0 {
			return nil
		}
		m := image.NewGray(rect(h))
		copy(m.Pix, pix)
		return m
	case 3:
		// 4:2:0 takes 1.5 bytes per pixel on even sizes, and the chroma
		// planes round up.
		h := min(len(pix)*2/(3*w), 64)
		if h == 0 {
			return nil
		}
		// image.NewYCbCr halves coordinates by truncating division, which
		// makes the chroma planes too small for an odd negative origin.
		x0, y0 = max(x0, 0), max(y0, 0)
		m := image.NewYCbCr(rect(h), image.YCbCrSubsampleRatio420)
		n := copy(m.Y, pix)
		n += copy(m.Cb, pix[n:])
		copy(m.Cr, pix[n:])
		return m
	default:
		if len(pix) < 4 {
			return nil
		}
		// The first byte sets the palette size, up to 16 colours.
		var p color.Palette
		for i := 1; i+4 <= len(pix) && len(p) <= int(pix[0]%16); i += 4 {
			p = append(p, color.NRGBA{pix[i], pix[i+1], pix[i+2], pix[i+3]})
		}
		if len(p) == 0 {
			return nil
		}
		indices := pix[1+4*len(p):]
		h := min(len(indices)/w, 64)
		if h == 0 {
			return nil
		}
		m := image.NewPaletted(rect(h), p)
		for i := range m.Pix {
			m.Pix[i] = indices[i] % uint8(len(p))
		}
		return m
	}
}

// FuzzEncode encodes images of each type, content, origin and quality
// with Encode, in both formats, and checks the properties that Encode
// documents: it succeeds for every image of a valid size, and Decode
// returns the image at the origin, exactly when lossless and with alpha
// exact when lossy.
func FuzzEncode(f *testing.F) {
	f.Add(uint8(0), uint8(16), int8(0), int8(0), uint8(75), false, gradient(17, 9, 0x80).Pix)
	f.Add(uint8(1), uint8(8), int8(-3), int8(5), uint8(100), true, gradient(9, 9, 0x40).Pix)
	f.Add(uint8(2), uint8(0), int8(1), int8(1), uint8(1), false, []byte{0x00})
	f.Add(uint8(3), uint8(4), int8(0), int8(-1), uint8(50), true, bytes.Repeat([]byte{0x10, 0x80, 0xf0}, 32))
	f.Add(uint8(4), uint8(7), int8(2), int8(0), uint8(90), false, bytes.Repeat([]byte{0x03, 0xff, 0x00, 0x7f, 0x80}, 40))
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, quality uint8, lossless bool, pix []byte) {
		src := fuzzImage(kind, int(width)%64+1, int(x0), int(y0), pix)
		if src == nil {
			return
		}
		got := decodeBoth(t, encode(t, src, &Options{Quality: int(quality), Lossless: lossless}))
		d, err := imagetest.Compare(got, src, imagetest.CompareOptions{IgnoreHiddenColor: !lossless})
		if err != nil {
			t.Fatal(err)
		}
		if lossless && d.Mismatched != 0 || d.MaxDelta[3] != 0 {
			t.Fatalf("%T %v, lossless %v: decoded image differs from the source: %v", src, src.Bounds(), lossless, d)
		}
	})
}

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
