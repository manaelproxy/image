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

	"manael.org/x/image/avif"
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
// Decode takes at most 64 bytes per pixel of the frame with its sides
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
		perPixel  = 64        // the most Decode takes per rounded pixel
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
