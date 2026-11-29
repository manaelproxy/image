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
	"fmt"
	"image"
	"image/color"
	"math/big"
	"reflect"
	"slices"
	"testing"
	"time"

	"manael.org/x/image/internal/imagetest"
)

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

// overExact is the OVER operation of Section 13.16 as Canvases documents
// it, on non-premultiplied samples of which max is the largest, in exact
// rational arithmetic, each result rounded to the nearest integer with
// halves up.
func overExact(src, dst [4]uint32, max uint32) [4]uint32 {
	frac := func(v uint32) *big.Rat { return big.NewRat(int64(v), int64(max)) }
	round := func(v *big.Rat) uint32 {
		v.Add(v, big.NewRat(1, 2))
		return uint32(new(big.Int).Quo(v.Num(), v.Denom()).Uint64())
	}
	sa := frac(src[3])
	// k is dst.A * (1 - src.A), and oa is out.A.
	k := new(big.Rat).Sub(big.NewRat(1, 1), sa)
	k.Mul(k, frac(dst[3]))
	oa := new(big.Rat).Add(sa, k)
	var out [4]uint32
	if oa.Sign() == 0 {
		return out
	}
	for c := range 3 {
		v := new(big.Rat).Mul(big.NewRat(int64(src[c]), 1), sa)
		v.Add(v, new(big.Rat).Mul(big.NewRat(int64(dst[c]), 1), k))
		out[c] = round(v.Quo(v, oa))
	}
	out[3] = round(oa.Mul(oa, big.NewRat(int64(max), 1)))
	return out
}

// checkCanvases checks every canvas that Canvases yields for a against an
// assembly of the output buffer pixel by pixel, from the rules of Sections
// 4.9.1 and 11.3.6.2 as Canvases documents them: a buffer of a.Config's
// size, at 16 bits for color.NRGBA64Model and 8 otherwise, that starts
// transparent black, the previous frame's disposal applied to the whole
// buffer from a copy, each pixel of a frame inside the buffer converted
// with the buffer's colour model and drawn by overExact or replaced, and
// DisposalPrevious on the first frame treated as DisposalBackground.
func checkCanvases(t *testing.T, a *Animation) {
	t.Helper()
	w, h := a.Config.Width, a.Config.Height
	rect := image.Rect(0, 0, w, h)
	deep := a.Config.ColorModel == color.NRGBA64Model
	samples := func(c color.Color) [4]uint32 {
		if deep {
			n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
			return [4]uint32{uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)}
		}
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		return [4]uint32{uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)}
	}
	max, wantType := uint32(0xff), reflect.TypeFor[*image.NRGBA]()
	if deep {
		max, wantType = 0xffff, reflect.TypeFor[*image.NRGBA64]()
	}
	buf := make([][4]uint32, w*h)
	var saved [][4]uint32
	var region image.Rectangle
	op := DisposalNone
	n := 0
	for i, got := range a.Canvases() {
		if i != n || i >= len(a.Frames) {
			t.Fatalf("Canvases yielded frame %d after %d canvases of %d frames", i, n, len(a.Frames))
		}
		n++
		switch op {
		case DisposalBackground:
			for y := region.Min.Y; y < region.Max.Y; y++ {
				clear(buf[y*w+region.Min.X : y*w+region.Max.X])
			}
		case DisposalPrevious:
			copy(buf, saved)
		}
		f := &a.Frames[i]
		region = image.Rectangle{}
		if f.Image != nil {
			region = f.Image.Bounds().Intersect(rect)
		}
		op = f.Dispose
		if i == 0 && op == DisposalPrevious {
			op = DisposalBackground
		}
		if op == DisposalPrevious {
			saved = slices.Clone(buf)
		}
		for y := region.Min.Y; y < region.Max.Y; y++ {
			for x := region.Min.X; x < region.Max.X; x++ {
				src, p := samples(f.Image.At(x, y)), &buf[y*w+x]
				if f.Blend == BlendOver && src[3] != max {
					src = overExact(src, *p, max)
				}
				*p = src
			}
		}
		if reflect.TypeOf(got) != wantType || got.Bounds() != rect {
			t.Fatalf("canvas %d is %T of %v, want %v of %v", i, got, got.Bounds(), wantType, rect)
		}
		for y := range h {
			for x := range w {
				if c := samples(got.At(x, y)); c != buf[y*w+x] {
					t.Fatalf("canvas %d: pixel (%d,%d) is %v, want %v", i, x, y, c, buf[y*w+x])
				}
			}
		}
	}
	if n != len(a.Frames) {
		t.Fatalf("Canvases yielded %d canvases for %d frames", n, len(a.Frames))
	}
}
