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

package webp_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"io"
	"log"
	"time"

	"manael.org/x/image/webp"
)

// translucent returns a 4 × 3 image whose pixels are all c.
func translucent(c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, 4, 3))
	for y := range 3 {
		for x := range 4 {
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

func ExampleEncode() {
	m := translucent(color.NRGBA{R: 0x20, G: 0x80, B: 0xe0, A: 0x80})

	var lossy, lossless bytes.Buffer
	if err := webp.Encode(&lossy, m, &webp.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	if err := webp.Encode(&lossless, m, &webp.Options{Lossless: true}); err != nil {
		log.Fatal(err)
	}

	for _, buf := range []*bytes.Buffer{&lossy, &lossless} {
		got, err := webp.Decode(buf)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%T alpha %d\n", got, color.NRGBAModel.Convert(got.At(0, 0)).(color.NRGBA).A)
	}
	// Output:
	// *image.NYCbCrA alpha 128
	// *image.NRGBA alpha 128
}

// An animation is encoded from frames as they are coded: each frame's
// bounds are its rectangle on the canvas. Here a translucent red square is
// alpha-blended onto an opaque white canvas at three places in turn.
func ExampleEncodeAll() {
	fill := func(r image.Rectangle, c color.NRGBA) *image.NRGBA {
		m := image.NewNRGBA(r)
		draw.Draw(m, r, image.NewUniform(c), image.Point{}, draw.Src)
		return m
	}
	a := &webp.Animation{
		Config:    image.Config{Width: 12, Height: 4},
		LoopCount: 0, // Without end.
		Frames: []webp.Frame{{
			Image:    fill(image.Rect(0, 0, 12, 4), color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}),
			Duration: 100 * time.Millisecond,
		}},
	}
	for x := 0; x < 12; x += 4 {
		a.Frames = append(a.Frames, webp.Frame{
			Image:    fill(image.Rect(x, 0, x+4, 3), color.NRGBA{R: 0xff, A: 0x80}),
			Duration: 50 * time.Millisecond,
			Blend:    webp.BlendAlpha,
		})
	}

	var buf bytes.Buffer
	if err := webp.EncodeAll(&buf, a, &webp.Options{Lossless: true}); err != nil {
		log.Fatal(err)
	}
	got, err := webp.DecodeAll(&buf)
	if err != nil {
		log.Fatal(err)
	}
	for i, c := range got.Canvases() {
		f := got.Frames[i]
		fmt.Printf("%v for %v: (5,1) is %v\n", f.Image.Bounds(), f.Duration, c.NRGBAAt(5, 1))
	}
	// Output:
	// (0,0)-(12,4) for 100ms: (5,1) is {255 255 255 255}
	// (0,0)-(4,3) for 50ms: (5,1) is {255 255 255 255}
	// (4,0)-(8,3) for 50ms: (5,1) is {255 127 127 255}
	// (8,0)-(12,3) for 50ms: (5,1) is {255 127 127 255}
}

func ExampleDecodeConfig() {
	var buf bytes.Buffer
	if err := webp.Encode(&buf, translucent(color.NRGBA{A: 0xff}), nil); err != nil {
		log.Fatal(err)
	}

	c, err := webp.DecodeConfig(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Width, c.Height, c.ColorModel == color.YCbCrModel)
	// Output: 4 3 true
}

// A program that decodes untrusted images limits the bytes it reads and
// checks the size that DecodeConfig reports before Decode allocates the
// image. The bytes that DecodeConfig reads are kept and read again by
// Decode, so the input need not be held twice.
func Example_untrustedInput() {
	const (
		maxBytes  = 8 << 20     // 8 MiB of compressed data
		maxPixels = 4096 * 4096 // 64 MiB as NRGBA
	)
	var upload bytes.Buffer // stands for a request body or a file
	if err := webp.Encode(&upload, translucent(color.NRGBA{G: 0xff, A: 0xff}), nil); err != nil {
		log.Fatal(err)
	}

	r := io.LimitReader(&upload, maxBytes)
	var head bytes.Buffer
	c, err := webp.DecodeConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	if c.Width*c.Height > maxPixels {
		log.Fatalf("image of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	// A file larger than maxBytes is cut short by the LimitReader, and
	// Decode returns io.ErrUnexpectedEOF for it.
	m, err := webp.Decode(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(m.Bounds())
	// Output: (0,0)-(4,3)
}

// A program that decodes untrusted animations checks what DecodeAllConfig
// reports against its budget before DecodeAll decodes the frames: their
// number, their pixels, and the canvas that Canvases assembles them into.
// DecodeAllConfig reads an animation to its end, so the bytes it reads are
// kept and read again by DecodeAll rather than read twice from the input,
// which is then held at most twice, here and in DecodeAll, each time
// within maxBytes. A still file is reported as one frame, so the same
// check serves every WebP file.
func Example_untrustedAnimation() {
	const (
		maxBytes  = 8 << 20     // 8 MiB of compressed data
		maxFrames = 1000        // frames, however small
		maxPixels = 4096 * 4096 // 64 MiB as NRGBA, frames and canvas together
	)
	var upload bytes.Buffer // stands for a request body or a file
	a := &webp.Animation{
		Config: image.Config{Width: 8, Height: 6},
		Frames: []webp.Frame{
			{Image: translucent(color.NRGBA{R: 0xff, A: 0xff}), Duration: 100 * time.Millisecond},
			{Image: translucent(color.NRGBA{B: 0xff, A: 0xff}), Duration: 100 * time.Millisecond},
		},
	}
	if err := webp.EncodeAll(&upload, a, &webp.Options{Lossless: true}); err != nil {
		log.Fatal(err)
	}

	r := io.LimitReader(&upload, maxBytes)
	var head bytes.Buffer
	c, err := webp.DecodeAllConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	if c.Frames > maxFrames || c.FramePixels+c.Config.Width*c.Config.Height > maxPixels {
		log.Fatalf("animation of %d frames of %d pixels on a %dx%d canvas is over the limit",
			c.Frames, c.FramePixels, c.Config.Width, c.Config.Height)
	}
	got, err := webp.DecodeAll(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Frames, c.FramePixels, len(got.Frames), got.Config.Width, got.Config.Height)
	// Output: 2 24 2 8 6
}

// Importing the package registers the "webp" format, so image.Decode
// reads WebP files.
func Example_imageDecode() {
	var buf bytes.Buffer
	if err := webp.Encode(&buf, translucent(color.NRGBA{R: 0xff, A: 0xff}), &webp.Options{Lossless: true}); err != nil {
		log.Fatal(err)
	}

	m, format, err := image.Decode(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(format, m.Bounds())
	// Output: webp (0,0)-(4,3)
}
