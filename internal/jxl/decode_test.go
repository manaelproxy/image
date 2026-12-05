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
	"io"
	"math"
	"slices"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// TestDecodeFixtures decodes the lossless fixtures to the samples of the
// corpus images that cjxl encoded.
func TestDecodeFixtures(t *testing.T) {
	for _, fx := range modularFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			want := corpusChannels(t, fx.corpus, len(p.headers.Metadata.ExtraChannels) != 0)
			if img.Width != int(p.headers.Size.Width) || img.Height != int(p.headers.Size.Height) || len(img.Channels) != len(want) {
				t.Fatalf("image of %d×%d with %d channels, want %v with %d", img.Width, img.Height, len(img.Channels), p.headers.Size, len(want))
			}
			for c, s := range img.Channels {
				if s.Float != nil || !slices.Equal(widen(s.Int), want[c]) {
					t.Errorf("channel %d differs from the image", c)
				}
			}
		})
	}
}

// lossyFixtures are the fixtures of lossy frames that Decode decodes, and
// the corpus images that cjxl encoded at a distance of 1: VarDCT, VarDCT
// with an LF frame, and Modular in XYB.
var lossyFixtures = []struct{ name, corpus string }{
	{"lossy.jxl", "odd-17x13"},
	{"metadata.jxl", "odd-17x13"},
	{"progressive.jxl", "odd-17x13"},
	{"groups.jxl", "odd-129x67"},
}

// TestDecodeLossyFixtures decodes the lossy fixtures, whose samples must
// be close to those of the corpus images that cjxl encoded: on average
// within 3 of 255, and each within 24, above the errors of up to 2.2 and
// 17 that a distance of 1 leaves in these small images. The interop tests
// compare them with djxl.
func TestDecodeLossyFixtures(t *testing.T) {
	for _, fx := range lossyFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			checkImage(t, img, p.headers)
			want := corpusChannels(t, fx.corpus, false)
			if len(img.Channels) != len(want) {
				t.Fatalf("%d channels, want %d", len(img.Channels), len(want))
			}
			var sum, worst int32
			for c, s := range img.Channels {
				for i, v := range s.Int {
					d := int32(v) - want[c][i]
					sum += max(d, -d)
					worst = max(worst, d, -d)
				}
			}
			mean := float64(sum) / float64(len(want)*img.Width*img.Height)
			t.Logf("mean error %.2f, largest %d", mean, worst)
			if mean > 3 || worst > 24 {
				t.Errorf("mean error %.2f and largest %d, want at most 3 and 24", mean, worst)
			}
		})
	}
}

// TestDecodeFloatFixtures decodes every fixture with DecodeFloat, which
// must return the samples that Decode returns before it rounds them, as
// checkFloatImage checks, or the error that Decode returns.
func TestDecodeFloatFixtures(t *testing.T) {
	codestreams, high := fixtureCodestreams(t)
	for i, cs := range codestreams {
		t.Run(fixtures[i].name, func(t *testing.T) {
			level := 5
			if high[i] {
				level = 10
			}
			h, err := ParseHeaders(cs, level)
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(cs, h, level)
			fimg, ferr := DecodeFloat(cs, h, level)
			switch {
			case ferr != err:
				t.Fatalf("DecodeFloat returned %v, Decode %v", ferr, err)
			case err != nil:
				t.Skip(err)
			}
			checkFloatImage(t, img, fimg, h)
		})
	}
}

// TestDecodeReconstructColor checks that Decode returns, for an XYB
// VarDCT frame in sRGB, the linear sRGB that ReconstructColor
// reconstructs, encoded by the transfer function of sRGB and rounded to
// the bit depth, and DecodeFloat the same, not rounded.
func TestDecodeReconstructColor(t *testing.T) {
	for _, name := range []string{"lossy.jxl", "metadata.jxl"} {
		t.Run(name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			lf, err := DecodeLF(p.codestream, p.headers, fr)
			if err != nil {
				t.Fatal(err)
			}
			hf, err := DecodeHF(p.codestream, p.headers, fr, lf)
			if err != nil {
				t.Fatal(err)
			}
			linear, err := ReconstructColor(p.headers, fr, lf, hf)
			if err != nil {
				t.Fatal(err)
			}
			fimg, err := DecodeFloat(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			hi := float32(uint32(1)<<p.headers.Metadata.BitDepth.BitsPerSample - 1)
			for c, s := range img.Channels {
				for i, v := range s.Int {
					f := encodeSRGB(linear[c].Pix[i])
					if want := toInt(f, hi); v != want {
						t.Fatalf("channel %d, sample %d: %d, want %d", c, i, v, want)
					}
					if got := fimg.Channels[c].Float[i]; got != f {
						t.Fatalf("DecodeFloat: channel %d, sample %d: %v, want %v", c, i, got, f)
					}
				}
			}
		})
	}
}

