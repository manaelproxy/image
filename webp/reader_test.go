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
	"time"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/imagetest"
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

// animChunk returns an 'ANIM' chunk, RFC 9649, Section 2.7.1.1, Figure 8.
func animChunk(background color.NRGBA, loopCount int) chunk {
	b := []byte{background.B, background.G, background.R, background.A}
	return chunk{"ANIM", binary.LittleEndian.AppendUint16(b, uint16(loopCount))}
}

// anmfChunk returns an 'ANMF' chunk for a frame of w × h pixels at (x,
// y), which are even, with the duration, the flags byte that holds B and
// D, and the chunks of its Frame Data, each padded, Figure 9.
func anmfChunk(x, y, w, h, ms int, flags byte, data ...chunk) chunk {
	b := make([]byte, anmfHeaderSize)
	putUint24(b[0:], uint32(x/2))
	putUint24(b[3:], uint32(y/2))
	putUint24(b[6:], uint32(w-1))
	putUint24(b[9:], uint32(h-1))
	putUint24(b[12:], uint32(ms))
	b[15] = flags
	// riffFile pads each chunk; its RIFF header is dropped.
	return chunk{"ANMF", append(b, riffFile(data...)[riffHeaderSize:]...)}
}

// frameChunks encodes m and returns the chunks of its image data: an
// 'ALPH' chunk for a lossy image with alpha, and the bitstream chunk.
func frameChunks(t testing.TB, m image.Image, lossless bool) []chunk {
	t.Helper()
	var o *Options
	if lossless {
		o = &Options{Lossless: true}
	}
	return stillChunks(t, m, o)
}

// stillChunks encodes m with Encode and o and returns the chunks of the
// file other than 'VP8X'.
func stillChunks(t testing.TB, m image.Image, o *Options) []chunk {
	t.Helper()
	var cs []chunk
	for _, c := range chunksOf(t, encode(t, m, o)) {
		if c.id != "VP8X" {
			cs = append(cs, c)
		}
	}
	return cs
}

// sequenceFile returns an animated file of s, with each frame coded by
// Encode as s asks.
func sequenceFile(t testing.TB, s *imagetest.Sequence, background color.NRGBA, loopCount int) []byte {
	t.Helper()
	cs := []chunk{vp8xChunk(vp8xAnimationFlag|vp8xAlphaFlag, s.Width, s.Height), animChunk(background, loopCount)}
	for _, f := range s.Frames {
		b := f.Image.Bounds()
		var flags byte
		if f.Overwrite {
			flags |= anmfBlendBit
		}
		if f.DisposeBackground {
			flags |= anmfDisposeBit
		}
		cs = append(cs, anmfChunk(b.Min.X, b.Min.Y, b.Dx(), b.Dy(), f.DurationMS, flags, frameChunks(t, f.Image, f.Lossless)...))
	}
	return riffFile(cs...)
}

// checkAllConfig checks that DecodeAllConfig of data reports the canvas,
// the number of frames and their pixels of a, which DecodeAll returned
// for data.
func checkAllConfig(t *testing.T, data []byte, a *Animation) {
	t.Helper()
	c, err := DecodeAllConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll succeeded, DecodeAllConfig failed: %v", err)
	}
	if want := allConfigOf(a); c != want {
		t.Errorf("DecodeAllConfig = %+v, want %+v", c, want)
	}
}

// allConfigOf returns the AnimationConfig that describes a.
func allConfigOf(a *Animation) AnimationConfig {
	c := AnimationConfig{Config: a.Config, Frames: len(a.Frames)}
	for _, f := range a.Frames {
		b := f.Image.Bounds()
		c.FramePixels += b.Dx() * b.Dy()
	}
	return c
}

