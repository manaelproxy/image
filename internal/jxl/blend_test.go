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

package jxl

import (
	"fmt"
	"io"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// layer returns the header of a Modular frame of headers h without
// filters, changed by set if it is not nil.
func layer(h *Headers, set func(*FrameHeader)) FrameHeader {
	f := plainFrame(h)
	if set != nil {
		set(&f)
	}
	return f
}

// kept returns set, after which the frame is not the last and is kept in
// reference slot slot.
func kept(slot uint32, set func(*FrameHeader)) func(*FrameHeader) {
	return func(f *FrameHeader) {
		f.IsLast, f.SaveAsReference = false, slot
		if set != nil {
			set(f)
		}
	}
}

// blendedOnto returns set, after which every channel of the frame is
// blended with mode onto reference slot slot, with alpha clamped if
// clamp is set.
func blendedOnto(slot uint32, mode BlendMode, clamp bool, set func(*FrameHeader)) func(*FrameHeader) {
	return func(f *FrameHeader) {
		f.Blending = BlendingInfo{Mode: mode, Clamp: clamp, Source: slot}
		for i := range f.ExtraChannelBlending {
			f.ExtraChannelBlending[i] = f.Blending
		}
		if set != nil {
			set(f)
		}
	}
}

// pixels returns the samples of img as a pixel of each channel each.
func pixels(img *Image) [][]uint16 {
	out := make([][]uint16, img.Width*img.Height)
	for i := range out {
		for _, s := range img.Channels {
			out[i] = append(out[i], s.Int[i])
		}
	}
	return out
}

// TestCompositeModes blends a pixel of 8-bit RGB with alpha, of colour
// 100, 50, 20 and alpha 64, by each mode onto a frame that a frame before
// it keeps in a reference slot, of colour 200, 100, 50 and alpha 128.
// The samples are worked out from the formulas of each mode, in units of
// 1/255: alpha blending gives the alpha 1 − (1 − 64)(1 − 128) = 159.9
// and, of colour that is not premultiplied, the colour (fg · fa + bg ·
// ba · (1 − fa)) / alpha, as 100 · 0.251 + 200 · 0.502 · 0.749 =
// 100.3 for red, divided by 0.627, or of premultiplied colour fg + bg ·
// (1 − fa), as 100 + 200 · 0.749 = 249.8; alpha-weighted adding gives bg
// + fg · fa, as 200 + 100 · 0.251 = 225.1, and leaves the alpha, which is
// weighted by itself; multiplying gives bg · fg, as 200 · 100 / 255 =
// 78.4 and 128 · 64 / 255 = 32.1; adding saturates at 255.
func TestCompositeModes(t *testing.T) {
	bg := [][]int32{{200}, {100}, {50}, {128}}
	fg := [][]int32{{100}, {50}, {20}, {64}}
	for _, tt := range []struct {
		name          string
		mode          BlendMode
		premultiplied bool
		want          []uint16
	}{
		{"replace", BlendReplace, false, []uint16{100, 50, 20, 64}},
		{"add", BlendAdd, false, []uint16{255, 150, 70, 192}},
		{"blend", BlendBlend, false, []uint16{160, 80, 38, 160}},
		{"blend premultiplied", BlendBlend, true, []uint16{250, 125, 57, 160}},
		{"alpha-weighted add", BlendAlphaWeightedAdd, false, []uint16{225, 113, 55, 128}},
		{"multiply", BlendMul, false, []uint16{78, 20, 4, 32}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			alpha := defaultExtraChannelInfo
			alpha.AlphaAssociated = tt.premultiplied
			h := rgba(Dimensions{1, 1}, alpha)
			// A frame that replaces the canvas without being cropped
			// would not be blended, so the last is cropped to the canvas.
			img, err := decodeLayers(t, h,
				testLayer{layer(h, kept(1, nil)), bg},
				testLayer{layer(h, blendedOnto(1, tt.mode, false, func(f *FrameHeader) { f.CustomSizeOrOrigin = true })), fg},
			)
			if err != nil {
				t.Fatal(err)
			}
			if got := pixels(img)[0]; !slices.Equal(got, tt.want) {
				t.Errorf("blended to %v, want %v", got, tt.want)
			}
		})
	}

	// A lossless frame may code samples beyond the range of its bit
	// depth, which are blended as they are: 510 is 2 in 8 bits. Clamped,
	// an alpha above 1 is 1, and so is a factor of BlendMul.
	h := rgba(Dimensions{1, 1}, defaultExtraChannelInfo)
	bg = [][]int32{{50}, {100}, {50}, {128}}
	for _, tt := range []struct {
		name  string
		mode  BlendMode
		clamp bool
		fg    [][]int32
		want  []uint16
	}{
		// 50 + 100 · 1, or 100 · 2; the alpha, weighted by itself, is
		// the canvas's.
		{"alpha-weighted add clamped", BlendAlphaWeightedAdd, true, [][]int32{{100}, {0}, {0}, {510}}, []uint16{150, 100, 50, 128}},
		{"alpha-weighted add", BlendAlphaWeightedAdd, false, [][]int32{{100}, {0}, {0}, {510}}, []uint16{250, 100, 50, 128}},
		// 50 · 1, or 50 · 2.
		{"multiply clamped", BlendMul, true, [][]int32{{510}, {255}, {255}, {255}}, []uint16{50, 100, 50, 128}},
		{"multiply", BlendMul, false, [][]int32{{510}, {255}, {255}, {255}}, []uint16{100, 100, 50, 128}},
	} {
		img, err := decodeLayers(t, h,
			testLayer{layer(h, kept(1, nil)), bg},
			testLayer{layer(h, blendedOnto(1, tt.mode, tt.clamp, func(f *FrameHeader) { f.CustomSizeOrOrigin = true })), tt.fg},
		)
		if err != nil {
			t.Fatal(err)
		}
		if got := pixels(img)[0]; !slices.Equal(got, tt.want) {
			t.Errorf("%s: blended to %v, want %v", tt.name, got, tt.want)
		}
	}
}

