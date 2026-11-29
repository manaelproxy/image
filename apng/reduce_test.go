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
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// reduced returns a with the image of each frame cut to the region that
// DecodeAll returned for it in got, so that checkDatastream can check
// what EncodeAll wrote with Options.ReduceFrames.
func reduced(a, got *Animation) *Animation {
	out := *a
	out.Frames = make([]Frame, len(a.Frames))
	for i, f := range a.Frames {
		r := got.Frames[i].Image.Bounds()
		switch m := f.Image.(type) {
		case interface {
			SubImage(image.Rectangle) image.Image
		}:
			f.Image = m.SubImage(r)
		default:
			f.Image = cropped{m, r}
		}
		out.Frames[i] = f
	}
	return &out
}

// checkReduced encodes a without and with Options.ReduceFrames and checks
// that both decode to the same animation apart from the frames' regions,
// that each region is inside the one given and holds what was given
// there, and that Canvases assembles exactly the same canvases from both.
// It returns what DecodeAll returns for the reduced datastream.
func checkReduced(t testing.TB, a *Animation) *Animation {
	t.Helper()
	var full, small bytes.Buffer
	if err := EncodeAll(&full, a, nil); err != nil {
		t.Fatalf("EncodeAll: %v", err)
	}
	if err := EncodeAll(&small, a, &Options{ReduceFrames: true}); err != nil {
		t.Fatalf("EncodeAll with ReduceFrames: %v", err)
	}
	want, err := DecodeAll(bytes.NewReader(full.Bytes()))
	if err != nil {
		t.Fatalf("DecodeAll: %v", err)
	}
	got, err := DecodeAll(bytes.NewReader(small.Bytes()))
	if err != nil {
		t.Fatalf("DecodeAll with ReduceFrames: %v", err)
	}
	if got.Config != want.Config || got.LoopCount != want.LoopCount || got.DefaultIsFrame != want.DefaultIsFrame ||
		len(got.Frames) != len(want.Frames) {
		t.Fatalf("ReduceFrames decodes to %+v, %d plays, DefaultIsFrame %v and %d frames, want %+v, %d, %v and %d",
			got.Config, got.LoopCount, got.DefaultIsFrame, len(got.Frames), want.Config, want.LoopCount, want.DefaultIsFrame, len(want.Frames))
	}
	for i, f := range got.Frames {
		w := &want.Frames[i]
		if f.DelayNum != w.DelayNum || f.DelayDen != w.DelayDen || f.Blend != w.Blend || f.Dispose != w.Dispose {
			t.Fatalf("frame %d: %d/%d, blend %d, dispose %d, want %d/%d, %d, %d", i,
				f.DelayNum, f.DelayDen, f.Blend, f.Dispose, w.DelayNum, w.DelayDen, w.Blend, w.Dispose)
		}
		if r := f.Image.Bounds(); r.Empty() || !r.In(w.Image.Bounds()) {
			t.Fatalf("frame %d reduced to %v, outside %v", i, r, w.Image.Bounds())
		}
		if i == 0 && a.DefaultIsFrame && f.Image.Bounds() != w.Image.Bounds() {
			t.Fatalf("frame 0, the default image, reduced to %v", f.Image.Bounds())
		}
	}
	checkDatastream(t, small.Bytes(), reduced(a, got))
	if err := samePixels(got.Default, want.Default); err != nil {
		t.Fatalf("default image: %v", err)
	}
	cg, cw := canvases(got), canvases(want)
	if len(cg) != len(cw) {
		t.Fatalf("%d canvases, want %d", len(cg), len(cw))
	}
	for i := range cg {
		if err := sameCanvas(cg[i], cw[i]); err != nil {
			t.Fatalf("canvas %d: %v", i, err)
		}
	}
	return got
}

