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
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
)

// reducer assembles the output buffer for Options.ReduceFrames from the
// frames as a decoder decodes them from the datastream, PNG Third
// Edition, Sections 4.9.1 and 11.3.6.2, in the same way and at the same
// precision as Canvases does, and finds the part of each frame's region
// that the frame changes.
//
// The rule is fixed and the same for every frame: a pixel is written when
// the frame changes it, or when its disposal does. Nothing is chosen by
// the size of what is written, and no frame is compared with any but the
// output buffer that the frames before it leave.
type reducer struct {
	f *pngFormat
	c canvas
	// src and cur hold a row of the frame as it is decoded, and of the
	// output buffer as the frame is displayed.
	src, cur []uint8
	// lut is the colour of each palette index of an indexed datastream,
	// as its PLTE and tRNS chunks give it.
	lut *[256][4]uint8
	p   palette
}

// newReducer returns a reducer for a datastream of the format f with an
// output buffer of w x h pixels, both from 1 to 2^31-1. It returns an
// UnsupportedError when an int cannot index the output buffer.
func newReducer(f *pngFormat, w, h int) (*reducer, error) {
	// Canvases assembles a buffer of 8 bytes per pixel for a bit depth of
	// 16, and of 4 otherwise.
	bpp := 4
	if f.depth == 16 {
		bpp = 8
	}
	// Both sides are at most 2^31-1, so their product fits in a uint64.
	if uint64(w)*uint64(h) > math.MaxInt/uint64(bpp) {
		return nil, UnsupportedError(fmt.Sprintf("output buffer of %dx%d pixels at %d bytes per pixel, more bytes than an int of %d bits can index, for ReduceFrames", w, h, bpp, strconv.IntSize))
	}
	z := &reducer{
		f:   f,
		c:   canvas{pix: make([]uint8, bpp*w*h), stride: bpp * w, bpp: bpp},
		src: make([]uint8, bpp*w),
		cur: make([]uint8, bpp*w),
	}
	if f.colorType == colorIndexed {
		// Section 11.3.2.1: an index without a tRNS entry is opaque.
		z.lut = new([256][4]uint8)
		for i := range len(f.plte) / 3 {
			z.lut[i] = [4]uint8{f.plte[3*i], f.plte[3*i+1], f.plte[3*i+2], 0xff}
			if i < len(f.trns) {
				z.lut[i][3] = f.trns[i]
			}
		}
	}
	return z, nil
}

// frame draws f, whose image is m as prepare returns it for the format of
// the datastream, onto the output buffer, applies its disposal, and
// returns the part of its region to write: the bounding rectangle of the
// pixels whose displayed colour differs from the output buffer before
// the frame, together with those that DisposalBackground clears from a
// colour other than transparent black. Every other pixel of the region is
// left the same by drawing the frame and by its disposal, so the frame
// reduced to the rectangle leaves the same canvases, Section 11.3.6.2: a
// pixel that DisposalPrevious restores was the same while the frame was
// displayed. It returns the top-left pixel of the region when the frame
// changes nothing, since a frame is not empty. first is set for the
// first frame, whose DisposalPrevious is DisposalBackground.
func (z *reducer) frame(m image.Image, f *Frame, first bool) image.Rectangle {
	if w, ok := m.(withAlpha); ok {
		m = w.Image
	}
	r := m.Bounds()
	op := f.Dispose
	if first && op == DisposalPrevious {
		op = DisposalBackground
	}
	z.p.built = false
	bpp := z.c.bpp
	n := bpp * r.Dx()
	src, cur := z.src[:n], z.cur[:n]
	changed := image.Rectangle{Min: r.Max, Max: r.Min}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		z.row(src, m, r.Min.X, r.Max.X, y)
		prev := z.c.pix[z.c.offset(r.Min.X, y):][:n]
		switch {
		case f.Blend != BlendOver:
			copy(cur, src)
		case bpp == 8:
			copy(cur, prev)
			blendRow64(cur, src)
		default:
			copy(cur, prev)
			blendRow(cur, src)
		}
		var lo, hi int
		if op == DisposalBackground {
			// A pixel that the frame changes, or that its disposal clears,
			// is not transparent black either while the frame is displayed
			// or before it.
			lo, hi = nonzero(cur, bpp)
			if l, h := nonzero(prev, bpp); l < h {
				if lo == hi {
					lo, hi = l, h
				} else {
					lo, hi = min(lo, l), max(hi, h)
				}
			}
		} else {
			lo, hi = differ(cur, prev, bpp)
		}
		if lo < hi {
			changed.Min.X = min(changed.Min.X, r.Min.X+lo)
			changed.Max.X = max(changed.Max.X, r.Min.X+hi)
			changed.Min.Y = min(changed.Min.Y, y)
			changed.Max.Y = y + 1
		}
		// The output buffer as the next frame finds it.
		switch op {
		case DisposalNone:
			copy(prev, cur)
		case DisposalBackground:
			clear(prev)
		}
	}
	if changed.Empty() {
		return image.Rectangle{Min: r.Min, Max: r.Min.Add(image.Pt(1, 1))}
	}
	return changed
}

