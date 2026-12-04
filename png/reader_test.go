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

package png

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/pngtest"
)

// TestFormats decodes an animation of partial frames in every colour type
// and bit depth of Table 12, with and without tRNS and Adam7 interlacing,
// and checks each frame against image/png's decoding of the same frame
// written as a still image with the same PLTE and tRNS chunks.
func TestFormats(t *testing.T) {
	for _, c := range pngtest.FormatCases() {
		t.Run(c.String(), func(t *testing.T) {
			testFormat(t, c.Animation())
		})
	}
}

func testFormat(t *testing.T, fx *animation) {
	f, before := fx.Format, fx.Before
	a := decode(t, fx.File())
	wantModel := color.NRGBAModel
	if f.Depth == 16 {
		wantModel = color.NRGBA64Model
	}
	if a.Config.ColorModel != wantModel || a.LoopCount != 0 || a.DefaultIsFrame {
		t.Fatalf("Config %+v, LoopCount %d, DefaultIsFrame %v", a.Config, a.LoopCount, a.DefaultIsFrame)
	}
	ref := func(m image.Image) image.Image {
		t.Helper()
		want, err := stdpng.Decode(bytes.NewReader(pngtest.Still(m, f, before)))
		if err != nil {
			t.Fatalf("image/png: %v", err)
		}
		return want
	}
	check := func(name string, got, src image.Image) {
		t.Helper()
		want := ref(src)
		if reflect.TypeOf(got) != reflect.TypeOf(want) {
			t.Errorf("%s is %T, image/png returns %T", name, got, want)
		}
		if got.Bounds() != src.Bounds() {
			t.Errorf("%s has bounds %v, want %v", name, got.Bounds(), src.Bounds())
		}
		shifted := translated(want, src.Bounds().Min)
		if err := samePixels(got, shifted); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("default image", a.Default, fx.Hidden)
	for i, fr := range a.Frames {
		check(fmt.Sprintf("frame %d", i), fr.Image, fx.Frames[i].Image)
	}
	// The canvases hold the frames exactly where they are drawn with
	// BlendSource and nothing has been disposed of.
	cs := canvases(a)
	if err := samePixels(cs[0], a.Frames[0].Image); err != nil {
		t.Errorf("canvas 0: %v", err)
	}
	for _, c := range cs {
		if c.ColorModel() != wantModel {
			t.Errorf("canvas has colour model %v", c.ColorModel())
		}
	}
}

// TestStill checks that a PNG datastream without an acTL chunk returns its
// image as the default image and as the only frame, played once, as
// image/png decodes it.
func TestStill(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 1<<16 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := stdpng.Encode(&buf, c.Image); err != nil {
				t.Fatal(err)
			}
			want, err := stdpng.Decode(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			a := decode(t, buf.Bytes())
			if !reflect.DeepEqual(a.Default, want) {
				t.Errorf("default image differs from image/png's")
			}
			if a.LoopCount != 1 || !a.DefaultIsFrame || len(a.Frames) != 1 || a.Frames[0].Image != a.Default {
				t.Errorf("LoopCount %d, DefaultIsFrame %v, %d frames", a.LoopCount, a.DefaultIsFrame, len(a.Frames))
			}
			if a.Frames[0] != (Frame{Image: a.Default}) {
				t.Errorf("frame = %+v", a.Frames[0])
			}
		})
	}
}

// TestTruncated checks that every proper prefix of a valid datastream
// returns io.ErrUnexpectedEOF, and that an error from the reader is
// returned as is.
func TestTruncated(t *testing.T) {
	data := valid(t)
	for _, p := range imagetest.Truncations(data) {
		if _, err := DecodeAll(bytes.NewReader(p)); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAll of %d of %d bytes: %v", len(p), len(data), err)
		}
		if _, err := DecodeAllConfig(bytes.NewReader(p)); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAllConfig of %d of %d bytes: %v", len(p), len(data), err)
		}
	}
	errRead := errors.New("read failed")
	for _, n := range []int{0, 5, 40, len(data) / 2, len(data) - 1} {
		r := io.MultiReader(bytes.NewReader(data[:n]), iotestErrReader{errRead})
		if _, err := DecodeAll(r); err != errRead {
			t.Errorf("DecodeAll with a read error after %d bytes: %v", n, err)
		}
	}
	// Bytes after IEND are not read.
	if _, err := DecodeAll(io.MultiReader(bytes.NewReader(data), iotestErrReader{errRead})); err != nil {
		t.Errorf("DecodeAll read past IEND: %v", err)
	}
}

// TestMutations checks that corrupted datastreams return a documented
// error or decode, and that DecodeAllConfig agrees with DecodeAll.
func TestMutations(t *testing.T) {
	for i, m := range imagetest.Mutations(valid(t), 46, 400) {
		c, cerr := DecodeAllConfig(bytes.NewReader(m))
		a, err := DecodeAll(bytes.NewReader(m))
		if cerr != nil {
			checkDecodeError(t, cerr)
			if err != cerr {
				t.Errorf("mutation %d: DecodeAllConfig error %v, DecodeAll error %v", i, cerr, err)
			}
			continue
		}
		if err != nil {
			checkDecodeError(t, err)
			continue
		}
		if want := configOf(a); c != want {
			t.Errorf("mutation %d: DecodeAllConfig = %+v, DecodeAll returned %+v", i, c, want)
		}
	}
}

