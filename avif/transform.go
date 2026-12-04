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

package avif

import (
	"image"

	"manael.org/x/image/internal/heif"
)

// placement maps the pixels of the image that Decode returns, width ×
// height pixels, to those of the decoded frame: pixel (x, y) of the image
// is pixel (x0 + xx·x + xy·y, y0 + yx·x + yy·y) of the frame. The
// transformative properties crop, rotate by multiples of 90 degrees and
// mirror, so the matrix is one of the eight that map the axes onto the
// axes, with one of xx and xy, and one of yx and yy, 1 or −1 and the
// other 0.
type placement struct {
	width, height  int
	x0, y0         int
	xx, xy, yx, yy int
}

// place returns the placement that applies the transformative properties
// ts, in their order of association, as HEIF applies them, to a frame of
// w × h pixels. uncropped reports that the file holds the un-cropped
// image as another item, which AVIF Section 2.2.3 requires when the
// clean aperture is not anchored at the top left of the image.
//
// Each property maps the pixels of the image it outputs to those of the
// image it is given, which place composes with the placement so far.
func place(w, h int, ts []heif.Transform, uncropped bool) (placement, error) {
	p := placement{width: w, height: h, xx: 1, yy: 1}
	for i := range ts {
		t := &ts[i]
		w, h := p.width, p.height
		switch t.Kind {
		case heif.CleanApertureTransform:
			r, err := cleanAperture(&t.Aperture, w, h)
			if err != nil {
				return placement{}, err
			}
			// AVIF Section 2.2.3 anchors the origin of the clean
			// aperture at the top left of its input image, unless the
			// un-cropped image is included as another item that is not
			// hidden.
			if r.Min != (image.Point{}) && !uncropped {
				return placement{}, FormatError("'clap' not anchored at the top left of the image without the un-cropped image")
			}
			p = p.then(r.Dx(), r.Dy(), r.Min.X, r.Min.Y, 1, 0, 0, 1)
		case heif.RotationTransform:
			// ISO/IEC 23008-12, ImageRotation: the angle is anticlockwise.
			// Pixel (x, y) of the image rotated by 90 degrees is pixel
			// (w − 1 − y, x) of the image given, by 180 degrees (w − 1 −
			// x, h − 1 − y), and by 270 degrees (y, h − 1 − x).
			switch t.Angle {
			case 1:
				p = p.then(h, w, w-1, 0, 0, -1, 1, 0)
			case 2:
				p = p.then(w, h, w-1, h-1, -1, 0, 0, -1)
			case 3:
				p = p.then(h, w, 0, h-1, 0, 1, -1, 0)
			}
		case heif.MirrorTransform:
			// ISO/IEC 23008-12:2022, Section 6.5.12, ImageMirror: axis 0
			// exchanges the top and bottom of the image, and axis 1 its
			// left and right, as libavif documents the field and avifdec
			// applies it.
			if t.Axis == 0 {
				p = p.then(w, h, 0, h-1, 1, 0, 0, -1)
			} else {
				p = p.then(w, h, w-1, 0, -1, 0, 0, 1)
			}
		}
	}
	return p, nil
}

// then returns the placement of an image of w × h pixels whose pixel
// (x, y) is pixel (x0 + xx·x + xy·y, y0 + yx·x + yy·y) of the image that
// p places.
func (p placement) then(w, h, x0, y0, xx, xy, yx, yy int) placement {
	return placement{
		width: w, height: h,
		x0: p.x0 + p.xx*x0 + p.xy*y0,
		y0: p.y0 + p.yx*x0 + p.yy*y0,
		xx: p.xx*xx + p.xy*yx, xy: p.xx*xy + p.xy*yy,
		yx: p.yx*xx + p.yy*yx, yy: p.yx*xy + p.yy*yy,
	}
}

// cleanAperture returns the rectangle of the clean aperture a in an
// image of w × h pixels. By the semantics of the CleanApertureBox of
// ISO/IEC 14496-12, which HEIF applies to an image item, the centre of
// the aperture is that of the image, ((w − 1)/2, (h − 1)/2), moved by
// horizOff and vertOff, so its left edge is horizOff + (w −
// cleanApertureWidth)/2 and its top edge vertOff + (h −
// cleanApertureHeight)/2.
//
// An aperture that does not lie inside the image returns a FormatError,
// and one whose size or edges are not whole pixels, which the package
// does not crop to, an UnsupportedError.
func cleanAperture(a *heif.CleanAperture, w, h int) (image.Rectangle, error) {
	if a.WidthN%a.WidthD != 0 || a.HeightN%a.HeightD != 0 {
		return image.Rectangle{}, UnsupportedError("'clap' of a fractional size")
	}
	cw, ch := int64(a.WidthN/a.WidthD), int64(a.HeightN/a.HeightD)
	left, ok1 := apertureEdge(a.HorizOffN, a.HorizOffD, int64(w), cw)
	top, ok2 := apertureEdge(a.VertOffN, a.VertOffD, int64(h), ch)
	if !ok1 || !ok2 {
		return image.Rectangle{}, UnsupportedError("'clap' at a fractional offset")
	}
	if left < 0 || top < 0 || left+cw > int64(w) || top+ch > int64(h) {
		return image.Rectangle{}, FormatError("'clap' clean aperture outside the image")
	}
	return image.Rect(int(left), int(top), int(left+cw), int(top+ch)), nil
}

