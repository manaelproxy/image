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

package png_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"
	"os"

	"manael.org/x/image/png"
)

var examplePalette = color.Palette{
	color.NRGBA{},
	color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
	color.NRGBA{R: 0xff, A: 0x80},
}

// fill returns an image of r in examplePalette whose pixels are all the
// palette's entry i.
func fill(r image.Rectangle, i uint8) *image.Paletted {
	m := image.NewPaletted(r, examplePalette)
	for j := range m.Pix {
		m.Pix[j] = i
	}
	return m
}

// animation returns an APNG datastream whose default image is the first
// frame, with every frame displayed for a tenth of a second and blended
// with BlendOver, played without end.
func animation(frames ...*image.Paletted) []byte {
	a := &png.Animation{
		Config:         image.Config{Width: frames[0].Rect.Dx(), Height: frames[0].Rect.Dy()},
		DefaultIsFrame: true,
	}
	for _, m := range frames {
		a.Frames = append(a.Frames, png.Frame{Image: m, DelayNum: 1, DelayDen: 10, Blend: png.BlendOver})
	}
	var buf bytes.Buffer
	if err := png.EncodeAll(&buf, a, nil); err != nil {
		log.Fatal(err)
	}
	return buf.Bytes()
}

// EncodeAll writes each frame with its region, delay, blending and
// disposal as it is given. Here the default image is a still poster that
// a viewer without APNG support shows, outside the animation, and the
// animation draws a dot that moves across an opaque blue background, each
// dot removed again by DisposalPrevious. Every frame is compressed by
// image/png, so image/png reads the poster as an ordinary PNG file.
func ExampleEncodeAll() {
	bounds := image.Rect(0, 0, 6, 2)
	poster := image.NewGray(bounds)
	background := image.NewNRGBA(bounds)
	for i := range background.Pix {
		if i%4 == 2 || i%4 == 3 {
			background.Pix[i] = 0xff
		}
	}
	a := &png.Animation{
		Config:  image.Config{Width: bounds.Dx(), Height: bounds.Dy()},
		Default: poster,
		Frames:  []png.Frame{{Image: background, DelayNum: 1, DelayDen: 2}},
	}
	for x := range 3 {
		dot := image.NewNRGBA(image.Rect(2*x, 0, 2*x+2, 2))
		for i := range dot.Pix {
			dot.Pix[i] = []uint8{0xff, 0, 0, 0x80}[i%4]
		}
		a.Frames = append(a.Frames, png.Frame{Image: dot, DelayNum: 1, DelayDen: 4, Blend: png.BlendOver, Dispose: png.DisposalPrevious})
	}
	var buf bytes.Buffer
	if err := png.EncodeAll(&buf, a, nil); err != nil {
		log.Fatal(err)
	}

	still, err := png.Decode(bytes.NewReader(buf.Bytes()))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("image/png reads the %v poster\n", still.Bounds())
	b, err := png.DecodeAll(bytes.NewReader(buf.Bytes()))
	if err != nil {
		log.Fatal(err)
	}
	for i, c := range b.Canvases() {
		m := c.(*image.NRGBA)
		fmt.Printf("%v for %v: %v %v %v\n", b.Frames[i].Image.Bounds(), b.Frames[i].Duration(), m.NRGBAAt(0, 0), m.NRGBAAt(2, 0), m.NRGBAAt(4, 0))
	}
	// Output:
	// image/png reads the (0,0)-(6,2) poster
	// (0,0)-(6,2) for 500ms: {0 0 255 255} {0 0 255 255} {0 0 255 255}
	// (0,0)-(2,2) for 250ms: {128 0 127 255} {0 0 255 255} {0 0 255 255}
	// (2,0)-(4,2) for 250ms: {0 0 255 255} {128 0 127 255} {0 0 255 255}
	// (4,0)-(6,2) for 250ms: {0 0 255 255} {0 0 255 255} {128 0 127 255}
}

