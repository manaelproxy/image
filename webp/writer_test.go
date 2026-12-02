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
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

// fakeVP8 returns a VP8 key frame header (RFC 6386, Section 9.1) for a
// width × height frame, followed by extra zero bytes standing in for the
// compressed partitions. It is enough for the container and for header
// parsers, but not a decodable frame.
func fakeVP8(width, height, extra int) []byte {
	b := []byte{
		// Frame tag: key frame, version 0, show_frame, first partition
		// size 0.
		0x10, 0x00, 0x00,
		0x9d, 0x01, 0x2a,
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(width))
	b = binary.LittleEndian.AppendUint16(b, uint16(height))
	return append(b, make([]byte, extra)...)
}

// bitWriter packs values least significant bit first, as VP8L reads them,
// RFC 9649, Section 3.3.
type bitWriter struct {
	b     []byte
	nbits uint
}

func (w *bitWriter) write(v uint32, n uint) {
	for i := uint(0); i < n; i++ {
		if w.nbits%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (w.nbits % 8)
		w.nbits++
	}
}

// solidVP8L returns a VP8L bitstream for a width × height image filled with
// c. Every prefix code is a simple code with a single symbol, which takes no
// bits to read (RFC 9649, Section 3.7.2.1.1), so the pixel data is empty.
func solidVP8L(width, height int, c color.NRGBA) []byte {
	w := &bitWriter{}
	w.write(vp8lSignature, 8)
	w.write(uint32(width-1), 14)
	w.write(uint32(height-1), 14)
	alphaIsUsed := uint32(0)
	if c.A != 0xff {
		alphaIsUsed = 1
	}
	w.write(alphaIsUsed, 1)
	w.write(0, 3) // version_number
	w.write(0, 1) // no transform, Section 3.8.2
	w.write(0, 1) // no color cache, Section 3.6.2.3
	w.write(0, 1) // no meta prefix codes, Section 3.7.2.2
	simple8 := func(symbol uint8) {
		w.write(1, 1) // simple code
		w.write(0, 1) // num_symbols - 1
		w.write(1, 1) // is_first_8bits
		w.write(uint32(symbol), 8)
	}
	simple8(c.G)
	simple8(c.R)
	simple8(c.B)
	simple8(c.A)
	// Distance code: a single 1-bit symbol 0.
	w.write(1, 1)
	w.write(0, 1)
	w.write(0, 1)
	w.write(0, 1)
	return w.b
}

func TestWriteContainerFixtures(t *testing.T) {
	vp8 := fakeVP8(3, 2, 1) // 11 bytes: odd, so padded.
	vp8l := solidVP8L(1, 1, color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff})

	tests := []struct {
		name string
		m    stillImage
		want []byte
	}{
		{
			name: "simple lossy",
			m:    stillImage{width: 3, height: 2, bitstream: vp8},
			want: cat(
				[]byte("RIFF"), le32(4+8+12), []byte("WEBP"),
				[]byte("VP8 "), le32(11), vp8, []byte{0},
			),
		},
		{
			name: "simple lossless",
			m:    stillImage{width: 1, height: 1, lossless: true, bitstream: vp8l},
			want: cat(
				[]byte("RIFF"), le32(uint32(4+8+len(vp8l)+len(vp8l)%2)), []byte("WEBP"),
				[]byte("VP8L"), le32(uint32(len(vp8l))), vp8l, make([]byte, len(vp8l)%2),
			),
		},
		{
			name: "extended lossy with raw alpha",
			m: stillImage{
				width: 3, height: 2, bitstream: vp8,
				alpha: &alphaData{
					preprocessing: alphaPreprocessingLevelReduction,
					filtering:     alphaFilterGradient,
					compression:   alphaCompressionNone,
					bitstream:     []byte{1, 2, 3, 4, 5, 6},
				},
			},
			want: cat(
				[]byte("RIFF"), le32(4+18+16+20), []byte("WEBP"),
				[]byte("VP8X"), le32(10),
				[]byte{0x10, 0, 0, 0, 2, 0, 0, 1, 0, 0},
				// Header byte 0b00_01_11_00, 6 raw bytes, padding.
				[]byte("ALPH"), le32(7), []byte{0x1c, 1, 2, 3, 4, 5, 6}, []byte{0},
				[]byte("VP8 "), le32(11), vp8, []byte{0},
			),
		},
		{
			name: "extended lossy with lossless alpha",
			m: stillImage{
				width: 3, height: 2, bitstream: fakeVP8(3, 2, 0),
				alpha: &alphaData{
					filtering:   alphaFilterHorizontal,
					compression: alphaCompressionLossless,
					bitstream:   []byte{0xaa, 0xbb, 0xcc},
				},
			},
			want: cat(
				[]byte("RIFF"), le32(4+18+12+18), []byte("WEBP"),
				[]byte("VP8X"), le32(10),
				[]byte{0x10, 0, 0, 0, 2, 0, 0, 1, 0, 0},
				[]byte("ALPH"), le32(4), []byte{0x05, 0xaa, 0xbb, 0xcc},
				[]byte("VP8 "), le32(10), fakeVP8(3, 2, 0),
			),
		},
		{
			name: "maximum canvas in VP8X",
			m: stillImage{
				width: maxDimension, height: maxDimension, bitstream: fakeVP8(maxDimension, maxDimension, 0),
				alpha: &alphaData{compression: alphaCompressionLossless, bitstream: []byte{0}},
			},
			want: cat(
				[]byte("RIFF"), le32(4+18+10+18), []byte("WEBP"),
				[]byte("VP8X"), le32(10),
				[]byte{0x10, 0, 0, 0, 0xfe, 0x3f, 0, 0xfe, 0x3f, 0},
				[]byte("ALPH"), le32(2), []byte{0x01, 0},
				[]byte("VP8 "), le32(10), fakeVP8(maxDimension, maxDimension, 0),
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeContainer(&buf, &tt.m, &metadata{}); err != nil {
				t.Fatalf("writeContainer: %v", err)
			}
			if got := buf.Bytes(); !bytes.Equal(got, tt.want) {
				t.Errorf("writeContainer wrote\n% x\nwant\n% x", got, tt.want)
			}
			if got := len(buf.Bytes()) % 2; got != 0 {
				t.Errorf("file size %d is odd", buf.Len())
			}
		})
	}
}