// TestMalformed checks the errors for datastreams that break the rules of
// Sections 4.9, 5 and 11, and the limits.
func TestMalformed(t *testing.T) {
	type kind int
	const (
		wantFormat kind = iota
		wantUnsupported
		// wantBadData is a FormatError from DecodeAll only: the chunks are
		// valid, and DecodeAllConfig does not decompress the image data
		// or parse the iCCP chunk and the iTXt chunk of XMP.
		wantBadData
		// wantBigData is an UnsupportedError from DecodeAll only, for an
		// ICC profile or XMP that decompresses to more than 16 MiB.
		wantBigData
		wantEOF
	)
	m := imagetest.Sequences()[0].Frames[1].Image
	b := m.Bounds()
	w, h := uint32(b.Dx()), uint32(b.Dy())
	data := imageData(m, rgba8)
	hdr := ihdr(w, h, rgba8)
	full := control{W: w, H: h}
	part := control{W: 2, H: 3, X: 1, Y: 1}
	small := imageData(image.NewNRGBA(image.Rect(0, 0, 2, 3)), rgba8)
	gray := format{ColorType: 0, Depth: 8}
	indexed := format{ColorType: 3, Depth: 2}
	pix1 := imageData(image.NewNRGBA(image.Rect(0, 0, 1, 1)), rgba8)
	bad := func(c chunk) chunk { c.BadCRC, c.CRC = true, 0x12345678; return c }
	raw := func(b ...[]byte) []byte { return bytes.Join(b, nil) }
	plte := chunk{Type: "PLTE", Data: []byte{1, 2, 3}}
	iccp := iccpChunk("p", testICCProfile)
	exif := exifChunk(testExif)
	// A profile and XMP of 16 MiB and one more byte, which zlib codes in
	// some 16 KiB.
	big := deflate(make([]byte, 1<<24+1))
	// xmpWith returns an iTXt chunk of the keyword of XMP and the bytes
	// of b after it.
	xmpWith := func(b ...[]byte) chunk {
		return chunk{Type: "iTXt", Data: raw(append([][]byte{[]byte("XML:com.adobe.xmp\x00")}, b...)...)}
	}

	tests := []struct {
		name string
		data []byte
		want kind
	}{
		{"empty", []byte{}, wantEOF},
		{"bad signature", append([]byte("\x89PNG\r\n\x1a\x00"), pngFile(hdr, idat(data), iend())[8:]...), wantFormat},
		{"first chunk not IHDR", pngFile(idat(data), iend()), wantFormat},
		{"IHDR length", pngFile(chunk{Type: "IHDR", Data: hdr.Data[:12]}, idat(data), iend()), wantFormat},
		{"IHDR CRC", pngFile(bad(hdr), idat(data), iend()), wantFormat},
		{"zero width", pngFile(ihdr(0, h, rgba8), idat(data), iend()), wantFormat},
		{"width over 2^31-1", pngFile(ihdr(1<<31, 1, rgba8), idat(data), iend()), wantFormat},
		{"bit depth", pngFile(ihdr(w, h, format{ColorType: 6, Depth: 4}), idat(data), iend()), wantFormat},
		{"color type", pngFile(ihdr(w, h, format{ColorType: 5, Depth: 8}), idat(data), iend()), wantFormat},
		{"compression method", pngFile(chunk{Type: "IHDR", Data: append(be32(w, h), 8, 6, 1, 0, 0)}, idat(data), iend()), wantFormat},
		{"filter method", pngFile(chunk{Type: "IHDR", Data: append(be32(w, h), 8, 6, 0, 1, 0)}, idat(data), iend()), wantFormat},
		{"interlace method", pngFile(ihdr(w, h, format{ColorType: 6, Depth: 8, Interlace: 2}), idat(data), iend()), wantFormat},
		{"image over 2^28 pixels", pngFile(ihdr(1<<14+1, 1<<14, rgba8), idat(data), iend()), wantUnsupported},
		// 2^28 pixels where an int is 32 bits, whose output buffer of 8
		// bytes per pixel an int cannot index.
		{"image over the largest output buffer", pngFile(ihdr(maxCanvas+1, 1, format{ColorType: 6, Depth: 16}), idat(data), iend()), wantUnsupported},
		{"second IHDR", pngFile(hdr, hdr, idat(data), iend()), wantFormat},
		{"chunk type", pngFile(hdr, chunk{Type: "ab1d"}, idat(data), iend()), wantFormat},
		{"chunk length over 2^31-1", raw(pngFile(hdr), be32(1<<31), []byte("teXt")), wantFormat},
		// The longest chunks, cut short: their lengths are counted without
		// overflow, and nothing is allocated for the data that is missing.
		{"ancillary chunk of 2^31-1 bytes", raw(pngFile(hdr), be32(maxUint31), []byte("teXt"), data), wantEOF},
		{"IDAT of 2^31-1 bytes", raw(pngFile(hdr), be32(maxUint31), []byte("IDAT"), data), wantEOF},
		{"fdAT of 2^31-1 bytes", raw(pngFile(hdr, actl(1, 0), idat(data), fctl(0, part)), be32(maxUint31), []byte("fdAT"), be32(1), small), wantEOF},
		{"unknown critical chunk", pngFile(hdr, chunk{Type: "CRIT"}, idat(data), iend()), wantUnsupported},
		{"ancillary CRC", pngFile(hdr, bad(chunk{Type: "teXt", Data: []byte("a")}), idat(data), iend()), wantFormat},
		{"IDAT CRC", pngFile(hdr, bad(idat(data)), iend()), wantFormat},
		{"IEND CRC", pngFile(hdr, idat(data), bad(iend())), wantFormat},
		{"IEND length", pngFile(hdr, idat(data), chunk{Type: "IEND", Data: []byte{0}}), wantFormat},
		{"no IDAT", pngFile(hdr, iend()), wantFormat},
		{"IDAT not consecutive", pngFile(hdr, idat(data[:5]), chunk{Type: "teXt"}, idat(data[5:]), iend()), wantFormat},
		{"no image data", pngFile(hdr, idat(nil), iend()), wantBadData},
		{"too little image data", pngFile(hdr, idat(small), iend()), wantBadData},
		{"too much image data", pngFile(ihdr(2, 2, rgba8), idat(small), iend()), wantBadData},
		{"corrupt image data", pngFile(hdr, idat(append([]byte{0x78, 0x9c, 0xff}, data[3:]...)), iend()), wantBadData},

		{"PLTE in greyscale", pngFile(ihdr(1, 1, gray), chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"PLTE length", pngFile(ihdr(1, 1, indexed), chunk{Type: "PLTE", Data: []byte{1, 2, 3, 4}}, idat(pix1), iend()), wantFormat},
		{"PLTE over bit depth", pngFile(ihdr(1, 1, indexed), chunk{Type: "PLTE", Data: make([]byte, 15)}, idat(pix1), iend()), wantFormat},
		{"PLTE missing", pngFile(ihdr(1, 1, indexed), idat(pix1), iend()), wantFormat},
		{"PLTE after IDAT", pngFile(hdr, idat(data), chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, iend()), wantFormat},
		{"second PLTE", pngFile(hdr, chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, idat(data), iend()), wantFormat},
		{"PLTE after tRNS", pngFile(ihdr(1, 1, format{ColorType: 2, Depth: 8}), chunk{Type: "tRNS", Data: make([]byte, 6)}, chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS with alpha", pngFile(hdr, chunk{Type: "tRNS", Data: make([]byte, 6)}, idat(data), iend()), wantFormat},
		{"tRNS length", pngFile(ihdr(1, 1, gray), chunk{Type: "tRNS", Data: make([]byte, 6)}, idat(pix1), iend()), wantFormat},
		{"tRNS before PLTE", pngFile(ihdr(1, 1, indexed), chunk{Type: "tRNS", Data: []byte{0}}, chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS over palette", pngFile(ihdr(1, 1, indexed), chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, chunk{Type: "tRNS", Data: []byte{0, 0}}, idat(pix1), iend()), wantFormat},
		{"tRNS after IDAT", pngFile(ihdr(1, 1, gray), idat(pix1), chunk{Type: "tRNS", Data: make([]byte, 2)}, iend()), wantFormat},
		{"second tRNS", pngFile(ihdr(1, 1, gray), chunk{Type: "tRNS", Data: make([]byte, 2)}, chunk{Type: "tRNS", Data: make([]byte, 2)}, idat(pix1), iend()), wantFormat},

		{"acTL length", pngFile(hdr, chunk{Type: "acTL", Data: be32(1)}, fctl(0, full), idat(data), iend()), wantFormat},
		{"acTL CRC", pngFile(hdr, bad(actl(1, 0)), fctl(0, full), idat(data), iend()), wantFormat},
		{"acTL after IDAT", pngFile(hdr, idat(data), actl(1, 0), fctl(0, part), fdat(1, small), iend()), wantFormat},
		{"second acTL", pngFile(hdr, actl(1, 0), actl(1, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"zero frames", pngFile(hdr, actl(0, 0), idat(data), iend()), wantFormat},
		{"frames over 2^31-1", pngFile(hdr, actl(1<<31, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"plays over 2^31-1", pngFile(hdr, actl(1, 1<<31), fctl(0, full), idat(data), iend()), wantFormat},
		{"over 65536 frames", pngFile(hdr, actl(1<<16+1, 0), fctl(0, full), idat(data), iend()), wantUnsupported},
		{"fewer frames than acTL", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"more frames than acTL", pngFile(hdr, actl(1, 0), fctl(0, full), idat(data), fctl(1, part), fdat(2, small), iend()), wantFormat},
		{"no frames", pngFile(hdr, actl(1, 0), idat(data), iend()), wantFormat},

		{"fcTL without acTL", pngFile(hdr, fctl(0, full), idat(data), iend()), wantFormat},
		{"fcTL before acTL", pngFile(hdr, fctl(0, full), actl(1, 0), idat(data), iend()), wantFormat},
		{"fcTL length", pngFile(hdr, actl(1, 0), chunk{Type: "fcTL", Data: fctl(0, full).Data[:25]}, idat(data), iend()), wantFormat},
		{"fcTL CRC", pngFile(hdr, actl(1, 0), bad(fctl(0, full)), idat(data), iend()), wantFormat},
		{"first sequence number", pngFile(hdr, actl(1, 0), fctl(1, full), idat(data), iend()), wantFormat},
		{"sequence gap", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(2, part), fdat(3, small), iend()), wantFormat},
		{"sequence repeated", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(1, small), iend()), wantFormat},
		{"sequence out of order", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(3, small[:4]), fdat(2, small[4:]), iend()), wantFormat},
		{"two fcTL before IDAT", pngFile(hdr, actl(2, 0), fctl(0, full), fctl(1, full), idat(data), iend()), wantFormat},
		{"default frame offset", pngFile(hdr, actl(1, 0), fctl(0, control{W: w - 1, H: h - 1, X: 1, Y: 1}), idat(data), iend()), wantFormat},
		{"default frame size", pngFile(hdr, actl(1, 0), fctl(0, control{W: w - 1, H: h}), idat(data), iend()), wantFormat},
		{"frame zero width", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{W: 0, H: 1}), fdat(1, small), iend()), wantFormat},
		{"frame outside", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{W: 2, H: 3, X: w - 1}), fdat(1, small), iend()), wantFormat},
		{"frame offset over 2^31-1", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{W: 2, H: 3, X: 1 << 31}), fdat(1, small), iend()), wantFormat},
		{"frame offset overflow", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{W: 2, H: 3, X: 1<<31 - 1}), fdat(1, small), iend()), wantFormat},
		{"dispose_op", pngFile(hdr, actl(1, 0), fctl(0, control{W: w, H: h, Dispose: 3}), idat(data), iend()), wantFormat},
		{"blend_op", pngFile(hdr, actl(1, 0), fctl(0, control{W: w, H: h, Blend: 2}), idat(data), iend()), wantFormat},

		{"fdAT without acTL", pngFile(hdr, idat(data), fdat(0, small), iend()), wantFormat},
		{"fdAT before IDAT", pngFile(hdr, actl(1, 0), fctl(0, full), fdat(1, small), idat(data), iend()), wantFormat},
		{"fdAT for the default frame", pngFile(hdr, actl(1, 0), fctl(0, full), idat(data), fdat(1, small), iend()), wantFormat},
		{"fdAT before fcTL", pngFile(hdr, actl(1, 0), idat(data), fdat(0, small), fctl(1, part), iend()), wantFormat},
		{"fdAT length", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), chunk{Type: "fdAT", Data: []byte{0, 0, 1}}, iend()), wantFormat},
		{"fdAT CRC", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), bad(fdat(1, small)), iend()), wantFormat},
		{"frame without fdAT", pngFile(hdr, actl(2, 0), idat(data), fctl(0, part), fctl(1, part), fdat(2, small), iend()), wantFormat},
		{"last frame without fdAT", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), iend()), wantFormat},
		{"frame image data", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, data), iend()), wantBadData},
		{"frame image data empty", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, nil), iend()), wantBadData},
		{"frames over 2^28 pixels", pngFile(ihdr(1<<14, 1<<14-1, rgba8), actl(1, 0), idat(data), fctl(0, control{W: 1 << 14, H: 2}), fdat(1, pix1), iend()), wantUnsupported},

		{"second iCCP", pngFile(hdr, iccp, iccp, idat(data), iend()), wantFormat},
		{"iCCP after PLTE", pngFile(ihdr(1, 1, indexed), plte, iccp, idat(pix1), iend()), wantFormat},
		{"iCCP after IDAT", pngFile(hdr, idat(data), iccp, iend()), wantFormat},
		{"iCCP CRC", pngFile(hdr, bad(iccp), idat(data), iend()), wantFormat},
		{"iCCP of 2^31-1 bytes", raw(pngFile(hdr), be32(maxUint31), []byte("iCCP"), iccp.Data), wantEOF},
		{"iCCP without a profile name", pngFile(hdr, chunk{Type: "iCCP", Data: raw([]byte{0, 0}, deflate(testICCProfile))}, idat(data), iend()), wantBadData},
		{"iCCP profile name of 80 bytes", pngFile(hdr, iccpChunk(string(bytes.Repeat([]byte{'p'}, 80)), testICCProfile), idat(data), iend()), wantBadData},
		{"iCCP profile name with a leading space", pngFile(hdr, iccpChunk(" p", testICCProfile), idat(data), iend()), wantBadData},
		{"iCCP without a compression method", pngFile(hdr, chunk{Type: "iCCP", Data: []byte("p\x00")}, idat(data), iend()), wantBadData},
		{"iCCP compression method", pngFile(hdr, chunk{Type: "iCCP", Data: raw([]byte("p\x00\x01"), deflate(testICCProfile))}, idat(data), iend()), wantBadData},
		{"iCCP corrupt profile", pngFile(hdr, chunk{Type: "iCCP", Data: raw([]byte("p\x00\x00\x78\x9c\xff"), deflate(testICCProfile)[3:])}, idat(data), iend()), wantBadData},
		{"iCCP profile cut short", pngFile(hdr, chunk{Type: "iCCP", Data: iccp.Data[:len(iccp.Data)-5]}, idat(data), iend()), wantBadData},
		{"iCCP data after the profile", pngFile(hdr, chunk{Type: "iCCP", Data: raw(iccp.Data, []byte{0})}, idat(data), iend()), wantBadData},
		{"iCCP empty profile", pngFile(hdr, iccpChunk("p", nil), idat(data), iend()), wantBadData},
		{"iCCP profile over 16 MiB", pngFile(hdr, chunk{Type: "iCCP", Data: raw([]byte("p\x00\x00"), big)}, idat(data), iend()), wantBigData},

		{"second eXIf", pngFile(hdr, exif, exif, idat(data), iend()), wantFormat},
		{"eXIf after IDAT", pngFile(hdr, idat(data), exif, iend()), wantFormat},
		{"eXIf CRC", pngFile(hdr, bad(exif), idat(data), iend()), wantFormat},
		{"eXIf CRC without a byte-order mark", pngFile(hdr, bad(exifChunk([]byte("Exif\x00\x00"))), idat(data), iend()), wantFormat},
		{"eXIf without a byte-order mark", pngFile(hdr, exifChunk([]byte("II\x00*\x00\x00\x00\x08")), idat(data), iend()), wantFormat},
		{"eXIf of JPEG's APP1 segment", pngFile(hdr, exifChunk(raw([]byte("Exif\x00\x00"), testExif)), idat(data), iend()), wantFormat},
		{"eXIf shorter than a byte-order mark", pngFile(hdr, exifChunk([]byte("MM\x00")), idat(data), iend()), wantFormat},
		{"empty eXIf", pngFile(hdr, exifChunk(nil), idat(data), iend()), wantFormat},
		// Exif of more than 16 MiB is rejected before its data is read.
		{"eXIf over 16 MiB", raw(pngFile(hdr), be32(1<<24+1), []byte("eXIf"), testExif), wantUnsupported},
		{"eXIf of 16 MiB cut short", raw(pngFile(hdr), be32(1<<24), []byte("eXIf"), testExif), wantEOF},

		{"iTXt of XMP of 2^31-1 bytes", raw(pngFile(hdr, idat(data)), be32(maxUint31), []byte("iTXt"), xmpChunk(testXMP).Data), wantEOF},
		{"iTXt of XMP CRC", pngFile(hdr, idat(data), bad(xmpChunk(testXMP)), iend()), wantFormat},
		{"iTXt of XMP without a compression flag", pngFile(hdr, idat(data), xmpWith([]byte{0}), iend()), wantBadData},
		{"iTXt of XMP compression flag", pngFile(hdr, idat(data), xmpWith([]byte{2, 0, 0, 0}, testXMP), iend()), wantBadData},
		{"iTXt of XMP compression method", pngFile(hdr, idat(data), xmpWith([]byte{1, 1, 0, 0}, deflate(testXMP)), iend()), wantBadData},
		{"iTXt of XMP language tag not terminated", pngFile(hdr, idat(data), xmpWith([]byte{0, 0}, []byte("en")), iend()), wantBadData},
		{"iTXt of XMP translated keyword not terminated", pngFile(hdr, idat(data), xmpWith([]byte{0, 0, 0}, []byte("XMP")), iend()), wantBadData},
		{"iTXt of XMP corrupt text", pngFile(hdr, idat(data), xmpWith([]byte{1, 0, 0, 0, 0x78, 0x9c, 0xff}, deflate(testXMP)[3:]), iend()), wantBadData},
		{"iTXt of XMP data after the text", pngFile(hdr, idat(data), xmpWith([]byte{1, 0, 0, 0}, deflate(testXMP), []byte{0}), iend()), wantBadData},
		{"iTXt of compressed XMP over 16 MiB", pngFile(hdr, idat(data), xmpWith([]byte{1, 0, 0, 0}, big), iend()), wantBigData},
		{"iTXt of XMP over 16 MiB", pngFile(hdr, idat(data), xmpWith([]byte{0, 0, 0, 0}, make([]byte, 1<<24+1)), iend()), wantBigData},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, cerr := DecodeAllConfig(bytes.NewReader(tt.data))
			_, err := DecodeAll(bytes.NewReader(tt.data))
			checkDecodeError(t, err)
			var fe FormatError
			var ue UnsupportedError
			switch tt.want {
			case wantEOF:
				if err != io.ErrUnexpectedEOF {
					t.Errorf("DecodeAll error = %v, want io.ErrUnexpectedEOF", err)
				}
			case wantFormat:
				if !errors.As(err, &fe) {
					t.Errorf("DecodeAll error = %v, want a FormatError", err)
				}
			case wantUnsupported:
				if !errors.As(err, &ue) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
			case wantBadData, wantBigData:
				if tt.want == wantBadData && !errors.As(err, &fe) {
					t.Errorf("DecodeAll error = %v, want a FormatError", err)
				}
				if tt.want == wantBigData && !errors.As(err, &ue) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
				if cerr != nil {
					t.Errorf("DecodeAllConfig error = %v, want nil", cerr)
				}
				return
			}
			if cerr != err {
				t.Errorf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
		})
	}
}

