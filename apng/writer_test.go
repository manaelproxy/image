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
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"reflect"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fromSequence returns s as an Animation, played plays times, with
// durations in milliseconds. When hidden is set, the default image is a
// separate translucent gradient; otherwise it is the first frame.
func fromSequence(s *imagetest.Sequence, hidden bool, plays int) *Animation {
	a := &Animation{Config: image.Config{Width: s.Width, Height: s.Height}, LoopCount: plays, DefaultIsFrame: !hidden}
	if hidden {
		a.Default = gradient(s.Width, s.Height)
	}
	for _, f := range s.Frames {
		fr := Frame{Image: f.Image, DelayNum: uint16(f.DurationMS), DelayDen: 1000, Blend: BlendOver}
		if f.Overwrite {
			fr.Blend = BlendSource
		}
		if f.DisposeBackground {
			fr.Dispose = DisposalBackground
		}
		a.Frames = append(a.Frames, fr)
	}
	return a
}

// encode encodes a with EncodeAll and checks the datastream with
// checkDatastream.
func encode(t testing.TB, a *Animation, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, o); err != nil {
		t.Fatalf("EncodeAll: %v", err)
	}
	checkDatastream(t, buf.Bytes(), a)
	return buf.Bytes()
}

// parsedChunk is a chunk of a datastream, its CRC checked.
type parsedChunk struct {
	typ  string
	data []byte
}

// chunks splits a PNG datastream into its chunks, checking the signature
// and every CRC, Sections 5.2 and 5.5, independently of the package's
// scanner.
func chunks(t testing.TB, data []byte) []parsedChunk {
	t.Helper()
	if !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatalf("no PNG signature")
	}
	var cs []parsedChunk
	for p := data[8:]; len(p) > 0; {
		if len(p) < 12 {
			t.Fatalf("truncated chunk")
		}
		n := binary.BigEndian.Uint32(p)
		if uint64(len(p)) < 12+uint64(n) {
			t.Fatalf("chunk of %d bytes is truncated", n)
		}
		c := parsedChunk{typ: string(p[4:8]), data: p[8 : 8+n]}
		if crc := binary.BigEndian.Uint32(p[8+n:]); crc != crc32.ChecksumIEEE(p[4:8+n]) {
			t.Fatalf("%s chunk has a bad CRC", c.typ)
		}
		cs = append(cs, c)
		p = p[12+n:]
	}
	return cs
}

// checkDatastream checks data, which EncodeAll wrote for a, without the
// package's decoder: the layout of PNG Third Edition, Section 4.9.1,
// Tables 3 and 4, the sequence numbers of Section 4.9.2, the fields of
// IHDR, acTL and fcTL, the metadata chunks of a, in the order that
// EncodeAll documents, and each image against image/png's decoding of the image written
// alone by png.Encode. Each image of data is decoded by image/png, from a
// still datastream of its IHDR, PLTE, tRNS and image data.
func checkDatastream(t testing.TB, data []byte, a *Animation) {
	t.Helper()
	cs := chunks(t, data)
	next := func(typ string) parsedChunk {
		t.Helper()
		if len(cs) == 0 || cs[0].typ != typ {
			got := "the end"
			if len(cs) > 0 {
				got = cs[0].typ
			}
			t.Fatalf("found %s, want %s", got, typ)
		}
		c := cs[0]
		cs = cs[1:]
		return c
	}
	ihdr := next("IHDR").data
	if len(ihdr) != 13 || binary.BigEndian.Uint32(ihdr) != uint32(a.Config.Width) || binary.BigEndian.Uint32(ihdr[4:]) != uint32(a.Config.Height) ||
		ihdr[10] != 0 || ihdr[11] != 0 || ihdr[12] != 0 {
		t.Fatalf("IHDR %x for a %dx%d output buffer", ihdr, a.Config.Width, a.Config.Height)
	}
	if actl := next("acTL").data; !bytes.Equal(actl, be32(uint32(len(a.Frames)), uint32(a.LoopCount))) {
		t.Fatalf("acTL %x, want %d frames and %d plays", actl, len(a.Frames), a.LoopCount)
	}
	if len(a.ICCProfile) != 0 {
		checkICCP(t, next("iCCP").data, a.ICCProfile)
	}
	var head []chunk
	for len(cs) > 0 && (cs[0].typ == "PLTE" || cs[0].typ == "tRNS") {
		head = append(head, chunk{Type: cs[0].typ, Data: cs[0].data})
		cs = cs[1:]
	}
	if len(a.Exif) != 0 {
		if got := next("eXIf").data; !bytes.Equal(got, a.Exif) {
			t.Fatalf("eXIf chunk %q, want %q", got, a.Exif)
		}
	}
	if len(a.XMP) != 0 {
		// Section 11.3.3.1, Table 21: the keyword, compression flag 0,
		// compression method 0, and an empty language tag and translated
		// keyword, each field ended by a null separator, then the text.
		want := append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), a.XMP...)
		if got := next("iTXt").data; !bytes.Equal(got, want) {
			t.Fatalf("iTXt chunk %q, want %q", got, want)
		}
	}
	var seq uint32
	sequence := func(typ string, b []byte) {
		t.Helper()
		if got := binary.BigEndian.Uint32(b); got != seq {
			t.Fatalf("%s chunk has sequence number %d, want %d", typ, got, seq)
		}
		seq++
	}
	control := func(f *Frame) {
		t.Helper()
		b := next("fcTL").data
		sequence("fcTL", b)
		r := f.Image.Bounds()
		want := fctl(0, control{
			W: uint32(r.Dx()), H: uint32(r.Dy()), X: uint32(r.Min.X), Y: uint32(r.Min.Y),
			DelayNum: f.DelayNum, DelayDen: f.DelayDen, Dispose: uint8(f.Dispose), Blend: uint8(f.Blend),
		}).Data
		if !bytes.Equal(b[4:], want[4:]) {
			t.Fatalf("fcTL %x, want %x", b[4:], want[4:])
		}
	}
	check := func(name string, src image.Image, img []byte) {
		t.Helper()
		b := src.Bounds()
		h := bytes.Clone(ihdr)
		binary.BigEndian.PutUint32(h, uint32(b.Dx()))
		binary.BigEndian.PutUint32(h[4:], uint32(b.Dy()))
		cs := append([]chunk{{Type: "IHDR", Data: h}}, head...)
		got, err := png.Decode(bytes.NewReader(pngFile(append(cs, idat(img), iend())...)))
		if err != nil {
			t.Fatalf("%s: image/png: %v", name, err)
		}
		if err := samePixels(translated(got, b.Min), alone(t, src)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}

	frames := a.Frames
	def := a.Default
	if a.DefaultIsFrame {
		control(&frames[0])
		def = frames[0].Image
		frames = frames[1:]
	}
	var img []byte
	for len(cs) > 0 && cs[0].typ == "IDAT" {
		img = append(img, next("IDAT").data...)
	}
	check("default image", def, img)
	for i := range frames {
		control(&frames[i])
		img = img[:0]
		for len(cs) > 0 && cs[0].typ == "fdAT" {
			b := next("fdAT").data
			sequence("fdAT", b)
			img = append(img, b[4:]...)
		}
		check(fmt.Sprintf("frame %d", len(a.Frames)-len(frames)+i), frames[i].Image, img)
	}
	if next("IEND"); len(cs) > 0 {
		t.Fatalf("%s chunk after IEND", cs[0].typ)
	}
}

