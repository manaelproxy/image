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

package jpegxl_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"log"

	"manael.org/x/image/jpegxl"
)

// A lossless file decodes to the pixels that were encoded, in the
// standard library type that holds them: here an *image.NRGBA, whose
// colour is not multiplied by alpha, with the colour of its transparent
// pixels kept.
func ExampleEncode() {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			m.SetNRGBA(x, y, color.NRGBA{R: uint8(4 * x), G: uint8(5 * y), B: 0x80, A: uint8(255 - 4*x)})
		}
	}

	var buf bytes.Buffer
	if err := jpegxl.Encode(&buf, m, &jpegxl.Options{Lossless: true}); err != nil {
		log.Fatal(err)
	}
	got, err := jpegxl.Decode(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v\n", got, bytes.Equal(got.(*image.NRGBA).Pix, m.Pix))
	// Output: *image.NRGBA true
}

// DecodeAll returns the image with the metadata that Encode writes: the
// ICC profile in the codestream, which only a lossless file holds, and
// the Exif and XMP in boxes of the container.
func ExampleDecodeAll() {
	exif := []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")
	var buf bytes.Buffer
	if err := jpegxl.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), &jpegxl.Options{
		Exif: exif,
		XMP:  []byte(`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`),
	}); err != nil {
		log.Fatal(err)
	}

	a, err := jpegxl.DecodeAll(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v %s\n", a.Frames[0].Image, bytes.Equal(a.Exif, exif), a.XMP)
	// Output: *image.Gray true <x:xmpmeta xmlns:x="adobe:ns:meta/"/>
}

// A program that decodes untrusted images limits the bytes it reads and
// checks the size that DecodeConfig reports before Decode allocates the
// image. Decoding the files of the corpus that the tests encode takes at
// most 160 bytes per pixel and 1 MiB besides about twice the file, which
// the program checks by division, so that the product cannot overflow
// an int of 32 bits. DecodeConfig reads only the headers, so the bytes
// it reads are kept and read again by Decode, and the input is not read
// twice.
func Example_untrustedInput() {
	const (
		maxBytes  = 8 << 20   // 8 MiB of compressed data
		maxMemory = 512 << 20 // 512 MiB for Decode besides 2 × maxBytes
		perPixel  = 160       // what Decode takes per pixel
		fixed     = 1 << 20   // and what it takes besides
	)
	var upload bytes.Buffer // stands for a request body or a file
	if err := jpegxl.Encode(&upload, image.NewGray(image.Rect(0, 0, 40, 30)), nil); err != nil {
		log.Fatal(err)
	}

	r := io.LimitReader(&upload, maxBytes)
	var head bytes.Buffer
	c, err := jpegxl.DecodeConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	if c.Width > (maxMemory-fixed)/perPixel/c.Height {
		log.Fatalf("image of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	// A file larger than maxBytes is cut short by the LimitReader, and
	// Decode returns an error for it.
	m, err := jpegxl.Decode(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v\n", m, m.Bounds())
	// Output: *image.Gray (0,0)-(40,30)
}

// Importing the package registers the "jxl" format, so image.Decode
// reads JPEG XL files, naked codestreams and files in the container
// format alike.
func Example_imageDecode() {
	var buf bytes.Buffer
	if err := jpegxl.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 3)), nil); err != nil {
		log.Fatal(err)
	}

	m, format, err := image.Decode(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(format, m.Bounds())
	// Output: jxl (0,0)-(4,3)
}