// TestDecodeLFFrame checks the LF frame of progressive.jxl, which codes
// the LF image of its VarDCT frame: without it, the frame uses an LF
// frame that no frame coded, which is malformed, and DecodeLF, which
// decodes a frame alone, returns an UnsupportedError for it.
func TestDecodeLFFrame(t *testing.T) {
	p, err := parseFile(readFixture(t, "progressive.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.frames) != 2 || p.frames[0].Header.Type != LFFrame || p.frames[1].Header.Flags&FlagUseLFFrame == 0 {
		t.Fatalf("%d frames, want an LF frame and a frame that uses it", len(p.frames))
	}
	last := p.frames[1]
	if _, err := DecodeLF(p.codestream, p.headers, last); err != UnsupportedError("frame that uses an LF frame") {
		t.Errorf("DecodeLF returned %v", err)
	}
	lf := p.frames[0]
	cs := slices.Concat(p.codestream[:p.headers.Len], p.codestream[lf.End:])
	if _, err := Decode(cs, p.headers, p.z.Level()); err != FormatError("frame uses an LF frame of level 1 that no frame coded") {
		t.Errorf("Decode without the LF frame returned %v", err)
	}
	// Each LF frame is decoded, and a few bytes can code one, so a second
	// of the same level before the same frame, which only that frame
	// could use, is unsupported.
	twice := slices.Concat(p.codestream[:lf.End], p.codestream[p.headers.Len:])
	if _, err := Decode(twice, p.headers, p.z.Level()); err != UnsupportedError("more than one LF frame of level 1 before a frame") {
		t.Errorf("Decode with the LF frame twice returned %v", err)
	}
}

// TestDecodeHDRFixtures decodes the fixtures that cjxl encoded at a
// distance of 1 from odd-17x13 as 16-bit PQ and HLG, which it codes in
// XYB, and converts back to the PQ and HLG signal: those of the corpus
// image, on average within 1% of the range and each within 5%, above the
// errors of up to 0.63% and 3.1% that a distance of 1 leaves in the
// signal of these small images. The interop tests compare them with
// djxl.
func TestDecodeHDRFixtures(t *testing.T) {
	for _, name := range []string{"pq.jxl", "hlg.jxl"} {
		t.Run(name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			img, err := Decode(p.codestream, p.headers, p.z.Level())
			if err != nil {
				t.Fatal(err)
			}
			checkImage(t, img, p.headers)
			want := corpusChannels(t, "odd-17x13", false)
			if len(img.Channels) != len(want) {
				t.Fatalf("%d channels, want %d", len(img.Channels), len(want))
			}
			var sum, worst float64
			for c, s := range img.Channels {
				for i, v := range s.Int {
					d := math.Abs(float64(v)/0xffff - float64(want[c][i])/0xff)
					sum += d
					worst = max(worst, d)
				}
			}
			mean := sum / float64(len(want)*img.Width*img.Height)
			t.Logf("mean error %.4f, largest %.4f", mean, worst)
			if mean > 0.01 || worst > 0.05 {
				t.Errorf("mean error %.4f and largest %.4f, want at most 0.01 and 0.05", mean, worst)
			}
		})
	}
}

func TestDecodeFixturesUnsupported(t *testing.T) {
	for name, want := range map[string]string{
		"upsampled.jxl": "upsampling of the colour channels",
	} {
		t.Run(name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Decode(p.codestream, p.headers, p.z.Level()); err != UnsupportedError(want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, want)
			}
		})
	}
}

// TestDecodeFixturesMalformed decodes truncated and corrupted copies of
// the lossless and lossy fixtures, which must return a documented error,
// or decode to an image of the size of their headers, and not panic.
// Under the race detector, each fixture is corrupted in 30 ways rather
// than 300.
func TestDecodeFixturesMalformed(t *testing.T) {
	mutations := 300
	if raceEnabled {
		mutations = 30
	}
	var names []string
	for _, fx := range modularFixtures {
		names = append(names, fx.name)
	}
	for _, fx := range lossyFixtures {
		names = append(names, fx.name)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, name))
			if err != nil {
				t.Fatal(err)
			}
			check := func(t *testing.T, cs []byte, truncated bool) {
				t.Helper()
				h, err := ParseHeaders(cs, p.z.Level())
				if err == nil {
					var img *Image
					img, err = Decode(cs, h, p.z.Level())
					if err == nil {
						checkImage(t, img, h)
						return
					}
				}
				if k := errorKind(err); truncated && k != "eof" || k != "eof" && k != "format" && k != "unsupported" {
					t.Errorf("%d bytes: returned %v", len(cs), err)
				}
			}
			for _, cs := range imagetest.Truncations(p.codestream) {
				check(t, cs, true)
			}
			for _, cs := range imagetest.Mutations(p.codestream, 1, mutations) {
				check(t, cs, false)
			}
		})
	}
}

