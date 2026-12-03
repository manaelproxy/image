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

package imagetest

import (
	"image"
	"image/color"
)

// Deep returns a 16-bit version of an image of the corpus, whose samples
// need all 16 bits, for testing a codec's high-bit-depth path on the
// corpus's content: every 8-bit colour and alpha value v becomes v << 8
// plus low bits that vary with the position and the channel, but for an
// alpha of 255, which stays opaque at 0xffff. An *image.Gray becomes an
// *image.Gray16; an *image.RGBA becomes an *image.RGBA64, whose colour
// is kept at most its alpha, so that it stays valid premultiplied
// colour; any other image becomes an *image.NRGBA64 of its straight
// colour. The bounds are m's. Deep uses integer arithmetic only, so its
// images are as stable as the corpus.
func Deep(m image.Image) image.Image {
	b := m.Bounds()
	low := func(x, y, i int) uint16 { return uint16((x*31 + y*17 + i*7) & 0xff) }
	alpha := func(a uint8, x, y int) uint16 {
		if a == 0xff {
			return 0xffff
		}
		return uint16(a)<<8 | low(x, y, 3)
	}
	switch src := m.(type) {
	case *image.Gray:
		g := image.NewGray16(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				g.SetGray16(x, y, color.Gray16{Y: uint16(src.GrayAt(x, y).Y)<<8 | low(x, y, 0)})
			}
		}
		return g
	case *image.RGBA:
		p := image.NewRGBA64(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := src.RGBAAt(x, y)
				a := alpha(v.A, x, y)
				ch := func(c uint8, i int) uint16 { return min(uint16(c)<<8|low(x, y, i), a) }
				p.SetRGBA64(x, y, color.RGBA64{R: ch(v.R, 0), G: ch(v.G, 1), B: ch(v.B, 2), A: a})
			}
		}
		return p
	}
	n := image.NewNRGBA64(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			v := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			ch := func(c uint8, i int) uint16 { return uint16(c)<<8 | low(x, y, i) }
			n.SetNRGBA64(x, y, color.NRGBA64{R: ch(v.R, 0), G: ch(v.G, 1), B: ch(v.B, 2), A: alpha(v.A, x, y)})
		}
	}
	return n
}
