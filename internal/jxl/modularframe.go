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
	"math/bits"
	"slices"
)

// numQuantTables is the number of quantisation tables of a VarDCT frame,
// each of which has a Modular stream in HfGlobal that the indices of the
// streams of the groups count (kNumQuantTables in libjxl's
// lib/jxl/quant_weights.h).
const numQuantTables = 17

// ungrouped is the group size given to decodeModular for the stream of
// a section, larger than any channel it codes, so that it codes every
// channel (the default max_chan_size of ModularOptions in libjxl's
// lib/jxl/modular/options.h).
const ungrouped = 1<<24 - 1

// almostZero is the smallest LF dequantisation factor that libjxl's
// decoder accepts (kAlmostZero in lib/jxl/quant_weights.cc).
const almostZero = 1e-8

// DecodeModular decodes the channels of the Modular frame fr, which
// ParseFrame read from codestream for the image of headers h: the colour
// channels, one for a greyscale image that is not XYB encoded and three
// otherwise, at the size at which they are coded and at the scale of
// their chroma subsampling, and then each extra channel at its
// upsampling (Sneyers et al. 2025, Sections 2.3.2 and 5;
// ModularFrameDecoder::DecodeGlobalInfo in libjxl's
// lib/jxl/dec_modular.cc). The samples are those of the Modular image,
// before the colour transform of the frame and its other stages: for a
// frame that is losslessly coded without XYB, they are the samples of
// the image.
//
// The channels are coded in sections (Section 9.1.1; DecodeGlobalInfo
// and DecodeGroup in lib/jxl/dec_modular.cc): LfGlobal codes those that
// fit in a group, each LF group the rest of those shifted by 3 or more
// both ways, and each group, in the pass that their shift selects, the
// others, each section a Modular stream with transforms of its own,
// which are undone before its channels are copied into those of the
// frame. The transforms of LfGlobal are undone once every section is
// decoded.
//
// It returns a FormatError for a malformed stream, io.ErrUnexpectedEOF
// when a section ends early, and an UnsupportedError for a frame that
// the package cannot decode yet: a VarDCT frame and one with patches,
// splines or noise.
func DecodeModular(codestream []byte, h *Headers, fr *Frame) ([]Channel, error) {
	f := &fr.Header
	d := &fr.Dimensions
	if f.Encoding != Modular {
		return nil, UnsupportedError("VarDCT frame")
	}
	switch {
	case f.Flags&FlagPatches != 0:
		return nil, UnsupportedError("patches")
	case f.Flags&FlagSplines != 0:
		return nil, UnsupportedError("splines")
	case f.Flags&FlagNoise != 0:
		return nil, UnsupportedError("noise")
	}
	r, err := sectionReader(codestream, fr.LFGlobal())
	if err != nil {
		return nil, err
	}

	// LfGlobal starts with the features that the flags exclude, and then
	// the dequantisation factors of the LF image (DequantMatrices::DecodeDC
	// in lib/jxl/quant_weights.cc), which a Modular frame has too: an
	// all_default bit, or an F16 for each channel, which is divided by
	// 128 and must be positive.
	if !r.bool() {
		for range 3 {
			if v := r.f16(); r.err == nil && v*(1.0/128) < almostZero {
				r.invalid("LF dequantisation factor %g", v)
			}
		}
	}

	m := &h.Metadata
	numColor := 3
	if m.Color.ColorSpace == Gray && f.ColorTransform == ColorTransformNone {
		numColor = 1
	}
	chans := make([]Channel, numColor+len(m.ExtraChannels))
	for c := range numColor {
		ch := &chans[c]
		if f.ColorTransform == ColorTransformYCbCr {
			ch.HShift, ch.VShift = int(f.ChromaSubsampling.HShift(c)), int(f.ChromaSubsampling.VShift(c))
		}
		ch.Width = int(divCeil(uint64(d.Width), 1<<ch.HShift))
		ch.Height = int(divCeil(uint64(d.Height), 1<<ch.VShift))
	}
	for i, up := range f.ExtraChannelUpsampling {
		ch := &chans[numColor+i]
		ch.Width = int(divCeil(uint64(d.UpsampledWidth), uint64(up)))
		ch.Height = int(divCeil(uint64(d.UpsampledHeight), uint64(up)))
		ch.HShift = bits.Len32(up) - bits.Len32(f.Upsampling)
		ch.VShift = ch.HShift
	}

	// The global tree of the frame, if it has one, bounded by 1024 nodes
	// more than a sixteenth of the samples of its channels at the size of
	// the frame.
	var tree []maNode
	var code *entropyCode
	if r.bool() {
		samples := uint64(d.Width) * uint64(d.Height) * uint64(len(chans))
		if tree, code = readTree(r, min(maxTreeSize, 1024+samples/16)); tree == nil {
			return nil, r.err
		}
	}
	if r.err != nil {
		return nil, r.err
	}
	sizes := slices.Clone(chans)
	mi := newModularImage(chans, int(m.BitDepth.BitsPerSample))
	gh := decodeModular(r, mi, 0, int(d.GroupDim), tree, code)
	if r.err != nil {
		return nil, r.err
	}
	sd := &sectionDecoder{codestream: codestream, fr: fr, global: r, image: mi, tree: tree, code: code}
	if err := sd.decodeGroups(); err != nil {
		return nil, err
	}
	// libjxl's decoder moves the transforms of LfGlobal into the groups
	// when they are a single RCT, no channel is coded in LfGlobal and
	// every channel has the same shifts, and undoes the RCT in each group
	// (DecodeGlobalInfo). An RCT changes each sample from those at the
	// same position in the other channels, so undoing it here gives the
	// same samples.
	mi.undoAll(r, gh.transforms, &gh.wp)
	if r.err != nil {
		return nil, r.err
	}
	if err := mi.checkUndone(sizes); err != nil {
		return nil, err
	}
	return mi.chans, nil
}

