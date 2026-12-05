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
	"reflect"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// source returns set, after which the frame is a ReferenceOnly frame kept
// in reference slot slot before its colour transform, from which later
// frames draw patches.
func source(slot uint32, set func(*FrameHeader)) func(*FrameHeader) {
	return kept(slot, func(f *FrameHeader) {
		f.Type, f.SaveBeforeColorTransform = ReferenceOnly, true
		if set != nil {
			set(f)
		}
	})
}

// sized returns set, after which the frame is cropped to w × h at the
// origin.
func sized(w, h uint32, set func(*FrameHeader)) func(*FrameHeader) {
	return func(f *FrameHeader) {
		f.CustomSizeOrOrigin = true
		f.Width, f.Height = w, h
		if set != nil {
			set(f)
		}
	}
}

// each returns the blendings of a patch blended by b onto the colour
// channels and the n − 1 extra channels.
func each(n int, b patchBlending) []patchBlending {
	bs := make([]patchBlending, n)
	for i := range bs {
		bs[i] = b
	}
	return bs
}

// TestPatchModes draws a patch of a pixel of 8-bit RGB with alpha, of
// colour 100, 50, 20 and alpha 64, by each mode onto a pixel of colour
// 200, 100, 50 and alpha 128. The samples are worked out from the
// formulas of each mode, in units of 1/255 (Sneyers et al. 2025, Section
// 7.1.2): the modes above are those of blending frames, which
// TestCompositeModes works out; blending below swaps the two, to the
// alpha 1 − (1 − 128)(1 − 64) = 159.9 and, of colour that is not
// premultiplied, (bg · ba + fg · fa · (1 − ba)) / alpha, as (200 · 0.502
// + 100 · 0.251 · 0.498) / 0.627 = 180.1 for red, or of premultiplied
// colour bg + fg · (1 − ba), as 50 + 20 · 0.498 = 60.0 for blue; an
// alpha-weighted add below gives fg + bg · ba, as 20 + 50 · 0.502 = 45.1,
// and the alpha of the patch, which is weighted by itself; none leaves
// the frame. Clamped, a factor or an alpha above 1 is 1.
func TestPatchModes(t *testing.T) {
	fg := [][]int32{{100}, {50}, {20}, {64}}
	bg := [][]int32{{200}, {100}, {50}, {128}}
	for _, tt := range []struct {
		name          string
		mode          patchMode
		clamp         bool
		premultiplied bool
		fg, bg        [][]int32
		want          []uint16
	}{
		{"none", patchNone, false, false, fg, bg, []uint16{200, 100, 50, 128}},
		{"replace", patchReplace, false, false, fg, bg, []uint16{100, 50, 20, 64}},
		{"add", patchAdd, false, false, fg, bg, []uint16{255, 150, 70, 192}},
		{"multiply", patchMul, false, false, fg, bg, []uint16{78, 20, 4, 32}},
		{"blend above", patchBlendAbove, false, false, fg, bg, []uint16{160, 80, 38, 160}},
		{"blend below", patchBlendBelow, false, false, fg, bg, []uint16{180, 90, 44, 160}},
		{"blend above premultiplied", patchBlendAbove, false, true, fg, bg, []uint16{250, 125, 57, 160}},
		{"blend below premultiplied", patchBlendBelow, false, true, fg, bg, []uint16{250, 125, 60, 160}},
		{"alpha-weighted add above", patchAlphaWeightedAddAbove, false, false, fg, bg, []uint16{225, 113, 55, 128}},
		{"alpha-weighted add below", patchAlphaWeightedAddBelow, false, false, fg, bg, []uint16{200, 100, 45, 64}},
		// 510 is 2 in 8 bits: 50 · 1, or 50 · 2.
		{"multiply clamped", patchMul, true, false, [][]int32{{510}, {255}, {255}, {255}}, [][]int32{{50}, {100}, {50}, {128}}, []uint16{50, 100, 50, 128}},
		{"multiply", patchMul, false, false, [][]int32{{510}, {255}, {255}, {255}}, [][]int32{{50}, {100}, {50}, {128}}, []uint16{100, 100, 50, 128}},
		// 100 + 50 · 1, or 100 + 50 · 2; the alpha is the patch's.
		{"alpha-weighted add below clamped", patchAlphaWeightedAddBelow, true, false, fg, [][]int32{{50}, {0}, {0}, {510}}, []uint16{150, 50, 20, 64}},
		{"alpha-weighted add below unclamped", patchAlphaWeightedAddBelow, false, false, fg, [][]int32{{50}, {0}, {0}, {510}}, []uint16{200, 50, 20, 64}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			alpha := defaultExtraChannelInfo
			alpha.AlphaAssociated = tt.premultiplied
			h := rgba(Dimensions{1, 1}, alpha)
			dict := patchValues(1, testPatch{slot: 1, w: 1, h: 1, at: [][2]int32{{0, 0}}, blendings: each(2, patchBlending{mode: tt.mode, clamp: tt.clamp})})
			in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
				testLayer{layer(h, source(1, nil)), tt.fg},
				testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), tt.bg},
			)
			img, err := Decode(in, parsed, 5)
			if err != nil {
				t.Fatal(err)
			}
			if got := pixels(img)[0]; !slices.Equal(got, tt.want) {
				t.Errorf("drawn to %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPatchModesOtherChannels draws patches of a pixel as TestPatchModes
// does, onto an extra channel that is not alpha, and onto an image
// without alpha. A depth channel of 100 in the patch and 200 in the frame
// is blended by the alpha channel as red is, to 160 above and 180 below.
// Without an alpha channel, the modes that blend by alpha replace the
// colour and those that add weighted by alpha add it, above and below.
func TestPatchModesOtherChannels(t *testing.T) {
	depth := ExtraChannelInfo{Type: Depth, BitDepth: defaultBitDepth}
	h := rgba(Dimensions{1, 1}, defaultExtraChannelInfo, depth)
	for _, tt := range []struct {
		mode patchMode
		want []uint16
	}{
		{patchBlendAbove, []uint16{160, 80, 38, 160, 160}},
		{patchBlendBelow, []uint16{180, 90, 44, 160, 180}},
	} {
		dict := patchValues(2, testPatch{slot: 1, w: 1, h: 1, at: [][2]int32{{0, 0}}, blendings: each(3, patchBlending{mode: tt.mode})})
		in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
			testLayer{layer(h, source(1, nil)), [][]int32{{100}, {50}, {20}, {64}, {100}}},
			testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), [][]int32{{200}, {100}, {50}, {128}, {200}}},
		)
		img, err := Decode(in, parsed, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := pixels(img)[0]; !slices.Equal(got, tt.want) {
			t.Errorf("mode %d with depth: drawn to %v, want %v", tt.mode, got, tt.want)
		}
	}

	h = rgba(Dimensions{1, 1})
	for _, tt := range []struct {
		mode patchMode
		want []uint16
	}{
		{patchBlendAbove, []uint16{100, 50, 20}},
		{patchBlendBelow, []uint16{100, 50, 20}},
		{patchAlphaWeightedAddAbove, []uint16{255, 150, 70}},
		{patchAlphaWeightedAddBelow, []uint16{255, 150, 70}},
	} {
		dict := patchValues(0, testPatch{slot: 1, w: 1, h: 1, at: [][2]int32{{0, 0}}, blendings: each(1, patchBlending{mode: tt.mode})})
		in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
			testLayer{layer(h, source(1, nil)), [][]int32{{100}, {50}, {20}}},
			testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), [][]int32{{200}, {100}, {50}}},
		)
		img, err := Decode(in, parsed, 5)
		if err != nil {
			t.Fatal(err)
		}
		if got := pixels(img)[0]; !slices.Equal(got, tt.want) {
			t.Errorf("mode %d without alpha: drawn to %v, want %v", tt.mode, got, tt.want)
		}
	}
}