// ramp returns n samples from start, one apart.
func ramp(start, n int32) []int32 {
	s := make([]int32, n)
	for i := range s {
		s[i] = start + int32(i)
	}
	return s
}

// TestCompositeCrop replaces part of a greyscale canvas of 4 × 3 pixels,
// 1 to 12, that a frame before keeps in a slot, with frames placed at an
// origin, inside the canvas, across its edges and larger than it, of
// samples from 100 on: the canvas keeps its samples where the frame does
// not cover it, and what lands outside the canvas is dropped.
func TestCompositeCrop(t *testing.T) {
	h := gray()
	h.Size = Dimensions{4, 3}
	for _, tt := range []struct {
		x0, y0        int32
		width, height uint32
	}{
		{1, 1, 2, 2}, {-1, -2, 3, 3}, {2, 0, 4, 3}, {-3, -2, 8, 6}, {4, 0, 2, 2}, {0, -2, 2, 2}, {-5, 1, 2, 2},
	} {
		t.Run(fmt.Sprintf("%d×%d at %d, %d", tt.width, tt.height, tt.x0, tt.y0), func(t *testing.T) {
			fg := ramp(100, int32(tt.width*tt.height))
			img, err := decodeLayers(t, h,
				testLayer{layer(h, kept(2, nil)), [][]int32{ramp(1, 12)}},
				testLayer{layer(h, func(f *FrameHeader) {
					f.CustomSizeOrOrigin = true
					f.X0, f.Y0, f.Width, f.Height = tt.x0, tt.y0, tt.width, tt.height
					f.Blending.Source = 2
				}), [][]int32{fg}},
			)
			if err != nil {
				t.Fatal(err)
			}
			for y := range 3 {
				for x := range 4 {
					fx, fy := x-int(tt.x0), y-int(tt.y0)
					want := uint16(y*4 + x + 1)
					if fx >= 0 && fy >= 0 && fx < int(tt.width) && fy < int(tt.height) {
						want = uint16(fg[fy*int(tt.width)+fx])
					}
					if got := img.Channels[0].Int[y*4+x]; got != want {
						t.Errorf("sample %d, %d is %d, want %d", x, y, got, want)
					}
				}
			}
		})
	}
}

