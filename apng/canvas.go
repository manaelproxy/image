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

package apng

import (
	"image"
	"image/color"
	"iter"
)

// Canvases returns an iterator over the output buffer as it is displayed
// with each frame, for one play of the animation. It assembles the output
// buffer from the frames as PNG Third Edition, Sections 4.9.1 and
// 11.3.6.2, describe: the buffer starts transparent black, the previous
// frame's disposal is applied before each frame is drawn, and each frame
// is drawn with its blending method. The iterator yields the index of each
// frame and the buffer after it. The default image is drawn only when it
// is the first frame, as Section 4.9.1 says.
//
// The buffer is an *image.NRGBA64 when a.Config.ColorModel is
// color.NRGBA64Model, as DecodeAll sets it for a bit depth of 16, so that
// no precision is lost, and an *image.NRGBA otherwise, of the size in
// a.Config. The same image is yielded each time and updated in place, so
// a caller that keeps a canvas copies it. Only one buffer is allocated,
// however many frames there are, and one more of the same size to keep
// what a frame with DisposalPrevious covers when there is one. Each takes
// 4 bytes per pixel of a.Config, or 8 for a bit depth of 16, which a small
// file with small frames can declare, so a program that assembles
// untrusted animations checks a.Config.Width times a.Config.Height against
// its budget before calling Canvases. Drawing a frame takes time in
// proportion to its region, but each canvas is the whole buffer, so a
// program that reads, copies or encodes every canvas checks that size
// times len(a.Frames) too, and one that must stop early leaves the loop
// between frames.
//
// BlendOver is the OVER operation that Section 11.3.6.2 refers to,
// Section 13.16: on non-premultiplied values with alpha as a fraction,
//
//	out.A = src.A + dst.A * (1 - src.A)
//	out.RGB = (src.RGB * src.A + dst.RGB * dst.A * (1 - src.A)) / out.A
//
// and out.RGB = 0 when out.A = 0, rounded to the nearest integer. Section
// 13.16 writes the formula for an opaque background, which it is when
// dst.A is 1; the output buffer may be translucent, which the general
// form covers. The section says to composite intensity samples rather
// than gamma-encoded ones, but the package applies no colour management,
// so blending is done on the coded values. A frame's colour is taken as
// image/png decodes it, so that the canvas matches the frames exactly
// where they are drawn with BlendSource.
//
// A frame of a type other than those DecodeAll returns is converted with
// the colour model of the buffer, and the part of a frame outside the
// buffer is ignored.
func (a *Animation) Canvases() iter.Seq2[int, image.Image] {
	return func(yield func(int, image.Image) bool) {
		rect := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		var c canvas
		var out image.Image
		if a.Config.ColorModel == color.NRGBA64Model {
			m := image.NewNRGBA64(rect)
			c = canvas{pix: m.Pix, stride: m.Stride, bpp: 8}
			out = m
		} else {
			m := image.NewNRGBA(rect)
			c = canvas{pix: m.Pix, stride: m.Stride, bpp: 4}
			out = m
		}
		row := make([]uint8, c.bpp*rect.Dx())
		var saved []uint8
		// dispose is the region of the previous frame and op its disposal.
		var dispose image.Rectangle
		op := DisposalNone
		for i := range a.Frames {
			f := &a.Frames[i]
			switch op {
			case DisposalBackground:
				c.clear(dispose)
			case DisposalPrevious:
				c.restore(dispose, saved)
			}
			var r image.Rectangle
			if f.Image != nil {
				r = f.Image.Bounds().Intersect(rect)
			}
			op, dispose = f.Dispose, r
			if i == 0 && op == DisposalPrevious {
				// Section 11.3.6.2: on the first frame it is treated as
				// APNG_DISPOSE_OP_BACKGROUND.
				op = DisposalBackground
			}
			if op == DisposalPrevious {
				saved = c.save(r, saved)
			}
			var p palette
			for y := r.Min.Y; y < r.Max.Y; y++ {
				src := row[:c.bpp*r.Dx()]
				if c.bpp == 8 {
					nrgba64Row(src, f.Image, r.Min.X, r.Max.X, y)
				} else {
					nrgbaRow(src, f.Image, r.Min.X, r.Max.X, y, &p)
				}
				dst := c.pix[c.offset(r.Min.X, y):][:len(src)]
				switch {
				case f.Blend != BlendOver:
					copy(dst, src)
				case c.bpp == 8:
					blendRow64(dst, src)
				default:
					blendRow(dst, src)
				}
			}
			if !yield(i, out) {
				return
			}
		}
	}
}

