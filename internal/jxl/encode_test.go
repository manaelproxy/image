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
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// encoderCorpus returns the corpus images that the encoder's corpus tests
// encode: all of them, or under the race detector, the first of each kind
// cut to at most 64 × 64. The encoder starts no goroutines, so the race
// detector can find only data shared between tests running in parallel,
// which a few small images reach as well as the whole corpus, and it
// makes the encoder ten times as slow.
func encoderCorpus() []imagetest.Case {
	corpus := imagetest.Corpus()
	if !raceEnabled {
		return corpus
	}
	var cs []imagetest.Case
	for _, c := range corpus {
		if slices.ContainsFunc(cs, func(d imagetest.Case) bool { return d.Kind == c.Kind }) {
			continue
		}
		b := c.Image.Bounds()
		r := image.Rectangle{b.Min, b.Min.Add(image.Pt(64, 64))}.Intersect(b)
		c.Image = c.Image.(interface {
			SubImage(image.Rectangle) image.Image
		}).SubImage(r)
		cs = append(cs, c)
	}
	return cs
}

func TestEncodeModularCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		b := c.Image.Bounds()
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			for _, bits := range []int{8, 16} {
				// The 16-bit images check on the smaller images what the
				// larger ones would take as long again to, and are left
				// out under the race detector.
				if bits == 16 && (b.Dx()*b.Dy() > 256*256 || raceEnabled) {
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

// TestEncodeModularDecode decodes an encoded image to its samples with
// Decode.
func TestEncodeModularDecode(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	h := encodeHeadersOf(19, 7, srgb, 8, defaultExtraChannelInfo)
	sz := image.Pt(19, 7)
	chans := rampChannels(rng, 8, sz, sz, sz, sz)
	out, level, err := EncodeModular(h, chans, nil)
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
		{"beyond-level-5", func(h *Headers, c []Channel) []Channel { h.Size.Width = 1<<18 + 1; return c }, true},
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
			out, _, err := EncodeModular(h, chans, nil)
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
	if _, _, err := EncodeModular(h, chans, nil); err != nil {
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

// TestEncodeImageCorpus encodes the images of encoderCorpus with
// EncodeImage, in groups of the size that the encoder chooses, 0, and of
// 128 for an image larger than one, and checks that Decode returns its
// samples.
func TestEncodeImageCorpus(t *testing.T) {
	for _, c := range encoderCorpus() {
		b := c.Image.Bounds()
		for _, dim := range []int{0, 128} {
			if dim != 0 && max(b.Dx(), b.Dy()) <= dim {
				continue
			}
			t.Run(fmt.Sprintf("%s/%d", c.Name, dim), func(t *testing.T) {
				t.Parallel()
				straight := straightAlpha(c.Image.ColorModel())
				want := wantImage(c.Image, straight)
				e := encodeImage(t, c.Image, &ModularOptions{GroupDim: dim})
				m := &e.headers.Metadata
				alpha := len(m.ExtraChannels) == 1
				if alpha == imagetest.Opaque(c.Image) {
					t.Errorf("alpha %v for an image opaque %v", alpha, !alpha)
				}
				level := 5
				if m.BitDepth.BitsPerSample == 16 {
					level = 10
				}
				e.check(t, want, b.Dx(), b.Dy(), m.Color.ColorSpace == Gray, alpha, alpha && !straight, m.BitDepth.BitsPerSample, level)
			})
		}
	}
}

// bigImage is an image of the given bounds whose pixels are never read.
type bigImage struct{ r image.Rectangle }

func (m bigImage) ColorModel() color.Model { return color.RGBAModel }
func (m bigImage) Bounds() image.Rectangle { return m.r }
func (m bigImage) At(x, y int) color.Color { panic("pixel read") }

// failingWriter fails every write.
type failingWriter struct{}

var errWrite = errors.New("write failed")

func (failingWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestEncodeImageErrors(t *testing.T) {
	px := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	cases := []struct {
		name string
		m    image.Image
		opts *ModularOptions
		want error
	}{
		{name: "nil", m: nil, want: errEmptyImage},
		{name: "empty", m: image.NewNRGBA(image.Rect(4, 4, 4, 9)), want: errEmptyImage},
		{name: "inverted", m: bigImage{image.Rectangle{image.Pt(5, 5), image.Pt(1, 9)}}, want: errEmptyImage},
		{name: "too-wide", m: bigImage{image.Rect(0, 0, 1<<18+1, 1)}, want: errBeyondLevel5},
		{name: "too-high", m: bigImage{image.Rect(-1, -1, 0, 1<<18)}, want: errBeyondLevel5},
		{name: "too-many-pixels", m: bigImage{image.Rect(0, 0, 1<<14+1, 1<<14)}, want: errBeyondLevel5},
		{name: "uniform", m: image.NewUniform(color.White), want: errBeyondLevel5},
		{name: "group-size", m: px, opts: &ModularOptions{GroupDim: 64}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := EncodeImage(&buf, c.m, c.opts)
			switch {
			case err == nil:
				t.Fatal("no error")
			case c.want != nil && !errors.Is(err, c.want):
				t.Fatalf("error %v, want %v", err, c.want)
			}
			if buf.Len() != 0 {
				t.Errorf("%d bytes written with an error", buf.Len())
			}
		})
	}
	for _, m := range []image.Image{px, image.NewNRGBA64(px.Rect)} {
		m.(interface{ Set(int, int, color.Color) }).Set(1, 1, color.NRGBA64{1, 2, 3, 4})
		if err := EncodeImage(failingWriter{}, m, nil); !errors.Is(err, errWrite) {
			t.Errorf("%T: error %v, want that of the writer", m, err)
		}
	}
}
