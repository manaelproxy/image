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
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// encodeHeadersOf returns the headers of an image of the given size,
// colour encoding and bit depth, with the extra channels given, as the
// encoder takes them.
func encodeHeadersOf(width, height uint32, color ColorEncoding, bits uint32, extra ...ExtraChannelInfo) *Headers {
	return &Headers{
		Size: Dimensions{Width: width, Height: height},
		Metadata: ImageMetadata{
			Orientation:   1,
			BitDepth:      BitDepth{BitsPerSample: bits},
			ExtraChannels: extra,
			Color:         color,
			ToneMapping:   defaultToneMapping,
		},
	}
}

// corpusImage returns the headers and channels of corpus image c for the
// encoder: greyscale, or sRGB with alpha if the image is not opaque, in
// 8 bits, or in 16 bits with deep, each sample shifted up and given low
// bits that vary.
func corpusImage(t *testing.T, c imagetest.Case, deep bool) (*Headers, []Channel) {
	t.Helper()
	b := c.Image.Bounds()
	_, gray := c.Image.(*image.Gray)
	alpha := !gray && !imagetest.Opaque(c.Image)
	bits := uint32(8)
	if deep {
		bits = 16
	}
	color := srgb
	if gray {
		color = graySRGB
	}
	var extra []ExtraChannelInfo
	if alpha {
		a := defaultExtraChannelInfo
		a.BitDepth.BitsPerSample = bits
		extra = append(extra, a)
	}
	h := encodeHeadersOf(uint32(b.Dx()), uint32(b.Dy()), color, bits, extra...)
	pix := corpusChannels(t, c.Name, alpha)
	chans := make([]Channel, len(pix))
	for i, p := range pix {
		if deep {
			for j := range p {
				p[j] = p[j]<<8 | int32((j*31+i*17)&0xff)
			}
		}
		chans[i] = Channel{Width: b.Dx(), Height: b.Dy(), Pix: p}
	}
	return h, chans
}

// decodeEncoded parses the codestream that EncodeModular returned at its
// level, checks that it holds a single frame, and decodes its channels
// with DecodeModular.
func decodeEncoded(t testing.TB, codestream []byte, level int) (*Headers, []Channel) {
	t.Helper()
	h, err := ParseHeaders(codestream, level)
	if err != nil {
		t.Fatalf("ParseHeaders: %v", err)
	}
	fr, err := ParseFrame(codestream, h.Len, h, level)
	if err != nil {
		t.Fatalf("ParseFrame: %v", err)
	}
	if fr.End != len(codestream) || !fr.Header.IsLast {
		t.Fatalf("frame ends at %d of %d, last %v", fr.End, len(codestream), fr.Header.IsLast)
	}
	chans, err := DecodeModular(codestream, h, fr)
	if err != nil {
		t.Fatalf("DecodeModular: %v", err)
	}
	return h, chans
}

// checkEncoded compares the channels decoded with those encoded, and
// reports the first sample that differs.
func checkEncoded(t testing.TB, got, want []Channel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d channels, want %d", len(got), len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Width != w.Width || g.Height != w.Height || len(g.Pix) != len(w.Pix) {
			t.Fatalf("channel %d of %d×%d, want %d×%d", i, g.Width, g.Height, w.Width, w.Height)
		}
		for j := range w.Pix {
			if g.Pix[j] != w.Pix[j] {
				t.Fatalf("channel %d: sample %d at (%d, %d), want %d", i, g.Pix[j], j%w.Width, j/w.Width, w.Pix[j])
			}
		}
	}
}

// encodeRoundTrip encodes chans with headers h, checks the level and decodes
// them back, and returns the headers read back.
func encodeRoundTrip(t testing.TB, h *Headers, chans []Channel, wantLevel int) *Headers {
	t.Helper()
	out, level, err := EncodeModular(h, chans)
	if err != nil {
		t.Fatalf("EncodeModular: %v", err)
	}
	if level != wantLevel {
		t.Errorf("level %d, want %d", level, wantLevel)
	}
	parsed, got := decodeEncoded(t, out, level)
	checkEncoded(t, got, chans)
	return parsed
}

