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

package apng

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"reflect"
	"runtime"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestFormats decodes an animation of partial frames in every colour type
// and bit depth of Table 12, with and without tRNS and Adam7 interlacing,
// and checks each frame against image/png's decoding of the same frame
// written as a still image with the same PLTE and tRNS chunks.
func TestFormats(t *testing.T) {
	depths := map[uint8][]uint8{0: {1, 2, 4, 8, 16}, 2: {8, 16}, 3: {1, 2, 4, 8}, 4: {8, 16}, 6: {8, 16}}
	for _, ct := range []uint8{0, 2, 3, 4, 6} {
		for _, depth := range depths[ct] {
			for _, interlace := range []uint8{0, 1} {
				for _, trns := range []bool{false, true} {
					if trns && (ct == 4 || ct == 6) {
						continue
					}
					f := format{colorType: ct, depth: depth, interlace: interlace}
					t.Run(fmt.Sprintf("ct%d/depth%d/interlace%d/trns=%v", ct, depth, interlace, trns), func(t *testing.T) {
						testFormat(t, f, trns)
					})
				}
			}
		}
	}
}

func testFormat(t *testing.T, f format, trns bool) {
	var before []chunk
	var pal color.Palette
	switch {
	case f.colorType == 3:
		before, pal = paletteChunks(min(1<<f.depth, 200), trns)
	case trns:
		// The transparent colour is the first pixel of the frames, whose
		// samples are those of x = y = 0 at their bit depth.
		c := color.NRGBA64Model.Convert(patterned(image.Rect(0, 0, 1, 1), f, nil, 1).At(0, 0)).(color.NRGBA64)
		sh := 16 - f.depth
		if f.colorType == 0 {
			before = []chunk{{typ: "tRNS", data: []byte{byte(c.R >> sh >> 8), byte(c.R >> sh)}}}
		} else {
			before = []chunk{{typ: "tRNS", data: []byte{
				byte(c.R >> sh >> 8), byte(c.R >> sh), byte(c.G >> sh >> 8), byte(c.G >> sh), byte(c.B >> sh >> 8), byte(c.B >> sh),
			}}}
		}
	}
	fx := &animation{f: f, width: 21, height: 13, before: before, plays: 0, split: 3,
		hidden: patterned(image.Rect(0, 0, 21, 13), f, pal, 0)}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 21, 13), image.Rect(3, 2, 12, 7), image.Rect(20, 12, 21, 13), image.Rect(1, 0, 6, 13)} {
		fx.frames = append(fx.frames, frame{m: patterned(r, f, pal, i+1), delayNum: uint16(i), blend: uint8(i % 2), dispose: uint8(i % 3)})
	}
	a := decode(t, fx.file(t))
	wantModel := color.NRGBAModel
	if f.depth == 16 {
		wantModel = color.NRGBA64Model
	}
	if a.Config.ColorModel != wantModel || a.LoopCount != 0 || a.DefaultIsFrame {
		t.Fatalf("Config %+v, LoopCount %d, DefaultIsFrame %v", a.Config, a.LoopCount, a.DefaultIsFrame)
	}
	ref := func(m image.Image) image.Image {
		t.Helper()
		want, err := png.Decode(bytes.NewReader(still(t, m, f, before)))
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
	check("default image", a.Default, fx.hidden)
	for i, fr := range a.Frames {
		check(fmt.Sprintf("frame %d", i), fr.Image, fx.frames[i].m)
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
			if err := png.Encode(&buf, c.Image); err != nil {
				t.Fatal(err)
			}
			want, err := png.Decode(bytes.NewReader(buf.Bytes()))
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
		// valid, and DecodeAllConfig does not decompress the image data.
		wantBadData
		wantEOF
	)
	m := imagetest.Sequences()[0].Frames[1].Image
	b := m.Bounds()
	w, h := uint32(b.Dx()), uint32(b.Dy())
	data := imageData(t, m, rgba8)
	hdr := ihdr(w, h, rgba8)
	full := control{w: w, h: h}
	part := control{w: 2, h: 3, x: 1, y: 1}
	small := imageData(t, image.NewNRGBA(image.Rect(0, 0, 2, 3)), rgba8)
	gray := format{colorType: 0, depth: 8}
	indexed := format{colorType: 3, depth: 2}
	pix1 := imageData(t, image.NewNRGBA(image.Rect(0, 0, 1, 1)), rgba8)
	bad := func(c chunk) chunk { c.badCRC, c.crc = true, 0x12345678; return c }
	raw := func(b ...[]byte) []byte { return bytes.Join(b, nil) }

	tests := []struct {
		name string
		data []byte
		want kind
	}{
		{"empty", []byte{}, wantEOF},
		{"bad signature", append([]byte("\x89PNG\r\n\x1a\x00"), pngFile(hdr, idat(data), iend())[8:]...), wantFormat},
		{"first chunk not IHDR", pngFile(idat(data), iend()), wantFormat},
		{"IHDR length", pngFile(chunk{typ: "IHDR", data: hdr.data[:12]}, idat(data), iend()), wantFormat},
		{"IHDR CRC", pngFile(bad(hdr), idat(data), iend()), wantFormat},
		{"zero width", pngFile(ihdr(0, h, rgba8), idat(data), iend()), wantFormat},
		{"width over 2^31-1", pngFile(ihdr(1<<31, 1, rgba8), idat(data), iend()), wantFormat},
		{"bit depth", pngFile(ihdr(w, h, format{colorType: 6, depth: 4}), idat(data), iend()), wantFormat},
		{"color type", pngFile(ihdr(w, h, format{colorType: 5, depth: 8}), idat(data), iend()), wantFormat},
		{"compression method", pngFile(chunk{typ: "IHDR", data: append(be32(w, h), 8, 6, 1, 0, 0)}, idat(data), iend()), wantFormat},
		{"filter method", pngFile(chunk{typ: "IHDR", data: append(be32(w, h), 8, 6, 0, 1, 0)}, idat(data), iend()), wantFormat},
		{"interlace method", pngFile(ihdr(w, h, format{colorType: 6, depth: 8, interlace: 2}), idat(data), iend()), wantFormat},
		{"image over 2^28 pixels", pngFile(ihdr(1<<14+1, 1<<14, rgba8), idat(data), iend()), wantUnsupported},
		// 2^28 pixels where an int is 32 bits, whose output buffer of 8
		// bytes per pixel an int cannot index.
		{"image over the largest output buffer", pngFile(ihdr(maxCanvas+1, 1, format{colorType: 6, depth: 16}), idat(data), iend()), wantUnsupported},
		{"second IHDR", pngFile(hdr, hdr, idat(data), iend()), wantFormat},
		{"chunk type", pngFile(hdr, chunk{typ: "ab1d"}, idat(data), iend()), wantFormat},
		{"chunk length over 2^31-1", raw(pngFile(hdr), be32(1<<31), []byte("teXt")), wantFormat},
		// The longest chunks, cut short: their lengths are counted without
		// overflow, and nothing is allocated for the data that is missing.
		{"ancillary chunk of 2^31-1 bytes", raw(pngFile(hdr), be32(maxUint31), []byte("teXt"), data), wantEOF},
		{"IDAT of 2^31-1 bytes", raw(pngFile(hdr), be32(maxUint31), []byte("IDAT"), data), wantEOF},
		{"fdAT of 2^31-1 bytes", raw(pngFile(hdr, actl(1, 0), idat(data), fctl(0, part)), be32(maxUint31), []byte("fdAT"), be32(1), small), wantEOF},
		{"unknown critical chunk", pngFile(hdr, chunk{typ: "CRIT"}, idat(data), iend()), wantUnsupported},
		{"ancillary CRC", pngFile(hdr, bad(chunk{typ: "teXt", data: []byte("a")}), idat(data), iend()), wantFormat},
		{"IDAT CRC", pngFile(hdr, bad(idat(data)), iend()), wantFormat},
		{"IEND CRC", pngFile(hdr, idat(data), bad(iend())), wantFormat},
		{"IEND length", pngFile(hdr, idat(data), chunk{typ: "IEND", data: []byte{0}}), wantFormat},
		{"no IDAT", pngFile(hdr, iend()), wantFormat},
		{"IDAT not consecutive", pngFile(hdr, idat(data[:5]), chunk{typ: "teXt"}, idat(data[5:]), iend()), wantFormat},
		{"no image data", pngFile(hdr, idat(nil), iend()), wantBadData},
		{"too little image data", pngFile(hdr, idat(small), iend()), wantBadData},
		{"too much image data", pngFile(ihdr(2, 2, rgba8), idat(small), iend()), wantBadData},
		{"corrupt image data", pngFile(hdr, idat(append([]byte{0x78, 0x9c, 0xff}, data[3:]...)), iend()), wantBadData},

		{"PLTE in greyscale", pngFile(ihdr(1, 1, gray), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"PLTE length", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: []byte{1, 2, 3, 4}}, idat(pix1), iend()), wantFormat},
		{"PLTE over bit depth", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: make([]byte, 15)}, idat(pix1), iend()), wantFormat},
		{"PLTE missing", pngFile(ihdr(1, 1, indexed), idat(pix1), iend()), wantFormat},
		{"PLTE after IDAT", pngFile(hdr, idat(data), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, iend()), wantFormat},
		{"second PLTE", pngFile(hdr, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(data), iend()), wantFormat},
		{"PLTE after tRNS", pngFile(ihdr(1, 1, format{colorType: 2, depth: 8}), chunk{typ: "tRNS", data: make([]byte, 6)}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS with alpha", pngFile(hdr, chunk{typ: "tRNS", data: make([]byte, 6)}, idat(data), iend()), wantFormat},
		{"tRNS length", pngFile(ihdr(1, 1, gray), chunk{typ: "tRNS", data: make([]byte, 6)}, idat(pix1), iend()), wantFormat},
		{"tRNS before PLTE", pngFile(ihdr(1, 1, indexed), chunk{typ: "tRNS", data: []byte{0}}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS over palette", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, chunk{typ: "tRNS", data: []byte{0, 0}}, idat(pix1), iend()), wantFormat},
		{"tRNS after IDAT", pngFile(ihdr(1, 1, gray), idat(pix1), chunk{typ: "tRNS", data: make([]byte, 2)}, iend()), wantFormat},
		{"second tRNS", pngFile(ihdr(1, 1, gray), chunk{typ: "tRNS", data: make([]byte, 2)}, chunk{typ: "tRNS", data: make([]byte, 2)}, idat(pix1), iend()), wantFormat},

		{"acTL length", pngFile(hdr, chunk{typ: "acTL", data: be32(1)}, fctl(0, full), idat(data), iend()), wantFormat},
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
		{"fcTL length", pngFile(hdr, actl(1, 0), chunk{typ: "fcTL", data: fctl(0, full).data[:25]}, idat(data), iend()), wantFormat},
		{"fcTL CRC", pngFile(hdr, actl(1, 0), bad(fctl(0, full)), idat(data), iend()), wantFormat},
		{"first sequence number", pngFile(hdr, actl(1, 0), fctl(1, full), idat(data), iend()), wantFormat},
		{"sequence gap", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(2, part), fdat(3, small), iend()), wantFormat},
		{"sequence repeated", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(1, small), iend()), wantFormat},
		{"sequence out of order", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(3, small[:4]), fdat(2, small[4:]), iend()), wantFormat},
		{"two fcTL before IDAT", pngFile(hdr, actl(2, 0), fctl(0, full), fctl(1, full), idat(data), iend()), wantFormat},
		{"default frame offset", pngFile(hdr, actl(1, 0), fctl(0, control{w: w - 1, h: h - 1, x: 1, y: 1}), idat(data), iend()), wantFormat},
		{"default frame size", pngFile(hdr, actl(1, 0), fctl(0, control{w: w - 1, h: h}), idat(data), iend()), wantFormat},
		{"frame zero width", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 0, h: 1}), fdat(1, small), iend()), wantFormat},
		{"frame outside", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: w - 1}), fdat(1, small), iend()), wantFormat},
		{"frame offset over 2^31-1", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: 1 << 31}), fdat(1, small), iend()), wantFormat},
		{"frame offset overflow", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: 1<<31 - 1}), fdat(1, small), iend()), wantFormat},
		{"dispose_op", pngFile(hdr, actl(1, 0), fctl(0, control{w: w, h: h, dispose: 3}), idat(data), iend()), wantFormat},
		{"blend_op", pngFile(hdr, actl(1, 0), fctl(0, control{w: w, h: h, blend: 2}), idat(data), iend()), wantFormat},

		{"fdAT without acTL", pngFile(hdr, idat(data), fdat(0, small), iend()), wantFormat},
		{"fdAT before IDAT", pngFile(hdr, actl(1, 0), fctl(0, full), fdat(1, small), idat(data), iend()), wantFormat},
		{"fdAT for the default frame", pngFile(hdr, actl(1, 0), fctl(0, full), idat(data), fdat(1, small), iend()), wantFormat},
		{"fdAT before fcTL", pngFile(hdr, actl(1, 0), idat(data), fdat(0, small), fctl(1, part), iend()), wantFormat},
		{"fdAT length", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), chunk{typ: "fdAT", data: []byte{0, 0, 1}}, iend()), wantFormat},
		{"fdAT CRC", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), bad(fdat(1, small)), iend()), wantFormat},
		{"frame without fdAT", pngFile(hdr, actl(2, 0), idat(data), fctl(0, part), fctl(1, part), fdat(2, small), iend()), wantFormat},
		{"last frame without fdAT", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), iend()), wantFormat},
		{"frame image data", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, data), iend()), wantBadData},
		{"frame image data empty", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, nil), iend()), wantBadData},
		{"frames over 2^28 pixels", pngFile(ihdr(1<<14, 1<<14-1, rgba8), actl(1, 0), idat(data), fctl(0, control{w: 1 << 14, h: 2}), fdat(1, pix1), iend()), wantUnsupported},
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
			case wantBadData:
				if !errors.As(err, &fe) {
					t.Errorf("DecodeAll error = %v, want a FormatError", err)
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
	fx := sequenceAnimation(t, &s, false, 1)
	fx.before = []chunk{{typ: "gAMA", data: be32(45455)}, {typ: "prVt", data: bytes.Repeat([]byte{1}, 5000)}}
	data := fx.file(t)
	// Insert an unknown chunk before IEND too.
	data = append(data[:len(data)-12:len(data)-12], pngFile(chunk{typ: "tEXt", data: []byte("a\x00b")}, iend())[8:]...)
	a := decode(t, data)
	for i, f := range a.Frames {
		if err := samePixels(f.Image, s.Frames[i].Image); err != nil {
			t.Errorf("frame %d: %v", i, err)
		}
	}
}

