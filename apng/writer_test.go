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
	"slices"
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
		head = append(head, chunk{Type: cs[0].typ, Data: cs[0].data})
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

// fuzzImage returns an image of kind k from data, which starts with its
// width, its offset and its number of pixels, and data's remainder. An
// offset byte below 0xfc is taken modulo 24 and 0xfc to 0xff are -4 to
// -1, so that a frame may also fall outside the output buffer to the top
// or the left.
func fuzzImage(k uint8, data []byte) (image.Image, []byte) {
	if len(data) < 4 {
		return nil, nil
	}
	offset := func(b byte) int {
		if b >= 0xfc {
			return int(b) - 0x100
		}
		return int(b % 24)
	}
	w := int(data[0]%16) + 1
	x, y := offset(data[1]), offset(data[2])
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

// fuzzFrame returns the bytes from which FuzzEncodeAll makes a frame of
// kind k, w × h pixels at (x, y), from 1 to 64 pixels in all at an offset
// from -4 to 23, with samples repeated over its pixels.
func fuzzFrame(k uint8, w, h, x, y int, samples ...byte) []byte {
	n := w * h
	b := []byte{k, byte(w - 1), byte(x), byte(y), byte(n - 1)}
	for i := range n {
		b = append(b, samples[i%len(samples)])
	}
	return b
}

// genericImage has only the methods of image.Image, so that neither
// EncodeAll nor image/png recognises the type of the image it holds, nor
// an Opaque or ColorIndexAt method, and both see only its colour model and
// colours.
type genericImage struct{ m image.Image }

func (g genericImage) ColorModel() color.Model { return g.m.ColorModel() }
func (g genericImage) Bounds() image.Rectangle { return g.m.Bounds() }
func (g genericImage) At(x, y int) color.Color { return g.m.At(x, y) }

// fuzzKinds is the number of kinds of image that fuzzPixels makes.
const fuzzKinds = 13

// fuzzRatios are the subsample ratios of the *image.YCbCr and
// *image.NYCbCrA images of fuzzPixels.
var fuzzRatios = []image.YCbCrSubsampleRatio{
	image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio420,
	image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
}

// fuzzPixels returns an image of kind k and bounds r whose samples repeat
// data. k%fuzzKinds selects one of the types of the image package that
// EncodeAll takes, or a genericImage of one of them; the rest of k selects
// the size of a palette, a subsample ratio or the type that a genericImage
// holds, and bit 6 makes an image with alpha opaque. A premultiplied image
// is made valid, with no colour sample above its alpha.
func fuzzPixels(k uint8, r image.Rectangle, data []byte) image.Image {
	return fuzzKind(int(k%fuzzKinds), int(k/fuzzKinds), k&0x40 != 0, r, data)
}

func fuzzKind(kind, variant int, opaque bool, r image.Rectangle, data []byte) image.Image {
	px := func(i, size int) []byte {
		b := make([]byte, size)
		if len(data) > 0 {
			for j := range b {
				b[j] = data[(i*size+j)%len(data)]
			}
		}
		return b
	}
	switch kind {
	case 0:
		p := image.NewPaletted(r, testPalette(variant%8*30+2, !opaque))
		for i := range p.Pix {
			p.Pix[i] = px(i, 1)[0] % uint8(len(p.Palette))
		}
		return p
	case 1:
		g := image.NewGray(r)
		for i := range g.Pix {
			g.Pix[i] = px(i, 1)[0]
		}
		return g
	case 2:
		g := image.NewGray16(r)
		for i := 0; i < len(g.Pix); i += 2 {
			copy(g.Pix[i:], px(i/2, 2))
		}
		return g
	case 3:
		c := image.NewNRGBA(r)
		for i := 0; i < len(c.Pix); i += 4 {
			copy(c.Pix[i:], px(i/4, 4))
			if opaque {
				c.Pix[i+3] = 0xff
			}
		}
		return c
	case 4:
		c := image.NewNRGBA64(r)
		for i := 0; i < len(c.Pix); i += 8 {
			copy(c.Pix[i:], px(i/8, 8))
			if opaque {
				c.Pix[i+6], c.Pix[i+7] = 0xff, 0xff
			}
		}
		return c
	case 5:
		c := image.NewRGBA(r)
		for i := 0; i < len(c.Pix); i += 4 {
			b := px(i/4, 4)
			a := b[3]
			if opaque {
				a = 0xff
			}
			c.Pix[i], c.Pix[i+1], c.Pix[i+2], c.Pix[i+3] = min(b[0], a), min(b[1], a), min(b[2], a), a
		}
		return c
	case 6:
		c := image.NewRGBA64(r)
		for i := 0; i < len(c.Pix); i += 8 {
			b := px(i/8, 8)
			a := uint16(b[6])<<8 | uint16(b[7])
			if opaque {
				a = 0xffff
			}
			for j := range 3 {
				v := min(uint16(b[2*j])<<8|uint16(b[2*j+1]), a)
				c.Pix[i+2*j], c.Pix[i+2*j+1] = uint8(v>>8), uint8(v)
			}
			c.Pix[i+6], c.Pix[i+7] = uint8(a>>8), uint8(a)
		}
		return c
	case 7:
		c := image.NewAlpha(r)
		for i := range c.Pix {
			c.Pix[i] = px(i, 1)[0]
			if opaque {
				c.Pix[i] = 0xff
			}
		}
		return c
	case 8:
		c := image.NewAlpha16(r)
		for i := 0; i < len(c.Pix); i += 2 {
			copy(c.Pix[i:], px(i/2, 2))
			if opaque {
				c.Pix[i], c.Pix[i+1] = 0xff, 0xff
			}
		}
		return c
	case 9:
		c := image.NewCMYK(r)
		for i := 0; i < len(c.Pix); i += 4 {
			copy(c.Pix[i:], px(i/4, 4))
		}
		return c
	case 10, 11:
		// image.NewYCbCr halves coordinates by truncating division, which
		// makes the chroma planes too small for a negative origin, and At
		// then panics, so the image is moved to a non-negative one.
		r = r.Sub(image.Pt(min(r.Min.X, 0), min(r.Min.Y, 0)))
		ratio := fuzzRatios[variant%len(fuzzRatios)]
		var y *image.YCbCr
		var m image.Image
		if kind == 10 {
			y = image.NewYCbCr(r, ratio)
			m = y
		} else {
			c := image.NewNYCbCrA(r, ratio)
			for i := range c.A {
				c.A[i] = px(i, 1)[0] ^ 0x5a
				if opaque {
					c.A[i] = 0xff
				}
			}
			y, m = &c.YCbCr, c
		}
		for i := range y.Y {
			y.Y[i] = px(i, 1)[0]
		}
		for i := range y.Cb {
			b := px(i, 2)
			y.Cb[i], y.Cr[i] = b[0], b[1]
		}
		return m
	default:
		return genericImage{fuzzKind(variant%(fuzzKinds-1), variant, opaque, r, data)}
	}
}

// fuzzLevels are the compression levels of Options that FuzzEncodeAll
// selects, besides nil Options.
var fuzzLevels = []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression}

