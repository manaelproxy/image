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

package ultrahdr_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"math"
	"os"

	"manael.org/x/image/ultrahdr"
)

// The budget of the example: at most 16 MiB of input, and images of at
// most 2^24 pixels.
const (
	maxBytes  = 16 << 20
	maxPixels = 1 << 24
)

// decode reads an Ultra HDR file from an untrusted source within the
// budget, as the package documentation describes: it limits the bytes it
// reads, checks the size of the primary image from its headers before
// decoding, and keeps the bytes it has read for DecodeAll.
func decode(r io.Reader) (*ultrahdr.Image, error) {
	var buf bytes.Buffer
	c, err := jpeg.DecodeConfig(io.TeeReader(io.LimitReader(r, maxBytes), &buf))
	if err != nil {
		return nil, err
	}
	if c.Width*c.Height > maxPixels {
		return nil, fmt.Errorf("image of %d × %d pixels is over the budget", c.Width, c.Height)
	}
	return ultrahdr.DecodeAll(io.MultiReader(&buf, io.LimitReader(r, maxBytes-int64(buf.Len()))))
}

// DecodeAll returns the SDR base image of every JPEG file and the gain map
// of an Ultra HDR one. A program that can display HDR applies it for the
// display's boost, and displays the base image when there is no gain map.
func ExampleDecodeAll() {
	file, err := os.ReadFile("testdata/single-channel.jpg")
	if err != nil {
		log.Fatal(err)
	}
	m, err := decode(bytes.NewReader(file))
	if err != nil {
		log.Fatal(err)
	}
	if m.GainMap == nil {
		// Display m.Base, the SDR rendition.
		fmt.Println("no gain map:", m.GainMapError)
		return
	}
	fmt.Printf("base %v, gain map %v, %v primaries\n", m.Base.Bounds().Size(), m.GainMap.Bounds().Size(), m.Primaries)
	fmt.Printf("gain map applied in full from a display boost of %.1f\n", math.Exp2(m.Metadata.HDRCapacityMax))

	// The rendition for a display that shows 4 times SDR white, as BT.2100
	// PQ with SDR white at 203 cd/m².
	hdr, err := m.HDR(4)
	if err != nil {
		log.Fatal(err)
	}
	if err := hdr.ConvertPrimaries(ultrahdr.BT2100); err != nil {
		log.Fatal(err)
	}
	pq, clipped, err := hdr.PQ(ultrahdr.ReferenceWhite)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("PQ image %v, %d samples clipped\n", pq.Bounds().Size(), clipped)
	// Output:
	// base (17,13), gain map (5,4), BT.709 primaries
	// gain map applied in full from a display boost of 5.7
	// PQ image (17,13), 0 samples clipped
}

// GenerateGainMap and EncodeAll write an Ultra HDR file from an SDR
// rendition and an HDR one, here a BT.2100 PQ image: any JPEG decoder
// shows the SDR rendition, and an Ultra HDR decoder the HDR one.
func ExampleEncodeAll() {
	sdr := image.NewRGBA(image.Rect(0, 0, 64, 32))
	pq := image.NewRGBA64(sdr.Rect)
	for y := range 32 {
		for x := range 64 {
			v := uint8(x * 4)
			sdr.SetRGBA(x, y, color.RGBA{v, v, v, 255})
			// A PQ signal from about 0 to 1000 cd/m².
			s := uint16(x * 0xbfff / 63)
			pq.SetRGBA64(x, y, color.RGBA64{s, s, s, 0xffff})
		}
	}
	hdr, err := ultrahdr.FromPQ(pq, ultrahdr.BT2100, ultrahdr.ReferenceWhite)
	if err != nil {
		log.Fatal(err)
	}
	// The SDR rendition is sRGB, so the HDR rendition is converted to
	// its BT.709 primaries, the default.
	m, err := ultrahdr.GenerateGainMap(sdr, hdr, nil)
	if err != nil {
		log.Fatal(err)
	}
	var buf bytes.Buffer
	if err := ultrahdr.EncodeAll(&buf, m, &ultrahdr.Options{Quality: 90, GainMapQuality: 85}); err != nil {
		log.Fatal(err)
	}

	d, err := ultrahdr.DecodeAll(&buf)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("base %v, gain map %v\n", d.Base.Bounds().Size(), d.GainMap.Bounds().Size())
	fmt.Printf("gain map applied in full from a display boost of %.1f\n", math.Exp2(d.Metadata.HDRCapacityMax))
	// Output:
	// base (64,32), gain map (16,8)
	// gain map applied in full from a display boost of 4.4
}