// TestDecodeAllConfigAllocs checks that DecodeAllConfig allocates the
// same small amount whatever the number and size of the chunks.
func TestDecodeAllConfigAllocs(t *testing.T) {
	big := &animation{f: rgba8, width: 600, height: 400, hidden: gradient(600, 400), split: 40}
	for i := range 20 {
		big.frames = append(big.frames, frame{m: patterned(image.Rect(i, i, 600-i, 400-i), rgba8, nil, i)})
	}
	for name, data := range map[string][]byte{"small": valid(t), "large": big.file(t)} {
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
	rgba16 := format{colorType: 6, depth: 16}
	frames := []chunk{ihdr(side, side-maxFrames/side, rgba8), actl(maxFrames, 0), idat(nil)}
	for i := range uint32(maxFrames) {
		frames = append(frames, fctl(2*i, control{w: 1, h: 1, x: i % side, y: i / side}), fdat(2*i+1, nil))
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

// fuzzMaxPixels is the pixel budget of the decoding fuzz targets: the
// pixels of the images that DecodeAll decodes together with the output
// buffer that Canvases adds, which DecodeAllConfig reports before
// anything is decoded, as a server would check them. A small datastream
// can declare far more, which would only measure image/png's allocation.
const fuzzMaxPixels = 1 << 20

// fuzzCanvasPixels bounds the work of checkCanvases, the output buffer's
// pixels times the number of frames, beyond which a decoded animation is
// assembled by Canvases but not checked against the reference.
const fuzzCanvasPixels = 1 << 16

// addDecodeSeeds adds to f the datastreams that the decoding fuzz targets
// start from: the corpus sequences with the default image as the first
// frame and apart from the animation, an interlaced indexed-colour
// animation with tRNS and every disposal and blending method, and a 16-bit
// greyscale one with alpha.
func addDecodeSeeds(f *testing.F) {
	for _, s := range imagetest.Sequences() {
		f.Add(sequenceAnimation(f, &s, false, 0).file(f))
		fx := sequenceAnimation(f, &s, true, 1)
		fx.frames = fx.frames[:2]
		f.Add(fx.file(f))
	}
	pal, p := paletteChunks(4, true)
	fx := &animation{f: format{colorType: 3, depth: 2, interlace: 1}, width: 9, height: 7, before: pal, split: 2}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 9, 7), image.Rect(2, 1, 7, 6)} {
		fx.frames = append(fx.frames, frame{m: patterned(r, fx.f, p, i), dispose: 2, blend: 1})
	}
	f.Add(fx.file(f))
	g16 := format{colorType: 4, depth: 16}
	f.Add((&animation{f: g16, width: 5, height: 4, frames: []frame{
		{m: patterned(image.Rect(0, 0, 5, 4), g16, nil, 0)},
		{m: patterned(image.Rect(1, 1, 3, 4), g16, nil, 1), blend: 1},
	}}).file(f))
}

// checkDecodeAll checks the properties that DecodeAll and DecodeAllConfig
// document for data, skipping a datastream beyond fuzzMaxPixels: neither
// panics or returns an undocumented error, DecodeAllConfig returns the
// error that DecodeAll returns for the chunks and otherwise describes
// what DecodeAll returns, the default image is the one png.Decode returns,
// the frames are of its type and inside the output buffer, and Canvases
// assembles them as checkCanvases does.
func checkDecodeAll(t *testing.T, data []byte) {
	c, cerr := DecodeAllConfig(bytes.NewReader(data))
	if cerr == nil && c.FramePixels+c.Config.Width*c.Config.Height > fuzzMaxPixels {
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
	if want := configOf(a); c != want {
		t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
	}
	canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
	if a.Default.Bounds() != canvas || len(a.Frames) == 0 {
		t.Fatalf("default image %v on the %v canvas, %d frames", a.Default.Bounds(), canvas, len(a.Frames))
	}
	m, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll succeeded, png.Decode failed: %v", err)
	}
	if reflect.TypeOf(m) != reflect.TypeOf(a.Default) {
		t.Fatalf("default image is %T, png.Decode returned %T", a.Default, m)
	}
	if err := samePixels(a.Default, m); err != nil {
		t.Fatalf("default image and png.Decode: %v", err)
	}
	if a.DefaultIsFrame && a.Frames[0].Image != a.Default {
		t.Fatal("DefaultIsFrame is set and Frames[0].Image is not Default")
	}
	for i, f := range a.Frames {
		if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) {
			t.Fatalf("frame %d has bounds %v on the %v canvas", i, b, canvas)
		}
		if reflect.TypeOf(f.Image) != reflect.TypeOf(a.Default) {
			t.Fatalf("frame %d is %T, the default image %T", i, f.Image, a.Default)
		}
	}
	if uint64(len(a.Frames))*uint64(canvas.Dx()*canvas.Dy()) > fuzzCanvasPixels {
		n := 0
		for range a.Canvases() {
			n++
		}
		if n != len(a.Frames) {
			t.Fatalf("Canvases yielded %d canvases for %d frames", n, len(a.Frames))
		}
		return
	}
	checkCanvases(t, a)
}