// checkICCP checks that data is the data of an iCCP chunk of the profile
// name "ICC profile" and the ICC profile icc, Section 11.3.2.3, which it
// decompresses with compress/zlib.
func checkICCP(t testing.TB, data, icc []byte) {
	t.Helper()
	head := []byte("ICC profile\x00\x00")
	if !bytes.HasPrefix(data, head) {
		t.Fatalf("iCCP chunk starts %q, want %q", data[:min(len(data), len(head))], head)
	}
	zr, err := zlib.NewReader(bytes.NewReader(data[len(head):]))
	if err != nil {
		t.Fatalf("iCCP chunk: %v", err)
	}
	got, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("iCCP chunk: %v", err)
	}
	if !bytes.Equal(got, icc) {
		t.Fatalf("iCCP chunk holds the profile %q, want %q", got, icc)
	}
}

// alone returns what image/png decodes for m written alone by png.Encode,
// with m's bounds. A palette of more than 256 colours, which png.Encode
// cannot write, is converted to *image.NRGBA first, as EncodeAll converts
// it.
func alone(t testing.TB, m image.Image) image.Image {
	t.Helper()
	if p, ok := m.(*image.Paletted); ok && len(p.Palette) > 256 {
		n := image.NewNRGBA(p.Rect)
		for y := p.Rect.Min.Y; y < p.Rect.Max.Y; y++ {
			for x := p.Rect.Min.X; x < p.Rect.Max.X; x++ {
				n.Set(x, y, p.At(x, y))
			}
		}
		m = n
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, m); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	d, err := png.Decode(&buf)
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	return translated(d, m.Bounds().Min)
}

// checkRoundTrip checks that DecodeAll returns a's fields, metadata and
// frames for data, each frame with the colours of alone, and that image/png reads
// the default image.
func checkRoundTrip(t *testing.T, data []byte, a *Animation) *Animation {
	t.Helper()
	got := decode(t, data)
	checkMetadata(t, got, a.ICCProfile, a.Exif, a.XMP)
	if got.Config.Width != a.Config.Width || got.Config.Height != a.Config.Height || got.LoopCount != a.LoopCount ||
		got.DefaultIsFrame != a.DefaultIsFrame || len(got.Frames) != len(a.Frames) {
		t.Fatalf("DecodeAll returned %dx%d, %d plays, DefaultIsFrame %v and %d frames, want %dx%d, %d, %v and %d",
			got.Config.Width, got.Config.Height, got.LoopCount, got.DefaultIsFrame, len(got.Frames),
			a.Config.Width, a.Config.Height, a.LoopCount, a.DefaultIsFrame, len(a.Frames))
	}
	for i, f := range got.Frames {
		src := &a.Frames[i]
		if f.DelayNum != src.DelayNum || f.DelayDen != src.DelayDen || f.Blend != src.Blend || f.Dispose != src.Dispose {
			t.Fatalf("frame %d: %d/%d, blend %d, dispose %d, want %d/%d, %d, %d", i,
				f.DelayNum, f.DelayDen, f.Blend, f.Dispose, src.DelayNum, src.DelayDen, src.Blend, src.Dispose)
		}
		if err := samePixels(translated(f.Image, image.Point{}), alone(t, src.Image)); err != nil {
			t.Fatalf("frame %d: %v", i, err)
		}
	}
	def := a.Default
	if a.DefaultIsFrame {
		def = a.Frames[0].Image
	}
	m, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("image/png: %v", err)
	}
	want := alone(t, def)
	if err := samePixels(translated(m, want.Bounds().Min), want); err != nil {
		t.Fatalf("image/png's default image: %v", err)
	}
	return got
}