// canvas is the pixel buffer of an *image.NRGBA or *image.NRGBA64 whose
// bounds start at the origin, with bpp bytes per pixel.
type canvas struct {
	pix         []uint8
	stride, bpp int
}

func (c *canvas) offset(x, y int) int { return y*c.stride + x*c.bpp }

// clear sets the pixels of r, which is inside c, to transparent black.
func (c *canvas) clear(r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		clear(c.pix[c.offset(r.Min.X, y):c.offset(r.Max.X, y)])
	}
}

// save copies the pixels of r, which is inside c, to buf, which it grows
// as needed, and returns buf.
func (c *canvas) save(r image.Rectangle, buf []uint8) []uint8 {
	n := c.bpp * r.Dx() * r.Dy()
	if cap(buf) < n {
		buf = make([]uint8, n)
	}
	buf = buf[:n]
	w := c.bpp * r.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(buf[w*(y-r.Min.Y):], c.pix[c.offset(r.Min.X, y):][:w])
	}
	return buf
}

// restore copies back the pixels of r that save copied to buf.
func (c *canvas) restore(r image.Rectangle, buf []uint8) {
	w := c.bpp * r.Dx()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		copy(c.pix[c.offset(r.Min.X, y):][:w], buf[w*(y-r.Min.Y):][:w])
	}
}

// palette holds the non-premultiplied 8-bit colours of a palette, built
// once per frame.
type palette struct {
	built bool
	nrgba [256][4]uint8
}

// build fills p from cp. An index outside cp is opaque black, as Section
// 13.1 requires and image/png decodes it.
func (p *palette) build(cp color.Palette) {
	for i := range p.nrgba {
		p.nrgba[i] = [4]uint8{0, 0, 0, 0xff}
		if i < len(cp) {
			c := color.NRGBAModel.Convert(cp[i]).(color.NRGBA)
			p.nrgba[i] = [4]uint8{c.R, c.G, c.B, c.A}
		}
	}
	p.built = true
}

// nrgbaRow writes to dst the non-premultiplied 8-bit colour of the pixels
// of m from x0 to x1 in row y, which are inside m. p caches the palette of
// an *image.Paletted.
func nrgbaRow(dst []uint8, m image.Image, x0, x1, y int, p *palette) {
	switch m := m.(type) {
	case *image.NRGBA:
		copy(dst, m.Pix[m.PixOffset(x0, y):])
	case *image.Gray:
		for i, v := range m.Pix[m.PixOffset(x0, y):][:x1-x0] {
			d := dst[4*i:][:4]
			d[0], d[1], d[2], d[3] = v, v, v, 0xff
		}
	case *image.RGBA:
		// image/png returns one only for opaque truecolor, whose colour
		// is copied as it is; a translucent pixel of an image from
		// elsewhere is divided by its alpha.
		copy(dst, m.Pix[m.PixOffset(x0, y):][:len(dst)])
		for i := 0; i < len(dst); i += 4 {
			if a := dst[i+3]; a != 0xff {
				c := color.NRGBAModel.Convert(color.RGBA{dst[i], dst[i+1], dst[i+2], a}).(color.NRGBA)
				dst[i], dst[i+1], dst[i+2] = c.R, c.G, c.B
			}
		}
	case *image.Paletted:
		if !p.built {
			p.build(m.Palette)
		}
		for i, v := range m.Pix[m.PixOffset(x0, y):][:x1-x0] {
			copy(dst[4*i:], p.nrgba[v][:])
		}
	default:
		for x := x0; x < x1; x++ {
			c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			d := dst[4*(x-x0):][:4]
			d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
		}
	}
}