// FuzzDecodeAll checks the properties of checkDecodeAll for arbitrary
// bytes.
func FuzzDecodeAll(f *testing.F) {
	addDecodeSeeds(f)
	f.Fuzz(checkDecodeAll)
}

// withCRCs returns a copy of data in which the CRC of every chunk that data
// holds whole, from the first after the signature until one whose Length
// runs past the end, is the CRC of its type and data, Section 5.5.
func withCRCs(data []byte) []byte {
	out := bytes.Clone(data)
	for p := len(signature); p+12 <= len(out); {
		end := uint64(p) + 8 + uint64(binary.BigEndian.Uint32(out[p:]))
		if end+4 > uint64(len(out)) {
			break
		}
		binary.BigEndian.PutUint32(out[end:], crc32.ChecksumIEEE(out[p+4:end]))
		p = int(end) + 4
	}
	return out
}

// FuzzDecodeAllChunks checks the properties of checkDecodeAll for
// arbitrary bytes whose chunks carry valid CRCs. A mutation of a chunk's
// data, such as a field of an acTL or fcTL chunk or the sequence number of
// an fdAT chunk, otherwise fails its CRC before the field is read, so that
// FuzzDecodeAll reaches the checks of the chunk parsers and image/png's
// decoding of the frames only by chance.
func FuzzDecodeAllChunks(f *testing.F) {
	addDecodeSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		checkDecodeAll(t, withCRCs(data))
	})
}