func TestWriteContainerLargePayload(t *testing.T) {
	// Payloads above the buffering threshold are written from the
	// caller's slice; the output must be the same.
	vp8 := fakeVP8(16, 16, 1001)
	alpha := bytes.Repeat([]byte{0x7f}, 16*16)
	m := stillImage{
		width: 16, height: 16, bitstream: vp8,
		alpha: &alphaData{bitstream: alpha},
	}
	var buf bytes.Buffer
	if err := writeContainer(&buf, &m, &metadata{}); err != nil {
		t.Fatalf("writeContainer: %v", err)
	}
	want := cat(
		[]byte("RIFF"), le32(uint32(4+18+8+258+8+1012)), []byte("WEBP"),
		[]byte("VP8X"), le32(10),
		[]byte{0x10, 0, 0, 0, 15, 0, 0, 15, 0, 0},
		[]byte("ALPH"), le32(257), []byte{0}, alpha, []byte{0},
		[]byte("VP8 "), le32(1011), vp8, []byte{0},
	)
	if !bytes.Equal(buf.Bytes(), want) {
		t.Errorf("writeContainer output differs from the expected %d bytes", len(want))
	}
}

func TestWriteContainerInvalid(t *testing.T) {
	vp8 := fakeVP8(4, 4, 0)
	vp8l := solidVP8L(4, 4, color.NRGBA{A: 0xff})
	tests := []struct {
		name string
		m    stillImage
	}{
		{"zero width", stillImage{width: 0, height: 4, bitstream: fakeVP8(0, 4, 0)}},
		{"negative height", stillImage{width: 4, height: -1, bitstream: vp8}},
		{"width too large", stillImage{width: maxDimension + 1, height: 4, bitstream: vp8}},
		{"height too large", stillImage{width: 4, height: maxDimension + 1, lossless: true, bitstream: vp8l}},
		{"empty VP8", stillImage{width: 4, height: 4}},
		{"truncated VP8 header", stillImage{width: 4, height: 4, bitstream: vp8[:9]}},
		{"VP8 interframe", stillImage{width: 4, height: 4, bitstream: cat([]byte{0x11}, vp8[1:])}},
		{"VP8 without start code", stillImage{width: 4, height: 4, bitstream: cat(vp8[:3], []byte{0, 0, 0}, vp8[6:])}},
		{"VP8 size mismatch", stillImage{width: 4, height: 5, bitstream: vp8}},
		{"empty VP8L", stillImage{width: 4, height: 4, lossless: true}},
		{"truncated VP8L header", stillImage{width: 4, height: 4, lossless: true, bitstream: vp8l[:4]}},
		{"VP8L signature", stillImage{width: 4, height: 4, lossless: true, bitstream: cat([]byte{0x2e}, vp8l[1:])}},
		{"VP8L version", stillImage{width: 4, height: 4, lossless: true, bitstream: cat(vp8l[:4], []byte{vp8l[4] | 0x20}, vp8l[5:])}},
		{"VP8L size mismatch", stillImage{width: 5, height: 4, lossless: true, bitstream: vp8l}},
		{"VP8 data as VP8L", stillImage{width: 4, height: 4, lossless: true, bitstream: vp8}},
		{"ALPH with VP8L", stillImage{
			width: 4, height: 4, lossless: true, bitstream: vp8l,
			alpha: &alphaData{compression: alphaCompressionLossless, bitstream: []byte{0}},
		}},
		{"ALPH preprocessing", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{preprocessing: 2, compression: alphaCompressionLossless, bitstream: []byte{0}},
		}},
		{"ALPH filtering", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{filtering: 4, compression: alphaCompressionLossless, bitstream: []byte{0}},
		}},
		{"ALPH compression", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{compression: 2, bitstream: []byte{0}},
		}},
		{"raw ALPH too short", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{bitstream: make([]byte, 15)},
		}},
		{"raw ALPH too long", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{bitstream: make([]byte, 17)},
		}},
		{"empty lossless ALPH", stillImage{
			width: 4, height: 4, bitstream: vp8,
			alpha: &alphaData{compression: alphaCompressionLossless},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := writeContainer(&buf, &tt.m, &metadata{})
			if !errors.Is(err, errContainer) {
				t.Fatalf("writeContainer error = %v, want one wrapping errContainer", err)
			}
			if buf.Len() != 0 {
				t.Errorf("writeContainer wrote %d bytes before failing", buf.Len())
			}
		})
	}
}

