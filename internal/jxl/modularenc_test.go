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
	"image"
	"math/rand/v2"
	"slices"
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
	pix := imageSamples(c.Image, alpha)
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
	out, level, err := EncodeModular(h, chans, nil)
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

// TestResidualCache checks that the residuals that a residualCache gives
// for each fixed tree are those that residualSymbols predicts, across
// the candidates of a stream that chooseStream plans with one cache: no
// transform and each RCT, the palettes of the values of the channels of
// an RCT in turn, and the palette of the colours, on images in colour with an extra channel of
// the same size or subsampled. It checks too that the cache predicts the
// residuals of fewer channels than the trees give it.
func TestResidualCache(t *testing.T) {
	for _, layout := range []string{"rgba", "rgb-subsampled"} {
		t.Run(layout, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(3, uint64(len(layout))))
			chans := fewValueChannels(rng, 4, 23, 17, []int32{0, 255, 85, 127, 51, 200})
			if layout == "rgb-subsampled" {
				chans[3] = fewValueChannels(rng, 1, 12, 9, []int32{0, 255, 85})[0]
				chans[3].HShift, chans[3].VShift = 1, 1
			}
			// Noise on the first channel, so that it takes no palette and
			// its errors spread over the contexts.
			for i := range chans[0].Pix {
				chans[0].Pix[i] = rng.Int32N(256)
			}
			base := &transformed{bits: 8, stream: 2, chans: chans, index: make([]bool, len(chans))}
			cands := []*transformed{base}
			for _, k := range rctTypes {
				cands = append(cands, base.withRCT(k))
			}
			// The palettes of the values of the channels in turn, on top
			// of those before them.
			p := cands[1]
			for j := range p.chans {
				if next := p.withChannelPalette(j + p.nbMeta); next != nil {
					cands = append(cands, next)
					p = next
				}
			}
			if p := base.withColorPalette(); p != nil {
				cands = append(cands, p)
			}
			if len(cands) < len(rctTypes)+3 {
				t.Fatalf("%d candidates", len(cands))
			}

			var rc residualCache
			defer rc.release()
			planned := 0
			for k, p := range cands {
				for j, tree := range fixedTrees(channelRoles(p.chans, p.index), p.bits) {
					want := residualSymbols(tree, p.chans, p.stream)
					got := rc.symbols(tree, p.chans, p.stream)
					if !slices.Equal(got, want) {
						t.Errorf("candidate %d, tree %d: residuals differ from those predicted", k, j)
					}
					symbolBufs.put(got)
					symbolBufs.put(want)
					planned += len(p.chans)
				}
			}
			if len(rc.entries) >= planned {
				t.Errorf("%d channels predicted for %d planned", len(rc.entries), planned)
			}
		})
	}
}