// TestUnknownChunks checks that unknown ancillary chunks are read past
// wherever they are, as Section 13.1 says, and that chunks image/png reads
// but the frames do not depend on are not carried over.
func TestUnknownChunks(t *testing.T) {
	s := imagetest.Sequences()[2]
	fx := pngtest.SequenceAnimation(&s, false, 1)
	fx.Before = []chunk{{Type: "gAMA", Data: be32(45455)}, {Type: "prVt", Data: bytes.Repeat([]byte{1}, 5000)}}
	data := fx.File()
	// Insert an unknown chunk before IEND too.
	data = append(data[:len(data)-12:len(data)-12], pngFile(chunk{Type: "tEXt", Data: []byte("a\x00b")}, iend())[8:]...)
	a := decode(t, data)
	for i, f := range a.Frames {
		if err := samePixels(f.Image, s.Frames[i].Image); err != nil {
			t.Errorf("frame %d: %v", i, err)
		}
	}
}

// TestDecodeAllMetadata checks that DecodeAll returns the ICC profile,
// Exif and XMP of datastreams with and without an acTL chunk, with the
// chunks wherever Section 5.6, Table 7, allows them, and that it decodes
// the rest as it decodes the datastream without them.
func TestDecodeAllMetadata(t *testing.T) {
	m := imagetest.Sequences()[0].Frames[1].Image
	b := m.Bounds()
	w, h := uint32(b.Dx()), uint32(b.Dy())
	data := imageData(m, rgba8)
	hdr := ihdr(w, h, rgba8)
	part := control{W: 2, H: 3, X: 1, Y: 1}
	small := imageData(pngtest.Patterned(image.Rect(0, 0, 2, 3), rgba8, nil, 1), rgba8)
	pal, p := pngtest.PaletteChunks(4, true)
	indexed := format{ColorType: 3, Depth: 2}
	pix := imageData(pngtest.Patterned(image.Rect(0, 0, 3, 2), indexed, p, 0), indexed)
	exifLE := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	iccp, exif, xmp := iccpChunk("ICC profile", testICCProfile), exifChunk(testExif), xmpChunk(testXMP)
	other := []byte("<x:xmpmeta>another</x:xmpmeta>")

	tests := []struct {
		name           string
		chunks         []chunk
		icc, exif, xmp []byte
	}{
		{"none", []chunk{hdr, idat(data), iend()}, nil, nil, nil},
		{"still", []chunk{hdr, iccp, exif, xmp, idat(data), iend()}, testICCProfile, testExif, testXMP},
		{"still, XMP after IDAT", []chunk{hdr, exif, idat(data), xmp, iend()}, nil, testExif, testXMP},
		{"still, little-endian Exif", []chunk{hdr, exifChunk(exifLE), idat(data), iend()}, nil, exifLE, nil},
		{"indexed, iCCP before PLTE and eXIf after tRNS", []chunk{ihdr(3, 2, indexed), iccp, pal[0], pal[1], exif, idat(pix), xmp, iend()}, testICCProfile, testExif, testXMP},
		{"default frame", []chunk{hdr, actl(2, 0), iccp, exif, fctl(0, control{W: w, H: h}), idat(data), fctl(1, part), fdat(2, small), xmp, iend()}, testICCProfile, testExif, testXMP},
		{"default frame, metadata before acTL", []chunk{hdr, iccp, exif, xmp, actl(1, 0), fctl(0, control{W: w, H: h}), idat(data), iend()}, testICCProfile, testExif, testXMP},
		{"hidden default image", []chunk{hdr, actl(1, 3), iccp, exif, idat(data), fctl(0, part), xmp, fdat(1, small), iend()}, testICCProfile, testExif, testXMP},
		{"default frame, metadata between fcTL and IDAT", []chunk{hdr, actl(1, 0), fctl(0, control{W: w, H: h}), exif, xmp, iccp, idat(data), iend()}, testICCProfile, testExif, testXMP},
		{"compressed XMP", []chunk{hdr, idat(data), itxtChunk("XML:com.adobe.xmp", true, testXMP), iend()}, nil, nil, testXMP},
		{"XMP with a language tag and translated keyword", []chunk{hdr, itxtChunk("XML:com.adobe.xmp", false, testXMP, "en", "XMP"), idat(data), iend()}, nil, nil, testXMP},
		{"XMP after other text chunks", []chunk{hdr,
			itxtChunk("Comment", true, other), itxtChunk("XML:com.adobe.xmpX", false, other), itxtChunk("XML", false, other),
			{Type: "tEXt", Data: append([]byte("XML:com.adobe.xmp\x00"), other...)}, {Type: "zTXt", Data: append([]byte("XML:com.adobe.xmp\x00\x00"), deflate(other)...)},
			idat(data), xmp, iend()}, nil, nil, testXMP},
		// Only the first iTXt chunk of XMP is read, and those after it
		// are read past like other text chunks, malformed ones included.
		{"second XMP", []chunk{hdr, xmp, idat(data), xmpChunk(other), {Type: "iTXt", Data: []byte("XML:com.adobe.xmp\x00\x05")}, iend()}, nil, nil, testXMP},
		{"iTXt chunks that are not XMP", []chunk{hdr, {Type: "iTXt"}, {Type: "iTXt", Data: []byte("XML")}, {Type: "iTXt", Data: []byte(" bad keyword\x00\x05")}, idat(data), iend()}, nil, nil, nil},
		{"empty XMP", []chunk{hdr, xmpChunk(nil), idat(data), iend()}, nil, nil, nil},
		{"XMP not UTF-8", []chunk{hdr, xmpChunk([]byte("\xff\xfe")), idat(data), iend()}, nil, nil, []byte("\xff\xfe")},
		{"iCCP with a Latin-1 profile name", []chunk{hdr, iccpChunk("Profil \xe9", testICCProfile), idat(data), iend()}, testICCProfile, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := decode(t, pngFile(tt.chunks...))
			checkAnimationMetadata(t, a, tt.icc, tt.exif, tt.xmp)
			var plain []chunk
			for _, c := range tt.chunks {
				switch c.Type {
				case "iCCP", "eXIf", "iTXt", "tEXt", "zTXt":
				default:
					plain = append(plain, c)
				}
			}
			a.Color, a.Exif, a.XMP = Color{}, nil, nil
			if want := decode(t, pngFile(plain...)); !reflect.DeepEqual(a, want) {
				t.Errorf("DecodeAll returned a different animation from the datastream without metadata")
			}
		})
	}
}

// TestDecodeAllMetadataAllocs checks that the Length of a metadata chunk
// does not set an allocation: a chunk that claims 16 MiB or 2^31-1 bytes
// and holds a few returns io.ErrUnexpectedEOF having allocated little.
func TestDecodeAllMetadataAllocs(t *testing.T) {
	hdr := pngFile(ihdr(1, 1, rgba8))
	for _, tc := range []struct {
		typ    string
		length uint32
		data   []byte
	}{
		{"iCCP", maxUint31, iccpChunk("p", testICCProfile).Data},
		{"eXIf", 1 << 24, testExif},
		{"iTXt", maxUint31, xmpChunk(testXMP).Data},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			data := bytes.Join([][]byte{hdr, be32(tc.length), []byte(tc.typ), tc.data}, nil)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			_, err := DecodeAll(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != io.ErrUnexpectedEOF {
				t.Errorf("DecodeAll error = %v, want io.ErrUnexpectedEOF", err)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 {
				t.Errorf("DecodeAll of a %s chunk of %d bytes cut short allocated %d bytes", tc.typ, tc.length, n)
			}
		})
	}
}

