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
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"reflect"
	"runtime"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

// sequenceAnimation returns the fixture of s, in 8-bit RGBA, played plays
// times. When hidden is set, the default image is a separate image, not
// part of the animation; otherwise it is the first frame, which covers the
// canvas in every sequence. Durations are coded in milliseconds.
func sequenceAnimation(t testing.TB, s *imagetest.Sequence, hidden bool, plays uint32) *animation {
	t.Helper()
	a := &animation{f: rgba8, width: uint32(s.Width), height: uint32(s.Height), plays: plays, split: 2}
	for _, f := range s.Frames {
		fr := frame{m: f.Image, delayNum: uint16(f.DurationMS), delayDen: 1000}
		if f.Overwrite {
			fr.blend = 0
		} else {
			fr.blend = 1
		}
		if f.DisposeBackground {
			fr.dispose = 1
		}
		a.frames = append(a.frames, fr)
	}
	if hidden {
		a.hidden = gradient(s.Width, s.Height)
	} else if a.frames[0].m.Bounds() != image.Rect(0, 0, s.Width, s.Height) {
		t.Fatalf("%s: frame 0 does not cover the canvas", s.Name)
	}
	return a
}

// gradient returns a w × h translucent gradient.
func gradient(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 0x80, uint8(0x40 + x%0x80)})
		}
	}
	return m
}

// samePixels reports an error unless a and b have the same bounds and
// the same non-premultiplied 16-bit colour at every pixel.
func samePixels(a, b image.Image) error {
	if a.Bounds() != b.Bounds() {
		return fmt.Errorf("bounds %v, want %v", a.Bounds(), b.Bounds())
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ca, cb := nrgba64At(a, x, y), nrgba64At(b, x, y)
			if ca != cb {
				return fmt.Errorf("pixel (%d,%d) is %v, want %v", x, y, ca, cb)
			}
		}
	}
	return nil
}

// configOf returns what DecodeAllConfig should report for a.
func configOf(a *Animation) AnimationConfig {
	c := AnimationConfig{Config: a.Config, Frames: len(a.Frames)}
	b := a.Default.Bounds()
	c.FramePixels = b.Dx() * b.Dy()
	for i, f := range a.Frames {
		if i == 0 && a.DefaultIsFrame {
			continue
		}
		b := f.Image.Bounds()
		c.FramePixels += b.Dx() * b.Dy()
	}
	return c
}

// decode decodes data with DecodeAll and checks that DecodeAllConfig
// describes the result.
func decode(t *testing.T, data []byte) *Animation {
	t.Helper()
	a, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	c, err := DecodeAllConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAllConfig: %v", err)
	}
	if want := configOf(a); c != want {
		t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
	}
	return a
}

// canvases collects copies of the canvases of a.
func canvases(a *Animation) []image.Image {
	var out []image.Image
	for _, c := range a.Canvases() {
		switch c := c.(type) {
		case *image.NRGBA:
			out = append(out, &image.NRGBA{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		case *image.NRGBA64:
			out = append(out, &image.NRGBA64{Pix: bytes.Clone(c.Pix), Stride: c.Stride, Rect: c.Rect})
		}
	}
	return out
}

// TestSequences decodes the corpus's animated sequences, with the default
// image as the first frame and apart from the animation, and checks the
// frames as they are coded and the canvases against the reference
// assembly of imagetest, which follows the same rules for these frames:
// a canvas that starts transparent black, replacing or OVER, and disposal
// to transparent black.
func TestSequences(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hidden=%v", s.Name, hidden), func(t *testing.T) {
				fx := sequenceAnimation(t, &s, hidden, 3)
				a := decode(t, fx.file(t))

				if a.Config != (image.Config{ColorModel: color.NRGBAModel, Width: s.Width, Height: s.Height}) {
					t.Errorf("Config = %+v", a.Config)
				}
				if a.LoopCount != 3 || a.DefaultIsFrame == hidden || len(a.Frames) != len(s.Frames) {
					t.Fatalf("LoopCount %d, DefaultIsFrame %v, %d frames", a.LoopCount, a.DefaultIsFrame, len(a.Frames))
				}
				wantDefault := image.Image(fx.hidden)
				if !hidden {
					wantDefault = s.Frames[0].Image
				}
				if err := samePixels(a.Default, wantDefault); err != nil {
					t.Errorf("default image: %v", err)
				}
				if !hidden && a.Frames[0].Image != a.Default {
					t.Error("Frames[0].Image is not Default")
				}
				for i, f := range a.Frames {
					sf := s.Frames[i]
					if _, ok := f.Image.(*image.NRGBA); !ok {
						t.Errorf("frame %d is %T", i, f.Image)
					}
					if err := samePixels(f.Image, sf.Image); err != nil {
						t.Errorf("frame %d: %v", i, err)
					}
					if got, want := f.Duration(), time.Duration(sf.DurationMS)*time.Millisecond; got != want {
						t.Errorf("frame %d: Duration %v, want %v", i, got, want)
					}
					if (f.Blend == BlendSource) != sf.Overwrite || (f.Dispose == DisposalBackground) != sf.DisposeBackground {
						t.Errorf("frame %d: blend %d, dispose %d", i, f.Blend, f.Dispose)
					}
				}
				want := s.Canvases()
				got := canvases(a)
				if len(got) != len(want) {
					t.Fatalf("%d canvases, want %d", len(got), len(want))
				}
				for i := range got {
					if err := samePixels(got[i], want[i]); err != nil {
						t.Errorf("canvas %d: %v", i, err)
					}
				}
			})
		}
	}
}

