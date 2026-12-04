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
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"unicode/utf8"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/pngtest"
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
		f.Add(pngtest.SequenceAnimation(&s, false, 0).File())
		fx := pngtest.SequenceAnimation(&s, true, 1)
		fx.Frames = fx.Frames[:2]
		f.Add(fx.File())
	}
	pal, p := pngtest.PaletteChunks(4, true)
	fx := &animation{Format: format{ColorType: 3, Depth: 2, Interlace: 1}, Width: 9, Height: 7, Before: pal, Split: 2}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 9, 7), image.Rect(2, 1, 7, 6)} {
		fx.Frames = append(fx.Frames, frame{Image: pngtest.Patterned(r, fx.Format, p, i), Dispose: 2, Blend: 1})
	}
	f.Add(fx.File())
	g16 := format{ColorType: 4, Depth: 16}
	f.Add((&animation{Format: g16, Width: 5, Height: 4, Frames: []frame{
		{Image: pngtest.Patterned(image.Rect(0, 0, 5, 4), g16, nil, 0)},
		{Image: pngtest.Patterned(image.Rect(1, 1, 3, 4), g16, nil, 1), Blend: 1},
	}}).File())
	s := imagetest.Sequences()[0]
	fx = pngtest.SequenceAnimation(&s, true, 0)
	fx.Frames = fx.Frames[:2]
	fx.Before = []chunk{iccpChunk("ICC profile", testICCProfile), exifChunk(testExif), xmpChunk(testXMP)}
	f.Add(fx.File())
	g8 := format{ColorType: 0, Depth: 8}
	f.Add(pngFile(ihdr(3, 2, g8), iccpChunk("p", testICCProfile), idat(imageData(pngtest.Patterned(image.Rect(0, 0, 3, 2), g8, nil, 0), g8)),
		itxtChunk("XML:com.adobe.xmp", true, testXMP, "en", "XMP"), iend()))
}

// checkDecodedMetadata checks the metadata that DecodeAll returned in a
// for data: each item is nil or not empty and at most 16 MiB, the Exif
// is bytes of data that start with a byte-order mark, and EncodeAll
// writes the metadata so that DecodeAll returns it again, or rejects XMP
// that is not UTF-8 or holds a null byte, which DecodeAll returns as it
// is.
func checkDecodedMetadata(t *testing.T, data []byte, a *Animation) {
	for _, item := range [][]byte{a.Color.ICCProfile, a.Exif, a.XMP} {
		if item != nil && len(item) == 0 || len(item) > 1<<24 {
			t.Fatalf("DecodeAll returned an item of metadata of %d bytes, nil %v", len(item), item == nil)
		}
	}
	if a.Exif != nil && (!bytes.Contains(data, a.Exif) ||
		!bytes.HasPrefix(a.Exif, []byte("II*\x00")) && !bytes.HasPrefix(a.Exif, []byte("MM\x00*"))) {
		t.Fatalf("DecodeAll returned Exif %q, not bytes of the datastream from a byte-order mark", a.Exif)
	}
	m := &Animation{Config: image.Config{Width: 1, Height: 1}, DefaultIsFrame: true,
		Frames: []Frame{{Image: image.NewGray(image.Rect(0, 0, 1, 1))}},
		Color:  Color{ICCProfileName: a.Color.ICCProfileName, ICCProfile: a.Color.ICCProfile}, Exif: a.Exif, XMP: a.XMP}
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
	checkAnimationMetadata(t, decode(t, buf.Bytes()), a.Color.ICCProfile, a.Exif, a.XMP)
}