func TestDecodeUnsupported(t *testing.T) {
	h := rgba(Dimensions{2, 2})
	for _, tt := range []struct {
		name string
		set  func(*FrameHeader)
		want string
	}{
		{"upsampling", func(f *FrameHeader) { f.Upsampling = 2 }, "upsampling of the colour channels"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := plainFrame(h)
			tt.set(&f)
			var w bitWriter
			in := encodeHeaders(h)
			parsed, err := ParseHeaders(in, 5)
			if err != nil {
				t.Fatal(err)
			}
			w.frameHeader(&f, &parsed.Metadata, parsed.Size)
			w.toc(emptySections(&f)...)
			if _, err := Decode(append(in, w.b...), parsed, 5); err != UnsupportedError(tt.want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, tt.want)
			}
		})
	}
}

// ycbcrSamples returns the samples of Cb, Y and Cr of a frame of w × h
// pixels at chroma subsampling cs, from −128 to 127, as JPEG centres
// them, and of an alpha channel, from 0 to 255, that vary with seed.
func ycbcrSamples(w, h int, cs ChromaSubsampling, seed int) [][]int32 {
	chans := make([][]int32, 4)
	for c := range chans {
		cw, ch := w, h
		if c < 3 {
			cw, ch = (w+1<<cs.HShift(c)-1)>>cs.HShift(c), (h+1<<cs.VShift(c)-1)>>cs.VShift(c)
		}
		chans[c] = make([]int32, cw*ch)
		for i := range chans[c] {
			x, y := i%cw, i/cw
			chans[c][i] = int32((x*(37+c*11)+y*(53+seed*7)+seed*97+c*41)*4099%256) - 128
			if c == 3 {
				chans[c][i] += 128
			}
		}
	}
	return chans
}

// ycbcrTaps returns the samples of a channel of n samples in a direction,
// subsampled by 2 if shift is 1, from which sample i of the frame is
// upsampled, and their weights: i itself, or the sample that covers it,
// three quarters, and the one beside it on the side of i, a quarter,
// the edge sample repeated (ITU-T T.871 leaves the upsampling to the
// decoder; this is that of libjxl's decoder and of IJG libjpeg's fancy
// upsampling).
func ycbcrTaps(i int, shift uint, n int) (idx []int, weight []float64) {
	if shift == 0 {
		return []int{i}, []float64{1}
	}
	s, nb := i/2, i/2-1
	if i%2 == 1 {
		nb = i/2 + 1
	}
	return []int{s, min(max(nb, 0), n-1)}, []float64{0.75, 0.25}
}

// ycbcrWant returns the R, G and B that the samples chans of Cb, Y and Cr
// at chroma subsampling cs, of 8 bits, convert to in a frame of w × h
// pixels: each upsampled as ycbcrTaps gives, divided by 255, and Y
// offset by 128/255, converted by the equations of JFIF (ITU-T T.871,
// Clause 7).
func ycbcrWant(w, h int, cs ChromaSubsampling, chans [][]int32) [3][]float64 {
	var up [3][]float64
	for c := range up {
		cw, ch := (w+1<<cs.HShift(c)-1)>>cs.HShift(c), (h+1<<cs.VShift(c)-1)>>cs.VShift(c)
		up[c] = make([]float64, w*h)
		for y := range h {
			ys, wy := ycbcrTaps(y, cs.VShift(c), ch)
			for x := range w {
				xs, wx := ycbcrTaps(x, cs.HShift(c), cw)
				var v float64
				for j, sy := range ys {
					for k, sx := range xs {
						v += wy[j] * wx[k] * float64(chans[c][sy*cw+sx])
					}
				}
				up[c][y*w+x] = v / 255
			}
		}
	}
	var rgb [3][]float64
	for c := range rgb {
		rgb[c] = make([]float64, w*h)
	}
	for i := range w * h {
		cb, y, cr := up[0][i], up[1][i]+128.0/255, up[2][i]
		rgb[0][i] = y + 1.402*cr
		rgb[1][i] = y - 0.114*1.772/0.587*cb - 0.299*1.402/0.587*cr
		rgb[2][i] = y + 1.772*cb
	}
	return rgb
}