// TestDecodePatches decodes frames with patches of a frame of 3 × 2
// pixels of 8-bit RGB without alpha: patches drawn in order, a later one
// over an earlier one, at positions coded as offsets that go back, from
// two rectangles of two slots, one of which holds a frame that is drawn
// onto by patches itself, and a greyscale image.
func TestDecodePatches(t *testing.T) {
	h := rgba(Dimensions{5, 4})
	src := [][]int32{{1, 2, 3, 4, 5, 6}, {11, 12, 13, 14, 15, 16}, {21, 22, 23, 24, 25, 26}}
	zero := [][]int32{make([]int32, 20), make([]int32, 20), make([]int32, 20)}
	replace := each(1, patchBlending{mode: patchReplace})
	add := each(1, patchBlending{mode: patchAdd})
	// The rectangle of 2 × 2 at 1, 0 of the source is 2, 3, 5, 6 in red;
	// it is drawn at 0, 0, at 3, 2, and at 1, 1 over the first.
	dict := patchValues(0, testPatch{slot: 1, x0: 1, w: 2, h: 2, at: [][2]int32{{0, 0}, {3, 2}, {1, 1}}, blendings: replace})
	in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
		testLayer{layer(h, source(1, sized(3, 2, nil))), src},
		testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), zero},
	)
	img, err := Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []uint16{
		2, 3, 0, 0, 0,
		5, 2, 3, 0, 0,
		0, 5, 6, 2, 3,
		0, 0, 0, 5, 6,
	}
	if got := img.Channels[0].Int; !slices.Equal(got, want) {
		t.Errorf("red %v, want %v", got, want)
	}
	if got := img.Channels[2].Int[5]; got != 25 {
		t.Errorf("blue at 0, 1: %d, want 25", got)
	}

	// The frame of slot 2 is drawn onto by a patch of slot 1, and keeps
	// it; the last frame adds patches of both slots.
	dict2 := patchValues(0, testPatch{slot: 1, w: 1, h: 1, at: [][2]int32{{0, 0}}, blendings: add})
	dict3 := patchValues(0,
		testPatch{slot: 2, w: 2, h: 1, at: [][2]int32{{0, 0}}, blendings: add},
		testPatch{slot: 1, x0: 2, y0: 1, w: 1, h: 1, at: [][2]int32{{4, 3}}, blendings: add},
	)
	in, parsed = patchedLayers(t, h, [][]uint32{nil, dict2, dict3},
		testLayer{layer(h, source(1, sized(3, 2, nil))), src},
		testLayer{layer(h, source(2, sized(2, 1, func(f *FrameHeader) { f.Flags = FlagPatches }))), [][]int32{{100, 100}, {100, 100}, {100, 100}}},
		testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), zero},
	)
	img, err = Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Channels[0].Int; got[0] != 101 || got[1] != 100 || got[19] != 6 {
		t.Errorf("red %v, want 101, 100 at the top left and 6 at the bottom right", got)
	}

	g := gray()
	g.Size = Dimensions{4, 1}
	dict = patchValues(0, testPatch{slot: 1, w: 2, h: 1, at: [][2]int32{{2, 0}}, blendings: add})
	in, parsed = patchedLayers(t, g, [][]uint32{nil, dict},
		testLayer{layer(g, source(1, sized(2, 1, nil))), [][]int32{{7, 9}}},
		testLayer{layer(g, func(f *FrameHeader) { f.Flags = FlagPatches }), [][]int32{{1, 2, 3, 4}}},
	)
	img, err = Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	if got := img.Channels[0].Int; !slices.Equal(got, []uint16{1, 2, 10, 13}) {
		t.Errorf("grey %v, want 1, 2, 10, 13", got)
	}
}