// checkUndone returns a FormatError unless the transforms, undone, gave
// back channels of the sizes of chans, whose shifts they keep.
func (m *modularImage) checkUndone(chans []Channel) error {
	if len(m.chans) != len(chans) || m.nbMeta != 0 {
		return FormatError("Modular transforms do not undo to the channels of the frame")
	}
	for i, c := range m.chans {
		s := chans[i]
		if c.Width != s.Width || c.Height != s.Height {
			return FormatError(fmt.Sprintf("Modular channel %d of %d×%d, not %d×%d", i, c.Width, c.Height, s.Width, s.Height))
		}
		m.chans[i].HShift, m.chans[i].VShift = s.HShift, s.VShift
	}
	return nil
}

// sectionReader returns a reader of section sec of codestream.
func sectionReader(codestream []byte, sec Section) (*bitReader, error) {
	if sec.Start < 0 || sec.Start > sec.End || sec.End > len(codestream) {
		return nil, errors.New("jxl: section outside the codestream")
	}
	return newBitReader(codestream[sec.Start:sec.End]), nil
}

// sectionDecoder decodes the channels of a Modular frame that its LF
// groups and groups code, into the channels of image, which LfGlobal
// coded the rest of with global, whose global tree and entropy code are
// tree and code.
type sectionDecoder struct {
	codestream []byte
	fr         *Frame
	global     *bitReader
	image      *modularImage
	tree       []maNode
	code       *entropyCode
	// first is the first channel that the groups code.
	first int
	// tiles are the channels that the sections decoded, until they are
	// copied into the channels of the frame.
	tiles []tile
}

// A tile is the part of channel c of the frame, from column x and row y,
// that a section decoded.
type tile struct {
	c, x, y int
	pix     Channel
}

// decodeGroups decodes the LF groups and then the groups of each pass,
// and copies the channels that they decode into those of the frame
// (ProcessDCGroup and ProcessACGroup in libjxl's lib/jxl/dec_frame.cc).
// HfGlobal codes nothing of a Modular frame. Each section is a Modular
// stream of its own, whose index among the streams of the frame
// (ModularStreamId::ID in lib/jxl/dec_modular.h) counts, after
// LfGlobal, a stream of the LF coefficients, one of each LF group and
// one of the metadata of the blocks of each LF group, which VarDCT
// frames have, one for each quantisation table, and then the groups of
// each pass in turn.
//
// Nothing is allocated for a section before its stream is decoded, and
// the channels of the frame are allocated once every section is, so
// that a codestream that ends early, or a malformed section, takes no
// more than the sections before it decoded. A channel or part of one
// that no section codes is 0, as in libjxl.
func (s *sectionDecoder) decodeGroups() error {
	d := &s.fr.Dimensions
	gd := int(d.GroupDim)
	s.first = s.image.firstGroupChannel(gd)
	if s.first == len(s.image.chans) {
		return nil
	}
	lfGroups, groups := d.NumLFGroups(), d.NumGroups()
	for g := range lfGroups {
		gx, gy := int(g%uint64(d.LFGroupsX)), int(g/uint64(d.LFGroupsX))
		stream := 1 + lfGroups + g
		if err := s.decodeGroup(s.fr.LFGroup(int(g)), gx*8*gd, gy*8*gd, 8*gd, 3, maxShift, stream); err != nil {
			return err
		}
	}
	passes := &s.fr.Header.Passes
	for p := range int(passes.NumPasses) {
		lo, hi := passes.shifts(p)
		for g := range groups {
			gx, gy := int(g%uint64(d.GroupsX)), int(g/uint64(d.GroupsX))
			stream := 1 + 3*lfGroups + numQuantTables + groups*uint64(p) + g
			if err := s.decodeGroup(s.fr.HFGroup(p, int(g)), gx*gd, gy*gd, gd, lo, hi, stream); err != nil {
				return err
			}
		}
	}
	s.assemble()
	return nil
}

