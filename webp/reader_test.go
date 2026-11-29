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
	"io"
	"runtime"
	"testing"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

// chunk is a RIFF chunk of a test file.
type chunk struct {
	id   string
	data []byte
}

// riffFile returns a RIFF/WEBP file of the chunks, each padded to an even
// size, RFC 9649, Sections 2.3 and 2.4.
func riffFile(chunks ...chunk) []byte {
	var body []byte
	for _, c := range chunks {
		body = append(body, c.id...)
		body = binary.LittleEndian.AppendUint32(body, uint32(len(c.data)))
		body = append(body, c.data...)
		if len(c.data)%2 != 0 {
			body = append(body, 0)
		}
	}
	return cat([]byte("RIFF"), le32(uint32(4+len(body))), []byte("WEBP"), body)
}

// chunksOf returns the chunks of a RIFF/WEBP file written by riffFile or
// Encode.
func chunksOf(t testing.TB, data []byte) []chunk {
	t.Helper()
	var cs []chunk
	for b := data[riffHeaderSize:]; len(b) > 0; {
		n := int(binary.LittleEndian.Uint32(b[4:]))
		cs = append(cs, chunk{string(b[:4]), b[chunkHeaderSize:][:n]})
		b = b[chunkHeaderSize+n+n%2:]
	}
	return cs
}

// vp8xChunk returns a 'VP8X' chunk with the flags and canvas size, RFC
// 9649, Section 2.7, Figure 7.
func vp8xChunk(flags byte, width, height int) chunk {
	b := make([]byte, vp8xPayloadSize)
	b[0] = flags
	putUint24(b[4:], uint32(width-1))
	putUint24(b[7:], uint32(height-1))
	return chunk{"VP8X", b}
}

// testBitstreams holds the chunks of a 30 × 20 image encoded each way.
type testBitstreams struct {
	vp8, vp8l, alph chunk
}

func newTestBitstreams(t *testing.T) testBitstreams {
	t.Helper()
	var bs testBitstreams
	bs.vp8 = chunksOf(t, encode(t, gradient(30, 20, 0xff), nil))[0]
	bs.vp8l = chunksOf(t, encode(t, gradient(30, 20, 0x80), &Options{Lossless: true}))[0]
	lossyAlpha := chunksOf(t, encode(t, gradient(30, 20, 0x80), nil))
	bs.alph = lossyAlpha[1]
	if bs.vp8.id != "VP8 " || bs.vp8l.id != "VP8L" || bs.alph.id != "ALPH" {
		t.Fatalf("unexpected chunks %q, %q, %q", bs.vp8.id, bs.vp8l.id, bs.alph.id)
	}
	return bs
}

// TestDecodeContainer decodes files in each layout RFC 9649 allows for a
// still image, including chunks that the decoder skips, and checks the
// image type that Decode and DecodeConfig report. The Alpha flag of
// 'VP8X' is a hint: the 'ALPH' chunk decides whether a lossy image has
// alpha, and one beside a 'VP8L' bitstream is ignored.
func TestDecodeContainer(t *testing.T) {
	bs := newTestBitstreams(t)
	const alpha = vp8xAlphaFlag
	const iccAndMetadata = 0x20 | 0x08 | 0x04 // ICC profile, EXIF and XMP flags.
	odd := chunk{"ICCP", []byte{1, 2, 3}}
	for _, tc := range []struct {
		name string
		data []byte
		want image.Image
	}{
		{"simple-lossy", riffFile(bs.vp8), &image.YCbCr{}},
		{"simple-lossless", riffFile(bs.vp8l), &image.NRGBA{}},
		{"extended-lossy", riffFile(vp8xChunk(0, 30, 20), bs.vp8), &image.YCbCr{}},
		{"extended-alpha", riffFile(vp8xChunk(alpha, 30, 20), bs.alph, bs.vp8), &image.NYCbCrA{}},
		{"extended-lossless", riffFile(vp8xChunk(alpha, 30, 20), bs.vp8l), &image.NRGBA{}},
		{"alpha-flag-without-alph", riffFile(vp8xChunk(alpha, 30, 20), bs.vp8), &image.YCbCr{}},
		{"alph-without-alpha-flag", riffFile(vp8xChunk(0, 30, 20), bs.alph, bs.vp8), &image.NYCbCrA{}},
		{"alph-with-vp8l", riffFile(vp8xChunk(alpha, 30, 20), bs.alph, bs.vp8l), &image.NRGBA{}},
		{"skipped-chunks", riffFile(
			vp8xChunk(alpha|iccAndMetadata, 30, 20), odd, chunk{"ABCD", []byte{9}},
			bs.alph, bs.vp8, chunk{"EXIF", []byte("exif")}, chunk{"XMP ", []byte("xmp")},
		), &image.NYCbCrA{}},
		{"trailing-data", append(riffFile(bs.vp8l), "trailing"...), &image.NRGBA{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := decodeBoth(t, tc.data)
			if gt, wt := typeName(got), typeName(tc.want); gt != wt {
				t.Errorf("decoded to %s, want %s", gt, wt)
			}
			if got.Bounds() != image.Rect(0, 0, 30, 20) {
				t.Errorf("bounds %v, want 30x20", got.Bounds())
			}
		})
	}
}