// solid returns an image of r whose pixels are all c.
func solid(r image.Rectangle, c color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			m.SetNRGBA(x, y, c)
		}
	}
	return m
}

// TestDisposal checks each disposal method on a 3 × 1 canvas, with the
// pixels that Section 11.3.6.2 makes the output buffer hold after each
// frame, and that APNG_DISPOSE_OP_PREVIOUS on the first frame is treated
// as APNG_DISPOSE_OP_BACKGROUND.
func TestDisposal(t *testing.T) {
	var (
		red   = color.NRGBA{0xff, 0, 0, 0xff}
		green = color.NRGBA{0, 0xff, 0, 0xff}
		blue  = color.NRGBA{0, 0, 0xff, 0xff}
		none  = color.NRGBA{}
	)
	px := func(x int) image.Rectangle { return image.Rect(x, 0, x+1, 1) }
	all := image.Rect(0, 0, 3, 1)
	tests := []struct {
		name   string
		frames []frame
		hidden image.Image
		want   [][3]color.NRGBA
	}{{
		name: "none",
		frames: []frame{
			{m: solid(all, red)},
			{m: solid(px(1), green), dispose: 0},
			{m: solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, green, blue}},
	}, {
		name: "background",
		frames: []frame{
			{m: solid(all, red)},
			{m: solid(px(1), green), dispose: 1},
			{m: solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, none, blue}},
	}, {
		name: "previous",
		frames: []frame{
			{m: solid(all, red)},
			{m: solid(px(1), green), dispose: 2},
			{m: solid(px(2), blue), dispose: 2},
			{m: solid(px(0), green)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {red, green, red}, {red, red, blue}, {green, red, red}},
	}, {
		name: "previous after background",
		frames: []frame{
			{m: solid(all, red), dispose: 1},
			{m: solid(px(1), green), dispose: 2},
			{m: solid(px(2), blue)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {none, green, none}, {none, none, blue}},
	}, {
		name: "previous on the first frame",
		frames: []frame{
			{m: solid(all, red), dispose: 2},
			{m: solid(px(1), green)},
		},
		want: [][3]color.NRGBA{{red, red, red}, {none, green, none}},
	}, {
		name:   "previous on the first frame after a hidden default image",
		hidden: solid(all, blue),
		frames: []frame{
			{m: solid(px(0), red), dispose: 2},
			{m: solid(px(1), green)},
		},
		want: [][3]color.NRGBA{{red, none, none}, {none, green, none}},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := &animation{f: rgba8, width: 3, height: 1, frames: tt.frames, hidden: tt.hidden}
			a := decode(t, fx.file(t))
			got := canvases(a)
			if len(got) != len(tt.want) {
				t.Fatalf("%d canvases, want %d", len(got), len(tt.want))
			}
			for i, c := range got {
				for x, want := range tt.want[i] {
					if c := c.(*image.NRGBA).NRGBAAt(x, 0); c != want {
						t.Errorf("canvas %d: pixel %d is %v, want %v", i, x, c, want)
					}
				}
			}
		})
	}
}

// overRef is the OVER operation of Canvases in floating point, on alpha as
// a fraction of max, rounded half up.
func overRef(src, dst [4]float64, max float64) [4]uint16 {
	sa, da := src[3]/max, dst[3]/max
	oa := sa + da*(1-sa)
	var out [4]uint16
	if oa == 0 {
		return out
	}
	for c := range 3 {
		v := (src[c]*sa + dst[c]*da*(1-sa)) / oa
		out[c] = uint16(v + 0.5)
	}
	// Computed from the integers, so that a result halfway between two
	// integers is exact.
	out[3] = uint16((src[3]*max+dst[3]*(max-src[3]))/max + 0.5)
	return out
}

// TestBlendOver checks APNG_BLEND_OP_OVER at 8 and 16 bits against
// overRef, over opaque, translucent and transparent output buffers.
func TestBlendOver(t *testing.T) {
	values := []uint16{0, 1, 0x40, 0x7f, 0x80, 0xc0, 0xfe, 0xff}
	t.Run("8-bit", func(t *testing.T) {
		for _, sa := range values {
			for _, da := range values {
				src := []uint8{0x10, 0x80, 0xf0, uint8(sa)}
				dst := []uint8{0xf0, 0x40, 0x20, uint8(da)}
				got := bytes.Clone(dst)
				blendRow(got, src)
				w := overRef([4]float64{0x10, 0x80, 0xf0, float64(sa)}, [4]float64{0xf0, 0x40, 0x20, float64(da)}, 0xff)
				want := []uint8{uint8(w[0]), uint8(w[1]), uint8(w[2]), uint8(w[3])}
				if !bytes.Equal(got, want) {
					t.Errorf("src %v over dst %v = %v, want %v", src, dst, got, want)
				}
			}
		}
	})
	t.Run("16-bit", func(t *testing.T) {
		for _, sa8 := range values {
			for _, da8 := range values {
				sa, da := sa8*0x101-sa8/3, da8*0x101
				s := [4]uint16{0x1234, 0x8000, 0xfedc, sa}
				d := [4]uint16{0xf00f, 0x4321, 0x0002, da}
				var src, dst []uint8
				for c := range 4 {
					src = append(src, uint8(s[c]>>8), uint8(s[c]))
					dst = append(dst, uint8(d[c]>>8), uint8(d[c]))
				}
				got := bytes.Clone(dst)
				blendRow64(got, src)
				var sf, df [4]float64
				for c := range 4 {
					sf[c], df[c] = float64(s[c]), float64(d[c])
				}
				w := overRef(sf, df, 0xffff)
				var want []uint8
				for _, v := range w {
					want = append(want, uint8(v>>8), uint8(v))
				}
				if !bytes.Equal(got, want) {
					t.Errorf("src %04x over dst %04x = %x, want %x", s, d, got, want)
				}
			}
		}
	})
}

// paletteChunks returns a PLTE chunk of n entries, and a tRNS chunk of
// the first n/2 alphas when trns is set.
func paletteChunks(n int, trns bool) ([]chunk, color.Palette) {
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
	cs := []chunk{{typ: "PLTE", data: plte}}
	if trns {
		cs = append(cs, chunk{typ: "tRNS", data: alpha})
	}
	return cs, p
}

// patterned returns an image of r in format f: an *image.Paletted of p
// for indexed colour, and otherwise a pattern that varies every sample,
// grey for the greyscale types.
func patterned(r image.Rectangle, f format, p color.Palette, seed int) image.Image {
	if f.colorType == 3 {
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
			if f.colorType == 0 || f.colorType == 4 {
				c.G, c.B = c.R, c.R
			}
			if f.colorType == 0 || f.colorType == 2 {
				c.A = 0xffff
			}
			m.SetNRGBA64(x, y, c)
		}
	}
	return m
}