// errWriter fails after accepting limit bytes.
type errWriter struct {
	limit int
	n     int
}

var errWrite = errors.New("write failed")

func (w *errWriter) Write(p []byte) (int, error) {
	if w.n+len(p) > w.limit {
		k := w.limit - w.n
		w.n = w.limit
		return k, errWrite
	}
	w.n += len(p)
	return len(p), nil
}

func TestWriteContainerWriterError(t *testing.T) {
	m := stillImage{
		width: 16, height: 16, bitstream: fakeVP8(16, 16, 1000),
		alpha: &alphaData{bitstream: make([]byte, 16*16)},
	}
	var full bytes.Buffer
	if err := writeContainer(&full, &m, &metadata{}); err != nil {
		t.Fatalf("writeContainer: %v", err)
	}
	for _, limit := range []int{0, 1, 12, 50, 300, full.Len() - 1} {
		w := &errWriter{limit: limit}
		if err := writeContainer(w, &m, &metadata{}); err != errWrite {
			t.Errorf("limit %d: writeContainer error = %v, want %v", limit, err, errWrite)
		}
	}
}

// TestWriteContainerDecode checks that Decode and DecodeConfig read the
// output. internal/interop checks the encoder's output with decoders
// written independently of this package, golang.org/x/image/webp and
// dwebp.
func TestWriteContainerDecode(t *testing.T) {
	t.Run("lossless decodes", func(t *testing.T) {
		c := color.NRGBA{R: 0x12, G: 0x34, B: 0x56, A: 0x78}
		m := stillImage{width: 3, height: 2, lossless: true, bitstream: solidVP8L(3, 2, c)}
		var buf bytes.Buffer
		if err := writeContainer(&buf, &m, &metadata{}); err != nil {
			t.Fatalf("writeContainer: %v", err)
		}
		img, err := Decode(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if got := img.Bounds(); got != image.Rect(0, 0, 3, 2) {
			t.Fatalf("bounds = %v, want 3x2", got)
		}
		for y := 0; y < 2; y++ {
			for x := 0; x < 3; x++ {
				if got := color.NRGBAModel.Convert(img.At(x, y)); got != c {
					t.Errorf("pixel (%d, %d) = %v, want %v", x, y, got, c)
				}
			}
		}
	})

	configs := []struct {
		name  string
		m     stillImage
		model color.Model
	}{
		{
			name:  "simple lossy config",
			m:     stillImage{width: 640, height: 480, bitstream: fakeVP8(640, 480, 3)},
			model: color.YCbCrModel,
		},
		{
			name: "extended lossy config",
			m: stillImage{
				width: 640, height: 480, bitstream: fakeVP8(640, 480, 3),
				alpha: &alphaData{compression: alphaCompressionLossless, bitstream: []byte{1, 2, 3}},
			},
			model: color.NYCbCrAModel,
		},
		{
			name:  "maximum lossless config",
			m:     stillImage{width: maxDimension, height: maxDimension, lossless: true, bitstream: solidVP8L(maxDimension, maxDimension, color.NRGBA{A: 0xff})},
			model: color.NRGBAModel,
		},
	}
	for _, tt := range configs {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := writeContainer(&buf, &tt.m, &metadata{}); err != nil {
				t.Fatalf("writeContainer: %v", err)
			}
			cfg, err := DecodeConfig(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("DecodeConfig: %v", err)
			}
			if cfg.Width != tt.m.width || cfg.Height != tt.m.height || cfg.ColorModel != tt.model {
				t.Errorf("DecodeConfig = %dx%d %T, want %dx%d %T", cfg.Width, cfg.Height, cfg.ColorModel, tt.m.width, tt.m.height, tt.model)
			}
		})
	}
}

func cat(parts ...[]byte) []byte {
	var b []byte
	for _, p := range parts {
		b = append(b, p...)
	}
	return b
}

func le32(v uint32) []byte {
	return binary.LittleEndian.AppendUint32(nil, v)
}

// encode encodes m with Encode and o.
func encode(t testing.TB, m image.Image, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, o); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return buf.Bytes()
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

// encodeAll encodes a with EncodeAll and o.
func encodeAll(t testing.TB, a *Animation, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, o); err != nil {
		t.Fatalf("EncodeAll: %v", err)
	}
	return buf.Bytes()
}

