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
	"fmt"
	"image"
	"image/color"
	"math"
)

// Sequence is an animation of the corpus: frames drawn onto a canvas in
// turn, with the parameters of an animated WebP frame (RFC 9649, Section
// 2.7.1.1).
type Sequence struct {
	// Name is unique among the sequences and stable.
	Name string
	// Source records the generators of the frames and their parameters.
	Source string
	// Width and Height are the size of the canvas.
	Width, Height int
	Frames        []SequenceFrame
}

// SequenceFrame is one frame of a Sequence.
type SequenceFrame struct {
	// Image is the frame. Its bounds are its rectangle on the canvas,
	// which is inside the canvas and starts at even coordinates, as
	// WebP requires.
	Image image.Image
	// DurationMS is the time the frame is displayed, in milliseconds.
	DurationMS int
	// Overwrite draws the frame by replacing the pixels of its rectangle
	// instead of alpha-blending it.
	Overwrite bool
	// DisposeBackground clears the frame's rectangle to transparent black
	// after it has been displayed.
	DisposeBackground bool
	// Lossless asks for the frame to be coded losslessly; the others are
	// coded lossily.
	Lossless bool
}

// Sequences returns the animated sequences. Together they cover full and
// partial frames at offsets, opaque, binary and translucent alpha, both
// blending and both disposal methods, lossy, lossless and mixed frames,
// odd frame sizes and zero durations. Like Corpus, it builds the images
// afresh on every call.
func Sequences() []Sequence {
	type frame struct {
		desc string
		SequenceFrame
	}
	var ss []Sequence
	add := func(name string, w, h int, frames ...frame) {
		s := Sequence{Name: name, Width: w, Height: h}
		s.Source = fmt.Sprintf("generated: %dx%d canvas;", w, h)
		for _, f := range frames {
			s.Frames = append(s.Frames, f.SequenceFrame)
			s.Source += " " + f.desc + ";"
		}
		ss = append(ss, s)
	}
	// f returns a frame of m placed at (x, y).
	f := func(desc string, m *image.NRGBA, x, y, ms int, overwrite, dispose, lossless bool) frame {
		m.Rect = m.Rect.Add(image.Pt(x, y))
		return frame{
			desc: fmt.Sprintf("%s at (%d,%d), %d ms, overwrite %v, dispose %v, lossless %v", desc, x, y, ms, overwrite, dispose, lossless),
			SequenceFrame: SequenceFrame{
				Image: m, DurationMS: ms, Overwrite: overwrite, DisposeBackground: dispose, Lossless: lossless,
			},
		}
	}
	const (
		blend, overwrite = false, true
		keep, dispose    = false, true
		lossy, lossless  = false, true
	)

	add("anim-lossless", 96, 64,
		f("illustration(96x64, seed 30)", illustration(96, 64, 30), 0, 0, 100, blend, keep, lossless),
		f("alphaRamp(40x30, seed 31)", alphaRamp(40, 30, 31), 10, 8, 80, blend, dispose, lossless),
		f("alphaBinary(48x32, seed 32)", alphaBinary(48, 32, 32), 44, 28, 0, overwrite, keep, lossless),
		f("alphaRampVertical(31x21, seed 33)", alphaRampVertical(31, 21, 33), 50, 30, 60, blend, keep, lossless),
		f("alphaTransparent(20x16, seed 34)", alphaTransparent(20, 16, 34), 0, 0, 0, overwrite, dispose, lossless),
		f("photo(2x2, seed 35)", photo(2, 2, 35), 94, 62, 40, blend, keep, lossless),
	)
	add("anim-lossy", 128, 96,
		f("photo(128x96, seed 40)", photo(128, 96, 40), 0, 0, 100, overwrite, keep, lossy),
		f("alphaBinary(64x48, seed 41)", alphaBinary(64, 48, 41), 16, 12, 70, blend, dispose, lossy),
		f("photo(50x40, seed 42)", photo(50, 40, 42), 70, 50, 0, overwrite, keep, lossy),
		f("alphaRamp(33x27, seed 43)", alphaRamp(33, 27, 43), 2, 2, 50, blend, keep, lossy),
	)
	add("anim-mixed", 80, 60,
		f("illustration(80x60, seed 50)", illustration(80, 60, 50), 0, 0, 120, blend, dispose, lossless),
		f("photo(80x60, seed 51)", photo(80, 60, 51), 0, 0, 0, blend, keep, lossy),
		f("alphaBinary(36x28, seed 52)", alphaBinary(36, 28, 52), 30, 20, 90, blend, dispose, lossless),
		f("alphaRamp(25x19, seed 53)", alphaRamp(25, 19, 53), 6, 40, 30, overwrite, keep, lossy),
		f("illustration(17x13, seed 54)", illustration(17, 13, 54), 62, 46, 0, overwrite, dispose, lossless),
	)
	return ss
}

