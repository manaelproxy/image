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

package webp

import (
	"image"
	"image/color"
	"iter"
)

// Canvases returns an iterator over the canvas as it is displayed with
// each frame, for one play of the animation. It assembles the canvas from
// the frames as RFC 9649, Section 2.7.2, describes: the canvas starts
// transparent, the previous frame's Disposal method is applied before
// each frame is drawn, and each frame is drawn with its Blending method.
// The iterator yields the index of each frame and the canvas after it.
//
// The same *image.NRGBA, of the size in a.Config, is yielded each time
// and updated in place, so a caller that keeps a canvas copies it. Only
// one canvas is allocated, however many frames there are, but it takes 4
// bytes per pixel of a.Config, about 1 GiB for the largest canvas, which a
// small file with small frames can declare. A program that assembles
// untrusted animations checks a.Config.Width times a.Config.Height
// against its budget before calling Canvases.
//
// Section 2.7.1.1 lets a viewer use an application-defined colour in
// place of a.Background, and Canvases uses transparent black, both at the
// start and for DisposalBackground, as libwebp's anim_dump does. A frame
// is alpha-blended with the formula of that section on the coded,
// non-premultiplied values, rounded to the nearest integer. The section
// says blending SHOULD be done in linear colour space, but the package
// applies no colour management, so blending is done on the coded values,
// as every other operation of the package is.
//
// A frame of a type other than those DecodeAll returns is converted with
// color.NRGBAModel, and the part of a frame outside the canvas is
// ignored.
func (a *Animation) Canvases() iter.Seq2[int, *image.NRGBA] {
	return func(yield func(int, *image.NRGBA) bool) {
		canvas := image.NewNRGBA(image.Rect(0, 0, a.Config.Width, a.Config.Height))
		row := make([]uint8, 4*canvas.Rect.Dx())
		// The canvas starts cleared, which is the same as disposing of
		// a frame that covers it (Section 2.7.2).
		var dispose image.Rectangle
		for i := range a.Frames {
			f := &a.Frames[i]
			clearRect(canvas, dispose)
			dispose = image.Rectangle{}
			var r image.Rectangle
			if f.Image != nil {
				r = f.Image.Bounds().Intersect(canvas.Rect)
			}
			for y := r.Min.Y; y < r.Max.Y; y++ {
				src := row[:4*r.Dx()]
				nrgbaRow(src, f.Image, r.Min.X, r.Max.X, y)
				dst := canvas.Pix[canvas.PixOffset(r.Min.X, y):][:len(src)]
				if f.Blend == BlendOverwrite {
					copy(dst, src)
				} else {
					blendRow(dst, src)
				}
			}
			if !yield(i, canvas) {
				return
			}
			if f.Dispose == DisposalBackground {
				dispose = r
			}
		}
	}
}

// clearRect sets the pixels of r, which is inside m, to transparent black.
func clearRect(m *image.NRGBA, r image.Rectangle) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		clear(m.Pix[m.PixOffset(r.Min.X, y):m.PixOffset(r.Max.X, y)])
	}
}

// nrgbaRow writes to dst the non-premultiplied 8-bit colour of the pixels
// of m from x0 to x1 in row y, which are inside m.
func nrgbaRow(dst []uint8, m image.Image, x0, x1, y int) {
	switch m := m.(type) {
	case *image.NRGBA:
		copy(dst, m.Pix[m.PixOffset(x0, y):])
	case *image.NYCbCrA:
		for x := x0; x < x1; x++ {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			r, g, b := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			d := dst[4*(x-x0):][:4]
			d[0], d[1], d[2], d[3] = r, g, b, m.A[m.AOffset(x, y)]
		}
	case *image.YCbCr:
		for x := x0; x < x1; x++ {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			r, g, b := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			d := dst[4*(x-x0):][:4]
			d[0], d[1], d[2], d[3] = r, g, b, 0xff
		}
	default:
		for x := x0; x < x1; x++ {
			c := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
			d := dst[4*(x-x0):][:4]
			d[0], d[1], d[2], d[3] = c.R, c.G, c.B, c.A
		}
	}
}

// blendRow alpha-blends the pixels of src onto those of dst, both
// non-premultiplied NRGBA, with the formula of RFC 9649, Section 2.7.1.1:
//
//	blend.A = src.A + dst.A * (1 - src.A / 255)
//	blend.RGB = (src.RGB * src.A + dst.RGB * dst.A * (1 - src.A / 255)) / blend.A
//
// and blend.RGB = 0 when blend.A = 0. Every term is scaled by 255 so that
// the arithmetic is exact, and each result is rounded to the nearest
// integer, halves up.
func blendRow(dst, src []uint8) {
	for i := 0; i < len(src); i += 4 {
		s, d := src[i:i+4:i+4], dst[i:i+4:i+4]
		sa := uint32(s[3])
		if sa == 0xff {
			copy(d, s)
			continue
		}
		// dw is dst.A * (1 - src.A / 255) and aw is blend.A, both times
		// 255. aw is at most 255 * 255, and each numerator below at most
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
