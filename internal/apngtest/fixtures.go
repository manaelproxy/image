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

package apngtest

import (
	"fmt"
	"image"
	"image/color"

	"manael.org/x/image/internal/imagetest"
)

// Solid returns an image of r whose pixels are all c.
func Solid(r image.Rectangle, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// Gradient returns a w × h translucent gradient.
func Gradient(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 0x80, uint8(0x40 + x%0x80)})
		}
	}
	return m
}

// PaletteChunks returns a PLTE chunk of n entries, and a tRNS chunk of
// the first n/2 alphas when trns is set, with the palette they describe.
func PaletteChunks(n int, trns bool) ([]Chunk, color.Palette) {
	var plte, alpha []byte
	var p color.Palette
	for i := range n {
		c := color.NRGBA{uint8(i * 37), uint8(255 - i*11), uint8(i * 5), 0xff}
		if trns && i < n/2 {
			c.A = uint8(i * 255 / n)
			alpha = append(alpha, c.A)
		}
		plte = append(plte, c.R, c.G, c.B)
		p = append(p, c)
	}
	cs := []Chunk{{Type: "PLTE", Data: plte}}
	if trns {
		cs = append(cs, Chunk{Type: "tRNS", Data: alpha})
	}
	return cs, p
}

// Patterned returns an image of r in format f: an *image.Paletted of p
// for indexed colour, and otherwise a pattern that varies every sample,
// grey for the greyscale types.
func Patterned(r image.Rectangle, f Format, p color.Palette, seed int) image.Image {
	if f.ColorType == 3 {
		m := image.NewPaletted(r, p)
		for i := range m.Pix {
			m.Pix[i] = uint8((i*7 + seed) % len(p))
		}
		return m
	}
	m := image.NewNRGBA64(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := uint16((x*0x1357 + y*0x2468 + seed*0x0f0f) & 0xffff)
			c := color.NRGBA64{v, v ^ 0x5555, ^v, 0xffff - v/3}
			if f.ColorType == 0 || f.ColorType == 4 {
				c.G, c.B = c.R, c.R
			}
			if f.ColorType == 0 || f.ColorType == 2 {
				c.A = 0xffff
			}
			m.SetNRGBA64(x, y, c)
		}
	}
	return m
}

// SequenceAnimation returns the fixture of s, in 8-bit RGBA, played plays
// times. When hidden is set, the default image is a separate translucent
// gradient, not part of the animation; otherwise it is the first frame,
// which covers the canvas in every sequence. Durations are coded in
// milliseconds.
func SequenceAnimation(s *imagetest.Sequence, hidden bool, plays uint32) *Animation {
	a := &Animation{Format: RGBA8, Width: uint32(s.Width), Height: uint32(s.Height), Plays: plays, Split: 2}
	for _, f := range s.Frames {
		fr := Frame{Image: f.Image, DelayNum: uint16(f.DurationMS), DelayDen: 1000, Blend: 1}
		if f.Overwrite {
			fr.Blend = 0
		}
		if f.DisposeBackground {
			fr.Dispose = 1
		}
		a.Frames = append(a.Frames, fr)
	}
	if hidden {
		a.Hidden = Gradient(s.Width, s.Height)
	} else if a.Frames[0].Image.Bounds() != image.Rect(0, 0, s.Width, s.Height) {
		panic(fmt.Sprintf("apngtest: frame 0 of %s does not cover the canvas", s.Name))
	}
	return a
}

// FormatCase is a colour type and bit depth of Table 12, with or without
// interlacing and a tRNS chunk.
type FormatCase struct {
	Format Format
	TRNS   bool
}

func (c FormatCase) String() string {
	return fmt.Sprintf("ct%d/depth%d/interlace%d/trns=%v", c.Format.ColorType, c.Format.Depth, c.Format.Interlace, c.TRNS)
}

// FormatCases returns every colour type and bit depth of Table 12, with
// and without Adam7 interlacing, and with and without a tRNS chunk for
// the colour types without alpha.
func FormatCases() []FormatCase {
	depths := map[uint8][]uint8{0: {1, 2, 4, 8, 16}, 2: {8, 16}, 3: {1, 2, 4, 8}, 4: {8, 16}, 6: {8, 16}}
	var cs []FormatCase
	for _, ct := range []uint8{0, 2, 3, 4, 6} {
		for _, depth := range depths[ct] {
			for _, interlace := range []uint8{0, 1} {
				for _, trns := range []bool{false, true} {
					if trns && (ct == 4 || ct == 6) {
						continue
					}
					cs = append(cs, FormatCase{Format{ColorType: ct, Depth: depth, Interlace: interlace}, trns})
				}
			}
		}
	}
	return cs
}