// nrgba64Row writes to dst the non-premultiplied 16-bit colour of the
// pixels of m from x0 to x1 in row y, which are inside m, in the
// big-endian layout of image.NRGBA64.
func nrgba64Row(dst []uint8, m image.Image, x0, x1, y int) {
	switch m := m.(type) {
	case *image.NRGBA64:
		copy(dst, m.Pix[m.PixOffset(x0, y):])
	case *image.Gray16:
		s := m.Pix[m.PixOffset(x0, y):]
		for i := range x1 - x0 {
			d := dst[8*i:][:8]
			d[0], d[1], d[2], d[3], d[4], d[5] = s[2*i], s[2*i+1], s[2*i], s[2*i+1], s[2*i], s[2*i+1]
			d[6], d[7] = 0xff, 0xff
		}
	case *image.RGBA64:
		// As for *image.RGBA in nrgbaRow.
		copy(dst, m.Pix[m.PixOffset(x0, y):][:len(dst)])
		for i := 0; i < len(dst); i += 8 {
			d := dst[i:][:8]
			if a := uint16(d[6])<<8 | uint16(d[7]); a != 0xffff {
				c := color.NRGBA64Model.Convert(color.RGBA64{
					uint16(d[0])<<8 | uint16(d[1]), uint16(d[2])<<8 | uint16(d[3]), uint16(d[4])<<8 | uint16(d[5]), a,
				}).(color.NRGBA64)
				putNRGBA64(d, c)
			}
		}
	default:
		for x := x0; x < x1; x++ {
			putNRGBA64(dst[8*(x-x0):][:8], color.NRGBA64Model.Convert(m.At(x, y)).(color.NRGBA64))
		}
	}
}

// putNRGBA64 writes c to d in the big-endian layout of image.NRGBA64.
func putNRGBA64(d []uint8, c color.NRGBA64) {
	d[0], d[1] = uint8(c.R>>8), uint8(c.R)
	d[2], d[3] = uint8(c.G>>8), uint8(c.G)
	d[4], d[5] = uint8(c.B>>8), uint8(c.B)
	d[6], d[7] = uint8(c.A>>8), uint8(c.A)
}

// blendRow composites the pixels of src over those of dst, both
// non-premultiplied 8-bit NRGBA, with the formula given for Canvases.
// Every term is scaled by 255 so that the arithmetic is exact, and each
// result is rounded to the nearest integer, halves up.
func blendRow(dst, src []uint8) {
	for i := 0; i < len(src); i += 4 {
		s, d := src[i:i+4:i+4], dst[i:i+4:i+4]
		sa := uint32(s[3])
		if sa == 0xff {
			copy(d, s)
			continue
		}
		// dw is dst.A * (1 - src.A) and aw is out.A, both times 255 * 255.
		// aw is at most 255 * 255, and each numerator below at most
		// 255 * aw, so nothing overflows.
		dw := uint32(d[3]) * (0xff - sa)
		aw := sa*0xff + dw
		if aw == 0 {
			d[0], d[1], d[2], d[3] = 0, 0, 0, 0
			continue
		}
		for c := range 3 {
			d[c] = uint8((uint32(s[c])*sa*0xff + uint32(d[c])*dw + aw/2) / aw)
		}
		d[3] = uint8((aw + 0x7f) / 0xff)
	}
}

// blendRow64 is blendRow for 16-bit NRGBA in the big-endian layout of
// image.NRGBA64, with every term scaled by 65535.
func blendRow64(dst, src []uint8) {
	get := func(b []uint8, c int) uint64 { return uint64(b[2*c])<<8 | uint64(b[2*c+1]) }
	for i := 0; i < len(src); i += 8 {
		s, d := src[i:i+8:i+8], dst[i:i+8:i+8]
		sa := get(s, 3)
		if sa == 0xffff {
			copy(d, s)
			continue
		}
		// As in blendRow, aw is at most 65535 * 65535 and each numerator
		// at most 65535 * aw, which a uint64 holds.
		dw := get(d, 3) * (0xffff - sa)
		aw := sa*0xffff + dw
		if aw == 0 {
			clear(d)
			continue
		}
		var out [4]uint64
		for c := range 3 {
			out[c] = (get(s, c)*sa*0xffff + get(d, c)*dw + aw/2) / aw
		}
		out[3] = (aw + 0x7fff) / 0xffff
		for c, v := range out {
			d[2*c], d[2*c+1] = uint8(v>>8), uint8(v)
		}
	}
}
