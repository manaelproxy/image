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
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// thumbnail is the codestream of TestThumbnail: the headers of a 120×80
// XYB image with every default, 4 bytes long.
var thumbnail = []byte{0xff, 0x0a, 0b0001_0011, 0b0000_0111}

// parseThumbnail returns the headers of thumbnail.
func parseThumbnail(t testing.TB) *Headers {
	t.Helper()
	h, err := ParseHeaders(thumbnail, 5)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// TestFrameAllDefault parses the smallest frame: a frame header with
// every default and a table of contents of one section.
func TestFrameAllDefault(t *testing.T) {
	h := parseThumbnail(t)
	// all_default = 1, no permutation, padding; then a size of 5 in the
	// 10 bits of the first distribution, padding, and the section.
	in := append(append([]byte{}, thumbnail...), 0b0000_0001, 5<<2, 0, 1, 2, 3, 4, 5, 0xee)
	f, err := ParseFrame(in, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := &Frame{
		Header: FrameHeader{
			Upsampling:     1,
			GroupSizeShift: 1,
			XQMScale:       3,
			BQMScale:       2,
			Passes:         Passes{NumPasses: 1, Shift: []uint32{0}},
			Width:          120,
			Height:         80,
			IsLast:         true,
			Filter:         defaultRestorationFilter(),
		},
		Dimensions: FrameDimensions{
			UpsampledWidth: 120, UpsampledHeight: 80,
			Width: 120, Height: 80,
			BlocksX: 15, BlocksY: 10,
			GroupDim: 256,
			GroupsX:  1, GroupsY: 1, LFGroupsX: 1, LFGroupsY: 1,
		},
		Sections: []Section{{7, 12}},
		End:      12,
	}
	if !reflect.DeepEqual(f, want) {
		t.Errorf("got  %+v\nwant %+v", f, want)
	}
}

// TestFrameHeaderBits parses a frame header built bit by bit from the
// coding of each field, rather than by the test encoder: a cropped
// Modular frame, as an encoder writes a layer that is kept for the next.
func TestFrameHeaderBits(t *testing.T) {
	h := gray()
	in := encodeHeaders(h)
	h, err := ParseHeaders(in, 5)
	if err != nil {
		t.Fatal(err)
	}
	var w bitWriter
	w.bool(false) // all_default
	w.u(2, 0)     // frame_type: Val(0)
	w.bool(true)  // Modular
	w.u(2, 0)     // flags: U64 0
	w.bool(false) // not YCbCr
	w.u(2, 0)     // upsampling: Val(1)
	w.u(2, 3)     // group_size_shift
	w.u(2, 0)     // num_passes: Val(1)
	w.bool(true)  // custom_size_or_origin
	w.u(2, 1)     // x0 = -662, packed 1323: BitsOffset(11, 256)
	w.u(11, 1323-256)
	w.u(2, 0) // y0 = -100, packed 199: Bits(8)
	w.u(8, 199)
	w.u(2, 1) // width 2048: BitsOffset(11, 256)
	w.u(11, 2048-256)
	w.u(2, 1) // height 1024
	w.u(11, 1024-256)
	w.u(2, 0)     // blend mode: Val(kReplace); no source, as the frame covers the canvas
	w.bool(false) // is_last
	w.u(2, 1)     // save_as_reference: Val(1)
	w.bool(false) // save_before_color_transform
	w.u(2, 0)     // name length: Val(0)
	w.bool(false) // restoration filter all_default
	w.bool(false) // gab
	w.u(2, 0)     // epf_iters
	w.u(2, 0)     // restoration filter extensions
	w.u(2, 0)     // extensions
	// The table of contents of 2 groups of 1024 across: LfGlobal, one LF
	// group, HfGlobal and the 2 groups.
	w.bool(false)
	w.pad()
	for _, size := range []uint32{3, 0, 1, 1023, 1024} {
		w.u32(tocDist, size)
	}
	w.pad()
	body := make([]byte, 3+1+1023+1024)
	in = append(append(in, w.b...), body...)

	f, err := ParseFrame(in, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	filter := defaultRestorationFilter()
	filter.Gaborish = false
	filter.EPFIterations = 0
	wantHeader := FrameHeader{
		Encoding:           Modular,
		ColorTransform:     ColorTransformNone,
		Upsampling:         1,
		GroupSizeShift:     3,
		XQMScale:           2,
		BQMScale:           2,
		Passes:             Passes{NumPasses: 1, Shift: []uint32{0}},
		CustomSizeOrOrigin: true,
		X0:                 -662,
		Y0:                 -100,
		Width:              2048,
		Height:             1024,
		SaveAsReference:    1,
		Filter:             filter,
	}
	if !reflect.DeepEqual(f.Header, wantHeader) {
		t.Errorf("header\n got %+v\nwant %+v", f.Header, wantHeader)
	}
	start := h.Len + len(w.b)
	wantSections := []Section{
		{start, start + 3}, {start + 3, start + 3}, {start + 3, start + 4},
		{start + 4, start + 1027}, {start + 1027, start + 2051},
	}
	if !reflect.DeepEqual(f.Sections, wantSections) || f.End != len(in) {
		t.Errorf("sections %v, end %d; want %v, %d", f.Sections, f.End, wantSections, len(in))
	}
	if f.LFGlobal() != wantSections[0] || f.LFGroup(0) != wantSections[1] || f.HFGlobal() != wantSections[2] ||
		f.HFGroup(0, 0) != wantSections[3] || f.HFGroup(0, 1) != wantSections[4] {
		t.Error("the accessors do not return the sections in the order of the table of contents")
	}
}

// defaultFrameHeader returns the header of a frame with every default, of
// an image with metadata m and frames of size image by default.
func defaultFrameHeader(m *ImageMetadata, image Dimensions) FrameHeader {
	return readFrameHeader(newBitReader([]byte{1}), m, image, false)
}

// sequence is a codestream of several frames and what ParseFrame returns
// for each.
type sequence struct {
	h      *Headers
	in     []byte
	frames []*Frame
}

// encodeSequence encodes headers h and then each frame header of fs, with
// a table of contents of as many sections as the frame has, of sizes 0,
// 1, 2... level is the level at which h is parsed back.
func encodeSequence(t testing.TB, h *Headers, level int, fs ...FrameHeader) *sequence {
	t.Helper()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, level)
	if err != nil {
		t.Fatal(err)
	}
	s := &sequence{h: parsed}
	for i := range fs {
		f := &fs[i]
		preview := i == 0 && h.Metadata.Preview != nil
		d := f.dimensions()
		sizes := make([]uint32, tocEntries(&d, f.Passes.NumPasses))
		for j := range sizes {
			sizes[j] = uint32(j % 7)
		}
		in = append(in, encodeFrame(f, parsed, preview, sizes...)...)
		fr := &Frame{Header: *f, Dimensions: d, Preview: preview, End: len(in)}
		start := len(in)
		for _, size := range sizes {
			start -= int(size)
		}
		for _, size := range sizes {
			fr.Sections = append(fr.Sections, Section{start, start + int(size)})
			start += int(size)
		}
		s.frames = append(s.frames, fr)
	}
	s.in = in
	return s
}

// sequences returns codestreams that use every part of the frame header
// syntax, within level 5.
func sequences(t testing.TB) map[string]*sequence {
	t.Helper()
	r := rich()
	r.Size = Dimensions{Width: 1000, Height: 750}
	preview := FrameHeader{
		Flags:                    FlagSkipAdaptiveLFSmoothing,
		ColorTransform:           ColorTransformYCbCr,
		ChromaSubsampling:        ChromaSubsampling{0, 1, 0},
		Upsampling:               1,
		ExtraChannelUpsampling:   []uint32{1, 2, 4, 2},
		GroupSizeShift:           1,
		XQMScale:                 2,
		BQMScale:                 2,
		Passes:                   Passes{NumPasses: 1, Shift: []uint32{0}},
		Width:                    320,
		Height:                   240,
		ExtraChannelBlending:     make([]BlendingInfo, 4),
		Timecode:                 0x01020304,
		SaveBeforeColorTransform: true,
		Name:                     "preview",
		Filter:                   defaultRestorationFilter(),
	}
	layerFilter := defaultRestorationFilter()
	layerFilter.GaborishWeights = [3][2]float32{{0.25, 0.125}, {0.5, -0.25}, {1, 0}}
	layerFilter.EPFIterations = 3
	layerFilter.EPFChannelScale = [3]float32{1, 2, 3}
	layerFilter.EPFPass1ZeroFlush = 0.5
	layerFilter.EPFPass2ZeroFlush = 0.75
	layerFilter.EPFPass0SigmaScale = 1.5
	layerFilter.EPFPass2SigmaScale = 2.5
	layerFilter.EPFBorderSADMul = 0.25
	layerFilter.EPFSigmaForModular = 0.125
	layerFilter.Extensions = 0b10
	layer := FrameHeader{
		Encoding:               Modular,
		Flags:                  FlagNoise | FlagPatches | FlagSplines,
		ColorTransform:         ColorTransformYCbCr,
		ChromaSubsampling:      ChromaSubsampling{0, 2, 0},
		Upsampling:             2,
		ExtraChannelUpsampling: []uint32{2, 4, 8, 4},
		XQMScale:               2,
		BQMScale:               2,
		Passes:                 Passes{NumPasses: 3, Shift: []uint32{2, 1, 0}, Downsample: []uint32{4, 2}, LastPass: []uint32{0, 1}},
		CustomSizeOrOrigin:     true,
		X0:                     -5,
		Y0:                     7,
		Width:                  900,
		Height:                 800,
		Blending:               BlendingInfo{Mode: BlendBlend, AlphaChannel: 1, Clamp: true, Source: 2},
		ExtraChannelBlending: []BlendingInfo{
			{Source: 1},
			{Mode: BlendMul, Clamp: true, Source: 3},
			{Mode: BlendAlphaWeightedAdd},
			{Mode: BlendAdd, Source: 1},
		},
		Timecode:        7,
		SaveAsReference: 3,
		Name:            "ü layer",
		Filter:          layerFilter,
		Extensions:      1,
	}
	lastFilter := defaultRestorationFilter()
	lastFilter.Gaborish = false
	lastFilter.EPFIterations = 1
	lastFilter.EPFSharpness = [8]float32{0, 0.125, 0.25, 0.375, 0.5, 0.625, 0.75, 0.875}
	lastFilter.EPFQuantMul = 0.5
	lastFilter.EPFPass0SigmaScale = 1
	lastFilter.EPFPass2SigmaScale = 4
	lastFilter.EPFBorderSADMul = 0.5
	last := FrameHeader{
		ColorTransform:         ColorTransformNone,
		Upsampling:             1,
		ExtraChannelUpsampling: []uint32{1, 1, 1, 2},
		GroupSizeShift:         1,
		XQMScale:               2,
		BQMScale:               2,
		Passes:                 Passes{NumPasses: 2, Shift: []uint32{1, 0}},
		Width:                  1000,
		Height:                 750,
		ExtraChannelBlending:   make([]BlendingInfo, 4),
		Duration:               7,
		Timecode:               1,
		IsLast:                 true,
		Filter:                 lastFilter,
	}

	x := xyb()
	lf := defaultFrameHeader(&x.Metadata, x.Size)
	lf.Type = LFFrame
	lf.ExtraChannelUpsampling = []uint32{8, 1}
	lf.XQMScale, lf.BQMScale = 5, 0
	lf.LFLevel = 2
	lf.IsLast = false
	lf.SaveBeforeColorTransform = true
	lf.Name = "LF"
	ref := defaultFrameHeader(&x.Metadata, x.Size)
	ref.Type = ReferenceOnly
	ref.Encoding = Modular
	ref.Upsampling = 4
	ref.ExtraChannelUpsampling = []uint32{8, 4}
	ref.XQMScale = 2
	ref.GroupSizeShift = 2
	ref.CustomSizeOrOrigin = true
	ref.Width, ref.Height = 4, 6
	ref.IsLast = false
	ref.SaveAsReference = 1
	ref.Filter.Gaborish = false
	ref.Filter.EPFIterations = 0
	final := defaultFrameHeader(&x.Metadata, x.Size)
	final.Flags = FlagUseLFFrame | FlagSkipAdaptiveLFSmoothing
	final.Blending = BlendingInfo{Mode: BlendBlend, AlphaChannel: 1, Source: 1}
	final.ExtraChannelBlending = []BlendingInfo{{}, {Mode: BlendAdd, Source: 2}}
	final.Name = "final"

	g := gray()
	only := defaultFrameHeader(&g.Metadata, g.Size)
	only.Encoding = Modular
	only.GroupSizeShift = 0
	only.Passes = Passes{
		NumPasses:  11,
		Shift:      []uint32{3, 2, 1, 0, 3, 2, 1, 0, 3, 2, 0},
		Downsample: []uint32{8, 4, 2, 1},
		LastPass:   []uint32{0, 2, 5, 7},
	}
	only.CustomSizeOrOrigin = true
	only.X0, only.Y0 = 1, -2
	only.Width, only.Height = 2, 9
	only.Blending.Source = 3

	return map[string]*sequence{
		"rich": encodeSequence(t, r, 5, preview, layer, last),
		"XYB":  encodeSequence(t, x, 5, lf, ref, final),
		"gray": encodeSequence(t, g, 5, only),
	}
}

// parseAll parses the frames of s in turn, at level.
func parseAll(s *sequence, level int) ([]*Frame, error) {
	var frames []*Frame
	offset := s.h.Len
	for range s.frames {
		f, err := ParseFrame(s.in, offset, s.h, level)
		if err != nil {
			return frames, err
		}
		frames = append(frames, f)
		offset = f.End
	}
	return frames, nil
}

func TestFrameRoundTrip(t *testing.T) {
	for name, s := range sequences(t) {
		t.Run(name, func(t *testing.T) {
			got, err := parseAll(s, 5)
			if err != nil {
				t.Fatal(err)
			}
			for i := range got {
				if !reflect.DeepEqual(got[i], s.frames[i]) {
					t.Errorf("frame %d\n got %+v\nwant %+v", i, got[i], s.frames[i])
				}
			}
			if end := got[len(got)-1].End; end != len(s.in) {
				t.Errorf("last frame ends at %d of %d", end, len(s.in))
			}
		})
	}
}

// TestFrameTruncated checks that every proper prefix of a frame returns
// io.ErrUnexpectedEOF.
func TestFrameTruncated(t *testing.T) {
	for name, s := range sequences(t) {
		offset := s.h.Len
		for i, f := range s.frames {
			for n := offset; n < f.End; n++ {
				if _, err := ParseFrame(s.in[:n], offset, s.h, 5); err != io.ErrUnexpectedEOF {
					t.Errorf("%s frame %d cut at %d of %d: %v", name, i, n, f.End, err)
				}
			}
			offset = f.End
		}
	}
}

func TestFrameDimensions(t *testing.T) {
	vardct := func(w, h uint32) FrameHeader {
		return FrameHeader{Upsampling: 1, GroupSizeShift: 1, Passes: Passes{NumPasses: 1}, Width: w, Height: h}
	}
	modular := func(shift, w, h uint32) FrameHeader {
		f := vardct(w, h)
		f.Encoding = Modular
		f.GroupSizeShift = shift
		return f
	}
	with := func(f FrameHeader, change func(f *FrameHeader)) FrameHeader {
		change(&f)
		return f
	}
	for _, c := range []struct {
		name    string
		f       FrameHeader
		want    FrameDimensions
		entries uint64
	}{
		{"one pixel", vardct(1, 1), FrameDimensions{1, 1, 1, 1, 1, 1, 256, 1, 1, 1, 1}, 1},
		{"one group", vardct(256, 256), FrameDimensions{256, 256, 256, 256, 32, 32, 256, 1, 1, 1, 1}, 1},
		{"a column more", vardct(257, 256), FrameDimensions{257, 256, 257, 256, 33, 32, 256, 2, 1, 1, 1}, 2 + 1 + 2},
		{"one LF group", vardct(2048, 2048), FrameDimensions{2048, 2048, 2048, 2048, 256, 256, 256, 8, 8, 1, 1}, 2 + 1 + 64},
		{"an LF group more", vardct(2049, 1), FrameDimensions{2049, 1, 2049, 1, 257, 1, 256, 9, 1, 2, 1}, 2 + 2 + 9},
		{"two passes", with(vardct(1, 1), func(f *FrameHeader) { f.Passes.NumPasses = 2 }),
			FrameDimensions{1, 1, 1, 1, 1, 1, 256, 1, 1, 1, 1}, 2 + 1 + 2},
		{"three passes", with(vardct(300, 10), func(f *FrameHeader) { f.Passes.NumPasses = 3 }),
			FrameDimensions{300, 10, 300, 10, 38, 2, 256, 2, 1, 1, 1}, 2 + 1 + 6},
		{"groups of 128", modular(0, 129, 128), FrameDimensions{129, 128, 129, 128, 17, 16, 128, 2, 1, 1, 1}, 2 + 1 + 2},
		{"LF groups of 128", modular(0, 1025, 1024), FrameDimensions{1025, 1024, 1025, 1024, 129, 128, 128, 9, 8, 2, 1}, 2 + 2 + 72},
		{"groups of 1024", modular(3, 1024, 1024), FrameDimensions{1024, 1024, 1024, 1024, 128, 128, 1024, 1, 1, 1, 1}, 1},
		{"a row more of 1024", modular(3, 1024, 1025), FrameDimensions{1024, 1025, 1024, 1025, 128, 129, 1024, 1, 2, 1, 1}, 2 + 1 + 2},
		{"upsampled by 2", with(vardct(512, 513), func(f *FrameHeader) { f.Upsampling = 2 }),
			FrameDimensions{512, 513, 256, 257, 32, 33, 256, 1, 2, 1, 1}, 2 + 1 + 2},
		{"upsampled by 8", with(vardct(2049, 7), func(f *FrameHeader) { f.Upsampling = 8 }),
			FrameDimensions{2049, 7, 257, 1, 33, 1, 256, 2, 1, 1, 1}, 2 + 1 + 2},
		{"4:2:0", with(vardct(17, 9), func(f *FrameHeader) { f.ChromaSubsampling = ChromaSubsampling{0, 1, 0} }),
			FrameDimensions{17, 9, 17, 9, 4, 2, 256, 1, 1, 1, 1}, 1},
		{"4:2:0 on a block boundary", with(vardct(16, 16), func(f *FrameHeader) { f.ChromaSubsampling = ChromaSubsampling{0, 1, 0} }),
			FrameDimensions{16, 16, 16, 16, 2, 2, 256, 1, 1, 1, 1}, 1},
		{"4:2:2", with(vardct(17, 9), func(f *FrameHeader) { f.ChromaSubsampling = ChromaSubsampling{0, 2, 0} }),
			FrameDimensions{17, 9, 17, 9, 4, 2, 256, 1, 1, 1, 1}, 1},
		{"4:4:0", with(vardct(17, 9), func(f *FrameHeader) { f.ChromaSubsampling = ChromaSubsampling{0, 3, 0} }),
			FrameDimensions{17, 9, 17, 9, 3, 2, 256, 1, 1, 1, 1}, 1},
		{"LF frame", with(vardct(4096, 2049), func(f *FrameHeader) { f.Type = LFFrame; f.LFLevel = 1 }),
			FrameDimensions{512, 257, 512, 257, 64, 33, 256, 2, 2, 1, 1}, 2 + 1 + 4},
		{"LF frame of level 4", with(vardct(1<<18, 1<<10), func(f *FrameHeader) { f.Type = LFFrame; f.LFLevel = 4 }),
			FrameDimensions{64, 1, 64, 1, 8, 1, 256, 1, 1, 1, 1}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := c.f.dimensions()
			if d != c.want {
				t.Errorf("got  %+v\nwant %+v", d, c.want)
			}
			if n := tocEntries(&d, c.f.Passes.NumPasses); n != c.entries {
				t.Errorf("%d sections, want %d", n, c.entries)
			}
		})
	}
}

func TestChromaSubsampling(t *testing.T) {
	for _, c := range []struct {
		s            ChromaSubsampling
		hs, vs       [3]uint
		maxHS, maxVS uint
		is444        bool
	}{
		{ChromaSubsampling{0, 0, 0}, [3]uint{}, [3]uint{}, 0, 0, true},
		{ChromaSubsampling{1, 1, 1}, [3]uint{}, [3]uint{}, 1, 1, true},
		{ChromaSubsampling{0, 1, 0}, [3]uint{1, 0, 1}, [3]uint{1, 0, 1}, 1, 1, false},
		{ChromaSubsampling{0, 2, 0}, [3]uint{1, 0, 1}, [3]uint{0, 0, 0}, 1, 0, false},
		{ChromaSubsampling{0, 3, 0}, [3]uint{0, 0, 0}, [3]uint{1, 0, 1}, 0, 1, false},
		{ChromaSubsampling{2, 3, 0}, [3]uint{0, 1, 1}, [3]uint{1, 0, 1}, 1, 1, false},
	} {
		var hs, vs [3]uint
		for i := range 3 {
			hs[i], vs[i] = c.s.HShift(i), c.s.VShift(i)
		}
		if hs != c.hs || vs != c.vs || c.s.MaxHShift() != c.maxHS || c.s.MaxVShift() != c.maxVS || c.s.Is444() != c.is444 {
			t.Errorf("%v: shifts %v %v, max %d %d, 4:4:4 %v", c.s, hs, vs, c.s.MaxHShift(), c.s.MaxVShift(), c.s.Is444())
		}
	}
}

// TestFrameSections checks the accessors of the sections of a frame of
// several LF groups and passes, and of a frame of a single section.
func TestFrameSections(t *testing.T) {
	f := &Frame{Dimensions: FrameDimensions{GroupsX: 3, GroupsY: 2, LFGroupsX: 2, LFGroupsY: 1}}
	for i := range 2 + 2 + 6*2 {
		f.Sections = append(f.Sections, Section{i, i + 1})
	}
	if f.LFGlobal().Start != 0 || f.LFGroup(0).Start != 1 || f.LFGroup(1).Start != 2 || f.HFGlobal().Start != 3 ||
		f.HFGroup(0, 0).Start != 4 || f.HFGroup(0, 5).Start != 9 || f.HFGroup(1, 0).Start != 10 || f.HFGroup(1, 5).Start != 15 {
		t.Error("sections out of the order of the table of contents")
	}
	one := &Frame{Dimensions: FrameDimensions{GroupsX: 1, GroupsY: 1, LFGroupsX: 1, LFGroupsY: 1}, Sections: []Section{{4, 9}}}
	for _, s := range []Section{one.LFGlobal(), one.LFGroup(0), one.HFGlobal(), one.HFGroup(0, 0)} {
		if s != one.Sections[0] {
			t.Errorf("got %v from a frame of one section %v", s, one.Sections[0])
		}
	}
}

// frameCodestream returns the codestream of headers h followed by one
// frame with header f and sections of the given sizes, and h parsed back
// at level 10.
func frameCodestream(t testing.TB, h *Headers, f *FrameHeader, sizes ...uint32) ([]byte, *Headers) {
	t.Helper()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, 10)
	if err != nil {
		t.Fatal(err)
	}
	return append(in, encodeFrame(f, parsed, h.Metadata.Preview != nil, sizes...)...), parsed
}