// TestFormats decodes an animation of partial frames in every colour type
// and bit depth of Table 12, with and without tRNS and Adam7 interlacing,
// and checks each frame against image/png's decoding of the same frame
// written as a still image with the same PLTE and tRNS chunks.
func TestFormats(t *testing.T) {
	depths := map[uint8][]uint8{0: {1, 2, 4, 8, 16}, 2: {8, 16}, 3: {1, 2, 4, 8}, 4: {8, 16}, 6: {8, 16}}
	for _, ct := range []uint8{0, 2, 3, 4, 6} {
		for _, depth := range depths[ct] {
			for _, interlace := range []uint8{0, 1} {
				for _, trns := range []bool{false, true} {
					if trns && (ct == 4 || ct == 6) {
						continue
					}
					f := format{colorType: ct, depth: depth, interlace: interlace}
					t.Run(fmt.Sprintf("ct%d/depth%d/interlace%d/trns=%v", ct, depth, interlace, trns), func(t *testing.T) {
						testFormat(t, f, trns)
					})
				}
			}
		}
	}
}

func testFormat(t *testing.T, f format, trns bool) {
	var before []chunk
	var pal color.Palette
	switch {
	case f.colorType == 3:
		before, pal = paletteChunks(min(1<<f.depth, 200), trns)
	case trns:
		// The transparent colour is the first pixel of the frames, whose
		// samples are those of x = y = 0 at their bit depth.
		c := color.NRGBA64Model.Convert(patterned(image.Rect(0, 0, 1, 1), f, nil, 1).At(0, 0)).(color.NRGBA64)
		sh := 16 - f.depth
		if f.colorType == 0 {
			before = []chunk{{typ: "tRNS", data: []byte{byte(c.R >> sh >> 8), byte(c.R >> sh)}}}
		} else {
			before = []chunk{{typ: "tRNS", data: []byte{
				byte(c.R >> sh >> 8), byte(c.R >> sh), byte(c.G >> sh >> 8), byte(c.G >> sh), byte(c.B >> sh >> 8), byte(c.B >> sh),
			}}}
		}
	}
	fx := &animation{f: f, width: 21, height: 13, before: before, plays: 0, split: 3,
		hidden: patterned(image.Rect(0, 0, 21, 13), f, pal, 0)}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 21, 13), image.Rect(3, 2, 12, 7), image.Rect(20, 12, 21, 13), image.Rect(1, 0, 6, 13)} {
		fx.frames = append(fx.frames, frame{m: patterned(r, f, pal, i+1), delayNum: uint16(i), blend: uint8(i % 2), dispose: uint8(i % 3)})
	}
	a := decode(t, fx.file(t))
	wantModel := color.NRGBAModel
	if f.depth == 16 {
		wantModel = color.NRGBA64Model
	}
	if a.Config.ColorModel != wantModel || a.LoopCount != 0 || a.DefaultIsFrame {
		t.Fatalf("Config %+v, LoopCount %d, DefaultIsFrame %v", a.Config, a.LoopCount, a.DefaultIsFrame)
	}
	ref := func(m image.Image) image.Image {
		t.Helper()
		want, err := png.Decode(bytes.NewReader(still(t, m, f, before)))
		if err != nil {
			t.Fatalf("image/png: %v", err)
		}
		return want
	}
	check := func(name string, got, src image.Image) {
		t.Helper()
		want := ref(src)
		if reflect.TypeOf(got) != reflect.TypeOf(want) {
			t.Errorf("%s is %T, image/png returns %T", name, got, want)
		}
		if got.Bounds() != src.Bounds() {
			t.Errorf("%s has bounds %v, want %v", name, got.Bounds(), src.Bounds())
		}
		shifted := translated(want, src.Bounds().Min)
		if err := samePixels(got, shifted); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("default image", a.Default, fx.hidden)
	for i, fr := range a.Frames {
		check(fmt.Sprintf("frame %d", i), fr.Image, fx.frames[i].m)
	}
	// The canvases hold the frames exactly where they are drawn with
	// BlendSource and nothing has been disposed of.
	cs := canvases(a)
	if err := samePixels(cs[0], a.Frames[0].Image); err != nil {
		t.Errorf("canvas 0: %v", err)
	}
	for _, c := range cs {
		if c.ColorModel() != wantModel {
			t.Errorf("canvas has colour model %v", c.ColorModel())
		}
	}
}

