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

//go:build interop

package interop

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

// alphaCorpus returns the corpus images that have alpha below 255, which
// cwebp codes in an 'ALPH' chunk.
func alphaCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		if alph.Plane(c.Image) != nil {
			cs = append(cs, c)
		}
	}
	return cs
}

// dwebpDecodeAlpha decodes data, a lossy w × h file with alpha, with dwebp
// and returns the alpha plane that dwebp -yuv writes after the Y, U and V
// planes.
func dwebpDecodeAlpha(tb testing.TB, data []byte, w, h int) []uint8 {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	dwebp.run(tb, dir, "-quiet", "-yuv", "-o", "out.yuv", "--", "in.webp")
	raw := readFile(tb, filepath.Join(dir, "out.yuv"))
	cw, ch := (w+1)/2, (h+1)/2
	if want := 2*w*h + 2*cw*ch; len(raw) != want {
		tb.Fatalf("dwebp -yuv wrote %d bytes, want %d for %dx%d with alpha", len(raw), want, w, h)
	}
	return raw[w*h+2*cw*ch:]
}

// decodeAlpha decodes data, a lossy WebP file, with the VP8 and ALPH
// decoders, and returns its alpha plane.
func decodeAlpha(t *testing.T, data []byte) ([]uint8, error) {
	t.Helper()
	m, err := decodeSafely(vp8Decoder, data)
	if err != nil {
		return nil, err
	}
	nycc, ok := m.(*image.NYCbCrA)
	if !ok {
		return nil, fmt.Errorf("vp8 returned %T, want *image.NYCbCrA", m)
	}
	return nycc.A, nil
}

// filterImages returns two images whose alpha makes cwebp choose the
// vertical and the gradient filtering method when it compresses alpha,
// which it chooses for no corpus image: alpha that repeats down columns
// of random values, and the sum of such columns and rows, each with a
// little noise. The noise and the values come from a hash of the
// position, so that the images do not depend on a generator.
func filterImages() []imagetest.Case {
	hash := func(x, y, k int) uint8 {
		h := uint32(x)*0x9e3779b1 ^ uint32(y)*0x85ebca77 ^ uint32(k)*0xc2b2ae3d
		h ^= h >> 15
		h *= 0x2c1b3c6d
		h ^= h >> 12
		return uint8(h)
	}
	columns := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	sum := image.NewNRGBA(image.Rect(0, 0, 96, 64))
	for y := range 64 {
		for x := range 96 {
			noise := hash(x, y, 0) & 3
			columns.SetNRGBA(x, y, color.NRGBA{120, 80, 40, hash(x, 0, 1) + noise&1})
			sum.SetNRGBA(x, y, color.NRGBA{120, 80, 40, hash(x, 0, 2)/2 + hash(0, y, 3)/2 + noise})
		}
	}
	return []imagetest.Case{{Name: "alpha-columns", Image: columns}, {Name: "alpha-columns-rows", Image: sum}}
}

// alphaReferenceOptions are the cwebp settings whose alpha the ALPH
// decoder must match dwebp on: raw and compressed alpha with each of
// cwebp's filter choices, and level reduction, which sets Preprocessing.
// cwebp filters only alpha that it compresses; TestALPHDecodeFilters
// decodes filtered raw alpha.
var alphaReferenceOptions = [][]string{
	{"-alpha_method", "0", "-alpha_filter", "none"},
	{"-alpha_method", "0", "-alpha_filter", "fast"},
	{"-alpha_method", "0", "-alpha_filter", "best"},
	{"-alpha_method", "1", "-alpha_filter", "none"},
	{"-alpha_method", "1", "-alpha_filter", "fast"},
	{"-alpha_method", "1", "-alpha_filter", "best"},
	{"-alpha_method", "1", "-alpha_filter", "best", "-alpha_q", "50"},
	{"-alpha_method", "1", "-alpha_filter", "fast", "-alpha_q", "0"},
}

// TestALPHDecodeReference decodes the alpha of cwebp's lossy output for
// every corpus image with alpha and those of filterImages, with every
// setting of alphaReferenceOptions, and requires dwebp's alpha plane
// exactly. It also requires the files together to use every filtering
// method, both compression methods and level reduction, so that a change
// to cwebp that stops reaching one shows.
func TestALPHDecodeReference(t *testing.T) {
	var filters [4]int
	var compressions [2]int
	var reduced int
	for _, opts := range alphaReferenceOptions {
		t.Run(strings.Join(opts, ""), func(t *testing.T) {
			for _, c := range append(alphaCorpus(), filterImages()...) {
				t.Run(c.Name, func(t *testing.T) {
					data := cwebpEncode(t, c.Image, append([]string{"-q", "75"}, opts...)...)
					payload, err := chunkPayload(data, "ALPH")
					if err != nil {
						t.Fatal(err)
					}
					filters[payload[0]>>2&3]++
					compressions[payload[0]&1]++
					if payload[0]>>4&3 == alph.PreprocessingLevelReduction {
						reduced++
					}
					b := c.Image.Bounds()
					want := dwebpDecodeAlpha(t, data, b.Dx(), b.Dy())
					got, err := decodeAlpha(t, data)
					if err != nil {
						t.Fatalf("header %#02x: %v", payload[0], err)
					}
					if !bytes.Equal(got, want) {
						t.Errorf("header %#02x: alpha differs from dwebp's", payload[0])
					}
				})
			}
		})
	}
	t.Logf("filtering methods %v, compression methods %v, level reduction %d", filters, compressions, reduced)
	for f, n := range filters {
		if n == 0 {
			t.Errorf("no file used filtering method %d", f)
		}
	}
	for c, n := range compressions {
		if n == 0 {
			t.Errorf("no file used compression method %d", c)
		}
	}
	if reduced == 0 {
		t.Error("no file used level reduction")
	}
}