// TestDecodeAllConfigAllocs checks that DecodeAllConfig allocates the
// same small amount whatever the number and size of the chunks, the
// metadata chunks included.
func TestDecodeAllConfigAllocs(t *testing.T) {
	big := &animation{Format: rgba8, Width: 600, Height: 400, Hidden: gradient(600, 400), Split: 40}
	for i := range 20 {
		big.Frames = append(big.Frames, frame{Image: pngtest.Patterned(image.Rect(i, i, 600-i, 400-i), rgba8, nil, i)})
	}
	meta := pngtest.SequenceAnimation(&imagetest.Sequences()[0], false, 0)
	meta.Before = []chunk{
		iccpChunk("ICC profile", bytes.Repeat(testICCProfile, 10000)),
		exifChunk(append(bytes.Clone(testExif), make([]byte, 1<<20)...)),
		xmpChunk(bytes.Repeat(testXMP, 10000)),
		itxtChunk("Comment", true, bytes.Repeat(testXMP, 10000)),
	}
	for name, data := range map[string][]byte{"small": valid(t), "large": big.File(), "metadata": meta.File()} {
		r := bytes.NewReader(data)
		run := func() {
			r.Reset(data)
			if _, err := DecodeAllConfig(r); err != nil {
				t.Fatal(err)
			}
		}
		if n := testing.AllocsPerRun(10, run); n != 1 {
			t.Errorf("DecodeAllConfig of the %s file (%d bytes) made %v allocations, want 1", name, len(data), n)
		}
		const runs = 10
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range runs {
			run()
		}
		runtime.ReadMemStats(&after)
		if n := (after.TotalAlloc - before.TotalAlloc) / runs; n > 8<<10 {
			t.Errorf("DecodeAllConfig of the %s file (%d bytes) allocated %d bytes", name, len(data), n)
		}
	}
}

// TestDecodeAllConfigLargestImage checks that DecodeAllConfig reports the
// largest datastreams that DecodeAll accepts without allocating for their
// images or frames: a default image of the largest output buffer at 8
// bytes per pixel, 2^28 pixels, or 2^28-1 where an int is 32 bits, and
// 65536 frames of one pixel each on an output buffer that brings the
// pixels to 2^28 together, nearly the most frames times canvas there can
// be.
// Neither carries real image data, which DecodeAllConfig does not
// decompress.
func TestDecodeAllConfigLargestImage(t *testing.T) {
	const side = 1 << 14
	rgba16 := format{ColorType: 6, Depth: 16}
	frames := []chunk{ihdr(side, side-maxFrames/side, rgba8), actl(maxFrames, 0), idat(nil)}
	for i := range uint32(maxFrames) {
		frames = append(frames, fctl(2*i, control{W: 1, H: 1, X: i % side, Y: i / side}), fdat(2*i+1, nil))
	}
	for name, tc := range map[string]struct {
		data []byte
		want AnimationConfig
	}{
		"default image": {
			pngFile(ihdr(maxCanvas, 1, rgba16), idat(nil), iend()),
			AnimationConfig{Config: image.Config{ColorModel: color.NRGBA64Model, Width: maxCanvas, Height: 1}, Frames: 1, FramePixels: maxCanvas},
		},
		"frames": {
			pngFile(append(frames, iend())...),
			AnimationConfig{Config: image.Config{ColorModel: color.NRGBAModel, Width: side, Height: side - maxFrames/side}, Frames: maxFrames, FramePixels: maxPixels},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := DecodeAllConfig(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("DecodeAllConfig of %d bytes: %v", len(tc.data), err)
			}
			if c != tc.want {
				t.Errorf("DecodeAllConfig = %+v, want %+v", c, tc.want)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeAllConfig allocated %d bytes for a %d-byte datastream", n, len(tc.data))
			}
		})
	}
}

// TestDecodeAllAllocs checks the memory that DecodeAll documents for the
// images it decodes: up to 8 bytes per pixel, for 16-bit RGBA, and as much
// again for an interlaced image, whose passes image/png decodes into
// images of their own.
func TestDecodeAllAllocs(t *testing.T) {
	const side = 512
	m := image.NewNRGBA64(image.Rect(0, 0, side, side))
	for _, tc := range []struct {
		name      string
		interlace uint8
		perPixel  uint64
	}{
		{"not interlaced", 0, 8},
		{"interlaced", 1, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := format{ColorType: 6, Depth: 16, Interlace: tc.interlace}
			data := pngFile(ihdr(side, side, f), idat(imageData(m, f)), iend())
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			a, err := DecodeAll(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			// The rest is the compressed data, which DecodeAll keeps, and
			// image/png's decompressor and rows.
			const slack = 256 << 10
			if n, want := after.TotalAlloc-before.TotalAlloc, tc.perPixel*side*side+slack; n > want {
				t.Errorf("DecodeAll of a %dx%d image allocated %d bytes, more than %d", side, side, n, want)
			}
			runtime.KeepAlive(a)
		})
	}
}

// TestScanEncoded checks that EncodeAll reads back what image/png
// wrote without DecodeAll's limit on pixels, which bounds what DecodeAll
// decodes: an image of more than 2^28 pixels is within PNG's limits and
// EncodeAll writes it. The scanner reads only the chunks, so the image
// data need not be complete.
func TestScanEncoded(t *testing.T) {
	const w, h = 1<<14 + 1, 1 << 14
	data := pngFile(ihdr(w, h, rgba8), idat([]byte{0x78, 0x9c}), iend())
	var ue UnsupportedError
	if _, err := scan(bytes.NewReader(data), scanAll); !errors.As(err, &ue) {
		t.Errorf("scan of a %dx%d image: error %v, want an UnsupportedError", w, h, err)
	}
	s, err := scan(bytes.NewReader(data), scanEncoded)
	if err != nil {
		t.Fatalf("scan for EncodeAll of a %dx%d image: %v", w, h, err)
	}
	if s.width != w || s.height != h || !bytes.Equal(s.defaultData, []byte{0x78, 0x9c}) {
		t.Errorf("scan for EncodeAll read %dx%d and image data %x", s.width, s.height, s.defaultData)
	}
}

func decodeHDR(t *testing.T, b []byte) *HDRImage {
	t.Helper()
	m, err := DecodeHDR(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// checkLikePNG checks that m holds the image that stdpng.Decode returns for
// b, and that DecodeHDRConfig returns what stdpng.DecodeConfig does, with the
// colour chunks of m.
func checkLikePNG(t *testing.T, b []byte, m *HDRImage) {
	t.Helper()
	want, err := stdpng.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(m.Pixels, want) {
		t.Errorf("Pixels %T %v are not the %T %v that stdpng.Decode returns", m.Pixels, m.Pixels.Bounds(), want, want.Bounds())
	}
	wc, err := stdpng.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	c, err := DecodeHDRConfig(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("DecodeHDRConfig: %v", err)
	}
	if !reflect.DeepEqual(c.Config, wc) || !reflect.DeepEqual(c.Color, m.Color) {
		t.Errorf("DecodeHDRConfig returned %+v, want %+v with %+v", c, wc, m.Color)
	}
}

// checkMetadata checks that m holds the Exif and XMP given, each nil when
// the one given is empty.
func checkHDRMetadata(t *testing.T, m *HDRImage, exif, xmp []byte) {
	t.Helper()
	if !bytes.Equal(m.Exif, exif) || (m.Exif == nil) != (len(exif) == 0) || !bytes.Equal(m.XMP, xmp) || (m.XMP == nil) != (len(xmp) == 0) {
		t.Errorf("Exif %q and XMP %q, want %q and %q", m.Exif, m.XMP, exif, xmp)
	}
}

func TestDecodeHDREveryFormat(t *testing.T) {
	for _, c := range pngtest.FormatCases() {
		t.Run(c.String(), func(t *testing.T) {
			b, _ := testFile(c.Format, c.TRNS, pqChunk, mdcvChunk, clliChunk)
			m := decodeHDR(t, b)
			checkLikePNG(t, b, m)
			want := Color{CICP: &CICP{9, 16, 0, true}, MasteringDisplay: mdcv, ContentLightLevel: clli}
			if !reflect.DeepEqual(m.Color, want) {
				t.Errorf("Color %+v, want %+v", m.Color, want)
			}
		})
	}
}

func TestDecodeHDRSDR(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, conv := range []struct {
			name string
			m    func(image.Image) image.Image
		}{
			{"as-is", func(m image.Image) image.Image { return m }},
			{"16-bit", func(m image.Image) image.Image {
				out := image.NewNRGBA64(m.Bounds())
				for y := m.Bounds().Min.Y; y < m.Bounds().Max.Y; y++ {
					for x := m.Bounds().Min.X; x < m.Bounds().Max.X; x++ {
						out.Set(x, y, m.At(x, y))
					}
				}
				return out
			}},
		} {
			t.Run(c.Name+"/"+conv.name, func(t *testing.T) {
				var buf bytes.Buffer
				if err := stdpng.Encode(&buf, conv.m(c.Image)); err != nil {
					t.Fatal(err)
				}
				m := decodeHDR(t, buf.Bytes())
				checkLikePNG(t, buf.Bytes(), m)
				if !reflect.DeepEqual(m.Color, Color{}) {
					t.Errorf("Color %+v of a file without colour chunks", m.Color)
				}
				p, tf, err := m.Color.Space()
				if p != BT709 || tf != TransferSRGB || err != nil {
					t.Errorf("Space() = %v, %v, %v, want BT.709 and sRGB", p, tf, err)
				}
			})
		}
	}
}

// ramp is the sample of pixel i, in raster order, of the 16 × 8 ramps
// that the fixtures hold, as THIRD_PARTY.md describes.
func ramp(i int) (r, g, b uint16) {
	return uint16(i * 516), uint16(65535 - i*516), uint16(i * 37 % 128 * 516)
}

func TestDecodeHDRFixtures(t *testing.T) {
	type pix = func(x, y int) color.Color
	tests := []struct {
		file  string
		color Color
		typ   image.Image
		// at is the pixel the fixture was made from, or nil for a file
		// whose pixels the tool computed.
		at pix
	}{
		{"pq-rgb48.png", Color{CICP: &CICP{9, 16, 0, true}, Chromaticities: bt2020}, &image.RGBA64{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.RGBA64{r, g, b, 0xffff}
		}},
		{"hlg-rgba64.png", Color{CICP: &CICP{9, 18, 0, true}, Chromaticities: bt2020}, &image.NRGBA64{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.NRGBA64{r, g, b, uint16(x * 4369)}
		}},
		{"p3-rgb24.png", Color{CICP: &CICP{12, 13, 0, true}, Gamma: 45455, Chromaticities: &Chromaticities{
			WhitePoint: [2]uint32{31270, 32900}, Red: [2]uint32{68000, 32000}, Green: [2]uint32{26500, 69000}, Blue: [2]uint32{15000, 6000},
		}}, &image.RGBA{}, func(x, y int) color.Color {
			r, g, b := ramp(y*16 + x)
			return color.RGBA{uint8(r >> 8), uint8(g >> 8), uint8(b >> 8), 0xff}
		}},
		{"pq-gray16-clli.png", Color{CICP: &CICP{9, 16, 0, true}, ContentLightLevel: &ContentLightLevel{MaxCLL: 1000 * 10000, MaxFALL: 250 * 10000}, Chromaticities: bt2020}, &image.Gray16{}, func(x, y int) color.Color {
			r, _, _ := ramp(y*16 + x)
			return color.Gray16{r}
		}},
		{"hlg-avifdec.png", Color{CICP: &CICP{9, 18, 0, true}, Chromaticities: bt2020}, &image.NRGBA64{}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			b, err := os.ReadFile(filepath.Join("testdata", tt.file))
			if err != nil {
				t.Fatal(err)
			}
			m := decodeHDR(t, b)
			checkLikePNG(t, b, m)
			if !reflect.DeepEqual(m.Color, tt.color) {
				t.Errorf("Color %+v, want %+v", m.Color, tt.color)
			}
			if reflect.TypeOf(m.Pixels) != reflect.TypeOf(tt.typ) || m.Pixels.Bounds() != image.Rect(0, 0, 16, 8) {
				t.Fatalf("Pixels %T %v, want a 16x8 %T", m.Pixels, m.Pixels.Bounds(), tt.typ)
			}
			if tt.at != nil {
				for y := range 8 {
					for x := range 16 {
						if got, want := m.Pixels.At(x, y), tt.at(x, y); got != want {
							t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, got, want)
						}
					}
				}
			}
			checkLinear(t, m)
		})
	}
}

