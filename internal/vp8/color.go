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

package vp8

import (
	"image"
	"image/color"
)

// VP8 codes Y'CbCr as in ITU-R BT.601 (RFC 6386, Section 9.2: color_space
// 0), with luma from 16 to 235 and chroma from 16 to 240. The coefficients
// are those of BT.601, Kr = 0.299 and Kb = 0.114, scaled by 219/255 for
// luma and 224/255 for chroma, in 16-bit fixed point. Each chroma row sums
// to zero, so a grey pixel has a chroma of exactly 128.
const (
	yR, yG, yB    = 16829, 33039, 6416
	cbR, cbG, cbB = -9714, -19070, 28784
	crR, crG, crB = 28784, -24103, -4681
)

// rowReader reads the colours of one row of a source image as 8-bit
// non-premultiplied red, green and blue, three bytes per pixel. Colour
// under transparent pixels is coded as is: an alpha channel, when there is
// one, is coded separately from the VP8 frame.
type rowReader func(dst []uint8, y int)

func newRowReader(m image.Image) rowReader {
	b := m.Bounds()
	switch m := m.(type) {
	case *image.NRGBA:
		return func(dst []uint8, y int) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				copy(dst[3*x:3*x+3], row[4*x:4*x+3])
			}
		}
	case *image.RGBA:
		return func(dst []uint8, y int) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				p := row[4*x : 4*x+4]
				if p[3] == 0xff {
					copy(dst[3*x:3*x+3], p[:3])
					continue
				}
				c := color.NRGBAModel.Convert(color.RGBA{p[0], p[1], p[2], p[3]}).(color.NRGBA)
				dst[3*x], dst[3*x+1], dst[3*x+2] = c.R, c.G, c.B
			}
		}
	case *image.YCbCr:
		return func(dst []uint8, y int) {
			for x := range b.Dx() {
				yi, ci := m.YOffset(b.Min.X+x, y), m.COffset(b.Min.X+x, y)
				dst[3*x], dst[3*x+1], dst[3*x+2] = color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			}
		}
	case *image.Gray:
		return func(dst []uint8, y int) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				dst[3*x], dst[3*x+1], dst[3*x+2] = row[x], row[x], row[x]
			}
		}
	}
	return func(dst []uint8, y int) {
		for x := range b.Dx() {
			c := color.NRGBAModel.Convert(m.At(b.Min.X+x, y)).(color.NRGBA)
			dst[3*x], dst[3*x+1], dst[3*x+2] = c.R, c.G, c.B
		}
	}
}

// toYCbCr converts m to the encoder's source planes. Each plane covers
// whole macroblocks, and the pixels beyond the image repeat its last row
// and column, which keeps the padding cheap to code. Each chroma sample is
// computed from the sum of the 2x2 pixels it covers.
func (e *encoder) toYCbCr(m image.Image) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	read := newRowReader(m)
	rows := [2][]uint8{make([]uint8, 3*w), make([]uint8, 3*w)}
	for cy := range e.mbh * 8 {
		for i := range 2 {
			y := min(2*cy+i, h-1)
			read(rows[i], b.Min.Y+y)
			yrow := e.srcY[(2*cy+i)*e.yStride:]
			for x := range e.yStride {
				p := rows[i][3*min(x, w-1):]
				r, g, bl := int32(p[0]), int32(p[1]), int32(p[2])
				yrow[x] = uint8((yR*r + yG*g + yB*bl + 16<<16 + 1<<15) >> 16)
			}
		}
		urow := e.srcU[cy*e.uvStride:]
		vrow := e.srcV[cy*e.uvStride:]
		for cx := range e.uvStride {
			var r, g, bl int32
			for i := range 2 {
				for j := range 2 {
					p := rows[i][3*min(2*cx+j, w-1):]
					r += int32(p[0])
					g += int32(p[1])
					bl += int32(p[2])
				}
			}
			// The sums carry two more bits than a pixel.
			urow[cx] = uint8((cbR*r + cbG*g + cbB*bl + 128<<18 + 1<<17) >> 18)
			vrow[cx] = uint8((crR*r + crG*g + crB*bl + 128<<18 + 1<<17) >> 18)
		}
	}
}