func typeName(m image.Image) string {
	switch m.(type) {
	case *image.YCbCr:
		return "*image.YCbCr"
	case *image.NYCbCrA:
		return "*image.NYCbCrA"
	case *image.NRGBA:
		return "*image.NRGBA"
	}
	return "other"
}

// TestDecodeInvalid checks the error that Decode and DecodeConfig return
// for files that break RFC 9649 or exceed the package's limits.
func TestDecodeInvalid(t *testing.T) {
	bs := newTestBitstreams(t)
	withRIFFSize := func(data []byte, size uint32) []byte {
		data = bytes.Clone(data)
		binary.LittleEndian.PutUint32(data[4:], size)
		return data
	}
	patched := func(c chunk, f func(b []byte)) chunk {
		c.data = bytes.Clone(c.data)
		f(c.data)
		return c
	}
	alphWith := func(header byte, n int) chunk {
		return chunk{"ALPH", append([]byte{header}, make([]byte, n)...)}
	}
	const alpha = vp8xAlphaFlag

	var formatError FormatError
	var unsupported UnsupportedError
	for _, tc := range []struct {
		name string
		data []byte
		// want is a pointer to the type of error wanted.
		want any
	}{
		{"not-riff", append([]byte("RIFX"), riffFile(bs.vp8)[4:]...), &formatError},
		{"not-webp", append(riffFile(bs.vp8)[:8], append([]byte("WAVE"), riffFile(bs.vp8)[12:]...)...), &formatError},
		{"riff-size-too-small", withRIFFSize(riffFile(bs.vp8), 3), &formatError},
		{"riff-size-too-large", withRIFFSize(riffFile(bs.vp8), maxRIFFSize+1), &formatError},
		{"riff-size-ends-in-chunk-header", withRIFFSize(riffFile(bs.vp8), 8), &formatError},
		{"chunk-beyond-riff-size", withRIFFSize(riffFile(bs.vp8), 4+8+10), &formatError},
		{"no-chunks", riffFile(), &formatError},
		{"first-chunk-alph", riffFile(bs.alph, bs.vp8), &formatError},
		{"vp8x-wrong-size", riffFile(chunk{"VP8X", make([]byte, 9)}, bs.vp8), &formatError},
		{"vp8x-without-bitstream", riffFile(vp8xChunk(0, 30, 20)), &formatError},
		{"vp8x-unknown-only", riffFile(vp8xChunk(0, 30, 20), chunk{"ABCD", nil}), &formatError},
		{"animation", riffFile(vp8xChunk(vp8xAnimationFlag, 30, 20), chunk{"ANIM", make([]byte, 6)}), &unsupported},
		{"canvas-too-wide", riffFile(vp8xChunk(0, maxDimension+1, 20), bs.vp8), &unsupported},
		{"canvas-too-tall", riffFile(vp8xChunk(0, 30, 1<<24), bs.vp8), &unsupported},
		{"vp8l-too-wide", riffFile(chunk{"VP8L", solidVP8L(maxDimension+1, 1, color.NRGBA{A: 0xff})}), &unsupported},
		{"canvas-mismatch-vp8", riffFile(vp8xChunk(0, 31, 20), bs.vp8), &formatError},
		{"canvas-mismatch-vp8l", riffFile(vp8xChunk(0, 30, 21), bs.vp8l), &formatError},
		{"two-alph", riffFile(vp8xChunk(alpha, 30, 20), bs.alph, bs.alph, bs.vp8), &formatError},
		{"empty-alph", riffFile(vp8xChunk(alpha, 30, 20), chunk{"ALPH", nil}, bs.vp8), &formatError},
		{"alph-compression-2", riffFile(vp8xChunk(alpha, 30, 20), alphWith(2, 600), bs.vp8), &formatError},
		{"alph-compression-3", riffFile(vp8xChunk(alpha, 30, 20), alphWith(3, 600), bs.vp8), &formatError},
		{"raw-alph-too-short", riffFile(vp8xChunk(alpha, 30, 20), alphWith(0, 599), bs.vp8), &formatError},
		{"raw-alph-too-long", riffFile(vp8xChunk(alpha, 30, 20), alphWith(0, 601), bs.vp8), &formatError},
		{"alph-preprocessing-2", riffFile(vp8xChunk(alpha, 30, 20), alphWith(2<<4, 600), bs.vp8), &formatError},
		{"alph-preprocessing-3", riffFile(vp8xChunk(alpha, 30, 20), alphWith(3<<4|1, 600), bs.vp8), &formatError},
		{"alph-data", riffFile(vp8xChunk(alpha, 30, 20), chunk{"ALPH", bytes.Repeat([]byte{0xff}, 64)}, bs.vp8), &formatError},
		{"vp8-shorter-than-header", riffFile(chunk{"VP8 ", bs.vp8.data[:9]}), &formatError},
		{"vp8-inter-frame", riffFile(patched(bs.vp8, func(b []byte) { b[0] |= 1 })), &formatError},
		{"vp8-no-start-code", riffFile(patched(bs.vp8, func(b []byte) { b[3] = 0 })), &formatError},
		{"vp8-reserved-version", riffFile(patched(bs.vp8, func(b []byte) { b[0] = b[0]&^0x0e | 4<<1 })), &formatError},
		{"vp8-not-shown", riffFile(patched(bs.vp8, func(b []byte) { b[0] &^= 0x10 })), &formatError},
		{"vp8-zero-width", riffFile(patched(bs.vp8, func(b []byte) { b[6], b[7] = 0, 0 })), &formatError},
		{"vp8l-shorter-than-header", riffFile(chunk{"VP8L", bs.vp8l.data[:4]}), &formatError},
		{"vp8l-signature", riffFile(patched(bs.vp8l, func(b []byte) { b[0] = 0x2e })), &formatError},
		{"vp8l-version", riffFile(patched(bs.vp8l, func(b []byte) { b[4] |= 0x20 })), &formatError},
		{"vp8-bitstream", riffFile(chunk{"VP8 ", append(bytes.Clone(bs.vp8.data[:vp8HeaderSize]), bytes.Repeat([]byte{0xff}, 64)...)}), &formatError},
		{"vp8l-bitstream", riffFile(chunk{"VP8L", append(bytes.Clone(bs.vp8l.data[:vp8lHeaderSize]), bytes.Repeat([]byte{0xff}, 64)...)}), &formatError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decode(bytes.NewReader(tc.data))
			if !errors.As(err, tc.want) {
				t.Errorf("Decode error = %v (%T), want %T", err, err, tc.want)
			}
			// DecodeConfig stops at the bitstream header, so it sees
			// no error in the bitstream or the 'ALPH' data itself.
			switch tc.name {
			case "vp8-bitstream", "vp8l-bitstream", "alph-data":
				return
			}
			_, err = DecodeConfig(bytes.NewReader(tc.data))
			if !errors.As(err, tc.want) {
				t.Errorf("DecodeConfig error = %v (%T), want %T", err, err, tc.want)
			}
		})
	}
}