// TestDecodeModularYCbCr decodes Modular frames in YCbCr of 5 × 3 pixels
// of 8 bits with an alpha channel, at each chroma subsampling, and of a
// greyscale image, which takes the first of R, G and B as libjxl's
// decoder does. DecodeFloat must return the R, G and B that ycbcrWant
// gives, within the rounding of float32, and the alpha channel as it is
// coded, and Decode them rounded.
func TestDecodeModularYCbCr(t *testing.T) {
	const w, h = 5, 3
	for _, tt := range []struct {
		name string
		cs   ChromaSubsampling
		gray bool
	}{
		{"4:4:4", ChromaSubsampling{}, false},
		{"4:2:0", ChromaSubsampling{0, 1, 0}, false},
		{"4:2:2", ChromaSubsampling{0, 2, 0}, false},
		{"4:4:0", ChromaSubsampling{0, 3, 0}, false},
		{"4:2:0 greyscale", ChromaSubsampling{0, 1, 0}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hd := rgba(Dimensions{w, h}, defaultExtraChannelInfo)
			if tt.gray {
				hd.Metadata.Color = gray().Metadata.Color
			}
			chans := ycbcrSamples(w, h, tt.cs, 1)
			in, parsed := ycbcrFrame(t, hd, tt.cs, nil, chans)
			img, err := Decode(in, parsed, 5)
			if err != nil {
				t.Fatal(err)
			}
			fimg, err := DecodeFloat(in, parsed, 5)
			if err != nil {
				t.Fatal(err)
			}
			checkImage(t, img, parsed)
			checkFloatImage(t, img, fimg, parsed)
			want := ycbcrWant(w, h, tt.cs, chans)
			numColor := 3
			if tt.gray {
				numColor = 1
			}
			if len(fimg.Channels) != numColor+1 {
				t.Fatalf("%d channels, want %d", len(fimg.Channels), numColor+1)
			}
			for c := range numColor {
				for i, v := range fimg.Channels[c].Float {
					if d := math.Abs(float64(v) - want[c][i]); d > 1e-5 {
						t.Fatalf("channel %d, pixel %d, %d: %g, want %g", c, i%w, i/w, v, want[c][i])
					}
				}
			}
			for i, v := range img.Channels[numColor].Int {
				if int32(v) != chans[3][i] {
					t.Fatalf("alpha of pixel %d, %d: %d, want %d", i%w, i/w, v, chans[3][i])
				}
			}
		})
	}
}

// ycbcrMalformed are Modular frames in YCbCr whose channels are not of
// the sizes that their headers give them, for TestDecodeModularYCbCrMalformed
// and the seeds of the Fuzz targets: transforms of Cb, Y and Cr together,
// which have the same size only without chroma subsampling, and the
// samples of channels smaller than those of the frame.
var ycbcrMalformed = []struct {
	name  string
	cs    ChromaSubsampling
	ts    []transform
	coded ChromaSubsampling
	want  string
}{
	{"RCT of subsampled channels", ChromaSubsampling{0, 1, 0}, []transform{{id: transformRCT, rctType: 6}}, ChromaSubsampling{0, 1, 0}, "format"},
	{"palette of subsampled channels", ChromaSubsampling{0, 2, 0}, []transform{{id: transformPalette, numC: 3, nbColors: 1}}, ChromaSubsampling{0, 2, 0}, "format"},
	{"samples of 4:2:0 for 4:4:4", ChromaSubsampling{}, nil, ChromaSubsampling{0, 1, 0}, "eof"},
}

// ycbcrCodestreams returns codestreams of Modular frames in YCbCr for the
// seeds of the Fuzz targets: those that TestDecodeModularYCbCr decodes,
// and those of ycbcrMalformed.
func ycbcrCodestreams(tb testing.TB) [][]byte {
	var out [][]byte
	h := rgba(Dimensions{5, 3}, defaultExtraChannelInfo)
	for _, cs := range []ChromaSubsampling{{}, {0, 1, 0}, {0, 2, 0}, {0, 3, 0}} {
		in, _ := ycbcrFrame(tb, h, cs, nil, ycbcrSamples(5, 3, cs, 1))
		out = append(out, in)
	}
	for _, m := range ycbcrMalformed {
		in, _ := ycbcrFrame(tb, h, m.cs, m.ts, ycbcrSamples(5, 3, m.coded, 2))
		out = append(out, in)
	}
	return out
}