// TestEncodeAllSequences encodes the corpus sequences, with the default
// image as the first frame and outside the animation, and checks the
// datastream, what DecodeAll returns for it and the canvases it assembles
// against the reference assembly of imagetest.
func TestEncodeAllSequences(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hidden=%v", s.Name, hidden), func(t *testing.T) {
				a := fromSequence(&s, hidden, 3)
				got := checkRoundTrip(t, encode(t, a, nil), a)
				want := s.Canvases()
				cs := canvases(got)
				if len(cs) != len(want) {
					t.Fatalf("%d canvases, want %d", len(cs), len(want))
				}
				for i := range cs {
					if err := samePixels(cs[i], want[i]); err != nil {
						t.Fatalf("canvas %d: %v", i, err)
					}
				}
			})
		}
	}
}

// palettedImage returns an image of r in p whose indices cycle through
// the palette from seed.
func palettedImage(r image.Rectangle, p color.Palette, seed int) *image.Paletted {
	m := image.NewPaletted(r, p)
	for i := range m.Pix {
		m.Pix[i] = uint8((i*5 + seed) % len(p))
	}
	return m
}

// testPalette returns a palette of n colours, translucent ones from the
// second when translucent is set.
func testPalette(n int, translucent bool) color.Palette {
	p := make(color.Palette, n)
	for i := range p {
		c := color.NRGBA{uint8(i * 53), uint8(255 - i*7), uint8(i * 3), 0xff}
		if translucent && i > 0 {
			c.A = uint8(255 - i)
		}
		p[i] = c
	}
	return p
}

// images returns a test image of each kind, of r.
func images(r image.Rectangle) map[string]image.Image {
	gray := image.NewGray(r)
	gray16 := image.NewGray16(r)
	rgba := image.NewRGBA(r)
	rgbaT := image.NewRGBA(r)
	nrgba := image.NewNRGBA(r)
	nrgbaT := image.NewNRGBA(r)
	nrgba64 := image.NewNRGBA64(r)
	nrgba64T := image.NewNRGBA64(r)
	rgba64 := image.NewRGBA64(r)
	alpha := image.NewAlpha(r)
	alpha16 := image.NewAlpha16(r)
	cmyk := image.NewCMYK(r)
	ycbcr := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := uint8(x*31 + y*17)
			w := uint16(x*0x1357 + y*0x2468)
			a := uint8(x*7 + y*11)
			gray.SetGray(x, y, color.Gray{v})
			gray16.SetGray16(x, y, color.Gray16{w})
			rgba.SetRGBA(x, y, color.RGBA{v, ^v, v / 2, 0xff})
			rgbaT.SetRGBA(x, y, color.RGBA{v / 2 & a, v / 3 & a, a / 4, a})
			nrgba.SetNRGBA(x, y, color.NRGBA{v, ^v, v / 3, 0xff})
			nrgbaT.SetNRGBA(x, y, color.NRGBA{v, ^v, v / 3, a})
			nrgba64.SetNRGBA64(x, y, color.NRGBA64{w, ^w, w / 3, 0xffff})
			nrgba64T.SetNRGBA64(x, y, color.NRGBA64{w, ^w, w / 3, w | 1})
			rgba64.SetRGBA64(x, y, color.RGBA64{w / 2, w / 3, w / 4, w | 0x8000})
			alpha.SetAlpha(x, y, color.Alpha{a})
			alpha16.SetAlpha16(x, y, color.Alpha16{w})
			cmyk.SetCMYK(x, y, color.CMYK{v, ^v, a, v / 4})
		}
	}
	for i := range ycbcr.Y {
		ycbcr.Y[i] = uint8(i * 13)
	}
	for i := range ycbcr.Cb {
		ycbcr.Cb[i], ycbcr.Cr[i] = uint8(i*29), uint8(255-i*3)
	}
	return map[string]image.Image{
		"gray": gray, "gray16": gray16, "rgba": rgba, "rgba-translucent": rgbaT,
		"nrgba": nrgba, "nrgba-translucent": nrgbaT, "nrgba64": nrgba64, "nrgba64-translucent": nrgba64T,
		"rgba64": rgba64, "alpha": alpha, "alpha16": alpha16, "cmyk": cmyk, "ycbcr": ycbcr,
		"paletted2":         palettedImage(r, testPalette(2, false), 0),
		"paletted4":         palettedImage(r, testPalette(4, true), 1),
		"paletted16":        palettedImage(r, testPalette(16, false), 2),
		"paletted200":       palettedImage(r, testPalette(200, true), 3),
		"paletted200-other": palettedImage(r, testPalette(200, false), 4),
		"paletted300":       palettedImage(r, testPalette(300, false), 5),
	}
}

