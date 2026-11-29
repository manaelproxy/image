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
	"io"
	"os/exec"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8l"
)

// chunkPayload returns the payload of the first chunk of a WebP file with
// the given FourCC, RFC 9649, Sections 2.3 and 2.4, searching inside
// neither 'ANMF' nor any other chunk. A chunk that runs past the end of a
// truncated file is returned as far as it goes, so that the decoder sees
// the truncation.
func chunkPayload(data []byte, fourCC string) ([]byte, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return nil, errors.New("not a RIFF WEBP file")
	}
	p := data[12:]
	for len(p) >= 8 {
		id, n := string(p[:4]), binary.LittleEndian.Uint32(p[4:])
		p = p[8:]
		size := int(min(uint64(n), uint64(len(p))))
		if id == fourCC {
			return p[:size], nil
		}
		p = p[min(len(p), size+size&1):]
	}
	return nil, fmt.Errorf("no %q chunk", fourCC)
}

// vp8lPayload returns the payload of the first 'VP8L' chunk of a WebP
// file, as chunkPayload does.
func vp8lPayload(data []byte) ([]byte, error) {
	return chunkPayload(data, "VP8L")
}

// vp8lDecoder decodes the 'VP8L' chunk of a lossless WebP file with
// internal/vp8l, as webp.Decode does, but without its container checks.
var vp8lDecoder = decoder{name: "vp8l", decode: func(r io.Reader) (image.Image, error) {
	data, err := readAll(r)
	if err != nil {
		return nil, err
	}
	payload, err := vp8lPayload(data)
	if err != nil {
		return nil, err
	}
	m, err := vp8l.Decode(payload)
	if err != nil {
		return nil, err
	}
	return m, nil
}}

// readAll reads r to its end into a buffer of the size that r reports,
// if it does, as a bytes.Reader does, so that a benchmark does not count
// the growth of the buffer against the decoder.
func readAll(r io.Reader) ([]byte, error) {
	l, ok := r.(interface{ Len() int })
	if !ok {
		return io.ReadAll(r)
	}
	data := make([]byte, l.Len())
	_, err := io.ReadFull(r, data)
	return data, err
}

// losslessDecoders are the Go decoders checked against dwebp on lossless
// files: webpDecoders and the VP8L decoder of internal/vp8l.
var losslessDecoders = append(webpDecoders[:len(webpDecoders):len(webpDecoders)], vp8lDecoder)

// vp8lReferenceOptions are the cwebp settings whose lossless output the
// decoders must match dwebp on: the presets -z 0 to 9 cover the choices
// of transforms, color cache, prefix code groups and backward references
// that cwebp makes, and -exact keeps the colour under alpha 0, which
// cwebp otherwise replaces.
var vp8lReferenceOptions = [][]string{
	{"-lossless", "-z", "0"},
	{"-lossless", "-z", "3"},
	{"-lossless", "-z", "6", "-exact"},
	{"-lossless", "-z", "9", "-exact"},
	{"-lossless", "-m", "0", "-q", "0"},
	{"-lossless", "-m", "6", "-q", "100", "-exact"},
	{"-near_lossless", "60"},
}

// TestVP8LDecodeReference decodes cwebp's lossless output for every
// corpus image with each Go decoder and requires dwebp's pixels exactly,
// including the colour under alpha 0.
func TestVP8LDecodeReference(t *testing.T) {
	for _, opts := range vp8lReferenceOptions {
		t.Run(strings.Join(opts, ""), func(t *testing.T) {
			for _, c := range imagetest.Corpus() {
				t.Run(c.Name, func(t *testing.T) {
					data := cwebpEncode(t, c.Image, opts...)
					ref := dwebpDecode(t, data)
					for _, dec := range losslessDecoders {
						got, err := decodeSafely(dec, data)
						if err != nil {
							t.Errorf("%s: %v", dec.name, err)
							continue
						}
						if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
							t.Errorf("%s against dwebp: %v %v", dec.name, d, err)
						}
					}
				})
			}
		})
	}
}

