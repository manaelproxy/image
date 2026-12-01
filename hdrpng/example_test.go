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

package hdrpng_test

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"

	"manael.org/x/image/hdrpng"
)

// Decode returns the samples of a PNG image and its colour chunks, from
// which Space tells an HDR image from an SDR one. An HDR image is tone-
// mapped to SDR explicitly, here with the peak that its cLLI chunk gives.
func ExampleDecode() {
	file, err := os.ReadFile("testdata/pq-gray16-clli.png")
	if err != nil {
		log.Fatal(err)
	}
	m, err := hdrpng.Decode(bytes.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	p, t, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%T %v, %v primaries, %v transfer, HDR: %v\n", m.Pixels, m.Pixels.Bounds().Size(), p, t, t.HDR())

	linear, err := m.Linear(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	peak := 10000.0 // cd/m², the peak of PQ when the content's is unknown
	if c := m.Color.ContentLightLevel; c != nil && c.MaxCLL != 0 {
		peak = float64(c.MaxCLL) / 10000
	}
	fmt.Printf("peak %g cd/m², %.2f times SDR white\n", peak, peak/hdrpng.ReferenceWhite)
	if err := linear.ToneMap(max(peak/hdrpng.ReferenceWhite, 1)); err != nil {
		log.Fatal(err)
	}
	if err := linear.ConvertPrimaries(hdrpng.BT709); err != nil {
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
// bytes it reads and checks the size of the image, which DecodeConfig
// reads from the chunks before the image data, before Decode decodes it
// and Linear converts it. The budget is counted in bytes per pixel, as
// the package documentation gives them: up to 16 for Decode, for a 16-bit
// interlaced image, and 12 more for Linear. The compressed data, which
// Decode keeps, takes up to maxBytes besides. DecodeConfig stops at the
// image data, so the bytes it reads are kept and read again by Decode
// rather than read twice from the input.
func Example_untrustedInput() {
	const (
		maxBytes  = 16 << 20 // 16 MiB of compressed data
		maxMemory = 1 << 30  // 1 GiB for the images of Decode and Linear together
		perPixel  = 16 + 12  // bytes per pixel, at most
	)
	file, err := os.ReadFile("testdata/hlg-rgba64.png")
	if err != nil {
		log.Fatal(err)
	}
	upload := bytes.NewReader(file) // stands for a request body or a file

	r := io.LimitReader(upload, maxBytes)
	var head bytes.Buffer
	c, err := hdrpng.DecodeConfig(io.TeeReader(r, &head))
	if err != nil {
		log.Fatal(err)
	}
	// The product of the sides, up to 2^62, is checked by division so that
	// an int of 32 bits does not overflow.
	if c.Height > 0 && c.Width > maxMemory/perPixel/c.Height {
		log.Fatalf("%dx%d image is over budget", c.Width, c.Height)
	}
	m, err := hdrpng.Decode(io.MultiReader(&head, r))
	if err != nil {
		log.Fatal(err)
	}
	_, t, err := m.Color.Space()
	if err != nil {
		log.Fatal(err)
	}
	linear, err := m.Linear(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%v image %v, linear %v\n", t, m.Pixels.Bounds().Size(), linear.Bounds().Size())
	// Output:
	// HLG image (16,8), linear (16,8)
}

// An HDR image in linear light, here one decoded from a PQ file and
// brought into the Display P3 primaries, is encoded as HLG by HLGImage,
// which gives it the cICP chunk that describes it, and written by Encode
// with the light levels of the source added.
func ExampleEncode() {
	file, err := os.ReadFile("testdata/pq-gray16-clli.png")
	if err != nil {
		log.Fatal(err)
	}
	src, err := hdrpng.Decode(bytes.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	linear, err := src.Linear(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	if err := linear.ConvertPrimaries(hdrpng.DisplayP3); err != nil {
		log.Fatal(err)
	}
	m, clipped, err := linear.HLGImage(hdrpng.ReferenceWhite, hdrpng.DefaultHLGPeak)
	if err != nil {
		log.Fatal(err)
	}
	m.Color.ContentLightLevel = src.Color.ContentLightLevel
	var buf bytes.Buffer
	if err := hdrpng.Encode(&buf, m, nil); err != nil {
		log.Fatal(err)
	}

	out, err := hdrpng.Decode(&buf)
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