// apertureEdge returns offN/offD + (size − clean)/2, the left or top edge
// of a clean aperture of clean pixels in an image of size pixels, and
// whether it is a whole number. Every term fits in an int64: the offset
// is at most 2³¹ in magnitude, and the sizes are at most 2³².
func apertureEdge(offN int32, offD uint32, size, clean int64) (int64, bool) {
	twice := 2 * int64(offN)
	if twice%int64(offD) != 0 {
		return 0, false
	}
	e := twice/int64(offD) + size - clean
	if e%2 != 0 {
		return 0, false
	}
	return e / 2, true
}

// identity reports whether p leaves the frame as it is, apart from a
// crop.
func (p *placement) identity() bool { return p.xx == 1 && p.yy == 1 }

// chroma returns the placement of the chroma samples of a frame whose
// chroma is subsampled horizontally if sx is set and vertically if sy
// is, in those of the image, whether the image's chroma is subsampled
// horizontally and vertically, and whether there is such a placement:
// whether the pixels of each block of the image that one chroma sample
// would cover, two pixels along each subsampled axis from the top left,
// are those that one chroma sample of the frame covers. A rotation by
// 90 or 270 degrees moves the subsampling of the frame's x axis to the
// image's y axis. The image is otherwise one whose chroma cannot stay
// subsampled, such as one cropped at an odd origin, or rotated or
// mirrored across an odd width or height.
func (p *placement) chroma(sx, sy bool) (c placement, ix, iy, ok bool) {
	c = *p
	// The image's x axis runs along the frame's x axis if xx is not 0,
	// and along its y axis otherwise; so does its y axis if xy is not 0.
	ix, iy = sx, sy
	if p.xx == 0 {
		ix = sy
	}
	if p.xy != 0 {
		iy = sx
	}
	if ix {
		c.width = (p.width + 1) / 2
	}
	if iy {
		c.height = (p.height + 1) / 2
	}
	okX, okY := true, true
	if sx {
		c.x0, okX = p.chromaOrigin(p.x0, p.xx, p.xy)
	}
	if sy {
		c.y0, okY = p.chromaOrigin(p.y0, p.yx, p.yy)
	}
	return c, ix, iy, okX && okY
}

// chromaOrigin returns, for one subsampled axis of the frame, the chroma
// sample on that axis of the image's block at (0, 0), and whether every
// block of the image takes its pixels from one chroma sample on it. s0
// is the position on the axis of the image's pixel (0, 0), and dx and dy
// its steps for a step in x and in y of the image, one of which is 0.
//
// Along the axis, the pixels of the k-th block of the image are the
// adjacent pair of pixels of the frame at s0 + 2k·d and s0 + (2k + 1)·d,
// d the step, which starts at s0 + 2k·d, or one before when d is −1, and
// must start at an even position to be the pair of one chroma sample.
// An image one pixel long along the axis has no pair, and its pixels
// take whatever sample covers them.
func (p *placement) chromaOrigin(s0, dx, dy int) (int, bool) {
	n := p.width
	if dx == 0 {
		n = p.height
	}
	if n == 1 {
		return s0 / 2, true
	}
	s := s0 + min(0, dx, dy)
	return s / 2, s%2 == 0
}