// decodeGroup decodes the section sec, whose stream has the given index,
// of the region of dim × dim samples from column x0 and row y0 of the
// frame, which codes the channels from the first that the groups code
// whose smaller shift is at least lo and at most hi (DecodeGroup in
// lib/jxl/dec_modular.cc). Each takes the region at its own scale,
// clipped to the channel, and none if the region leaves it none. The
// stream must decode to the channels of these sizes once its
// transforms are undone. A section with no channels to code is not read.
func (s *sectionDecoder) decodeGroup(sec Section, x0, y0, dim, lo, hi int, stream uint64) error {
	chans, tiles := sectionTiles(s.image.chans, s.first, x0, y0, dim, lo, hi)
	if len(chans) == 0 {
		return nil
	}
	// A frame of one section codes its sections one after another in it.
	r := s.global
	if len(s.fr.Sections) > 1 {
		var err error
		if r, err = sectionReader(s.codestream, sec); err != nil {
			return err
		}
	}
	sizes := slices.Clone(chans)
	m := newModularImage(chans, s.image.bitDepth)
	// libjxl's decoder keeps the index of the stream, property 1, in 32
	// bits.
	gh := decodeModular(r, m, int32(stream), ungrouped, s.tree, s.code)
	if r.err != nil {
		return r.err
	}
	if m.undoAll(r, gh.transforms, &gh.wp); r.err != nil {
		return r.err
	}
	if err := m.checkUndone(sizes); err != nil {
		return err
	}
	for i := range tiles {
		if c := m.chans[i]; len(c.Pix) != c.Width*c.Height {
			return FormatError(fmt.Sprintf("Modular channel %d of a section not decoded", i))
		}
		tiles[i].pix = m.chans[i]
	}
	s.tiles = append(s.tiles, tiles...)
	return nil
}

// sectionTiles returns the channels that the section of the region of
// dim × dim samples from column x0 and row y0 of the frame codes, of the
// channels of the frame chans from first whose smaller shift is at least
// lo and at most hi, without their samples, and where each lies in the
// channel of the frame. Each takes the region at its own scale, clipped
// to the channel, and none if the region leaves it none.
func sectionTiles(chans []Channel, first, x0, y0, dim, lo, hi int) ([]Channel, []tile) {
	var out []Channel
	var tiles []tile
	for c := first; c < len(chans); c++ {
		fc := &chans[c]
		// A channel that the groups code is shifted by 0 or more, and by
		// at most maxShift.
		hs, vs := fc.HShift, fc.VShift
		if hs < 0 || vs < 0 || hs > maxShift || vs > maxShift {
			continue
		}
		if sh := min(hs, vs); sh < lo || sh > hi {
			continue
		}
		x, y := x0>>hs, y0>>vs
		w, h := clipped(x, dim>>hs, fc.Width), clipped(y, dim>>vs, fc.Height)
		if w == 0 || h == 0 {
			continue
		}
		out = append(out, Channel{Width: w, Height: h, HShift: hs, VShift: vs})
		tiles = append(tiles, tile{c: c, x: x, y: y})
	}
	return out, tiles
}

// clipped returns the size of the part from at of a span of size n that
// lies within a channel of size end (Rect in libjxl's lib/jxl/image.h).
func clipped(at, n, end int) int {
	if at >= end {
		return 0
	}
	return min(n, end-at)
}

// assemble allocates each channel that the groups code and copies into
// it the tiles of it that the sections decoded, releasing them.
func (s *sectionDecoder) assemble() {
	slices.SortStableFunc(s.tiles, func(a, b tile) int { return a.c - b.c })
	t := s.tiles
	for c := s.first; c < len(s.image.chans); c++ {
		fc := &s.image.chans[c]
		if fc.Width != 0 && fc.Height != 0 {
			fc.Pix = make([]int32, fc.Width*fc.Height)
		}
		for len(t) > 0 && t[0].c == c {
			p := &t[0].pix
			for y := range p.Height {
				copy(fc.Pix[(t[0].y+y)*fc.Width+t[0].x:], p.Pix[y*p.Width:(y+1)*p.Width])
			}
			p.Pix = nil
			t = t[1:]
		}
	}
	s.tiles = nil
}
