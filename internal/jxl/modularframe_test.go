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
	"io"
	"math/rand/v2"
	"slices"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// groupedFrame is a Modular frame of several sections for the tests to
// write: its headers, the channels of the frame, which the sections
// code, and the transforms of LfGlobal and of each section, which the
// tests apply forward.
type groupedFrame struct {
	h *Headers
	f FrameHeader
	// chans are the channels of the frame, which DecodeModular returns.
	chans []Channel
	// global are the transforms of LfGlobal, and forward applies them
	// to the channels of the frame.
	global  []transform
	forward func([]Channel) []Channel
	// section returns the transforms of the stream of section i, in the
	// order of the table of contents, and a function that applies them
	// to its channels, or nil for none.
	section func(i int) ([]transform, func([]Channel) []Channel)
	// noTree leaves out the global tree, which every stream uses.
	noTree bool
}

// maxTestStream is the largest index of a stream that the global tree
// of groupedFrame tells apart.
const maxTestStream = 63

// streamOffset is the offset of the leaf of the global tree of
// groupedFrame that the stream of the given index reaches.
func streamOffset(stream int) int32 { return int32(stream % 8 * 4) }

// streamTree returns the global tree of groupedFrame, which tests the
// index of the stream, property 1, to reach a leaf for each index from 0
// to maxTestStream, which predicts 0 with the offset streamOffset gives,
// so that a stream decoded with another index decodes other samples.
// The nodes are in the order they are coded, breadth first.
func streamTree() []testNode {
	type node struct {
		n          testNode
		lo, hi, at int
	}
	var nodes []testNode
	queue := []node{{lo: 0, hi: maxTestStream}}
	for len(queue) > 0 {
		q := queue[0]
		queue = queue[1:]
		if q.lo == q.hi {
			l := leaf(predictorZero)
			l.offset = streamOffset(q.lo)
			nodes = append(nodes, l)
			continue
		}
		// A value above the split takes the first child.
		mid := (q.lo + q.hi) / 2
		nodes = append(nodes, split(1, int32(mid)))
		queue = append(queue, node{lo: mid + 1, hi: q.hi}, node{lo: q.lo, hi: mid})
	}
	return nodes
}

// groupedCode is the code of the leaves of the global tree of
// groupedFrame: a flat prefix code, so that each residual is below 128
// in magnitude.
var groupedCode = flatCode(maxTestStream + 1)

// sectionStream writes a Modular stream of the global tree, with the
// index stream and the transforms ts, that codes the channels coded.
func (w *bitWriter) sectionStream(stream int, ts []transform, coded []Channel) {
	w.bool(true) // use_global_tree
	w.wpHeader(nil)
	w.u32(numTransformsDist, uint32(len(ts)))
	for _, tr := range ts {
		w.modularTransform(tr)
	}
	var syms []testSymbol
	for _, c := range coded {
		if c.Width == 0 || c.Height == 0 {
			continue
		}
		for _, v := range c.Pix {
			syms = append(syms, testSymbol{value: packSigned(v - streamOffset(stream))})
		}
	}
	if len(syms) != 0 {
		w.symbols(groupedCode, syms)
	}
}

// tileOf returns the part of c from column x and row y of at most w × h
// samples.
func tileOf(c *Channel, x, y, w, h int) Channel {
	w, h = min(w, c.Width-x), min(h, c.Height-y)
	t := Channel{Width: w, Height: h, HShift: c.HShift, VShift: c.VShift, Pix: make([]int32, w*h)}
	for j := range h {
		copy(t.Pix[j*w:(j+1)*w], c.Pix[(y+j)*c.Width+x:])
	}
	return t
}