// TestDecodeAllSequences decodes an animated file of each sequence and
// checks the animation's parameters, each frame against its source or,
// when lossy, against Decode of the same frame as a still image, and the
// canvases against the reference assembly. Decode and DecodeConfig reject
// the file.
func TestDecodeAllSequences(t *testing.T) {
	background := color.NRGBA{0x10, 0x20, 0x30, 0x80}
	for i, s := range imagetest.Sequences() {
		t.Run(s.Name, func(t *testing.T) {
			data := sequenceFile(t, &s, background, i)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if c := a.Config; c.Width != s.Width || c.Height != s.Height || c.ColorModel != color.NRGBAModel {
				t.Errorf("Config = %dx%d %v, want %dx%d color.NRGBAModel", c.Width, c.Height, c.ColorModel, s.Width, s.Height)
			}
			if a.Background != background || a.LoopCount != i {
				t.Errorf("Background %v, LoopCount %d, want %v, %d", a.Background, a.LoopCount, background, i)
			}
			if len(a.Frames) != len(s.Frames) {
				t.Fatalf("%d frames, want %d", len(a.Frames), len(s.Frames))
			}
			for j, f := range a.Frames {
				src := s.Frames[j]
				if f.Image.Bounds() != src.Image.Bounds() {
					t.Errorf("frame %d: bounds %v, want %v", j, f.Image.Bounds(), src.Image.Bounds())
				}
				wantBlend, wantDispose := BlendAlpha, DisposalNone
				if src.Overwrite {
					wantBlend = BlendOverwrite
				}
				if src.DisposeBackground {
					wantDispose = DisposalBackground
				}
				if f.Duration != time.Duration(src.DurationMS)*time.Millisecond || f.Blend != wantBlend || f.Dispose != wantDispose {
					t.Errorf("frame %d: %v, blend %d, dispose %d, want %d ms, %d, %d", j, f.Duration, f.Blend, f.Dispose, src.DurationMS, wantBlend, wantDispose)
				}
				if src.Lossless {
					if _, ok := f.Image.(*image.NRGBA); !ok {
						t.Errorf("frame %d: lossless frame decoded to %T", j, f.Image)
					}
					if d, err := imagetest.Compare(f.Image, src.Image, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
						t.Errorf("frame %d differs from the source: %v %v", j, d, err)
					}
					continue
				}
				still, err := Decode(bytes.NewReader(encode(t, src.Image, nil)))
				if err != nil {
					t.Fatal(err)
				}
				if typeName(f.Image) != typeName(still) {
					t.Errorf("frame %d: decoded to %s, as a still image to %s", j, typeName(f.Image), typeName(still))
				}
				if d, err := imagetest.Compare(f.Image, still, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("frame %d differs from the frame decoded as a still image: %v %v", j, d, err)
				}
			}
			checkCanvases(t, a)
			checkAllConfig(t, data, a)

			var unsupported UnsupportedError
			if _, err := Decode(bytes.NewReader(data)); !errors.As(err, &unsupported) {
				t.Errorf("Decode error = %v, want an UnsupportedError", err)
			}
			if _, err := DecodeConfig(bytes.NewReader(data)); !errors.As(err, &unsupported) {
				t.Errorf("DecodeConfig error = %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestDecodeAllStill checks that a still file decodes to one frame that
// covers the canvas and that Canvases reproduces exactly.
func TestDecodeAllStill(t *testing.T) {
	for name, o := range map[string]*Options{"lossy": nil, "lossless": {Lossless: true}} {
		for _, alpha := range []uint8{0xff, 0x80} {
			m := gradient(30, 20, alpha)
			data := encode(t, m, o)
			still := decodeBoth(t, data)
			a, err := DecodeAll(bytes.NewReader(data))
			if err != nil {
				t.Fatalf("%s, alpha %d: %v", name, alpha, err)
			}
			if a.Config.Width != 30 || a.Config.Height != 20 || len(a.Frames) != 1 || a.LoopCount != 1 || a.Background != (color.NRGBA{}) {
				t.Fatalf("%s, alpha %d: %+v", name, alpha, a)
			}
			f := a.Frames[0]
			if f.Blend != BlendOverwrite || f.Dispose != DisposalNone || f.Duration != 0 || f.Image.Bounds() != image.Rect(0, 0, 30, 20) {
				t.Errorf("%s, alpha %d: frame %+v", name, alpha, f)
			}
			if typeName(f.Image) != typeName(still) {
				t.Errorf("%s, alpha %d: decoded to %s, Decode to %s", name, alpha, typeName(f.Image), typeName(still))
			}
			checkAllConfig(t, data, a)
			if o != nil {
				if d, err := imagetest.Compare(collectCanvases(t, a)[0], m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("%s, alpha %d: canvas differs from the source: %v %v", name, alpha, d, err)
				}
			}
		}
	}
}

// anmfWithoutPadding returns an 'ANMF' chunk for a 30 × 20 frame whose
// Frame Data ends with an odd-sized chunk and whose Chunk Size does not
// count that chunk's padding byte, which riffFile then writes as the
// padding byte of the 'ANMF' chunk.
func anmfWithoutPadding(t *testing.T, bitstream chunk) chunk {
	t.Helper()
	c := anmfChunk(0, 0, 30, 20, 0, 0, bitstream, chunk{"ABCD", []byte{1}})
	if len(c.data)%2 != 0 {
		t.Fatal("ANMF payload is odd before its padding is dropped")
	}
	c.data = c.data[:len(c.data)-1]
	return c
}

// TestDecodeAllContainer decodes animated files in layouts that RFC 9649
// allows, with chunks that the decoder skips or ignores, and checks the
// fields it reads.
func TestDecodeAllContainer(t *testing.T) {
	bs := newTestBitstreams(t)
	const anim = vp8xAnimationFlag
	vp8x := vp8xChunk(anim, 64, 40)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	odd := chunk{"ABCD", []byte{1, 2, 3}}
	for _, tc := range []struct {
		name  string
		data  []byte
		check func(t *testing.T, a *Animation)
	}{
		{"chunks-skipped", riffFile(
			vp8x, chunk{"ICCP", []byte("icc")}, odd, animc,
			frame, odd, anmfChunk(2, 4, 30, 20, 0, 0, odd, bs.alph, odd, bs.vp8, odd),
			chunk{"EXIF", []byte("exif")}, chunk{"XMP ", []byte("xmp")}, odd,
		), func(t *testing.T, a *Animation) {
			if len(a.Frames) != 2 {
				t.Fatalf("%d frames, want 2", len(a.Frames))
			}
			if _, ok := a.Frames[1].Image.(*image.NYCbCrA); !ok {
				t.Errorf("lossy frame with ALPH decoded to %T", a.Frames[1].Image)
			}
		}},
		{"alph-with-vp8l", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph, bs.vp8l)), func(t *testing.T, a *Animation) {
			if _, ok := a.Frames[0].Image.(*image.NRGBA); !ok {
				t.Errorf("VP8L frame with ALPH decoded to %T", a.Frames[0].Image)
			}
		}},
		{"fields", riffFile(
			vp8xChunk(anim, 64, 40),
			chunk{"ANIM", []byte{0x11, 0x22, 0x33, 0x44, 0x34, 0x12, 0xee, 0xff}},
			anmfChunk(34, 20, 30, 20, 0xffffff, 0xfc|anmfBlendBit|anmfDisposeBit, bs.vp8),
			anmfChunk(0, 0, 30, 20, 1, 0xfc, bs.vp8),
		), func(t *testing.T, a *Animation) {
			if want := (color.NRGBA{0x33, 0x22, 0x11, 0x44}); a.Background != want || a.LoopCount != 0x1234 {
				t.Errorf("Background %v, LoopCount %#x, want %v, 0x1234", a.Background, a.LoopCount, want)
			}
			f := a.Frames[0]
			if f.Image.Bounds() != image.Rect(34, 20, 64, 40) || f.Duration != 0xffffff*time.Millisecond ||
				f.Blend != BlendOverwrite || f.Dispose != DisposalBackground {
				t.Errorf("frame 0: bounds %v, %v, blend %d, dispose %d", f.Image.Bounds(), f.Duration, f.Blend, f.Dispose)
			}
			f = a.Frames[1]
			if f.Duration != time.Millisecond || f.Blend != BlendAlpha || f.Dispose != DisposalNone {
				t.Errorf("frame 1: %v, blend %d, dispose %d", f.Duration, f.Blend, f.Dispose)
			}
		}},
		{"trailing-data", append(riffFile(vp8x, animc, frame), "trailing"...), nil},
		{"anmf-size-without-padding", riffFile(vp8x, animc, anmfWithoutPadding(t, bs.vp8l), frame), func(t *testing.T, a *Animation) {
			if len(a.Frames) != 2 {
				t.Fatalf("%d frames, want 2", len(a.Frames))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := DecodeAll(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatal(err)
			}
			if a.Config.Width != 64 || a.Config.Height != 40 {
				t.Errorf("canvas %dx%d, want 64x40", a.Config.Width, a.Config.Height)
			}
			if tc.check != nil {
				tc.check(t, a)
			}
			checkCanvases(t, a)
			checkAllConfig(t, tc.data, a)
		})
	}
}

// TestDecodeAllInvalid checks the error that DecodeAll returns for
// animated files that break RFC 9649 or exceed the package's limits, and
// that DecodeAllConfig returns the same error for those that the headers
// settle.
func TestDecodeAllInvalid(t *testing.T) {
	bs := newTestBitstreams(t)
	const anim = vp8xAnimationFlag
	vp8x := vp8xChunk(anim, 64, 40)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{A: 0xff})}
	huge := chunk{"VP8L", solidVP8L(maxDimension, maxDimension, color.NRGBA{A: 0xff})}
	manyFrames := []chunk{vp8xChunk(anim, 2, 2), animc}
	for range maxFrames + 1 {
		manyFrames = append(manyFrames, anmfChunk(0, 0, 2, 2, 0, 0, tiny))
	}
	withSize := func(c chunk, n int) []byte {
		// A file whose last chunk is c with its Chunk Size set to n.
		data := riffFile(vp8x, animc, c)
		binary.LittleEndian.PutUint32(data[len(data)-len(c.data)-len(c.data)%2-4:], uint32(n))
		return data
	}

	withRIFFSize := func(data []byte, delta int) []byte {
		// The file with its RIFF File Size changed by delta.
		binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8+delta))
		return data
	}

	// Only decoding a frame finds the error in these, so DecodeAllConfig
	// does not report it.
	inBitstream := map[string]bool{"frame-bitstream": true}

	var formatError FormatError
	var unsupported UnsupportedError
	for _, tc := range []struct {
		name string
		data []byte
		want any
	}{
		{"no-anim", riffFile(vp8x, frame), &formatError},
		{"anim-after-frame", riffFile(vp8x, frame, animc), &formatError},
		{"no-chunks-after-vp8x", riffFile(vp8x), &formatError},
		{"no-frames", riffFile(vp8x, animc), &formatError},
		{"no-frames-only-metadata", riffFile(vp8x, animc, chunk{"EXIF", []byte("exif")}), &formatError},
		{"two-anim", riffFile(vp8x, animc, animc, frame), &formatError},
		{"anim-too-short", riffFile(vp8x, chunk{"ANIM", make([]byte, 5)}, frame), &formatError},
		{"top-level-vp8l", riffFile(vp8x, animc, frame, bs.vp8l), &formatError},
		{"top-level-alph", riffFile(vp8x, animc, bs.alph, frame), &formatError},
		{"anmf-too-short", riffFile(vp8x, animc, chunk{"ANMF", make([]byte, 15)}), &formatError},
		{"frame-outside-x", riffFile(vp8x, animc, anmfChunk(36, 0, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-outside-y", riffFile(vp8x, animc, anmfChunk(0, 22, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-outside-far", riffFile(vp8x, animc, anmfChunk(1<<25-2, 0, 30, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-larger-than-canvas", riffFile(vp8xChunk(anim, 30, 20), animc, anmfChunk(0, 0, 30, 21, 0, 0, bs.vp8l)), &formatError},
		{"frame-without-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0)), &formatError},
		{"frame-only-alph", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph)), &formatError},
		{"frame-two-alph", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.alph, bs.alph, bs.vp8)), &formatError},
		{"frame-alph-after-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8, bs.alph)), &formatError},
		{"frame-two-bitstreams", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8, bs.vp8l)), &formatError},
		{"frame-vp8-size-mismatch", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 22, 0, 0, bs.vp8)), &formatError},
		{"frame-vp8l-size-mismatch", riffFile(vp8x, animc, anmfChunk(0, 0, 32, 20, 0, 0, bs.vp8l)), &formatError},
		{"frame-raw-alph-too-short", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, chunk{"ALPH", make([]byte, 600)}, bs.vp8)), &formatError},
		{"frame-bitstream", riffFile(vp8x, animc, anmfChunk(0, 0, 30, 20, 0, 0, chunk{"VP8L", append(bytes.Clone(bs.vp8l.data[:vp8lHeaderSize]), bytes.Repeat([]byte{0xff}, 64)...)})), &formatError},
		{"subchunk-beyond-anmf", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l), anmfHeaderSize+20), &formatError},
		{"subchunk-header-beyond-anmf", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l), anmfHeaderSize+4), &formatError},
		{"anmf-odd-size-cuts-subchunk", withSize(anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l, chunk{"ABCD", nil}), len(frame.data)+5), &formatError},
		{"anmf-padding-beyond-riff", withRIFFSize(riffFile(vp8x, animc, anmfWithoutPadding(t, bs.vp8l)), -1), &formatError},
		{"canvas-too-wide", riffFile(vp8xChunk(anim, maxDimension+1, 40), animc, frame), &unsupported},
		{"too-many-frames", riffFile(manyFrames...), &unsupported},
		{"too-many-pixels", riffFile(vp8xChunk(anim, maxDimension, maxDimension), animc,
			anmfChunk(0, 0, maxDimension, maxDimension, 0, 0, huge), anmfChunk(0, 0, 2, 2, 0, 0, tiny)), &unsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeAll(bytes.NewReader(tc.data))
			if !errors.As(err, tc.want) {
				t.Errorf("DecodeAll error = %v (%T), want %T", err, err, tc.want)
			}
			_, cerr := DecodeAllConfig(bytes.NewReader(tc.data))
			if inBitstream[tc.name] {
				if cerr != nil {
					t.Errorf("DecodeAllConfig error = %v, want nil", cerr)
				}
			} else if cerr != err {
				t.Errorf("DecodeAllConfig error = %v, want %v as from DecodeAll", cerr, err)
			}
			if _, err := Decode(bytes.NewReader(tc.data)); !errors.As(err, &unsupported) {
				t.Errorf("Decode error = %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestDecodeAllTruncated checks that every proper prefix of an animated
// file returns io.ErrUnexpectedEOF from DecodeAll and DecodeAllConfig,
// and that an error from the reader is returned as is.
func TestDecodeAllTruncated(t *testing.T) {
	errRead := errors.New("read failed")
	s := imagetest.Sequences()[0]
	data := sequenceFile(t, &s, color.NRGBA{}, 0)
	for n := range len(data) {
		if _, err := DecodeAll(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAll of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
		}
		if _, err := DecodeAll(&errorReader{data[:n], errRead}); err != errRead {
			t.Errorf("DecodeAll failing after %d bytes: error = %v, want %v", n, err, errRead)
		}
		if _, err := DecodeAllConfig(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAllConfig of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
		}
		if _, err := DecodeAllConfig(&errorReader{data[:n], errRead}); err != errRead {
			t.Errorf("DecodeAllConfig failing after %d bytes: error = %v, want %v", n, err, errRead)
		}
	}
}

// TestDecodeAllMalformed feeds truncated and corrupted animated files to
// DecodeAll, which must return without panicking and, on failure, with
// one of the documented errors. Canvases must assemble whatever it
// returns.
func TestDecodeAllMalformed(t *testing.T) {
	for i, s := range imagetest.Sequences() {
		t.Run(s.Name, func(t *testing.T) {
			data := sequenceFile(t, &s, color.NRGBA{1, 2, 3, 4}, 0)
			variants := append(imagetest.Truncations(data), imagetest.Mutations(data, uint64(11+i), 300)...)
			for _, v := range variants {
				a, err := DecodeAll(bytes.NewReader(v))
				if err != nil {
					checkDecodeError(t, err)
					continue
				}
				// A corrupted canvas size can be large while the
				// frames stay small.
				if a.Config.Width*a.Config.Height <= fuzzMaxPixels {
					for range a.Canvases() {
					}
				}
			}
		})
	}
}

// TestDecodeAllAllocation checks that DecodeAll allocates in proportion
// to the input and the frames, not to sizes in the headers: an 'ANMF'
// chunk that claims 4 GB, frames that claim more pixels than the limit,
// and many tiny frames on the largest canvas.
func TestDecodeAllAllocation(t *testing.T) {
	const side = maxDimension
	vp8x := vp8xChunk(vp8xAnimationFlag, side, side)
	animc := animChunk(color.NRGBA{}, 0)
	huge := chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{R: 0xff, A: 0xff})}
	claim := riffFile(vp8x, animc)
	binary.LittleEndian.PutUint32(claim[4:], maxRIFFSize)
	claim = cat(claim, []byte("ANMF"), le32(maxRIFFSize-64), make([]byte, 64))
	tinyFrames := []chunk{vp8x, animc}
	for i := range 1000 {
		tinyFrames = append(tinyFrames, anmfChunk(2*i, 2*i, 2, 2, 0, 0, tiny))
	}

	for _, tc := range []struct {
		name string
		data []byte
		want error // nil for success
	}{
		{"anmf-claims-4gb", claim, io.ErrUnexpectedEOF},
		{"pixels-over-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side, 0, 0, huge), anmfChunk(0, 0, side, side, 0, 0, huge)), UnsupportedError("")},
		{"tiny-frames-on-large-canvas", riffFile(tinyFrames...), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			a, err := DecodeAll(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			switch tc.want.(type) {
			case nil:
				if err != nil {
					t.Fatal(err)
				}
				if len(a.Frames) != 1000 {
					t.Errorf("%d frames, want 1000", len(a.Frames))
				}
			case UnsupportedError:
				var unsupported UnsupportedError
				if !errors.As(err, &unsupported) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
			default:
				if err != tc.want {
					t.Errorf("DecodeAll error = %v, want %v", err, tc.want)
				}
			}
			// Decoding a frame allocates a few kilobytes beside its
			// pixels, but nothing in proportion to the canvas, which
			// would take a gigabyte.
			budget := uint64(1 << 20)
			if a != nil {
				budget += uint64(len(a.Frames)) * 16 << 10
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > budget {
				t.Errorf("DecodeAll allocated %d bytes for a %d-byte file, want at most %d", n, len(tc.data), budget)
			}
		})
	}
}

// TestDecodeAllConfigAllocation checks that DecodeAllConfig allocates a
// fixed amount whatever the headers declare: an 'ANMF' chunk that claims
// 4 GB, frames that claim more pixels than the limit, many tiny frames on
// the largest canvas, and a few hundred bytes that declare frames as
// large as the limit, which DecodeAll would take a gigabyte to hold.
func TestDecodeAllConfigAllocation(t *testing.T) {
	const side = maxDimension
	vp8x := vp8xChunk(vp8xAnimationFlag, side, side)
	animc := animChunk(color.NRGBA{}, 0)
	huge := chunk{"VP8L", solidVP8L(side, side, color.NRGBA{A: 0xff})}
	half := chunk{"VP8L", solidVP8L(side, side/2, color.NRGBA{A: 0xff})}
	tiny := chunk{"VP8L", solidVP8L(2, 2, color.NRGBA{R: 0xff, A: 0xff})}
	claim := riffFile(vp8x, animc)
	binary.LittleEndian.PutUint32(claim[4:], maxRIFFSize)
	claim = cat(claim, []byte("ANMF"), le32(maxRIFFSize-64), make([]byte, 64))
	tinyFrames := []chunk{vp8x, animc}
	for i := range 1000 {
		tinyFrames = append(tinyFrames, anmfChunk(2*i, 2*i, 2, 2, 0, 0, tiny))
	}

	for _, tc := range []struct {
		name string
		data []byte
		want AnimationConfig // with err nil
		err  error
	}{
		{"anmf-claims-4gb", claim, AnimationConfig{}, io.ErrUnexpectedEOF},
		{"pixels-over-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side, 0, 0, huge), anmfChunk(0, 0, side, side, 0, 0, huge)), AnimationConfig{}, UnsupportedError("")},
		{"tiny-frames-on-large-canvas", riffFile(tinyFrames...), AnimationConfig{Frames: 1000, FramePixels: 4000}, nil},
		{"frames-at-the-limit", riffFile(vp8x, animc, anmfChunk(0, 0, side, side/2, 0, 0, half), anmfChunk(0, 0, side, side/2, 0, 0, half), anmfChunk(0, 0, side, 1, 0, 0, chunk{"VP8L", solidVP8L(side, 1, color.NRGBA{A: 0xff})})),
			AnimationConfig{Frames: 3, FramePixels: side * side}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeAllConfig(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			switch tc.err.(type) {
			case nil:
				if err != nil {
					t.Fatal(err)
				}
				tc.want.Config = image.Config{ColorModel: color.NRGBAModel, Width: side, Height: side}
				if c != tc.want {
					t.Errorf("DecodeAllConfig = %+v, want %+v", c, tc.want)
				}
			case UnsupportedError:
				var unsupported UnsupportedError
				if !errors.As(err, &unsupported) {
					t.Errorf("DecodeAllConfig error = %v, want an UnsupportedError", err)
				}
			default:
				if err != tc.err {
					t.Errorf("DecodeAllConfig error = %v, want %v", err, tc.err)
				}
			}
			if raceEnabled {
				// Skipping a chunk then allocates whenever the race
				// detector drops io.Discard's pooled buffer.
				return
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeAllConfig allocated %d bytes for a %d-byte file", n, len(tc.data))
			}
			// Nor does the number of allocations grow with the number
			// of frames or chunks.
			if n := testing.AllocsPerRun(1, func() { _, _ = DecodeAllConfig(bytes.NewReader(tc.data)) }); n > 16 {
				t.Errorf("DecodeAllConfig made %v allocations for a %d-byte file", n, len(tc.data))
			}
		})
	}
}

// checkDecodedMetadata checks that a holds the ICC profile, Exif and XMP
// icc, exif and xmp, and nil for each that is empty.
func checkDecodedMetadata(t *testing.T, a *Animation, icc, exif, xmp []byte) {
	t.Helper()
	for _, item := range []struct {
		name      string
		got, want []byte
	}{{"ICCProfile", a.ICCProfile, icc}, {"Exif", a.Exif, exif}, {"XMP", a.XMP, xmp}} {
		if len(item.want) == 0 {
			if item.got != nil {
				t.Errorf("%s = %q, want nil", item.name, item.got)
			}
		} else if !bytes.Equal(item.got, item.want) {
			t.Errorf("%s = %q, want %q", item.name, item.got, item.want)
		}
	}
}

// oddVP8L returns a 'VP8L' chunk of odd size, whose padding byte the
// tests place before metadata chunks or leave out.
func oddVP8L(t *testing.T) chunk {
	t.Helper()
	for w := 1; ; w++ {
		c := chunksOf(t, encode(t, gradient(w, 3, 0xff), &Options{Lossless: true}))[0]
		if len(c.data)%2 != 0 {
			return c
		}
	}
}

// TestDecodeAllMetadata checks that DecodeAll returns the metadata chunks
// of still and animated files wherever RFC 9649 puts them and wherever
// else they are, whatever the 'VP8X' flags say, with the "Exif\x00\x00"
// identifier removed and nothing else changed, and that it ignores those
// inside the Frame Data of an 'ANMF' chunk. Decode returns the same image
// as without them.
func TestDecodeAllMetadata(t *testing.T) {
	bs := newTestBitstreams(t)
	const all = vp8xICCFlag | vp8xExifFlag | vp8xXMPFlag
	icc := chunk{"ICCP", testICCProfile}
	exif := chunk{"EXIF", testExifBig}
	xmp := chunk{"XMP ", testXMP}
	vp8x := vp8xChunk(all, 30, 20)
	anim := vp8xChunk(all|vp8xAnimationFlag, 30, 20)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	odd := oddVP8L(t)
	w, h := vp8lSize(t, odd)
	oddVP8X := vp8xChunk(all, w, h)
	withoutLastPadding := func(data []byte, countPadding bool) []byte {
		// The file without the padding byte of its last chunk, which the
		// RIFF File Size counts or not.
		data = data[:len(data)-1]
		if !countPadding {
			binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
		}
		return data
	}
	for _, tc := range []struct {
		name           string
		data           []byte
		icc, exif, xmp []byte
	}{
		{"extended", riffFile(vp8x, icc, bs.vp8, exif, xmp), testICCProfile, testExifBig, testXMP},
		{"extended-alpha", riffFile(vp8x, icc, bs.alph, bs.vp8, exif, xmp), testICCProfile, testExifBig, testXMP},
		{"extended-lossless", riffFile(vp8x, icc, bs.vp8l, exif, xmp), testICCProfile, testExifBig, testXMP},
		{"flags-unset", riffFile(vp8xChunk(0, 30, 20), icc, bs.vp8, exif, xmp), testICCProfile, testExifBig, testXMP},
		{"flags-without-chunks", riffFile(vp8x, bs.vp8), nil, nil, nil},
		{"out-of-order", riffFile(vp8x, xmp, exif, bs.vp8, icc), testICCProfile, testExifBig, testXMP},
		{"among-unknown-chunks", riffFile(vp8x, chunk{"ABCD", []byte{1}}, icc, bs.vp8, chunk{"ABCD", nil}, exif, chunk{"EFGH", []byte{2, 3, 4}}, xmp), testICCProfile, testExifBig, testXMP},
		{"simple-lossy", riffFile(bs.vp8, exif, xmp), nil, testExifBig, testXMP},
		{"simple-lossless", riffFile(bs.vp8l, icc), testICCProfile, nil, nil},
		{"after-odd-bitstream", riffFile(oddVP8X, odd, exif, xmp), nil, testExifBig, testXMP},
		{"odd-bitstream-last", riffFile(oddVP8X, icc, odd), testICCProfile, nil, nil},
		{"odd-bitstream-without-padding", withoutLastPadding(riffFile(oddVP8X, icc, odd), false), testICCProfile, nil, nil},
		{"odd-bitstream-padding-counted-missing", withoutLastPadding(riffFile(oddVP8X, icc, odd), true), testICCProfile, nil, nil},
		{"after-image-data", riffFile(vp8x, bs.vp8, bs.vp8l, bs.alph, exif), nil, testExifBig, nil},
		{"exif-identifier", riffFile(vp8x, bs.vp8, chunk{"EXIF", cat([]byte("Exif\x00\x00"), testExifLittle)}), nil, testExifLittle, nil},
		{"exif-identifier-only", riffFile(vp8x, bs.vp8, chunk{"EXIF", []byte("Exif\x00\x00")}), nil, nil, nil},
		{"exif-without-byte-order-mark", riffFile(vp8x, bs.vp8, chunk{"EXIF", []byte("exif")}), nil, []byte("exif"), nil},
		{"empty-chunks", riffFile(vp8x, chunk{"ICCP", nil}, bs.vp8, chunk{"EXIF", nil}, chunk{"XMP ", nil}), nil, nil, nil},
		{"animated", riffFile(anim, icc, animc, frame, frame, exif, xmp), testICCProfile, testExifBig, testXMP},
		{"animated-between-frames", riffFile(anim, animc, frame, xmp, frame, icc, exif), testICCProfile, testExifBig, testXMP},
		{"animated-in-frame-data", riffFile(anim, animc, anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l, icc, exif, xmp)), nil, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := DecodeAll(bytes.NewReader(tc.data))
			if err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			checkDecodedMetadata(t, a, tc.icc, tc.exif, tc.xmp)
			checkAllConfig(t, tc.data, a)
			if len(a.Frames) == 1 && a.LoopCount == 1 {
				m := decodeBoth(t, tc.data)
				if d, err := imagetest.Compare(a.Frames[0].Image, m, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
					t.Errorf("DecodeAll and Decode returned different images: %v %v", d, err)
				}
			}
		})
	}
}

// vp8lSize returns the size of the image of a 'VP8L' chunk.
func vp8lSize(t *testing.T, c chunk) (width, height int) {
	t.Helper()
	m, err := Decode(bytes.NewReader(riffFile(c)))
	if err != nil {
		t.Fatal(err)
	}
	return m.Bounds().Dx(), m.Bounds().Dy()
}

// TestDecodeAllMetadataInvalid checks that DecodeAll returns a FormatError
// for a second metadata chunk of a kind and an UnsupportedError for one of
// more than 16 MiB, that DecodeAllConfig returns the same error for the
// chunks it reads, and that Decode, which skips them, decodes the image.
func TestDecodeAllMetadataInvalid(t *testing.T) {
	bs := newTestBitstreams(t)
	vp8x := vp8xChunk(0, 30, 20)
	anim := vp8xChunk(vp8xAnimationFlag, 30, 20)
	animc := animChunk(color.NRGBA{}, 0)
	frame := anmfChunk(0, 0, 30, 20, 100, 0, bs.vp8l)
	icc := chunk{"ICCP", testICCProfile}
	exif := chunk{"EXIF", testExifBig}
	xmp := chunk{"XMP ", testXMP}
	large := func(id string) chunk {
		return chunk{id, make([]byte, maxMetadataSize+1)}
	}

	var formatError FormatError
	var unsupported UnsupportedError
	for _, tc := range []struct {
		name string
		data []byte
		want any
		// afterImage is set when the error is in a chunk after the image
		// data of a still file, which DecodeAllConfig does not read.
		afterImage bool
	}{
		{"two-iccp", riffFile(vp8x, icc, icc, bs.vp8), &formatError, false},
		{"two-iccp-empty", riffFile(vp8x, chunk{"ICCP", nil}, bs.vp8, chunk{"ICCP", nil}), &formatError, true},
		{"two-exif", riffFile(vp8x, bs.vp8, exif, xmp, exif), &formatError, true},
		{"two-xmp", riffFile(bs.vp8, xmp, xmp), &formatError, true},
		{"two-exif-animated", riffFile(anim, exif, animc, frame, exif), &formatError, false},
		{"two-xmp-animated", riffFile(anim, animc, frame, xmp, xmp), &formatError, false},
		{"iccp-too-large", riffFile(vp8x, large("ICCP"), bs.vp8), &unsupported, false},
		{"exif-too-large", riffFile(vp8x, bs.vp8, large("EXIF")), &unsupported, true},
		{"xmp-too-large-animated", riffFile(anim, animc, frame, large("XMP ")), &unsupported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeAll(bytes.NewReader(tc.data))
			if !errors.As(err, tc.want) {
				t.Errorf("DecodeAll error = %v (%T), want %T", err, err, tc.want)
			}
			_, cerr := DecodeAllConfig(bytes.NewReader(tc.data))
			if tc.afterImage {
				if cerr != nil {
					t.Errorf("DecodeAllConfig error = %v, want nil", cerr)
				}
			} else if cerr != err {
				t.Errorf("DecodeAllConfig error = %v, want %v as from DecodeAll", cerr, err)
			}
			if a, _ := DecodeAll(bytes.NewReader(tc.data)); a != nil {
				t.Errorf("DecodeAll returned an animation with the error")
			}
			if string(tc.data[riffHeaderSize:][:4]) == "VP8X" && tc.data[riffHeaderSize+chunkHeaderSize]&vp8xAnimationFlag != 0 {
				// Decode rejects an animated file before the metadata.
				return
			}
			decodeBoth(t, tc.data)
		})
	}

	// The largest metadata is read.
	data := riffFile(vp8x, chunk{"ICCP", make([]byte, maxMetadataSize)}, bs.vp8, chunk{"EXIF", cat(testExifBig, make([]byte, maxMetadataSize-len(testExifBig)))})
	a, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll with metadata of %d bytes: %v", maxMetadataSize, err)
	}
	if len(a.ICCProfile) != maxMetadataSize || len(a.Exif) != maxMetadataSize {
		t.Errorf("DecodeAll returned metadata of %d and %d bytes, want %d", len(a.ICCProfile), len(a.Exif), maxMetadataSize)
	}
}