// TestVP8LDecodeMalformed feeds truncated and corrupted cwebp lossless
// files, from presets that use different parts of the format, to the VP8L
// decoder, which must not panic or hang, and must report a truncation
// that cuts into the bitstream as io.ErrUnexpectedEOF or a FormatError.
func TestVP8LDecodeMalformed(t *testing.T) {
	var src, alpha image.Image
	for _, c := range imagetest.Corpus() {
		switch c.Name {
		case "illustration-nrgba":
			src = c.Image
		case "alpha-ramp":
			alpha = c.Image
		}
	}
	for _, in := range []struct {
		name string
		m    image.Image
		opts []string
	}{
		{"z0", src, []string{"-lossless", "-z", "0"}},
		{"z9", src, []string{"-lossless", "-z", "9"}},
		{"alpha-z6", alpha, []string{"-lossless", "-z", "6", "-exact"}},
	} {
		t.Run(in.name, func(t *testing.T) {
			data := cwebpEncode(t, in.m, in.opts...)
			payload, err := vp8lPayload(data)
			if err != nil {
				t.Fatal(err)
			}
			for i, v := range imagetest.Truncations(payload) {
				_, err := decodeVP8LSafely(v)
				var fe vp8l.FormatError
				if !errors.Is(err, io.ErrUnexpectedEOF) && !errors.As(err, &fe) {
					t.Errorf("truncation %d (%d of %d bytes): %v", i, len(v), len(payload), err)
				}
			}
			for i, v := range imagetest.Mutations(payload, 1, 300) {
				if _, err := decodeVP8LSafely(v); isFault(err) {
					t.Errorf("mutation %d: %v", i, err)
				}
			}
		})
	}
}

// decodeVP8LSafely runs vp8l.Decode on a bare bitstream under
// decodeSafely.
func decodeVP8LSafely(payload []byte) (image.Image, error) {
	return decodeSafely(decoder{name: "vp8l-bitstream", decode: func(r io.Reader) (image.Image, error) {
		data, err := readAll(r)
		if err != nil {
			return nil, err
		}
		m, err := vp8l.Decode(data)
		if err != nil {
			return nil, err
		}
		return m, nil
	}}, payload)
}