// encode writes the codestream of g, and returns it with what
// ParseHeaders and ParseFrame read of it. The global stream codes no
// channel: the first channel of each frame of the tests is larger than
// a group.
func (g *groupedFrame) encode(t testing.TB) ([]byte, *Headers, *Frame) {
	t.Helper()
	in := encodeHeaders(g.h)
	parsed, err := ParseHeaders(in, 5)
	if err != nil {
		t.Fatal(err)
	}
	d := g.f.dimensions()
	gd := int(d.GroupDim)
	coded := slices.Clone(g.chans)
	if g.forward != nil {
		coded = g.forward(coded)
	}
	if coded[0].Width <= gd && coded[0].Height <= gd {
		t.Fatal("first channel within a group")
	}

	var sections [][]byte
	var lf bitWriter
	lf.bool(true) // default LF dequantisation factors
	lf.bool(!g.noTree)
	if !g.noTree {
		if err := writeEntropyStream(&lf, numTreeContexts, treeSymbols(streamTree()), entropyOptions{}); err != nil {
			t.Fatal(err)
		}
		lf.entropyCode(groupedCode)
	}
	lf.sectionStream(0, g.global, nil)
	lf.pad()
	sections = append(sections, lf.b)

	// Each section codes, of every channel whose smaller shift is in
	// [lo, hi], the region of dim × dim at x0, y0 at its scale, in the
	// stream of the given index: after LfGlobal, one of LF coefficients,
	// one of each LF group, one of the metadata of each, which VarDCT
	// frames have, and 17 of quantisation tables come before the groups
	// of each pass (ModularStreamId::ID in libjxl's
	// lib/jxl/dec_modular.h).
	lfGroups, groups := int(d.NumLFGroups()), int(d.NumGroups())
	if 1+3*lfGroups+17+groups*int(g.f.Passes.NumPasses) > maxTestStream+1 {
		t.Fatal("too many streams for the global tree")
	}
	region := func(stream, x0, y0, dim, lo, hi int) []byte {
		var tiles []Channel
		for i := range coded {
			c := &coded[i]
			if s := min(c.HShift, c.VShift); s < lo || s > hi {
				continue
			}
			x, y := x0>>c.HShift, y0>>c.VShift
			if x >= c.Width || y >= c.Height {
				continue
			}
			tiles = append(tiles, tileOf(c, x, y, dim>>c.HShift, dim>>c.VShift))
		}
		if len(tiles) == 0 {
			return nil
		}
		ts, fwd := g.section(len(sections))
		if fwd != nil {
			tiles = fwd(tiles)
		}
		var w bitWriter
		w.sectionStream(stream, ts, tiles)
		w.pad()
		return w.b
	}
	for gy := range int(d.LFGroupsY) {
		for gx := range int(d.LFGroupsX) {
			stream := 1 + lfGroups + gy*int(d.LFGroupsX) + gx
			sections = append(sections, region(stream, gx*8*gd, gy*8*gd, 8*gd, 3, maxShift))
		}
	}
	sections = append(sections, nil) // HfGlobal
	for p := range int(g.f.Passes.NumPasses) {
		lo, hi := g.f.Passes.shifts(p)
		for gy := range int(d.GroupsY) {
			for gx := range int(d.GroupsX) {
				stream := 1 + 3*lfGroups + 17 + groups*p + gy*int(d.GroupsX) + gx
				sections = append(sections, region(stream, gx*gd, gy*gd, gd, lo, hi))
			}
		}
	}

	var w bitWriter
	w.frameHeader(&g.f, &parsed.Metadata, parsed.Size)
	sizes := make([]uint32, len(sections))
	for i, s := range sections {
		sizes[i] = uint32(len(s))
	}
	w.toc(sizes...)
	codestream := append(in, w.b...)
	for _, s := range sections {
		codestream = append(codestream, s...)
	}
	fr, err := ParseFrame(codestream, parsed.Len, parsed, 5)
	if err != nil {
		t.Fatal(err)
	}
	return codestream, parsed, fr
}

// noSectionTransforms gives no section transforms.
func noSectionTransforms(int) ([]transform, func([]Channel) []Channel) { return nil, nil }

// randomFrameChannels returns channels of the sizes and shifts of chans
// with samples in [0, 16).
func randomFrameChannels(rng *rand.Rand, chans []Channel) []Channel {
	out := make([]Channel, len(chans))
	for i, c := range chans {
		out[i] = randomChannels(rng, 1, c.Width, c.Height, 0, 16)[0]
		out[i].HShift, out[i].VShift = c.HShift, c.VShift
	}
	return out
}