// DecodeAll returns the frames as they are coded, each with its region of
// the output buffer, and Canvases assembles them. Here a translucent red
// square is composited onto an opaque white default image at three places
// in turn.
func ExampleDecodeAll() {
	data := animation(
		fill(image.Rect(0, 0, 12, 4), 1),
		fill(image.Rect(0, 0, 4, 3), 2),
		fill(image.Rect(4, 0, 8, 3), 2),
		fill(image.Rect(8, 0, 12, 3), 2),
	)
	a, err := png.DecodeAll(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(a.Config.Width, a.Config.Height, a.LoopCount, a.DefaultIsFrame)
	for i, c := range a.Canvases() {
		f := a.Frames[i]
		fmt.Printf("%v for %v: (5,1) is %v\n", f.Image.Bounds(), f.Duration(), c.(*image.NRGBA).NRGBAAt(5, 1))
	}
	// Output:
	// 12 4 0 true
	// (0,0)-(12,4) for 100ms: (5,1) is {255 255 255 255}
	// (0,0)-(4,3) for 100ms: (5,1) is {255 255 255 255}
	// (4,0)-(8,3) for 100ms: (5,1) is {255 127 127 255}
	// (8,0)-(12,3) for 100ms: (5,1) is {255 127 127 255}
}

// A program that decodes untrusted animations checks what DecodeAllConfig
// reports against its budget before DecodeAll decodes the images: the
// number of frames, their pixels, the output buffer that Canvases
// assembles them into, and, since each canvas is the whole output buffer,
// the number of frames times its size, which bounds the work of a program
// that encodes or displays every canvas. DecodeAllConfig reads a
// datastream to its end, so the bytes it reads are kept and read again by
// DecodeAll rather than read twice from the input, which is then held at
// most twice, here and in DecodeAll, each time within maxBytes. A PNG file
// without animation is reported as one frame, so the same check serves
// every PNG file.
func Example_untrustedAnimation() {
	const (
		maxBytes    = 8 << 20     // 8 MiB of compressed data
		maxFrames   = 1000        // frames, however small
		maxPixels   = 4096 * 4096 // 64 MiB at 4 bytes per pixel, images and canvas together
		maxCanvases = 1 << 28     // pixels of all the canvases the program reads, frames times canvas
	)
	// upload stands for a request body or a file.
	upload := bytes.NewReader(animation(fill(image.Rect(0, 0, 8, 6), 1), fill(image.Rect(2, 2, 6, 5), 2)))

	r := io.LimitReader(upload, maxBytes)
	var head bytes.Buffer
	c, err := png.DecodeAllConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	// The canvas and FramePixels are each at most 2^28 pixels, so their
	// sum fits an int of 32 bits; frames times canvas, up to 2^44, may
	// not, so it is checked by division.
	canvas := c.Config.Width * c.Config.Height
	if c.Frames > maxFrames || c.FramePixels+canvas > maxPixels || canvas > maxCanvases/c.Frames {
		log.Fatalf("animation of %d frames of %d pixels on a %dx%d canvas is over the limit",
			c.Frames, c.FramePixels, c.Config.Width, c.Config.Height)
	}
	// A datastream larger than maxBytes is cut short by the LimitReader,
	// and DecodeAll returns io.ErrUnexpectedEOF for it.
	a, err := png.DecodeAll(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(c.Frames, c.FramePixels, len(a.Frames), a.Config.Width, a.Config.Height)
	// Canvases yields one canvas at a time; a program that must stop early,
	// for example once a context is done, leaves the loop between frames.
	for i, m := range a.Canvases() {
		fmt.Println(i, m.(*image.NRGBA).NRGBAAt(3, 3))
	}
	// Output:
	// 2 60 2 8 6
	// 0 {255 255 255 255}
	// 1 {255 127 127 255}
}

// The package registers no format, so image.Decode reads an APNG file
// with image/png, as its default image.
func Example_imageDecode() {
	data := animation(fill(image.Rect(0, 0, 4, 3), 1), fill(image.Rect(1, 1, 3, 2), 2))
	m, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	a, err := png.DecodeAll(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(format, m.Bounds(), len(a.Frames))
	// Output: png (0,0)-(4,3) 2
}

// DecodeHDR returns the samples of a PNG image and its colour chunks, from
// which Space tells an HDR image from an SDR one. An HDR image is tone-
// mapped to SDR explicitly, here with the peak that its cLLI chunk gives.
func ExampleDecodeHDR() {
	file, err := os.ReadFile("testdata/pq-gray16-clli.png")
	if err != nil {
		log.Fatal(err)
	}
	m, err := png.DecodeHDR(bytes.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	p, t, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v, %v primaries, %v transfer, HDR: %v\n", m.Pixels, m.Pixels.Bounds().Size(), p, t, t.HDR())

	linear, err := m.Linear(png.ReferenceWhite, png.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	peak := 10000.0 // cd/m², the peak of PQ when the content's is unknown
	if c := m.Color.ContentLightLevel; c != nil && c.MaxCLL != 0 {
		peak = float64(c.MaxCLL) / 10000
	}
	fmt.Printf("peak %g cd/m², %.2f times SDR white\n", peak, peak/png.ReferenceWhite)
	if err := linear.ToneMap(max(peak/png.ReferenceWhite, 1)); err != nil {
		log.Fatal(err)
	}
	if err := linear.ConvertPrimaries(png.BT709); err != nil {
		log.Fatal(err)
	}
	sdr, clipped, err := linear.SRGB()
	if err != nil {
		log.Fatal(err)
	}
	// The ramp of the file goes up to the 10000 cd/m² of PQ, beyond the
	// MaxCLL that its cLLI chunk states, so SRGB clips what ToneMap
	// leaves above SDR white, and says so.
	fmt.Printf("SDR image %v, highlights clipped: %v\n", sdr.Bounds().Size(), clipped > 0)
	// Output:
	// *image.Gray16 (16,8), BT.2100 primaries, PQ transfer, HDR: true
	// peak 1000 cd/m², 4.93 times SDR white
	// SDR image (16,8), highlights clipped: true
}

// A program that decodes PNG images from untrusted sources limits the
// bytes it reads and checks the size of the image, which DecodeHDRConfig
// reads from the chunks before the image data, before DecodeHDR decodes
// it and Linear converts it. The budget is counted in bytes per pixel, as
// the package documentation gives them: up to 16 for DecodeHDR, for a
// 16-bit interlaced image, and 12 more for Linear. The compressed data,
// which DecodeHDR keeps, takes up to maxBytes besides. DecodeHDRConfig
// stops at the image data, so the bytes it reads are kept and read again
// by DecodeHDR rather than read twice from the input.
func Example_untrustedHDR() {
	const (
		maxBytes  = 16 << 20 // 16 MiB of compressed data
		maxMemory = 1 << 30  // 1 GiB for the images of DecodeHDR and Linear together
		perPixel  = 16 + 12  // bytes per pixel, at most
	)
	file, err := os.ReadFile("testdata/hlg-rgba64.png")
	if err != nil {
		log.Fatal(err)
	}
	upload := bytes.NewReader(file) // stands for a request body or a file

	r := io.LimitReader(upload, maxBytes)
	var head bytes.Buffer
	c, err := png.DecodeHDRConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	// The product of the sides, up to 2^62, is checked by division so that
	// an int of 32 bits does not overflow.
	if c.Height > 0 && c.Width > maxMemory/perPixel/c.Height {
		log.Fatalf("%dx%d image is over budget", c.Width, c.Height)
	}
	m, err := png.DecodeHDR(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	_, t, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	linear, err := m.Linear(png.ReferenceWhite, png.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%v image %v, linear %v\n", t, m.Pixels.Bounds().Size(), linear.Bounds().Size())
	// Output:
	// HLG image (16,8), linear (16,8)
}

// An HDR image in linear light, here one decoded from a PQ file and
// brought into the Display P3 primaries, is encoded as HLG by HLGImage,
// which gives it the cICP chunk that describes it, and written by EncodeHDR
// with the light levels of the source added.
func ExampleEncodeHDR() {
	file, err := os.ReadFile("testdata/pq-gray16-clli.png")
	if err != nil {
		log.Fatal(err)
	}
	src, err := png.DecodeHDR(bytes.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	linear, err := src.Linear(png.ReferenceWhite, png.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	if err := linear.ConvertPrimaries(png.DisplayP3); err != nil {
		log.Fatal(err)
	}
	m, clipped, err := linear.HLGImage(png.ReferenceWhite, png.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	m.Color.ContentLightLevel = src.Color.ContentLightLevel
	var buf bytes.Buffer
	if err := png.EncodeHDR(&buf, m, nil); err != nil {
		log.Fatal(err)
	}

	out, err := png.DecodeHDR(&buf)
	if err != nil {
		log.Fatal(err)
	}
	p, t, err := out.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v, %v primaries, %v transfer, cICP %+v, MaxCLL %d cd/m², highlights clipped: %v\n",
		out.Pixels, out.Pixels.Bounds().Size(), p, t, *out.Color.CICP, out.Color.ContentLightLevel.MaxCLL/10000, clipped > 0)
	// Output:
	// *image.RGBA64 (16,8), Display P3 primaries, HLG transfer, cICP {ColorPrimaries:12 TransferFunction:18 MatrixCoefficients:0 FullRange:true}, MaxCLL 1000 cd/m², highlights clipped: true
}
