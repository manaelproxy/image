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
	"image"
	"image/color"
	"testing"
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
			if err := writeContainer(&buf, &tt.m); err != nil {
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
	if err := writeContainer(&buf, &m); err != nil {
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
			err := writeContainer(&buf, &tt.m)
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
	if err := writeContainer(&full, &m); err != nil {
		t.Fatalf("writeContainer: %v", err)
	}
	for _, limit := range []int{0, 1, 12, 50, 300, full.Len() - 1} {
		w := &errWriter{limit: limit}
		if err := writeContainer(w, &m); err != errWrite {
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
		if err := writeContainer(&buf, &m); err != nil {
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
			if err := writeContainer(&buf, &tt.m); err != nil {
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