// Canvases returns the canvas displayed with each frame of s, assembled
// as RFC 9649, Section 2.7.2, describes: the canvas starts transparent
// black, the previous frame's rectangle is cleared to transparent black
// when it is disposed of, and each frame is drawn by replacing its
// rectangle or by alpha-blending it with the formula of Section 2.7.1.1,
// computed in floating point and rounded to the nearest integer. It is a
// plain reference for the canvas assembly of a decoder, not a fast one.
//
// A frame of type *image.YCbCr or *image.NYCbCrA is converted to RGB with
// color.YCbCrToRGB, and any other with color.NRGBAModel.
func (s *Sequence) Canvases() []*image.NRGBA {
	canvas := image.NewNRGBA(image.Rect(0, 0, s.Width, s.Height))
	var out []*image.NRGBA
	var disposed image.Rectangle
	for _, f := range s.Frames {
		for y := disposed.Min.Y; y < disposed.Max.Y; y++ {
			for x := disposed.Min.X; x < disposed.Max.X; x++ {
				canvas.SetNRGBA(x, y, color.NRGBA{})
			}
		}
		disposed = image.Rectangle{}
		var r image.Rectangle // A frame without an image draws nothing.
		if f.Image != nil {
			r = f.Image.Bounds().Intersect(canvas.Rect)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				src := nrgbaAt(f.Image, x, y)
				if !f.Overwrite {
					src = blendOver(src, canvas.NRGBAAt(x, y))
				}
				canvas.SetNRGBA(x, y, src)
			}
		}
		out = append(out, image.NewNRGBA(canvas.Rect))
		copy(out[len(out)-1].Pix, canvas.Pix)
		if f.DisposeBackground {
			disposed = r
		}
	}
	return out
}

// blendOver returns src alpha-blended onto dst, with the formula of RFC
// 9649, Section 2.7.1.1:
//
//	blend.A = src.A + dst.A * (1 - src.A / 255)
//	blend.RGB = (src.RGB * src.A + dst.RGB * dst.A * (1 - src.A / 255)) / blend.A
//
// Both sides of each fraction are multiplied by 255, so that they are
// integers that float64 holds exactly and a result halfway between two
// integers is computed exactly too, and then rounded half up.
func blendOver(src, dst color.NRGBA) color.NRGBA {
	sa := float64(src.A)
	dw := float64(dst.A) * (255 - sa) // dst.A * (1 - src.A / 255) * 255
	aw := sa*255 + dw                 // blend.A * 255
	if aw == 0 {
		return color.NRGBA{}
	}
	round := func(v float64) uint8 { return uint8(math.Floor(v + 0.5)) }
	c := func(s, d uint8) uint8 { return round((float64(s)*sa*255 + float64(d)*dw) / aw) }
	return color.NRGBA{c(src.R, dst.R), c(src.G, dst.G), c(src.B, dst.B), round(aw / 255)}
}

// nrgbaAt returns the non-premultiplied colour of m at (x, y). YCbCr is
// converted with color.YCbCrToRGB, so that the colour of a translucent
// pixel is not rounded through premultiplied 16-bit values.
func nrgbaAt(m image.Image, x, y int) color.NRGBA {
	switch m := m.(type) {
	case *image.NYCbCrA:
		c := m.NYCbCrAAt(x, y)
		r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
		return color.NRGBA{r, g, b, c.A}
	case *image.YCbCr:
		c := m.YCbCrAt(x, y)
		r, g, b := color.YCbCrToRGB(c.Y, c.Cb, c.Cr)
		return color.NRGBA{r, g, b, 0xff}
	}
	return color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
}