// sequenceAnimation returns an Animation of the frames of s as they are
// given, on s's canvas.
func sequenceAnimation(s *imagetest.Sequence, background color.NRGBA, loopCount int) *Animation {
	a := &Animation{
		Config:     image.Config{ColorModel: color.NRGBAModel, Width: s.Width, Height: s.Height},
		Background: background,
		LoopCount:  loopCount,
	}
	for _, f := range s.Frames {
		fr := Frame{Image: f.Image, Duration: time.Duration(f.DurationMS) * time.Millisecond}
		if f.Overwrite {
			fr.Blend = BlendOverwrite
		}
		if f.DisposeBackground {
			fr.Dispose = DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	return a
}

// opaque reports whether every pixel of m has alpha 255.
func opaque(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// animationFile returns the file that EncodeAll should write for a and o:
// a 'VP8X' chunk with the Animation flag, and the Alpha flag when a frame
// has alpha, an 'ANIM' chunk, and an 'ANMF' chunk per frame holding the
// image data that Encode writes for the frame's image.
func animationFile(t testing.TB, a *Animation, o *Options) []byte {
	t.Helper()
	flags := byte(vp8xAnimationFlag)
	var frames []chunk
	for _, f := range a.Frames {
		if !opaque(f.Image) {
			flags |= vp8xAlphaFlag
		}
		var bits byte
		if f.Blend == BlendOverwrite {
			bits |= anmfBlendBit
		}
		if f.Dispose == DisposalBackground {
			bits |= anmfDisposeBit
		}
		b := f.Image.Bounds()
		ms := int(f.Duration.Round(time.Millisecond) / time.Millisecond)
		frames = append(frames, anmfChunk(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), ms, bits, stillChunks(t, f.Image, o)...))
	}
	cs := []chunk{vp8xChunk(flags, a.Config.Width, a.Config.Height), animChunk(a.Background, a.LoopCount)}
	return riffFile(append(cs, frames...)...)
}

// checkFrames checks the frames that DecodeAll returned against those of
// want, which were encoded with o: their rectangles, durations and
// methods, and their pixels, exactly when lossless, and otherwise as Decode
// returns the frame's image encoded on its own with o.
func checkFrames(t *testing.T, got, want *Animation, o *Options) {
	t.Helper()
	if got.Config.Width != want.Config.Width || got.Config.Height != want.Config.Height {
		t.Errorf("canvas %dx%d, want %dx%d", got.Config.Width, got.Config.Height, want.Config.Width, want.Config.Height)
	}
	if got.Background != want.Background || got.LoopCount != want.LoopCount {
		t.Errorf("Background %v, LoopCount %d, want %v, %d", got.Background, got.LoopCount, want.Background, want.LoopCount)
	}
	if len(got.Frames) != len(want.Frames) {
		t.Fatalf("%d frames, want %d", len(got.Frames), len(want.Frames))
	}
	for i, f := range got.Frames {
		w := want.Frames[i]
		if f.Image.Bounds() != w.Image.Bounds() {
			t.Errorf("frame %d: bounds %v, want %v", i, f.Image.Bounds(), w.Image.Bounds())
		}
		if f.Duration != w.Duration.Round(time.Millisecond) || f.Blend != w.Blend || f.Dispose != w.Dispose {
			t.Errorf("frame %d: %v, blend %d, dispose %d, want %v, %d, %d", i, f.Duration, f.Blend, f.Dispose, w.Duration, w.Blend, w.Dispose)
		}
		ref := w.Image
		if o == nil || !o.Lossless {
			var err error
			if ref, err = Decode(bytes.NewReader(encode(t, w.Image, o))); err != nil {
				t.Fatal(err)
			}
			if typeName(f.Image) != typeName(ref) {
				t.Errorf("frame %d: decoded to %s, as a still image to %s", i, typeName(f.Image), typeName(ref))
			}
		}
		if d, err := imagetest.Compare(f.Image, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Errorf("frame %d differs: %v %v", i, d, err)
		}
	}
}

// TestEncodeAllSequences encodes every sequence lossily and losslessly
// with EncodeAll, checks the file chunk by chunk, and decodes it with
// DecodeAll, which must return the frames as they were given. The
// canvases of a lossless sequence must be those of the source, and
// encoding the decoded animation again must write the same file.
func TestEncodeAllSequences(t *testing.T) {
	background := color.NRGBA{0x10, 0x20, 0x30, 0x80}
	for i, s := range imagetest.Sequences() {
		for name, o := range map[string]*Options{"default": nil, "q90": {Quality: 90}, "lossless": {Lossless: true}} {
			t.Run(s.Name+"/"+name, func(t *testing.T) {
				src := sequenceAnimation(&s, background, i)
				data := encodeAll(t, src, o)
				if want := animationFile(t, src, o); !bytes.Equal(data, want) {
					t.Errorf("EncodeAll wrote chunks %v, want %v", chunkIDs(t, data), chunkIDs(t, want))
				}
				a, err := DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				checkFrames(t, a, src, o)
				checkCanvases(t, a)
				if o == nil || !o.Lossless {
					return
				}
				want := s.Canvases()
				for j, c := range collectCanvases(t, a) {
					if d, err := imagetest.Compare(c, want[j], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("canvas %d differs from the source's: %v %v", j, d, err)
					}
				}
				if again := encodeAll(t, a, o); !bytes.Equal(again, data) {
					t.Error("encoding the decoded animation again wrote a different file")
				}
			})
		}
	}
}

// chunkIDs returns the FourCCs and sizes of the chunks of data, for error
// messages.
func chunkIDs(t testing.TB, data []byte) []string {
	t.Helper()
	var ids []string
	for _, c := range chunksOf(t, data) {
		ids = append(ids, fmt.Sprintf("%s(%d)", c.id, len(c.data)))
	}
	return ids
}

// TestEncodeAllFields checks the fields of the 'VP8X', 'ANIM' and 'ANMF'
// chunks that EncodeAll writes, RFC 9649, Sections 2.7 and 2.7.1.1, and
// the rounding of durations to milliseconds.
func TestEncodeAllFields(t *testing.T) {
	sub := func(m *image.NRGBA, x, y int) *image.NRGBA {
		m.Rect = m.Rect.Add(image.Pt(x, y))
		return m
	}
	a := &Animation{
		Config:     image.Config{Width: 64, Height: 40},
		Background: color.NRGBA{0x33, 0x22, 0x11, 0x44},
		LoopCount:  0xffff,
		Frames: []Frame{
			{Image: gradient(64, 40, 0xff), Duration: maxFrameDuration*time.Millisecond + 499*time.Microsecond},
			{Image: sub(gradient(30, 20, 0xff), 34, 20), Duration: 1500 * time.Microsecond, Blend: BlendOverwrite, Dispose: DisposalBackground},
			{Image: sub(gradient(3, 1, 0xff), 0, 38), Duration: 1499 * time.Microsecond, Dispose: DisposalBackground},
			{Image: sub(gradient(1, 1, 0xff), 62, 0), Duration: 400 * time.Microsecond, Blend: BlendOverwrite},
		},
	}
	for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
		t.Run(name, func(t *testing.T) {
			cs := chunksOf(t, encodeAll(t, a, o))
			if len(cs) != 2+len(a.Frames) {
				t.Fatalf("%d chunks, want %d", len(cs), 2+len(a.Frames))
			}
			if want := vp8xChunk(vp8xAnimationFlag, 64, 40); cs[0].id != "VP8X" || !bytes.Equal(cs[0].data, want.data) {
				t.Errorf("first chunk %q % x, want VP8X % x", cs[0].id, cs[0].data, want.data)
			}
			if want := []byte{0x11, 0x22, 0x33, 0x44, 0xff, 0xff}; cs[1].id != "ANIM" || !bytes.Equal(cs[1].data, want) {
				t.Errorf("second chunk %q % x, want ANIM % x", cs[1].id, cs[1].data, want)
			}
			for i, want := range [][]byte{
				{0, 0, 0, 0, 0, 0, 63, 0, 0, 39, 0, 0, 0xff, 0xff, 0xff, 0},
				{17, 0, 0, 10, 0, 0, 29, 0, 0, 19, 0, 0, 2, 0, 0, anmfBlendBit | anmfDisposeBit},
				{0, 0, 0, 19, 0, 0, 2, 0, 0, 0, 0, 0, 1, 0, 0, anmfDisposeBit},
				{31, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, anmfBlendBit},
			} {
				c := cs[2+i]
				if c.id != "ANMF" || !bytes.Equal(c.data[:anmfHeaderSize], want) {
					t.Errorf("frame %d: chunk %q with header % x, want ANMF % x", i, c.id, c.data[:min(len(c.data), anmfHeaderSize)], want)
				}
				if len(c.data)%2 != 0 {
					t.Errorf("frame %d: ANMF payload of odd size %d", i, len(c.data))
				}
			}
		})
	}
}

// TestEncodeAllAlphaFlag checks that the Alpha flag of the 'VP8X' chunk is
// set exactly when a frame has alpha, in either format.
func TestEncodeAllAlphaFlag(t *testing.T) {
	for _, tc := range []struct {
		name   string
		alphas []uint8
		want   byte
	}{
		{"opaque", []uint8{0xff, 0xff}, vp8xAnimationFlag},
		{"one-translucent", []uint8{0xff, 0x80, 0xff}, vp8xAnimationFlag | vp8xAlphaFlag},
		{"transparent", []uint8{0}, vp8xAnimationFlag | vp8xAlphaFlag},
	} {
		for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				a := &Animation{Config: image.Config{Width: 16, Height: 8}}
				for _, alpha := range tc.alphas {
					a.Frames = append(a.Frames, Frame{Image: gradient(16, 8, alpha)})
				}
				data := encodeAll(t, a, o)
				if got := data[riffHeaderSize+chunkHeaderSize]; got != tc.want {
					t.Errorf("VP8X flags %#02x, want %#02x", got, tc.want)
				}
				if _, err := DecodeAll(bytes.NewReader(data)); err != nil {
					t.Error(err)
				}
			})
		}
	}
}

