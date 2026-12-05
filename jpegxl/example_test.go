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
	"image/jpeg"
	"io"
	"log"
	"os"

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
// checks the pixels of the frames that DecodeAllConfig reports before
// Decode allocates them. Decoding the files of the corpus that the tests
// encode takes at most 160 bytes for each of these pixels and 1 MiB
// besides about twice the file, which the program checks by division,
// so that the product cannot overflow an int of 32 bits; DecodeAll takes
// as much. DecodeAllConfig reads the codestream to the end of its last
// frame, skipping the sections, so the bytes it reads are kept and read
// again by Decode, and the input is not read twice but held at most
// three times, once here and twice in Decode.
func Example_untrustedInput() {
	const (
		maxBytes  = 8 << 20   // 8 MiB of compressed data
		maxMemory = 512 << 20 // 512 MiB for Decode besides 3 × maxBytes
		perPixel  = 160       // what Decode takes per pixel of the frames
		fixed     = 1 << 20   // and what it takes besides
	)
	var upload bytes.Buffer // stands for a request body or a file
	if err := jpegxl.Encode(&upload, image.NewGray(image.Rect(0, 0, 40, 30)), nil); err != nil {
		log.Fatal(err)
	}

	r := io.LimitReader(&upload, maxBytes)
	var head bytes.Buffer
	c, err := jpegxl.DecodeAllConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	if c.FramePixels > (maxMemory-fixed)/perPixel {
		log.Fatalf("frames of %d pixels are over the limit", c.FramePixels)
	}
	// A file larger than maxBytes is cut short by the LimitReader, and
	// Decode returns an error for it.
	m, err := jpegxl.Decode(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v, %d frame of %d pixels\n", m, m.Bounds(), c.Frames, c.FramePixels)
	// Output: *image.Gray (0,0)-(40,30), 1 frame of 1200 pixels
}

// RecompressJPEG writes a JPEG file as a JPEG XL file that holds it
// losslessly, smaller, and that Decode decodes. A program that
// recompresses JPEG files from untrusted sources limits the bytes it
// reads and checks the size of the image that image/jpeg.DecodeConfig
// reports against its memory budget first, since RecompressJPEG reads
// images of up to 2^28 pixels and takes about 22 bytes per pixel besides
// the file.
func ExampleRecompressJPEG() {
	const (
		maxBytes  = 8 << 20  // 8 MiB of JPEG file
		maxPixels = 16 << 20 // about 350 MiB for RecompressJPEG
	)
	m := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for y := range 120 {
		for x := range 160 {
			m.SetRGBA(x, y, color.RGBA{R: uint8(x * y), G: uint8(2 * x), B: uint8(y ^ x), A: 0xff})
		}
	}
	var upload bytes.Buffer // stands for a request body or a file
	if err := jpeg.Encode(&upload, m, &jpeg.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	jpegSize := upload.Len()

	data, err := io.ReadAll(io.LimitReader(&upload, maxBytes+1))
	if err != nil {
		log.Fatal(err)
	}
	if len(data) > maxBytes {
		log.Fatal("JPEG file over the limit")
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if c.Width > maxPixels/c.Height {
		log.Fatalf("image of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	var out bytes.Buffer
	if err := jpegxl.RecompressJPEG(&out, bytes.NewReader(data)); err != nil {
		log.Fatal(err)
	}

	smaller := out.Len() < jpegSize

	got, err := jpegxl.Decode(&out)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v %t\n", got, got.Bounds(), smaller)
	// Output: *image.RGBA (0,0)-(160,120) true
}

// ReconstructJPEG writes again, byte for byte, the JPEG file that a JPEG
// XL file holds losslessly, such as RecompressJPEG writes. A program
// that reconstructs JPEG files from untrusted sources limits the bytes
// it reads and checks the size of the image that DecodeConfig reports
// against its memory budget first, since ReconstructJPEG takes up to
// about 32 bytes per pixel.
func ExampleReconstructJPEG() {
	const (
		maxBytes  = 8 << 20  // 8 MiB of JPEG XL file
		maxPixels = 16 << 20 // about 512 MiB for ReconstructJPEG
	)
	m := image.NewRGBA(image.Rect(0, 0, 160, 120))
	for y := range 120 {
		for x := range 160 {
			m.SetRGBA(x, y, color.RGBA{R: uint8(x * y), G: uint8(2 * x), B: uint8(y ^ x), A: 0xff})
		}
	}
	var original bytes.Buffer
	if err := jpeg.Encode(&original, m, &jpeg.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	var upload bytes.Buffer // stands for a request body or a file
	if err := jpegxl.RecompressJPEG(&upload, bytes.NewReader(original.Bytes())); err != nil {
		log.Fatal(err)
	}

	data, err := io.ReadAll(io.LimitReader(&upload, maxBytes+1))
	if err != nil {
		log.Fatal(err)
	}
	if len(data) > maxBytes {
		log.Fatal("JPEG XL file over the limit")
	}
	c, err := jpegxl.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if c.Width > maxPixels/c.Height {
		log.Fatalf("image of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	var out bytes.Buffer
	if err := jpegxl.ReconstructJPEG(&out, bytes.NewReader(data)); err != nil {
		log.Fatal(err)
	}

	fmt.Println(bytes.Equal(out.Bytes(), original.Bytes()))
	// Output: true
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

// DecodeHDR reads an HDR image, here of the PQ transfer function, whose
// size DecodeHDRConfig reports for the caller to check against its budget
// first, as DecodeConfig does before Decode. The SDR rendition is made
// step by step: Linear converts the signal to linear light, ToneMap
// compresses it from the intensity target of the image, ConvertPrimaries
// takes it to the primaries of sRGB, and SRGB encodes it, clipping what
// remains outside the gamut.
func ExampleDecodeHDR() {
	data, err := os.ReadFile("testdata/hdr-pq-lossless.jxl")
	if err != nil {
		log.Fatal(err)
	}
	c, err := jpegxl.DecodeHDRConfig(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	if c.Width*c.Height > 4096*4096 {
		log.Fatalf("image of %dx%d pixels is over the limit", c.Width, c.Height)
	}
	m, err := jpegxl.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	p, tf, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	target := m.Color.ToneMapping.IntensityTarget
	fmt.Printf("%T %v, %v %v, HDR %t, intensity target %v cd/m²\n", m.Pixels, m.Pixels.Bounds(), p, tf, tf.HDR(), target)

	l, err := m.Linear(jpegxl.ReferenceWhite, jpegxl.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	if err := l.ToneMap(float64(target) / jpegxl.ReferenceWhite); err != nil {
		log.Fatal(err)
	}
	if err := l.ConvertPrimaries(jpegxl.BT709); err != nil {
		log.Fatal(err)
	}
	sdr, _, err := l.SRGB()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v\n", sdr, sdr.Bounds())
	// Output:
	// *image.RGBA64 (0,0)-(17,13), BT.2100 PQ, HDR true, intensity target 10000 cd/m²
	// *image.RGBA64 (0,0)-(17,13)
}

// DecodeHDR returns an image of floating-point samples as a FloatImage,
// whose samples keep the values above 1 that the file codes, which At
// clamps to the range of image/color.
func ExampleDecodeHDR_float() {
	data, err := os.ReadFile("testdata/hdr-float-lossless.jxl")
	if err != nil {
		log.Fatal(err)
	}
	m, err := jpegxl.DecodeHDR(bytes.NewReader(data))
	if err != nil {
		log.Fatal(err)
	}
	f := m.Pixels.(*jpegxl.FloatImage)
	r, g, b, a := f.FloatAt(0, 0)
	fmt.Printf("%T %v: %.4f %.4f %.4f %.4f, %v\n", f, f.Bounds(), r, g, b, a, f.At(0, 0))
	// Output: *jpegxl.FloatImage (0,0)-(17,13): 0.6275 0.5804 1.5059 1.0000, {41120 38036 65535 65535}
}