// checkLinear checks that m.Linear converts the pixels as the function
// of internal/hdrcolor for its colour space does.
func checkLinear(t *testing.T, m *HDRImage) {
	t.Helper()
	p, tf, err := m.Color.Space()
	if err != nil {
		t.Fatalf("Space: %v", err)
	}
	got, err := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatalf("Linear: %v", err)
	}
	var want *hdrcolor.Image
	switch tf {
	case TransferSRGB:
		want, err = hdrcolor.FromSRGB(m.Pixels, hdrcolor.Primaries(p))
	case TransferPQ:
		want, err = hdrcolor.FromPQ(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite)
	case TransferHLG:
		want, err = hdrcolor.FromHLG(m.Pixels, hdrcolor.Primaries(p), ReferenceWhite, DefaultHLGPeak)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got.Primaries != p || got.Rect != want.Rect || got.Stride != want.Stride || !reflect.DeepEqual(got.Pix, want.Pix) {
		t.Errorf("Linear returned a %v image of %v, not what internal/hdrcolor gives for %v %v", got.Rect, got.Primaries, p, tf)
	}
}

func TestDecodeHDRColorChunks(t *testing.T) {
	name := "Caf\xe9 profile"
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk(name, testICC), srgbChunk, gamaChunk, chrmChunk)
	m := decodeHDR(t, b)
	checkLikePNG(t, b, m)
	want := Color{
		CICP: &CICP{9, 18, 0, true}, MasteringDisplay: mdcv, ContentLightLevel: clli,
		ICCProfileName: "Café profile", ICCProfile: testICC,
		SRGB: intent(RelativeColorimetric), Gamma: 45455, Chromaticities: chrm,
	}
	if !reflect.DeepEqual(m.Color, want) {
		t.Errorf("Color %+v, want %+v", m.Color, want)
	}
	// The colour chunks may come in any order before PLTE and IDAT, and
	// after the ancillary chunks that Table 7 does not order.
	b2, _ := testFile(pngtest.Format{ColorType: 3, Depth: 8}, true, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chrmChunk, clliChunk, hlgChunk, mdcvChunk)
	m = decodeHDR(t, b2)
	checkLikePNG(t, b2, m)
	if m.Color.CICP == nil || m.Color.ContentLightLevel == nil || m.Color.MasteringDisplay == nil || m.Color.Chromaticities == nil {
		t.Errorf("Color %+v misses a chunk", m.Color)
	}
}

func TestDecodeHDRAPNG(t *testing.T) {
	a := &Animation{
		Config:  image.Config{Width: 4, Height: 3},
		Default: image.NewNRGBA(image.Rect(0, 0, 4, 3)),
		Frames:  []Frame{{Image: pngtest.Gradient(4, 3), DelayNum: 1, DelayDen: 10}, {Image: pngtest.Gradient(2, 2), DelayNum: 1, DelayDen: 10}},
	}
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, nil); err != nil {
		t.Fatal(err)
	}
	m := decodeHDR(t, buf.Bytes())
	checkLikePNG(t, buf.Bytes(), m)
}

// TestDecodeHDRMetadata checks that DecodeHDR returns the Exif and XMP of
// datastreams with the chunks wherever Section 5.6, Table 7, allows them,
// beside colour chunks and in an APNG datastream, and that it decodes the
// rest as it decodes the datastream without them, as DecodeHDRConfig does.
func TestDecodeHDRMetadata(t *testing.T) {
	f := rgb16
	hdr := pngtest.IHDR(5, 3, f)
	data := pngtest.IDAT(pngtest.ImageData(pngtest.Patterned(image.Rect(0, 0, 5, 3), f, nil, 1), f))
	end := pngtest.IEND()
	indexed := pngtest.Format{ColorType: 3, Depth: 2}
	pal, p := pngtest.PaletteChunks(4, true)
	pix := pngtest.IDAT(pngtest.ImageData(pngtest.Patterned(image.Rect(0, 0, 5, 3), indexed, p, 1), indexed))
	actl := chunk{Type: "acTL", Data: pngtest.BE32(1, 0)}
	fctl := chunk{Type: "fcTL", Data: append(pngtest.BE32(0, 5, 3, 0, 0), 0, 1, 0, 10, 0, 0)}
	exifLE := []byte("II*\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	exif, xmp := exifChunk(testExif), xmpChunk(testXMP)
	other := []byte("<x:xmpmeta>another</x:xmpmeta>")

	tests := []struct {
		name      string
		chunks    []chunk
		exif, xmp []byte
	}{
		{"none", []chunk{hdr, data, end}, nil, nil},
		{"Exif and XMP", []chunk{hdr, exif, xmp, data, end}, testExif, testXMP},
		{"with colour chunks", []chunk{hdr, pqChunk, exif, mdcvChunk, xmp, clliChunk, data, end}, testExif, testXMP},
		{"XMP after IDAT", []chunk{hdr, exif, data, xmp, end}, testExif, testXMP},
		{"little-endian Exif", []chunk{hdr, exifChunk(exifLE), data, end}, exifLE, nil},
		{"indexed, eXIf after PLTE and tRNS", []chunk{pngtest.IHDR(5, 3, indexed), iccpChunk("p", testICC), pal[0], pal[1], exif, pix, xmp, end}, testExif, testXMP},
		{"APNG, metadata between fcTL and IDAT", []chunk{hdr, actl, fctl, exif, xmp, data, end}, testExif, testXMP},
		{"compressed XMP", []chunk{hdr, data, itxtChunk("XML:com.adobe.xmp", true, testXMP), end}, nil, testXMP},
		{"XMP with a language tag and translated keyword", []chunk{hdr, itxtChunk("XML:com.adobe.xmp", false, testXMP, "en", "XMP"), data, end}, nil, testXMP},
		{"XMP after other text chunks", []chunk{hdr,
			itxtChunk("Comment", true, other), itxtChunk("XML:com.adobe.xmpX", false, other), itxtChunk("XML", false, other),
			{Type: "tEXt", Data: append([]byte("XML:com.adobe.xmp\x00"), other...)}, {Type: "zTXt", Data: append([]byte("XML:com.adobe.xmp\x00\x00"), deflate(other)...)},
			data, xmp, end}, nil, testXMP},
		// Only the first iTXt chunk of XMP is read, and those after it
		// are read past like other text chunks, malformed ones included.
		{"second XMP", []chunk{hdr, xmp, data, xmpChunk(other), {Type: "iTXt", Data: []byte("XML:com.adobe.xmp\x00\x05")}, end}, nil, testXMP},
		{"iTXt chunks that are not XMP", []chunk{hdr, {Type: "iTXt"}, {Type: "iTXt", Data: []byte("XML")}, {Type: "iTXt", Data: []byte(" bad keyword\x00\x05")}, data, end}, nil, nil},
		{"empty XMP", []chunk{hdr, xmpChunk(nil), data, end}, nil, nil},
		{"XMP not UTF-8", []chunk{hdr, xmpChunk([]byte("\xff\xfe")), data, end}, nil, []byte("\xff\xfe")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := pngtest.File(tt.chunks...)
			m := decodeHDR(t, b)
			checkLikePNG(t, b, m)
			checkHDRMetadata(t, m, tt.exif, tt.xmp)
			var plain []chunk
			for _, c := range tt.chunks {
				switch c.Type {
				case "eXIf", "iTXt", "tEXt", "zTXt":
				default:
					plain = append(plain, c)
				}
			}
			m.Exif, m.XMP = nil, nil
			if want := decodeHDR(t, pngtest.File(plain...)); !reflect.DeepEqual(m, want) {
				t.Error("DecodeHDR returned a different image from the datastream without metadata")
			}
		})
	}
}

// TestDecodeHDRMetadataAllocs checks that the Length of a metadata chunk
// does not set an allocation: a chunk that claims 16 MiB or 2^31-1 bytes
// and holds a few returns io.ErrUnexpectedEOF having allocated little,
// from DecodeHDR and DecodeHDRConfig.
func TestDecodeHDRMetadataAllocs(t *testing.T) {
	hdr := pngtest.File(pngtest.IHDR(1, 1, rgb16))
	for _, tc := range []struct {
		typ    string
		length uint32
		data   []byte
	}{
		{"eXIf", 1 << 24, testExif},
		{"iTXt", maxUint31, xmpChunk(testXMP).Data},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			data := bytes.Join([][]byte{hdr, pngtest.BE32(tc.length), []byte(tc.typ), tc.data}, nil)
			for name, decode := range map[string]func(io.Reader) error{
				"DecodeHDR":       func(r io.Reader) error { _, err := DecodeHDR(r); return err },
				"DecodeHDRConfig": func(r io.Reader) error { _, err := DecodeHDRConfig(r); return err },
			} {
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				err := decode(bytes.NewReader(data))
				runtime.ReadMemStats(&after)
				if err != io.ErrUnexpectedEOF {
					t.Errorf("%s error = %v, want io.ErrUnexpectedEOF", name, err)
				}
				if n := after.TotalAlloc - before.TotalAlloc; n > 256<<10 {
					t.Errorf("%s of a %s chunk of %d bytes cut short allocated %d bytes", name, tc.typ, tc.length, n)
				}
			}
		})
	}
}

