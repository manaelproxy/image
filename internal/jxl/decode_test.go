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
		{"YCbCr", func(f *FrameHeader) { f.ColorTransform = ColorTransformYCbCr }, "YCbCr in a Modular frame"},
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