// emptySections returns the sizes of the sections of a frame with header
// f, all 0.
func emptySections(f *FrameHeader) []uint32 {
	d := f.dimensions()
	return make([]uint32, tocEntries(&d, f.Passes.NumPasses))
}

func TestFrameInvalid(t *testing.T) {
	r, g := rich(), gray()
	g.Metadata.ExtraChannels = []ExtraChannelInfo{defaultExtraChannelInfo, {Type: Depth, BitDepth: defaultBitDepth, DimShift: 1, CFAChannel: 1}}
	still := rich()
	still.Metadata.Preview = nil
	for _, c := range []struct {
		name   string
		h      *Headers
		change func(f *FrameHeader)
		want   string
	}{
		{"preview of another type", r, func(f *FrameHeader) { f.Type = ReferenceOnly }, "preview frame of type 2"},
		{"preview blended", r, func(f *FrameHeader) { f.ExtraChannelBlending[2].Mode = BlendAdd }, "preview frame that is blended"},
		{"preview cropped", r, func(f *FrameHeader) { f.CustomSizeOrOrigin = true; f.Width = 320; f.Height = 240 }, "preview frame that is blended or cropped"},
		{"undefined blend mode", g, func(f *FrameHeader) { f.Blending.Mode = 5 }, "blend mode 5"},
		{"blend mode 6", g, func(f *FrameHeader) { f.ExtraChannelBlending[1].Mode = 6 }, "blend mode 6"},
		{"alpha channel", g, func(f *FrameHeader) { f.Blending = BlendingInfo{Mode: BlendBlend, AlphaChannel: 2} }, "alpha channel 2 of 2"},
		{"extra channel upsampled less", g, func(f *FrameHeader) { f.Upsampling = 4; f.ExtraChannelUpsampling = []uint32{2, 4} }, "upsampled by 2"},
		{"extra channel upsampled by 16", g, func(f *FrameHeader) { f.ExtraChannelUpsampling = []uint32{1, 16} }, "upsampled by 16"},
		{"too many downsampling factors", g, func(f *FrameHeader) {
			f.Passes = Passes{NumPasses: 2, Shift: []uint32{0, 0}, Downsample: []uint32{4, 2, 1}, LastPass: []uint32{0, 1, 2}}
		}, "3 downsampling factors for 2 passes"},
		{"downsampling factors", g, func(f *FrameHeader) {
			f.Passes = Passes{NumPasses: 3, Shift: []uint32{0, 0, 0}, Downsample: []uint32{2, 2}, LastPass: []uint32{0, 1}}
		}, "do not decrease"},
		{"last passes", g, func(f *FrameHeader) {
			f.Passes = Passes{NumPasses: 3, Shift: []uint32{0, 0, 0}, Downsample: []uint32{4, 2}, LastPass: []uint32{1, 1}}
		}, "do not increase"},
		{"last pass", g, func(f *FrameHeader) {
			f.Passes = Passes{NumPasses: 3, Shift: []uint32{0, 0, 0}, Downsample: []uint32{4}, LastPass: []uint32{3}}
		}, "last pass 3 of 3 passes"},
		{"zero width", g, func(f *FrameHeader) { f.CustomSizeOrOrigin = true; f.Width = 0; f.Height = 5 }, "frame of 0×5"},
		{"zero height", g, func(f *FrameHeader) {
			f.Type = ReferenceOnly
			f.IsLast = false
			f.CustomSizeOrOrigin = true
			f.Height = 0
		}, "frame of 3×0"},
		{"small reference after the colour transform", g, func(f *FrameHeader) {
			f.Type = ReferenceOnly
			f.IsLast = false
			f.CustomSizeOrOrigin = true
			f.Width, f.Height = 3, 4
		}, "reference frame of 3×4"},
		{"Gabor-like weights", g, func(f *FrameHeader) {
			f.Filter.GaborishWeights = [3][2]float32{{0.125, 0.0625}, {-0.125, -0.125}, {0, 0}}
		}, "channel 1 sum to 0"},
		{"Modular sigma", g, func(f *FrameHeader) { f.Encoding = Modular; f.Filter.EPFSigmaForModular = 0 }, "EPF sigma 0"},
		{"negative Modular sigma", g, func(f *FrameHeader) { f.Encoding = Modular; f.Filter.EPFSigmaForModular = -1 }, "EPF sigma -1"},
		{"subsampled with LF smoothing", still, func(f *FrameHeader) {
			f.ColorTransform = ColorTransformYCbCr
			f.ChromaSubsampling = ChromaSubsampling{0, 1, 0}
		}, "chroma subsampling with adaptive LF smoothing"},
	} {
		t.Run(c.name, func(t *testing.T) {
			image := c.h.Size
			if c.h.Metadata.Preview != nil {
				image = *c.h.Metadata.Preview
			}
			f := defaultFrameHeader(&c.h.Metadata, image)
			c.change(&f)
			in, h := frameCodestream(t, c.h, &f, 0)
			_, err := ParseFrame(in, h.Len, h, 10)
			var fe FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want a FormatError with %q", err, c.want)
			}
		})
	}
}

