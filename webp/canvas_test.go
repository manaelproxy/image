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
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// collectCanvases returns a copy of each canvas that a.Canvases yields.
func collectCanvases(t *testing.T, a *Animation) []*image.NRGBA {
	t.Helper()
	var out []*image.NRGBA
	for i, c := range a.Canvases() {
		if i != len(out) {
			t.Fatalf("Canvases yielded index %d after %d canvases", i, len(out))
		}
		m := image.NewNRGBA(c.Rect)
		copy(m.Pix, c.Pix)
		out = append(out, m)
	}
	return out
}

// checkCanvases compares the canvases of a with those that
// imagetest.Sequence.Canvases assembles from the same frames.
func checkCanvases(t *testing.T, a *Animation) {
	t.Helper()
	ref := imagetest.Sequence{Width: a.Config.Width, Height: a.Config.Height}
	for _, f := range a.Frames {
		ref.Frames = append(ref.Frames, imagetest.SequenceFrame{
			Image:             f.Image,
			Overwrite:         f.Blend == BlendOverwrite,
			DisposeBackground: f.Dispose == DisposalBackground,
		})
	}
	want := ref.Canvases()
	got := collectCanvases(t, a)
	if len(got) != len(want) {
		t.Fatalf("Canvases yielded %d canvases, want %d", len(got), len(want))
	}
	for i := range got {
		if d, err := imagetest.Compare(got[i], want[i], imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
			t.Errorf("canvas %d differs from the reference: %v %v", i, d, err)
		}
	}
}

// TestCanvases checks Canvases on animations built in memory: every pair
// of source and canvas alpha blended, frames partly outside the canvas or
// without an image, a frame type that DecodeAll does not return, and an
// iteration stopped early.
func TestCanvases(t *testing.T) {
	// The first frame sets the canvas alpha to y and the second, blended
	// onto it, has alpha x, with colours that vary across both.
	dst := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	src := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			dst.SetNRGBA(x, y, color.NRGBA{uint8(x * 7), uint8(y * 3), uint8(x ^ y), uint8(y)})
			src.SetNRGBA(x, y, color.NRGBA{uint8(y * 5), uint8(x * 11), uint8(x + y), uint8(x)})
		}
	}
	a := &Animation{Config: image.Config{ColorModel: color.NRGBAModel, Width: 256, Height: 256}, Frames: []Frame{
		{Image: dst, Blend: BlendOverwrite},
		{Image: src},
	}}
	checkCanvases(t, a)

	gray := image.NewGray(image.Rect(-4, -4, 8, 8))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 9)
	}
	a = &Animation{Config: image.Config{Width: 6, Height: 5}, Frames: []Frame{
		{Image: gray, Dispose: DisposalBackground},
		{},
		{Image: gradient(10, 10, 0x80), Blend: BlendOverwrite},
	}}
	checkCanvases(t, a)

	// A canvas size that image.Rect canonicalizes.
	for range (&Animation{Config: image.Config{Width: -3, Height: 2}, Frames: []Frame{{Image: gray}}}).Canvases() {
	}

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