// translated returns an image whose pixel at p+q is m's at q.
func translated(m image.Image, p image.Point) image.Image {
	out := image.NewNRGBA64(m.Bounds().Add(p))
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.SetNRGBA64(x+p.X, y+p.Y, nrgba64At(m, x, y))
		}
	}
	return out
}

// TestStill checks that a PNG datastream without an acTL chunk returns its
// image as the default image and as the only frame, played once, as
// image/png decodes it.
func TestStill(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 1<<16 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := png.Encode(&buf, c.Image); err != nil {
				t.Fatal(err)
			}
			want, err := png.Decode(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			a := decode(t, buf.Bytes())
			if !reflect.DeepEqual(a.Default, want) {
				t.Errorf("default image differs from image/png's")
			}
			if a.LoopCount != 1 || !a.DefaultIsFrame || len(a.Frames) != 1 || a.Frames[0].Image != a.Default {
				t.Errorf("LoopCount %d, DefaultIsFrame %v, %d frames", a.LoopCount, a.DefaultIsFrame, len(a.Frames))
			}
			if a.Frames[0] != (Frame{Image: a.Default}) {
				t.Errorf("frame = %+v", a.Frames[0])
			}
		})
	}
}

// TestDuration checks the delay fraction of Section 11.3.6.2.
func TestDuration(t *testing.T) {
	tests := []struct {
		num, den uint16
		want     time.Duration
	}{
		{0, 0, 0},
		{0, 1000, 0},
		{7, 0, 70 * time.Millisecond},
		{7, 100, 70 * time.Millisecond},
		{1, 3, 333333333 * time.Nanosecond},
		{2, 3, 666666667 * time.Nanosecond},
		{65535, 1, 65535 * time.Second},
		{1, 65535, 15259 * time.Nanosecond},
	}
	for _, tt := range tests {
		f := Frame{DelayNum: tt.num, DelayDen: tt.den}
		if got := f.Duration(); got != tt.want {
			t.Errorf("Duration of %d/%d = %v, want %v", tt.num, tt.den, got, tt.want)
		}
	}
}

// TestCanvasesBreak checks that the iterator stops when the loop does.
func TestCanvasesBreak(t *testing.T) {
	s := imagetest.Sequences()[0]
	a := decode(t, sequenceAnimation(t, &s, false, 0).file(t))
	n := 0
	for i := range a.Canvases() {
		n++
		if i == 1 {
			break
		}
	}
	if n != 2 {
		t.Errorf("Canvases yielded %d canvases after a break at the second", n)
	}
}

// TestCanvasesOtherImages checks that Canvases converts frames of types
// that DecodeAll does not return, and ignores the part of a frame outside
// the canvas and a frame without an image.
func TestCanvasesOtherImages(t *testing.T) {
	ycc := image.NewYCbCr(image.Rect(0, 0, 2, 2), image.YCbCrSubsampleRatio444)
	for i := range ycc.Y {
		ycc.Y[i], ycc.Cb[i], ycc.Cr[i] = 0x80, 0x80, 0x80
	}
	rgba := image.NewRGBA(image.Rect(1, 1, 4, 4))
	for i := 0; i < len(rgba.Pix); i += 4 {
		copy(rgba.Pix[i:], []uint8{0x40, 0x20, 0x10, 0x80})
	}
	for _, model := range []color.Model{color.NRGBAModel, color.NRGBA64Model} {
		a := &Animation{
			Config: image.Config{ColorModel: model, Width: 3, Height: 3},
			Frames: []Frame{{Image: ycc}, {}, {Image: rgba}},
		}
		var last image.Image
		for _, c := range a.Canvases() {
			last = c
		}
		want := map[image.Point]color.NRGBA{
			{0, 0}: {0x80, 0x80, 0x80, 0xff},
			{2, 0}: {},
			// The premultiplied colour divided by alpha as
			// color.NRGBAModel divides it.
			{1, 1}: {0x7f, 0x3f, 0x1f, 0x80},
			{2, 2}: {0x7f, 0x3f, 0x1f, 0x80},
		}
		for p, w := range want {
			if c := color.NRGBAModel.Convert(last.At(p.X, p.Y)); c != w {
				t.Errorf("%v canvas: pixel %v is %v, want %v", reflect.TypeOf(last), p, c, w)
			}
		}
	}
}