func TestDecodeHDRErrors(t *testing.T) {
	f := pngtest.Format{ColorType: 2, Depth: 8}
	ihdr := pngtest.IHDR(5, 3, f)
	data := pngtest.IDAT(pngtest.ImageData(pngtest.Patterned(image.Rect(0, 0, 5, 3), f, nil, 1), f))
	end := pngtest.IEND()
	file := func(cs ...chunk) []byte { return pngtest.File(cs...) }
	good := file(ihdr, data, end)
	plte, _ := pngtest.PaletteChunks(4, false)
	long := make([]byte, 0)
	for range 80 {
		long = append(long, 'a')
	}
	half := len(data.Data) / 2
	raw := func(b ...[]byte) []byte { return bytes.Join(b, nil) }
	bad := func(c chunk) chunk { c.BadCRC = true; return c }
	exif := exifChunk(testExif)
	// XMP of 16 MiB and one more byte, which zlib codes in some 16 KiB.
	big := deflate(make([]byte, maxMetaSize+1))
	// xmpWith returns an iTXt chunk of the keyword of XMP and the bytes
	// of b after it.
	xmpWith := func(b ...[]byte) chunk {
		return chunk{Type: "iTXt", Data: raw(append([][]byte{[]byte("XML:com.adobe.xmp\x00")}, b...)...)}
	}
	tests := []struct {
		name string
		b    []byte
		err  error
	}{
		{"signature", append([]byte("\x89PNG\r\n\x1a\x0a"[:7]+"x"), good[8:]...), FormatError("")},
		{"IHDR not first", file(pqChunk, ihdr, data, end), FormatError("")},
		{"two IHDR", file(ihdr, ihdr, data, end), FormatError("")},
		{"IHDR length", file(chunk{Type: "IHDR", Data: ihdr.Data[:12]}, data, end), FormatError("")},
		{"bit depth", file(pngtest.IHDR(5, 3, pngtest.Format{ColorType: 2, Depth: 4}), data, end), FormatError("")},
		{"zero width", file(pngtest.IHDR(0, 3, f), data, end), FormatError("")},
		{"too many pixels", file(pngtest.IHDR(1<<15, 1<<14, f), data, end), UnsupportedError("")},
		{"CRC", file(ihdr, chunk{Type: "cICP", Data: pqChunk.Data, BadCRC: true}, data, end), FormatError("")},
		{"ancillary CRC", file(ihdr, chunk{Type: "tEXt", Data: []byte("a\x00b"), BadCRC: true}, data, end), FormatError("")},
		{"chunk type", file(ihdr, chunk{Type: "cI1P", Data: pqChunk.Data}, data, end), FormatError("")},
		{"unknown critical chunk", file(ihdr, chunk{Type: "CICP", Data: pqChunk.Data}, data, end), UnsupportedError("")},
		{"no IDAT", file(ihdr, end), FormatError("")},
		{"IDAT not consecutive", file(ihdr, chunk{Type: "IDAT", Data: data.Data[:half]}, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chunk{Type: "IDAT", Data: data.Data[half:]}, end), FormatError("")},
		{"trailing IDAT", file(ihdr, data, chunk{Type: "tEXt", Data: []byte("a\x00b")}, chunk{Type: "IDAT"}, end), FormatError("")},
		{"image data", file(ihdr, chunk{Type: "IDAT", Data: data.Data[:half]}, end), FormatError("")},
		{"indexed without PLTE", file(pngtest.IHDR(5, 3, pngtest.Format{ColorType: 3, Depth: 8}), data, end), FormatError("")},
		{"two PLTE", file(ihdr, plte[0], plte[0], data, end), FormatError("")},
		{"cICP after PLTE", file(ihdr, plte[0], pqChunk, data, end), FormatError("")},
		{"cICP after IDAT", file(ihdr, data, pqChunk, end), FormatError("")},
		{"two cICP", file(ihdr, pqChunk, hlgChunk, data, end), FormatError("")},
		{"two mDCV", file(ihdr, pqChunk, mdcvChunk, mdcvChunk, data, end), FormatError("")},
		{"cICP length", file(ihdr, chunk{Type: "cICP", Data: []byte{9, 16, 0}}, data, end), FormatError("")},
		{"cICP matrix", file(ihdr, cicpChunk(9, 16, 1, 1), data, end), FormatError("")},
		{"cICP range", file(ihdr, cicpChunk(9, 16, 0, 2), data, end), FormatError("")},
		{"mDCV without cICP", file(ihdr, mdcvChunk, data, end), FormatError("")},
		{"mDCV length", file(ihdr, pqChunk, chunk{Type: "mDCV", Data: mdcvChunk.Data[:20]}, data, end), FormatError("")},
		{"mDCV luminance", file(ihdr, pqChunk, chunk{Type: "mDCV", Data: append(slicesClone(mdcvChunk.Data[:16]), pngtest.BE32(1<<31, 5)...)}, data, end), FormatError("")},
		{"cLLI length", file(ihdr, chunk{Type: "cLLI", Data: clliChunk.Data[:4]}, data, end), FormatError("")},
		{"cLLI value", file(ihdr, chunk{Type: "cLLI", Data: pngtest.BE32(1, 1<<31)}, data, end), FormatError("")},
		{"sRGB intent", file(ihdr, chunk{Type: "sRGB", Data: []byte{4}}, data, end), FormatError("")},
		{"sRGB length", file(ihdr, chunk{Type: "sRGB"}, data, end), FormatError("")},
		{"gAMA zero", file(ihdr, chunk{Type: "gAMA", Data: pngtest.BE32(0)}, data, end), FormatError("")},
		{"gAMA value", file(ihdr, chunk{Type: "gAMA", Data: pngtest.BE32(1 << 31)}, data, end), FormatError("")},
		{"cHRM length", file(ihdr, chunk{Type: "cHRM", Data: chrmChunk.Data[:28]}, data, end), FormatError("")},
		{"cHRM value", file(ihdr, chunk{Type: "cHRM", Data: append(slicesClone(chrmChunk.Data[:28]), pngtest.BE32(1<<31)...)}, data, end), FormatError("")},
		{"iCCP empty name", file(ihdr, iccpChunk("", testICC), data, end), FormatError("")},
		{"iCCP leading space", file(ihdr, iccpChunk(" a", testICC), data, end), FormatError("")},
		{"iCCP trailing space", file(ihdr, iccpChunk("a ", testICC), data, end), FormatError("")},
		{"iCCP consecutive spaces", file(ihdr, iccpChunk("a  b", testICC), data, end), FormatError("")},
		{"iCCP control character", file(ihdr, iccpChunk("a\nb", testICC), data, end), FormatError("")},
		{"iCCP name of 80 bytes", file(ihdr, iccpChunk(string(long), testICC), data, end), FormatError("")},
		{"iCCP without separator", file(ihdr, chunk{Type: "iCCP", Data: []byte("abc")}, data, end), FormatError("")},
		{"iCCP without method", file(ihdr, chunk{Type: "iCCP", Data: []byte("abc\x00")}, data, end), FormatError("")},
		{"iCCP method", file(ihdr, chunk{Type: "iCCP", Data: append([]byte("a\x00\x01"), iccpChunk("a", testICC).Data[3:]...)}, data, end), FormatError("")},
		{"iCCP zlib", file(ihdr, chunk{Type: "iCCP", Data: []byte("a\x00\x00garbage")}, data, end), FormatError("")},
		{"iCCP truncated zlib", file(ihdr, chunk{Type: "iCCP", Data: iccpChunk("a", testICC).Data[:12]}, data, end), FormatError("")},
		{"iCCP trailing data", file(ihdr, chunk{Type: "iCCP", Data: append(iccpChunk("a", testICC).Data, 0)}, data, end), FormatError("")},
		{"iCCP empty profile", file(ihdr, iccpChunk("a", nil), data, end), FormatError("")},
		{"iCCP profile too large", file(ihdr, iccpChunk("a", make([]byte, maxMetaSize+1)), data, end), UnsupportedError("")},
		{"second eXIf", file(ihdr, exif, exif, data, end), FormatError("")},
		{"eXIf after IDAT", file(ihdr, data, exif, end), FormatError("")},
		{"eXIf CRC", file(ihdr, bad(exif), data, end), FormatError("")},
		{"eXIf CRC without a byte-order mark", file(ihdr, bad(exifChunk([]byte("Exif\x00\x00"))), data, end), FormatError("")},
		{"eXIf without a byte-order mark", file(ihdr, exifChunk([]byte("II\x00*\x00\x00\x00\x08")), data, end), FormatError("")},
		{"eXIf of JPEG's APP1 segment", file(ihdr, exifChunk(raw([]byte("Exif\x00\x00"), testExif)), data, end), FormatError("")},
		{"eXIf shorter than a byte-order mark", file(ihdr, exifChunk([]byte("MM\x00")), data, end), FormatError("")},
		{"empty eXIf", file(ihdr, exifChunk(nil), data, end), FormatError("")},
		// Exif of more than 16 MiB is rejected before its data is read.
		{"eXIf over 16 MiB", raw(file(ihdr), pngtest.BE32(maxMetaSize+1), []byte("eXIf"), testExif), UnsupportedError("")},
		{"eXIf of 16 MiB cut short", raw(file(ihdr), pngtest.BE32(maxMetaSize), []byte("eXIf"), testExif), io.ErrUnexpectedEOF},
		{"iTXt of XMP of 2^31-1 bytes", raw(file(ihdr, data), pngtest.BE32(maxUint31), []byte("iTXt"), xmpChunk(testXMP).Data), io.ErrUnexpectedEOF},
		{"iTXt of XMP CRC", file(ihdr, bad(xmpChunk(testXMP)), data, end), FormatError("")},
		{"iTXt of XMP without a compression flag", file(ihdr, xmpWith([]byte{0}), data, end), FormatError("")},
		{"iTXt of XMP compression flag", file(ihdr, data, xmpWith([]byte{2, 0, 0, 0}, testXMP), end), FormatError("")},
		{"iTXt of XMP compression method", file(ihdr, data, xmpWith([]byte{1, 1, 0, 0}, deflate(testXMP)), end), FormatError("")},
		{"iTXt of XMP language tag not terminated", file(ihdr, xmpWith([]byte{0, 0}, []byte("en")), data, end), FormatError("")},
		{"iTXt of XMP translated keyword not terminated", file(ihdr, data, xmpWith([]byte{0, 0, 0}, []byte("XMP")), end), FormatError("")},
		{"iTXt of XMP corrupt text", file(ihdr, data, xmpWith([]byte{1, 0, 0, 0, 0x78, 0x9c, 0xff}, deflate(testXMP)[3:]), end), FormatError("")},
		{"iTXt of XMP data after the text", file(ihdr, data, xmpWith([]byte{1, 0, 0, 0}, deflate(testXMP), []byte{0}), end), FormatError("")},
		{"iTXt of compressed XMP over 16 MiB", file(ihdr, xmpWith([]byte{1, 0, 0, 0}, big), data, end), UnsupportedError("")},
		{"iTXt of XMP over 16 MiB", file(ihdr, data, xmpWith([]byte{0, 0, 0, 0}, make([]byte, maxMetaSize+1)), end), UnsupportedError("")},
		// The iTXt chunk of XMP is parsed once every chunk has been
		// checked, so a later chunk error is returned first.
		{"iTXt of XMP before a CRC error", file(ihdr, xmpWith([]byte{2}), data, bad(end)), FormatError("CRC")},
		{"truncated", good[:len(good)-1], io.ErrUnexpectedEOF},
		{"empty", nil, io.ErrUnexpectedEOF},
	}
	// configOK holds the cases whose error is after the header of the
	// first IDAT chunk, which DecodeHDRConfig does not read.
	// DecodeHDRConfig does not parse the iTXt chunk of XMP either, wherever
	// it is.
	configOK := map[string]bool{"IDAT not consecutive": true, "trailing IDAT": true, "image data": true, "cICP after IDAT": true, "truncated": true,
		"eXIf after IDAT": true}
	for _, tt := range tests {
		if strings.HasPrefix(tt.name, "iTXt of ") && !strings.HasSuffix(tt.name, " CRC") {
			configOK[tt.name] = true
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeHDR(bytes.NewReader(tt.b))
			checkErr(t, "DecodeHDR", err, tt.err)
			// DecodeHDRConfig reads only to the first IDAT chunk, and finds
			// what is wrong before it.
			_, cerr := DecodeHDRConfig(bytes.NewReader(tt.b))
			if configOK[tt.name] {
				if cerr != nil {
					t.Errorf("DecodeHDRConfig: %v", cerr)
				}
				return
			}
			checkErr(t, "DecodeHDRConfig", cerr, tt.err)
		})
	}
	if _, err := DecodeHDR(bytes.NewReader(good)); err != nil {
		t.Errorf("DecodeHDR of the file the errors are made from: %v", err)
	}
}