// sameCanvas reports whether a and b, which canvases returns, are of the
// same type and hold the same bytes.
func sameCanvas(a, b image.Image) error {
	if fmt.Sprintf("%T", a) != fmt.Sprintf("%T", b) {
		return fmt.Errorf("%T, want %T", a, b)
	}
	var pa, pb []uint8
	switch a := a.(type) {
	case *image.NRGBA:
		pa, pb = a.Pix, b.(*image.NRGBA).Pix
	case *image.NRGBA64:
		pa, pb = a.Pix, b.(*image.NRGBA64).Pix
	}
	if !bytes.Equal(pa, pb) {
		return samePixels(a, b)
	}
	return nil
}

// fullCanvases returns s as an animation of its canvases, each covering
// the output buffer and drawn with BlendSource, as a caller that has
// already assembled the frames would give it.
func fullCanvases(s *imagetest.Sequence) *Animation {
	a := &Animation{Config: image.Config{Width: s.Width, Height: s.Height}, DefaultIsFrame: true}
	for i, c := range s.Canvases() {
		a.Frames = append(a.Frames, Frame{Image: c, DelayNum: uint16(s.Frames[i].DurationMS), DelayDen: 1000})
	}
	return a
}

// TestEncodeAllReduceFramesSequences checks ReduceFrames on the corpus
// sequences, as they are and as full canvases, which it reduces.
func TestEncodeAllReduceFramesSequences(t *testing.T) {
	for _, s := range imagetest.Sequences() {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hidden=%v", s.Name, hidden), func(t *testing.T) {
				checkReduced(t, fromSequence(&s, hidden, 0))
			})
		}
		t.Run(s.Name+"/full", func(t *testing.T) {
			a := fullCanvases(&s)
			got := checkReduced(t, a)
			var px, all int
			for i, f := range got.Frames {
				r := f.Image.Bounds()
				px += r.Dx() * r.Dy()
				all += s.Width * s.Height
				// After a frame that is not disposed of, only the pixels
				// of the next frame's own region change, if any.
				if i > 0 && !s.Frames[i-1].DisposeBackground && !r.In(s.Frames[i].Image.Bounds()) && r != image.Rect(0, 0, 1, 1) {
					t.Errorf("frame %d of %v reduced to %v", i, s.Frames[i].Image.Bounds(), r)
				}
			}
			if px >= all {
				t.Errorf("ReduceFrames wrote %d pixels of %d", px, all)
			}
		})
	}
}

// spotted returns an image of r of the colour c, with the pixels of spot
// of the colour s.
func spotted(r image.Rectangle, c color.NRGBA, spot image.Rectangle, s color.NRGBA) *image.NRGBA {
	m := solid(r, c)
	for y := spot.Min.Y; y < spot.Max.Y; y++ {
		for x := spot.Min.X; x < spot.Max.X; x++ {
			m.SetNRGBA(x, y, s)
		}
	}
	return m
}