// groupedFrames are the frames of several sections that the tests
// decode.
func groupedFrames(t testing.TB) map[string]*groupedFrame {
	t.Helper()
	rng := rand.New(rand.NewPCG(1, 2))
	frames := map[string]*groupedFrame{}

	// A greyscale image of 1100 × 140 in groups of 128, partial at the
	// right and bottom edges, with an alpha channel at 1:8, which is
	// shifted by 3 and coded in the two LF groups, the second partial.
	{
		h := gray()
		h.Size = Dimensions{1100, 140}
		alpha := defaultExtraChannelInfo
		alpha.DimShift = 3
		h.Metadata.ExtraChannels = []ExtraChannelInfo{alpha}
		f := defaultFrameHeader(&h.Metadata, h.Size)
		f.Encoding = Modular
		f.GroupSizeShift = 0
		frames["LF groups"] = &groupedFrame{
			h: h, f: f, section: noSectionTransforms,
			chans: randomFrameChannels(rng, []Channel{{Width: 1100, Height: 140}, {Width: 138, Height: 18, HShift: 3, VShift: 3}}),
		}
	}

	// An RGB image of 300 × 200 in YCbCr with the outer channels
	// subsampled 2 × 2, in two passes: the first codes them, and the
	// second the channel at full resolution.
	rgb := ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}
	{
		h := gray()
		h.Size = Dimensions{300, 200}
		h.Metadata.Color = rgb
		f := defaultFrameHeader(&h.Metadata, h.Size)
		f.Encoding = Modular
		f.GroupSizeShift = 0
		f.ColorTransform = ColorTransformYCbCr
		f.ChromaSubsampling = ChromaSubsampling{0, 1, 0}
		f.Filter.Gaborish = false
		f.Filter.EPFIterations = 0
		f.Passes = Passes{NumPasses: 2, Shift: []uint32{1, 0}, Downsample: []uint32{2}, LastPass: []uint32{0}}
		frames["passes"] = &groupedFrame{
			h: h, f: f, section: noSectionTransforms,
			chans: randomFrameChannels(rng, []Channel{
				{Width: 150, Height: 100, HShift: 1, VShift: 1},
				{Width: 300, Height: 200},
				{Width: 150, Height: 100, HShift: 1, VShift: 1},
			}),
		}
	}

	// The same in 4:2:2, in one pass, with the outer channels shifted
	// horizontally only.
	{
		g := *frames["passes"]
		g.f.ChromaSubsampling = ChromaSubsampling{0, 2, 0}
		g.f.Passes = Passes{NumPasses: 1, Shift: []uint32{0}}
		g.chans = randomFrameChannels(rng, []Channel{
			{Width: 150, Height: 200, HShift: 1},
			{Width: 300, Height: 200},
			{Width: 150, Height: 200, HShift: 1},
		})
		frames["4:2:2"] = &g
	}

	// An RGB image of 300 × 140 with a YCoCg RCT in LfGlobal, which every
	// group undoes after an RCT of its own, a different one in each.
	{
		h := gray()
		h.Size = Dimensions{300, 140}
		h.Metadata.Color = rgb
		f := defaultFrameHeader(&h.Metadata, h.Size)
		f.Encoding = Modular
		f.GroupSizeShift = 0
		frames["transforms"] = &groupedFrame{
			h: h, f: f,
			chans:   randomFrameChannels(rng, []Channel{{Width: 300, Height: 140}, {Width: 300, Height: 140}, {Width: 300, Height: 140}}),
			global:  []transform{{id: transformRCT, rctType: 6}},
			forward: func(c []Channel) []Channel { return forwardRCT(c, 0, 6) },
			section: func(i int) ([]transform, func([]Channel) []Channel) {
				k := 1 + i%(numRCTTypes-1)
				return []transform{{id: transformRCT, rctType: uint32(k)}}, func(c []Channel) []Channel { return forwardRCT(c, 0, k) }
			},
		}
	}
	return frames
}

