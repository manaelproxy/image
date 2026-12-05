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
	"math"
	"slices"
	"testing"
)

// spotChannel returns the info of an 8-bit spot colour channel of colour
// and solidity col.
func spotChannel(col [4]float32) ExtraChannelInfo {
	return ExtraChannelInfo{Type: SpotColor, BitDepth: defaultBitDepth, SpotColor: col, CFAChannel: 1}
}

// TestRenderSpot renders spot colour channels into colour channels and
// compares each sample with the mix worked out in float64, which float32
// may differ from by its rounding: the samples of the spot channel times
// the solidity, not clamped, weighting the colour of the channel against
// the colour sample, which is not clamped either.
func TestRenderSpot(t *testing.T) {
	color := [][]float32{{0, 0.5, 1, -0.5, 2}, {1, 0.25, 0, 0.75, 0.5}, {0.5, 0.5, 0.5, 0.5, 0.5}}
	spot := []float32{0, 0.5, 1, 0.25, 1.5}
	col := [4]float32{0.25, 1, -1, 0.5}
	want := make([][]float64, len(color))
	for c, pix := range color {
		for i, v := range pix {
			m := float64(col[3]) * float64(spot[i])
			want[c] = append(want[c], m*float64(col[c])+(1-m)*float64(v))
		}
	}
	renderSpot(color, spot, &col)
	for c := range color {
		for i, v := range color[c] {
			if d := math.Abs(float64(v) - want[c][i]); d > 1e-6 {
				t.Errorf("channel %d, sample %d: %v, want %v", c, i, v, want[c][i])
			}
		}
	}

	// A greyscale image mixes in the first component of the colour.
	grey := [][]float32{{0.5}}
	renderSpot(grey, []float32{1}, &[4]float32{0.25, 1, 1, 1})
	if grey[0][0] != 0.25 {
		t.Errorf("grey rendered to %v, want 0.25", grey[0][0])
	}
}

// TestDecodeSpotColor decodes images of 2 × 1 pixels of 8 bits whose
// first pixel is 100, 50, 20, or 100 for greyscale, and whose spot colour
// channels are 51, a fifth, in the first pixel and 0 in the second. Decode
// must render each spot colour channel into the colour channels, in the
// order of the image metadata, leaving the second pixel as it is, and
// return the spot colour channels as they are coded. The samples are
// worked out from m · colour + (1 − m) · sample, where m is the spot
// sample times the solidity: with a red of 1 and a blue of 0.25 at
// solidity 1, 0.2 · 255 + 0.8 · 100 = 131, 0.8 · 50 = 40 and 0.2 · 63.75
// + 0.8 · 20 = 28.75.
func TestDecodeSpotColor(t *testing.T) {
	for _, tt := range []struct {
		name  string
		gray  bool
		spots [][4]float32
		// samples are those of each spot channel, the first pixel and
		// then the second.
		samples [][]int32
		want    []uint16
	}{
		{"one", false, [][4]float32{{1, 0, 0.25, 1}}, [][]int32{{51, 0}}, []uint16{131, 40, 29}},
		{"solidity", false, [][4]float32{{1, 0, 0.5, 2}}, [][]int32{{51, 0}}, []uint16{162, 30, 63}},
		{"solidity-zero", false, [][4]float32{{1, 1, 1, 0}}, [][]int32{{255, 0}}, []uint16{100, 50, 20}},
		{"out-of-range", false, [][4]float32{{2, -1, 0, 1}}, [][]int32{{255, 0}}, []uint16{255, 0, 0}},
		// The second channel covers the first in full.
		{"two", false, [][4]float32{{1, 0, 0.25, 1}, {0, 1, 0, 1}}, [][]int32{{51, 0}, {255, 0}}, []uint16{0, 255, 0}},
		// The first channel colours over what the second leaves.
		{"two-partial", false, [][4]float32{{0, 1, 0, 1}, {1, 0, 0.25, 1}}, [][]int32{{255, 0}, {51, 0}}, []uint16{51, 204, 13}},
		{"gray", true, [][4]float32{{0.625, 0, 0, 1}}, [][]int32{{255, 0}}, []uint16{159}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var extra []ExtraChannelInfo
			for _, col := range tt.spots {
				extra = append(extra, spotChannel(col))
			}
			h := rgba(Dimensions{2, 1}, extra...)
			chans := [][]int32{{100, 100}, {50, 50}, {20, 20}}
			first := []uint16{100, 50, 20}
			if tt.gray {
				h.Metadata.Color.ColorSpace = Gray
				chans, first = chans[:1], first[:1]
			}
			img, err := decodeLayers(t, h, testLayer{layer(h, nil), append(chans, tt.samples...)})
			if err != nil {
				t.Fatal(err)
			}
			got := pixels(img)
			want := slices.Clone(tt.want)
			second := slices.Clone(first)
			for _, s := range tt.samples {
				want = append(want, uint16(s[0]))
				second = append(second, uint16(s[1]))
			}
			if !slices.Equal(got[0], want) || !slices.Equal(got[1], second) {
				t.Errorf("decoded to %v, want %v", got, [][]uint16{want, second})
			}
		})
	}
}

