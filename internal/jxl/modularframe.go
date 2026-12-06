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
// which are drawn from earlier frames, splines, which Decode draws, or
// noise.
func DecodeModular(codestream []byte, h *Headers, fr *Frame) ([]Channel, error) {
	switch {
	case fr.Header.Flags&FlagPatches != 0:
		return nil, UnsupportedError("patches")
	case fr.Header.Flags&FlagSplines != 0:
		return nil, UnsupportedError("splines")
	}
	chans, _, err := decodeModularFrame(codestream, h, fr, nil)
	return chans, err
}

// decodeModularFrame decodes the channels of the Modular frame fr as
// DecodeModular does, and returns with them what LfGlobal codes besides:
// the dequantisation factors of the LF image, which scale the channels of
// an XYB frame, and the patch dictionary of a frame with patches, drawn
// from the frames that refs holds, which readLFGlobal checks.
func decodeModularFrame(codestream []byte, h *Headers, fr *Frame, refs *[4]reference) ([]Channel, *lfGlobal, error) {
	if fr.Header.Encoding != Modular {
		return nil, nil, UnsupportedError("VarDCT frame")
	}
	g, err := readLFGlobal(codestream, h, fr, refs)
	if err != nil {
		return nil, nil, err
	}
	sd := g.modular
	if err := sd.decodeGroups(); err != nil {
		return nil, nil, err
	}
	chans, err := sd.finish()
	return chans, g, err
}

// lfGlobal is what the LfGlobal section of a frame codes (Sneyers et al.
// 2025, Section 9.1.1; FrameDecoder::ProcessDCGlobal in libjxl's
// lib/jxl/dec_frame.cc).
type lfGlobal struct {
	// lfFactors are the dequantisation factors of the LF image of each
	// of X, Y and B (DequantMatrices::DCQuants in
	// lib/jxl/quant_weights.h), which a Modular frame codes too.
	lfFactors [3]float32
	// The fields of a VarDCT frame (DecodeGlobalDCInfo in
	// lib/jxl/dec_frame.cc).
	quant    quantizer
	blockCtx blockContextMap
	cfl      colorCorrelation
	// modular decodes the Modular channels of the frame, of which
	// LfGlobal codes the global tree and stream: the extra channels, and
	// in a Modular frame the colour channels before them.
	modular *sectionDecoder
	// patches is the patch dictionary of a frame with patches, and nil
	// otherwise. splines is the draw cache of a frame with splines.
	patches *patchDictionary
	splines *splines
}

// defaultLFFactors are the dequantisation factors of the LF image that
// a frame has unless it codes others (kDCQuant in libjxl's
// lib/jxl/quant_weights.h).
var defaultLFFactors = [3]float32{1.0 / 4096, 1.0 / 512, 1.0 / 256}