// TestEncodeAllFormats encodes animations of images of every kind, alone
// and mixed, and checks the colour type and bit depth that EncodeAll
// chooses, that every image keeps the colours image/png gives it alone,
// and that an image alone is written as png.Encode writes it.
func TestEncodeAllFormats(t *testing.T) {
	tests := []struct {
		kinds     []string
		ct, depth uint8
	}{
		{[]string{"paletted2"}, 3, 1},
		{[]string{"paletted4", "paletted4"}, 3, 2},
		{[]string{"paletted16"}, 3, 4},
		{[]string{"paletted200", "paletted200"}, 3, 8},
		{[]string{"paletted200", "paletted200-other"}, 6, 8},
		{[]string{"paletted16", "paletted2"}, 2, 8},
		{[]string{"paletted300"}, 2, 8},
		{[]string{"gray"}, 0, 8},
		{[]string{"gray16"}, 0, 16},
		{[]string{"gray", "gray16"}, 0, 16},
		{[]string{"gray", "paletted16"}, 2, 8},
		{[]string{"gray", "nrgba"}, 2, 8},
		{[]string{"gray", "nrgba-translucent"}, 6, 8},
		{[]string{"rgba"}, 2, 8},
		{[]string{"rgba-translucent"}, 6, 8},
		{[]string{"nrgba", "rgba", "nrgba-translucent", "paletted4"}, 6, 8},
		{[]string{"alpha"}, 6, 8},
		{[]string{"nrgba64"}, 2, 16},
		{[]string{"nrgba64-translucent", "nrgba64", "gray"}, 6, 16},
		{[]string{"rgba64"}, 6, 16},
		{[]string{"alpha16", "rgba"}, 6, 16},
		{[]string{"cmyk"}, 2, 16},
		{[]string{"ycbcr", "rgba", "gray16", "paletted16"}, 2, 16},
		{[]string{"gray16", "rgba-translucent", "paletted4", "nrgba64"}, 6, 16},
	}
	canvas := image.Rect(0, 0, 13, 9)
	regions := []image.Rectangle{canvas, image.Rect(2, 1, 9, 8), image.Rect(12, 8, 13, 9), image.Rect(0, 3, 13, 6)}
	for _, tt := range tests {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/hidden=%v", tt.kinds, hidden), func(t *testing.T) {
				a := &Animation{Config: image.Config{Width: canvas.Dx(), Height: canvas.Dy()}, DefaultIsFrame: !hidden}
				kinds := tt.kinds
				if hidden {
					a.Default = images(canvas)[kinds[0]]
					// The first frame is not the default image, and need
					// not cover the output buffer.
					kinds = append(kinds[1:], kinds[0])
				}
				for i, k := range kinds {
					a.Frames = append(a.Frames, Frame{Image: images(regions[i%len(regions)])[k], DelayNum: uint16(i)})
				}
				data := encode(t, a, nil)
				ihdr := chunks(t, data)[0].data
				if ihdr[9] != tt.ct || ihdr[8] != tt.depth {
					t.Fatalf("colour type %d, bit depth %d, want %d and %d", ihdr[9], ihdr[8], tt.ct, tt.depth)
				}
				checkRoundTrip(t, data, a)
				if len(tt.kinds) > 1 || hidden || tt.kinds[0] == "paletted300" {
					return
				}
				// An image alone is written as png.Encode writes it.
				var buf bytes.Buffer
				if err := png.Encode(&buf, images(canvas)[tt.kinds[0]]); err != nil {
					t.Fatal(err)
				}
				var want []parsedChunk
				for _, c := range chunks(t, buf.Bytes()) {
					if c.typ != "IDAT" {
						want = append(want, c)
					}
				}
				var got []parsedChunk
				for _, c := range chunks(t, data) {
					if c.typ != "IDAT" && c.typ != "acTL" && c.typ != "fcTL" {
						got = append(got, c)
					}
				}
				if fmt.Sprint(got) != fmt.Sprint(want) {
					t.Fatalf("chunks %v, png.Encode writes %v", got, want)
				}
			})
		}
	}
}

// TestEncodeAllFields checks that the fields of acTL and fcTL are written
// as they are given, including the delay denominator of 0 and the
// disposal and blending methods that Canvases interprets.
func TestEncodeAllFields(t *testing.T) {
	canvas := image.Rect(0, 0, 4, 4)
	for _, plays := range []int{0, 1, maxUint31} {
		a := &Animation{Config: image.Config{Width: 4, Height: 4}, LoopCount: plays, DefaultIsFrame: true}
		for i, f := range []Frame{
			{DelayNum: 0, DelayDen: 0, Blend: BlendSource, Dispose: DisposalPrevious},
			{DelayNum: 7, DelayDen: 0, Blend: BlendOver, Dispose: DisposalBackground},
			{DelayNum: 65535, DelayDen: 65535, Blend: BlendOver, Dispose: DisposalNone},
			{DelayNum: 1, DelayDen: 3, Blend: BlendSource, Dispose: DisposalPrevious},
		} {
			r := canvas
			if i > 0 {
				r = image.Rect(i-1, i-1, i+1, 4)
			}
			f.Image = solid(r, color.NRGBA{uint8(i * 60), 0x80, 0xff, uint8(0x40 * (i + 1))})
			a.Frames = append(a.Frames, f)
		}
		checkRoundTrip(t, encode(t, a, nil), a)
	}
}