// FuzzEncodeAll encodes animations of images of every type that
// fuzzPixels makes, of each size and offset, with a default image apart
// from the animation at an origin of its own and each compression level,
// and checks the properties that EncodeAll documents: it succeeds exactly
// when every frame is inside the output buffer, and then the datastream
// has the layout of Section 4.9.1, image/png reads its default image, and
// DecodeAll returns the frames as they were given, each with the colours
// that image/png gives it alone, which is APNG's precision, since the
// format is lossless, and that Options.ReduceFrames writes the same
// canvases, as checkReduced does. It also checks that Canvases assembles the animation
// as given, at either bit depth, as checkCanvases does, which takes frames
// of types that DecodeAll does not return and outside the output buffer.
func FuzzEncodeAll(f *testing.F) {
	// An NRGBA frame that does not cover the output buffer as the default
	// image, an animation of Gray and RGBA frames, and one RGBA64 frame.
	f.Add(uint8(15), uint8(11), uint16(0), false, false, uint8(0), int8(0), int8(0),
		[]byte{3, 15, 0, 0, 191, 1, 2, 3, 4, 0, 3, 4, 5, 6, 9, 9, 9, 9})
	f.Add(uint8(9), uint8(9), uint16(2), true, true, uint8(4), int8(-3), int8(5),
		[]byte{1, 0, 9, 0, 0, 80, 5, 2, 2, 2, 20, 7, 7, 7, 7, 67, 3, 1, 1, 9})
	f.Add(uint8(5), uint8(7), uint16(1), true, false, uint8(1), int8(2), int8(-1),
		[]byte{6, 4, 0, 0, 34, 1, 2, 3, 2, 1, 1, 5, 10, 200})
	// A YCbCr default image and frames of other subsample ratios, one in
	// a genericImage blended OVER, at 16 bits and the best compression.
	f.Add(uint8(7), uint8(5), uint16(0), false, true, uint8(3), int8(0), int8(0), slices.Concat(
		fuzzFrame(10+2*fuzzKinds, 8, 6, 0, 0, 0x10, 0x80, 0xf0, 0x35, 0x9a),
		fuzzFrame(10+5*fuzzKinds|0x40, 3, 3, 3, 2, 0x20, 0x40, 0xe0),
		fuzzFrame(12+10*fuzzKinds, 4, 3, 1, 1, 0x7f, 0x01, 0xc3, 0x66)))
	// A hidden default image at a negative origin, and NYCbCrA, Alpha16
	// blended OVER and CMYK frames, at the best speed.
	f.Add(uint8(6), uint8(6), uint16(3), true, false, uint8(2), int8(-6), int8(-6), slices.Concat(
		fuzzFrame(11+fuzzKinds, 6, 5, 1, 1, 0x90, 0x20, 0x40, 0x08),
		fuzzFrame(8+10*fuzzKinds, 3, 3, 4, 4, 0x11, 0x99, 0x33, 0xcc),
		fuzzFrame(9, 2, 2, 0, 0, 0x05, 0xfa, 0x80, 0x00)))
	// RGBA64 blended OVER with DisposalPrevious as the first frame, then
	// Alpha, a palette of 92 translucent colours and the same palette in a
	// genericImage, with nil Options.
	f.Add(uint8(4), uint8(4), uint16(0), false, false, uint8(4), int8(0), int8(0), slices.Concat(
		fuzzFrame(6+10*fuzzKinds, 5, 5, 0, 0, 0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80),
		fuzzFrame(7, 2, 2, 3, 3, 0x40, 0x80, 0xff, 0x00),
		fuzzFrame(3*fuzzKinds, 4, 2, 0, 3, 0x12, 0x34, 0x56),
		fuzzFrame(12+12*fuzzKinds, 3, 3, 1, 1, 0x05, 0x50, 0x2a)))
	// A frame left of the output buffer, which EncodeAll rejects.
	f.Add(uint8(3), uint8(3), uint16(0), false, false, uint8(0), int8(0), int8(0), slices.Concat(
		fuzzFrame(1, 4, 4, 0, 0, 0x80),
		fuzzFrame(1, 2, 2, -1, 0, 0x40)))
	f.Fuzz(func(t *testing.T, cw, ch uint8, plays uint16, hidden, deep bool, level uint8, dx, dy int8, data []byte) {
		model := color.NRGBAModel
		if deep {
			model = color.NRGBA64Model
		}
		a := &Animation{
			Config:    image.Config{ColorModel: model, Width: int(cw%32) + 1, Height: int(ch%32) + 1},
			LoopCount: int(plays), DefaultIsFrame: !hidden,
		}
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		valid := true
		for len(data) > 0 && len(a.Frames) < 8 {
			k := data[0]
			var m image.Image
			if m, data = fuzzImage(k, data[1:]); m == nil {
				break
			}
			if hidden && a.Default == nil {
				// The default image is of the kind of the first frame,
				// with the size of the output buffer, at any origin.
				a.Default = fuzzPixels(k, canvas.Add(image.Pt(int(dx), int(dy))), data)
			}
			if !hidden && len(a.Frames) == 0 {
				valid = m.Bounds() == canvas
			}
			valid = valid && m.Bounds().In(canvas)
			a.Frames = append(a.Frames, Frame{Image: m, DelayNum: uint16(k), DelayDen: uint16(len(data)),
				Blend: BlendMethod(k >> 7), Dispose: DisposalMethod(k % 3)})
		}
		valid = valid && len(a.Frames) > 0
		checkCanvases(t, a)
		var o *Options
		if int(level)%(len(fuzzLevels)+1) < len(fuzzLevels) {
			o = &Options{CompressionLevel: fuzzLevels[int(level)%(len(fuzzLevels)+1)]}
		}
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
		checkDatastream(t, buf.Bytes(), a)
		checkRoundTrip(t, buf.Bytes(), a)
		checkReduced(t, a)
	})
}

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