// valid returns a small APNG datastream whose default image is hidden,
// with two frames, the second in two fdAT chunks.
func valid(t testing.TB) []byte {
	t.Helper()
	s := imagetest.Sequences()[0]
	fx := sequenceAnimation(t, &s, true, 0)
	fx.frames = fx.frames[:2]
	return fx.file(t)
}

// checkDecodeError reports an error unless err is one that DecodeAll and
// DecodeAllConfig document for malformed input.
func checkDecodeError(t *testing.T, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Errorf("error %v (%T) is not io.ErrUnexpectedEOF, a FormatError or an UnsupportedError", err, err)
	}
}

// TestTruncated checks that every proper prefix of a valid datastream
// returns io.ErrUnexpectedEOF, and that an error from the reader is
// returned as is.
func TestTruncated(t *testing.T) {
	data := valid(t)
	for _, p := range imagetest.Truncations(data) {
		if _, err := DecodeAll(bytes.NewReader(p)); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAll of %d of %d bytes: %v", len(p), len(data), err)
		}
		if _, err := DecodeAllConfig(bytes.NewReader(p)); err != io.ErrUnexpectedEOF {
			t.Errorf("DecodeAllConfig of %d of %d bytes: %v", len(p), len(data), err)
		}
	}
	errRead := errors.New("read failed")
	for _, n := range []int{0, 5, 40, len(data) / 2, len(data) - 1} {
		r := io.MultiReader(bytes.NewReader(data[:n]), iotestErrReader{errRead})
		if _, err := DecodeAll(r); err != errRead {
			t.Errorf("DecodeAll with a read error after %d bytes: %v", n, err)
		}
	}
	// Bytes after IEND are not read.
	if _, err := DecodeAll(io.MultiReader(bytes.NewReader(data), iotestErrReader{errRead})); err != nil {
		t.Errorf("DecodeAll read past IEND: %v", err)
	}
}

type iotestErrReader struct{ err error }

func (r iotestErrReader) Read([]byte) (int, error) { return 0, r.err }

// TestMutations checks that corrupted datastreams return a documented
// error or decode, and that DecodeAllConfig agrees with DecodeAll.
func TestMutations(t *testing.T) {
	for i, m := range imagetest.Mutations(valid(t), 46, 400) {
		c, cerr := DecodeAllConfig(bytes.NewReader(m))
		a, err := DecodeAll(bytes.NewReader(m))
		if cerr != nil {
			checkDecodeError(t, cerr)
			if err != cerr {
				t.Errorf("mutation %d: DecodeAllConfig error %v, DecodeAll error %v", i, cerr, err)
			}
			continue
		}
		if err != nil {
			checkDecodeError(t, err)
			continue
		}
		if want := configOf(a); c != want {
			t.Errorf("mutation %d: DecodeAllConfig = %+v, DecodeAll returned %+v", i, c, want)
		}
	}
}