func TestDecodeModularGroups(t *testing.T) {
	for name, g := range groupedFrames(t) {
		t.Run(name, func(t *testing.T) {
			codestream, h, fr := g.encode(t)
			if fr.Dimensions.NumGroups() < 2 {
				t.Fatalf("%d groups", fr.Dimensions.NumGroups())
			}
			chans, err := DecodeModular(codestream, h, fr)
			if err != nil {
				t.Fatal(err)
			}
			checkChannels(t, chans, g.chans)
		})
	}
}

// TestDecodeModularLossyGroups decodes groups.jxl, a lossy Modular frame
// of two groups in XYB, whose channels are not the samples of the image.
func TestDecodeModularLossyGroups(t *testing.T) {
	p, err := parseFile(readFixture(t, "groups.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	chans, err := DecodeModular(p.codestream, p.headers, p.frames[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(chans) != 3 {
		t.Fatalf("%d channels", len(chans))
	}
	for i, c := range chans {
		if c.Width != 129 || c.Height != 67 || len(c.Pix) != 129*67 {
			t.Errorf("channel %d of %d×%d with %d samples", i, c.Width, c.Height, len(c.Pix))
		}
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

// TestDecodeModularGroupsMalformed decodes frames of several sections
// with each section cut short, which must return io.ErrUnexpectedEOF,
// with a stream that asks for a global tree the frame does not have,
// and with transforms of a group that its channels do not have.
func TestDecodeModularGroupsMalformed(t *testing.T) {
	frames := groupedFrames(t)
	for name, g := range frames {
		t.Run(name, func(t *testing.T) {
			codestream, h, fr := g.encode(t)
			for i, sec := range fr.Sections {
				if sec.End == sec.Start {
					continue
				}
				f := *fr
				f.Sections = slices.Clone(fr.Sections)
				f.Sections[i].End--
				if _, err := DecodeModular(codestream, h, &f); !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Errorf("section %d cut short: returned %v", i, err)
				}
			}
		})
	}
	t.Run("global tree missing", func(t *testing.T) {
		g := *frames["LF groups"]
		g.noTree = true
		codestream, h, fr := g.encode(t)
		if _, err := DecodeModular(codestream, h, fr); errorKind(err) != "format" {
			t.Fatalf("returned %v, want a FormatError", err)
		}
	})
	t.Run("transform of a channel the group does not have", func(t *testing.T) {
		g := *frames["transforms"]
		g.section = func(i int) ([]transform, func([]Channel) []Channel) {
			if i == 5 {
				return []transform{{id: transformRCT, beginC: 1, rctType: 1}}, nil
			}
			return noSectionTransforms(i)
		}
		codestream, h, fr := g.encode(t)
		if _, err := DecodeModular(codestream, h, fr); errorKind(err) != "format" {
			t.Fatalf("returned %v, want a FormatError", err)
		}
	})
}

// TestDecodeModularGroupsFixturesMalformed decodes the fixtures of
// several groups with each section cut short, which must return
// io.ErrUnexpectedEOF or, for a section that codes no channels, decode,
// and corrupted, which must return a documented error or decode, and
// not panic.
func TestDecodeModularGroupsFixturesMalformed(t *testing.T) {
	for _, fx := range modularFixtures {
		b := readFixture(t, fx.name)
		p, err := parseFile(b)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.frames[0].Sections) == 1 {
			continue
		}
		t.Run(fx.name, func(t *testing.T) {
			for i, sec := range p.frames[0].Sections {
				f := *p.frames[0]
				f.Sections = slices.Clone(f.Sections)
				for end := sec.Start; end < sec.End; end += max(1, (sec.End-sec.Start)/20) {
					f.Sections[i].End = end
					if _, err := DecodeModular(p.codestream, p.headers, &f); err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Fatalf("section %d of %d of %d bytes: returned %v", i, end-sec.Start, sec.End-sec.Start, err)
					}
				}
			}
			for i, m := range imagetest.Mutations(b, 2, 300) {
				p, err := parseFile(m)
				if err != nil {
					continue
				}
				_, err = DecodeModular(p.codestream, p.headers, p.frames[0])
				if k := errorKind(err); k != "nil" && k != "format" && k != "unsupported" && k != "eof" {
					t.Errorf("mutation %d: returned %v", i, err)
				}
			}
		})
	}
}