// readLFGlobal reads the LfGlobal section of frame fr of codestream, for
// the image of headers h, and the global Modular stream at its end
// (ProcessDCGlobal and ModularFrameDecoder::DecodeGlobalInfo in libjxl's
// lib/jxl/dec_frame.cc and lib/jxl/dec_modular.cc). The reader of the
// section is kept in the sectionDecoder that it returns, for a frame of
// a single section, which codes the other sections after it.
//
// LfGlobal codes the patch dictionary of a frame with patches first,
// which readPatches reads and checks against the frames that refs holds,
// of the size at which the frame is coded, padded to whole blocks for a
// VarDCT frame (FrameDimensions::Set in libjxl's
// lib/jxl/frame_dimensions.h), and then the splines, which readSplines
// reads. readLFGlobal returns an UnsupportedError for a frame with
// patches if refs is nil, and for one with noise, which LfGlobal codes
// after the splines.
func readLFGlobal(codestream []byte, h *Headers, fr *Frame, refs *[4]reference) (*lfGlobal, error) {
	f := &fr.Header
	d := &fr.Dimensions
	switch {
	case f.Flags&FlagPatches != 0 && refs == nil:
		return nil, UnsupportedError("patches")
	case f.Flags&FlagNoise != 0:
		return nil, UnsupportedError("noise")
	}
	r, err := sectionReader(codestream, fr.LFGlobal())
	if err != nil {
		return nil, err
	}

	g := &lfGlobal{lfFactors: defaultLFFactors}
	m := &h.Metadata
	if f.Flags&FlagPatches != 0 {
		width, height := d.Width, d.Height
		if f.Encoding == VarDCT {
			width, height = d.BlocksX*8, d.BlocksY*8
		}
		if g.patches = readPatches(r, d, width, height, len(m.ExtraChannels), refs); g.patches == nil {
			return nil, r.err
		}
		if err := checkPatchUpsampling(f); err != nil {
			return nil, err
		}
	}
	if f.Flags&FlagSplines != 0 {
		var err error
		if g.splines, err = readSplines(r, d.Width, d.Height); err != nil {
			return nil, err
		}
	}

	// The dequantisation factors of the LF image (DequantMatrices::DecodeDC
	// in lib/jxl/quant_weights.cc): an all_default bit, or an F16 for each
	// channel, which is divided by 128 and must be positive.
	if !r.bool() {
		for c := range g.lfFactors {
			v := r.f16() * (1.0 / 128)
			if r.err == nil && v < almostZero {
				r.invalid("LF dequantisation factor %g", v*128)
			}
			g.lfFactors[c] = v
		}
	}
	if f.Encoding == VarDCT {
		g.readVarDCT(r)
	}
	if r.err != nil {
		return nil, r.err
	}
	if g.splines != nil {
		// The draw cache uses the colour correlation of a VarDCT frame and
		// the default, X independent of Y and B equal to Y, otherwise
		// (Splines::InitializeDrawCache in lib/jxl/splines.cc). The area
		// it estimates is that of the frame after upsampling.
		yx, yb := float32(0), float32(1)
		if f.Encoding == VarDCT {
			yx, yb = g.cfl.ratios(0, 0)
		}
		if err := g.splines.prepare(d.UpsampledWidth, d.UpsampledHeight, yx, yb); err != nil {
			return nil, err
		}
	}

	// The channels of the Modular image (DecodeGlobalInfo): the colour
	// channels of a Modular frame, which a VarDCT frame codes otherwise,
	// and the extra channels.
	numColor := 3
	if m.Color.ColorSpace == Gray && f.ColorTransform == ColorTransformNone {
		numColor = 1
	}
	modularColor := numColor
	if f.Encoding == VarDCT {
		modularColor = 0
	}
	chans := make([]Channel, modularColor+len(m.ExtraChannels))
	for c := range modularColor {
		ch := &chans[c]
		if f.ColorTransform == ColorTransformYCbCr {
			ch.HShift, ch.VShift = int(f.ChromaSubsampling.HShift(c)), int(f.ChromaSubsampling.VShift(c))
		}
		ch.Width = int(divCeil(uint64(d.Width), 1<<ch.HShift))
		ch.Height = int(divCeil(uint64(d.Height), 1<<ch.VShift))
	}
	for i, up := range f.ExtraChannelUpsampling {
		ch := &chans[modularColor+i]
		ch.Width = int(divCeil(uint64(d.UpsampledWidth), uint64(up)))
		ch.Height = int(divCeil(uint64(d.UpsampledHeight), uint64(up)))
		ch.HShift = bits.Len32(up) - bits.Len32(f.Upsampling)
		ch.VShift = ch.HShift
	}

	// The global tree of the frame, if it has one, bounded by 1024 nodes
	// more than a sixteenth of the samples of the colour and extra
	// channels at the size of the frame, which libjxl counts for a
	// VarDCT frame too.
	var tree []maNode
	var code *entropyCode
	if r.bool() {
		samples := uint64(d.Width) * uint64(d.Height) * uint64(numColor+len(m.ExtraChannels))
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
	g.modular = &sectionDecoder{
		codestream: codestream, fr: fr, global: r, image: mi, tree: tree, code: code,
		header: gh, sizes: sizes, first: mi.firstGroupChannel(int(d.GroupDim)),
	}
	return g, nil
}

// finish undoes the transforms of LfGlobal, once every section is
// decoded, and returns the channels of the frame.
func (s *sectionDecoder) finish() ([]Channel, error) {
	// libjxl's decoder moves the transforms of LfGlobal into the groups
	// when they are a single RCT, no channel is coded in LfGlobal and
	// every channel has the same shifts, and undoes the RCT in each group
	// (DecodeGlobalInfo). An RCT changes each sample from those at the
	// same position in the other channels, so undoing it here gives the
	// same samples.
	r := s.global
	s.image.undoAll(r, s.header.transforms, &s.header.wp)
	if r.err != nil {
		return nil, r.err
	}
	if err := s.image.checkUndone(s.sizes); err != nil {
		return nil, err
	}
	return s.image.chans, nil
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

// sectionDecoder decodes the channels of the Modular image of a frame
// that its LF groups and groups code, into the channels of image, which
// LfGlobal coded the rest of with global, whose global tree and entropy
// code are tree and code. Its group header is header, whose transforms
// undo to channels of sizes.
type sectionDecoder struct {
	codestream []byte
	fr         *Frame
	global     *bitReader
	image      *modularImage
	tree       []maNode
	code       *entropyCode
	header     groupHeader
	sizes      []Channel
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

// reader returns the reader of section sec of the frame, or that of
// LfGlobal for a frame of one section, which codes its sections one
// after another in it.
func (s *sectionDecoder) reader(sec Section) (*bitReader, error) {
	if len(s.fr.Sections) == 1 {
		return s.global, nil
	}
	return sectionReader(s.codestream, sec)
}

// decodeGroups decodes the LF groups and then the groups of each pass of
// a Modular frame, and copies the channels that they decode into those
// of the frame (ProcessDCGroup and ProcessACGroup in libjxl's
// lib/jxl/dec_frame.cc). HfGlobal codes nothing of a Modular frame.
//
// Nothing is allocated for a section before its stream is decoded, and
// the channels of the frame are allocated once every section is, so
// that a codestream that ends early, or a malformed section, takes no
// more than the sections before it decoded. A channel or part of one
// that no section codes is 0, as in libjxl.
func (s *sectionDecoder) decodeGroups() error {
	if s.first == len(s.image.chans) {
		return nil
	}
	d := &s.fr.Dimensions
	for g := range int(d.NumLFGroups()) {
		if err := s.decodeLFGroup(nil, g); err != nil {
			return err
		}
	}
	for p := range int(s.fr.Header.Passes.NumPasses) {
		for g := range int(d.NumGroups()) {
			if err := s.decodeGroup(nil, p, g); err != nil {
				return err
			}
		}
	}
	s.assemble()
	return nil
}

// The sections of a frame code Modular streams, whose indices among the
// streams of the frame (ModularStreamId::ID in libjxl's
// lib/jxl/dec_modular.h) count, after that of LfGlobal, a stream of the
// LF coefficients of each LF group, one of its Modular channels and one
// of the metadata of its blocks, of which a Modular frame has only the
// second, one for each quantisation table, and then the groups of each
// pass in turn.

// lfStream returns the index of the stream of the LF coefficients of LF
// group g.
func (d *FrameDimensions) lfStream(g int) uint64 { return 1 + uint64(g) }

// lfGroupStream returns the index of the stream of the Modular channels
// of LF group g.
func (d *FrameDimensions) lfGroupStream(g int) uint64 {
	return 1 + d.NumLFGroups() + uint64(g)
}

// hfMetadataStream returns the index of the stream of the metadata of
// the blocks of LF group g.
func (d *FrameDimensions) hfMetadataStream(g int) uint64 {
	return 1 + 2*d.NumLFGroups() + uint64(g)
}

// groupStream returns the index of the stream of the Modular channels
// that group g codes in pass p.
func (d *FrameDimensions) groupStream(p, g int) uint64 {
	return 1 + 3*d.NumLFGroups() + numQuantTables + d.NumGroups()*uint64(p) + uint64(g)
}

// decodeLFGroup decodes the Modular channels of LF group g, those
// shifted by 3 or more both ways, with r, the reader of its section at
// the stream of the channels, or, if r is nil, from the start of its
// section.
func (s *sectionDecoder) decodeLFGroup(r *bitReader, g int) error {
	d := &s.fr.Dimensions
	gd := int(d.GroupDim)
	gx, gy := g%int(d.LFGroupsX), g/int(d.LFGroupsX)
	return s.decodeSection(r, s.fr.LFGroup(g), gx*8*gd, gy*8*gd, 8*gd, 3, maxShift, d.lfGroupStream(g))
}

// decodeGroup decodes the Modular channels that group g codes in pass p,
// with r, the reader of its section at the stream of the channels, or,
// if r is nil, from the start of its section.
func (s *sectionDecoder) decodeGroup(r *bitReader, p, g int) error {
	d := &s.fr.Dimensions
	gd := int(d.GroupDim)
	gx, gy := g%int(d.GroupsX), g/int(d.GroupsX)
	lo, hi := s.fr.Header.Passes.shifts(p)
	return s.decodeSection(r, s.fr.HFGroup(p, g), gx*gd, gy*gd, gd, lo, hi, d.groupStream(p, g))
}

// decodeSection decodes the stream with the given index of section sec,
// of the region of dim × dim samples from column x0 and row y0 of the
// frame, which codes the channels from the first that the groups code
// whose smaller shift is at least lo and at most hi (DecodeGroup in
// lib/jxl/dec_modular.cc). Each takes the region at its own scale,
// clipped to the channel, and none if the region leaves it none. The
// stream must decode to the channels of these sizes once its
// transforms are undone. A section with no channels to code is not read.
// The stream is read with r, if it is not nil, and otherwise from the
// start of sec.
func (s *sectionDecoder) decodeSection(r *bitReader, sec Section, x0, y0, dim, lo, hi int, stream uint64) error {
	chans, tiles := sectionTiles(s.image.chans, s.first, x0, y0, dim, lo, hi)
	if len(chans) == 0 {
		return nil
	}
	if r == nil {
		var err error
		if r, err = s.reader(sec); err != nil {
			return err
		}
	}
	chans, err := decodeSectionStream(r, chans, s.image.bitDepth, stream, s.tree, s.code)
	if err != nil {
		return err
	}
	for i := range tiles {
		tiles[i].pix = chans[i]
	}
	s.tiles = append(s.tiles, tiles...)
	return nil
}

// decodeSectionStream decodes the Modular stream with the given index of a
// section, of channels of the sizes of chans, with the global tree and
// entropy code of the frame, tree and code, if any, and undoes its
// transforms (ModularGenericDecompress in libjxl's
// lib/jxl/modular/encoding/encoding.cc). The stream must decode to
// channels of the sizes of chans, which it returns with their samples.
// The bit depth is that of the image, for the transforms.
func decodeSectionStream(r *bitReader, chans []Channel, bitDepth int, stream uint64, tree []maNode, code *entropyCode) ([]Channel, error) {
	sizes := slices.Clone(chans)
	m := newModularImage(chans, bitDepth)
	// libjxl's decoder keeps the index of the stream, property 1, in 32
	// bits.
	gh := decodeModular(r, m, int32(stream), ungrouped, tree, code)
	if r.err != nil {
		return nil, r.err
	}
	if m.undoAll(r, gh.transforms, &gh.wp); r.err != nil {
		return nil, r.err
	}
	if err := m.checkUndone(sizes); err != nil {
		return nil, err
	}
	for i, c := range m.chans {
		if len(c.Pix) != c.Width*c.Height {
			return nil, FormatError(fmt.Sprintf("Modular channel %d of a section not decoded", i))
		}
	}
	return m.chans, nil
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
