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
	"reflect"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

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
// DecodeAll then returns the same image as its one frame, unless it fails
// with a documented error on the chunks after the image data, which it
// reads for metadata and Decode does not.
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
			checkDecodeError(t, err)
			return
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

// fuzzMetadata returns an ICC profile, Exif and XMP read from data. Its
// first byte puts a byte-order mark before the Exif, little-endian when
// bit 0 is set and big-endian when bit 1 is, so that valid Exif is
// common; the next three bytes are the lengths of the three, whose bytes
// follow, each as many as are left. It also returns whether the metadata
// is valid, as Options documents it.
func fuzzMetadata(data []byte) (icc, exif, xmp []byte, valid bool) {
	if len(data) < 4 {
		return nil, nil, nil, true
	}
	mark, lengths, rest := data[0], data[1:4], data[4:]
	take := func(n uint8) []byte {
		b := rest[:min(int(n), len(rest))]
		rest = rest[len(b):]
		return b
	}
	icc, exif, xmp = take(lengths[0]), take(lengths[1]), take(lengths[2])
	switch {
	case mark&1 != 0:
		exif = append([]byte("II*\x00"), exif...)
	case mark&2 != 0:
		exif = append([]byte("MM\x00*"), exif...)
	}
	valid = len(exif) == 0 || bytes.HasPrefix(exif, []byte("II*\x00")) || bytes.HasPrefix(exif, []byte("MM\x00*"))
	return icc, exif, xmp, valid
}

// checkMetadata checks that the file data holds the metadata chunks of
// icc, exif and xmp, with their bytes, in the order of RFC 9649, Section
// 2.7, and the 'VP8X' flags of exactly those chunks, and that a file
// without metadata is in the extended format only when it needs to be,
// for animation or an 'ALPH' chunk.
func checkMetadata(t *testing.T, data, icc, exif, xmp []byte) {
	t.Helper()
	var want []chunk
	var flags byte
	if len(icc) != 0 {
		want, flags = append(want, chunk{"ICCP", icc}), flags|vp8xICCFlag
	}
	if len(exif) != 0 {
		want, flags = append(want, chunk{"EXIF", exif}), flags|vp8xExifFlag
	}
	if len(xmp) != 0 {
		want, flags = append(want, chunk{"XMP ", xmp}), flags|vp8xXMPFlag
	}
	cs := chunksOf(t, data)
	var got []chunk
	for i, c := range cs {
		switch c.id {
		case "ICCP":
			// Section 2.7: right after 'VP8X', before 'ANIM' and the
			// image data.
			if i != 1 {
				t.Fatalf("ICCP is chunk %d: %v", i, chunkIDs(t, data))
			}
		case "EXIF", "XMP ":
			// Section 2.7: after the image data, 'EXIF' first.
			for _, d := range cs[i+1:] {
				if d.id != "EXIF" && d.id != "XMP " || c.id == "XMP " && d.id == "EXIF" {
					t.Fatalf("%q is out of order: %v", c.id, chunkIDs(t, data))
				}
			}
		default:
			continue
		}
		got = append(got, c)
	}
	if len(got) != len(want) {
		t.Fatalf("metadata chunks %v, want %d", chunkIDs(t, data), len(want))
	}
	for i := range want {
		if got[i].id != want[i].id || !bytes.Equal(got[i].data, want[i].data) {
			t.Fatalf("metadata chunk %d is %q of %d bytes, want %q of %d bytes", i, got[i].id, len(got[i].data), want[i].id, len(want[i].data))
		}
	}
	const metadataFlags = vp8xICCFlag | vp8xExifFlag | vp8xXMPFlag
	switch cs[0].id {
	case "VP8X":
		if got := cs[0].data[0] & metadataFlags; got != flags {
			t.Fatalf("VP8X metadata flags %#02x, want %#02x", got, flags)
		}
		if flags == 0 && cs[0].data[0]&vp8xAnimationFlag == 0 && cs[1].id != "ALPH" {
			t.Fatalf("extended format without metadata, animation or ALPH: %v", chunkIDs(t, data))
		}
	default:
		if flags != 0 {
			t.Fatalf("metadata in the simple format: %v", chunkIDs(t, data))
		}
	}
}