func slicesClone(b []byte) []byte { return append([]byte(nil), b...) }

// checkErr checks that err is want: of the same type for a FormatError or
// an UnsupportedError, with a message that holds the text of want, which
// is usually empty, and errors.Is otherwise.
func checkErr(t *testing.T, what string, err, want error) {
	t.Helper()
	switch w := want.(type) {
	case FormatError, UnsupportedError:
		if reflect.TypeOf(err) != reflect.TypeOf(want) {
			t.Errorf("%s returned %v (%T), want a %T", what, err, err, want)
		} else if s := reflect.ValueOf(w).String(); !strings.Contains(err.Error(), s) {
			t.Errorf("%s returned %v, want an error about %q", what, err, s)
		}
	default:
		if !errors.Is(err, want) {
			t.Errorf("%s returned %v, want %v", what, err, want)
		}
	}
}

// TestDecodeHDRConfigReadsToIDAT checks that DecodeHDRConfig reads no further
// than the header of the first IDAT chunk.
func TestDecodeHDRConfigReadsToIDAT(t *testing.T) {
	b, _ := testFile(rgb16, false, pqChunk, clliChunk)
	i := bytes.Index(b, []byte("IDAT")) + 4
	r := bytes.NewReader(b[:i])
	c, err := DecodeHDRConfig(r)
	if err != nil {
		t.Fatal(err)
	}
	if c.Width != 5 || c.Height != 3 || c.ColorModel != color.RGBA64Model || c.Color.CICP == nil || c.Color.ContentLightLevel == nil {
		t.Errorf("DecodeHDRConfig returned %+v", c)
	}
	if _, err := DecodeHDR(bytes.NewReader(b[:i])); err != io.ErrUnexpectedEOF {
		t.Errorf("DecodeHDR of the same bytes returned %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestDecodeHDRTruncations(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "pq-gray16-clli.png"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tb := range imagetest.Truncations(b) {
		if _, err := DecodeHDR(bytes.NewReader(tb)); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeHDR of %d of %d bytes returned %v, want io.ErrUnexpectedEOF", len(tb), len(b), err)
		}
	}
}

// TestParseICCPErrors checks the iCCP chunks that parseICCP rejects.
func TestParseICCPErrors(t *testing.T) {
	profile := deflate([]byte("profile"))
	long := bytes.Repeat([]byte{'a'}, 80)
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("")},
		{"name not terminated", []byte("ICC profile"), FormatError("")},
		{"name of 80 bytes", cat(long, []byte{0, 0}, profile), FormatError("")},
		{"empty name", cat([]byte{0, 0}, profile), FormatError("")},
		{"leading space", cat([]byte(" a\x00\x00"), profile), FormatError("")},
		{"trailing space", cat([]byte("a \x00\x00"), profile), FormatError("")},
		{"consecutive spaces", cat([]byte("a  b\x00\x00"), profile), FormatError("")},
		{"control character", cat([]byte("a\nb\x00\x00"), profile), FormatError("")},
		{"no-break space", cat([]byte("a\xa0b\x00\x00"), profile), FormatError("")},
		{"no compression method", []byte("a\x00"), FormatError("")},
		{"compression method 1", cat([]byte("a\x00\x01"), profile), FormatError("")},
		{"no zlib datastream", []byte("a\x00\x00"), FormatError("")},
		{"truncated zlib datastream", cat([]byte("a\x00\x00"), profile[:len(profile)-1]), FormatError("")},
		{"wrong checksum", cat([]byte("a\x00\x00"), profile[:len(profile)-1], []byte{profile[len(profile)-1] ^ 1}), FormatError("")},
		{"data after the zlib datastream", cat([]byte("a\x00\x00"), profile, []byte{0}), FormatError("")},
		{"empty profile", cat([]byte("a\x00\x00"), deflate(nil)), FormatError("")},
		{"profile beyond 16 MiB", cat([]byte("a\x00\x00"), deflate(make([]byte, maxMetaSize+1))), UnsupportedError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := parseICCP(tt.data)
			if !sameErrorType(err, tt.want) {
				t.Errorf("parseICCP: %v (%T), want %T", err, err, tt.want)
			}
		})
	}
	name, got, err := parseICCP(cat(long[:79], []byte{0, 0}, deflate(make([]byte, maxMetaSize))))
	if err != nil || name != string(long[:79]) || len(got) != maxMetaSize {
		t.Errorf("parseICCP of a name of 79 bytes and a profile of 16 MiB returned %q, %d bytes, %v", name, len(got), err)
	}
}

// TestParseEXIf checks the eXIf chunks that parseEXIf accepts and
// rejects.
func TestParseEXIf(t *testing.T) {
	for _, data := range [][]byte{[]byte("II*\x00"), []byte("MM\x00*\x00\x00\x00\x08"), append([]byte("II*\x00"), make([]byte, maxMetaSize-4)...)} {
		if got, err := parseEXIf(data); err != nil || !bytes.Equal(got, data) {
			t.Errorf("parseEXIf of %d bytes: %d bytes, %v", len(data), len(got), err)
		}
	}
	for _, tt := range []struct {
		data []byte
		want error
	}{
		{nil, FormatError("")},
		{[]byte("II*"), FormatError("")},
		{[]byte("Exif\x00\x00II*\x00"), FormatError("")},
		{[]byte("MM*\x00"), FormatError("")},
		{append([]byte("II*\x00"), make([]byte, maxMetaSize-3)...), UnsupportedError("")},
	} {
		if _, err := parseEXIf(tt.data); !sameErrorType(err, tt.want) {
			t.Errorf("parseEXIf of %d bytes starting %q: %v, want %T", len(tt.data), tt.data[:min(len(tt.data), 8)], err, tt.want)
		}
	}
}

// TestParseXMP checks the iTXt chunks that parseXMP reads, those of other
// keywords that it skips, and those that it rejects.
func TestParseXMP(t *testing.T) {
	xmp := []byte("<x:xmpmeta/>")
	key := []byte("XML:com.adobe.xmp\x00")
	for _, tt := range []struct {
		name string
		data []byte
		want []byte
	}{
		{"uncompressed", cat(key, []byte{0, 0, 0, 0}, xmp), xmp},
		{"uncompressed with any compression method", cat(key, []byte{0, 9, 0, 0}, xmp), xmp},
		{"language tag and translated keyword", cat(key, []byte{0, 0}, []byte("en\x00XMP\x00"), xmp), xmp},
		{"compressed", cat(key, []byte{1, 0, 0, 0}, deflate(xmp)), xmp},
		{"empty", cat(key, []byte{0, 0, 0, 0}), []byte{}},
		{"16 MiB", cat(key, []byte{0, 0, 0, 0}, make([]byte, maxMetaSize)), make([]byte, maxMetaSize)},
		{"16 MiB compressed", cat(key, []byte{1, 0, 0, 0}, deflate(make([]byte, maxMetaSize))), make([]byte, maxMetaSize)},
	} {
		got, ok, err := parseXMP(tt.data)
		if err != nil || !ok || !bytes.Equal(got, tt.want) {
			t.Errorf("%s: parseXMP returned %d bytes, %v, %v", tt.name, len(got), ok, err)
		}
	}
	for _, data := range [][]byte{
		[]byte("Title\x00\x00\x00\x00\x00a title"),
		[]byte("XML:com.adobe.xmp2\x00\x00\x00\x00\x00"),
		[]byte("xml:com.adobe.xmp\x00\x00\x00\x00\x00"),
		[]byte("Comment\x00\x07"),
	} {
		if got, ok, err := parseXMP(data); err != nil || ok || got != nil {
			t.Errorf("parseXMP(%q) = %q, %v, %v, want a chunk of another keyword", data, got, ok, err)
		}
	}
	long := bytes.Repeat([]byte{'a'}, 80)
	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("")},
		{"keyword not terminated", []byte("XML:com.adobe.xmp"), FormatError("")},
		{"keyword of 80 bytes", cat(long, []byte{0, 0, 0, 0, 0}), FormatError("")},
		{"empty keyword", []byte("\x00\x00\x00\x00\x00"), FormatError("")},
		{"keyword with a leading space", []byte(" XMP\x00\x00\x00\x00\x00"), FormatError("")},
		{"keyword with a control character", []byte("X\tP\x00\x00\x00\x00\x00"), FormatError("")},
		{"no compression flag", key, FormatError("")},
		{"no compression method", cat(key, []byte{0}), FormatError("")},
		{"compression flag 2", cat(key, []byte{2, 0, 0, 0}, xmp), FormatError("")},
		{"compression method 1", cat(key, []byte{1, 1, 0, 0}, deflate(xmp)), FormatError("")},
		{"language tag not terminated", cat(key, []byte{0, 0}, []byte("en")), FormatError("")},
		{"translated keyword not terminated", cat(key, []byte{0, 0, 0}, []byte("XMP")), FormatError("")},
		{"compressed text not zlib", cat(key, []byte{1, 0, 0, 0}, xmp), FormatError("")},
		{"compressed text with data after it", cat(key, []byte{1, 0, 0, 0}, deflate(xmp), []byte{0}), FormatError("")},
		{"text beyond 16 MiB", cat(key, []byte{0, 0, 0, 0}, make([]byte, maxMetaSize+1)), UnsupportedError("")},
		{"compressed text beyond 16 MiB", cat(key, []byte{1, 0, 0, 0}, deflate(make([]byte, maxMetaSize+1))), UnsupportedError("")},
	} {
		if _, _, err := parseXMP(tt.data); !sameErrorType(err, tt.want) {
			t.Errorf("%s: parseXMP: %v (%T), want %T", tt.name, err, err, tt.want)
		}
	}
}

