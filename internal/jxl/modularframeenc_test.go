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
	"image"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// imageChannels returns the headers and channels of an image of the
// given size, colour encoding and bit depth, with the extra channels
// given, of the samples of rampChannels.
func imageChannels(rng *rand.Rand, width, height int, color ColorEncoding, bits uint32, extra ...ExtraChannelInfo) (*Headers, []Channel) {
	h := encodeHeadersOf(uint32(width), uint32(height), color, bits, extra...)
	m := &h.Metadata
	sizes := make([]image.Point, numColorChannels(m), numColorChannels(m)+len(extra))
	for i := range sizes {
		sizes[i] = image.Pt(width, height)
	}
	for _, e := range extra {
		s := 1 << e.DimShift
		sizes = append(sizes, image.Pt((width+s-1)/s, (height+s-1)/s))
	}
	return h, rampChannels(rng, bits, sizes...)
}

// encodedFrame parses the frame of a codestream that the encoder wrote
// at the given level.
func encodedFrame(t *testing.T, codestream []byte, level int) *Frame {
	t.Helper()
	h, err := ParseHeaders(codestream, level)
	if err != nil {
		t.Fatal(err)
	}
	fr, err := ParseFrame(codestream, h.Len, h, level)
	if err != nil {
		t.Fatal(err)
	}
	return fr
}

// TestEncodeModularGroups encodes images of odd dimensions that span
// several groups, in groups of each size, and several LF groups in the
// smallest, with extra channels subsampled so that the LF groups code
// one, and decodes them back.
func TestEncodeModularGroups(t *testing.T) {
	alpha := defaultExtraChannelInfo
	depth := ExtraChannelInfo{Type: Depth, BitDepth: BitDepth{BitsPerSample: 8}, DimShift: 1, CFAChannel: 1}
	spot := ExtraChannelInfo{Type: SpotColor, BitDepth: BitDepth{BitsPerSample: 8}, DimShift: 3, SpotColor: [4]float32{0.5, 0.25, 1, 0.75}, CFAChannel: 1}
	cases := []struct {
		shift         int
		width, height int
		color         ColorEncoding
		bits          uint32
		extra         []ExtraChannelInfo
		// groups and lfGroups are the numbers of groups and LF groups.
		groups, lfGroups int
	}{
		{0, 1037, 141, graySRGB, 8, []ExtraChannelInfo{spot}, 18, 2},
		{0, 131, 1029, srgb, 8, []ExtraChannelInfo{alpha, spot}, 18, 2},
		{1, 300, 517, srgb, 8, []ExtraChannelInfo{depth}, 6, 1},
		{2, 1027, 9, srgb, 12, []ExtraChannelInfo{alpha}, 3, 1},
		{3, 1029, 37, srgb, 16, nil, 2, 1},
		{3, 3, 2049, graySRGB, 1, []ExtraChannelInfo{depth, spot}, 3, 1},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d/%d×%d", c.shift, c.width, c.height), func(t *testing.T) {
			t.Parallel()
			if raceEnabled && c.width*c.height > 60000 {
				t.Skip("too slow under the race detector")
			}
			rng := rand.New(rand.NewPCG(uint64(c.width), uint64(c.height)))
			for i := range c.extra {
				c.extra[i].BitDepth.BitsPerSample = c.bits
			}
			h, chans := imageChannels(rng, c.width, c.height, c.color, c.bits, c.extra...)
			out, level, err := encodeModular(h, chans, encodeOptions{groupShift: c.shift})
			if err != nil {
				t.Fatal(err)
			}
			fr := encodedFrame(t, out, level)
			d := &fr.Dimensions
			if d.GroupDim != 128<<c.shift || int(d.NumGroups()) != c.groups || int(d.NumLFGroups()) != c.lfGroups {
				t.Errorf("groups of %d, %d groups and %d LF groups, want %d, %d and %d",
					d.GroupDim, d.NumGroups(), d.NumLFGroups(), 128<<c.shift, c.groups, c.lfGroups)
			}
			_, got := decodeEncoded(t, out, level)
			checkEncoded(t, got, chans)
		})
	}
}

// TestEncodeModularGroupSize checks that an image that a group of 128 ×
// 128 holds is encoded in a single section, and a larger one in groups
// of 256 × 256, a single one if it holds the image.
func TestEncodeModularGroupSize(t *testing.T) {
	cases := []struct {
		width, height int
		groupDim      uint32
		sections      int
	}{
		{1, 1, 128, 1},
		{128, 128, 128, 1},
		{129, 3, 256, 1},
		{256, 256, 256, 1},
		{257, 3, 256, 2 + 1 + 2},
		{3, 1024, 256, 2 + 1 + 4},
		{2049, 3, 256, 2 + 2 + 9},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d×%d", c.width, c.height), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1, uint64(c.width)))
			h, chans := imageChannels(rng, c.width, c.height, graySRGB, 8)
			out, level, err := EncodeModular(h, chans, nil)
			if err != nil {
				t.Fatal(err)
			}
			fr := encodedFrame(t, out, level)
			if fr.Dimensions.GroupDim != c.groupDim || len(fr.Sections) != c.sections {
				t.Errorf("groups of %d in %d sections, want %d in %d", fr.Dimensions.GroupDim, len(fr.Sections), c.groupDim, c.sections)
			}
			_, got := decodeEncoded(t, out, level)
			checkEncoded(t, got, chans)
		})
	}
}