// TestDecodeAllMetadataTruncated checks that every proper prefix of a
// still file with metadata after its image data returns
// io.ErrUnexpectedEOF from DecodeAll, though Decode reads those that hold
// the image data, and that an error from the reader is returned as is.
func TestDecodeAllMetadataTruncated(t *testing.T) {
	errRead := errors.New("read failed")
	for name, o := range map[string]*Options{
		"lossy":    {ICCProfile: testICCProfile, Exif: testExifBig, XMP: testXMP},
		"lossless": {Lossless: true, Exif: testExifLittle, XMP: testXMP},
	} {
		t.Run(name, func(t *testing.T) {
			data := encode(t, gradient(9, 5, 0x80), o)
			for n := range len(data) {
				if _, err := DecodeAll(bytes.NewReader(data[:n])); err != io.ErrUnexpectedEOF {
					t.Errorf("DecodeAll of %d of %d bytes: error = %v, want io.ErrUnexpectedEOF", n, len(data), err)
				}
				if _, err := DecodeAll(&errorReader{data[:n], errRead}); err != errRead {
					t.Errorf("DecodeAll failing after %d bytes: error = %v, want %v", n, err, errRead)
				}
			}
		})
	}
}

// TestDecodeAllMetadataAllocation checks that DecodeAll allocates for a
// metadata chunk in proportion to the bytes it reads, not to its Chunk
// Size: chunks that claim 16 MiB, or 4 GB, with a few bytes of payload.
func TestDecodeAllMetadataAllocation(t *testing.T) {
	bs := newTestBitstreams(t)
	claim := func(head []chunk, id string, n uint32) []byte {
		data := riffFile(head...)
		binary.LittleEndian.PutUint32(data[4:], maxRIFFSize)
		return cat(data, []byte(id), le32(n), make([]byte, 64))
	}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"exif-claims-16mib", claim([]chunk{vp8xChunk(0, 30, 20), bs.vp8}, "EXIF", maxMetadataSize), io.ErrUnexpectedEOF},
		{"iccp-claims-4gb", claim([]chunk{vp8xChunk(0, 30, 20)}, "ICCP", maxRIFFSize-64), UnsupportedError("")},
		{"xmp-claims-16mib-animated", claim([]chunk{vp8xChunk(vp8xAnimationFlag, 30, 20), animChunk(color.NRGBA{}, 0), anmfChunk(0, 0, 30, 20, 0, 0, bs.vp8l)}, "XMP ", maxMetadataSize), io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := DecodeAll(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			if _, ok := tc.want.(UnsupportedError); ok {
				var unsupported UnsupportedError
				if !errors.As(err, &unsupported) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
			} else if err != tc.want {
				t.Errorf("DecodeAll error = %v, want %v", err, tc.want)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<20 {
				t.Errorf("DecodeAll allocated %d bytes for a %d-byte file", n, len(tc.data))
			}
		})
	}
}
