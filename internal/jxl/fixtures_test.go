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
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxlcontainer"
)

// srgb is the colour encoding that cjxl gives a PNG file without colour
// chunks.
var srgb = ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}

// fixtures are files that cjxl wrote, recorded in THIRD_PARTY.md, with
// what the packages read from them. jxlinfo reports the same for each, as
// TestJXLCjxl in internal/interop checks for the files that cjxl writes
// with the same settings.
var fixtures = []struct {
	name  string
	kind  jxlcontainer.Kind
	level int
	// boxes are the types of the boxes besides those that structure the
	// file.
	boxes     []string
	size      Dimensions
	xyb       bool
	bits      uint32
	extra     []ExtraChannelType
	color     ColorEncoding
	intensity float32
	// icc is the SHA-256 of the embedded ICC profile, if any: that of the
	// profile given to cjxl, which djxl writes back.
	icc string
	// frames is the number of frames, if more than 1. encoding,
	// upsampling and sections describe the last frame, and reordered
	// whether its table of contents is permuted into another order than
	// that of the sections in the codestream.
	frames     int
	encoding   FrameEncoding
	upsampling uint32
	sections   int
	reordered  bool
	// unsupported is the error that ParseFrame returns, if any.
	unsupported string
}{
	{
		name: "lossy.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, xyb: true, bits: 8, color: srgb, intensity: 255,
		encoding: VarDCT, upsampling: 1, sections: 1,
	},
	{
		name: "lossless-alpha.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{128, 96}, bits: 8, extra: []ExtraChannelType{Alpha}, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		// cjxl writes the metadata after the first part of the
		// codestream, which holds the start of the headers.
		name: "metadata.jxl", kind: jxlcontainer.Boxed, level: 5, boxes: []string{"Exif", "xml ", "jumb"},
		size: Dimensions{17, 13}, xyb: true, bits: 8, color: srgb, intensity: 255,
		encoding: VarDCT, upsampling: 1, sections: 1,
	},
	{
		name: "level10-brob.jxl", kind: jxlcontainer.Boxed, level: 10, boxes: []string{"brob"},
		size: Dimensions{17, 13}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		name: "pq.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, xyb: true, bits: 16,
		color:     ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: BT2100Primaries, TransferFunction: PQ, RenderingIntent: Relative},
		intensity: 10000,
		encoding:  VarDCT, upsampling: 1, sections: 1,
	},
	{
		name: "hlg.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, xyb: true, bits: 16,
		color:     ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: BT2100Primaries, TransferFunction: HLG, RenderingIntent: Relative},
		intensity: 1000,
		encoding:  VarDCT, upsampling: 1, sections: 1,
	},
	{
		name: "upsampled.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{128, 96}, xyb: true, bits: 8, extra: []ExtraChannelType{Alpha}, color: srgb, intensity: 255,
		encoding: VarDCT, upsampling: 2, sections: 1,
	},
	{
		// Two groups of 128 × 128 across, one LF group and one pass:
		// LfGlobal, the LF group, HfGlobal and the two groups.
		name: "groups.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{129, 67}, xyb: true, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 5,
	},
	{
		name: "progressive.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, xyb: true, bits: 8, color: srgb, intensity: 255,
		// An LF frame, then the frame of LfGlobal, the LF group, HfGlobal
		// and the group in each of 3 passes, in a permutation that keeps
		// their order.
		frames: 2, encoding: VarDCT, upsampling: 1, sections: 6,
	},
	{
		// The groups of groups.jxl, stored centre-first from the right
		// edge: the group of the last column before that of the other 128.
		name: "permuted.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{129, 67}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 5, reordered: true,
	},
	{
		// The ICC profile that djxl writes for pq.jxl, given to cjxl with
		// a PPM file of the pixels of lossy.jxl. cjxl takes the intensity
		// target from the profile.
		name: "icc.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, bits: 8,
		color:     ColorEncoding{WantICC: true, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative},
		intensity: 10000,
		icc:       "745265d126b3bbfdb6a0e481936d5e51752d4bfed11387b83536bcba9ce1884a",
		encoding:  Modular, upsampling: 1, sections: 1,
	},
	// The lossless Modular frames that modularFixtures decode: without
	// transforms, with squeeze, and of several groups.
	{
		name: "modular.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		name: "modular-weighted-alpha.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{128, 96}, bits: 8, extra: []ExtraChannelType{Alpha}, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		name: "modular-gray.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{64, 256}, bits: 8, color: graySRGB, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		name: "modular-no-tree.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{1, 37}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		name: "modular-squeeze.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{17, 13}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 1,
	},
	{
		// Two groups of 128 × 128 in two passes, with squeeze: LfGlobal,
		// the LF group, HfGlobal and the two groups in each pass.
		name: "modular-progressive.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{129, 67}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 7,
	},
	{
		// Two groups, each with palettes of its own channels.
		name: "modular-group-palettes.jxl", kind: jxlcontainer.Naked, level: 5,
		size: Dimensions{129, 67}, bits: 8, color: srgb, intensity: 255,
		encoding: Modular, upsampling: 1, sections: 5,
	},
	{
		// jpeg-cfl.jpg, a JPEG file of 4:4:4 with an ICC profile that djxl
		// writes of permuted.jxl, recompressed: the headers in a first
		// 'jxlp' box, the 'jbrd' box, and then the frame, which predicts
		// the chroma from Y in its tiles.
		name: "jpeg-cfl.jxl", kind: jxlcontainer.Boxed, level: 5, boxes: []string{"jbrd"},
		size: Dimensions{129, 67}, bits: 8, intensity: 255,
		color:    ColorEncoding{WantICC: true, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative},
		icc:      "87948cdb39dc5fe2044fa8a340b09b27ad06a3a0795f6eed5b8ef4cbcf6ea051",
		encoding: VarDCT, upsampling: 1, sections: 1,
	},
}

