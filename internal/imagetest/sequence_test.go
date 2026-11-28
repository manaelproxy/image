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
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"testing"
)

// sequenceHash hashes the canvas size, and the pixels and parameters of
// every frame of s.
func sequenceHash(s *Sequence) string {
	h := sha256.New()
	h.Write(fmt.Appendf(nil, "%dx%d\n", s.Width, s.Height))
	for _, f := range s.Frames {
		h.Write(fmt.Appendf(nil, "%s %d %v %v %v\n", pixelHash(f.Image), f.DurationMS, f.Overwrite, f.DisposeBackground, f.Lossless))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// TestSequencesStable pins every sequence, as TestCorpusStable pins the
// corpus.
func TestSequencesStable(t *testing.T) {
	want := map[string]string{
		"anim-lossless": "4033d1a185aa57967f1d83d72607b4b43074fc9235af684191b8ccdd10c6c4ed",
		"anim-lossy":    "3fed9f636d34f640da787243bbbcc5fea25d26580d1cf26397bccb680530506e",
		"anim-mixed":    "ea062599e09761824b1962395ef6cf734875cd0320bb04d6b26c26a6fee177f1",
	}
	got := map[string]string{}
	for _, s := range Sequences() {
		got[s.Name] = sequenceHash(&s)
	}
	for name, h := range got {
		w, ok := want[name]
		if !ok {
			t.Errorf("%s: no pinned hash; add %q: %q,", name, name, h)
			continue
		}
		if h != w {
			t.Errorf("%s: hash %s, want %s", name, h, w)
		}
	}
	for name := range want {
		if _, ok := got[name]; !ok {
			t.Errorf("%s: pinned but not among the sequences", name)
		}
	}
}

// TestSequencesProperties checks that every frame is a valid WebP frame and
// that the sequences together cover what Sequences promises.
func TestSequencesProperties(t *testing.T) {
	var partial, overwrite, blend, dispose, keep, lossy, lossless, mixed, zero, translucent, oddSize bool
	names := map[string]bool{}
	for _, s := range Sequences() {
		if names[s.Name] {
			t.Errorf("%s: duplicate name", s.Name)
		}
		names[s.Name] = true
		if s.Source == "" {
			t.Errorf("%s: no provenance", s.Name)
		}
		canvas := image.Rect(0, 0, s.Width, s.Height)
		var seqLossy, seqLossless bool
		for i, f := range s.Frames {
			b := f.Image.Bounds()
			if b.Empty() || !b.In(canvas) || b.Min.X%2 != 0 || b.Min.Y%2 != 0 {
				t.Errorf("%s frame %d: bounds %v are not a valid frame on the %v canvas", s.Name, i, b, canvas)
			}
			partial = partial || b != canvas
			oddSize = oddSize || b.Dx()%2 != 0 || b.Dy()%2 != 0
			overwrite = overwrite || f.Overwrite
			blend = blend || !f.Overwrite
			dispose = dispose || f.DisposeBackground
			keep = keep || !f.DisposeBackground
			seqLossy = seqLossy || !f.Lossless
			seqLossless = seqLossless || f.Lossless
			zero = zero || f.DurationMS == 0
			for y := b.Min.Y; y < b.Max.Y && !translucent; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					if a := nrgbaAt(f.Image, x, y).A; a != 0 && a != 0xff && !f.Overwrite {
						translucent = true
						break
					}
				}
			}
		}
		lossy = lossy || seqLossy
		lossless = lossless || seqLossless
		mixed = mixed || seqLossy && seqLossless
		if got := len(s.Canvases()); got != len(s.Frames) {
			t.Errorf("%s: %d canvases for %d frames", s.Name, got, len(s.Frames))
		}
	}
	for what, ok := range map[string]bool{
		"a partial frame": partial, "an odd-sized frame": oddSize,
		"an overwriting frame": overwrite, "a blended frame": blend, "a translucent blended frame": translucent,
		"a disposed frame": dispose, "a kept frame": keep,
		"a lossy frame": lossy, "a lossless frame": lossless, "a mixed sequence": mixed,
		"a zero duration": zero,
	} {
		if !ok {
			t.Errorf("no sequence has %s", what)
		}
	}
}

func TestBlendOver(t *testing.T) {
	for _, tc := range []struct {
		src, dst, want color.NRGBA
	}{
		{color.NRGBA{10, 20, 30, 255}, color.NRGBA{200, 200, 200, 255}, color.NRGBA{10, 20, 30, 255}},
		{color.NRGBA{10, 20, 30, 0}, color.NRGBA{200, 100, 50, 77}, color.NRGBA{200, 100, 50, 77}},
		{color.NRGBA{10, 20, 30, 0}, color.NRGBA{200, 100, 50, 0}, color.NRGBA{}},
		{color.NRGBA{10, 20, 30, 3}, color.NRGBA{200, 100, 50, 0}, color.NRGBA{10, 20, 30, 3}},
		// 128 + 255 * 127/255 = 255; (0 * 128 + 255 * 127) / 255 = 127.
		{color.NRGBA{0, 0, 0, 128}, color.NRGBA{255, 255, 255, 255}, color.NRGBA{127, 127, 127, 255}},
		// 51 + 102 * 204/255 = 132.6; (255 * 51 + 0) / 132.6 = 98.08.
		{color.NRGBA{255, 0, 0, 51}, color.NRGBA{0, 0, 255, 102}, color.NRGBA{98, 0, 157, 133}},
	} {
		if got := blendOver(tc.src, tc.dst); got != tc.want {
			t.Errorf("blendOver(%v, %v) = %v, want %v", tc.src, tc.dst, got, tc.want)
		}
	}
}

// TestSequenceCanvases checks the canvases of a sequence built for it:
// an opaque frame, a translucent one blended onto it and disposed of, and
// a transparent one that overwrites a corner.
func TestSequenceCanvases(t *testing.T) {
	fill := func(r image.Rectangle, c color.NRGBA) *image.NRGBA {
		m := image.NewNRGBA(r)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				m.SetNRGBA(x, y, c)
			}
		}
		return m
	}
	red, half := color.NRGBA{255, 0, 0, 255}, color.NRGBA{0, 0, 255, 128}
	s := Sequence{Width: 4, Height: 4, Frames: []SequenceFrame{
		{Image: fill(image.Rect(0, 0, 4, 4), red)},
		{Image: fill(image.Rect(2, 2, 4, 4), half), DisposeBackground: true},
		{Image: fill(image.Rect(0, 0, 2, 2), color.NRGBA{}), Overwrite: true},
	}}
	cs := s.Canvases()
	for i, want := range []map[image.Point]color.NRGBA{
		{{0, 0}: red, {3, 3}: red},
		{{0, 0}: red, {1, 1}: red, {2, 2}: {127, 0, 128, 255}, {3, 3}: {127, 0, 128, 255}},
		{{0, 0}: {}, {1, 1}: {}, {2, 0}: red, {2, 2}: {}, {3, 3}: {}},
	} {
		for p, c := range want {
			if got := cs[i].NRGBAAt(p.X, p.Y); got != c {
				t.Errorf("canvas %d at %v = %v, want %v", i, p, got, c)
			}
		}
	}
}