// TestDecodePatchesUpsampled checks that patches are drawn at the size
// at which the frame is coded, before its channels are upsampled: an
// upsampled frame whose patches replace a rectangle decodes to the image
// of the same frame without patches whose samples are those of the
// rectangle there. The extra channel is upsampled with the colour
// channels, and an extra channel upsampled by another factor than the
// colour channels is a FormatError.
func TestDecodePatchesUpsampled(t *testing.T) {
	h := rgba(Dimensions{16, 12}, defaultExtraChannelInfo)
	up := func(f *FrameHeader) { f.Upsampling, f.ExtraChannelUpsampling[0] = 2, 2 }
	samples := func(n, seed int) [][]int32 {
		c := make([][]int32, 4)
		for i := range c {
			c[i] = make([]int32, n)
			for j := range c[i] {
				c[i][j] = int32((seed + i*61 + j*37) % 256)
			}
		}
		return c
	}
	// The source is 4 × 3; the frame is coded at 8 × 6, and the patch of
	// 3 × 2 at 1, 1 of the source is drawn at 4, 2.
	src := samples(12, 1)
	coded := samples(48, 2)
	patched := make([][]int32, len(coded))
	for c := range coded {
		patched[c] = slices.Clone(coded[c])
		for y := range 2 {
			for x := range 3 {
				patched[c][(2+y)*8+4+x] = src[c][(1+y)*4+1+x]
			}
		}
	}
	dict := patchValues(1, testPatch{slot: 1, x0: 1, y0: 1, w: 3, h: 2, at: [][2]int32{{4, 2}}, blendings: each(2, patchBlending{mode: patchReplace})})
	in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
		testLayer{layer(h, source(1, sized(4, 3, nil))), src},
		testLayer{layer(h, func(f *FrameHeader) { up(f); f.Flags = FlagPatches }), coded},
	)
	got, err := Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeLayers(t, h, testLayer{layer(h, up), patched})
	if err != nil {
		t.Fatal(err)
	}
	for c := range want.Channels {
		if !slices.Equal(got.Channels[c].Int, want.Channels[c].Int) {
			t.Errorf("channel %d differs from the frame without patches", c)
		}
	}

	in, parsed = patchedLayers(t, h, [][]uint32{nil, dict},
		testLayer{layer(h, source(1, sized(4, 3, nil))), src},
		testLayer{layer(h, func(f *FrameHeader) { up(f); f.ExtraChannelUpsampling[0] = 4; f.Flags = FlagPatches }), samples(48+12, 2)[:4]},
	)
	if _, err := Decode(in, parsed, 5); errorKind(err) != "format" {
		t.Errorf("alpha upsampled by 4 with colour by 2: returned %v, want a FormatError", err)
	}
}