// TestBitstreamError checks the errors that Decode returns for those of
// the bitstream and 'ALPH' decoders. A chunk that scan has read whole is
// malformed, not truncated, if its data ends before the image does.
func TestBitstreamError(t *testing.T) {
	var formatError FormatError
	var unsupported UnsupportedError
	for _, tc := range []struct {
		err  error
		want any
		msg  string
	}{
		{vp8.FormatError("x"), &formatError, "webp: invalid format: VP8 bitstream: x"},
		{vp8l.FormatError("x"), &formatError, "webp: invalid format: VP8 bitstream: x"},
		{alph.FormatError("x"), &formatError, "webp: invalid format: VP8 bitstream: x"},
		{vp8l.UnsupportedError("x"), &unsupported, "webp: unsupported feature: VP8 bitstream: x"},
		{io.ErrUnexpectedEOF, &formatError, "webp: invalid format: VP8 bitstream: data ends before the image does"},
		{errors.New("x"), &formatError, "webp: invalid format: VP8 bitstream: x"},
	} {
		err := bitstreamError("VP8 bitstream", tc.err)
		if !errors.As(err, tc.want) || err.Error() != tc.msg {
			t.Errorf("bitstreamError(%T %v) = %v (%T), want %q", tc.err, tc.err, err, err, tc.msg)
		}
	}
}

