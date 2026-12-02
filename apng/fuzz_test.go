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
	"errors"
	"image"
	"image/color"
	"image/png"
	"reflect"
	"slices"
	"testing"
	"unicode/utf8"

	"manael.org/x/image/internal/apngtest"
	"manael.org/x/image/internal/imagetest"
)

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
// greyscale one with alpha, and datastreams with metadata: an animation
// with every item and a still image with compressed XMP.
func addDecodeSeeds(f *testing.F) {
	for _, s := range imagetest.Sequences() {
		f.Add(apngtest.SequenceAnimation(&s, false, 0).File())
		fx := apngtest.SequenceAnimation(&s, true, 1)
		fx.Frames = fx.Frames[:2]
		f.Add(fx.File())
	}
	pal, p := apngtest.PaletteChunks(4, true)
	fx := &animation{Format: format{ColorType: 3, Depth: 2, Interlace: 1}, Width: 9, Height: 7, Before: pal, Split: 2}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 9, 7), image.Rect(2, 1, 7, 6)} {
		fx.Frames = append(fx.Frames, frame{Image: apngtest.Patterned(r, fx.Format, p, i), Dispose: 2, Blend: 1})
	}
	f.Add(fx.File())
	g16 := format{ColorType: 4, Depth: 16}
	f.Add((&animation{Format: g16, Width: 5, Height: 4, Frames: []frame{
		{Image: apngtest.Patterned(image.Rect(0, 0, 5, 4), g16, nil, 0)},
		{Image: apngtest.Patterned(image.Rect(1, 1, 3, 4), g16, nil, 1), Blend: 1},
	}}).File())
	s := imagetest.Sequences()[0]
	fx = apngtest.SequenceAnimation(&s, true, 0)
	fx.Frames = fx.Frames[:2]
	fx.Before = []chunk{iccpChunk("ICC profile", testICCProfile), exifChunk(testExif), xmpChunk(testXMP)}
	f.Add(fx.File())
	g8 := format{ColorType: 0, Depth: 8}
	f.Add(pngFile(ihdr(3, 2, g8), iccpChunk("p", testICCProfile), idat(imageData(apngtest.Patterned(image.Rect(0, 0, 3, 2), g8, nil, 0), g8)),
		itxtChunk("XML:com.adobe.xmp", true, testXMP, "en", "XMP"), iend()))
}

// checkDecodedMetadata checks the metadata that DecodeAll returned in a
// for data: each item is nil or not empty and at most 16 MiB, the Exif
// is bytes of data that start with a byte-order mark, and EncodeAll
// writes the metadata so that DecodeAll returns it again, or rejects XMP
// that is not UTF-8 or holds a null byte, which DecodeAll returns as it
// is.
func checkDecodedMetadata(t *testing.T, data []byte, a *Animation) {
	for _, item := range [][]byte{a.ICCProfile, a.Exif, a.XMP} {
		if item != nil && len(item) == 0 || len(item) > 1<<24 {
			t.Fatalf("DecodeAll returned an item of metadata of %d bytes, nil %v", len(item), item == nil)
		}
	}
	if a.Exif != nil && (!bytes.Contains(data, a.Exif) ||
		!bytes.HasPrefix(a.Exif, []byte("II*\x00")) && !bytes.HasPrefix(a.Exif, []byte("MM\x00*"))) {
		t.Fatalf("DecodeAll returned Exif %q, not bytes of the datastream from a byte-order mark", a.Exif)
	}
	m := &Animation{Config: image.Config{Width: 1, Height: 1}, DefaultIsFrame: true,
		Frames: []Frame{{Image: image.NewGray(image.Rect(0, 0, 1, 1))}}, ICCProfile: a.ICCProfile, Exif: a.Exif, XMP: a.XMP}
	var buf bytes.Buffer
	err := EncodeAll(&buf, m, nil)
	if !utf8.Valid(a.XMP) || bytes.IndexByte(a.XMP, 0) >= 0 {
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Fatalf("EncodeAll of XMP %q: error %v, want a FormatError", a.XMP, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("EncodeAll of the metadata that DecodeAll returned: %v", err)
	}
	checkMetadata(t, decode(t, buf.Bytes()), a.ICCProfile, a.Exif, a.XMP)
}

// checkDecodeAll checks the properties that DecodeAll and DecodeAllConfig
// document for data, skipping a datastream beyond fuzzMaxPixels: neither
// panics or returns an undocumented error, DecodeAllConfig returns the
// error that DecodeAll returns for the chunks and otherwise describes
// what DecodeAll returns, the metadata is as checkDecodedMetadata checks
// it, the default image is the one png.Decode returns, the frames are of
// its type and inside the output buffer, and Canvases assembles them as
// checkCanvases does.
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
	checkDecodedMetadata(t, data, a)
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

// FuzzDecodeAllChunks checks the properties of checkDecodeAll for
// arbitrary bytes whose chunks carry valid CRCs. A mutation of a chunk's
// data, such as a field of an acTL or fcTL chunk or the sequence number of
// an fdAT chunk, otherwise fails its CRC before the field is read, so that
// FuzzDecodeAll reaches the checks of the chunk parsers and image/png's
// decoding of the frames only by chance.
func FuzzDecodeAllChunks(f *testing.F) {
	addDecodeSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		checkDecodeAll(t, apngtest.WithCRCs(data))
	})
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

