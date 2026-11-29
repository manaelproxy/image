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
// IHDR, acTL and fcTL, and each image against image/png's decoding of the
// image written alone by png.Encode. Each image of data is decoded by
// image/png, from a still datastream of its IHDR, PLTE, tRNS and image
// data.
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
	var head []chunk
	for len(cs) > 0 && (cs[0].typ == "PLTE" || cs[0].typ == "tRNS") {
		head = append(head, chunk{typ: cs[0].typ, data: cs[0].data})
		cs = cs[1:]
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
			w: uint32(r.Dx()), h: uint32(r.Dy()), x: uint32(r.Min.X), y: uint32(r.Min.Y),
			delayNum: f.DelayNum, delayDen: f.DelayDen, dispose: uint8(f.Dispose), blend: uint8(f.Blend),
		}).data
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
		cs := append([]chunk{{typ: "IHDR", data: h}}, head...)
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

// checkRoundTrip checks that DecodeAll returns a's fields and frames for
// data, each frame with the colours of alone, and that image/png reads
// the default image.
func checkRoundTrip(t *testing.T, data []byte, a *Animation) *Animation {
	t.Helper()
	got := decode(t, data)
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

// TestScanUnlimited checks that EncodeAll reads back what image/png
// wrote without DecodeAll's limit on pixels, which bounds what DecodeAll
// decodes: an image of more than 2^28 pixels is within PNG's limits and
// EncodeAll writes it. The scanner reads only the chunks, so the image
// data need not be complete.
func TestScanUnlimited(t *testing.T) {
	const w, h = 1<<14 + 1, 1 << 14
	data := pngFile(ihdr(w, h, rgba8), idat([]byte{0x78, 0x9c}), iend())
	var ue UnsupportedError
	if _, err := scan(bytes.NewReader(data), true); !errors.As(err, &ue) {
		t.Errorf("scan of a %dx%d image: error %v, want an UnsupportedError", w, h, err)
	}
	s, err := scanUnlimited(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("scanUnlimited of a %dx%d image: %v", w, h, err)
	}
	if s.width != w || s.height != h || !bytes.Equal(s.defaultData, []byte{0x78, 0x9c}) {
		t.Errorf("scanUnlimited read %dx%d and image data %x", s.width, s.height, s.defaultData)
	}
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

// fuzzImage returns an image of kind k from data, which starts with its
// width and its offset, and data's remainder.
func fuzzImage(k uint8, data []byte) (image.Image, []byte) {
	if len(data) < 4 {
		return nil, nil
	}
	w := int(data[0]%16) + 1
	x, y := int(data[1]%24), int(data[2]%24)
	n := int(data[3]%64) + 1
	data = data[4:]
	m := fuzzPixels(k, image.Rect(x, y, x+w, y+(n+w-1)/w), data)
	if len(data) > n {
		data = data[n:]
	} else {
		data = nil
	}
	return m, data
}

// fuzzPixels returns an image of kind k and bounds r whose pixels repeat
// data.
func fuzzPixels(k uint8, r image.Rectangle, data []byte) image.Image {
	px := func(i, size int) []byte {
		b := make([]byte, size)
		if len(data) > 0 {
			for j := range b {
				b[j] = data[(i*size+j)%len(data)]
			}
		}
		return b
	}
	var m image.Image
	switch k % 6 {
	case 0:
		p := image.NewPaletted(r, testPalette(int(k/6%8)*30+2, k&0x40 != 0))
		for i := range p.Pix {
			p.Pix[i] = px(i, 1)[0] % uint8(len(p.Palette))
		}
		m = p
	case 1:
		g := image.NewGray(r)
		for i := range g.Pix {
			g.Pix[i] = px(i, 1)[0]
		}
		m = g
	case 2:
		g := image.NewGray16(r)
		for i := 0; i < len(g.Pix); i += 2 {
			copy(g.Pix[i:], px(i/2, 2))
		}
		m = g
	case 3:
		c := image.NewNRGBA(r)
		for i := 0; i < len(c.Pix); i += 4 {
			copy(c.Pix[i:], px(i/4, 4))
			if k&0x40 != 0 {
				c.Pix[i+3] = 0xff
			}
		}
		m = c
	case 4:
		c := image.NewNRGBA64(r)
		for i := 0; i < len(c.Pix); i += 8 {
			copy(c.Pix[i:], px(i/8, 8))
			if k&0x40 != 0 {
				c.Pix[i+6], c.Pix[i+7] = 0xff, 0xff
			}
		}
		m = c
	default:
		c := image.NewRGBA(r)
		for i := 0; i < len(c.Pix); i += 4 {
			b := px(i/4, 4)
			a := b[3]
			if k&0x40 != 0 {
				a = 0xff
			}
			c.Pix[i], c.Pix[i+1], c.Pix[i+2], c.Pix[i+3] = min(b[0], a), min(b[1], a), min(b[2], a), a
		}
		m = c
	}
	return m
}

// FuzzEncodeAll encodes animations of images of each kind, size and
// offset, and checks the properties that EncodeAll documents: it succeeds
// exactly when every frame is inside the output buffer, and then the
// datastream has the layout of Section 4.9.1, image/png reads its default
// image, and DecodeAll returns the frames as they were given, each with
// the colours image/png gives it alone.
func FuzzEncodeAll(f *testing.F) {
	f.Add(uint8(15), uint8(11), uint16(0), false, []byte{3, 15, 0, 0, 191, 1, 2, 3, 4, 0, 3, 4, 5, 6, 9, 9, 9, 9})
	f.Add(uint8(9), uint8(9), uint16(2), true, []byte{1, 0, 9, 0, 0, 80, 5, 2, 2, 2, 20, 7, 7, 7, 7, 67, 3, 1, 1, 9})
	f.Add(uint8(5), uint8(7), uint16(1), true, []byte{6, 4, 0, 0, 34, 1, 2, 3, 2, 1, 1, 5, 10, 200})
	f.Fuzz(func(t *testing.T, cw, ch uint8, plays uint16, hidden bool, data []byte) {
		a := &Animation{Config: image.Config{Width: int(cw%32) + 1, Height: int(ch%32) + 1}, LoopCount: int(plays), DefaultIsFrame: !hidden}
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		valid := true
		for len(data) > 0 && len(a.Frames) < 8 {
			k := data[0]
			var m image.Image
			if m, data = fuzzImage(k, data[1:]); m == nil {
				break
			}
			if hidden && a.Default == nil {
				// The default image is of the kind of the first frame, at
				// its origin.
				a.Default = fuzzPixels(k, canvas.Add(m.Bounds().Min), data)
			}
			if !hidden && len(a.Frames) == 0 {
				valid = m.Bounds() == canvas
			}
			valid = valid && m.Bounds().In(canvas)
			a.Frames = append(a.Frames, Frame{Image: m, DelayNum: uint16(k), DelayDen: uint16(len(data)),
				Blend: BlendMethod(k >> 7), Dispose: DisposalMethod(k % 3)})
		}
		valid = valid && len(a.Frames) > 0
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, nil)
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
		checkDatastream(t, buf.Bytes(), a)
		checkRoundTrip(t, buf.Bytes(), a)
	})
}

// BenchmarkEncodeAll encodes the corpus sequences, and an animation of
// the 256x192 corpus images of every type, which EncodeAll converts to
// one format. It reports the size of the datastream, its bits per pixel
// of the frames, and the size of the frames written alone by png.Encode,
// for the overhead of the animation, along with the time and memory of
// the encoder.
func BenchmarkEncodeAll(b *testing.B) {
	type bench struct {
		name string
		a    *Animation
	}
	var benches []bench
	for _, s := range imagetest.Sequences() {
		benches = append(benches, bench{s.Name, fromSequence(&s, false, 0)})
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
			b.Run(bb.name+"/"+l.name, func(b *testing.B) {
				o := &Options{CompressionLevel: l.level}
				var buf bytes.Buffer
				b.ReportAllocs()
				for b.Loop() {
					buf.Reset()
					if err := EncodeAll(&buf, bb.a, o); err != nil {
						b.Fatal(err)
					}
				}
				var px, stills int
				enc := png.Encoder{CompressionLevel: l.level}
				for _, f := range bb.a.Frames {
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
			})
		}
	}
}
