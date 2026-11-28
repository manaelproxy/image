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
	"slices"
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

// rowReader reads one row of a source image as 8-bit non-premultiplied
// red, green, blue and alpha, four bytes per pixel. The VP8 frame codes
// colour without premultiplication; the alpha channel, when there is one,
// is coded separately, and the encoder only uses it to decide how much
// each pixel's colour matters.
type rowReader func(dst []uint8, y int)

func newRowReader(m image.Image) rowReader {
	b := m.Bounds()
	switch m := m.(type) {
	case *image.NRGBA:
		return func(dst []uint8, y int) {
			copy(dst, m.Pix[m.PixOffset(b.Min.X, y):][:4*b.Dx()])
		}
	case *image.RGBA:
		return func(dst []uint8, y int) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				p := row[4*x : 4*x+4]
				if p[3] == 0xff {
					copy(dst[4*x:4*x+4], p)
					continue
				}
				c := color.NRGBAModel.Convert(color.RGBA{p[0], p[1], p[2], p[3]}).(color.NRGBA)
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = c.R, c.G, c.B, c.A
			}
		}
	case *image.YCbCr:
		return func(dst []uint8, y int) {
			for x := range b.Dx() {
				yi, ci := m.YOffset(b.Min.X+x, y), m.COffset(b.Min.X+x, y)
				dst[4*x], dst[4*x+1], dst[4*x+2] = color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
				dst[4*x+3] = 0xff
			}
		}
	case *image.Gray:
		return func(dst []uint8, y int) {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := range b.Dx() {
				dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = row[x], row[x], row[x], 0xff
			}
		}
	}
	return func(dst []uint8, y int) {
		for x := range b.Dx() {
			c := color.NRGBAModel.Convert(m.At(b.Min.X+x, y)).(color.NRGBA)
			dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = c.R, c.G, c.B, c.A
		}
	}
}

// toYCbCr converts m to the encoder's source planes. Each plane covers
// whole macroblocks, and the pixels beyond the image repeat its last row
// and column, which keeps the padding cheap to code.
//
// Each chroma sample is computed from the 2x2 pixels it covers, with each
// pixel's colour weighted by its alpha. A decoder gives all four pixels
// the sample's chroma, and a pixel contributes to what is seen in
// proportion to its alpha, so a transparent pixel's colour, which is
// often black or left over from editing, would otherwise bleed into the
// visible pixels beside it. When the four alphas are equal, as in an
// opaque image, the weights cancel and the sample is their plain mean.
//
// A luma pixel with alpha 0, and a chroma sample whose four pixels all
// have alpha 0, is marked hidden, if there is any; codeLuma and
// codeChroma are then free to code anything there. See extendChroma for
// the hidden chroma samples beside visible ones.
func (e *encoder) toYCbCr(m image.Image) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	read := newRowReader(m)
	rows := [2][]uint8{make([]uint8, 4*w), make([]uint8, 4*w)}
	// The masks are allocated at the first hidden position, before which
	// nothing is hidden.
	for cy := range e.mbh * 8 {
		for i := range 2 {
			y := min(2*cy+i, h-1)
			read(rows[i], b.Min.Y+y)
			off := (2*cy + i) * e.yStride
			yrow := e.srcY[off:]
			for x := range e.yStride {
				p := rows[i][4*min(x, w-1):]
				r, g, bl := int32(p[0]), int32(p[1]), int32(p[2])
				yrow[x] = uint8((yR*r + yG*g + yB*bl + 16<<16 + 1<<15) >> 16)
				if p[3] == 0 {
					if e.hidY == nil {
						e.hidY = make([]bool, len(e.srcY))
					}
					e.hidY[off+x] = true
				}
			}
		}
		urow := e.srcU[cy*e.uvStride:]
		vrow := e.srcV[cy*e.uvStride:]
		for cx := range e.uvStride {
			var r, g, bl, wr, wg, wb, wa int32
			for i := range 2 {
				for j := range 2 {
					p := rows[i][4*min(2*cx+j, w-1):]
					a := int32(p[3])
					r += int32(p[0])
					g += int32(p[1])
					bl += int32(p[2])
					wr += a * int32(p[0])
					wg += a * int32(p[1])
					wb += a * int32(p[2])
					wa += a
				}
			}
			if wa == 0 {
				if e.hidUV == nil {
					e.hidUV = make([]bool, len(e.srcU))
				}
				e.hidUV[cy*e.uvStride+cx] = true
			} else {
				// The weighted means, scaled to the plain sums.
				r = (4*wr + wa/2) / wa
				g = (4*wg + wa/2) / wa
				bl = (4*wb + wa/2) / wa
			}
			// The sums carry two more bits than a pixel.
			urow[cx] = uint8((cbR*r + cbG*g + cbB*bl + 128<<18 + 1<<17) >> 18)
			vrow[cx] = uint8((crR*r + crG*g + crB*bl + 128<<18 + 1<<17) >> 18)
		}
	}
	if e.hidUV != nil {
		e.extendChroma()
	}
}

// extendChroma gives each hidden chroma sample that has a visible one
// among its eight neighbours the mean of those neighbours, and unmarks it,
// so that it is coded like a visible one.
//
// A decoder may upsample chroma by interpolating between neighbouring
// samples rather than repeating each, as libwebp does by default, and the
// chroma of a visible pixel on the edge of a transparent area then takes
// in the samples on the far side of the edge, which are hidden. Those
// samples cover only pixels with alpha 0, but they must carry the
// colour of the visible side, or a fringe appears that a decoder
// repeating samples would not show.
func (e *encoder) extendChroma() {
	stride, rows := e.uvStride, len(e.hidUV)/e.uvStride
	hid := slices.Clone(e.hidUV)
	for y := range rows {
		for x := range stride {
			i := y*stride + x
			if !hid[i] {
				continue
			}
			var u, v, n int
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					yy, xx := y+dy, x+dx
					if yy < 0 || yy >= rows || xx < 0 || xx >= stride {
						continue
					}
					if j := yy*stride + xx; !hid[j] {
						u += int(e.srcU[j])
						v += int(e.srcV[j])
						n++
					}
				}
			}
			if n > 0 {
				e.srcU[i] = uint8((u + n/2) / n)
				e.srcV[i] = uint8((v + n/2) / n)
				e.hidUV[i] = false
			}
		}
	}
}