// fuzzMetadata returns an ICC profile, Exif and XMP read from data. Its
// first byte puts a byte-order mark before the Exif, little-endian when
// bit 0 is set and big-endian when bit 1 is, so that valid Exif is
// common; the next three bytes are the lengths of the three, whose bytes
// follow, each as many as are left. It also returns whether the metadata
// is valid, as EncodeAll documents it: Exif that is empty or starts with
// a byte-order mark, and XMP that is UTF-8 without a null byte.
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
	valid = (len(exif) == 0 || bytes.HasPrefix(exif, []byte("II*\x00")) || bytes.HasPrefix(exif, []byte("MM\x00*"))) &&
		utf8.Valid(xmp) && bytes.IndexByte(xmp, 0) < 0
	return icc, exif, xmp, valid
}

// fuzzLevels are the compression levels of Options that FuzzEncodeAll
// selects, besides nil Options.
var fuzzLevels = []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression}

// FuzzEncodeAll encodes animations of images of every type that fuzzPixels
// makes, of each size and offset, with a default image apart from the
// animation at an origin of its own and each compression level, and with
// the metadata of fuzzMetadata, and checks the properties that EncodeAll
// documents: it succeeds exactly when every frame is inside the output
// buffer and the metadata is valid, and then the datastream has the layout
// of Section 4.9.1 with the metadata chunks of the animation, image/png
// reads its default image, and DecodeAll returns the frames as they were
// given, each with the colours that image/png gives it alone, which is
// APNG's precision, since the format is lossless, and that
// Options.ReduceFrames writes the same canvases, as checkReduced does. It
// also checks that Canvases assembles the animation as given, at either
// bit depth, as checkCanvases does, which takes frames of types that
// DecodeAll does not return and outside the output buffer.
func FuzzEncodeAll(f *testing.F) {
	// An NRGBA frame that does not cover the output buffer as the default
	// image, an animation of Gray and RGBA frames, and one RGBA64 frame.
	f.Add(uint8(15), uint8(11), uint16(0), false, false, uint8(0), int8(0), int8(0),
		[]byte{3, 15, 0, 0, 191, 1, 2, 3, 4, 0, 3, 4, 5, 6, 9, 9, 9, 9}, []byte(nil))
	f.Add(uint8(9), uint8(9), uint16(2), true, true, uint8(4), int8(-3), int8(5),
		[]byte{1, 0, 9, 0, 0, 80, 5, 2, 2, 2, 20, 7, 7, 7, 7, 67, 3, 1, 1, 9}, []byte(nil))
	f.Add(uint8(5), uint8(7), uint16(1), true, false, uint8(1), int8(2), int8(-1),
		[]byte{6, 4, 0, 0, 34, 1, 2, 3, 2, 1, 1, 5, 10, 200}, []byte(nil))
	// A YCbCr default image and frames of other subsample ratios, one in
	// a genericImage blended OVER, at 16 bits and the best compression.
	f.Add(uint8(7), uint8(5), uint16(0), false, true, uint8(3), int8(0), int8(0), slices.Concat(
		fuzzFrame(10+2*fuzzKinds, 8, 6, 0, 0, 0x10, 0x80, 0xf0, 0x35, 0x9a),
		fuzzFrame(10+5*fuzzKinds|0x40, 3, 3, 3, 2, 0x20, 0x40, 0xe0),
		fuzzFrame(12+10*fuzzKinds, 4, 3, 1, 1, 0x7f, 0x01, 0xc3, 0x66)), []byte(nil))
	// A hidden default image at a negative origin, and NYCbCrA, Alpha16
	// blended OVER and CMYK frames, at the best speed.
	f.Add(uint8(6), uint8(6), uint16(3), true, false, uint8(2), int8(-6), int8(-6), slices.Concat(
		fuzzFrame(11+fuzzKinds, 6, 5, 1, 1, 0x90, 0x20, 0x40, 0x08),
		fuzzFrame(8+10*fuzzKinds, 3, 3, 4, 4, 0x11, 0x99, 0x33, 0xcc),
		fuzzFrame(9, 2, 2, 0, 0, 0x05, 0xfa, 0x80, 0x00)), []byte(nil))
	// RGBA64 blended OVER with DisposalPrevious as the first frame, then
	// Alpha, a palette of 92 translucent colours and the same palette in a
	// genericImage, with nil Options.
	f.Add(uint8(4), uint8(4), uint16(0), false, false, uint8(4), int8(0), int8(0), slices.Concat(
		fuzzFrame(6+10*fuzzKinds, 5, 5, 0, 0, 0x10, 0x20, 0x30, 0x40, 0x50, 0x60, 0x70, 0x80),
		fuzzFrame(7, 2, 2, 3, 3, 0x40, 0x80, 0xff, 0x00),
		fuzzFrame(3*fuzzKinds, 4, 2, 0, 3, 0x12, 0x34, 0x56),
		fuzzFrame(12+12*fuzzKinds, 3, 3, 1, 1, 0x05, 0x50, 0x2a)), []byte(nil))
	// Metadata: all three items with little-endian Exif, an animation
	// of indexed colour with an ICC profile, and XMP with a null byte,
	// which EncodeAll rejects.
	f.Add(uint8(5), uint8(4), uint16(0), false, false, uint8(1), int8(0), int8(0),
		[]byte{3, 15, 0, 0, 191, 1, 2, 3, 4, 0, 3, 4, 5, 6, 9, 9, 9, 9}, []byte("\x01\x03\x02\x05iccexxmp<x>"))
	f.Add(uint8(4), uint8(4), uint16(0), true, false, uint8(0), int8(0), int8(0), slices.Concat(
		fuzzFrame(3*fuzzKinds, 4, 4, 0, 0, 0x12, 0x34, 0x56),
		fuzzFrame(3*fuzzKinds, 2, 2, 1, 1, 0x40, 0x80)), []byte("\x00\x09\x00\x00ICC bytes"))
	f.Add(uint8(3), uint8(3), uint16(0), false, false, uint8(0), int8(0), int8(0),
		[]byte{1, 0, 9, 0, 0, 80, 5, 2, 2}, []byte("\x02\x00\x00\x03a\x00b"))
	// A frame left of the output buffer, which EncodeAll rejects.
	f.Add(uint8(3), uint8(3), uint16(0), false, false, uint8(0), int8(0), int8(0), slices.Concat(
		fuzzFrame(1, 4, 4, 0, 0, 0x80),
		fuzzFrame(1, 2, 2, -1, 0, 0x40)), []byte(nil))
	f.Fuzz(func(t *testing.T, cw, ch uint8, plays uint16, hidden, deep bool, level uint8, dx, dy int8, data, meta []byte) {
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
		var validMeta bool
		a.ICCProfile, a.Exif, a.XMP, validMeta = fuzzMetadata(meta)
		valid = valid && validMeta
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