// TestEncodeAllDefaultIgnored checks that Default is ignored when the
// default image is the first frame, and that an image of the size of the
// output buffer serves as the default image wherever its bounds are.
func TestEncodeAllDefaultIgnored(t *testing.T) {
	m := gradient(6, 5)
	a := &Animation{Config: image.Config{Width: 6, Height: 5}, DefaultIsFrame: true, Frames: []Frame{{Image: m}}}
	want := encode(t, a, nil)
	a.Default = image.NewGray16(image.Rect(0, 0, 1, 1))
	if got := encode(t, a, nil); !bytes.Equal(got, want) {
		t.Errorf("Default changed the datastream of an animation whose default image is the first frame")
	}

	shifted := &image.NRGBA{Pix: m.Pix, Stride: m.Stride, Rect: m.Rect.Add(image.Pt(-3, 7))}
	a = &Animation{Config: image.Config{Width: 6, Height: 5}, Default: shifted, Frames: []Frame{{Image: m}}}
	got := checkRoundTrip(t, encode(t, a, nil), a)
	if err := samePixels(got.Default, m); err != nil {
		t.Errorf("default image: %v", err)
	}
}

// TestEncodeAllChunkSize checks that image data longer than maxChunkData
// is split over several IDAT and fdAT chunks, which DecodeAll joins.
func TestEncodeAllChunkSize(t *testing.T) {
	const w, h = 600, 600
	a := &Animation{Config: image.Config{Width: w, Height: h}, Default: gradient(w, h),
		Frames: []Frame{{Image: gradient(w, h)}, {Image: solid(image.Rect(1, 1, 3, 3), color.NRGBA{A: 0xff})}}}
	data := encode(t, a, &Options{CompressionLevel: png.NoCompression})
	n := map[string]int{}
	for _, c := range chunks(t, data) {
		n[c.typ]++
		if c.typ == "IDAT" && len(c.data) > maxChunkData || c.typ == "fdAT" && len(c.data) > maxChunkData+4 {
			t.Errorf("%s chunk of %d bytes", c.typ, len(c.data))
		}
	}
	if n["IDAT"] < 2 || n["fdAT"] < 3 {
		t.Errorf("%d IDAT and %d fdAT chunks, want at least 2 and 3", n["IDAT"], n["fdAT"])
	}
	checkRoundTrip(t, data, a)
}

// TestEncodeAllCompressionLevel checks that the compression level is
// passed to image/png, and that every level decodes to the same frames.
func TestEncodeAllCompressionLevel(t *testing.T) {
	s := imagetest.Sequences()[0]
	sizes := map[png.CompressionLevel]int{}
	for _, l := range []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression} {
		a := fromSequence(&s, false, 0)
		data := encode(t, a, &Options{CompressionLevel: l})
		checkRoundTrip(t, data, a)
		sizes[l] = len(data)
	}
	if sizes[png.NoCompression] <= sizes[png.BestSpeed] || sizes[png.BestCompression] > sizes[png.BestSpeed] {
		t.Errorf("sizes by compression level: %v", sizes)
	}
	a := fromSequence(&s, false, 0)
	if got, want := encode(t, a, &Options{}), encode(t, a, nil); !bytes.Equal(got, want) {
		t.Errorf("zero Options and nil Options wrote different datastreams")
	}
}

// Metadata that the metadata tests write: an ICC profile, which is not
// parsed, big-endian Exif of a TIFF header and an empty IFD, and an XMP
// packet with a character outside ASCII.
var (
	testICCProfile = []byte("an ICC profile, which is not parsed")
	testExif       = []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")
	testXMP        = []byte(`<?xpacket begin="\ufeff" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"/><?xpacket end="w"?>`)
)

// TestEncodeAllMetadata encodes animations of indexed colour with a tRNS
// chunk, greyscale and truecolour, with the default image in and out of
// the animation, with each item of metadata alone and all of them, and
// checks that the datastream holds them, in the order that EncodeAll
// documents, that DecodeAll returns them, and that DecodeAll and
// image/png read the rest as they read the datastream without metadata. Empty fields write the datastream without
// metadata byte for byte.
func TestEncodeAllMetadata(t *testing.T) {
	p := testPalette(5, true)
	r := image.Rect(0, 0, 6, 4)
	formats := []struct {
		name   string
		images [2]image.Image
	}{
		{"indexed", [2]image.Image{palettedImage(r, p, 1), palettedImage(image.Rect(1, 1, 4, 3), p, 2)}},
		{"greyscale", [2]image.Image{images(r)["gray16"], images(image.Rect(2, 0, 5, 4))["gray"]}},
		{"truecolour", [2]image.Image{gradient(6, 4), solid(image.Rect(1, 1, 3, 3), color.NRGBA{0x10, 0x80, 0xf0, 0x40})}},
	}
	cases := []struct {
		name           string
		icc, exif, xmp []byte
	}{
		{"icc", testICCProfile, nil, nil},
		{"exif", nil, testExif, nil},
		{"xmp", nil, nil, testXMP},
		{"all", testICCProfile, testExif, testXMP},
	}
	for _, f := range formats {
		for _, hidden := range []bool{false, true} {
			a := &Animation{Config: image.Config{Width: 6, Height: 4}, DefaultIsFrame: !hidden,
				Frames: []Frame{{Image: f.images[0], DelayNum: 1}, {Image: f.images[1], DelayNum: 2, Blend: BlendOver}}}
			if hidden {
				a.Default = gradient(6, 4)
				if f.name != "truecolour" {
					a.Default = f.images[0]
				}
			}
			name := fmt.Sprintf("%s/hidden=%v", f.name, hidden)
			plain := encode(t, a, nil)
			t.Run(name+"/empty", func(t *testing.T) {
				a := *a
				a.ICCProfile, a.Exif, a.XMP = []byte{}, []byte{}, []byte{}
				if got := encode(t, &a, nil); !bytes.Equal(got, plain) {
					t.Errorf("empty metadata changed the datastream")
				}
			})
			for _, c := range cases {
				t.Run(name+"/"+c.name, func(t *testing.T) {
					a := *a
					a.ICCProfile, a.Exif, a.XMP = c.icc, c.exif, c.xmp
					data := encode(t, &a, nil)
					got := checkRoundTrip(t, data, &a)
					got.ICCProfile, got.Exif, got.XMP = nil, nil, nil
					want := decode(t, plain)
					if !reflect.DeepEqual(got, want) {
						t.Errorf("DecodeAll returned a different animation from the datastream without metadata")
					}
				})
			}
		}
	}
}