// TestEncodeAllStill encodes the animation that DecodeAll returns for a
// still file, one frame covering the canvas, and decodes it again.
func TestEncodeAllStill(t *testing.T) {
	m := gradient(30, 20, 0x80)
	a, err := DecodeAll(bytes.NewReader(encode(t, m, &Options{Lossless: true})))
	if err != nil {
		t.Fatal(err)
	}
	o := &Options{Lossless: true}
	got, err := DecodeAll(bytes.NewReader(encodeAll(t, a, o)))
	if err != nil {
		t.Fatal(err)
	}
	checkFrames(t, got, a, o)
}

// TestEncodeAllInvalid checks that EncodeAll returns a FormatError, and
// writes nothing, for an animation that a WebP file cannot hold.
func TestEncodeAllInvalid(t *testing.T) {
	at := func(m *image.NRGBA, x, y int) *image.NRGBA {
		m.Rect = m.Rect.Add(image.Pt(x, y))
		return m
	}
	valid := func() *Animation {
		return &Animation{
			Config: image.Config{Width: 32, Height: 16},
			Frames: []Frame{{Image: gradient(32, 16, 0xff)}, {Image: at(gradient(8, 8, 0x80), 2, 4)}},
		}
	}
	for _, tc := range []struct {
		name   string
		change func(a *Animation) *Animation
	}{
		{"nil", func(*Animation) *Animation { return nil }},
		{"no-frames", func(a *Animation) *Animation { a.Frames = nil; return a }},
		{"empty-canvas", func(a *Animation) *Animation { a.Config.Width = 0; return a }},
		{"negative-canvas", func(a *Animation) *Animation { a.Config.Height = -16; return a }},
		{"canvas-too-wide", func(a *Animation) *Animation { a.Config.Width = maxDimension + 1; return a }},
		{"canvas-too-tall", func(a *Animation) *Animation { a.Config.Height = maxDimension + 1; return a }},
		{"negative-loop-count", func(a *Animation) *Animation { a.LoopCount = -1; return a }},
		{"loop-count-too-large", func(a *Animation) *Animation { a.LoopCount = maxLoopCount + 1; return a }},
		{"nil-image", func(a *Animation) *Animation { a.Frames[1].Image = nil; return a }},
		{"empty-image", func(a *Animation) *Animation { a.Frames[1].Image = image.NewNRGBA(image.Rect(2, 2, 2, 8)); return a }},
		{"frame-negative-offset", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), -2, 0); return a }},
		{"frame-past-right", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 26, 0); return a }},
		{"frame-past-bottom", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 0, 10); return a }},
		{"frame-larger-than-canvas", func(a *Animation) *Animation { a.Frames[0].Image = gradient(34, 16, 0xff); return a }},
		{"frame-larger-than-maximum", func(a *Animation) *Animation {
			a.Config.Width = maxDimension
			a.Frames[0].Image = image.NewNRGBA(image.Rect(0, 0, maxDimension+1, 1))
			return a
		}},
		{"odd-x", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 3, 4); return a }},
		{"odd-y", func(a *Animation) *Animation { a.Frames[1].Image = at(gradient(8, 8, 0xff), 2, 5); return a }},
		{"negative-duration", func(a *Animation) *Animation { a.Frames[1].Duration = -time.Microsecond; return a }},
		{"duration-too-long", func(a *Animation) *Animation {
			a.Frames[1].Duration = maxFrameDuration*time.Millisecond + 500*time.Microsecond
			return a
		}},
		{"undefined-blend", func(a *Animation) *Animation { a.Frames[1].Blend = BlendOverwrite + 1; return a }},
		{"undefined-dispose", func(a *Animation) *Animation { a.Frames[0].Dispose = DisposalBackground + 1; return a }},
	} {
		for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
			t.Run(tc.name+"/"+name, func(t *testing.T) {
				var buf bytes.Buffer
				err := EncodeAll(&buf, tc.change(valid()), o)
				var fe FormatError
				if !errors.As(err, &fe) {
					t.Errorf("EncodeAll error = %v (%T), want a FormatError", err, err)
				}
				if buf.Len() != 0 {
					t.Errorf("EncodeAll wrote %d bytes before failing", buf.Len())
				}
			})
		}
	}
	if err := EncodeAll(&bytes.Buffer{}, valid(), nil); err != nil {
		t.Errorf("EncodeAll of the valid animation: %v", err)
	}
}