func TestEncodeModularCorpus(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx() > 1024 || b.Dy() > 1024 {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			for _, bits := range []int{8, 16} {
				// The 16-bit images check on the smaller images what the
				// larger ones would take as long again to. Under the race
				// detector, the encoder takes ten times as long, and only
				// the 8-bit images of at most 128 × 128 are encoded.
				large := b.Dx()*b.Dy() > 256*256
				if bits == 16 && (large || raceEnabled) || raceEnabled && b.Dx()*b.Dy() > 128*128 {
					continue
				}
				t.Run(fmt.Sprint(bits), func(t *testing.T) {
					h, chans := corpusImage(t, c, bits == 16)
					level := 5
					if bits == 16 {
						level = 10
					}
					parsed := encodeRoundTrip(t, h, chans, level)
					if parsed.Metadata.Modular16BitBuffers != (bits == 8) {
						t.Errorf("Modular16BitBuffers %v", parsed.Metadata.Modular16BitBuffers)
					}
				})
			}
		})
	}
}

// rampChannels returns channels of the given sizes of samples of the
// given bits, a ramp with a random sample in four, so that each tree has
// both something to predict and something to code.
func rampChannels(rng *rand.Rand, bits uint32, sizes ...image.Point) []Channel {
	chans := make([]Channel, len(sizes))
	top := int32(1)<<bits - 1
	for i, s := range sizes {
		c := Channel{Width: s.X, Height: s.Y, Pix: make([]int32, s.X*s.Y)}
		for j := range c.Pix {
			x, y := j%s.X, j/s.X
			v := int32(x*7+y*3+i*11) & top
			if rng.IntN(4) == 0 {
				v = rng.Int32N(top + 1)
			}
			c.Pix[j] = v
		}
		chans[i] = c
	}
	return chans
}

// TestFixedTrees checks that each fixed tree is one that the decoder
// accepts, and that the stream written with it decodes to the channels,
// for up to two channels more than have leaves of their own, any of them
// marked as index channels, and every bit depth that the encoder writes.
func TestFixedTrees(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for n := 1; n <= fixedTreeChannels+2; n++ {
		for bits := uint32(1); bits <= maxEncodedBits; bits++ {
			sizes := make([]image.Point, n)
			index := make([]bool, n)
			for i := range sizes {
				sizes[i] = image.Pt(1+rng.IntN(40), 1+rng.IntN(20))
				// Most channels are of one size, so that they are each
				// other's references.
				if i > 0 && rng.IntN(3) != 0 {
					sizes[i] = sizes[i-1]
				}
				index[i] = rng.IntN(4) == 0
			}
			chans := rampChannels(rng, bits, sizes...)
			p := &transformed{bits: bits, chans: chans, index: index}
			for k, tree := range fixedTrees(channelRoles(chans, index), bits) {
				t.Run(fmt.Sprintf("%d-channels/%d-bits/tree-%d", n, bits, k), func(t *testing.T) {
					if !validTree(newBitReader(nil), tree) {
						t.Fatal("tree refused")
					}
					w := p.write(tree)
					got := make([]Channel, n)
					for i, c := range chans {
						got[i] = Channel{Width: c.Width, Height: c.Height}
					}
					r := newBitReader(w.b)
					decodeModular(r, newModularImage(got, int(bits)), 0, ungrouped, nil, nil)
					if r.err != nil {
						t.Fatal(r.err)
					}
					checkEncoded(t, got, chans)
				})
			}
		}
	}
}

// channelLeaf returns the node that channel c reaches in tree by the
// decisions on the index of the channel alone.
func channelLeaf(tree []maNode, c int32) *maNode {
	n := &tree[0]
	for n.property == channelProp {
		if c > n.split {
			n = &tree[n.left]
		} else {
			n = &tree[n.right]
		}
	}
	return n
}