// withChunk returns data, a WebP file, with the content of its chunk id
// replaced by payload.
func withChunk(tb testing.TB, data []byte, id string, payload []byte) []byte {
	tb.Helper()
	var chunks []riff.Chunk
	found := false
	for p := data[12:]; len(p) >= 8; {
		var c riff.Chunk
		copy(c.ID[:], p[:4])
		n := int(binary.LittleEndian.Uint32(p[4:]))
		c.Data = [][]byte{p[8 : 8+n]}
		if string(c.ID[:]) == id {
			c.Data, found = [][]byte{payload}, true
		}
		chunks = append(chunks, c)
		p = p[min(len(p), 8+n+n&1):]
	}
	if !found {
		tb.Fatalf("no %q chunk", id)
	}
	var buf bytes.Buffer
	if err := riff.WriteForm(&buf, riff.FourCC{'W', 'E', 'B', 'P'}, chunks); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// filterAlpha applies the filtering method of RFC 9649, Section 2.7.1.2,
// to the width-wide rows of alpha: each value less its predictor, modulo
// 256.
func filterAlpha(alpha []uint8, width int, method uint8) []uint8 {
	out := make([]uint8, len(alpha))
	for i := range alpha {
		x, y := i%width, i/width
		var a, b, c int
		if x > 0 {
			a = int(alpha[i-1])
		}
		if y > 0 {
			b = int(alpha[i-width])
		}
		if x > 0 && y > 0 {
			c = int(alpha[i-width-1])
		}
		var pred int
		switch {
		case method == alph.FilterNone:
		case y == 0:
			pred = a
		case x == 0:
			pred = b
		case method == alph.FilterHorizontal:
			pred = a
		case method == alph.FilterVertical:
			pred = b
		default:
			pred = min(max(a+b-c, 0), 255)
		}
		out[i] = alpha[i] - uint8(pred)
	}
	return out
}

// alphaChunk returns the content of an 'ALPH' chunk with header byte
// header, whose filtering and compression methods it applies to alpha, a
// width × height plane.
func alphaChunk(tb testing.TB, alpha []uint8, width, height int, header byte) []byte {
	tb.Helper()
	residuals := filterAlpha(alpha, width, header>>2&3)
	if header&3 != alph.CompressionLossless {
		return append([]byte{header}, residuals...)
	}
	bs, err := vp8l.EncodeAlpha(residuals, width, height)
	if err != nil {
		tb.Fatal(err)
	}
	return append([]byte{header}, bs...)
}

// TestALPHDecodeFilters replaces the 'ALPH' chunk of cwebp's lossy output
// for each corpus image with alpha by one that codes the source alpha with
// each filtering method, raw and compressed, so that every method is
// decoded on every image whatever cwebp chooses. dwebp and the ALPH
// decoder must both return the source alpha.
func TestALPHDecodeFilters(t *testing.T) {
	for _, c := range alphaCorpus() {
		src := cwebpEncode(t, c.Image, "-q", "75")
		b := c.Image.Bounds()
		want := alph.Plane(c.Image)
		for f := range uint8(4) {
			for comp := range uint8(2) {
				header := f<<2 | comp
				t.Run(fmt.Sprintf("%s/header%#02x", c.Name, header), func(t *testing.T) {
					data := withChunk(t, src, "ALPH", alphaChunk(t, want, b.Dx(), b.Dy(), header))
					if !bytes.Equal(dwebpDecodeAlpha(t, data, b.Dx(), b.Dy()), want) {
						t.Fatal("dwebp does not return the source alpha")
					}
					got, err := decodeAlpha(t, data)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(got, want) {
						t.Error("alpha differs from the source")
					}
				})
			}
		}
	}
}

// TestALPHDecodeHeader decodes chunks whose header byte or raw length
// RFC 9649 leaves to the reader, with dwebp and the ALPH decoder:
//
//   - Reserved bits that are set. Section 2.7.1.2 requires a reader to
//     ignore them, and the decoder does, while dwebp rejects the file.
//   - The undefined Preprocessing values 2 and 3, and compression methods
//     2 and 3, which both reject.
//   - Raw data one byte shorter than the plane, which both reject, and one
//     byte longer. The section gives raw data the length of the plane, and
//     the decoder rejects it, while dwebp ignores the extra byte.
//
// The test fails if dwebp stops departing where it does, so that the
// departures described here stay true.
func TestALPHDecodeHeader(t *testing.T) {
	var c imagetest.Case
	for _, cc := range alphaCorpus() {
		if cc.Name == "alpha-ramp" {
			c = cc
		}
	}
	src := cwebpEncode(t, c.Image, "-q", "75")
	b := c.Image.Bounds()
	plane := alph.Plane(c.Image)
	for _, tc := range []struct {
		name    string
		payload []byte
		// dwebpOK and ok tell whether dwebp and the decoder decode it.
		dwebpOK, ok bool
	}{
		{"reserved1", alphaChunk(t, plane, b.Dx(), b.Dy(), 0x40|0x0d), false, true},
		{"reserved2", alphaChunk(t, plane, b.Dx(), b.Dy(), 0x80|0x04), false, true},
		{"reserved3", alphaChunk(t, plane, b.Dx(), b.Dy(), 0xc0|0x19), false, true},
		{"preprocessing2", alphaChunk(t, plane, b.Dx(), b.Dy(), 0x20|0x01), false, false},
		{"preprocessing3", alphaChunk(t, plane, b.Dx(), b.Dy(), 0x30), false, false},
		{"compression2", append([]byte{0x02}, plane...), false, false},
		{"compression3", append([]byte{0x03}, plane...), false, false},
		{"raw-short", alphaChunk(t, plane, b.Dx(), b.Dy(), 0x00)[:1+len(plane)-1], false, false},
		{"raw-long", append(alphaChunk(t, plane, b.Dx(), b.Dy(), 0x08), 0x7f), true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := withChunk(t, src, "ALPH", tc.payload)
			if got := !dwebpRejects(t, data); got != tc.dwebpOK {
				t.Errorf("dwebp decodes the file: %v, want %v", got, tc.dwebpOK)
			} else if got && !bytes.Equal(dwebpDecodeAlpha(t, data, b.Dx(), b.Dy()), plane) {
				t.Error("dwebp does not return the source alpha")
			}
			got, err := decodeAlpha(t, data)
			switch {
			case tc.ok && err != nil:
				t.Errorf("alph: %v", err)
			case tc.ok && !bytes.Equal(got, plane):
				t.Error("alph: alpha differs from the source")
			case !tc.ok && err == nil:
				t.Error("alph decodes the file")
			case !tc.ok && isFault(err):
				t.Errorf("alph: %v", err)
			}
		})
	}
}