// TestDecodeModularYCbCrMalformed decodes the frames of ycbcrMalformed,
// which must return the errors that they list.
func TestDecodeModularYCbCrMalformed(t *testing.T) {
	h := rgba(Dimensions{5, 3}, defaultExtraChannelInfo)
	for _, m := range ycbcrMalformed {
		t.Run(m.name, func(t *testing.T) {
			in, parsed := ycbcrFrame(t, h, m.cs, m.ts, ycbcrSamples(5, 3, m.coded, 2))
			if _, err := Decode(in, parsed, 5); errorKind(err) != m.want {
				t.Fatalf("returned %v, want an error of kind %s", err, m.want)
			}
		})
	}
}

// animationFrame returns set, after which the frame has duration ticks
// and, if last is not set, is not the last frame.
func animationFrame(duration uint32, last bool, set func(*FrameHeader)) func(*FrameHeader) {
	return func(f *FrameHeader) {
		f.Duration, f.IsLast = duration, last
		if set != nil {
			set(f)
		}
	}
}

// decodedFrame is a frame that DecodeFrames returns: its pixels, as
// pixels gives them, and its duration.
type decodedFrame struct {
	pixels   [][]uint16
	duration uint32
}

// decodeAnimation decodes the codestream of headers h and the frames ls with
// DecodeFrames, and returns the frames it returns, which must be whole
// images of the size of h.
func decodeAnimation(t *testing.T, h *Headers, ls ...testLayer) ([]decodedFrame, error) {
	t.Helper()
	in, parsed := layers(t, h, ls...)
	var got []decodedFrame
	err := DecodeFrames(in, parsed, 5, func(img *Image, d uint32) error {
		checkImage(t, img, parsed)
		got = append(got, decodedFrame{pixels(img), d})
		return nil
	})
	return got, err
}

// animationSeeds returns the codestreams of animations of 2 × 1 pixels of
// RGB with alpha that FuzzDecode starts from: frames that replace the
// canvas, and frames and layers kept in reference slots and blended onto
// them, one of them kept before its colour transform.
func animationSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	h.Metadata.Animation = &AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1}
	colour := func(r, a int32) [][]int32 { return [][]int32{{r, r + 1}, {0, 0}, {0, 0}, {a, a + 1}} }
	add := func(slot uint32, set func(*FrameHeader)) func(*FrameHeader) {
		return blendedOnto(slot, BlendAdd, false, set)
	}
	var seeds [][]byte
	for _, ls := range [][]testLayer{
		{
			{layer(h, animationFrame(5, false, nil)), colour(10, 20)},
			{layer(h, animationFrame(7, true, nil)), colour(30, 40)},
		},
		{
			{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
			{layer(h, animationFrame(0, false, add(1, nil))), colour(1, 2)},
			{layer(h, animationFrame(7, false, add(0, kept(2, func(f *FrameHeader) { f.SaveBeforeColorTransform = true })))), colour(3, 4)},
			{layer(h, animationFrame(9, true, add(0, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 2 }))), colour(5, 6)},
		},
	} {
		in, _ := layers(tb, h, ls...)
		seeds = append(seeds, in)
	}
	return seeds
}