// TestFixedTreeLeaves checks the number of fixed trees, that each leaf
// has a multiplier of 1 and no offset, which the residuals that the
// encoder computes assume, and that an index channel reaches a leaf by
// the index of the channel alone, which tests no property of the
// samples.
func TestFixedTreeLeaves(t *testing.T) {
	cases := []struct {
		name  string
		roles []channelRole
		trees int
	}{
		{"one", []channelRole{roleFirst}, 3},
		{"index", []channelRole{roleIndex}, 3},
		{"rgb", []channelRole{roleFirst, roleFollow, roleFollow}, 6},
		{"subsampled", []channelRole{roleFirst, roleFirst}, 3},
		{"palette", []channelRole{roleFirst, roleIndex}, 3},
		{"palette-alpha", []channelRole{roleFirst, roleIndex, roleFollow}, 6},
		{"channel-palettes", []channelRole{roleFirst, roleFirst, roleIndex, roleFollow, roleIndex, roleIndex, roleFollow, roleFollow}, 6},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			trees := fixedTrees(c.roles, 16)
			if len(trees) != c.trees {
				t.Errorf("%d trees, want %d", len(trees), c.trees)
			}
			for _, tree := range trees {
				for _, nd := range tree {
					if nd.property < 0 && (nd.multiplier != 1 || nd.offset != 0) {
						t.Fatalf("leaf %+v", nd)
					}
				}
				for i, r := range c.roles {
					if leaf := channelLeaf(tree, int32(i)); r == roleIndex && leaf.property >= 0 {
						t.Fatalf("index channel %d reaches a decision on property %d", i, leaf.property)
					}
				}
			}
		})
	}
}

func TestEncodeModularHeaders(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	icc := make([]byte, 300)
	for i := range icc {
		icc[i] = byte(rng.Uint32())
	}
	iccColor := ColorEncoding{WantICC: true, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}
	alpha16 := defaultExtraChannelInfo
	alpha16.BitDepth.BitsPerSample = 16
	depth := ExtraChannelInfo{Type: Depth, BitDepth: BitDepth{BitsPerSample: 10}, DimShift: 1, Name: "depth", CFAChannel: 1}
	spot := ExtraChannelInfo{Type: SpotColor, BitDepth: BitDepth{BitsPerSample: 8}, DimShift: 3, Name: "spot", SpotColor: [4]float32{0.5, 0.25, 1, 0.75}, CFAChannel: 1}
	black := ExtraChannelInfo{Type: Black, BitDepth: BitDepth{BitsPerSample: 8}, CFAChannel: 1}
	cases := []struct {
		name  string
		h     *Headers
		level int
		// buffers is Modular16BitBuffers as the encoder sets it.
		buffers bool
	}{
		{"gray-1bit", encodeHeadersOf(9, 7, graySRGB, 1), 5, true},
		{"rgb-12bit", encodeHeadersOf(30, 2, srgb, 12), 5, true},
		{"rgb-13bit", encodeHeadersOf(3, 30, srgb, 13), 10, false},
		{"alpha-16bit", encodeHeadersOf(5, 5, srgb, 8, alpha16), 10, false},
		{"icc", func() *Headers {
			h := encodeHeadersOf(17, 13, iccColor, 8)
			h.ICC = icc
			return h
		}(), 5, true},
		{"orientation-intrinsic", func() *Headers {
			h := encodeHeadersOf(17, 13, srgb, 8)
			h.Metadata.Orientation = 6
			h.Metadata.IntrinsicSize = &Dimensions{Width: 34, Height: 26}
			return h
		}(), 5, true},
		{"tone-mapping", func() *Headers {
			h := encodeHeadersOf(4, 4, srgb, 8)
			h.Metadata.ToneMapping = ToneMapping{IntensityTarget: 1000, MinNits: 0.5, LinearBelow: 0.25}
			return h
		}(), 5, true},
		{"extra-channels", encodeHeadersOf(21, 11, srgb, 8, defaultExtraChannelInfo, depth, spot), 5, true},
		{"black", encodeHeadersOf(4, 3, srgb, 8, black), 10, true},
		{"five-extra-channels", encodeHeadersOf(3, 3, graySRGB, 8, depth, depth, depth, depth, depth), 10, true},
		{"largest-group", encodeHeadersOf(1024, 3, graySRGB, 8), 5, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := &c.h.Metadata
			numColor := 3
			if m.Color.ColorSpace == Gray {
				numColor = 1
			}
			sizes := make([]image.Point, numColor+len(m.ExtraChannels))
			bits := m.BitDepth.BitsPerSample
			for i := range sizes {
				shift := uint32(0)
				if i >= numColor {
					e := &m.ExtraChannels[i-numColor]
					shift = e.DimShift
					bits = min(bits, e.BitDepth.BitsPerSample)
				}
				sizes[i] = image.Pt(int(divCeil(uint64(c.h.Size.Width), 1<<shift)), int(divCeil(uint64(c.h.Size.Height), 1<<shift)))
			}
			parsed := encodeRoundTrip(t, c.h, rampChannels(rng, bits, sizes...), c.level)
			want := *c.h
			want.Metadata.Modular16BitBuffers = c.buffers
			if !sameHeaders(parsed, &want) {
				t.Errorf("headers read back as %+v, want %+v", parsed, &want)
			}
		})
	}
}