// TestMalformed checks the errors for datastreams that break the rules of
// Sections 4.9, 5 and 11, and the limits.
func TestMalformed(t *testing.T) {
	type kind int
	const (
		wantFormat kind = iota
		wantUnsupported
		// wantBadData is a FormatError from DecodeAll only: the chunks are
		// valid, and DecodeAllConfig does not decompress the image data.
		wantBadData
		wantEOF
	)
	m := imagetest.Sequences()[0].Frames[1].Image
	b := m.Bounds()
	w, h := uint32(b.Dx()), uint32(b.Dy())
	data := imageData(t, m, rgba8)
	hdr := ihdr(w, h, rgba8)
	full := control{w: w, h: h}
	part := control{w: 2, h: 3, x: 1, y: 1}
	small := imageData(t, image.NewNRGBA(image.Rect(0, 0, 2, 3)), rgba8)
	gray := format{colorType: 0, depth: 8}
	indexed := format{colorType: 3, depth: 2}
	pix1 := imageData(t, image.NewNRGBA(image.Rect(0, 0, 1, 1)), rgba8)
	bad := func(c chunk) chunk { c.badCRC, c.crc = true, 0x12345678; return c }
	raw := func(b ...[]byte) []byte { return bytes.Join(b, nil) }

	tests := []struct {
		name string
		data []byte
		want kind
	}{
		{"empty", []byte{}, wantEOF},
		{"bad signature", append([]byte("\x89PNG\r\n\x1a\x00"), pngFile(hdr, idat(data), iend())[8:]...), wantFormat},
		{"first chunk not IHDR", pngFile(idat(data), iend()), wantFormat},
		{"IHDR length", pngFile(chunk{typ: "IHDR", data: hdr.data[:12]}, idat(data), iend()), wantFormat},
		{"IHDR CRC", pngFile(bad(hdr), idat(data), iend()), wantFormat},
		{"zero width", pngFile(ihdr(0, h, rgba8), idat(data), iend()), wantFormat},
		{"width over 2^31-1", pngFile(ihdr(1<<31, 1, rgba8), idat(data), iend()), wantFormat},
		{"bit depth", pngFile(ihdr(w, h, format{colorType: 6, depth: 4}), idat(data), iend()), wantFormat},
		{"color type", pngFile(ihdr(w, h, format{colorType: 5, depth: 8}), idat(data), iend()), wantFormat},
		{"compression method", pngFile(chunk{typ: "IHDR", data: append(be32(w, h), 8, 6, 1, 0, 0)}, idat(data), iend()), wantFormat},
		{"filter method", pngFile(chunk{typ: "IHDR", data: append(be32(w, h), 8, 6, 0, 1, 0)}, idat(data), iend()), wantFormat},
		{"interlace method", pngFile(ihdr(w, h, format{colorType: 6, depth: 8, interlace: 2}), idat(data), iend()), wantFormat},
		{"image over 2^28 pixels", pngFile(ihdr(1<<14+1, 1<<14, rgba8), idat(data), iend()), wantUnsupported},
		{"second IHDR", pngFile(hdr, hdr, idat(data), iend()), wantFormat},
		{"chunk type", pngFile(hdr, chunk{typ: "ab1d"}, idat(data), iend()), wantFormat},
		{"chunk length over 2^31-1", raw(pngFile(hdr), be32(1<<31), []byte("teXt")), wantFormat},
		{"unknown critical chunk", pngFile(hdr, chunk{typ: "CRIT"}, idat(data), iend()), wantUnsupported},
		{"ancillary CRC", pngFile(hdr, bad(chunk{typ: "teXt", data: []byte("a")}), idat(data), iend()), wantFormat},
		{"IDAT CRC", pngFile(hdr, bad(idat(data)), iend()), wantFormat},
		{"IEND CRC", pngFile(hdr, idat(data), bad(iend())), wantFormat},
		{"IEND length", pngFile(hdr, idat(data), chunk{typ: "IEND", data: []byte{0}}), wantFormat},
		{"no IDAT", pngFile(hdr, iend()), wantFormat},
		{"IDAT not consecutive", pngFile(hdr, idat(data[:5]), chunk{typ: "teXt"}, idat(data[5:]), iend()), wantFormat},
		{"no image data", pngFile(hdr, idat(nil), iend()), wantBadData},
		{"too little image data", pngFile(hdr, idat(small), iend()), wantBadData},
		{"too much image data", pngFile(ihdr(2, 2, rgba8), idat(small), iend()), wantBadData},
		{"corrupt image data", pngFile(hdr, idat(append([]byte{0x78, 0x9c, 0xff}, data[3:]...)), iend()), wantBadData},

		{"PLTE in greyscale", pngFile(ihdr(1, 1, gray), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"PLTE length", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: []byte{1, 2, 3, 4}}, idat(pix1), iend()), wantFormat},
		{"PLTE over bit depth", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: make([]byte, 15)}, idat(pix1), iend()), wantFormat},
		{"PLTE missing", pngFile(ihdr(1, 1, indexed), idat(pix1), iend()), wantFormat},
		{"PLTE after IDAT", pngFile(hdr, idat(data), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, iend()), wantFormat},
		{"second PLTE", pngFile(hdr, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(data), iend()), wantFormat},
		{"PLTE after tRNS", pngFile(ihdr(1, 1, format{colorType: 2, depth: 8}), chunk{typ: "tRNS", data: make([]byte, 6)}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS with alpha", pngFile(hdr, chunk{typ: "tRNS", data: make([]byte, 6)}, idat(data), iend()), wantFormat},
		{"tRNS length", pngFile(ihdr(1, 1, gray), chunk{typ: "tRNS", data: make([]byte, 6)}, idat(pix1), iend()), wantFormat},
		{"tRNS before PLTE", pngFile(ihdr(1, 1, indexed), chunk{typ: "tRNS", data: []byte{0}}, chunk{typ: "PLTE", data: []byte{1, 2, 3}}, idat(pix1), iend()), wantFormat},
		{"tRNS over palette", pngFile(ihdr(1, 1, indexed), chunk{typ: "PLTE", data: []byte{1, 2, 3}}, chunk{typ: "tRNS", data: []byte{0, 0}}, idat(pix1), iend()), wantFormat},
		{"tRNS after IDAT", pngFile(ihdr(1, 1, gray), idat(pix1), chunk{typ: "tRNS", data: make([]byte, 2)}, iend()), wantFormat},
		{"second tRNS", pngFile(ihdr(1, 1, gray), chunk{typ: "tRNS", data: make([]byte, 2)}, chunk{typ: "tRNS", data: make([]byte, 2)}, idat(pix1), iend()), wantFormat},

		{"acTL length", pngFile(hdr, chunk{typ: "acTL", data: be32(1)}, fctl(0, full), idat(data), iend()), wantFormat},
		{"acTL CRC", pngFile(hdr, bad(actl(1, 0)), fctl(0, full), idat(data), iend()), wantFormat},
		{"acTL after IDAT", pngFile(hdr, idat(data), actl(1, 0), fctl(0, part), fdat(1, small), iend()), wantFormat},
		{"second acTL", pngFile(hdr, actl(1, 0), actl(1, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"zero frames", pngFile(hdr, actl(0, 0), idat(data), iend()), wantFormat},
		{"frames over 2^31-1", pngFile(hdr, actl(1<<31, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"plays over 2^31-1", pngFile(hdr, actl(1, 1<<31), fctl(0, full), idat(data), iend()), wantFormat},
		{"over 65536 frames", pngFile(hdr, actl(1<<16+1, 0), fctl(0, full), idat(data), iend()), wantUnsupported},
		{"fewer frames than acTL", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), iend()), wantFormat},
		{"more frames than acTL", pngFile(hdr, actl(1, 0), fctl(0, full), idat(data), fctl(1, part), fdat(2, small), iend()), wantFormat},
		{"no frames", pngFile(hdr, actl(1, 0), idat(data), iend()), wantFormat},

		{"fcTL without acTL", pngFile(hdr, fctl(0, full), idat(data), iend()), wantFormat},
		{"fcTL before acTL", pngFile(hdr, fctl(0, full), actl(1, 0), idat(data), iend()), wantFormat},
		{"fcTL length", pngFile(hdr, actl(1, 0), chunk{typ: "fcTL", data: fctl(0, full).data[:25]}, idat(data), iend()), wantFormat},
		{"fcTL CRC", pngFile(hdr, actl(1, 0), bad(fctl(0, full)), idat(data), iend()), wantFormat},
		{"first sequence number", pngFile(hdr, actl(1, 0), fctl(1, full), idat(data), iend()), wantFormat},
		{"sequence gap", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(2, part), fdat(3, small), iend()), wantFormat},
		{"sequence repeated", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(1, small), iend()), wantFormat},
		{"sequence out of order", pngFile(hdr, actl(2, 0), fctl(0, full), idat(data), fctl(1, part), fdat(3, small[:4]), fdat(2, small[4:]), iend()), wantFormat},
		{"two fcTL before IDAT", pngFile(hdr, actl(2, 0), fctl(0, full), fctl(1, full), idat(data), iend()), wantFormat},
		{"default frame offset", pngFile(hdr, actl(1, 0), fctl(0, control{w: w - 1, h: h - 1, x: 1, y: 1}), idat(data), iend()), wantFormat},
		{"default frame size", pngFile(hdr, actl(1, 0), fctl(0, control{w: w - 1, h: h}), idat(data), iend()), wantFormat},
		{"frame zero width", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 0, h: 1}), fdat(1, small), iend()), wantFormat},
		{"frame outside", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: w - 1}), fdat(1, small), iend()), wantFormat},
		{"frame offset over 2^31-1", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: 1 << 31}), fdat(1, small), iend()), wantFormat},
		{"frame offset overflow", pngFile(hdr, actl(1, 0), idat(data), fctl(0, control{w: 2, h: 3, x: 1<<31 - 1}), fdat(1, small), iend()), wantFormat},
		{"dispose_op", pngFile(hdr, actl(1, 0), fctl(0, control{w: w, h: h, dispose: 3}), idat(data), iend()), wantFormat},
		{"blend_op", pngFile(hdr, actl(1, 0), fctl(0, control{w: w, h: h, blend: 2}), idat(data), iend()), wantFormat},

		{"fdAT without acTL", pngFile(hdr, idat(data), fdat(0, small), iend()), wantFormat},
		{"fdAT before IDAT", pngFile(hdr, actl(1, 0), fctl(0, full), fdat(1, small), idat(data), iend()), wantFormat},
		{"fdAT for the default frame", pngFile(hdr, actl(1, 0), fctl(0, full), idat(data), fdat(1, small), iend()), wantFormat},
		{"fdAT before fcTL", pngFile(hdr, actl(1, 0), idat(data), fdat(0, small), fctl(1, part), iend()), wantFormat},
		{"fdAT length", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), chunk{typ: "fdAT", data: []byte{0, 0, 1}}, iend()), wantFormat},
		{"fdAT CRC", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), bad(fdat(1, small)), iend()), wantFormat},
		{"frame without fdAT", pngFile(hdr, actl(2, 0), idat(data), fctl(0, part), fctl(1, part), fdat(2, small), iend()), wantFormat},
		{"last frame without fdAT", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), iend()), wantFormat},
		{"frame image data", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, data), iend()), wantBadData},
		{"frame image data empty", pngFile(hdr, actl(1, 0), idat(data), fctl(0, part), fdat(1, nil), iend()), wantBadData},
		{"frames over 2^28 pixels", pngFile(ihdr(1<<14, 1<<14, rgba8), actl(1, 0), idat(data), fctl(0, control{w: 1, h: 1}), fdat(1, pix1), iend()), wantUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, cerr := DecodeAllConfig(bytes.NewReader(tt.data))
			_, err := DecodeAll(bytes.NewReader(tt.data))
			checkDecodeError(t, err)
			var fe FormatError
			var ue UnsupportedError
			switch tt.want {
			case wantEOF:
				if err != io.ErrUnexpectedEOF {
					t.Errorf("DecodeAll error = %v, want io.ErrUnexpectedEOF", err)
				}
			case wantFormat:
				if !errors.As(err, &fe) {
					t.Errorf("DecodeAll error = %v, want a FormatError", err)
				}
			case wantUnsupported:
				if !errors.As(err, &ue) {
					t.Errorf("DecodeAll error = %v, want an UnsupportedError", err)
				}
			case wantBadData:
				if !errors.As(err, &fe) {
					t.Errorf("DecodeAll error = %v, want a FormatError", err)
				}
				if cerr != nil {
					t.Errorf("DecodeAllConfig error = %v, want nil", cerr)
				}
				return
			}
			if cerr != err {
				t.Errorf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
		})
	}
}