// TestDecodePatchesExtraUpsampled checks that the extra channels of a
// frame whose colour channels are not upsampled are upsampled before
// patches are drawn onto them: a patch that replaces a rectangle of the
// upsampled alpha leaves the rest as the frame without patches decodes
// it, and the rectangle as the source frame decodes it.
func TestDecodePatchesExtraUpsampled(t *testing.T) {
	alpha := defaultExtraChannelInfo
	alpha.DimShift = 1
	h := rgba(Dimensions{8, 6}, alpha)
	frame := func(w, ht uint32) [][]int32 {
		c := make([][]int32, 4)
		for i := range c {
			n := int(w * ht)
			if i == 3 {
				n = int((w + 1) / 2 * ((ht + 1) / 2))
			}
			c[i] = make([]int32, n)
			for j := range c[i] {
				c[i][j] = int32((i*61 + j*37 + int(w)) % 256)
			}
		}
		return c
	}
	src := frame(4, 4)
	coded := frame(8, 6)
	dict := patchValues(1, testPatch{slot: 1, w: 4, h: 4, at: [][2]int32{{3, 1}}, blendings: each(2, patchBlending{mode: patchReplace})})
	in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
		testLayer{layer(h, source(1, sized(4, 4, nil))), src},
		testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), coded},
	)
	got, err := Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := decodeLayers(t, h, testLayer{layer(h, nil), coded})
	if err != nil {
		t.Fatal(err)
	}
	sh := rgba(Dimensions{4, 4}, alpha)
	srcImg, err := decodeLayers(t, sh, testLayer{layer(sh, nil), src})
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range got.Channels[3].Int {
		x, y := i%8, i/8
		want := plain.Channels[3].Int[i]
		if x >= 3 && x < 7 && y >= 1 && y < 5 {
			want = srcImg.Channels[3].Int[(y-1)*4+x-3]
		}
		if v != want {
			t.Fatalf("alpha at %d, %d: %d, want %d", x, y, v, want)
		}
	}
}

