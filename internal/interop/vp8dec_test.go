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
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
)

// vp8Decoder decodes the 'VP8 ' chunk of a lossy WebP file with
// internal/vp8, and its 'ALPH' chunk, if it has one, with internal/alph,
// as webp.Decode does, but without its container checks, so that the
// benchmarks show what those cost. It returns the frame as an
// *image.YCbCr, or as an *image.NYCbCrA with the alpha.
var vp8Decoder = decoder{name: "vp8", decode: func(r io.Reader) (image.Image, error) {
	data, err := readAll(r)
	if err != nil {
		return nil, err
	}
	payload, err := chunkPayload(data, "VP8 ")
	if err != nil {
		return nil, err
	}
	m, err := vp8.Decode(payload)
	if err != nil {
		return nil, err
	}
	alphData, err := chunkPayload(data, "ALPH")
	if err != nil {
		return m, nil
	}
	b := m.Bounds()
	alpha, err := alph.Decode(alphData, b.Dx(), b.Dy())
	if err != nil {
		return nil, err
	}
	return alph.Combine(m, alpha)
}}

// lossyDecoders are the Go decoders benchmarked on lossy files:
// webpDecoders and the VP8 decoder of internal/vp8.
var lossyDecoders = append(webpDecoders[:len(webpDecoders):len(webpDecoders)], vp8Decoder)

// vp8ReferenceOptions are the cwebp settings whose lossy output the VP8
// decoder must match dwebp on. Together they cover the quantizer range,
// the method, which decides among others how much cwebp uses B_PRED, the
// filter strength and sharpness, the simple and the normal filter, one to
// four segments with and without spatial noise shaping, which varies the
// quantizer and filter level between them, and the limit on the first
// partition. cwebp always writes a single token partition; the frames
// that TestVP8DecodeFrames decodes have more.
var vp8ReferenceOptions = [][]string{
	{"-q", "0", "-m", "0"},
	{"-q", "50"},
	{"-q", "100", "-m", "6"},
	{"-q", "75", "-f", "0"},
	{"-q", "75", "-f", "100", "-sharpness", "7"},
	{"-q", "75", "-nostrong"},
	{"-q", "75", "-strong", "-sharpness", "3"},
	{"-q", "75", "-segments", "1"},
	{"-q", "75", "-segments", "2", "-sns", "100"},
	{"-q", "90", "-sns", "0", "-af"},
	{"-q", "30", "-partition_limit", "100"},
}

// checkVP8Planes requires the VP8 decoder to decode data, a lossy WebP
// file, to the Y, U and V planes of want. The alpha of a file that has an
// 'ALPH' chunk is checked by the tests in alphdec_test.go.
func checkVP8Planes(t *testing.T, data []byte, want *image.YCbCr) {
	t.Helper()
	got, err := decodeSafely(vp8Decoder, data)
	if err != nil {
		t.Errorf("vp8: %v", err)
		return
	}
	ycc, ok := got.(*image.YCbCr)
	if m, isNYCbCrA := got.(*image.NYCbCrA); isNYCbCrA {
		ycc, ok = &m.YCbCr, true
	}
	if !ok {
		t.Errorf("vp8 returned %T", got)
		return
	}
	if err := imagetest.CompareYCbCr(ycc, want); err != nil {
		t.Errorf("vp8 planes against dwebp: %v", err)
	}
}

// TestVP8DecodeReference decodes cwebp's lossy output for every corpus
// image and every setting of vp8ReferenceOptions with the VP8 decoder, and
// requires dwebp's Y, U and V planes exactly.
func TestVP8DecodeReference(t *testing.T) {
	for _, opts := range vp8ReferenceOptions {
		t.Run(strings.Join(opts, ""), func(t *testing.T) {
			for _, c := range imagetest.Corpus() {
				t.Run(c.Name, func(t *testing.T) {
					data := cwebpEncode(t, c.Image, opts...)
					b := c.Image.Bounds()
					checkVP8Planes(t, data, dwebpDecodeYUV(t, data, b.Dx(), b.Dy()))
				})
			}
		})
	}
}

// vp8File wraps a VP8 key frame in a simple-format WebP file, RFC 9649,
// Section 2.5.
func vp8File(tb testing.TB, frame []byte) []byte {
	tb.Helper()
	var file bytes.Buffer
	chunk := riff.Chunk{ID: riff.FourCC{'V', 'P', '8', ' '}, Data: [][]byte{frame}}
	if err := riff.WriteForm(&file, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{chunk}); err != nil {
		tb.Fatal(err)
	}
	return file.Bytes()
}