// TestALPHDecodeMalformed feeds truncated and corrupted 'ALPH' chunks from
// cwebp to the ALPH decoder, for the size of the frame they come with,
// which must not panic or hang, and must return a documented error or a
// whole plane.
func TestALPHDecodeMalformed(t *testing.T) {
	for _, c := range alphaCorpus() {
		switch c.Name {
		case "alpha-binary", "alpha-ramp":
		default:
			continue
		}
		for _, opts := range [][]string{
			{"-alpha_method", "1", "-alpha_filter", "best"},
			{"-alpha_method", "1", "-alpha_filter", "none", "-alpha_q", "30"},
		} {
			t.Run(c.Name+"/"+strings.Join(opts, ""), func(t *testing.T) {
				data := cwebpEncode(t, c.Image, append([]string{"-q", "75"}, opts...)...)
				payload, err := chunkPayload(data, "ALPH")
				if err != nil {
					t.Fatal(err)
				}
				frame, err := chunkPayload(data, "VP8 ")
				if err != nil {
					t.Fatal(err)
				}
				cfg, err := vp8.DecodeConfig(frame)
				if err != nil {
					t.Fatal(err)
				}
				inputs := append(imagetest.Truncations(payload), imagetest.Mutations(payload, 2, 300)...)
				for i, v := range inputs {
					got, err := decodeALPHSafely(v, cfg.Width, cfg.Height)
					var fe alph.FormatError
					var lfe vp8l.FormatError
					var lue vp8l.UnsupportedError
					switch {
					case err == nil:
						if len(got.(*image.Alpha).Pix) != cfg.Width*cfg.Height {
							t.Errorf("input %d: %d values", i, len(got.(*image.Alpha).Pix))
						}
					case !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &fe) && !errors.As(err, &lfe) && !errors.As(err, &lue):
						t.Errorf("input %d: %v", i, err)
					}
				}
			})
		}
	}
}

// decodeALPHSafely runs alph.Decode on the content of an 'ALPH' chunk
// under decodeSafely, returning the plane as an *image.Alpha.
func decodeALPHSafely(payload []byte, width, height int) (image.Image, error) {
	return decodeSafely(decoder{name: "alph", decode: func(r io.Reader) (image.Image, error) {
		data, err := readAll(r)
		if err != nil {
			return nil, err
		}
		a, err := alph.Decode(data, width, height)
		if err != nil {
			return nil, err
		}
		return &image.Alpha{Pix: a, Stride: width, Rect: image.Rect(0, 0, width, height)}, nil
	}}, payload)
}