// TestDecodePatchesXYBSpot decodes an XYB image with a spot colour
// channel whose one frame, shown and not blended, draws patches, so that
// the spot colour is rendered in linear light from the extra channel as
// the patches leave it: it must decode to the image of the same frame
// without patches whose samples are those of the rectangle there.
func TestDecodePatchesXYBSpot(t *testing.T) {
	h := rgba(Dimensions{4, 3}, spotChannel([4]float32{0.25, 0.5, 0.75, 1}))
	h.Metadata.XYBEncoded = true
	samples := func(n, seed int) [][]int32 {
		c := make([][]int32, 4)
		for i := range c {
			c[i] = make([]int32, n)
			for j := range c[i] {
				c[i][j] = int32((seed+i*7+j*5)%16) - 4
			}
		}
		c[3] = c[3][:n]
		for j := range c[3] {
			c[3][j] = int32((seed + j*37) % 256)
		}
		return c
	}
	src := samples(4, 1)
	coded := samples(12, 2)
	patched := make([][]int32, len(coded))
	for c := range coded {
		patched[c] = slices.Clone(coded[c])
		for x := range 2 {
			patched[c][4+1+x] = src[c][2+x]
		}
	}
	dict := patchValues(1, testPatch{slot: 1, y0: 1, w: 2, h: 1, at: [][2]int32{{1, 1}}, blendings: each(2, patchBlending{mode: patchReplace})})
	in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
		testLayer{layer(h, source(1, sized(2, 2, nil))), src},
		testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), coded},
	)
	got, err := Decode(in, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	want, err := decodeLayers(t, h, testLayer{layer(h, nil), patched})
	if err != nil {
		t.Fatal(err)
	}
	for c := range want.Channels {
		if !reflect.DeepEqual(got.Channels[c], want.Channels[c]) {
			t.Errorf("channel %d differs from the frame without patches", c)
		}
	}
}