// TestEncodeAllWriterError checks that an error from the writer is
// returned as is, wherever in the file it happens.
func TestEncodeAllWriterError(t *testing.T) {
	errWrite := errors.New("write failed")
	s := imagetest.Sequences()[2]
	a := sequenceAnimation(&s, color.NRGBA{}, 0)
	for _, o := range []*Options{nil, {Lossless: true}} {
		size := len(encodeAll(t, a, o))
		for _, n := range []int{0, 1, 12, 30, 50, size / 2, size - 1} {
			if err := EncodeAll(&failingWriter{n: n, err: errWrite}, a, o); err != errWrite {
				t.Errorf("EncodeAll(%+v) failing after %d bytes: error = %v, want %v", o, n, err, errWrite)
			}
		}
	}
}

// Metadata of odd lengths, so that their chunks are padded, RFC 9649,
// Section 2.3. Encode does not read them, so the ICC profile need not be
// one.
var (
	testICCProfile = []byte("an ICC profile, which is not parsed")
	testExifBig    = []byte("MM\x00*\x00\x00\x00\x08\x00")
	testExifLittle = []byte("II*\x00\x08\x00\x00\x00\x00")
	testXMP        = []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`)
)

// metadataCase is a set of metadata fields and the chunks they are
// written in.
type metadataCase struct {
	name           string
	icc, exif, xmp []byte
	flags          byte
	before, after  []chunk
}

// metadataCases returns each metadata field alone, both Exif byte orders,
// and every field together.
func metadataCases() []metadataCase {
	return []metadataCase{
		{name: "icc", icc: testICCProfile, flags: vp8xICCFlag, before: []chunk{{"ICCP", testICCProfile}}},
		{name: "exif-big-endian", exif: testExifBig, flags: vp8xExifFlag, after: []chunk{{"EXIF", testExifBig}}},
		{name: "exif-little-endian", exif: testExifLittle, flags: vp8xExifFlag, after: []chunk{{"EXIF", testExifLittle}}},
		{name: "xmp", xmp: testXMP, flags: vp8xXMPFlag, after: []chunk{{"XMP ", testXMP}}},
		{
			name: "all", icc: testICCProfile, exif: testExifBig, xmp: testXMP,
			flags:  vp8xICCFlag | vp8xExifFlag | vp8xXMPFlag,
			before: []chunk{{"ICCP", testICCProfile}},
			after:  []chunk{{"EXIF", testExifBig}, {"XMP ", testXMP}},
		},
	}
}

// checkChunks checks that got are the chunks of want, payloads included.
func checkChunks(t *testing.T, got, want []chunk) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d chunks, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].id != want[i].id || !bytes.Equal(got[i].data, want[i].data) {
			t.Errorf("chunk %d is %q of %d bytes, want %q of %d bytes", i, got[i].id, len(got[i].data), want[i].id, len(want[i].data))
		}
	}
}

// TestEncodeMetadata checks that Encode writes the metadata it is given
// in the extended format, RFC 9649, Section 2.7, for every kind of image:
// 'VP8X' with the flags of the chunks it holds and the Alpha flag when
// the image has alpha, 'ICCP' before the image data, and 'EXIF' and
// 'XMP ' after it, with the image data that Encode writes without
// metadata, which Decode reads as before, and which DecodeAll reads with
// the metadata.
func TestEncodeMetadata(t *testing.T) {
	for _, img := range []struct {
		name  string
		m     image.Image
		o     Options
		alpha bool
	}{
		{"lossy", gradient(30, 20, 0xff), Options{}, false},
		{"lossy-alpha", gradient(30, 20, 0x80), Options{}, true},
		{"lossless", gradient(30, 20, 0xff), Options{Lossless: true}, false},
		{"lossless-alpha", gradient(30, 20, 0x80), Options{Lossless: true}, true},
	} {
		plain := encode(t, img.m, &img.o)
		imageData := chunksOf(t, plain)
		if imageData[0].id == "VP8X" {
			imageData = imageData[1:]
		}
		want := decodeBoth(t, plain)
		for _, mc := range metadataCases() {
			t.Run(img.name+"/"+mc.name, func(t *testing.T) {
				o := img.o
				o.ICCProfile, o.Exif, o.XMP = mc.icc, mc.exif, mc.xmp
				data := encode(t, img.m, &o)
				flags := mc.flags
				if img.alpha {
					flags |= vp8xAlphaFlag
				}
				var cs []chunk
				cs = append(cs, vp8xChunk(flags, 30, 20))
				cs = append(cs, mc.before...)
				cs = append(cs, imageData...)
				cs = append(cs, mc.after...)
				checkChunks(t, chunksOf(t, data), cs)
				got := decodeBoth(t, data)
				if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("decoded image differs from the one without metadata: %v %v", d, err)
				}
				a, err := DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatalf("DecodeAll: %v", err)
				}
				checkDecodedMetadata(t, a, mc.icc, mc.exif, mc.xmp)
			})
		}
	}
}

// TestEncodeEmptyMetadata checks that empty metadata fields write no
// chunk, so that the file is the one written without them.
func TestEncodeEmptyMetadata(t *testing.T) {
	m := gradient(30, 20, 0xff)
	for _, o := range []Options{{Quality: DefaultQuality}, {Lossless: true}} {
		want := encode(t, m, &o)
		o.ICCProfile, o.Exif, o.XMP = []byte{}, []byte{}, []byte{}
		if got := encode(t, m, &o); !bytes.Equal(got, want) {
			t.Errorf("Lossless %v: empty metadata wrote chunks %v, want %v", o.Lossless, chunkIDs(t, got), chunkIDs(t, want))
		}
	}
}

// TestEncodeMetadataInvalid checks that Encode and EncodeAll return a
// FormatError for Exif without a byte-order mark and an UnsupportedError
// for metadata of more than 16 MiB, and write nothing, and that they
// accept metadata of 16 MiB.
func TestEncodeMetadataInvalid(t *testing.T) {
	large := make([]byte, maxMetadataSize+1)
	copy(large, testExifBig)
	formatError := func(err error) bool { var e FormatError; return errors.As(err, &e) }
	unsupportedError := func(err error) bool { var e UnsupportedError; return errors.As(err, &e) }
	for _, tc := range []struct {
		name           string
		icc, exif, xmp []byte
		want           func(error) bool
	}{
		{name: "exif-jpeg-identifier", exif: append([]byte("Exif\x00\x00"), testExifBig...), want: formatError},
		{name: "exif-wrong-order", exif: []byte("MM*\x00\x00\x00\x00\x08"), want: formatError},
		{name: "exif-mixed-mark", exif: []byte("IM*\x00\x08\x00\x00\x00"), want: formatError},
		{name: "exif-short", exif: []byte("II*"), want: formatError},
		{name: "icc-too-large", icc: large, want: unsupportedError},
		{name: "exif-too-large", exif: large, want: unsupportedError},
		{name: "xmp-too-large", xmp: large, want: unsupportedError},
		{name: "largest", icc: large[:maxMetadataSize], exif: large[:maxMetadataSize], xmp: large[:maxMetadataSize]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(name string, err error, buf *bytes.Buffer) {
				t.Helper()
				if tc.want == nil {
					if err != nil {
						t.Errorf("%s: %v", name, err)
					}
					return
				}
				if !tc.want(err) {
					t.Errorf("%s error = %v (%T)", name, err, err)
				}
				if buf.Len() != 0 {
					t.Errorf("%s wrote %d bytes before failing", name, buf.Len())
				}
			}
			m := gradient(2, 2, 0xff)
			var buf bytes.Buffer
			err := Encode(&buf, m, &Options{ICCProfile: tc.icc, Exif: tc.exif, XMP: tc.xmp})
			check("Encode", err, &buf)
			buf.Reset()
			a := &Animation{Config: image.Config{Width: 2, Height: 2}, Frames: []Frame{{Image: m}}, ICCProfile: tc.icc, Exif: tc.exif, XMP: tc.xmp}
			err = EncodeAll(&buf, a, nil)
			check("EncodeAll", err, &buf)
		})
	}
}

// TestEncodeAllMetadata checks that EncodeAll writes the metadata of the
// Animation in the extended format, RFC 9649, Section 2.7: the flags of
// the chunks in 'VP8X', 'ICCP' between 'VP8X' and 'ANIM', and 'EXIF' and
// 'XMP ' after the last 'ANMF', with the frames that EncodeAll writes
// without metadata, which DecodeAll reads as before, with the metadata.
func TestEncodeAllMetadata(t *testing.T) {
	s := imagetest.Sequences()[2]
	for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
		a := sequenceAnimation(&s, color.NRGBA{}, 0)
		plain := chunksOf(t, encodeAll(t, a, o))
		want, err := DecodeAll(bytes.NewReader(encodeAll(t, a, o)))
		if err != nil {
			t.Fatal(err)
		}
		for _, mc := range metadataCases() {
			t.Run(name+"/"+mc.name, func(t *testing.T) {
				a.ICCProfile, a.Exif, a.XMP = mc.icc, mc.exif, mc.xmp
				data := encodeAll(t, a, o)
				vp8x := chunk{"VP8X", append([]byte(nil), plain[0].data...)}
				vp8x.data[0] |= mc.flags
				var cs []chunk
				cs = append(cs, vp8x)
				cs = append(cs, mc.before...)
				cs = append(cs, plain[1:]...)
				cs = append(cs, mc.after...)
				checkChunks(t, chunksOf(t, data), cs)
				got, err := DecodeAll(bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				checkFrames(t, got, want, &Options{Lossless: true})
				checkDecodedMetadata(t, got, mc.icc, mc.exif, mc.xmp)
			})
		}
	}
}

// TestEncodeAllOptionsMetadata checks that EncodeAll returns a FormatError,
// and writes nothing, for metadata in its Options, which apply to Encode.
func TestEncodeAllOptionsMetadata(t *testing.T) {
	a := &Animation{Config: image.Config{Width: 2, Height: 2}, Frames: []Frame{{Image: gradient(2, 2, 0xff)}}}
	for _, o := range []*Options{{ICCProfile: testICCProfile}, {Exif: testExifBig}, {XMP: testXMP}, {Lossless: true, XMP: testXMP}} {
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, o)
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Errorf("EncodeAll with %+v: error = %v (%T), want a FormatError", o, err, err)
		}
		if buf.Len() != 0 {
			t.Errorf("EncodeAll with %+v wrote %d bytes before failing", o, buf.Len())
		}
	}
	o := &Options{ICCProfile: []byte{}, Exif: []byte{}, XMP: []byte{}}
	if err := EncodeAll(&bytes.Buffer{}, a, o); err != nil {
		t.Errorf("EncodeAll with empty metadata in Options: %v", err)
	}
}