// TestDecodeErrorMessages checks the prefixes of the error types, which
// follow image/png.
func TestDecodeErrorMessages(t *testing.T) {
	if got, want := FormatError("x").Error(), "webp: invalid format: x"; got != want {
		t.Errorf("FormatError = %q, want %q", got, want)
	}
	if got, want := UnsupportedError("x").Error(), "webp: unsupported feature: x"; got != want {
		t.Errorf("UnsupportedError = %q, want %q", got, want)
	}
}

// TestDecodeAllocation checks that sizes in the headers of a small file
// do not set the size of an allocation before the data they describe has
// been read: a largest canvas with a raw 'ALPH' chunk that claims its
// 268 MB of values, and a 'VP8L' chunk that claims 4 GB, each followed by
// a few bytes.
func TestDecodeAllocation(t *testing.T) {
	const side = maxDimension
	raw := cat(
		[]byte("RIFF"), le32(maxRIFFSize), []byte("WEBP"),
		[]byte("VP8X"), le32(vp8xPayloadSize), vp8xChunk(vp8xAlphaFlag, side, side).data,
		[]byte("ALPH"), le32(side*side+1), []byte{alphaCompressionNone}, make([]byte, 64),
	)
	vp8l := cat(
		[]byte("RIFF"), le32(maxRIFFSize), []byte("WEBP"),
		[]byte("VP8L"), le32(maxRIFFSize-12), solidVP8L(side, side, color.NRGBA{A: 0xff}),
	)
	for name, data := range map[string][]byte{"raw-alph": raw, "vp8l": vp8l} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := Decode(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != io.ErrUnexpectedEOF {
				t.Errorf("Decode error = %v, want io.ErrUnexpectedEOF", err)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
				t.Errorf("Decode allocated %d bytes for a %d-byte file", n, len(data))
			}
		})
	}
}

// TestDecodeConfigLargestImage checks the check that the package
// documentation asks a server to make before Decode: files of a few dozen
// bytes that declare the largest image, which Decode would take a
// gigabyte to hold, report its size through DecodeConfig without
// allocating for it.
func TestDecodeConfigLargestImage(t *testing.T) {
	const side = maxDimension
	vp8 := cat(
		[]byte{0x10, 0x00, 0x00, 0x9d, 0x01, 0x2a},
		binary.LittleEndian.AppendUint16(nil, side),
		binary.LittleEndian.AppendUint16(nil, side),
		make([]byte, 16),
	)
	for name, tc := range map[string]struct {
		data  []byte
		model color.Model
	}{
		"vp8":  {riffFile(chunk{"VP8 ", vp8}), color.YCbCrModel},
		"vp8l": {riffFile(chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}), color.NRGBAModel},
		"vp8x": {riffFile(vp8xChunk(0, side, side), chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}), color.NRGBAModel},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeConfig(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("DecodeConfig of %d bytes: %v", len(tc.data), err)
			}
			if c.Width != side || c.Height != side || c.ColorModel != tc.model {
				t.Errorf("DecodeConfig = %dx%d %v, want %dx%d %v", c.Width, c.Height, c.ColorModel, side, side, tc.model)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeConfig allocated %d bytes for a %d-byte file", n, len(tc.data))
			}
		})
	}
}