func TestFrameUnsupported(t *testing.T) {
	r := rich()
	r.Metadata.Preview = nil
	next := defaultFrameHeader(&r.Metadata, r.Size)
	next.Duration = 1
	next.IsLast = false
	// A displayed frame of an animation that is not the last is parsed,
	// as are a frame of no duration, a layer, and the last frame.
	for _, change := range []func(f *FrameHeader){
		func(f *FrameHeader) {},
		func(f *FrameHeader) { f.Duration = 0 },
		func(f *FrameHeader) { f.IsLast = true },
	} {
		f := next
		change(&f)
		in, h := frameCodestream(t, r, &f, emptySections(&f)...)
		if _, err := ParseFrame(in, h.Len, h, 10); err != nil {
			t.Errorf("duration %d, last %v: %v", f.Duration, f.IsLast, err)
		}
	}

	g := gray()
	// A frame larger than the level allows the image to be: wider, or of
	// more pixels, and as an LF frame of an image at the limits. Its
	// upsampled size is checked, which the channels it codes at a lower
	// resolution are upsampled to.
	for _, c := range []struct {
		w, h  uint32
		level int
		up    uint32
	}{
		{1<<18 + 1, 1, 5, 1}, {1 << 18, 1<<10 + 1, 5, 1}, {1<<30 + 1, 1, 10, 1}, {1 << 20, 1<<20 + 1, 10, 1},
		{1<<18 + 1, 1, 5, 2}, {1 << 18, 1<<10 + 1, 5, 8}, {1<<30 + 1, 1, 10, 8}, {1 << 20, 1<<20 + 1, 10, 4},
	} {
		big := defaultFrameHeader(&g.Metadata, g.Size)
		big.Encoding = Modular
		big.CustomSizeOrOrigin = true
		big.Width, big.Height = c.w, c.h
		big.Upsampling = c.up
		in, h := frameCodestream(t, g, &big, 0)
		_, err := ParseFrame(in, h.Len, h, c.level)
		if _, ok := err.(UnsupportedError); !ok || !strings.Contains(err.Error(), fmt.Sprintf("frame of %d×%d", c.w, c.h)) {
			t.Errorf("%d×%d upsampled by %d at level %d: %v", c.w, c.h, c.up, c.level, err)
		}
	}
}