// TestEncodeAllReduceFramesMethods checks the region that ReduceFrames
// writes for frames of each blending and disposal method, and that the
// canvases stay the same.
func TestEncodeAllReduceFramesMethods(t *testing.T) {
	canvas := image.Rect(0, 0, 8, 6)
	spot := image.Rect(3, 2, 5, 4)
	opaque := color.NRGBA{0x20, 0x40, 0x60, 0xff}
	red := color.NRGBA{0xff, 0, 0, 0xff}
	half := color.NRGBA{0, 0xff, 0, 0x80}
	clearC := color.NRGBA{}
	// A colour of alpha 0 that is not transparent black.
	hidden := color.NRGBA{0x10, 0x20, 0x30, 0}
	base := Frame{Image: solid(canvas, opaque), DelayNum: 1}
	pt := func(x, y int) image.Rectangle { return image.Rect(x, y, x+1, y+1) }
	tests := []struct {
		name   string
		hidden bool
		frames []Frame
		// want is the region of each frame with ReduceFrames.
		want []image.Rectangle
	}{
		{"source/none", false, []Frame{base,
			{Image: spotted(canvas, opaque, spot, red)},
			{Image: solid(canvas, opaque)},
		}, []image.Rectangle{canvas, spot, spot}},
		{"over/none", false, []Frame{base,
			{Image: spotted(canvas, clearC, spot, half), Blend: BlendOver},
			{Image: solid(canvas, clearC), Blend: BlendOver},
		}, []image.Rectangle{canvas, spot, pt(0, 0)}},
		{"source/previous", false, []Frame{base,
			{Image: spotted(canvas, opaque, spot, red), Dispose: DisposalPrevious},
			{Image: solid(canvas, opaque)},
		}, []image.Rectangle{canvas, spot, pt(0, 0)}},
		{"over/previous", false, []Frame{base,
			{Image: spotted(canvas, clearC, spot, half), Blend: BlendOver, Dispose: DisposalPrevious},
			{Image: solid(canvas, opaque)},
		}, []image.Rectangle{canvas, spot, pt(0, 0)}},
		// The disposal clears pixels that the frame does not change.
		{"source/background/opaque", false, []Frame{base,
			{Image: spotted(canvas, opaque, spot, red), Dispose: DisposalBackground},
			{Image: solid(canvas, clearC)},
		}, []image.Rectangle{canvas, canvas, pt(0, 0)}},
		{"over/background/partly", false, []Frame{
			{Image: spotted(canvas, clearC, image.Rect(0, 0, 2, 1), opaque), DelayNum: 1},
			{Image: spotted(canvas, clearC, spot, half), Blend: BlendOver, Dispose: DisposalBackground},
			{Image: spotted(canvas, clearC, image.Rect(0, 0, 2, 1), opaque)},
		}, []image.Rectangle{canvas, image.Rect(0, 0, 5, 4), image.Rect(0, 0, 2, 1)}},
		{"source/background/transparent", true, []Frame{
			{Image: spotted(canvas, clearC, spot, red), Dispose: DisposalBackground},
			{Image: spotted(canvas, clearC, spot, red), Dispose: DisposalBackground},
		}, []image.Rectangle{spot, spot}},
		// A pixel of alpha 0 is not transparent black unless its colour
		// is 0 too.
		{"source/hidden-colour", true, []Frame{
			{Image: spotted(canvas, clearC, spot, hidden)},
			{Image: spotted(canvas, clearC, spot, hidden), Dispose: DisposalBackground},
			{Image: solid(canvas, clearC)},
		}, []image.Rectangle{spot, spot, pt(0, 0)}},
		// DisposalPrevious on the first frame is DisposalBackground.
		{"first/previous", true, []Frame{
			{Image: spotted(canvas, clearC, spot, red), Dispose: DisposalPrevious},
			{Image: solid(canvas, clearC), Blend: BlendOver},
		}, []image.Rectangle{spot, pt(0, 0)}},
		{"first/default", false, []Frame{
			{Image: spotted(canvas, clearC, spot, red)},
			{Image: spotted(canvas, clearC, spot, red)},
		}, []image.Rectangle{canvas, pt(0, 0)}},
		// A partial frame keeps the top-left pixel of its own region.
		{"partial/unchanged", false, []Frame{base,
			{Image: solid(image.Rect(2, 1, 6, 5), opaque), Blend: BlendOver},
			{Image: solid(image.Rect(2, 1, 6, 5), red), Dispose: DisposalPrevious},
			{Image: solid(image.Rect(1, 1, 7, 3), opaque)},
		}, []image.Rectangle{canvas, pt(2, 1), image.Rect(2, 1, 6, 5), pt(1, 1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &Animation{Config: image.Config{Width: canvas.Dx(), Height: canvas.Dy()}, DefaultIsFrame: !tt.hidden, Frames: tt.frames}
			if tt.hidden {
				a.Default = solid(canvas, red)
			}
			got := checkReduced(t, a)
			for i, f := range got.Frames {
				if r := f.Image.Bounds(); r != tt.want[i] {
					t.Errorf("frame %d reduced to %v, want %v", i, r, tt.want[i])
				}
			}
		})
	}
}

// indexedImage is an image.PalettedImage without a SubImage method.
type indexedImage struct{ p *image.Paletted }

func (m indexedImage) ColorModel() color.Model     { return m.p.Palette }
func (m indexedImage) Bounds() image.Rectangle     { return m.p.Rect }
func (m indexedImage) At(x, y int) color.Color     { return m.p.At(x, y) }
func (m indexedImage) ColorIndexAt(x, y int) uint8 { return m.p.ColorIndexAt(x, y) }

// TestEncodeAllReduceFramesFormats checks ReduceFrames for images of
// every kind, alone and mixed, in every format that EncodeAll chooses,
// over frames that change all, part or none of their region.
func TestEncodeAllReduceFramesFormats(t *testing.T) {
	kinds := [][]string{
		{"paletted2"}, {"paletted4"}, {"paletted16"}, {"paletted200"}, {"paletted200", "paletted200-other"}, {"paletted300"},
		{"gray"}, {"gray16"}, {"gray", "gray16"}, {"gray", "paletted16"},
		{"rgba"}, {"rgba-translucent"}, {"nrgba", "rgba", "nrgba-translucent", "paletted4"}, {"alpha"},
		{"nrgba64"}, {"nrgba64-translucent", "nrgba64", "gray"}, {"rgba64"}, {"alpha16", "rgba"}, {"cmyk"},
		{"ycbcr", "rgba", "gray16", "paletted16"}, {"gray16", "rgba-translucent", "paletted4", "nrgba64"},
		{"generic-nrgba-translucent"}, {"generic-gray"}, {"generic-gray16", "gray"}, {"generic-rgba64"},
		{"indexed16"}, {"indexed16", "paletted16"},
	}
	canvas := image.Rect(0, 0, 13, 9)
	regions := []image.Rectangle{canvas, image.Rect(2, 1, 9, 8), image.Rect(12, 8, 13, 9), image.Rect(0, 3, 13, 6)}
	get := func(k string, r image.Rectangle) image.Image {
		ms := images(r)
		switch k {
		case "generic-nrgba-translucent", "generic-gray", "generic-gray16", "generic-rgba64":
			return genericImage{ms[k[len("generic-"):]]}
		case "indexed16":
			return indexedImage{ms["paletted16"].(*image.Paletted)}
		}
		return ms[k]
	}
	for _, ks := range kinds {
		for _, hidden := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v/hidden=%v", ks, hidden), func(t *testing.T) {
				a := &Animation{Config: image.Config{Width: canvas.Dx(), Height: canvas.Dy()}, DefaultIsFrame: !hidden}
				if hidden {
					a.Default = get(ks[0], canvas)
				}
				// Every kind at every region with each method, then each
				// covering the output buffer, twice, the second time
				// changing nothing.
				n := 0
				for range 2 {
					for _, k := range ks {
						for _, r := range regions {
							a.Frames = append(a.Frames, Frame{Image: get(k, r), DelayNum: uint16(n),
								Blend: BlendMethod(n % 2), Dispose: DisposalMethod(n / 2 % 3)})
							n++
						}
					}
				}
				for range 2 {
					for _, k := range ks {
						a.Frames = append(a.Frames, Frame{Image: get(k, canvas)})
					}
				}
				checkReduced(t, a)
			})
		}
	}
}

// TestEncodeAllReduceFramesLimit checks that ReduceFrames returns an
// UnsupportedError, before writing anything, for an output buffer that
// an int cannot index.
func TestEncodeAllReduceFramesLimit(t *testing.T) {
	if strconv.IntSize == 64 {
		t.Skip("an int of 64 bits indexes every output buffer")
	}
	a := &Animation{Config: image.Config{Width: 1 << 16, Height: 1 << 14}, DefaultIsFrame: true,
		Frames: []Frame{{Image: uniformImage{m: color.NRGBAModel, r: image.Rect(0, 0, 1<<16, 1<<14), c: color.NRGBA{A: 0xff}}}}}
	var buf bytes.Buffer
	err := EncodeAll(&buf, a, &Options{ReduceFrames: true})
	if _, ok := err.(UnsupportedError); !ok || buf.Len() != 0 {
		t.Fatalf("EncodeAll: error %v, %d bytes written, want an UnsupportedError and none", err, buf.Len())
	}
}