// TestEncodeAllMetadataCompressionLevel checks that the ICC profile is
// compressed at the compression level of the options.
func TestEncodeAllMetadataCompressionLevel(t *testing.T) {
	icc := bytes.Repeat(testICCProfile, 100)
	a := &Animation{Config: image.Config{Width: 2, Height: 2}, DefaultIsFrame: true,
		Frames: []Frame{{Image: gradient(2, 2)}}, ICCProfile: icc}
	sizes := map[png.CompressionLevel]int{}
	for _, l := range []png.CompressionLevel{png.NoCompression, png.BestCompression} {
		for _, c := range chunks(t, encode(t, a, &Options{CompressionLevel: l})) {
			if c.typ == "iCCP" {
				sizes[l] = len(c.data)
			}
		}
	}
	if sizes[png.NoCompression] <= len(icc) || sizes[png.BestCompression] >= len(icc)/10 {
		t.Errorf("iCCP chunk sizes by compression level %v for a profile of %d bytes", sizes, len(icc))
	}
}

// TestEncodeAllMetadataErrors checks that metadata that EncodeAll cannot
// write returns a FormatError, and metadata of more than 16 MiB an
// UnsupportedError, before anything is written, and that 16 MiB is
// written.
func TestEncodeAllMetadataErrors(t *testing.T) {
	const maxSize = 1 << 24
	ok := func() *Animation {
		return &Animation{Config: image.Config{Width: 2, Height: 2}, DefaultIsFrame: true, Frames: []Frame{{Image: gradient(2, 2)}}}
	}
	exif := func(n int) []byte { return append([]byte("II*\x00"), make([]byte, n-4)...) }
	xmp := func(n int) []byte { return bytes.Repeat([]byte{'x'}, n) }
	tests := []struct {
		name        string
		modify      func(a *Animation)
		unsupported bool
	}{
		{"Exif of JPEG's APP1 segment", func(a *Animation) { a.Exif = append([]byte("Exif\x00\x00"), testExif...) }, false},
		{"Exif without a byte-order mark", func(a *Animation) { a.Exif = []byte("II\x00*\x00\x00\x00\x08") }, false},
		{"Exif shorter than a byte-order mark", func(a *Animation) { a.Exif = []byte("MM\x00") }, false},
		{"XMP not UTF-8", func(a *Animation) { a.XMP = []byte("<x:xmpmeta>\xff</x:xmpmeta>") }, false},
		{"XMP with a null byte", func(a *Animation) { a.XMP = []byte("<x:xmpmeta>\x00</x:xmpmeta>") }, false},
		{"ICC profile beyond 16 MiB", func(a *Animation) { a.ICCProfile = make([]byte, maxSize+1) }, true},
		{"Exif beyond 16 MiB", func(a *Animation) { a.Exif = exif(maxSize + 1) }, true},
		{"XMP beyond 16 MiB", func(a *Animation) { a.XMP = xmp(maxSize + 1) }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := ok()
			tt.modify(a)
			var buf bytes.Buffer
			err := EncodeAll(&buf, a, nil)
			var fe FormatError
			var ue UnsupportedError
			if tt.unsupported && !errors.As(err, &ue) || !tt.unsupported && !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("EncodeAll: error %v (%T), %d bytes written; want an UnsupportedError %v and nothing written", err, err, buf.Len(), tt.unsupported)
			}
		})
	}
	t.Run("16 MiB", func(t *testing.T) {
		a := ok()
		a.ICCProfile, a.Exif, a.XMP = make([]byte, maxSize), exif(maxSize), xmp(maxSize)
		checkRoundTrip(t, encode(t, a, &Options{CompressionLevel: png.BestSpeed}), a)
	})
}

// beyondUint31 is 2^31, the first value beyond a PNG four-byte unsigned
// integer, where an int holds it, and a negative value, as invalid,
// where it does not.
var beyondUint31 = func() int { n := int64(maxUint31) + 1; return int(n) }()