// TestFrameLevel10 checks that a frame larger than level 5 allows is read
// at level 10.
// TestFramePermutedTOC reads a table of contents with a permutation:
// section i is the one stored at the position the permutation gives.
func TestFramePermutedTOC(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	f.Encoding = Modular
	f.GroupSizeShift = 0
	f.CustomSizeOrOrigin = true
	f.Width, f.Height = 300, 200
	in := encodeHeaders(g)
	h, err := ParseHeaders(in, 5)
	if err != nil {
		t.Fatal(err)
	}
	n := len(emptySections(&f))
	if n != 1+1+1+6 {
		t.Fatalf("%d sections", n)
	}
	perm := []uint32{3, 0, 8, 1, 7, 2, 6, 4, 5}
	write := func(perm []uint32, sections bool) []byte {
		var w bitWriter
		w.frameHeader(&f, &h.Metadata, g.Size)
		w.bool(true)
		w.permutation(perm)
		w.pad()
		for i := range n {
			w.u32(tocDist, uint32(i+1))
		}
		w.pad()
		if sections {
			for i := range n {
				for range i + 1 {
					w.u(8, uint64(i))
				}
			}
		}
		return append(slices.Clone(in), w.b...)
	}
	cs := write(perm, true)
	fr, err := ParseFrame(cs, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	for i, s := range fr.Sections {
		if s.End-s.Start != int(perm[i])+1 || cs[s.Start] != byte(perm[i]) {
			t.Errorf("section %d is %v, want the one stored at %d", i, s, perm[i])
		}
	}
	if fr.End != len(cs) {
		t.Errorf("End %d of %d", fr.End, len(cs))
	}

	// A permutation without the bits of the sizes after it ends early,
	// and one whose Lehmer code exceeds the elements left is malformed.
	if _, err := ParseFrame(write(perm, false)[:len(in)+20], h.Len, h, 5); err != io.ErrUnexpectedEOF {
		t.Errorf("cut short: %v", err)
	}
	var w bitWriter
	w.frameHeader(&f, &h.Metadata, g.Size)
	w.bool(true)
	w.flatStream(permutationContexts, 2, 9)
	w.u(64, 0)
	w.u(64, 0)
	if _, err := ParseFrame(append(slices.Clone(in), w.b...), h.Len, h, 5); !isFormatError(err) {
		t.Errorf("Lehmer code past the elements: %v", err)
	}
}

func TestFrameLevel10(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	f.Encoding = Modular
	f.GroupSizeShift = 3
	f.CustomSizeOrOrigin = true
	f.Width, f.Height = 1<<18+1, 1
	sizes := emptySections(&f)
	if len(sizes) != 2+33+257 {
		t.Fatalf("%d sections", len(sizes))
	}
	in, h := frameCodestream(t, g, &f, sizes...)
	fr, err := ParseFrame(in, h.Len, h, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(fr.Sections) != len(sizes) || fr.End != len(in) {
		t.Errorf("%d sections ending at %d of %d", len(fr.Sections), fr.End, len(in))
	}
	if _, err := ParseFrame(in, h.Len, h, 5); err == nil {
		t.Error("read at level 5")
	}
}

// TestFrameTOCBudget checks that a table of contents is not allocated
// before its bits are known to be present: a frame of 2^28 pixels in
// groups of 128 has 16642 sections, which take at least 24963 bytes.
func TestFrameTOCBudget(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	f.Encoding = Modular
	f.GroupSizeShift = 0
	f.CustomSizeOrOrigin = true
	f.Width, f.Height = 1<<18, 1<<10
	in, h := frameCodestream(t, g, &f)
	in = append(in, make([]byte, 24000)...)
	allocs := testing.AllocsPerRun(10, func() {
		if _, err := ParseFrame(in, h.Len, h, 5); err != io.ErrUnexpectedEOF {
			t.Errorf("got %v", err)
		}
	})
	if allocs > 4 {
		t.Errorf("%v allocations", allocs)
	}
}

// TestFrameSectionsPastEnd checks that sections longer than what is left
// of the codestream, up to the largest size, end it early.
func TestFrameSectionsPastEnd(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	for _, size := range []uint32{1, 1<<30 - 1 + 4211712} {
		in := encodeHeaders(g)
		h, err := ParseHeaders(in, 5)
		if err != nil {
			t.Fatal(err)
		}
		var w bitWriter
		w.frameHeader(&f, &h.Metadata, g.Size)
		w.toc(size)
		in = append(in, w.b...)
		if _, err := ParseFrame(in, h.Len, h, 5); err != io.ErrUnexpectedEOF {
			t.Errorf("section of %d bytes: %v", size, err)
		}
	}
}

// TestFrameSectionsPast32Bits checks five sections, each of one byte in
// the codestream, whose sizes add up to more than 2^31 or 2^32 bytes,
// which an int of 32 bits would turn negative or truncate: twice the
// largest size, four times it, and sums of 2^31 + 5 and 2^32 + 5, the
// latter of which a sum truncated to 32 bits takes for the 5 bytes that
// are there. Sizes of 1 each, which the codestream holds, are read.
func TestFrameSectionsPast32Bits(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	f.Encoding = Modular
	f.GroupSizeShift = 0
	f.CustomSizeOrOrigin = true
	f.Width, f.Height = 256, 1
	if d := f.dimensions(); tocEntries(&d, f.Passes.NumPasses) != 5 {
		t.Fatalf("%d sections, want 5", tocEntries(&d, f.Passes.NumPasses))
	}
	head := encodeHeaders(g)
	h, err := ParseHeaders(head, 5)
	if err != nil {
		t.Fatal(err)
	}
	const most = maxSectionSize
	for _, sizes := range [][]uint32{
		{1, 1, 1, 1, 1},
		{most, most, 1, 1, 1},
		{most, most, most, most, 1},
		{1, most, 1<<31 + 2 - most, 1, 1},
		{1, most, most, most, 1<<32 + 4 - 3*most},
	} {
		var w bitWriter
		w.frameHeader(&f, &h.Metadata, g.Size)
		w.toc(sizes...)
		in := append(append(slices.Clip(head), w.b...), 0, 1, 2, 3, 4)
		var sum uint64
		for _, s := range sizes {
			sum += uint64(s)
		}
		fr, err := ParseFrame(in, h.Len, h, 5)
		switch {
		case sum == 5 && err != nil:
			t.Errorf("sections of 1 byte: %v", err)
		case sum == 5 && fr.End != len(in):
			t.Errorf("sections of 1 byte end at %d, want %d", fr.End, len(in))
		case sum != 5 && err != io.ErrUnexpectedEOF:
			t.Errorf("sections of %v bytes, %d in all: %v", sizes, sum, err)
		}
	}
}

func TestFramePadding(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	in, h := frameCodestream(t, g, &f, 1)
	var w bitWriter
	w.frameHeader(&f, &h.Metadata, g.Size)
	afterPermutation := h.Len + int(w.n/8)
	bit := w.n % 8 // the permutation bit
	if bit == 7 {
		t.Fatal("no padding after the permutation bit")
	}
	bad := append([]byte{}, in...)
	bad[afterPermutation] |= 1 << (bit + 1)
	if _, err := ParseFrame(bad, h.Len, h, 5); err == nil || !strings.Contains(err.Error(), "padding") {
		t.Errorf("padding after the permutation bit: %v", err)
	}
	// The size of 1 takes 12 bits, followed by 4 bits of padding.
	bad = append([]byte{}, in...)
	bad[len(in)-2] |= 0x80
	if _, err := ParseFrame(bad, h.Len, h, 5); err == nil || !strings.Contains(err.Error(), "padding") {
		t.Errorf("padding after the sizes: %v", err)
	}
}

func TestFrameOffset(t *testing.T) {
	h := parseThumbnail(t)
	in := append(append([]byte{}, thumbnail...), 0b0000_0001, 0, 0)
	for _, offset := range []int{-1, 0, 3, len(in) + 1} {
		if _, err := ParseFrame(in, offset, h, 5); err == nil {
			t.Errorf("offset %d accepted", offset)
		}
	}
	if _, err := ParseFrame(in, len(in), h, 5); err != io.ErrUnexpectedEOF {
		t.Errorf("offset at the end: %v", err)
	}
	if _, err := ParseFrame(in, h.Len, h, 7); err == nil {
		t.Error("level 7 accepted")
	}
}

func TestPassShifts(t *testing.T) {
	for _, tt := range []struct {
		p    Passes
		want [][2]int
	}{
		{Passes{NumPasses: 1}, [][2]int{{0, 2}}},
		{Passes{NumPasses: 2, Downsample: []uint32{2}, LastPass: []uint32{0}}, [][2]int{{1, 2}, {0, 0}}},
		// A pass that completes no downsampling factor codes none of the
		// shifts of the groups, and the last codes those left.
		{Passes{NumPasses: 3, Downsample: []uint32{8}, LastPass: []uint32{0}}, [][2]int{{3, 2}, {3, 2}, {0, 2}}},
		{
			Passes{NumPasses: 4, Downsample: []uint32{4, 2}, LastPass: []uint32{0, 2}},
			[][2]int{{2, 2}, {2, 1}, {1, 1}, {0, 0}},
		},
	} {
		for p, want := range tt.want {
			if lo, hi := tt.p.shifts(p); lo != want[0] || hi != want[1] {
				t.Errorf("%+v: pass %d codes shifts %d to %d, want %d to %d", tt.p, p, lo, hi, want[0], want[1])
			}
		}
	}
}

// TestParseFrameHeader checks that ParseFrameHeader reads what ParseFrame
// reads of each frame without its sections, the bytes that the header
// and the table of contents take and those of the sections, and that it
// returns io.ErrUnexpectedEOF for data that end before the table of
// contents does, in the frame header or in the table of contents, but
// not for data that end in the sections.
func TestParseFrameHeader(t *testing.T) {
	for name, s := range sequences(t) {
		t.Run(name, func(t *testing.T) {
			offset := s.h.Len
			for i, want := range s.frames {
				data := s.in[offset:want.End]
				fr, headerLen, sectionsLen, err := ParseFrameHeader(data, want.Preview, s.h, 5)
				if err != nil {
					t.Fatalf("frame %d: %v", i, err)
				}
				start := want.End
				for _, sec := range want.Sections {
					start = min(start, sec.Start)
				}
				if !reflect.DeepEqual(fr.Header, want.Header) || fr.Dimensions != want.Dimensions || fr.Preview != want.Preview || fr.Sections != nil {
					t.Errorf("frame %d\n got %+v\nwant %+v without its sections", i, fr, want)
				}
				if offset+headerLen != start || uint64(want.End-start) != sectionsLen {
					t.Errorf("frame %d: %d bytes of header and %d of sections, want %d and %d", i, headerLen, sectionsLen, start-offset, want.End-start)
				}
				for n := range headerLen {
					if _, _, _, err := ParseFrameHeader(data[:n], want.Preview, s.h, 5); err != io.ErrUnexpectedEOF {
						t.Errorf("frame %d cut at %d of %d bytes of header: %v", i, n, headerLen, err)
					}
				}
				if _, n, _, err := ParseFrameHeader(data[:headerLen], want.Preview, s.h, 5); err != nil || n != headerLen {
					t.Errorf("frame %d without its sections: %d bytes, %v", i, n, err)
				}
				offset = want.End
			}
		})
	}
}

// TestParseFrameHeaderPermuted checks that ParseFrameHeader reads a
// permuted table of contents, and returns io.ErrUnexpectedEOF for one
// cut short in the permutation and in the sizes.
func TestParseFrameHeaderPermuted(t *testing.T) {
	g := gray()
	f := defaultFrameHeader(&g.Metadata, g.Size)
	f.Encoding = Modular
	f.GroupSizeShift = 0
	f.CustomSizeOrOrigin = true
	f.Width, f.Height = 300, 200
	in := encodeHeaders(g)
	h, err := ParseHeaders(in, 5)
	if err != nil {
		t.Fatal(err)
	}
	n := len(emptySections(&f))
	var w bitWriter
	w.frameHeader(&f, &h.Metadata, g.Size)
	w.bool(true)
	w.permutation([]uint32{3, 0, 8, 1, 7, 2, 6, 4, 5})
	w.pad()
	for i := range n {
		w.u32(tocDist, uint32(i+1))
	}
	w.pad()
	header := w.b
	_, headerLen, sectionsLen, err := ParseFrameHeader(header, false, h, 5)
	if err != nil || headerLen != len(header) || sectionsLen != uint64(n*(n+1)/2) {
		t.Fatalf("ParseFrameHeader = %d, %d, %v, want %d, %d", headerLen, sectionsLen, err, len(header), n*(n+1)/2)
	}
	for k := range len(header) {
		if _, _, _, err := ParseFrameHeader(header[:k], false, h, 5); err != io.ErrUnexpectedEOF {
			t.Errorf("cut at %d of %d bytes: %v", k, len(header), err)
		}
	}
}