// TestDecodeFrames decodes animations of 2 × 1 pixels of RGB with alpha,
// whose frames DecodeFrames must return as a decoder that coalesces them
// does: each frame that has a duration or is the last, as the canvas once
// it and its layers, the frames of duration 0 before it, are composited.
// A frame that has a duration is kept in a slot only if its header names
// one other than 0, as libjxl's FrameHeader::CanBeReferenced decides,
// and a frame kept as blended is returned as blended. Decode returns an
// UnsupportedError for each animation, and DecodeFrames returns a still
// image as Decode does.
func TestDecodeFrames(t *testing.T) {
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	h.Metadata.Animation = &AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1}
	colour := func(r, a int32) [][]int32 { return [][]int32{{r, r + 1}, {0, 0}, {0, 0}, {a, a + 1}} }
	px := func(r, a uint16) [][]uint16 { return [][]uint16{{r, 0, 0, a}, {r + 1, 0, 0, a + 1}} }
	// two returns the pixels (r0, a0) and (r1, a1).
	two := func(r0, a0, r1, a1 uint16) [][]uint16 { return [][]uint16{{r0, 0, 0, a0}, {r1, 0, 0, a1}} }
	add := func(slot uint32, set func(*FrameHeader)) func(*FrameHeader) {
		return blendedOnto(slot, BlendAdd, false, set)
	}
	for _, tt := range []struct {
		name   string
		layers []testLayer
		want   []decodedFrame
	}{
		{"frames that replace the canvas", []testLayer{
			{layer(h, animationFrame(5, false, nil)), colour(10, 20)},
			{layer(h, animationFrame(7, true, nil)), colour(30, 40)},
		}, []decodedFrame{{px(10, 20), 5}, {px(30, 40), 7}}},
		{"layers", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
			// A layer, kept in slot 0, blended onto the frame before.
			{layer(h, animationFrame(0, false, add(1, nil))), colour(1, 2)},
			{layer(h, animationFrame(7, false, add(0, kept(2, nil)))), colour(3, 4)},
			{layer(h, animationFrame(0, true, add(2, nil))), colour(5, 6)},
		}, []decodedFrame{{px(10, 20), 5}, {two(14, 26, 17, 29), 7}, {two(19, 32, 23, 36), 0}}},
		{"frame kept in no slot", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
			// The frame names slot 0, which a frame of a duration is not
			// kept in, so the next frame blends onto the first.
			{layer(h, animationFrame(5, false, add(1, nil))), colour(1, 2)},
			{layer(h, animationFrame(5, true, add(1, nil))), colour(3, 4)},
		}, []decodedFrame{{px(10, 20), 5}, {two(11, 22, 13, 24), 5}, {two(13, 24, 15, 26), 5}}},
		{"frame kept as blended", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
			{layer(h, animationFrame(6, false, add(1, kept(1, nil)))), colour(1, 2)},
			{layer(h, animationFrame(7, true, add(1, nil))), colour(3, 4)},
		}, []decodedFrame{{px(10, 20), 5}, {two(11, 22, 13, 24), 6}, {two(14, 26, 17, 29), 7}}},
		{"frame blended onto the slot it is kept in, used by no later frame", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
			// No later frame blends onto slot 1, so the frame is not kept,
			// but it still blends onto what the slot holds.
			{layer(h, animationFrame(6, false, add(1, kept(1, nil)))), colour(1, 2)},
			{layer(h, animationFrame(7, true, nil)), colour(3, 4)},
		}, []decodedFrame{{px(10, 20), 5}, {two(11, 22, 13, 24), 6}, {px(3, 4), 7}}},
		{"alpha kept before the colour transform", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, func(f *FrameHeader) { f.SaveBeforeColorTransform = true }))), colour(10, 20)},
			{layer(h, animationFrame(5, true, add(0, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 1 }))), colour(1, 2)},
		}, []decodedFrame{{px(10, 20), 5}, {two(1, 22, 2, 24), 5}}},
		{"frame blended onto the slot it is kept in before the colour transform", []testLayer{
			{layer(h, animationFrame(5, false, kept(1, func(f *FrameHeader) { f.SaveBeforeColorTransform = true }))), colour(10, 20)},
			// The colour replaces the canvas, as a frame kept before its
			// colour transform must, and the alpha is blended onto slot 1,
			// which then keeps the alpha of the frame as it is decoded,
			// for the next frame.
			{layer(h, animationFrame(6, false, kept(1, func(f *FrameHeader) {
				f.SaveBeforeColorTransform = true
				f.ExtraChannelBlending[0] = BlendingInfo{Mode: BlendAdd, Source: 1}
			}))), colour(1, 2)},
			{layer(h, animationFrame(7, true, add(0, func(f *FrameHeader) { f.ExtraChannelBlending[0].Source = 1 }))), colour(3, 4)},
		}, []decodedFrame{{px(10, 20), 5}, {two(1, 22, 2, 24), 6}, {two(3, 6, 4, 8), 7}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeAnimation(t, h, tt.layers...)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(got, tt.want, func(a, b decodedFrame) bool {
				return a.duration == b.duration && slices.EqualFunc(a.pixels, b.pixels, slices.Equal)
			}) {
				t.Errorf("decoded %v, want %v", got, tt.want)
			}
			in, parsed := layers(t, h, tt.layers...)
			if _, err := Decode(in, parsed, 5); err != UnsupportedError("animation of more than one frame") {
				t.Errorf("Decode returned %v", err)
			}
		})
	}

	// A still image of layers is returned as Decode returns it, as one
	// frame of duration 0, and so is an animation of one frame.
	still := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	for _, hd := range []*Headers{still, h} {
		ls := []testLayer{
			{layer(hd, animationFrame(0, false, kept(1, nil))), colour(10, 20)},
			{layer(hd, animationFrame(0, true, add(1, nil))), colour(1, 2)},
		}
		got, err := decodeAnimation(t, hd, ls...)
		img, derr := decodeLayers(t, hd, ls...)
		if err != nil || derr != nil || len(got) != 1 || got[0].duration != 0 || !slices.EqualFunc(got[0].pixels, pixels(img), slices.Equal) {
			t.Errorf("animation %v: decoded %v, %v; Decode %v, %v", hd.Metadata.Animation != nil, got, err, pixels(img), derr)
		}
	}
}