// TestEncodeAllErrors checks that every animation that EncodeAll cannot
// write returns a FormatError before anything is written.
func TestEncodeAllErrors(t *testing.T) {
	ok := func() *Animation {
		return &Animation{Config: image.Config{Width: 8, Height: 6}, Default: gradient(8, 6),
			Frames: []Frame{{Image: solid(image.Rect(2, 2, 5, 5), color.NRGBA{A: 0xff})}}}
	}
	empty := image.NewPaletted(image.Rect(0, 0, 8, 6), color.Palette{})
	beyond := image.NewPaletted(image.Rect(0, 0, 8, 6), testPalette(3, false))
	beyond.Pix[47] = 3
	tests := []struct {
		name   string
		modify func(a *Animation) *Animation
	}{
		{"nil animation", func(*Animation) *Animation { return nil }},
		{"no frames", func(a *Animation) *Animation { a.Frames = nil; return a }},
		{"zero width", func(a *Animation) *Animation { a.Config.Width = 0; return a }},
		{"negative height", func(a *Animation) *Animation { a.Config.Height = -1; return a }},
		{"width beyond 2^31-1", func(a *Animation) *Animation { a.Config.Width = beyondUint31; return a }},
		{"negative loop count", func(a *Animation) *Animation { a.LoopCount = -1; return a }},
		{"loop count beyond 2^31-1", func(a *Animation) *Animation { a.LoopCount = beyondUint31; return a }},
		{"nil default image", func(a *Animation) *Animation { a.Default = nil; return a }},
		{"small default image", func(a *Animation) *Animation { a.Default = gradient(8, 5); return a }},
		{"nil frame image", func(a *Animation) *Animation { a.Frames[0].Image = nil; return a }},
		{"empty frame", func(a *Animation) *Animation { a.Frames[0].Image = image.NewNRGBA(image.Rect(2, 2, 2, 5)); return a }},
		{"frame outside", func(a *Animation) *Animation {
			a.Frames[0].Image = solid(image.Rect(6, 4, 9, 6), color.NRGBA{})
			return a
		}},
		{"frame at negative offset", func(a *Animation) *Animation {
			a.Frames[0].Image = solid(image.Rect(-1, 0, 3, 3), color.NRGBA{})
			return a
		}},
		{"undefined blend", func(a *Animation) *Animation { a.Frames[0].Blend = 2; return a }},
		{"undefined dispose", func(a *Animation) *Animation { a.Frames[0].Dispose = 3; return a }},
		{"default frame not covering", func(a *Animation) *Animation { a.DefaultIsFrame = true; return a }},
		{"default frame offset", func(a *Animation) *Animation {
			a.DefaultIsFrame = true
			a.Frames[0].Image = &image.NRGBA{Pix: make([]byte, 8*6*4), Stride: 32, Rect: image.Rect(1, 0, 9, 6)}
			a.Config.Width = 9
			return a
		}},
		{"empty palette", func(a *Animation) *Animation { a.Default = empty; return a }},
		{"index beyond palette", func(a *Animation) *Animation { a.Default = beyond; return a }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := EncodeAll(&buf, tt.modify(ok()), nil)
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("EncodeAll: error %v (%T), %d bytes written; want a FormatError and nothing written", err, err, buf.Len())
			}
		})
	}
	var buf bytes.Buffer
	if err := EncodeAll(&buf, ok(), nil); err != nil {
		t.Fatalf("EncodeAll of the valid animation: %v", err)
	}
}

// uniformImage is an image of one colour c and of colour model m, which
// takes no memory for its pixels however large it is.
type uniformImage struct {
	r image.Rectangle
	c color.Color
	m color.Model
}

func (u uniformImage) ColorModel() color.Model { return u.m }
func (u uniformImage) Bounds() image.Rectangle { return u.r }
func (u uniformImage) At(int, int) color.Color { return u.c }

// TestEncodeAllIntLimits checks that EncodeAll returns an UnsupportedError
// for an image too large for an int of 32 bits, rather than letting
// image/png or an allocation panic: a 16-bit image wider than image/png
// can count the bits of a row of, and an 8-bit one that EncodeAll would
// convert to 16 bits into an image that an int cannot index. Where an int
// is 64 bits, no image within PNG's limits is too wide, and one too large
// to convert is too large to test, so the test runs only where an int is
// 32 bits, as in the 386 job in CI.
func TestEncodeAllIntLimits(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skipf("an int of %d bits holds every image this test could encode", strconv.IntSize)
	}
	translucent := color.NRGBA{0x10, 0x20, 0x30, 0x80}
	translucent64 := color.NRGBA64{0x1000, 0x2000, 0x3000, 0x8000}
	tests := []struct {
		name string
		a    *Animation
	}{
		{"wider than 2^25-1", &Animation{
			Config: image.Config{Width: maxWidth + 1, Height: 1}, DefaultIsFrame: true,
			Frames: []Frame{{Image: uniformImage{image.Rect(0, 0, maxWidth+1, 1), translucent64, color.NRGBA64Model}}},
		}},
		// The 8-bit frame is converted to 16 bits for the other frame, 8
		// bytes for each of its 2^29 pixels.
		{"converted beyond 2^31-1 bytes", &Animation{
			Config: image.Config{Width: 1 << 13, Height: 1 << 16}, DefaultIsFrame: true,
			Frames: []Frame{
				{Image: uniformImage{image.Rect(0, 0, 1<<13, 1<<16), translucent, color.NRGBAModel}},
				{Image: image.NewNRGBA64(image.Rect(0, 0, 1, 1))},
			},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := EncodeAll(io.Discard, tt.a, nil)
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Errorf("EncodeAll: error %v (%T), want an UnsupportedError", err, err)
			}
		})
	}
}