// FuzzEncode encodes images of each type, content, origin and quality
// with Encode, in both formats, with metadata that fuzzMetadata reads,
// and checks the properties that Encode documents: it succeeds for every
// image of a valid size with valid metadata, returns a FormatError and
// writes nothing for invalid metadata, writes the metadata chunks as
// they are given, and Decode returns the image at the origin, exactly
// when lossless and with alpha exact when lossy.
func FuzzEncode(f *testing.F) {
	f.Add(uint8(0), uint8(16), int8(0), int8(0), uint8(75), false, gradient(17, 9, 0x80).Pix, []byte(nil))
	f.Add(uint8(1), uint8(8), int8(-3), int8(5), uint8(100), true, gradient(9, 9, 0x40).Pix, []byte{1, 3, 2, 1, 'i', 'c', 'c', 0, 0, 'x'})
	f.Add(uint8(2), uint8(0), int8(1), int8(1), uint8(1), false, []byte{0x00}, []byte{2, 0, 4, 0, 0, 0, 0, 8})
	f.Add(uint8(3), uint8(4), int8(0), int8(-1), uint8(50), true, bytes.Repeat([]byte{0x10, 0x80, 0xf0}, 32), []byte{0, 0, 4, 0, 'E', 'x', 'i', 'f'})
	f.Add(uint8(4), uint8(7), int8(2), int8(0), uint8(90), false, bytes.Repeat([]byte{0x03, 0xff, 0x00, 0x7f, 0x80}, 40), []byte{0, 0, 0, 5, '<', 'x', '/', '>', 0})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, quality uint8, lossless bool, pix, metadata []byte) {
		src := fuzzImage(kind, int(width)%64+1, int(x0), int(y0), pix)
		if src == nil {
			return
		}
		icc, exif, xmp, valid := fuzzMetadata(metadata)
		o := &Options{Quality: int(quality), Lossless: lossless, ICCProfile: icc, Exif: exif, XMP: xmp}
		var buf bytes.Buffer
		err := Encode(&buf, src, o)
		if !valid {
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("Encode with invalid metadata: error %v, %d bytes written", err, buf.Len())
			}
			return
		}
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		checkMetadata(t, buf.Bytes(), icc, exif, xmp)
		got := decodeBoth(t, buf.Bytes())
		d, err := imagetest.Compare(got, src, imagetest.CompareOptions{IgnoreHiddenColor: !lossless})
		if err != nil {
			t.Fatal(err)
		}
		if lossless && d.Mismatched != 0 || d.MaxDelta[3] != 0 {
			t.Fatalf("%T %v, lossless %v: decoded image differs from the source: %v", src, src.Bounds(), lossless, d)
		}
	})
}

// FuzzDecodeAll checks that DecodeAll and DecodeAllConfig neither panic
// nor return undocumented errors, that DecodeAllConfig returns the error
// that DecodeAll returns for the headers and otherwise describes what
// DecodeAll returns, that the frames are of the types that Decode returns
// and inside the canvas, and that Canvases assembles them. The metadata
// that DecodeAll returns must be bytes of the file, and Encode must write
// it so that DecodeAll returns it again, or return a FormatError for Exif
// without a byte-order mark. As in FuzzDecode, only files within a pixel
// budget are decoded, which DecodeAllConfig reports, as a server would
// check it.
func FuzzDecodeAll(f *testing.F) {
	for _, s := range imagetest.Sequences() {
		f.Add(sequenceFile(f, &s, color.NRGBA{1, 2, 3, 4}, 2))
	}
	for _, seed := range stillSeeds(f) {
		f.Add(seed)
	}
	for _, seed := range metadataSeeds(f) {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cerr := DecodeAllConfig(bytes.NewReader(data))
		if cerr == nil && c.FramePixels > fuzzMaxPixels {
			return
		}
		a, err := DecodeAll(bytes.NewReader(data))
		if cerr != nil {
			checkDecodeError(t, cerr)
			if err != cerr {
				t.Fatalf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
			return
		}
		if err != nil {
			checkDecodeError(t, err)
			return
		}
		if want := allConfigOf(a); c != want {
			t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
		}
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		if len(a.Frames) == 0 {
			t.Fatal("DecodeAll returned no frames")
		}
		for i, f := range a.Frames {
			if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) || b.Min.X%2 != 0 || b.Min.Y%2 != 0 {
				t.Fatalf("frame %d has bounds %v on the %v canvas", i, b, canvas)
			}
			switch f.Image.(type) {
			case *image.YCbCr, *image.NYCbCrA, *image.NRGBA:
			default:
				t.Fatalf("frame %d decoded to %T", i, f.Image)
			}
		}
		if canvas.Dx()*canvas.Dy() <= fuzzMaxPixels {
			n := 0
			for range a.Canvases() {
				n++
			}
			if n != len(a.Frames) {
				t.Fatalf("Canvases yielded %d canvases for %d frames", n, len(a.Frames))
			}
		}
		checkMetadataRoundTrip(t, data, a)
	})
}