// Animation returns the fixture of c: a 21 × 13 output buffer, with a
// default image outside the animation and four frames, from the whole
// buffer down to one pixel, that cycle through both blending methods and
// the three disposal methods and through delays of 0 to 3 hundredths of a
// second. Indexed colour has a palette of up to 200 colours, half of them
// translucent with tRNS. Greyscale and truecolour with tRNS make the
// colour of the first pixel of the frames transparent.
func (c FormatCase) Animation() *Animation {
	f := c.Format
	var before []Chunk
	var pal color.Palette
	switch {
	case f.ColorType == 3:
		before, pal = PaletteChunks(min(1<<f.Depth, 200), c.TRNS)
	case c.TRNS:
		// The transparent colour is the first pixel of the frames, whose
		// samples are those of x = y = 0 at their bit depth.
		px := color.NRGBA64Model.Convert(Patterned(image.Rect(0, 0, 1, 1), f, nil, 1).At(0, 0)).(color.NRGBA64)
		sh := 16 - f.Depth
		if f.ColorType == 0 {
			before = []Chunk{{Type: "tRNS", Data: []byte{byte(px.R >> sh >> 8), byte(px.R >> sh)}}}
		} else {
			before = []Chunk{{Type: "tRNS", Data: []byte{
				byte(px.R >> sh >> 8), byte(px.R >> sh), byte(px.G >> sh >> 8), byte(px.G >> sh), byte(px.B >> sh >> 8), byte(px.B >> sh),
			}}}
		}
	}
	a := &Animation{Format: f, Width: 21, Height: 13, Before: before, Plays: 0, Split: 3,
		Hidden: Patterned(image.Rect(0, 0, 21, 13), f, pal, 0)}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 21, 13), image.Rect(3, 2, 12, 7), image.Rect(20, 12, 21, 13), image.Rect(1, 0, 6, 13)} {
		a.Frames = append(a.Frames, Frame{Image: Patterned(r, f, pal, i+1), DelayNum: uint16(i), Blend: uint8(i % 2), Dispose: uint8(i % 3)})
	}
	return a
}

// DisposalCase is an animation on a 3 × 1 output buffer of 8-bit RGBA,
// with the pixels that Section 11.3.6.2 makes the output buffer hold after
// each frame.
type DisposalCase struct {
	Name      string
	Animation *Animation
	Want      [][3]color.NRGBA
}

// DisposalCases returns animations that use each disposal method: with
// APNG_DISPOSE_OP_BACKGROUND on a frame that covers the output buffer and
// is drawn with APNG_BLEND_OP_OVER, and with APNG_DISPOSE_OP_PREVIOUS
// after each of the others and on the first frame, which Section 11.3.6.2
// says to treat as APNG_DISPOSE_OP_BACKGROUND, with and without a default
// image outside the animation.
func DisposalCases() []DisposalCase {
	var (
		red   = color.NRGBA{0xff, 0, 0, 0xff}
		green = color.NRGBA{0, 0xff, 0, 0xff}
		blue  = color.NRGBA{0, 0, 0xff, 0xff}
		none  = color.NRGBA{}
		// olive is green of alpha 0x80 over red, Section 13.16: alpha
		// 0x80 + 0xff × 0x7f / 0xff = 0xff, red 0xff × 0x7f / 0xff and
		// green 0xff × 0x80 / 0xff.
		olive = color.NRGBA{0x7f, 0x80, 0, 0xff}
	)
	px := func(x int) image.Rectangle { return image.Rect(x, 0, x+1, 1) }
	all := image.Rect(0, 0, 3, 1)
	cases := []struct {
		name   string
		frames []Frame
		hidden image.Image
		want   [][3]color.NRGBA
	}{{
		name: "none",
		frames: []Frame{
			{Image: Solid(all, red)},
			{Image: Solid(px(1), green), Dispose: 0},
			{Image: Solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, green, blue}},
	}, {
		name: "background",
		frames: []Frame{
			{Image: Solid(all, red)},
			{Image: Solid(px(1), green), Dispose: 1},
			{Image: Solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, none, blue}},
	}, {
		// The disposal of a frame follows its display, so a frame that
		// covers the output buffer is still drawn with OVER onto the
		// buffer before it.
		name: "background after a whole frame drawn with OVER",
		frames: []Frame{
			{Image: Solid(all, red)},
			{Image: Solid(all, color.NRGBA{0, 0xff, 0, 0x80}), Blend: 1, Dispose: 1},
			{Image: Solid(px(1), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {olive, olive, olive}, {none, blue, none}},
	}, {
		name: "previous",
		frames: []Frame{
			{Image: Solid(all, red)},
			{Image: Solid(px(1), green), Dispose: 2},
			{Image: Solid(px(2), blue), Dispose: 2},
			{Image: Solid(px(0), green)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, red, blue}, {green, red, red}},
	}, {
		name: "previous after background",
		frames: []Frame{
			{Image: Solid(all, red), Dispose: 1},
			{Image: Solid(px(1), green), Dispose: 2},
			{Image: Solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {none, green, none}, {none, none, blue}},
	}, {
		name: "previous on the first frame",
		frames: []Frame{
			{Image: Solid(all, red), Dispose: 2},
			{Image: Solid(px(1), green)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {none, green, none}},
	}, {
		name:   "previous on the first frame after a hidden default image",
		hidden: Solid(all, blue),
		frames: []Frame{
			{Image: Solid(px(0), red), Dispose: 2},
			{Image: Solid(px(1), green)},
		},
		want: [][3]color.NRGBA{{red, none, none}, {none, green, none}},
	}}
	var out []DisposalCase
	for _, c := range cases {
		out = append(out, DisposalCase{
			Name:      c.name,
			Animation: &Animation{Format: RGBA8, Width: 3, Height: 1, Frames: c.frames, Hidden: c.hidden},
			Want:      c.want,
		})
	}
	return out
}