// checkDecodeAll checks the properties that DecodeAll and DecodeAllConfig
// document for data, skipping a datastream beyond fuzzMaxPixels: neither
// panics or returns an undocumented error, DecodeAllConfig returns the
// error that DecodeAll returns for the chunks and otherwise describes
// what DecodeAll returns, the metadata is as checkDecodedMetadata checks
// it, the default image is the one stdpng.Decode returns, the frames are of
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
	m, err := stdpng.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll succeeded, stdpng.Decode failed: %v", err)
	}
	if reflect.TypeOf(m) != reflect.TypeOf(a.Default) {
		t.Fatalf("default image is %T, stdpng.Decode returned %T", a.Default, m)
	}
	if err := samePixels(a.Default, m); err != nil {
		t.Fatalf("default image and stdpng.Decode: %v", err)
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
		checkDecodeAll(t, pngtest.WithCRCs(data))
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
var fuzzLevels = []stdpng.CompressionLevel{stdpng.DefaultCompression, stdpng.NoCompression, stdpng.BestSpeed, stdpng.BestCompression}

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
		var icc []byte
		icc, a.Exif, a.XMP, validMeta = fuzzMetadata(meta)
		if len(icc) != 0 {
			a.Color = Color{ICCProfileName: "ICC profile", ICCProfile: icc}
		}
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

// fuzzMaxHDRPixels bounds the images that checkDecodeHDR decodes, by the size
// that stdpng.DecodeConfig reads from their IHDR chunk, so that a few bytes
// declaring a large image do not stall the fuzzer or make it run out of
// memory.
const fuzzMaxHDRPixels = 1 << 16

// FuzzDecodeHDR checks that DecodeHDR and DecodeHDRConfig return a documented
// error for arbitrary bytes, or what they document: the pixels that
// stdpng.Decode returns, the configuration that stdpng.DecodeConfig returns, the
// same colour chunks from both, Exif and XMP as checkDecodedMetadata
// checks them, and a colour space that Linear converts or rejects with an
// error.
func FuzzDecodeHDR(f *testing.F) {
	for _, c := range pngtest.FormatCases() {
		b, _ := testFile(c.Format, c.TRNS, pqChunk, mdcvChunk, clliChunk)
		f.Add(b)
	}
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk("a b", testICC), srgbChunk, gamaChunk, chrmChunk)
	f.Add(b)
	b, _ = testFile(pngtest.Format{ColorType: 3, Depth: 4}, true, srgbChunk, gamaChunk)
	f.Add(b)
	b, _ = testFile(rgb16, false, pqChunk, exifChunk(testExif), xmpChunk(testXMP))
	f.Add(b)
	g8 := pngtest.Format{ColorType: 0, Depth: 8}
	f.Add(pngtest.File(pngtest.IHDR(3, 2, g8), exifChunk([]byte("II*\x00\x08\x00\x00\x00")), pngtest.IDAT(pngtest.ImageData(pngtest.Patterned(image.Rect(0, 0, 3, 2), g8, nil, 0), g8)),
		itxtChunk("XML:com.adobe.xmp", true, testXMP, "en", "XMP"), pngtest.IEND()))
	files, _ := filepath.Glob(filepath.Join("testdata", "*.png"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(checkDecodeHDR)
}

// checkError fails unless err is one that DecodeHDR documents.
func checkHDRError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: undocumented error %v (%T)", what, err, err)
	}
}

func checkDecodeHDR(t *testing.T, data []byte) {
	wc, werr := stdpng.DecodeConfig(bytes.NewReader(data))
	if werr == nil && wc.Width*wc.Height > fuzzMaxHDRPixels {
		return
	}
	c, cerr := DecodeHDRConfig(bytes.NewReader(data))
	m, err := DecodeHDR(bytes.NewReader(data))
	if cerr != nil {
		checkHDRError(t, "DecodeHDRConfig", cerr)
		if err == nil {
			t.Fatalf("DecodeHDR succeeded, DecodeHDRConfig failed: %v", cerr)
		}
	}
	if err != nil {
		checkHDRError(t, "DecodeHDR", err)
		return
	}
	// DecodeHDR reads only what stdpng.Decode reads, so it succeeds only where
	// stdpng.Decode does, with the same image; it rejects more, as its
	// documentation says.
	want, perr := stdpng.Decode(bytes.NewReader(data))
	if perr != nil {
		t.Fatalf("DecodeHDR succeeded, stdpng.Decode failed: %v", perr)
	}
	if !reflect.DeepEqual(m.Pixels, want) {
		t.Fatalf("Pixels %T %v are not the %T %v that stdpng.Decode returns", m.Pixels, m.Pixels.Bounds(), want, want.Bounds())
	}
	if werr != nil || !reflect.DeepEqual(c.Config, wc) || !reflect.DeepEqual(c.Color, m.Color) {
		t.Fatalf("DecodeHDRConfig returned %+v, %v, want %+v, %v with %+v", c, cerr, wc, werr, m.Color)
	}
	if m.Color.MasteringDisplay != nil && m.Color.CICP == nil {
		t.Fatal("mDCV without cICP")
	}
	checkDecodedHDRMetadata(t, data, m)
	_, tf, serr := m.Color.Space()
	l, lerr := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if serr != nil {
		checkHDRError(t, "Space", serr)
		if lerr == nil || lerr.Error() != serr.Error() {
			t.Fatalf("Linear returned %v where Space returned %v", lerr, serr)
		}
		return
	}
	if lerr != nil {
		t.Fatalf("Linear of %v: %v", tf, lerr)
	}
	if l.Rect != m.Pixels.Bounds() {
		t.Fatalf("Linear returned %v for an image of %v", l.Rect, m.Pixels.Bounds())
	}
}