// checkStdError checks that err, which the package returned where
// image/png returned want, is want, or for a FormatError or an
// UnsupportedError of image/png, the package's of the same message.
func checkStdError(t *testing.T, name string, err, want error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	var ok bool
	switch want.(type) {
	case stdpng.FormatError:
		ok = errors.As(err, &fe) && err.Error() == want.Error()
	case stdpng.UnsupportedError:
		ok = errors.As(err, &ue) && err.Error() == want.Error()
	default:
		ok = err == want
	}
	if !ok {
		t.Errorf("%s error = %v (%T), image/png's = %v (%T)", name, err, err, want, want)
	}
}

// TestDecodeLikeImagePNG checks that Decode and DecodeConfig return what
// image/png returns, the samples of an HDR image as they are coded among
// them, and its errors as the package's with the same message.
func TestDecodeLikeImagePNG(t *testing.T) {
	hdr, _ := testFile(rgb16, true, pqChunk, mdcvChunk)
	indexed, _ := testFile(format{ColorType: 3, Depth: 2}, true)
	tests := []struct {
		name string
		data []byte
	}{
		{"PQ", hdr},
		{"indexed with tRNS", indexed},
		{"truncated", hdr[:len(hdr)-20]},
		{"not PNG", []byte("not a PNG file")},
		{"bad colour type", pngFile(ihdr(1, 1, format{ColorType: 1, Depth: 8}), idat(nil), iend())},
		{"bad CRC", append(hdr[:len(hdr)-1:len(hdr)-1], hdr[len(hdr)-1]^1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, werr := stdpng.Decode(bytes.NewReader(tt.data))
			got, err := Decode(bytes.NewReader(tt.data))
			checkStdError(t, "Decode", err, werr)
			if werr == nil && !reflect.DeepEqual(got, want) {
				t.Errorf("Decode returned another image than image/png")
			}
			wc, werr := stdpng.DecodeConfig(bytes.NewReader(tt.data))
			c, err := DecodeConfig(bytes.NewReader(tt.data))
			checkStdError(t, "DecodeConfig", err, werr)
			if !reflect.DeepEqual(c, wc) {
				t.Errorf("DecodeConfig = %+v, image/png's = %+v", c, wc)
			}
		})
	}
}

// TestAnimationColor checks that DecodeAll returns the colour chunks of a
// datastream with and without an acTL chunk as DecodeHDR returns them,
// those of a PQ and an HLG animation among them, that EncodeAll writes
// them back, and that DecodeAll and DecodeAllConfig return a FormatError
// for colour chunks that DecodeHDR rejects, as EncodeAll does for those
// that EncodeHDR rejects, before it writes anything.
//
// Every frame inherits the chunks before the first IDAT chunk, PNG Third
// Edition, Section 11.3.6.3, and Table 7 places the colour chunks before
// PLTE and IDAT but not before fcTL, so colour chunks between the fcTL
// chunk of a default image that is the first frame and its IDAT chunk
// are read as the animation's, and those after IDAT are rejected.
func TestAnimationColor(t *testing.T) {
	s := imagetest.Sequences()[0]
	want := Color{CICP: &CICP{ColorPrimaries: 9, TransferFunction: 16, FullRange: true}, MasteringDisplay: mdcv, ContentLightLevel: clli}
	animated := func(before ...chunk) []byte {
		fx := pngtest.SequenceAnimation(&s, true, 0)
		fx.Before = before
		return fx.File()
	}
	// inserted returns the animation whose default image is the first
	// frame, with cs inserted before its nth chunk of type typ, counted
	// from 0.
	inserted := func(typ string, n int, cs ...chunk) []byte {
		var out []chunk
		for _, c := range chunks(t, pngtest.SequenceAnimation(&s, false, 0).File()) {
			if c.typ == typ {
				if n == 0 {
					out = append(out, cs...)
				}
				n--
			}
			out = append(out, chunk{Type: c.typ, Data: c.data})
		}
		return pngFile(out...)
	}
	hlg := want
	hlg.CICP = &CICP{ColorPrimaries: 9, TransferFunction: 18, FullRange: true}
	still, _ := testFile(rgb16, false, iccpChunk("p", testICC), gamaChunk, chrmChunk)
	tests := []struct {
		name  string
		data  []byte
		color Color
	}{
		{"animated", animated(pqChunk, mdcvChunk, clliChunk), want},
		{"HLG animated", animated(hlgChunk, mdcvChunk, clliChunk), hlg},
		{"between fcTL and IDAT", inserted("IDAT", 0, pqChunk, mdcvChunk, clliChunk), want},
		{"still", still, Color{ICCProfileName: "p", ICCProfile: testICC, Gamma: 45455, Chromaticities: chrm}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := decode(t, tt.data)
			if !reflect.DeepEqual(a.Color, tt.color) {
				t.Fatalf("DecodeAll returned the colour chunks %+v, want %+v", a.Color, tt.color)
			}
			m := decodeHDR(t, tt.data)
			if !reflect.DeepEqual(m.Color, a.Color) {
				t.Errorf("DecodeHDR returned the colour chunks %+v, DecodeAll %+v", m.Color, a.Color)
			}
			if err := samePixels(m.Pixels, a.Default); err != nil {
				t.Errorf("DecodeHDR and DecodeAll decoded other default images: %v", err)
			}
			checkRoundTrip(t, encode(t, a, nil), a)
		})
	}

	for _, tt := range []struct {
		name string
		data []byte
		// msg is part of the error's message, when the test checks it.
		msg string
	}{
		{"cICP after IDAT", inserted("fcTL", 1, pqChunk), "cICP chunk after IDAT"},
		{"cICP and mDCV between fcTL and fdAT", inserted("fdAT", 0, pqChunk, mdcvChunk), "cICP chunk after IDAT"},
		{"cLLI after the last fdAT", inserted("IEND", 0, clliChunk), "cLLI chunk after IDAT"},
		{"mDCV without cICP", animated(mdcvChunk), ""},
		{"cICP matrix coefficients", animated(cicpChunk(9, 16, 1, 1)), ""},
		{"second cICP", animated(pqChunk, hlgChunk), ""},
		{"sRGB rendering intent", animated(chunk{Type: "sRGB", Data: []byte{4}}), ""},
		{"gAMA of 0", animated(chunk{Type: "gAMA", Data: be32(0)}), ""},
		{"cICP after PLTE", pngFile(ihdr(1, 1, format{ColorType: 3, Depth: 8}), chunk{Type: "PLTE", Data: []byte{1, 2, 3}}, pqChunk, idat(deflate([]byte{0, 0})), iend()), "cICP chunk after PLTE"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeAll(bytes.NewReader(tt.data))
			var fe FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), tt.msg) {
				t.Errorf("DecodeAll error = %v, want a FormatError of %q", err, tt.msg)
			}
			if _, cerr := DecodeAllConfig(bytes.NewReader(tt.data)); cerr != err {
				t.Errorf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
			if _, herr := DecodeHDR(bytes.NewReader(tt.data)); herr != err {
				t.Errorf("DecodeHDR error = %v, DecodeAll error = %v", herr, err)
			}
		})
	}

	for _, c := range []Color{
		{MasteringDisplay: mdcv},
		{ICCProfile: testICC},
		{ICCProfileName: "p", ICCProfile: testICC, SRGB: intent(Perceptual)},
		{SRGB: intent(Perceptual), Gamma: 100000},
	} {
		a := &Animation{Config: image.Config{Width: 2, Height: 2}, DefaultIsFrame: true, Frames: []Frame{{Image: gradient(2, 2)}}, Color: c}
		var buf bytes.Buffer
		var fe FormatError
		if err := EncodeAll(&buf, a, nil); !errors.As(err, &fe) || buf.Len() != 0 {
			t.Errorf("EncodeAll of the colour chunks %+v: error %v, %d bytes written; want a FormatError and nothing written", c, err, buf.Len())
		}
	}
}

// TestDecodeHDRChecksAnimation checks that DecodeHDR, which decodes only
// the default image of an APNG datastream, checks the chunks of its
// animation as DecodeAll does, but without DecodeAll's limits on the
// frames, which it does not decode.
func TestDecodeHDRChecksAnimation(t *testing.T) {
	s := imagetest.Sequences()[0]
	fx := pngtest.SequenceAnimation(&s, true, 0)
	good := fx.File()
	cut := func(typ string) []byte {
		// The datastream without its first chunk of type typ.
		cs := chunks(t, good)
		var out []chunk
		removed := false
		for _, c := range cs {
			if c.typ == typ && !removed {
				removed = true
				continue
			}
			out = append(out, chunk{Type: c.typ, Data: c.data})
		}
		return pngFile(out...)
	}
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"missing fdAT", cut("fdAT")},
		{"missing fcTL", cut("fcTL")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := DecodeAll(bytes.NewReader(tt.data))
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("DecodeAll error = %v, want a FormatError", err)
			}
			if _, herr := DecodeHDR(bytes.NewReader(tt.data)); herr != err {
				t.Errorf("DecodeHDR error = %v, DecodeAll error = %v", herr, err)
			}
		})
	}
	// An animation of more frames than DecodeAll decodes.
	many := []chunk{ihdr(1, 1, rgba8), actl(maxFrames+1, 0), fctl(0, control{W: 1, H: 1}), idat(imageData(gradient(1, 1), rgba8))}
	for i := range maxFrames {
		many = append(many, fctl(uint32(1+2*i), control{W: 1, H: 1}), fdat(uint32(2+2*i), nil))
	}
	data := pngFile(append(many, iend())...)
	var ue UnsupportedError
	if _, err := DecodeAll(bytes.NewReader(data)); !errors.As(err, &ue) {
		t.Errorf("DecodeAll of %d frames: error %v, want an UnsupportedError", maxFrames+1, err)
	}
	if _, err := DecodeHDR(bytes.NewReader(data)); err != nil {
		t.Errorf("DecodeHDR of %d frames: %v", maxFrames+1, err)
	}
}