// TestDecodePatchesMalformed decodes frames whose patch dictionaries are
// malformed, which must return a FormatError, or exceed the bounds of the
// package, an UnsupportedError, and frames with patches that DecodeModular
// and DecodeLF, which draw none, reject.
func TestDecodePatchesMalformed(t *testing.T) {
	h := rgba(Dimensions{4, 3}, defaultExtraChannelInfo)
	two := rgba(Dimensions{4, 3}, defaultExtraChannelInfo, ExtraChannelInfo{Type: Depth, BitDepth: defaultBitDepth})
	add := patchBlending{mode: patchAdd}
	ok := testPatch{slot: 1, w: 2, h: 2, at: [][2]int32{{0, 0}}, blendings: each(2, add)}
	with := func(set func(p *testPatch)) []uint32 {
		p := ok
		p.at = slices.Clone(ok.at)
		p.blendings = slices.Clone(ok.blendings)
		set(&p)
		return patchValues(1, p)
	}
	samples := func(hd *Headers, n int) [][]int32 {
		c := make([][]int32, 3+len(hd.Metadata.ExtraChannels))
		for i := range c {
			c[i] = make([]int32, n)
		}
		return c
	}
	for _, tt := range []struct {
		name string
		h    *Headers
		// first is the frame before the one with patches, which patched
		// sets after FlagPatches if it is not nil.
		first   func(*FrameHeader)
		patched func(*FrameHeader)
		dict    []uint32
		want    string
	}{
		{"valid", h, source(1, sized(3, 3, nil)), nil, with(func(*testPatch) {}), "nil"},
		{"slot 4", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.slot = 4 }), "format"},
		{"empty slot", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.slot = 2 }), "format"},
		{"after the colour transform", h, kept(1, func(f *FrameHeader) { f.Type = ReferenceOnly }), nil, with(func(*testPatch) {}), "format"},
		// The frame of slot 1 is kept, since the frame with patches is
		// blended onto it.
		{"after the colour transform, blended onto", h, kept(1, func(f *FrameHeader) { f.Type = ReferenceOnly }), blendedOnto(1, BlendAdd, false, nil), with(func(*testPatch) {}), "format"},
		{"rectangle across the source", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.x0 = 2 }), "format"},
		{"rectangle wider than the source", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.w = 4; p.at[0][0] = 0 }), "format"},
		{"rectangle of 2^32", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.w = 0 }), "format"},
		{"patch across the frame", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.at[0] = [2]int32{3, 0} }), "format"},
		{"negative x", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.at = [][2]int32{{1, 1}, {-1, 1}} }), "format"},
		{"negative y", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.at = [][2]int32{{1, 1}, {1, -1}} }), "format"},
		{"blend mode 8", h, source(1, sized(3, 3, nil)), nil, with(func(p *testPatch) { p.blendings[1].mode = numPatchModes }), "format"},
		{"alpha of the depth channel", two, source(1, sized(3, 3, nil)), nil, patchValues(2, testPatch{slot: 1, w: 2, h: 2, at: [][2]int32{{0, 0}}, blendings: each(3, patchBlending{mode: patchBlendAbove, alpha: 1})}), "nil"},
		{"alpha of extra channel 2", two, source(1, sized(3, 3, nil)), nil, patchValues(2, testPatch{slot: 1, w: 2, h: 2, at: [][2]int32{{0, 0}}, blendings: each(3, patchBlending{mode: patchBlendAbove, alpha: 2})}), "format"},
		{"more rectangles than 1024 and a quarter of the pixels", h, source(1, sized(3, 3, nil)), nil, []uint32{1024 + 3 + 1}, "format"},
		{"more patches of a rectangle than allowed", h, source(1, sized(3, 3, nil)), nil, []uint32{1, 1, 0, 0, 0, 0, 4 * (1024 + 3)}, "format"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first := layer(tt.h, tt.first)
			in, parsed := patchedLayers(t, tt.h, [][]uint32{nil, tt.dict},
				testLayer{first, samples(tt.h, int(first.Width*first.Height))},
				testLayer{layer(tt.h, func(f *FrameHeader) {
					f.Flags = FlagPatches
					if tt.patched != nil {
						tt.patched(f)
					}
				}), samples(tt.h, 12)},
			)
			_, err := Decode(in, parsed, 5)
			if got := errorKind(err); got != tt.want {
				t.Errorf("returned %v, want %s", err, tt.want)
			}
		})
	}

	in, parsed := patchedLayers(t, h, [][]uint32{nil, with(func(*testPatch) {})},
		testLayer{layer(h, source(1, sized(3, 3, nil))), samples(h, 9)},
		testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), samples(h, 12)},
	)
	fr, err := ParseFrame(in, parsed.Len, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	if fr, err = ParseFrame(in, fr.End, parsed, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeModular(in, parsed, fr); err != UnsupportedError("patches") {
		t.Errorf("DecodeModular returned %v, want the UnsupportedError of patches", err)
	}
}

// TestPatchBounds checks the bounds of the number of patches and of what
// they draw, on a frame of 12 × 12 pixels of RGB with alpha and three
// more extra channels, five blendings for each patch: the blendings of
// the patches, bounded by a number that doubles from 1, once for each
// rectangle, as long as the patches exceed it, up to 4 · (1024 + 144 /
// 4) = 4240, which times 5 blendings may be at most 4 · 4240, as libjxl
// bounds it; the blendings of the patches themselves, at most 4 · 4240,
// which that bound may fall behind of, for 3392 patches; and the pixels
// that the patches draw, at most 16 times those of the frame, 2304.
func TestPatchBounds(t *testing.T) {
	extra := ExtraChannelInfo{Type: Depth, BitDepth: defaultBitDepth}
	h := rgba(Dimensions{12, 12}, defaultExtraChannelInfo, extra, extra, extra)
	none := each(5, patchBlending{mode: patchNone})
	// patches returns rectangles of a pixel, of counts patches each, at
	// the top left corner.
	patches := func(counts ...int) []uint32 {
		ps := make([]testPatch, len(counts))
		for i, n := range counts {
			ps[i] = testPatch{slot: 1, w: 1, h: 1, at: make([][2]int32, n), blendings: none}
		}
		return patchValues(4, ps...)
	}
	samples := func(n int) [][]int32 {
		c := make([][]int32, 7)
		for i := range c {
			c[i] = make([]int32, n)
		}
		return c
	}
	decode := func(dict []uint32) error {
		in, parsed := patchedLayers(t, h, [][]uint32{nil, dict},
			testLayer{layer(h, source(1, sized(1, 1, nil))), samples(1)},
			testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), samples(144)},
		)
		_, err := Decode(in, parsed, 5)
		return err
	}
	if err := decode(patches(2304)); err != nil {
		t.Errorf("2304 pixels drawn: %v", err)
	}
	if err := decode(patches(2304, 1)); errorKind(err) != "unsupported" {
		t.Errorf("2305 pixels drawn: returned %v, want an UnsupportedError", err)
	}
	// Each of these rectangles takes the patches past the bound, which
	// doubles to 2048 for the 1025 patches of the last; 1024 patches more
	// double it to 4096, whose 5 blendings exceed 4 · 4240, and 1023 do
	// not.
	counts := []int{1, 1, 1, 1, 1, 4, 8, 16, 32, 64, 128, 256, 512}
	if err := decode(patches(append(counts, 1024)...)); errorKind(err) != "format" {
		t.Errorf("blendings of 2049 patches: returned %v, want a FormatError", err)
	}
	if err := decode(patches(append(counts, 1023)...)); err != nil {
		t.Errorf("blendings of 2048 patches: %v", err)
	}
	// The patches of one rectangle double the bound only once. 3393 of
	// them hold too many blendings, and 3392 do not, but draw too many
	// pixels.
	if err := decode(patches(3393)); errorKind(err) != "unsupported" || !strings.Contains(err.Error(), "blendings") {
		t.Errorf("3393 patches of a rectangle: returned %v, want the UnsupportedError of blendings", err)
	}
	if err := decode(patches(3392)); errorKind(err) != "unsupported" || strings.Contains(err.Error(), "blendings") {
		t.Errorf("3392 patches of a rectangle: returned %v, want the UnsupportedError of the pixels drawn", err)
	}
}