// checkDecodedMetadata checks the Exif and XMP that DecodeHDR returned in m
// for data: each is nil or not empty and at most 16 MiB, the Exif is
// bytes of data that start with a byte-order mark, and EncodeHDR writes them
// so that DecodeHDR returns them again, or rejects XMP that is not UTF-8 or
// holds a null byte, which DecodeHDR returns as it is.
func checkDecodedHDRMetadata(t *testing.T, data []byte, m *HDRImage) {
	for _, item := range [][]byte{m.Exif, m.XMP} {
		if item != nil && len(item) == 0 || len(item) > 1<<24 {
			t.Fatalf("DecodeHDR returned an item of metadata of %d bytes, nil %v", len(item), item == nil)
		}
	}
	if m.Exif != nil && (!bytes.Contains(data, m.Exif) ||
		!bytes.HasPrefix(m.Exif, []byte("II*\x00")) && !bytes.HasPrefix(m.Exif, []byte("MM\x00*"))) {
		t.Fatalf("DecodeHDR returned Exif %q, not bytes of the datastream from a byte-order mark", m.Exif)
	}
	var buf bytes.Buffer
	err := EncodeHDR(&buf, &HDRImage{Pixels: image.NewGray(image.Rect(0, 0, 1, 1)), Exif: m.Exif, XMP: m.XMP}, nil)
	if !utf8.Valid(m.XMP) || bytes.IndexByte(m.XMP, 0) >= 0 {
		var fe FormatError
		if !errors.As(err, &fe) {
			t.Fatalf("EncodeHDR of XMP %q: error %v, want a FormatError", m.XMP, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("EncodeHDR of the metadata that DecodeHDR returned: %v", err)
	}
	checkHDRMetadata(t, decodeHDR(t, buf.Bytes()), m.Exif, m.XMP)
}

// FuzzEncodeHDR checks that EncodeHDR either returns a documented error before
// writing anything, or writes a datastream that DecodeHDR reads back with
// the same colour chunks, Exif and XMP, and the samples that stdpng.Decode
// returns for what stdpng.Encode writes, with the Exif and XMP in eXIf and
// iTXt chunks. The image is the one that data decodes to, with its
// colour chunks, or a gradient with colour chunks made from the other
// arguments: flags says which chunks it has, and whether they replace
// those of the decoded image. Exif and XMP are given as exif and xmp,
// which EncodeHDR rejects unless the Exif starts with a byte-order mark and
// the XMP is UTF-8 without a null byte.
func FuzzEncodeHDR(f *testing.F) {
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk("a b", testICC), gamaChunk, chrmChunk)
	f.Add(b, uint16(0), uint32(0), "", []byte(nil), uint32(0), uint32(0), uint8(0), []byte(nil), []byte(nil))
	b, _ = testFile(pngtest.Format{ColorType: 3, Depth: 4}, true, srgbChunk, gamaChunk, chrmChunk)
	f.Add(b, uint16(0), uint32(0), "", []byte(nil), uint32(0), uint32(0), uint8(0), testExif, testXMP)
	f.Add([]byte(nil), uint16(0xff), uint32(0x09100001), "Café", testICC, uint32(45455), uint32(10000000), uint8(1), testExif, []byte(nil))
	f.Add([]byte(nil), uint16(0x1ef), uint32(0x0c0d0001), "a", testICC, uint32(45455), uint32(10000000), uint8(0), []byte(nil), testXMP)
	f.Add([]byte(nil), uint16(0x1e1), uint32(0), "", []byte(nil), uint32(45455), uint32(0), uint8(3), []byte("Exif\x00\x00MM\x00*"), []byte("\xff"))
	f.Fuzz(checkEncodeHDR)
}

func checkEncodeHDR(t *testing.T, data []byte, flags uint16, cicp uint32, name string, profile []byte, gamma, lum uint32, ri uint8, exif, xmp []byte) {
	m := &HDRImage{Pixels: pngtest.Gradient(5, 3)}
	decoded := false
	if wc, err := stdpng.DecodeConfig(bytes.NewReader(data)); err == nil && wc.Width*wc.Height <= fuzzMaxHDRPixels {
		if d, err := DecodeHDR(bytes.NewReader(data)); err == nil {
			m, decoded = d, true
		}
	}
	if !decoded || flags&1 != 0 {
		decoded = false
		m.Color = fuzzColor(flags, cicp, name, profile, gamma, lum, ri)
	}
	m.Exif, m.XMP = exif, xmp
	// Section 11.3.4.5.2: Exif starts with a byte-order mark; Section
	// 11.3.3.4: the text of an iTXt chunk is UTF-8 without a null byte.
	badMeta := len(exif) != 0 && !bytes.HasPrefix(exif, []byte("II*\x00")) && !bytes.HasPrefix(exif, []byte("MM\x00*")) ||
		!utf8.Valid(xmp) || bytes.IndexByte(xmp, 0) >= 0
	var buf bytes.Buffer
	err := EncodeHDR(&buf, m, nil)
	if err != nil {
		checkHDRError(t, "EncodeHDR", err)
		if buf.Len() != 0 {
			t.Fatalf("EncodeHDR wrote %d bytes before it returned %v", buf.Len(), err)
		}
		if badMeta {
			return
		}
		// DecodeHDR reads what EncodeHDR rejects only for the rules that PNG
		// Third Edition sets for encoders: no iCCP with sRGB, and only
		// the gAMA and cHRM values of sRGB with it.
		c := &m.Color
		encoderOnly := c.SRGB != nil && (c.ICCProfile != nil || c.Gamma != 0 && c.Gamma != srgbGamma ||
			c.Chromaticities != nil && *c.Chromaticities != srgbChromaticities)
		if decoded && !encoderOnly {
			t.Fatalf("EncodeHDR of a decoded image returned %v", err)
		}
		return
	}
	if badMeta {
		t.Fatalf("EncodeHDR accepted Exif %q and XMP %q", exif, xmp)
	}
	got, err := DecodeHDR(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("DecodeHDR of what EncodeHDR wrote: %v", err)
	}
	if !reflect.DeepEqual(got.Color, m.Color) {
		t.Fatalf("Color %+v, want %+v", got.Color, m.Color)
	}
	checkHDRMetadata(t, got, exif, xmp)
	var want bytes.Buffer
	if err := stdpng.Encode(&want, m.Pixels); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(withoutAdded(buf.Bytes()), want.Bytes()) {
		t.Fatal("EncodeHDR wrote other chunks than stdpng.Encode, the colour chunks and the metadata chunks")
	}
	var wantExif, wantXMP [][]byte
	if len(exif) != 0 {
		wantExif = [][]byte{exif}
	}
	if len(xmp) != 0 {
		wantXMP = [][]byte{append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), xmp...)}
	}
	if got := chunkData(buf.Bytes(), "eXIf"); !reflect.DeepEqual(got, wantExif) {
		t.Fatalf("eXIf chunks %q, want %q", got, wantExif)
	}
	if got := chunkData(buf.Bytes(), "iTXt"); !reflect.DeepEqual(got, wantXMP) {
		t.Fatalf("iTXt chunks %q, want %q", got, wantXMP)
	}
}