// TestUnknownChunks checks that unknown ancillary chunks are read past
// wherever they are, as Section 13.1 says, and that chunks image/png reads
// but the frames do not depend on are not carried over.
func TestUnknownChunks(t *testing.T) {
	s := imagetest.Sequences()[2]
	fx := sequenceAnimation(t, &s, false, 1)
	fx.before = []chunk{{typ: "gAMA", data: be32(45455)}, {typ: "prVt", data: bytes.Repeat([]byte{1}, 5000)}}
	data := fx.file(t)
	// Insert an unknown chunk before IEND too.
	data = append(data[:len(data)-12:len(data)-12], pngFile(chunk{typ: "tEXt", data: []byte("a\x00b")}, iend())[8:]...)
	a := decode(t, data)
	for i, f := range a.Frames {
		if err := samePixels(f.Image, s.Frames[i].Image); err != nil {
			t.Errorf("frame %d: %v", i, err)
		}
	}
}

// TestDecodeAllConfigAllocs checks that DecodeAllConfig allocates the
// same small amount whatever the number and size of the chunks.
func TestDecodeAllConfigAllocs(t *testing.T) {
	big := &animation{f: rgba8, width: 600, height: 400, hidden: gradient(600, 400), split: 40}
	for i := range 20 {
		big.frames = append(big.frames, frame{m: patterned(image.Rect(i, i, 600-i, 400-i), rgba8, nil, i)})
	}
	for name, data := range map[string][]byte{"small": valid(t), "large": big.file(t)} {
		r := bytes.NewReader(data)
		run := func() {
			r.Reset(data)
			if _, err := DecodeAllConfig(r); err != nil {
				t.Fatal(err)
			}
		}
		if n := testing.AllocsPerRun(10, run); n != 1 {
			t.Errorf("DecodeAllConfig of the %s file (%d bytes) made %v allocations, want 1", name, len(data), n)
		}
		const runs = 10
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		for range runs {
			run()
		}
		runtime.ReadMemStats(&after)
		if n := (after.TotalAlloc - before.TotalAlloc) / runs; n > 8<<10 {
			t.Errorf("DecodeAllConfig of the %s file (%d bytes) allocated %d bytes", name, len(data), n)
		}
	}
}