// failingWriter accepts n bytes and then returns err.
type failingWriter struct {
	n   int
	err error
}

func (w *failingWriter) Write(b []byte) (int, error) {
	if len(b) > w.n {
		k := w.n
		w.n = 0
		return k, w.err
	}
	w.n -= len(b)
	return len(b), nil
}

// TestEncodeAllWriterError checks that an error from the writer, wherever
// it happens, is returned as is.
func TestEncodeAllWriterError(t *testing.T) {
	const w, h = 300, 200
	a := &Animation{Config: image.Config{Width: w, Height: h}, Default: gradient(w, h),
		Frames: []Frame{{Image: gradient(w, h)}, {Image: gradient(w, h)}}}
	var full bytes.Buffer
	if err := EncodeAll(&full, a, &Options{CompressionLevel: png.NoCompression}); err != nil {
		t.Fatal(err)
	}
	errWrite := errors.New("write failed")
	for _, n := range []int{0, 7, 100, 1 << 16, full.Len() / 2, full.Len() - 1} {
		err := EncodeAll(&failingWriter{n: n, err: errWrite}, a, &Options{CompressionLevel: png.NoCompression})
		if err != errWrite {
			t.Errorf("writer failing after %d of %d bytes: error %v, want %v", n, full.Len(), err, errWrite)
		}
	}
	if err := EncodeAll(&failingWriter{n: full.Len(), err: errWrite}, a, &Options{CompressionLevel: png.NoCompression}); err != nil {
		t.Errorf("writer failing after the datastream: %v", err)
	}
}

// genericImage has only the methods of image.Image, so that neither
// EncodeAll nor image/png recognises the type of the image it holds, nor
// an Opaque or ColorIndexAt method, and both see only its colour model and
// colours.
type genericImage struct{ m image.Image }

func (g genericImage) ColorModel() color.Model { return g.m.ColorModel() }
func (g genericImage) Bounds() image.Rectangle { return g.m.Bounds() }
func (g genericImage) At(x, y int) color.Color { return g.m.At(x, y) }

// BenchmarkEncodeAll encodes the corpus sequences, as they are and as
// full canvases, and an animation of the 256x192 corpus images of every
// type, which EncodeAll converts to one format, with the frames as they
// are given and reduced by Options.ReduceFrames. It reports the size of
// the datastream, its bits per pixel of the frames as given, and the size
// of those frames written alone by png.Encode, for the overhead of the
// animation, along with the time and memory of the encoder.
func BenchmarkEncodeAll(b *testing.B) {
	type bench struct {
		name string
		a    *Animation
	}
	var benches []bench
	for _, s := range imagetest.Sequences() {
		benches = append(benches, bench{s.Name, fromSequence(&s, false, 0)}, bench{s.Name + "-full", fullCanvases(&s)})
	}
	mixed := &Animation{Config: image.Config{Width: 256, Height: 192}, DefaultIsFrame: true}
	for _, c := range imagetest.Corpus() {
		if c.Image.Bounds() == image.Rect(0, 0, 256, 192) {
			mixed.Frames = append(mixed.Frames, Frame{Image: c.Image, DelayNum: 1, DelayDen: 10})
		}
	}
	benches = append(benches, bench{"corpus-256x192", mixed})
	for _, bb := range benches {
		for _, l := range []struct {
			name  string
			level png.CompressionLevel
		}{{"default", png.DefaultCompression}, {"best-speed", png.BestSpeed}, {"best-compression", png.BestCompression}} {
			for _, reduce := range []bool{false, true} {
				frames := "given"
				if reduce {
					frames = "reduced"
				}
				b.Run(bb.name+"/"+l.name+"/"+frames, func(b *testing.B) {
					benchEncodeAll(b, bb.a, &Options{CompressionLevel: l.level, ReduceFrames: reduce})
				})
			}
		}
	}
}

// benchEncodeAll runs BenchmarkEncodeAll for a with o.
func benchEncodeAll(b *testing.B, a *Animation, o *Options) {
	var buf bytes.Buffer
	b.ReportAllocs()
	for b.Loop() {
		buf.Reset()
		if err := EncodeAll(&buf, a, o); err != nil {
			b.Fatal(err)
		}
	}
	var px, stills int
	enc := png.Encoder{CompressionLevel: o.CompressionLevel}
	for _, f := range a.Frames {
		r := f.Image.Bounds()
		px += r.Dx() * r.Dy()
		var s bytes.Buffer
		if err := enc.Encode(&s, f.Image); err != nil {
			b.Fatal(err)
		}
		stills += s.Len()
	}
	b.ReportMetric(float64(buf.Len()), "bytes")
	b.ReportMetric(float64(buf.Len())*8/float64(px), "bits/px")
	b.ReportMetric(float64(stills), "png-bytes")
	if _, err := DecodeAll(io.Reader(&buf)); err != nil {
		b.Fatal(err)
	}
}