// TestCompositeReferences composites frames that keep themselves in
// reference slots and blend onto them: the colour and the alpha of a
// frame from different slots, a ReferenceOnly frame, which is kept but
// not displayed, an empty slot, which is a canvas of zeros, a frame that
// replaces what a slot holds, and a frame blended after its colour
// transform, which is kept as blended. The image is 2 × 1 pixels of RGB
// with alpha.
func TestCompositeReferences(t *testing.T) {
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	colour := func(r, a int32) [][]int32 { return [][]int32{{r, r + 1}, {0, 0}, {0, 0}, {a, a + 1}} }
	for _, tt := range []struct {
		name   string
		layers []testLayer
		want   [][]uint16
	}{
		{"colour and alpha of two slots", []testLayer{
			{layer(h, kept(1, nil)), colour(10, 20)},
			{layer(h, kept(2, nil)), colour(30, 40)},
			{layer(h, blendedOnto(1, BlendAdd, false, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 2 })), colour(1, 1)},
		}, [][]uint16{{11, 0, 0, 41}, {13, 0, 0, 43}}},
		{"reference-only frame", []testLayer{
			{layer(h, kept(3, func(f *FrameHeader) { f.Type = ReferenceOnly })), colour(50, 60)},
			{layer(h, blendedOnto(3, BlendAdd, false, nil)), colour(1, 1)},
		}, [][]uint16{{51, 0, 0, 61}, {53, 0, 0, 63}}},
		{"empty slot", []testLayer{
			{layer(h, kept(1, nil)), colour(50, 60)},
			{layer(h, blendedOnto(2, BlendAdd, false, nil)), colour(1, 1)},
		}, [][]uint16{{1, 0, 0, 1}, {2, 0, 0, 2}}},
		{"slot replaced", []testLayer{
			{layer(h, kept(1, nil)), colour(50, 60)},
			{layer(h, kept(1, nil)), colour(70, 80)},
			{layer(h, blendedOnto(1, BlendAdd, false, nil)), colour(1, 1)},
		}, [][]uint16{{71, 0, 0, 81}, {73, 0, 0, 83}}},
		{"kept as blended", []testLayer{
			{layer(h, kept(1, nil)), colour(50, 60)},
			{layer(h, blendedOnto(1, BlendAdd, false, kept(1, nil))), colour(10, 10)},
			{layer(h, blendedOnto(1, BlendAdd, false, nil)), colour(1, 1)},
		}, [][]uint16{{61, 0, 0, 71}, {64, 0, 0, 74}}},
		// A frame kept before its colour transform keeps its extra
		// channels, onto which a later frame blends.
		{"alpha kept before the colour transform", []testLayer{
			{layer(h, kept(1, func(f *FrameHeader) { f.Type = ReferenceOnly; f.SaveBeforeColorTransform = true })), colour(50, 60)},
			{layer(h, blendedOnto(0, BlendAdd, false, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 1 })), colour(1, 1)},
		}, [][]uint16{{1, 0, 0, 61}, {2, 0, 0, 63}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			img, err := decodeLayers(t, h, tt.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if got := pixels(img); !slices.EqualFunc(got, tt.want, slices.Equal) {
				t.Errorf("composited to %v, want %v", got, tt.want)
			}
		})
	}
}

