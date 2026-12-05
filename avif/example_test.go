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

package avif_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"math"
	"os"
	"time"

	"manael.org/x/image/avif"
	"manael.org/x/image/ultrahdr"
)

// An image with alpha is written with an alpha auxiliary image, which
// keeps its alpha exactly, while its colour is coded at the given
// quality. The file starts with an 'ftyp' box whose major brand is
// 'avif'.
func ExampleEncode() {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			m.SetNRGBA(x, y, color.NRGBA{R: uint8(4 * x), G: uint8(5 * y), B: 0x80, A: uint8(255 - 3*x)})
		}
	}

	var buf bytes.Buffer
	if err := avif.Encode(&buf, m, &avif.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	b := buf.Bytes()
	fmt.Printf("%s %s\n", b[4:8], b[8:12])
	// Output: ftyp avif
}

// EncodeAll writes an animation as an image sequence, which DecodeAll
// reads back with its durations, rounded to the millisecond, and its loop
// count, 0 meaning without end.
func ExampleEncodeAll() {
	a := &avif.Animation{LoopCount: 0}
	for i := range 3 {
		m := image.NewNRGBA(image.Rect(0, 0, 32, 24))
		for p := 0; p < len(m.Pix); p += 4 {
			m.Pix[p], m.Pix[p+1], m.Pix[p+2], m.Pix[p+3] = uint8(80*i), 0x40, 0xc0, 0xff
		}
		a.Frames = append(a.Frames, avif.Frame{Image: m, Duration: 100 * time.Millisecond})
	}

	var buf bytes.Buffer
	if err := avif.EncodeAll(&buf, a, &avif.Options{Quality: 80}); err != nil {
		log.Fatal(err)
	}
	b := buf.Bytes()
	fmt.Printf("%s %s\n", b[4:8], b[8:12])
	got, err := avif.DecodeAll(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(len(got.Frames), got.Frames[0].Duration, got.LoopCount)
	// Output:
	// ftyp avis
	// 3 100ms 0
}

// Decode returns the 8-bit samples that Encode writes as they are: an
// *image.YCbCr for an opaque image, as image/jpeg does, and here an
// *image.NYCbCrA for an image with alpha, whose alpha is exact.
func ExampleDecode() {
	m := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for i := range m.Pix {
		m.Pix[i] = 0x80
	}

	var buf bytes.Buffer
	if err := avif.Encode(&buf, m, nil); err != nil {
		log.Fatal(err)
	}
	got, err := avif.Decode(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v alpha %d\n", got, got.Bounds(), color.NRGBAModel.Convert(got.At(3, 3)).(color.NRGBA).A)
	// Output: *image.NYCbCrA (0,0)-(16,8) alpha 128
}

// A program that decodes untrusted images limits the bytes it reads and
// checks the size of the frame that DecodeFrameConfig reports before
// Decode allocates it. That size, rather than the size of the image
// that DecodeConfig reports, bounds what Decode allocates, since Decode
// decodes the whole frame before it crops it to a clean aperture.
// Decode takes at most 88 bytes per pixel of the frame with its sides
// rounded up to multiples of 128 and 5 MiB more, which the program
// checks by division, so that the product cannot overflow an int of 32
// bits, besides the file and the copies of its data, which add up to no
// more than the file, so twice the bytes it reads.
// DecodeFrameConfig reads the file to its end, so the bytes it reads
// are kept and read again by Decode, and the input is not read twice.
func Example_untrustedInput() {
	const (
		maxBytes  = 8 << 20   // 8 MiB of compressed data
		maxMemory = 512 << 20 // 512 MiB for Decode besides 2 × maxBytes
		perPixel  = 88        // the most Decode takes per rounded pixel
		fixed     = 5 << 20   // and what it takes besides
	)
	var upload bytes.Buffer // stands for a request body or a file
	if err := avif.Encode(&upload, image.NewGray(image.Rect(0, 0, 40, 30)), nil); err != nil {
		log.Fatal(err)
	}

	r := io.LimitReader(&upload, maxBytes)
	var head bytes.Buffer
	c, err := avif.DecodeFrameConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	w, h := (c.Width+127)&^127, (c.Height+127)&^127
	if w > (maxMemory-fixed)/perPixel/h {
		log.Fatalf("frame of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	// A file larger than maxBytes is cut short by the LimitReader, and
	// DecodeFrameConfig returns an error for it.
	m, err := avif.Decode(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v\n", m, m.Bounds())
	// Output: *image.Gray (0,0)-(40,30)
}

// A program that decodes untrusted image sequences checks what
// DecodeAllConfig reports before DecodeAll decodes any frame, since a
// sample of a few bytes can show a whole frame again. DecodeAll holds
// every frame it returns, at most 10 bytes per pixel of the frames
// together and 512 bytes for each frame, and while it decodes them at
// most 160 bytes for each pixel of one frame with its sides rounded up to
// multiples of 128, for the reference frames and the decoding of a
// frame of each track, and 5.5 MiB more, besides the file and the copies
// of its data, so twice the bytes it reads. The frames of a sequence are
// of the size of Config; the frame of a still file may be larger than
// its image, which Config describes, so the program asks
// DecodeFrameConfig for it, which returns an UnsupportedError for a
// sequence. The checks are divisions, so that no product overflows an
// int of 32 bits. DecodeAllConfig reads the file to its end, so the
// bytes it reads are kept and read again by DecodeFrameConfig and
// DecodeAll, and the input is not read twice.
func Example_untrustedSequence() {
	const (
		maxBytes   = 8 << 20   // 8 MiB of compressed data
		maxMemory  = 512 << 20 // 512 MiB for DecodeAll besides 2 × maxBytes
		perPixel   = 10        // the most DecodeAll holds per pixel of every frame
		perFrame   = 512       // and per frame
		perRounded = 160       // and per rounded pixel of one frame
		fixed      = 11 << 19  // and besides, 5.5 MiB
	)
	file, err := os.ReadFile("testdata/sequence-alpha.avif")
	if err != nil {
		log.Fatal(err)
	}
	upload := bytes.NewReader(file) // stands for a request body or a file

	r := io.LimitReader(upload, maxBytes)
	var head bytes.Buffer
	c, err := avif.DecodeAllConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	w, h := c.Config.Width, c.Config.Height
	if fc, err := avif.DecodeFrameConfig(bytes.NewReader(head.Bytes())); err == nil {
		w, h = fc.Width, fc.Height
	}
	w, h = (w+127)&^127, (h+127)&^127
	budget := maxMemory - fixed
	if w > budget/perRounded/h {
		log.Fatalf("frames of %dx%d pixels are over the limit", c.Config.Width, c.Config.Height)
	}
	budget -= perRounded * w * h
	if c.Frames > budget/perFrame || c.FramePixels > (budget-perFrame*c.Frames)/perPixel {
		log.Fatalf("%d frames of %d pixels together are over the limit", c.Frames, c.FramePixels)
	}
	// A file larger than maxBytes is cut short by the LimitReader, and
	// DecodeAllConfig returns an error for it.
	a, err := avif.DecodeAll(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Frames, c.FramePixels, len(a.Frames), a.Config.Width, a.Config.Height)
	// Output: 4 24576 4 96 64
}

// DecodeHDR reads an image of the PQ or HLG transfer characteristics,
// which Decode rejects, with its colour description and HDR metadata.
// DecodeHDRConfig reports the size of the frame first, which a program
// checks against its budget as it checks that of DecodeFrameConfig
// before Decode. The SDR rendition is made step by step: Linear converts
// the signal to linear light, ToneMap compresses it from the peak that
// the content light level gives, ConvertPrimaries takes it to the
// primaries of sRGB, and SRGB encodes it, clipping what remains outside
// the gamut.
func ExampleDecodeHDR() {
	data, err := os.ReadFile("testdata/pq-alpha-clli.avif")
	if err != nil {
		log.Fatal(err)
	}
	c, err := avif.DecodeHDRConfig(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if c.FrameWidth*c.FrameHeight > 4096*4096 {
		log.Fatalf("frame of %dx%d pixels is over the limit", c.FrameWidth, c.FrameHeight)
	}
	m, err := avif.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	p, tf, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v, %v %v, HDR %t, MaxCLL %d cd/m²\n", m.Pixels, m.Pixels.Bounds(), p, tf, tf.HDR(), m.Color.ContentLightLevel.MaxCLL)

	l, err := m.Linear(avif.ReferenceWhite, avif.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	if err := l.ToneMap(float64(m.Color.ContentLightLevel.MaxCLL) / avif.ReferenceWhite); err != nil {
		log.Fatal(err)
	}
	if err := l.ConvertPrimaries(avif.BT709); err != nil {
		log.Fatal(err)
	}
	sdr, _, err := l.SRGB()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v\n", sdr, sdr.Bounds())
	// Output:
	// *image.NRGBA64 (0,0)-(128,96), BT.2100 PQ, HDR true, MaxCLL 1000 cd/m²
	// *image.RGBA64 (0,0)-(128,96)
}

// EncodeHDR writes an HDR image: here linear light, up to twice SDR
// white, encoded as PQ with the BT.2100 primaries by PQImage, with the
// light levels of the content, which DecodeHDR reads back.
func ExampleEncodeHDR() {
	l := &avif.LinearImage{Pix: make([]float32, 64*32*3), Stride: 64 * 3, Rect: image.Rect(0, 0, 64, 32), Primaries: avif.BT2100}
	for i := range l.Pix {
		l.Pix[i] = float32(i%(64*3)) / (64 * 3) * 2
	}
	m, clipped, err := l.PQImage(avif.ReferenceWhite)
	if err != nil {
		log.Fatal(err)
	}
	m.Color.ContentLightLevel = &avif.ContentLightLevel{MaxCLL: 2 * avif.ReferenceWhite, MaxFALL: avif.ReferenceWhite}

	var buf bytes.Buffer
	if err := avif.EncodeHDR(&buf, m, &avif.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	got, err := avif.DecodeHDR(&buf)
	if err != nil {
		log.Fatal(err)
	}
	p, tf, err := got.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d clipped; %T %v, %v %v, %+v\n", clipped, got.Pixels, got.Pixels.Bounds(), p, tf, got.Color.CICP)
	// Output:
	// 0 clipped; *image.NRGBA64 (0,0)-(64,32), BT.2100 PQ, {ColorPrimaries:9 TransferCharacteristics:16 MatrixCoefficients:9 FullRange:true}
}

// GenerateGainMap makes a gain map from an SDR rendition and an HDR one,
// here the SDR rendition in linear light brightened towards the right by
// up to 2 stops, and EncodeGainMap writes it with the SDR rendition as
// the primary image, which every AVIF decoder shows. DecodeGainMap reads
// it back, and HDR reconstructs the HDR rendition for a display.
func ExampleEncodeGainMap() {
	const w, h = 64, 32
	sdr := image.NewRGBA(image.Rect(0, 0, w, h))
	hdr := &avif.LinearImage{Pix: make([]float32, w*h*3), Stride: w * 3, Rect: sdr.Rect, Primaries: avif.BT709}
	for y := range h {
		for x := range w {
			v := uint8(64 + x*2)
			sdr.SetRGBA(x, y, color.RGBA{v, v, v / 2, 0xff})
			// The sRGB transfer function, approximated by a gamma of 2.2,
			// and a gain of 2^(2x/w).
			gain := math.Exp2(2 * float64(x) / w)
			for c, s := range []uint8{v, v, v / 2} {
				hdr.Pix[y*hdr.Stride+3*x+c] = float32(math.Pow(float64(s)/255, 2.2) * gain)
			}
		}
	}
	m, err := avif.GenerateGainMap(sdr, hdr, nil)
	if err != nil {
		log.Fatal(err)
	}

	var buf bytes.Buffer
	if err := avif.EncodeGainMap(&buf, m, &avif.Options{Quality: 90, GainMapQuality: 90}); err != nil {
		log.Fatal(err)
	}
	got, err := avif.DecodeGainMap(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("base %T %v, gain map %T %v\n", got.Base, got.Base.Bounds(), got.GainMap, got.GainMap.Bounds())
	fmt.Printf("base %+v, alternate %+v, headroom %.1f stops\n", got.Color.CICP, got.Alternate.CICP, got.Metadata.HDRCapacityMax)
	l, err := got.HDR(math.Inf(1))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%v %v\n", l.Rect, l.Primaries)
	// Output:
	// base *image.YCbCr (0,0)-(64,32), gain map *image.Gray (0,0)-(16,8)
	// base {ColorPrimaries:1 TransferCharacteristics:13 MatrixCoefficients:6 FullRange:true}, alternate {ColorPrimaries:1 TransferCharacteristics:16 MatrixCoefficients:6 FullRange:true}, headroom 1.9 stops
	// (0,0)-(64,32) BT.709
}

// An Ultra HDR JPEG file, which ultrahdr.DecodeAll reads, is converted to
// AVIF by copying its images and metadata field by field into a
// GainMapImage, as avifgainmaputil convert converts one: the base image
// in sRGB with the primaries of the JPEG file, BT.709 when its ICC
// profile names none, and the alternate rendition in the same primaries
// with the transfer characteristics of PQ. Ultra HDR metadata applies the
// gain map in the colour space of the base image.
func Example_ultraHDR() {
	data, err := os.ReadFile("../ultrahdr/testdata/single-channel.jpg")
	if err != nil {
		log.Fatal(err)
	}
	u, err := ultrahdr.DecodeAll(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if u.GainMap == nil {
		log.Fatalf("no gain map: %v", u.GainMapError)
	}
	cp := map[ultrahdr.Primaries]uint16{ultrahdr.BT709: 1, ultrahdr.DisplayP3: 12, ultrahdr.BT2100: 9}[u.Primaries]
	if cp == 0 {
		cp = 1
	}
	md := u.Metadata
	m := &avif.GainMapImage{
		Base: u.Base,
		// The ICC profile is kept, and the colour description says what
		// it describes.
		Color:   avif.Color{CICP: avif.CICP{ColorPrimaries: cp, TransferCharacteristics: 13}, ICCProfile: u.ICCProfile},
		Exif:    u.Exif,
		XMP:     u.XMP,
		GainMap: u.GainMap,
		Metadata: &avif.GainMapMetadata{
			GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
			OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
			HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
			UseBaseColorSpace: true,
		},
		Alternate: avif.Color{CICP: avif.CICP{ColorPrimaries: cp, TransferCharacteristics: 16}},
	}

	var buf bytes.Buffer
	if err := avif.EncodeGainMap(&buf, m, nil); err != nil {
		log.Fatal(err)
	}
	got, err := avif.DecodeGainMap(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("base %v, gain map %T %v, same metadata %t\n", got.Base.Bounds(), got.GainMap, got.GainMap.Bounds(), *got.Metadata == *m.Metadata)
	// Output:
	// base (0,0)-(17,13), gain map *image.Gray (0,0)-(5,4), same metadata true
}

// Importing the package registers the "avif" format, so image.Decode
// reads the AVIF files whose major brand is 'avif'.
func Example_imageDecode() {
	var buf bytes.Buffer
	if err := avif.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)), nil); err != nil {
		log.Fatal(err)
	}

	m, format, err := image.Decode(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(format, m.Bounds())
	// Output: avif (0,0)-(4,3)
}
