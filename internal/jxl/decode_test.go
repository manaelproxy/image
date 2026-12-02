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
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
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

func TestDecodeFixturesUnsupported(t *testing.T) {
	for name, want := range map[string]string{
		"lossy.jxl":       "VarDCT frame",
		"groups.jxl":      "XYB in a Modular frame",
		"progressive.jxl": "image of several frames",
		"upsampled.jxl":   "VarDCT frame",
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
// the lossless fixtures, which must return a documented error, or decode
// to an image of the size of their headers, and not panic. Under the
// race detector, each fixture is corrupted in 30 ways rather than 300.
func TestDecodeFixturesMalformed(t *testing.T) {
	mutations := 300
	if raceEnabled {
		mutations = 30
	}
	for _, fx := range modularFixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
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
	colour := make([]int32, 4)
	for _, tt := range []struct {
		name string
		set  func(*FrameHeader)
		want string
	}{
		{"YCbCr", func(f *FrameHeader) { f.ColorTransform = ColorTransformYCbCr }, "YCbCr in a Modular frame"},
		{"upsampling", func(f *FrameHeader) { f.Upsampling = 2 }, "upsampling of the colour channels"},
		{"Gabor-like transform", func(f *FrameHeader) { f.Filter.Gaborish = true }, "restoration filters"},
		{"edge-preserving filter", func(f *FrameHeader) { f.Filter.EPFIterations = 1 }, "restoration filters"},
		{"VarDCT", func(f *FrameHeader) { f.Encoding = VarDCT }, "VarDCT frame"},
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
			w.toc(0)
			if _, err := Decode(append(in, w.b...), parsed, 5); err != UnsupportedError(tt.want) {
				t.Fatalf("returned %v, want an UnsupportedError for %s", err, tt.want)
			}
		})
	}

	// A frame that is not the last is one of several.
	f := plainFrame(h)
	f.IsLast = false
	codestream, parsed, _ := modularFrame(t, h, &f, nil, []testNode{leaf(predictorZero)}, residuals(0, slices.Concat(colour, colour, colour)...))
	if _, err := Decode(codestream, parsed, 5); err != UnsupportedError("image of several frames") {
		t.Fatalf("returned %v for the first of several frames", err)
	}
}