// TestCompositeInvalidSource checks the frames that libjxl's decoder
// refuses to blend onto a slot, which are malformed: the colour of a
// frame kept before its colour transform, and a frame smaller than the
// canvas, even for a channel that replaces it. A frame that is not
// blended does not use its slot.
func TestCompositeInvalidSource(t *testing.T) {
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	before := func(f *FrameHeader) { f.Type = ReferenceOnly; f.SaveBeforeColorTransform = true }
	small := func(f *FrameHeader) {
		before(f)
		f.CustomSizeOrOrigin = true
		f.Width, f.Height = 1, 1
	}
	two := [][]int32{{0, 0}, {0, 0}, {0, 0}, {0, 0}}
	for _, tt := range []struct {
		name   string
		layers []testLayer
		want   error
	}{
		{"colour kept before the colour transform", []testLayer{
			{layer(h, kept(1, before)), two},
			{layer(h, blendedOnto(1, BlendAdd, false, nil)), two},
		}, FormatError("frame blended onto reference slot 1, which holds a frame kept before its colour transform")},
		{"smaller frame", []testLayer{
			{layer(h, kept(1, small)), [][]int32{{0}, {0}, {0}, {0}}},
			{layer(h, blendedOnto(0, BlendAdd, false, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 1 })), two},
		}, FormatError("frame blended onto reference slot 1, which holds a frame of 1×1 smaller than the image of 2×1")},
		{"smaller frame for a channel that replaces", []testLayer{
			{layer(h, kept(1, small)), [][]int32{{0}, {0}, {0}, {0}}},
			// The frame covers part of the canvas, so that the slot of a
			// channel that replaces it is coded.
			{layer(h, func(f *FrameHeader) {
				f.Blending = BlendingInfo{Mode: BlendAdd}
				f.ExtraChannelBlending[0].Source = 1
				f.CustomSizeOrOrigin = true
				f.Width = 1
			}), [][]int32{{0}, {0}, {0}, {0}}},
		}, FormatError("frame blended onto reference slot 1, which holds a frame of 1×1 smaller than the image of 2×1")},
		{"not blended", []testLayer{
			{layer(h, kept(1, before)), two},
			{layer(h, nil), two},
		}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := decodeLayers(t, h, tt.layers...); err != tt.want {
				t.Fatalf("returned %v, want %v", err, tt.want)
			}
		})
	}
}

// TestCompositeLastFrame checks that a codestream must end with a frame
// marked as the last: one that ends after a frame kept for later ones
// ends early.
func TestCompositeLastFrame(t *testing.T) {
	h := gray()
	h.Size = Dimensions{2, 1}
	in, parsed := layers(t, h, testLayer{layer(h, kept(1, nil)), [][]int32{{1, 2}}})
	if _, err := Decode(in, parsed, 5); err != io.ErrUnexpectedEOF {
		t.Fatalf("returned %v", err)
	}
}

// TestMarkReferenced checks which frames are kept: a frame whose slot a
// later frame blends onto, through its colour or an extra channel,
// before another frame replaces what the slot holds.
func TestMarkReferenced(t *testing.T) {
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	frame := func(set func(*FrameHeader)) plannedFrame {
		f := layer(h, set)
		return newPlannedFrame(0, &f)
	}
	frames := []plannedFrame{
		frame(kept(1, nil)), // replaced in slot 1 before it is used
		frame(kept(1, nil)), // the colour of frame 4
		frame(kept(2, nil)), // the alpha of frame 4
		frame(kept(3, nil)), // never used
		frame(blendedOnto(1, BlendBlend, false, kept(0, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 2 }))),
		frame(kept(2, nil)), // used by the last frame, which is not blended
		frame(nil),
	}
	markReferenced(frames)
	want := []bool{false, true, true, false, false, false, false}
	for i, s := range frames {
		if s.keep != want[i] || s.keepPreCT {
			t.Errorf("frame %d: keep = %v, keepPreCT = %v, want %v and false", i, s.keep, s.keepPreCT, want[i])
		}
	}

	// A frame with patches may draw them from any slot that holds a
	// frame kept before its colour transform, whose colour channels are
	// kept too, and not from a frame kept after it.
	before := func(slot uint32) func(*FrameHeader) {
		return kept(slot, func(f *FrameHeader) { f.SaveBeforeColorTransform = true })
	}
	patches := func(f *FrameHeader) { f.Flags |= FlagPatches }
	frames = []plannedFrame{
		frame(before(1)),    // replaced in slot 1 before the patches
		frame(before(1)),    // may be drawn from by frames 4 and 5
		frame(before(2)),    // may be drawn from by frame 4, which replaces it
		frame(kept(3, nil)), // kept after its colour transform
		frame(kept(2, func(f *FrameHeader) { patches(f); f.SaveBeforeColorTransform = true })), // may be drawn from by frame 5
		frame(patches),
	}
	markReferenced(frames)
	wantKeep := []bool{false, true, true, false, true, false}
	wantPreCT := []bool{false, true, true, false, true, false}
	for i, s := range frames {
		if s.keep != wantKeep[i] || s.keepPreCT != wantPreCT[i] {
			t.Errorf("with patches, frame %d: keep = %v, keepPreCT = %v, want %v and %v", i, s.keep, s.keepPreCT, wantKeep[i], wantPreCT[i])
		}
	}
}