// TestDecodeFramesYield checks that an error from yield stops DecodeFrames
// and is returned, and that the images given to yield share no samples
// with what the compositor keeps: changing the floating-point samples of
// a frame kept as blended, which decodeFrames returns as they are blended
// for DecodeFloat, leaves the frames after it as they are decoded.
func TestDecodeFramesYield(t *testing.T) {
	h := rgba(Dimensions{2, 1}, defaultExtraChannelInfo)
	h.Metadata.Animation = &AnimationHeader{TicksPerSecondNumerator: 1000, TicksPerSecondDenominator: 1}
	colour := func(r, a int32) [][]int32 { return [][]int32{{r, r + 1}, {0, 0}, {0, 0}, {a, a + 1}} }
	in, parsed := layers(t, h,
		testLayer{layer(h, animationFrame(5, false, kept(1, nil))), colour(10, 20)},
		testLayer{layer(h, animationFrame(5, false, blendedOnto(1, BlendAdd, false, kept(1, nil)))), colour(1, 2)},
		testLayer{layer(h, animationFrame(5, true, blendedOnto(1, BlendAdd, false, nil))), colour(3, 4)},
	)
	stop := errors.New("stop")
	n := 0
	if err := DecodeFrames(in, parsed, 5, func(*Image, uint32) error { n++; return stop }); err != stop || n != 1 {
		t.Errorf("returned %v after %d frames, want the error of yield after 1", err, n)
	}
	decode := func(change bool) [][]float32 {
		var out [][]float32
		err := decodeFrames(in, parsed, 5, true, true, func(img *Image, _ uint32) error {
			for _, c := range img.Channels {
				out = append(out, slices.Clone(c.Float))
				if change {
					for i := range c.Float {
						c.Float[i] = 0.5
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got, want := decode(true), decode(false); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("changing the frames returned changed those after them: %v, want %v", got, want)
	}
}

// TestDecodeAddressSpace checks that Decode returns an UnsupportedError,
// before it decodes a section, for an image within level 5 of more
// samples than maxDecodedSamples, which only an int of 32 bits reaches:
// 2^27 pixels of three channels and 2^26 of four with an alpha channel.
// The sections are empty, so that a decoder that went on would fail on
// them. CheckImageSize returns the same error from the headers alone.
// A frame of more samples, larger than an image that has fewer, returns
// one too.
func TestDecodeAddressSpace(t *testing.T) {
	if strconv.IntSize != 32 {
		t.Skip("only an int of 32 bits reaches maxDecodedSamples")
	}
	for _, tt := range []struct {
		name string
		h    *Headers
	}{
		{"RGB", rgba(Dimensions{1 << 14, 1 << 13})},
		{"alpha", rgba(Dimensions{1 << 13, 1 << 13}, defaultExtraChannelInfo)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := encodeHeaders(tt.h)
			parsed, err := ParseHeaders(in, 5)
			if err != nil {
				t.Fatal(err)
			}
			want := UnsupportedError("image too large for the address space")
			if err := CheckImageSize(parsed); err != want {
				t.Errorf("CheckImageSize returned %v", err)
			}
			f := plainFrame(parsed)
			var w bitWriter
			w.frameHeader(&f, &parsed.Metadata, parsed.Size)
			w.toc(emptySections(&f)...)
			if _, err := Decode(append(in, w.b...), parsed, 5); err != want {
				t.Fatalf("returned %v", err)
			}

			small := rgba(Dimensions{1, 1}, tt.h.Metadata.ExtraChannels...)
			in = encodeHeaders(small)
			if parsed, err = ParseHeaders(in, 5); err != nil {
				t.Fatal(err)
			}
			f = plainFrame(parsed)
			f.CustomSizeOrOrigin = true
			f.Width, f.Height = tt.h.Size.Width, tt.h.Size.Height
			w = bitWriter{}
			w.frameHeader(&f, &parsed.Metadata, parsed.Size)
			w.toc(emptySections(&f)...)
			if _, err := Decode(append(in, w.b...), parsed, 5); err != UnsupportedError("frame too large for the address space") {
				t.Fatalf("returned %v for a frame of %d×%d", err, f.Width, f.Height)
			}
		})
	}
}

// TestModularXYB checks the X, Y and B of the channels of an XYB Modular
// frame, which code Y, X and B − Y in steps of the LF factors.
func TestModularXYB(t *testing.T) {
	chans := []Channel{
		{Width: 2, Height: 1, Pix: []int32{4, -2}},
		{Width: 2, Height: 1, Pix: []int32{1, 3}},
		{Width: 2, Height: 1, Pix: []int32{-1, 5}},
	}
	got := modularXYB(chans, &[3]float32{0.5, 0.25, 2})
	want := [3][]float32{{0.5, 1.5}, {1, -0.5}, {6, 6}}
	for c := range got {
		if got[c].Width != 2 || got[c].Height != 1 || got[c].Pix[0] != want[c][0] || got[c].Pix[1] != want[c][1] {
			t.Errorf("channel %d: %+v, want %v", c, got[c], want[c])
		}
	}
}

// reconstructFile reconstructs the JPEG file that the JPEG XL file b
// recompressed, with ReconstructJPEG.
func reconstructFile(tb testing.TB, b []byte) ([]byte, error) {
	tb.Helper()
	z, err := jxlcontainer.NewReader(bytes.NewReader(b), true)
	if err != nil {
		return nil, err
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	err = ReconstructJPEG(&buf, cs, z.Level(), z.Boxes())
	return buf.Bytes(), err
}

// TestReconstructJPEG reconstructs the JPEG files that RecompressJPEG
// recompressed, which must be written again byte for byte.
func TestReconstructJPEG(t *testing.T) {
	for _, j := range testJPEGs(t, 1<<30) {
		t.Run(j.name, func(t *testing.T) {
			parsed, err := jpegdata.Decode(j.data, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := RecompressJPEG(&buf, parsed); err != nil {
				t.Fatal(err)
			}
			got, err := reconstructFile(t, buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, j.data) {
				t.Fatalf("reconstructed %d bytes, not the %d of the JPEG file", len(got), len(j.data))
			}
		})
	}
}

// TestReconstructJPEGFixture reconstructs jpeg-cfl.jpg from the file that
// cjxl --lossless_jpeg=1 recompressed it to, whose frame predicts X and B
// from Y by factors of its tiles that are not all 0, and whose 'jbrd' box
// lies between two 'jxlp' boxes and marks the segments of an ICC profile.
func TestReconstructJPEGFixture(t *testing.T) {
	data := readFixture(t, "jpeg-cfl.jxl")
	p, err := parseFile(data)
	if err != nil {
		t.Fatal(err)
	}
	lf, err := decodeLF(p.codestream, p.headers, p.frames[0], nil, false)
	if err != nil {
		t.Fatal(err)
	}
	predicted := false
	for _, g := range lf.Groups {
		for i := range g.YToX {
			predicted = predicted || g.YToX[i] != 0 || g.YToB[i] != 0
		}
	}
	if !predicted {
		t.Fatal("the frame predicts no chroma from Y")
	}
	got, err := reconstructFile(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if want := readFixture(t, "jpeg-cfl.jpg"); !bytes.Equal(got, want) {
		t.Fatalf("reconstructed %d bytes, not the %d of jpeg-cfl.jpg", len(got), len(want))
	}
}

// TestReconstructJPEGBoxes checks the errors of ReconstructJPEG for the
// 'jbrd' boxes among the boxes: none is an UnsupportedError, and two a
// FormatError.
func TestReconstructJPEGBoxes(t *testing.T) {
	p, err := parseFile(recompressed(t, "444"))
	if err != nil {
		t.Fatal(err)
	}
	boxes := p.z.Boxes()
	var ue UnsupportedError
	if err := ReconstructJPEG(io.Discard, p.codestream, p.z.Level(), nil); !errors.As(err, &ue) {
		t.Errorf("without a 'jbrd' box: returned %v, want an UnsupportedError", err)
	}
	var fe FormatError
	if err := ReconstructJPEG(io.Discard, p.codestream, p.z.Level(), append(slices.Clone(boxes), boxes...)); !errors.As(err, &fe) {
		t.Errorf("of two 'jbrd' boxes: returned %v, want a FormatError", err)
	}
}
