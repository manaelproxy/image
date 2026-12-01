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

//go:build interop

package interop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/ycbcr"
)

// minAVIFPSNR is the lowest PSNR, over premultiplied RGB, accepted from
// avifdec's decoding of what avif.Encode writes at quality 50 or more.
// It catches gross errors, such as a colour description that avifdec
// reads differently from how the encoder converts, not weak compression:
// the lowest the encoder reaches at quality 50 is about 25 dB, on the
// saturated edges of the illustrations, which 4:2:0 subsampling blurs.
const minAVIFPSNR = 20

// TestAVIFEncodeAvifdec writes every corpus image with avif.Encode at
// several qualities and decodes the files with the pinned avifdec.
// avifdec must read each, and return the image's alpha, rounded to 8
// bits, exactly, as Encode documents; from quality 50 its colour must
// reach minAVIFPSNR against the image. At quality 100 the AV1 frames are
// lossless, so avifdec must return exactly the Y′CbCr planes that
// ycbcr.FromImage converts the image to by the colour description that
// the file carries.
func TestAVIFEncodeAvifdec(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		for _, q := range []int{1, 50, 75, 100} {
			t.Run(fmt.Sprintf("%s/q%d", c.Name, q), func(t *testing.T) {
				var buf bytes.Buffer
				if err := avif.Encode(&buf, c.Image, &avif.Options{Quality: q}); err != nil {
					t.Fatal(err)
				}
				data := buf.Bytes()
				got := avifdecDecode(t, data)
				b := c.Image.Bounds()
				if got.Bounds().Size() != b.Size() {
					t.Fatalf("avifdec returned %v, want the size of %v", got.Bounds(), b)
				}
				for y := range b.Dy() {
					for x := range b.Dx() {
						_, _, _, a := c.Image.At(b.Min.X+x, b.Min.Y+y).RGBA()
						want := uint8((a*0xff + 0x7fff) / 0xffff)
						if g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA).A; g != want {
							t.Fatalf("alpha at (%d, %d) = %d, want %d", x, y, g, want)
						}
					}
				}
				if q >= 50 {
					psnr, err := imagetest.PSNR(c.Image, got)
					if err != nil {
						t.Fatal(err)
					}
					if psnr < minAVIFPSNR {
						t.Errorf("PSNR %.2f dB, want at least %d dB", psnr, minAVIFPSNR)
					}
				}
				if q == 100 {
					planes, _, err := ycbcr.FromImage(c.Image, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true})
					if err != nil {
						t.Fatal(err)
					}
					decoded := avifdecDecodeY4M(t, data)
					if _, gray := planes.(*image.Gray); gray != isGray(decoded) {
						t.Fatalf("avifdec planes %T, want those of %T", decoded, planes)
					}
					if d := planeDistance(planes, decoded); d != 0 {
						t.Errorf("avifdec planes: %d from FromImage's, want 0", d)
					}
				}
			})
		}
	}
}

func isGray(m image.Image) bool {
	_, ok := m.(*image.Gray)
	return ok
}