// metadataSeeds returns still and animated files with metadata chunks:
// as Encode and EncodeAll write them, with the "Exif\x00\x00" identifier
// before Exif, out of order and without their 'VP8X' flags, and with a
// second chunk of a kind.
func metadataSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	md := &Options{ICCProfile: testICCProfile, Exif: testExifBig, XMP: testXMP}
	lossless := *md
	lossless.Lossless = true
	s := imagetest.Sequences()[0]
	a := sequenceAnimation(&s, color.NRGBA{}, 0)
	a.ICCProfile, a.Exif, a.XMP = md.ICCProfile, md.Exif, md.XMP
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, nil); err != nil {
		tb.Fatal(err)
	}
	vp8 := chunksOf(tb, encode(tb, gradient(17, 9, 0xff), nil))[0]
	return [][]byte{
		encode(tb, gradient(17, 9, 0x80), md),
		encode(tb, gradient(17, 9, 0xff), &lossless),
		buf.Bytes(),
		riffFile(vp8xChunk(0, 17, 9), chunk{"XMP ", testXMP}, vp8, chunk{"EXIF", cat([]byte("Exif\x00\x00"), testExifLittle)}, chunk{"ICCP", nil}),
		riffFile(vp8xChunk(0, 17, 9), vp8, chunk{"EXIF", testExifBig}, chunk{"EXIF", testExifBig}),
	}
}