// TestDrawPatchesInPadding draws patches that lie in the padding of a
// VarDCT frame, right of or below its pixels, which readPatches accepts
// and counts no pixels of: they leave the frame as it was.
func TestDrawPatchesInPadding(t *testing.T) {
	const height = 64
	ref := reference{width: 8, height: height, chans: make([][]float32, 3)}
	for c := range ref.preCT {
		ref.preCT[c] = make([]float32, 8*height)
		ref.chans[c] = ref.preCT[c]
	}
	refs := &[4]reference{1: ref}
	p := &patchDictionary{stride: 1, sources: []patchSource{{slot: 1, width: 7, height: height}}}
	for i := range 4 {
		pos := patchPosition{x: 1}
		if i%2 == 1 {
			pos = patchPosition{y: height}
		}
		p.positions = append(p.positions, pos)
		p.blendings = append(p.blendings, patchBlending{mode: patchAdd})
	}
	var color [3]Plane
	for c := range color {
		color[c] = Plane{Width: 1, Height: height, Pix: make([]float32, height)}
		color[c].Pix[0] = 1
	}
	m := &ImageMetadata{}
	p.draw(&color, nil, refs, newBlender(m, 3))
	for c := range color {
		if color[c].Pix[0] != 1 || slices.ContainsFunc(color[c].Pix[1:], func(v float32) bool { return v != 0 }) {
			t.Errorf("channel %d was drawn onto", c)
		}
	}
}

// patchSeeds returns codestreams of frames with patches that FuzzDecode
// starts from: a reference-only frame of 3 × 2 pixels of RGB with alpha,
// and a frame of 5 × 3 drawing patches from it by each mode, at
// positions coded as offsets, and a layered frame drawing them onto a
// frame that it is then blended onto.
func patchSeeds(tb testing.TB) [][]byte {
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
	var out [][]byte
	for m := range numPatchModes {
		dict := patchValues(1, testPatch{slot: 1, x0: 1, w: 2, h: 2, at: [][2]int32{{0, 0}, {3, 1}, {1, 1}}, blendings: each(2, patchBlending{mode: m, clamp: m.usesClamp()})})
		cs, _ := patchedLayers(tb, h, [][]uint32{nil, dict},
			testLayer{layer(h, source(1, sized(3, 2, nil))), samples(6, 1)},
			testLayer{layer(h, func(f *FrameHeader) { f.Flags = FlagPatches }), samples(15, 2)},
		)
		out = append(out, cs)
	}
	dict := patchValues(1, testPatch{slot: 1, w: 3, h: 2, at: [][2]int32{{0, 0}}, blendings: each(2, patchBlending{mode: patchBlendAbove})})
	cs, _ := patchedLayers(tb, h, [][]uint32{nil, nil, dict},
		testLayer{layer(h, source(1, sized(3, 2, nil))), samples(6, 1)},
		testLayer{layer(h, kept(2, nil)), samples(15, 3)},
		testLayer{layer(h, blendedOnto(2, BlendBlend, false, func(f *FrameHeader) {
			f.Flags = FlagPatches
			f.CustomSizeOrOrigin = true
			f.X0, f.Y0, f.Width, f.Height = 1, 1, 4, 2
		})), samples(8, 4)},
	)
	return append(out, cs)
}

// TestPatchesMalformed decodes truncated and corrupted copies of the
// codestreams of patchSeeds, which must return a documented error, or
// decode to an image of the size of their headers, and not panic.
func TestPatchesMalformed(t *testing.T) {
	for i, cs := range patchSeeds(t) {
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