// FuzzDecodeAll checks that DecodeAll and DecodeAllConfig neither panic
// nor return undocumented errors, that DecodeAllConfig returns the error
// that DecodeAll returns for the chunks and otherwise describes what
// DecodeAll returns, that the frames are inside the output buffer, and
// that Canvases assembles them. Only datastreams within a pixel budget
// are decoded, which DecodeAllConfig reports, as a server would check it.
func FuzzDecodeAll(f *testing.F) {
	const fuzzMaxPixels = 1 << 20
	for _, s := range imagetest.Sequences() {
		f.Add(sequenceAnimation(f, &s, false, 0).file(f))
		fx := sequenceAnimation(f, &s, true, 1)
		fx.frames = fx.frames[:2]
		f.Add(fx.file(f))
	}
	pal, p := paletteChunks(4, true)
	fx := &animation{f: format{colorType: 3, depth: 2, interlace: 1}, width: 9, height: 7, before: pal, split: 2}
	for i, r := range []image.Rectangle{image.Rect(0, 0, 9, 7), image.Rect(2, 1, 7, 6)} {
		fx.frames = append(fx.frames, frame{m: patterned(r, fx.f, p, i), dispose: 2, blend: 1})
	}
	f.Add(fx.file(f))
	g16 := format{colorType: 4, depth: 16}
	f.Add((&animation{f: g16, width: 5, height: 4, frames: []frame{
		{m: patterned(image.Rect(0, 0, 5, 4), g16, nil, 0)},
		{m: patterned(image.Rect(1, 1, 3, 4), g16, nil, 1), blend: 1},
	}}).file(f))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cerr := DecodeAllConfig(bytes.NewReader(data))
		if cerr == nil && c.FramePixels+c.Config.Width*c.Config.Height > fuzzMaxPixels {
			return
		}
		a, err := DecodeAll(bytes.NewReader(data))
		if cerr != nil {
			checkDecodeError(t, cerr)
			if err != cerr {
				t.Fatalf("DecodeAllConfig error = %v, DecodeAll error = %v", cerr, err)
			}
			return
		}
		if err != nil {
			checkDecodeError(t, err)
			return
		}
		if want := configOf(a); c != want {
			t.Fatalf("DecodeAllConfig = %+v, DecodeAll returned %+v", c, want)
		}
		canvas := image.Rect(0, 0, a.Config.Width, a.Config.Height)
		if a.Default.Bounds() != canvas || len(a.Frames) == 0 {
			t.Fatalf("default image %v on the %v canvas, %d frames", a.Default.Bounds(), canvas, len(a.Frames))
		}
		for i, f := range a.Frames {
			if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) {
				t.Fatalf("frame %d has bounds %v on the %v canvas", i, b, canvas)
			}
		}
		n := 0
		for range a.Canvases() {
			n++
		}
		if n != len(a.Frames) {
			t.Fatalf("Canvases yielded %d canvases for %d frames", n, len(a.Frames))
		}
	})
}