// fuzzColor returns the colour chunks that FuzzEncode makes from its
// arguments.
func fuzzColor(flags uint16, cicp uint32, name string, profile []byte, gamma, lum uint32, ri uint8) Color {
	var c Color
	if flags&2 != 0 {
		c.CICP = &CICP{ColorPrimaries: uint8(cicp >> 24), TransferFunction: uint8(cicp >> 16), MatrixCoefficients: uint8(cicp >> 8), FullRange: cicp&1 != 0}
	}
	if flags&4 != 0 {
		c.MasteringDisplay = &MasteringDisplay{Primaries: [3][2]uint16{{uint16(lum), uint16(gamma)}}, WhitePoint: [2]uint16{uint16(lum >> 16), uint16(gamma >> 16)}, MaxLuminance: lum, MinLuminance: gamma}
	}
	if flags&8 != 0 {
		c.ContentLightLevel = &ContentLightLevel{MaxCLL: lum, MaxFALL: gamma}
	}
	if flags&16 != 0 || name != "" {
		c.ICCProfileName, c.ICCProfile = name, profile
	}
	if flags&32 != 0 {
		c.SRGB = intent(RenderingIntent(ri))
	}
	if flags&64 != 0 {
		c.Gamma = gamma
	}
	if flags&128 != 0 {
		ch := srgbChromaticities
		if flags&256 == 0 {
			ch.Red, ch.Blue = [2]uint32{lum, gamma}, [2]uint32{gamma, lum}
		}
		c.Chromaticities = &ch
	}
	return c
}