// row writes to dst the colour of the pixels of m from x0 to x1 in row
// y, as Canvases takes them from the frame that a decoder decodes from
// what png.Encode writes for m in the format of the datastream: the
// palette entry of each index, the grey level as png.Encode converts it,
// or the truecolour that Canvases converts the decoded image to, which is
// what png.Encode writes. m is not a withAlpha.
func (z *reducer) row(dst []uint8, m image.Image, x0, x1, y int) {
	switch {
	case z.f.colorType == colorIndexed:
		if p, ok := m.(*image.Paletted); ok {
			for i, v := range p.Pix[p.PixOffset(x0, y):][:x1-x0] {
				copy(dst[4*i:], z.lut[v][:])
			}
			return
		}
		pm := m.(image.PalettedImage)
		for x := x0; x < x1; x++ {
			copy(dst[4*(x-x0):], z.lut[pm.ColorIndexAt(x, y)][:])
		}
	case z.f.colorType == colorGray && z.f.depth == 8:
		g, _ := m.(*image.Gray)
		for x := x0; x < x1; x++ {
			var v uint8
			if g != nil {
				v = g.Pix[g.PixOffset(x, y)]
			} else {
				v = color.GrayModel.Convert(m.At(x, y)).(color.Gray).Y
			}
			d := dst[4*(x-x0):][:4]
			d[0], d[1], d[2], d[3] = v, v, v, 0xff
		}
	case z.f.colorType == colorGray:
		for x := x0; x < x1; x++ {
			v := color.Gray16Model.Convert(m.At(x, y)).(color.Gray16).Y
			putNRGBA64(dst[8*(x-x0):][:8], color.NRGBA64{v, v, v, 0xffff})
		}
	case z.c.bpp == 8:
		nrgba64Row(dst, m, x0, x1, y)
	default:
		nrgbaRow(dst, m, x0, x1, y, &z.p)
	}
}

// differ returns the first pixel at which a and b, of bpp bytes per
// pixel, differ and one past the last, or 0 and 0 when they are the same.
func differ(a, b []uint8, bpp int) (lo, hi int) {
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if i == len(a) {
		return 0, 0
	}
	j := len(a)
	for a[j-1] == b[j-1] {
		j--
	}
	return i / bpp, (j + bpp - 1) / bpp
}

// nonzero returns the first pixel of a, of bpp bytes per pixel, that is
// not transparent black, all its bytes 0, and one past the last, or 0 and
// 0 when there is none.
func nonzero(a []uint8, bpp int) (lo, hi int) {
	i := 0
	for i < len(a) && a[i] == 0 {
		i++
	}
	if i == len(a) {
		return 0, 0
	}
	j := len(a)
	for a[j-1] == 0 {
		j--
	}
	return i / bpp, (j + bpp - 1) / bpp
}

// crop returns the part r of m, the image that prepare returns for the
// format f, as an image that png.Encode writes in that format.
func (f *pngFormat) crop(m image.Image, r image.Rectangle) image.Image {
	if r == m.Bounds() {
		return m
	}
	if w, ok := m.(withAlpha); ok {
		m = w.Image
	}
	switch s := m.(type) {
	case interface {
		SubImage(image.Rectangle) image.Image
	}:
		m = s.SubImage(r)
	case image.PalettedImage:
		m = croppedPaletted{s, r}
	default:
		m = cropped{m, r}
	}
	// Part of an image that is not opaque may be.
	if f.colorType == colorRGBA && opaque(m) {
		m = withAlpha{m}
	}
	return m
}

// cropped is part of an image without a SubImage method.
type cropped struct {
	image.Image
	r image.Rectangle
}

func (c cropped) Bounds() image.Rectangle { return c.r }

// croppedPaletted is part of an image.PalettedImage without a SubImage
// method, which png.Encode writes by its indices.
type croppedPaletted struct {
	image.PalettedImage
	r image.Rectangle
}

func (c croppedPaletted) Bounds() image.Rectangle { return c.r }