// graySRGB is the colour encoding that cjxl gives a greyscale PNG file
// without colour chunks.
var graySRGB = ColorEncoding{ColorSpace: Gray, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}

// errTrailing is returned by parseFile for a codestream that goes on
// after its last frame.
var errTrailing = errors.New("data after the last frame")

// parsedFile is what parseFile reads from a file.
type parsedFile struct {
	z          *jxlcontainer.Reader
	codestream []byte
	headers    *Headers
	frames     []*Frame
}

// parseFile reads the codestream of a file with jxlcontainer.Reader and
// parses its headers and frames up to the last, which must end where the
// codestream does. It returns what it read up to the first error.
func parseFile(b []byte) (*parsedFile, error) {
	z, err := jxlcontainer.NewReader(bytes.NewReader(b), true)
	if err != nil {
		return nil, err
	}
	p := &parsedFile{z: z}
	if p.codestream, err = io.ReadAll(z); err != nil {
		return p, err
	}
	if p.headers, err = ParseHeaders(p.codestream, z.Level()); err != nil {
		return p, err
	}
	for offset := p.headers.Len; ; {
		f, err := ParseFrame(p.codestream, offset, p.headers, z.Level())
		if err != nil {
			return p, err
		}
		p.frames = append(p.frames, f)
		if f.Header.IsLast {
			break
		}
		offset = f.End
	}
	if p.frames[len(p.frames)-1].End != len(p.codestream) {
		return p, errTrailing
	}
	return p, nil
}

// errorKind classifies an error as the jxl and jxlcontainer packages
// document their errors.
func errorKind(err error) string {
	var fe FormatError
	var ue UnsupportedError
	var cfe jxlcontainer.FormatError
	var cue jxlcontainer.UnsupportedError
	switch {
	case err == nil:
		return "nil"
	case errors.As(err, &fe), errors.As(err, &cfe):
		return "format"
	case errors.As(err, &ue), errors.As(err, &cue):
		return "unsupported"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "eof"
	}
	return "other: " + err.Error()
}