// FuzzParseMetadata reads data as the data of an iCCP, an eXIf and an iTXt
// chunk, and checks that each parser returns a FormatError or an
// UnsupportedError for what it rejects, and that what it reads is written
// back by the writing functions and read again unchanged.
func FuzzParseMetadata(f *testing.F) {
	f.Add(must(iccpData("ICC profile", []byte("a profile"), stdpng.DefaultCompression)))
	f.Add([]byte("MM\x00*\x00\x00\x00\x08\x00\x00"))
	f.Add(xmpData([]byte("<x:xmpmeta/>")))
	f.Add(cat([]byte("XML:com.adobe.xmp\x00\x01\x00en\x00XMP\x00"), deflate([]byte("<x:xmpmeta/>"))))
	f.Add([]byte("Title\x00\x00\x00\x00\x00a title"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if name, profile, err := parseICCP(data); err != nil {
			checkParseError(t, "parseICCP", err)
		} else {
			b, err := iccpData(name, profile, stdpng.BestSpeed)
			if err != nil {
				t.Fatalf("iccpData of what parseICCP read: %v", err)
			}
			if n, p, err := parseICCP(b); err != nil || n != name || !bytes.Equal(p, profile) {
				t.Fatalf("parseICCP of what iccpData wrote returned %q, %q, %v, want %q, %q", n, p, err, name, profile)
			}
		}
		if exif, err := parseEXIf(data); err != nil {
			checkParseError(t, "parseEXIf", err)
		} else if err := checkMetadata(nil, exif, nil); err != nil {
			t.Fatalf("checkMetadata of what parseEXIf read: %v", err)
		}
		xmp, ok, err := parseXMP(data)
		if err != nil {
			checkParseError(t, "parseXMP", err)
			return
		}
		if !ok {
			return
		}
		// The text is returned as it is coded, so only text that checkMetadata
		// accepts is written again.
		if checkMetadata(nil, nil, xmp) != nil {
			return
		}
		if got, ok, err := parseXMP(xmpData(xmp)); err != nil || !ok || !bytes.Equal(got, xmp) {
			t.Fatalf("parseXMP of what xmpData wrote returned %q, %v, %v, want %q", got, ok, err, xmp)
		}
	})
}

// checkError checks that err, which the parser named fn returned, is a
// FormatError or an UnsupportedError.
func checkParseError(t *testing.T, fn string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Fatalf("%s: %v (%T), want a FormatError or an UnsupportedError", fn, err, err)
	}
}