// layerSeeds returns codestreams of several frames of 5 × 3 pixels of RGB
// with alpha, which layers writes: a frame blended onto another by each
// mode, cropped frames inside the canvas, across its edges and larger
// than it, a ReferenceOnly frame kept before its colour transform whose
// alpha a frame blends onto, and frames that blend onto several slots.
func layerSeeds(tb testing.TB) [][]byte {
	h := rgba(Dimensions{5, 3}, defaultExtraChannelInfo)
	samples := func(n, seed int32) [][]int32 {
		c := make([][]int32, 4)
		for i := range c {
			c[i] = make([]int32, n)
			for j := range c[i] {
				c[i][j] = (seed + int32(i)*61 + int32(j)*37) % 256
			}
		}
		return c
	}
	full := samples(15, 1)
	crop := func(x0, y0 int32, w, ht uint32, set func(*FrameHeader)) func(*FrameHeader) {
		return func(f *FrameHeader) {
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = x0, y0, w, ht
			if set != nil {
				set(f)
			}
		}
	}
	var out [][]byte
	add := func(ls ...testLayer) {
		cs, _ := layers(tb, h, ls...)
		out = append(out, cs)
	}
	for _, mode := range []BlendMode{BlendReplace, BlendAdd, BlendBlend, BlendAlphaWeightedAdd, BlendMul} {
		add(testLayer{layer(h, kept(1, nil)), full},
			testLayer{layer(h, blendedOnto(1, mode, mode == BlendMul, crop(1, 1, 3, 2, nil))), samples(6, 2)})
	}
	add(testLayer{layer(h, kept(2, nil)), full},
		testLayer{layer(h, kept(2, blendedOnto(2, BlendBlend, false, crop(-2, -1, 4, 3, nil)))), samples(12, 3)},
		testLayer{layer(h, blendedOnto(2, BlendAdd, false, crop(-3, -2, 9, 6, nil))), samples(54, 4)})
	add(testLayer{layer(h, kept(3, func(f *FrameHeader) { f.Type = ReferenceOnly; f.SaveBeforeColorTransform = true })), full},
		testLayer{layer(h, kept(1, nil)), samples(15, 5)},
		testLayer{layer(h, blendedOnto(1, BlendBlend, true, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 3 })), samples(15, 6)})
	return out
}

// TestCompositeMalformed decodes truncated and corrupted copies of the
// codestreams of layerSeeds, which must return a documented error, or
// decode to an image of the size of their headers, and not panic.
func TestCompositeMalformed(t *testing.T) {
	for i, cs := range layerSeeds(t) {
		h, err := ParseHeaders(cs, 5)
		if err != nil {
			t.Fatal(err)
		}
		img, err := Decode(cs, h, 5)
		if err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
		checkImage(t, img, h)
		check := func(in []byte, truncated bool) {
			h, err := ParseHeaders(in, 5)
			if err == nil {
				var img *Image
				if img, err = Decode(in, h, 5); err == nil {
					checkImage(t, img, h)
					return
				}
			}
			if k := errorKind(err); truncated && k != "eof" || k != "eof" && k != "format" && k != "unsupported" {
				t.Errorf("seed %d, %d bytes: returned %v", i, len(in), err)
			}
		}
		for _, in := range imagetest.Truncations(cs) {
			check(in, true)
		}
		for _, in := range imagetest.Mutations(cs, uint64(i), 200) {
			check(in, false)
		}
	}
}