// TestVP8DecodeFrames decodes the frames under internal/vp8/testdata/frames
// with dwebp and the VP8 decoder. They are written for testing, with every
// number of token partitions, segmentation with and without a segment map,
// loop filter deltas, quantizer deltas, probability updates, skipped
// macroblocks and every prediction mode at every position, which cwebp
// output does not all reach. Each must decode to dwebp's planes, except
// where dwebp departs from the reference decoder of RFC 6386: there dwebp
// decodes name.vp8 as the VP8 decoder decodes name.libwebp.vp8, which
// spells out dwebp's reading, and the decoder keeps to the reference
// decoder.
func TestVP8DecodeFrames(t *testing.T) {
	dir := filepath.Join("..", "vp8", "testdata", "frames")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasSuffix(name, ".libwebp.vp8") {
			continue
		}
		t.Run(strings.TrimSuffix(name, ".vp8"), func(t *testing.T) {
			frame := read(name)
			cfg, err := vp8.DecodeConfig(frame)
			if err != nil {
				t.Fatal(err)
			}
			data := vp8File(t, frame)
			ref := dwebpDecodeYUV(t, data, cfg.Width, cfg.Height)
			alt := strings.TrimSuffix(name, ".vp8") + ".libwebp.vp8"
			if _, err := os.Stat(filepath.Join(dir, alt)); err != nil {
				checkVP8Planes(t, data, ref)
				return
			}
			checkVP8Planes(t, vp8File(t, read(alt)), ref)
			got, err := vp8.Decode(frame)
			if err != nil {
				t.Fatal(err)
			}
			if imagetest.CompareYCbCr(got, ref) == nil {
				t.Errorf("dwebp decodes %s as the reference decoder does; the departure it is kept for is gone", name)
			}
		})
	}
}

// TestVP8DecodeMalformed feeds truncated and corrupted cwebp lossy frames
// to the VP8 decoder, which must not panic or hang. A truncated frame must
// return io.ErrUnexpectedEOF or a FormatError, unless it lacks only bytes
// that the decoder does not read, and then it must decode as the whole
// frame does.
func TestVP8DecodeMalformed(t *testing.T) {
	var srcs []image.Image
	for _, c := range imagetest.Corpus() {
		switch c.Name {
		case "photo-rgba", "illustration-nrgba":
			srcs = append(srcs, c.Image)
		}
	}
	for i, opts := range [][]string{{"-q", "75"}, {"-q", "20", "-m", "0", "-nostrong"}, {"-q", "95", "-m", "6", "-segments", "1"}} {
		t.Run(strings.Join(opts, ""), func(t *testing.T) {
			payload, err := chunkPayload(cwebpEncode(t, srcs[i%len(srcs)], opts...), "VP8 ")
			if err != nil {
				t.Fatal(err)
			}
			whole, err := vp8.Decode(payload)
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range imagetest.Truncations(payload) {
				m, err := decodeVP8Safely(v)
				var fe vp8.FormatError
				switch {
				case err == nil:
					if err := imagetest.CompareYCbCr(m.(*image.YCbCr), whole); err != nil {
						t.Errorf("truncation %d (%d of %d bytes) decoded: %v", i, len(v), len(payload), err)
					}
				case !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &fe):
					t.Errorf("truncation %d (%d of %d bytes): %v", i, len(v), len(payload), err)
				}
			}
			for i, v := range imagetest.Mutations(payload, 1, 300) {
				if _, err := decodeVP8Safely(v); isFault(err) {
					t.Errorf("mutation %d: %v", i, err)
				}
			}
		})
	}
}

// decodeVP8Safely runs vp8.Decode on a bare frame under decodeSafely.
func decodeVP8Safely(frame []byte) (image.Image, error) {
	return decodeSafely(decoder{name: "vp8-frame", decode: func(r io.Reader) (image.Image, error) {
		data, err := readAll(r)
		if err != nil {
			return nil, err
		}
		m, err := vp8.Decode(data)
		if err != nil {
			return nil, err
		}
		return m, nil
	}}, frame)
}

// BenchmarkVP8Decode compares the lossy decoders by time and allocations,
// as BenchmarkWebPDecode does at cwebp's default quality, at a low and a
// high quality and with the simple filter. Each decoder is given the whole
// file in memory.
func BenchmarkVP8Decode(b *testing.B) {
	for _, c := range benchCorpus() {
		for _, mode := range []struct {
			name string
			args []string
		}{
			{"q30", []string{"-q", "30"}},
			{"q95", []string{"-q", "95"}},
			{"q75-simple", []string{"-q", "75", "-nostrong"}},
		} {
			data := cwebpEncode(b, c.Image, mode.args...)
			for _, dec := range lossyDecoders {
				b.Run(fmt.Sprintf("%s/%s/%s", dec.name, mode.name, c.Name), func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if _, err := dec.decode(bytes.NewReader(data)); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}