// checkMetadataRoundTrip checks that each metadata item of a, the
// Animation that DecodeAll returned for data, is nil or bytes of data,
// and that Encode writes it so that DecodeAll returns it again, or
// returns a FormatError for Exif without a byte-order mark.
func checkMetadataRoundTrip(t *testing.T, data []byte, a *Animation) {
	t.Helper()
	for _, item := range [][]byte{a.ICCProfile, a.Exif, a.XMP} {
		if item != nil && (len(item) == 0 || !bytes.Contains(data, item)) {
			t.Fatalf("DecodeAll returned metadata of %d bytes that the file does not hold", len(item))
		}
	}
	o := &Options{Lossless: true, ICCProfile: a.ICCProfile, Exif: a.Exif, XMP: a.XMP}
	var buf bytes.Buffer
	err := Encode(&buf, gradient(1, 1, 0xff), o)
	if a.Exif != nil && !bytes.HasPrefix(a.Exif, exifLittleEndian) && !bytes.HasPrefix(a.Exif, exifBigEndian) {
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Fatalf("Encode of Exif %q: error = %v, want a FormatError", a.Exif, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("Encode of the metadata: %v", err)
	}
	got, err := DecodeAll(&buf)
	if err != nil {
		t.Fatalf("DecodeAll of the metadata Encode wrote: %v", err)
	}
	checkDecodedMetadata(t, got, a.ICCProfile, a.Exif, a.XMP)
}

// fuzzAnimation returns an animation on a canvas of cw × ch pixels with up
// to four frames read from data. Each frame takes a header of six bytes:
// the image kind and width; the frame offset, X and then Y, signed, so
// that a frame may lie outside the canvas or at odd coordinates; a byte
// that is the duration in milliseconds and holds the blending method in
// its top bit and the disposal method in the next; and n, after which come
// 4 × (n + 1) bytes of pixels for fuzzImage, or as many as are left.
func fuzzAnimation(cw, ch uint8, loopCount uint16, data []byte) *Animation {
	a := &Animation{
		Config:     image.Config{Width: int(cw)%64 + 1, Height: int(ch)%64 + 1},
		Background: color.NRGBA{cw, ch, uint8(loopCount), uint8(loopCount >> 8)},
		LoopCount:  int(loopCount),
	}
	for len(a.Frames) < 4 && len(data) >= 6 {
		h := data[:6]
		n := min(4*int(h[5])+4, len(data)-6)
		pix := data[6:][:n]
		data = data[6+n:]
		m := fuzzImage(h[0], int(h[1])%64+1, int(int8(h[2])), int(int8(h[3])), pix)
		if m == nil {
			continue
		}
		a.Frames = append(a.Frames, Frame{
			Image:    m,
			Duration: time.Duration(h[4]) * time.Millisecond,
			Blend:    BlendMethod(h[4] >> 7),
			Dispose:  DisposalMethod(h[4] >> 6 & 1),
		})
	}
	return a
}

// FuzzEncodeAll encodes animations of frames of each image type, size and
// offset with EncodeAll, in both formats, with metadata that fuzzMetadata
// reads, in the Animation or, when the first byte of metadata has bit 7
// set, in the Options. It checks the properties that EncodeAll documents:
// it succeeds exactly when every frame is inside the canvas at even
// coordinates and the metadata is valid and in the Animation, and then
// writes the metadata chunks as they are given, and DecodeAll returns the
// frames as they were given, exactly when lossless and with alpha exact
// when lossy.
func FuzzEncodeAll(f *testing.F) {
	seed := func(kind, w, x, y, bits uint8, m *image.NRGBA) []byte {
		return append([]byte{kind, w - 1, x, y, bits, uint8(len(m.Pix)/4 - 1)}, m.Pix...)
	}
	f.Add(uint8(15), uint8(7), uint16(0), false, uint8(75), append(seed(0, 16, 0, 0, 100, gradient(16, 8, 0xff)), seed(0, 8, 4, 2, 0xc5, gradient(8, 4, 0x80))...), []byte(nil))
	f.Add(uint8(31), uint8(31), uint16(3), true, uint8(50), append(seed(1, 8, 2, 2, 0x40, gradient(8, 8, 0x40)), seed(4, 9, 10, 20, 0x80, gradient(9, 4, 0x80))...), []byte{2, 3, 2, 1, 'i', 'c', 'c', 0, 0, 'x'})
	f.Add(uint8(9), uint8(9), uint16(1), false, uint8(90), seed(2, 10, 1, 0, 0, gradient(10, 2, 0xff)), []byte{0x81, 0, 0, 3, '<', '/', '>'})
	f.Fuzz(func(t *testing.T, cw, ch uint8, loopCount uint16, lossless bool, quality uint8, data, metadata []byte) {
		a := fuzzAnimation(cw, ch, loopCount, data)
		valid := len(a.Frames) > 0
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		for _, f := range a.Frames {
			b := f.Image.Bounds()
			valid = valid && b.In(canvas) && b.Min.X%2 == 0 && b.Min.Y%2 == 0
		}
		icc, exif, xmp, metadataValid := fuzzMetadata(metadata)
		o := &Options{Quality: int(quality), Lossless: lossless}
		if len(metadata) > 0 && metadata[0]&0x80 != 0 {
			o.ICCProfile, o.Exif, o.XMP = icc, exif, xmp
			metadataValid = len(icc) == 0 && len(exif) == 0 && len(xmp) == 0
		} else {
			a.ICCProfile, a.Exif, a.XMP = icc, exif, xmp
		}
		valid = valid && metadataValid
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, o)
		if !valid {
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("EncodeAll of an invalid animation: error %v, %d bytes written", err, buf.Len())
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeAll: %v", err)
		}
		checkMetadata(t, buf.Bytes(), a.ICCProfile, a.Exif, a.XMP)
		got, err := DecodeAll(&buf)
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if got.Config.Width != a.Config.Width || got.Config.Height != a.Config.Height || got.Background != a.Background ||
			got.LoopCount != a.LoopCount || len(got.Frames) != len(a.Frames) {
			t.Fatalf("DecodeAll returned %+v, want %+v", got, a)
		}
		for i, f := range got.Frames {
			src := a.Frames[i]
			if f.Image.Bounds() != src.Image.Bounds() || f.Duration != src.Duration || f.Blend != src.Blend || f.Dispose != src.Dispose {
				t.Fatalf("frame %d: %v %v %d %d, want %v %v %d %d", i,
					f.Image.Bounds(), f.Duration, f.Blend, f.Dispose, src.Image.Bounds(), src.Duration, src.Blend, src.Dispose)
			}
			d, err := imagetest.Compare(f.Image, src.Image, imagetest.CompareOptions{IgnoreHiddenColor: !lossless})
			if err != nil {
				t.Fatal(err)
			}
			if lossless && d.Mismatched != 0 || d.MaxDelta[3] != 0 {
				t.Fatalf("frame %d, %T, lossless %v: decoded frame differs from the source: %v", i, src.Image, lossless, d)
			}
		}
	})
}

// fuzzMaxPixels is the largest image FuzzDecode decodes. A header of a
// few dozen bytes can declare 16383x16383 pixels, which take a gigabyte
// and seconds to decode, so the fuzz target decodes only images within a
// pixel budget, as a server would. The headers of a larger image are
// still checked by DecodeConfig.
const fuzzMaxPixels = 1 << 18