func readFixture(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFixtures reads files written by an independent encoder.
func TestFixtures(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			p, err := parseFile(readFixture(t, fx.name))
			switch {
			case fx.unsupported != "":
				if err != UnsupportedError(fx.unsupported) {
					t.Fatalf("returned %v, want an UnsupportedError for a %s", err, fx.unsupported)
				}
			case err != nil:
				t.Fatal(err)
			}
			if p.z.Kind() != fx.kind || p.z.Level() != fx.level {
				t.Errorf("kind %v at level %d, want %v at level %d", p.z.Kind(), p.z.Level(), fx.kind, fx.level)
			}
			var boxes []string
			for _, b := range p.z.Boxes() {
				boxes = append(boxes, string(b.Type[:]))
			}
			if !slices.Equal(boxes, fx.boxes) {
				t.Errorf("boxes %q, want %q", boxes, fx.boxes)
			}

			h := p.headers
			m := &h.Metadata
			if h.Size != fx.size || m.XYBEncoded != fx.xyb || m.BitDepth != (BitDepth{BitsPerSample: fx.bits}) {
				t.Errorf("size %v, XYB %v, bit depth %+v; want %v, %v, %d bits", h.Size, m.XYBEncoded, m.BitDepth, fx.size, fx.xyb, fx.bits)
			}
			var extra []ExtraChannelType
			for _, e := range m.ExtraChannels {
				extra = append(extra, e.Type)
			}
			if !slices.Equal(extra, fx.extra) {
				t.Errorf("extra channels %v, want %v", extra, fx.extra)
			}
			if m.Color != fx.color || m.ToneMapping.IntensityTarget != fx.intensity {
				t.Errorf("colour encoding %+v, intensity target %v; want %+v, %v", m.Color, m.ToneMapping.IntensityTarget, fx.color, fx.intensity)
			}
			if got := fmt.Sprintf("%x", sha256.Sum256(h.ICC)); fx.icc != "" && got != fx.icc || fx.icc == "" && h.ICC != nil {
				t.Errorf("ICC profile of SHA-256 %s, want %q", got, fx.icc)
			}
			if fx.unsupported != "" {
				return
			}

			if want := max(fx.frames, 1); len(p.frames) != want {
				t.Fatalf("%d frames, want %d", len(p.frames), want)
			}
			f := p.frames[len(p.frames)-1]
			if f.Header.Type != RegularFrame || f.Header.Encoding != fx.encoding || f.Header.Upsampling != fx.upsampling || len(f.Sections) != fx.sections {
				t.Errorf("frame of type %v, encoding %v, upsampling %d, %d sections; want a regular frame, %v, %d, %d",
					f.Header.Type, f.Header.Encoding, f.Header.Upsampling, len(f.Sections), fx.encoding, fx.upsampling, fx.sections)
			}
			// The sections lie one after another in some order, which is
			// that of the table of contents unless it is permuted. An
			// empty section starts where the next one does, so End orders
			// the two.
			sorted := slices.SortedFunc(slices.Values(f.Sections), func(a, b Section) int {
				return cmp.Or(a.Start-b.Start, a.End-b.End)
			})
			if slices.Equal(sorted, f.Sections) == fx.reordered {
				t.Errorf("sections %v, reordered %v", f.Sections, fx.reordered)
			}
			for i, s := range sorted[1:] {
				if s.Start != sorted[i].End {
					t.Errorf("sections %v do not follow one another", f.Sections)
					break
				}
			}
			if d := f.Dimensions; d.UpsampledWidth != fx.size.Width || d.UpsampledHeight != fx.size.Height {
				t.Errorf("frame of %d×%d, want the image size", d.UpsampledWidth, d.UpsampledHeight)
			}
		})
	}
}

// TestFixturesMalformed parses truncated and corrupted copies of the
// fixtures, which must return a documented error, or parse, and not
// panic; a corrupted size in the table of contents may leave data after
// the last frame. A truncated copy must return io.ErrUnexpectedEOF,
// unless it ends after what makes the file unsupported.
func TestFixturesMalformed(t *testing.T) {
	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			b := readFixture(t, fx.name)
			for _, p := range imagetest.Truncations(b) {
				_, err := parseFile(p)
				if k := errorKind(err); k != "eof" && (fx.unsupported == "" || k != "unsupported") {
					t.Errorf("%d bytes: returned %v", len(p), err)
				}
			}
			for i, m := range imagetest.Mutations(b, 1, 500) {
				_, err := parseFile(m)
				if k := errorKind(err); k != "nil" && k != "format" && k != "unsupported" && k != "eof" && err != errTrailing {
					t.Errorf("mutation %d: returned %v", i, err)
				}
			}
		})
	}
}

// fixtureCodestreams returns the codestreams of the fixtures, and the
// level of each, for the fuzz targets to start from.
func fixtureCodestreams(tb testing.TB) (codestreams [][]byte, high []bool) {
	tb.Helper()
	for _, fx := range fixtures {
		z, err := jxlcontainer.NewReader(bytes.NewReader(readFixture(tb, fx.name)), false)
		if err != nil {
			tb.Fatal(err)
		}
		cs, err := io.ReadAll(z)
		if err != nil {
			tb.Fatal(err)
		}
		codestreams = append(codestreams, cs)
		high = append(high, z.Level() == 10)
	}
	return codestreams, high
}