// TestEncodeModularBeyondLevel5 checks that the encoder refuses an image
// beyond the size that level 5 allows, before it reads the channels.
func TestEncodeModularBeyondLevel5(t *testing.T) {
	for _, size := range []Dimensions{{1<<18 + 1, 1}, {1, 1<<18 + 1}, {1 << 15, 1<<13 + 1}} {
		h := encodeHeadersOf(size.Width, size.Height, graySRGB, 8)
		if _, _, err := EncodeModular(h, nil, nil); err != errBeyondLevel5 {
			t.Errorf("%d×%d: error %v, want %v", size.Width, size.Height, err, errBeyondLevel5)
		}
	}
}

// usesGlobalTree reports whether the frame of a codestream that the
// encoder wrote at the given level has a global tree.
func usesGlobalTree(t *testing.T, codestream []byte, level int) bool {
	t.Helper()
	fr := encodedFrame(t, codestream, level)
	r := newBitReader(codestream[fr.LFGlobal().Start:fr.LFGlobal().End])
	r.bool() // the default LF dequantisation factors
	return r.bool()
}

// TestEncodeModularGlobalTree checks that the encoder gives a frame a
// global tree when its sections are smaller with it, and that the
// streams that use it decode, whatever the transforms of the others.
func TestEncodeModularGlobalTree(t *testing.T) {
	t.Run("chosen", func(t *testing.T) {
		// The greyscale photograph is smaller in groups of 128 with a
		// global tree.
		corpus := imagetest.Corpus()
		i := slices.IndexFunc(corpus, func(c imagetest.Case) bool { return c.Name == "photo-gray" })
		h, chans := corpusImage(t, corpus[i], false)
		out, level, err := encodeModular(h, chans, encodeOptions{groupShift: 0})
		if err != nil {
			t.Fatal(err)
		}
		if !usesGlobalTree(t, out, level) {
			t.Error("no global tree")
		}
		_, got := decodeEncoded(t, out, level)
		checkEncoded(t, got, chans)
	})

	// fewColors gives the samples right of column 200 of the colour
	// channels one of three colours, so that the groups there take
	// palettes and the others do not.
	fewColors := func(rng *rand.Rand, chans []Channel) []Channel {
		colors := [3][3]int32{{0, 0, 0}, {255, 128, 0}, {17, 200, 255}}
		w := chans[0].Width
		for j := range chans[0].Pix {
			if j%w > 200 {
				k := rng.IntN(3)
				for c := range 3 {
					chans[c].Pix[j] = colors[k][c]
				}
			}
		}
		return chans
	}
	cases := []struct {
		name   string
		width  int
		height int
		bits   uint32
		extra  []ExtraChannelInfo
		change func(*rand.Rand, []Channel) []Channel
	}{
		{"rgb", 300, 140, 8, nil, nil},
		{"rgba-16bit", 140, 130, 16, []ExtraChannelInfo{defaultExtraChannelInfo}, nil},
		{"palettes", 400, 150, 8, []ExtraChannelInfo{defaultExtraChannelInfo}, fewColors},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if raceEnabled {
				t.Skip("too slow under the race detector")
			}
			rng := rand.New(rand.NewPCG(uint64(c.width), uint64(c.height)))
			for i := range c.extra {
				c.extra[i].BitDepth.BitsPerSample = c.bits
			}
			h, chans := imageChannels(rng, c.width, c.height, srgb, c.bits, c.extra...)
			if c.change != nil {
				chans = c.change(rng, chans)
			}
			out, level, err := encodeModular(h, chans, encodeOptions{groupShift: 0, preferGlobal: true})
			if err != nil {
				t.Fatal(err)
			}
			if !usesGlobalTree(t, out, level) {
				t.Error("no global tree")
			}
			_, got := decodeEncoded(t, out, level)
			checkEncoded(t, got, chans)
		})
	}
}

// TestEncodeModularOptions checks that EncodeModular writes groups of the
// size that its options give, and refuses another size.
func TestEncodeModularOptions(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	h, chans := imageChannels(rng, 600, 5, graySRGB, 8)
	out, level, err := EncodeModular(h, chans, &ModularOptions{GroupDim: 512})
	if err != nil {
		t.Fatal(err)
	}
	if fr := encodedFrame(t, out, level); fr.Dimensions.GroupDim != 512 || len(fr.Sections) != 2+1+2 {
		t.Errorf("groups of %d in %d sections, want 512 in 5", fr.Dimensions.GroupDim, len(fr.Sections))
	}
	for _, dim := range []int{-1, 64, 300, 2048} {
		if _, _, err := EncodeModular(h, chans, &ModularOptions{GroupDim: dim}); err == nil {
			t.Errorf("groups of %d encoded", dim)
		}
	}
}