// apply returns the image m, which ToImage returned for the frame,
// transformed as p places it, with its bounds at the origin. It keeps
// the type of m. The chroma of an *image.YCbCr or *image.NYCbCrA stays
// subsampled along the axes of the image that the subsampled axes of
// the frame become, so that a 4:2:2 image rotated by 90 degrees becomes
// 4:4:0, and becomes 4:4:4 where it cannot stay subsampled, each pixel
// taking the chroma sample that covered it, as image/color reads m. A crop alone shares
// the pixels of m where the chroma stays subsampled; otherwise apply
// allocates the pixels of the image.
func (p *placement) apply(m image.Image) image.Image {
	if p.identity() && p.x0 == 0 && p.y0 == 0 && m.Bounds() == image.Rect(0, 0, p.width, p.height) {
		return m
	}
	r := image.Rect(0, 0, p.width, p.height)
	switch m := m.(type) {
	case *image.Gray:
		pix, stride := p.pixels(m.Pix, m.Stride, 1)
		return &image.Gray{Pix: pix, Stride: stride, Rect: r}
	case *image.Gray16:
		pix, stride := p.pixels(m.Pix, m.Stride, 2)
		return &image.Gray16{Pix: pix, Stride: stride, Rect: r}
	case *image.NRGBA:
		pix, stride := p.pixels(m.Pix, m.Stride, 4)
		return &image.NRGBA{Pix: pix, Stride: stride, Rect: r}
	case *image.NRGBA64:
		pix, stride := p.pixels(m.Pix, m.Stride, 8)
		return &image.NRGBA64{Pix: pix, Stride: stride, Rect: r}
	case *image.RGBA:
		pix, stride := p.pixels(m.Pix, m.Stride, 4)
		return &image.RGBA{Pix: pix, Stride: stride, Rect: r}
	case *image.RGBA64:
		pix, stride := p.pixels(m.Pix, m.Stride, 8)
		return &image.RGBA64{Pix: pix, Stride: stride, Rect: r}
	case *image.YCbCr:
		return p.ycbcr(m)
	case *image.NYCbCrA:
		a, stride := p.pixels(m.A, m.AStride, 1)
		return &image.NYCbCrA{YCbCr: *p.ycbcr(&m.YCbCr), A: a, AStride: stride}
	}
	// ToImage returns none of the other types.
	panic("avif: transform of an image of an unexpected type")
}

// ycbcr transforms a 4:2:0, 4:2:2 or 4:4:4 *image.YCbCr at the origin,
// as ToImage returns it.
func (p *placement) ycbcr(m *image.YCbCr) *image.YCbCr {
	r := image.Rect(0, 0, p.width, p.height)
	sx := m.SubsampleRatio != image.YCbCrSubsampleRatio444
	sy := m.SubsampleRatio == image.YCbCrSubsampleRatio420
	if c, ix, iy, ok := p.chroma(sx, sy); ok {
		ratio := image.YCbCrSubsampleRatio444
		switch {
		case ix && iy:
			ratio = image.YCbCrSubsampleRatio420
		case ix:
			ratio = image.YCbCrSubsampleRatio422
		case iy:
			ratio = image.YCbCrSubsampleRatio440
		}
		out := &image.YCbCr{Rect: r, SubsampleRatio: ratio}
		out.Y, out.YStride = p.pixels(m.Y, m.YStride, 1)
		out.Cb, out.CStride = c.pixels(m.Cb, m.CStride, 1)
		out.Cr, _ = c.pixels(m.Cr, m.CStride, 1)
		return out
	}
	out := image.NewYCbCr(r, image.YCbCrSubsampleRatio444)
	p.remap(out.Y, out.YStride, m.Y, m.YStride, 1, false, false)
	p.remap(out.Cb, out.CStride, m.Cb, m.CStride, 1, sx, sy)
	p.remap(out.Cr, out.CStride, m.Cr, m.CStride, 1, sx, sy)
	return out
}

// pixels returns the samples of a plane of the image, n bytes each, and
// their stride, from those of src, a plane of the frame with the given
// stride: src itself from the image's first sample when p only crops,
// and a new plane otherwise.
func (p *placement) pixels(src []byte, stride, n int) ([]byte, int) {
	if p.identity() {
		return src[p.y0*stride+p.x0*n:], stride
	}
	dst := make([]byte, p.width*p.height*n)
	p.remap(dst, p.width*n, src, stride, n, false, false)
	return dst, p.width * n
}

// remap writes to dst, a plane of the image of n-byte samples with the
// given stride, the samples of src, a plane of the frame, that p places
// there, or with sx or sy set, the samples of a plane of the frame that
// is subsampled horizontally or vertically, which cover them.
func (p *placement) remap(dst []byte, dstStride int, src []byte, srcStride, n int, sx, sy bool) {
	var shX, shY uint
	if sx {
		shX = 1
	}
	if sy {
		shY = 1
	}
	for y := range p.height {
		row := dst[y*dstStride : y*dstStride+p.width*n]
		sx, sy := p.x0+p.xy*y, p.y0+p.yy*y
		for x := 0; x < len(row); x += n {
			i := sy>>shY*srcStride + sx>>shX*n
			copy(row[x:x+n], src[i:i+n])
			sx += p.xx
			sy += p.yx
		}
	}
}