// TestDecodeSpotColorLayers composites frames of 2 × 1 pixels of 8-bit
// RGB with a spot colour channel of red at solidity 1, which must be
// rendered once into the canvas that the last frame leaves, after it is
// composited, and not into what the reference slots keep. A frame kept
// in a slot leaves its spot channel there, onto which a later frame
// blends; a cropped frame covers part of the canvas with its own; and an
// animation that keeps a frame shown, blended or not, and adds zeros to
// it in the next frame returns the same frame twice.
func TestDecodeSpotColorLayers(t *testing.T) {
	h := rgba(Dimensions{2, 1}, spotChannel([4]float32{1, 0, 0, 1}))
	px := func(r, s int32) [][]int32 { return [][]int32{{r, r}, {0, 0}, {0, 0}, {s, s}} }
	add := func(slot uint32, set func(*FrameHeader)) func(*FrameHeader) {
		return blendedOnto(slot, BlendAdd, false, set)
	}
	// 0.2 · 255 + 0.8 · 100 = 131, and 0.4 · 255 + 0.6 · 100 = 162.
	t.Run("blended", func(t *testing.T) {
		img, err := decodeLayers(t, h,
			testLayer{layer(h, kept(1, nil)), px(100, 51)},
			testLayer{layer(h, add(1, func(f *FrameHeader) {
				f.CustomSizeOrOrigin = true
				f.X0, f.Width, f.Height = 1, 1, 1
			})), [][]int32{{0}, {0}, {0}, {51}}},
		)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := pixels(img), [][]uint16{{131, 0, 0, 51}, {162, 0, 0, 102}}; !slices.EqualFunc(got, want, slices.Equal) {
			t.Errorf("composited to %v, want %v", got, want)
		}
	})

	anim := *h
	anim.Metadata.Animation = &AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1}
	for _, tt := range []struct {
		name string
		set  func(*FrameHeader)
	}{
		{"kept", nil},
		{"kept-blended", add(0, nil)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeAnimation(t, &anim,
				testLayer{layer(&anim, animationFrame(5, false, kept(1, tt.set))), px(100, 51)},
				testLayer{layer(&anim, animationFrame(7, true, add(1, nil))), px(0, 0)},
			)
			if err != nil {
				t.Fatal(err)
			}
			want := [][]uint16{{131, 0, 0, 51}, {131, 0, 0, 51}}
			if len(got) != 2 || !slices.EqualFunc(got[0].pixels, want, slices.Equal) || !slices.EqualFunc(got[1].pixels, want, slices.Equal) {
				t.Errorf("decoded to %v, want two frames of %v", got, want)
			}
		})
	}
}

// spotSeeds returns the codestreams of images of 2 × 1 pixels of RGB with
// alpha and two spot colour channels that FuzzDecode starts from: a frame
// that replaces the canvas, and a frame kept in a slot onto which a
// cropped frame is blended.
func spotSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo, spotChannel([4]float32{1, 0, 0.25, 1}), spotChannel([4]float32{0, 1, 0, 0.5}))
	px := [][]int32{{100, 200}, {50, 0}, {20, 255}, {255, 128}, {51, 0}, {255, 51}}
	one, _ := layers(tb, h, testLayer{layer(h, nil), px})
	cropped := layer(h, blendedOnto(1, BlendBlend, false, func(f *FrameHeader) {
		f.CustomSizeOrOrigin = true
		f.X0, f.Width, f.Height = 1, 1, 1
	}))
	two, _ := layers(tb, h,
		testLayer{layer(h, kept(1, nil)), px},
		testLayer{cropped, [][]int32{{9}, {8}, {7}, {128}, {255}, {0}}},
	)
	return [][]byte{one, two}
}