// BenchmarkVP8LDecode compares the lossless decoders by time and
// allocations, as BenchmarkWebPDecode does for cwebp's default lossless
// settings, on the fastest and the most thorough of cwebp's presets, which
// differ the most in the transforms, color caches and prefix code groups
// they use. Each decoder is given the whole file in memory.
func BenchmarkVP8LDecode(b *testing.B) {
	for _, c := range benchCorpus() {
		for _, mode := range []struct {
			name string
			args []string
		}{
			{"z0", []string{"-lossless", "-z", "0"}},
			{"z9", []string{"-lossless", "-z", "9", "-exact"}},
		} {
			data := cwebpEncode(b, c.Image, mode.args...)
			for _, dec := range losslessDecoders {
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

// TestVP8LSimpleCodeOrder decodes, with dwebp and the VP8L decoder, a
// hand-built bitstream whose simple code length code (RFC 9649, Section
// 3.7.2.1.1) sends its larger symbol first. The section sets the code
// lengths of both symbols to 1 and the code is then built from the
// lengths, so the smaller symbol has the code 0 whatever the order in
// which they are sent. golang.org/x/image/vp8l assigns the codes in the
// order sent instead, so it is not checked here.
func TestVP8LSimpleCodeOrder(t *testing.T) {
	bw := &bitWriter{}
	// RFC 9649, Section 3.4: a 4 × 1 image, its size stored minus one.
	bw.write(0x2f, 8)
	bw.write(3, 14)
	bw.write(0, 14)
	bw.write(0, 1)
	bw.write(0, 3)
	bw.write(0, 1) // No transform.
	bw.write(0, 1) // No color cache.
	bw.write(0, 1) // No meta prefix codes.
	// Green: two symbols, 0x80 sent before 0x40.
	bw.write(1, 1)
	bw.write(1, 1)
	bw.write(1, 1)
	bw.write(0x80, 8)
	bw.write(0x40, 8)
	// Red, blue, alpha and distance: one symbol each, 0x00, 0x00, 0xff
	// and 0.
	for _, s := range []uint32{0, 0, 0xff, 0} {
		bw.write(1, 1)
		bw.write(0, 1)
		bw.write(1, 1)
		bw.write(s, 8)
	}
	for _, b := range []uint32{1, 0, 0, 1} {
		bw.write(b, 1)
	}
	var file bytes.Buffer
	chunk := riff.Chunk{ID: riff.FourCC{'V', 'P', '8', 'L'}, Data: [][]byte{bw.b}}
	if err := riff.WriteForm(&file, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{chunk}); err != nil {
		t.Fatal(err)
	}
	ref := dwebpDecode(t, file.Bytes())
	want := image.NewNRGBA(image.Rect(0, 0, 4, 1))
	for x, g := range []uint8{0x80, 0x40, 0x40, 0x80} {
		want.Pix[4*x+1], want.Pix[4*x+3] = g, 0xff
	}
	if d, err := imagetest.Compare(ref, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Errorf("dwebp: %v %v", d, err)
	}
	got, err := decodeSafely(vp8lDecoder, file.Bytes())
	if err != nil {
		t.Fatalf("vp8l: %v", err)
	}
	if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Errorf("vp8l against dwebp: %v %v", d, err)
	}
}

// writeSimpleCode writes a simple code length code, RFC 9649, Section
// 3.7.2.1.1, of the 8-bit symbols syms, one or two.
func (w *bitWriter) writeSimpleCode(syms ...uint8) {
	w.write(1, 1)
	w.write(uint32(len(syms)-1), 1)
	w.write(1, 1) // is_first_8bits
	for _, s := range syms {
		w.write(uint32(s), 8)
	}
}

// writePairCode writes a normal prefix code, RFC 9649, Section 3.7.2.1.2,
// over an alphabet of n symbols in which only a and b, a < b, have the
// code length 1, so that a has the code 0 and b the code 1. The code
// lengths are coded with a code-length code in which lengths 0 and 1 each
// have a 1-bit code, 0 and 1.
func (w *bitWriter) writePairCode(n, a, b int) {
	w.write(0, 1)
	// Lengths 17, 18, 0 and 1, the first four of codeLengthCodeOrder.
	w.write(0, 4)
	for _, l := range []uint32{0, 0, 1, 1} {
		w.write(l, 3)
	}
	w.write(0, 1) // max_symbol is the alphabet size.
	for s := range n {
		if s == a || s == b {
			w.write(1, 1)
		} else {
			w.write(0, 1)
		}
	}
}

// vp8lFile wraps a VP8L bitstream in a RIFF WebP file, RFC 9649, Section
// 2.
func vp8lFile(tb testing.TB, payload []byte) []byte {
	tb.Helper()
	var file bytes.Buffer
	chunk := riff.Chunk{ID: riff.FourCC{'V', 'P', '8', 'L'}, Data: [][]byte{payload}}
	if err := riff.WriteForm(&file, riff.FourCC{'W', 'E', 'B', 'P'}, []riff.Chunk{chunk}); err != nil {
		tb.Fatal(err)
	}
	return file.Bytes()
}

// dwebpRejects reports whether dwebp fails to decode data.
func dwebpRejects(tb testing.TB, data []byte) bool {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	cmd := exec.Command(dwebp.resolve(tb), "-quiet", "-o", "out.png", "--", "in.webp")
	cmd.Dir = dir
	return cmd.Run() != nil
}

// checkAgainstDwebp requires the VP8L decoder to decode data, a WebP file,
// to dwebp's pixels exactly.
func checkAgainstDwebp(t *testing.T, data []byte) {
	t.Helper()
	ref := dwebpDecode(t, data)
	got, err := decodeSafely(vp8lDecoder, data)
	if err != nil {
		t.Fatalf("vp8l: %v", err)
	}
	if d, err := imagetest.Compare(got, ref, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Errorf("vp8l against dwebp: %v %v", d, err)
	}
}

// TestVP8LPredictorModesPastTable decodes, with dwebp and the VP8L
// decoder, a hand-built 5 × 5 bitstream with the predictor transform whose
// blocks all take the mode given by one green value, RFC 9649, Section
// 3.5.1. The section defines modes 0 to 13 only, and the decoder follows
// dwebp for a green of 14 or more; the residuals vary in green, blue and
// alpha, so that the modes give different pixels.
func TestVP8LPredictorModesPastTable(t *testing.T) {
	greens := []int{0xff}
	for g := range 32 {
		greens = append(greens, g)
	}
	for _, g := range greens {
		t.Run(fmt.Sprintf("green%d", g), func(t *testing.T) {
			const size = 5
			bw := &bitWriter{}
			// Section 3.4: the header, sizes minus one.
			bw.write(0x2f, 8)
			bw.write(size-1, 14)
			bw.write(size-1, 14)
			bw.write(1, 1) // alpha_is_used
			bw.write(0, 3)
			// Section 3.5.1: the predictor transform with 4 × 4 blocks,
			// whose 2 × 2 predictor image codes every pixel in no bits.
			bw.write(1, 1)
			bw.write(0, 2)
			bw.write(0, 3)
			bw.write(0, 1) // No color cache.
			bw.writeSimpleCode(uint8(g))
			for range 4 {
				bw.writeSimpleCode(0)
			}
			bw.write(0, 1) // No further transform.
			// The residual image: no color cache or meta prefix codes,
			// green, blue and alpha of two values each, picked by one
			// bit each.
			bw.write(0, 1)
			bw.write(0, 1)
			bw.writeSimpleCode(0x10, 0x90)
			bw.writeSimpleCode(0x20)
			bw.writeSimpleCode(0x30, 0xb0)
			bw.writeSimpleCode(0x00, 0xc0)
			bw.writeSimpleCode(0)
			bits := uint32(0x5ca1ab1e)
			for range size * size {
				for range 3 {
					bits = bits*1664525 + 1013904223
					bw.write(bits>>31, 1)
				}
			}
			checkAgainstDwebp(t, vp8lFile(t, bw.b))
		})
	}
}

// TestVP8LSimpleCodePastAlphabet decodes, with dwebp and the VP8L decoder,
// hand-built 3 × 1 bitstreams whose distance code is a simple code length
// code with symbols past the 40 of its alphabet, which RFC 9649, Section
// 3.7.2.1.1, leaves undefined. dwebp ignores such a symbol and rejects a
// code with none left, and the decoder must agree, both when the distance
// code is unused and when a backward reference reads it.
func TestVP8LSimpleCodePastAlphabet(t *testing.T) {
	stream := func(syms []uint8, backRef bool) []byte {
		bw := &bitWriter{}
		bw.write(0x2f, 8)
		bw.write(2, 14)
		bw.write(0, 14)
		bw.write(1, 1)
		bw.write(0, 3)
		bw.write(0, 1) // No transform.
		bw.write(0, 1) // No color cache.
		bw.write(0, 1) // No meta prefix codes.
		// Green: the literal 0x10, code 0, and the length prefix symbol
		// 1, code 1, which is a length of 2 with no extra bits (Section
		// 3.7.2.2.1, Table 3: 256 literals before the length codes).
		bw.writePairCode(256+24, 0x10, 256+1)
		bw.writeSimpleCode(0x20)
		bw.writeSimpleCode(0x30)
		bw.writeSimpleCode(0x40)
		bw.writeSimpleCode(syms...)
		bw.write(0, 1)
		if backRef {
			// A copy of 2 pixels; distance symbol 1, a single leaf if
			// the other symbol is ignored, takes no bits and is the
			// left neighbour (Section 3.6.2.2.1).
			bw.write(1, 1)
		} else {
			bw.write(0, 1)
			bw.write(0, 1)
		}
		return vp8lFile(t, bw.b)
	}
	for _, tc := range []struct {
		syms    []uint8
		backRef bool
	}{
		{[]uint8{0, 200}, false},
		{[]uint8{5, 40}, false},
		{[]uint8{40, 5}, false},
		{[]uint8{1, 200}, true},
		{[]uint8{1, 40}, true},
		{[]uint8{41, 1}, true},
	} {
		t.Run(fmt.Sprintf("%v-backref-%t", tc.syms, tc.backRef), func(t *testing.T) {
			checkAgainstDwebp(t, stream(tc.syms, tc.backRef))
		})
	}
	for _, syms := range [][]uint8{{40}, {40, 255}, {200, 200}} {
		t.Run(fmt.Sprintf("%v-rejected", syms), func(t *testing.T) {
			data := stream(syms, false)
			if !dwebpRejects(t, data) {
				t.Fatal("dwebp accepted the stream")
			}
			_, err := decodeSafely(vp8lDecoder, data)
			var fe vp8l.FormatError
			if !errors.As(err, &fe) {
				t.Errorf("vp8l: %v, want a FormatError", err)
			}
		})
	}
}