// TestEncodeModularDecode decodes an encoded image to its samples with
// Decode.
func TestEncodeModularDecode(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	h := encodeHeadersOf(19, 7, srgb, 8, defaultExtraChannelInfo)
	sz := image.Pt(19, 7)
	chans := rampChannels(rng, 8, sz, sz, sz, sz)
	out, level, err := EncodeModular(h, chans)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseHeaders(out, level)
	if err != nil {
		t.Fatal(err)
	}
	img, err := Decode(out, parsed, level)
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range chans {
		for j, v := range c.Pix {
			if got := img.Channels[i].Int[j]; int32(got) != v {
				t.Fatalf("channel %d: sample %d at %d, want %d", i, got, j, v)
			}
		}
	}
}

func TestEncodeModularErrors(t *testing.T) {
	rgb := func() (*Headers, []Channel) {
		h := encodeHeadersOf(4, 3, srgb, 8)
		sz := image.Pt(4, 3)
		return h, rampChannels(rand.New(rand.NewPCG(7, 8)), 8, sz, sz, sz)
	}
	// withExtra adds the extra channel e and a channel of samples for it.
	withExtra := func(e ExtraChannelInfo) func(h *Headers, c []Channel) []Channel {
		return func(h *Headers, c []Channel) []Channel {
			h.Metadata.ExtraChannels = []ExtraChannelInfo{e}
			return append(c, c[0])
		}
	}
	alpha17 := defaultExtraChannelInfo
	alpha17.BitDepth.BitsPerSample = 17
	longName := defaultExtraChannelInfo
	longName.Name = string(make([]byte, 1072))
	shifted := defaultExtraChannelInfo
	shifted.DimShift = 9
	spot := defaultExtraChannelInfo
	spot.Type = SpotColor
	spot.SpotColor[0] = 0.1
	cases := []struct {
		name        string
		change      func(h *Headers, chans []Channel) []Channel
		unsupported bool
	}{
		{"xyb", func(h *Headers, c []Channel) []Channel { h.Metadata.XYBEncoded = true; return c }, true},
		{"xyb-color", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.ColorSpace = XYB; return c }, true},
		{"float", func(h *Headers, c []Channel) []Channel {
			h.Metadata.BitDepth = BitDepth{FloatingPoint: true, BitsPerSample: 16, ExponentBits: 5}
			return c
		}, true},
		{"17-bit", func(h *Headers, c []Channel) []Channel { h.Metadata.BitDepth.BitsPerSample = 17; return c }, true},
		{"0-bit", func(h *Headers, c []Channel) []Channel { h.Metadata.BitDepth.BitsPerSample = 0; return c }, true},
		{"17-bit-alpha", withExtra(alpha17), true},
		{"preview", func(h *Headers, c []Channel) []Channel {
			h.Metadata.Preview = &Dimensions{Width: 1, Height: 1}
			return c
		}, true},
		{"animation", func(h *Headers, c []Channel) []Channel { h.Metadata.Animation = &AnimationHeader{}; return c }, true},
		{"extensions", func(h *Headers, c []Channel) []Channel { h.Metadata.Extensions = 1; return c }, true},
		{"several-groups", func(h *Headers, c []Channel) []Channel {
			h.Size.Width = 1025
			for i := range c {
				c[i] = Channel{Width: 1025, Height: 3, Pix: make([]int32, 1025*3)}
			}
			return c
		}, true},
		{"opsin", func(h *Headers, c []Channel) []Channel { h.Transform.OpsinInverse = &OpsinInverseMatrix{}; return c }, false},
		{"empty", func(h *Headers, c []Channel) []Channel { h.Size.Width = 0; return c }, false},
		{"orientation", func(h *Headers, c []Channel) []Channel { h.Metadata.Orientation = 0; return c }, false},
		{"intrinsic-size", func(h *Headers, c []Channel) []Channel { h.Metadata.IntrinsicSize = &Dimensions{}; return c }, false},
		{"enum", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.TransferFunction = 100; return c }, false},
		{"gamma", func(h *Headers, c []Channel) []Channel {
			h.Metadata.Color.HaveGamma = true
			h.Metadata.Color.Gamma = 1 << 24
			return c
		}, false},
		{"chromaticity", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.Red.X = 1 << 23; return c }, false},
		{"no-icc", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.WantICC = true; return c }, false},
		{"icc-unwanted", func(h *Headers, c []Channel) []Channel { h.ICC = []byte{1}; return c }, false},
		{"tone-mapping", func(h *Headers, c []Channel) []Channel { h.Metadata.ToneMapping.IntensityTarget = 0.1; return c }, false},
		{"tone-mapping-invalid", func(h *Headers, c []Channel) []Channel { h.Metadata.ToneMapping.IntensityTarget = -1; return c }, false},
		{"upsampling-weights", func(h *Headers, c []Channel) []Channel { h.Transform.Upsampling2 = []float32{0.1}; return c }, false},
		{"not-default", func(h *Headers, c []Channel) []Channel { h.Metadata.Color.Gamma = 5; return c }, false},
		{"extra-name", withExtra(longName), false},
		{"extra-shift", withExtra(shifted), false},
		{"spot-color", withExtra(spot), false},
		{"too-many-extra-channels", func(h *Headers, c []Channel) []Channel {
			// One more than the U32 of their number codes, and each
			// valid.
			h.Metadata.ExtraChannels = make([]ExtraChannelInfo, 4097)
			for i := range h.Metadata.ExtraChannels {
				h.Metadata.ExtraChannels[i] = defaultExtraChannelInfo
				c = append(c, c[0])
			}
			return c
		}, false},
		{"257-extra-channels", func(h *Headers, c []Channel) []Channel {
			h.Metadata.ExtraChannels = make([]ExtraChannelInfo, 257)
			for i := range h.Metadata.ExtraChannels {
				h.Metadata.ExtraChannels[i] = defaultExtraChannelInfo
				c = append(c, c[0])
			}
			return c
		}, false},
		{"missing-channel", func(h *Headers, c []Channel) []Channel { return c[:2] }, false},
		{"extra-channel", func(h *Headers, c []Channel) []Channel { return append(c, c[0]) }, false},
		{"width", func(h *Headers, c []Channel) []Channel { c[1].Width = 3; return c }, false},
		{"samples", func(h *Headers, c []Channel) []Channel { c[2].Pix = c[2].Pix[1:]; return c }, false},
		{"negative", func(h *Headers, c []Channel) []Channel { c[0].Pix[5] = -1; return c }, false},
		{"too-large", func(h *Headers, c []Channel) []Channel { c[1].Pix[0] = 256; return c }, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h, chans := rgb()
			chans = c.change(h, chans)
			out, _, err := EncodeModular(h, chans)
			if err == nil {
				t.Fatalf("no error, %d bytes", len(out))
			}
			var u UnsupportedError
			if errors.As(err, &u) != c.unsupported {
				t.Errorf("error %v, want unsupported %v", err, c.unsupported)
			}
		})
	}
}

// TestEncodeModularLeavesArguments checks that the encoder changes
// neither the headers nor the channels that it is given.
func TestEncodeModularLeavesArguments(t *testing.T) {
	h := encodeHeadersOf(6, 6, srgb, 8)
	h.Len = 99
	sz := image.Pt(6, 6)
	chans := rampChannels(rand.New(rand.NewPCG(9, 9)), 8, sz, sz, sz)
	before := *h
	pix := append([]int32(nil), chans[0].Pix...)
	if _, _, err := EncodeModular(h, chans); err != nil {
		t.Fatal(err)
	}
	if h.Len != 99 || h.Metadata.Modular16BitBuffers || !sameHeaders(h, &before) {
		t.Errorf("headers changed to %+v", h)
	}
	for i, v := range pix {
		if chans[0].Pix[i] != v {
			t.Fatal("channel changed")
		}
	}
}
