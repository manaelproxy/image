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

import "slices"

// The transforms of a Modular stream (Sneyers et al. 2025, Section 5.1)
// change its channels before they are coded: RCT (Section 5.1.1)
// decorrelates three channels, Palette (Section 5.1.2) replaces channels
// by an index channel and a meta-channel of colours, and Squeeze
// (Section 5.1.3) splits a channel into a downscaled one and residuals.
// The group header lists them in the order the encoder applied them. The
// decoder first changes the list of channels as each does, in that
// order, which gives the channels that the stream codes (MetaApply in
// libjxl's lib/jxl/modular/transform/transform.cc), and once they are
// decoded undoes the transforms in reverse order (Image::undo_transforms
// in lib/jxl/modular/modular_image.cc). Meta-channels, which only
// Palette adds, come first, are never squeezed into the channels of the
// image, and have shifts of -1.

// The transforms, in the order their IDs are coded (TransformId in
// lib/jxl/modular/transform/transform.h); ID 3 is invalid.
const (
	transformRCT = iota
	transformPalette
	transformSqueeze
	transformInvalid
)

const (
	// maxPaletteColors and maxPaletteDeltas are the largest number of
	// colours and of delta entries that the fields of a palette code.
	maxPaletteColors = 5376 + 1<<16 - 1
	maxPaletteDeltas = 1281 + 1<<16 - 1
	// numRCTTypes is the number of RCTs: 7 transforms after each of the 6
	// permutations of three channels.
	numRCTTypes = 42
	// maxShift bounds the shift of a channel that a squeeze leaves.
	maxShift = 30
)

// beginCDist is the U32 of the first channel of a transform or a squeeze.
var beginCDist = [4]dist{bitsOffset(3, 0), bitsOffset(6, 8), bitsOffset(10, 72), bitsOffset(13, 1096)}

// squeezeParams is a step of Squeeze (SqueezeParams in
// lib/jxl/modular/transform/squeeze_params.h): it halves numC channels
// from beginC horizontally or vertically, and puts their residuals right
// after them if inPlace is set and after every channel otherwise.
type squeezeParams struct {
	horizontal, inPlace bool
	beginC, numC        uint32
}

// transform is a transform of a Modular stream (Transform in
// lib/jxl/modular/transform/transform.h). RCT and Palette apply to the
// channels from beginC: RCT of type rctType to three, Palette to numC,
// with nbColors colours of which the first nbDeltas are delta entries
// added to the prediction of predictor. A Squeeze takes the steps
// squeezes, or the default ones for none, which metaApply sets.
type transform struct {
	id                 uint32
	beginC             uint32
	rctType            uint32
	numC               uint32
	nbColors, nbDeltas uint32
	predictor          uint8
	squeezes           []squeezeParams
}

// readTransform reads a transform (Transform::VisitFields in
// lib/jxl/modular/transform/transform.cc), and records a FormatError for
// the invalid ID, an RCT type above 41 and a palette predictor above 13.
func readTransform(r *bitReader) transform {
	var t transform
	t.id = r.u32([4]dist{val(transformRCT), val(transformPalette), val(transformSqueeze), val(transformInvalid)})
	if r.err != nil {
		return t
	}
	switch t.id {
	case transformRCT:
		t.beginC = r.u32(beginCDist)
		t.rctType = r.u32([4]dist{val(6), bitsOffset(2, 0), bitsOffset(4, 2), bitsOffset(6, 10)})
		if r.err == nil && t.rctType >= numRCTTypes {
			r.invalid("RCT type %d", t.rctType)
		}
	case transformPalette:
		t.beginC = r.u32(beginCDist)
		t.numC = r.u32([4]dist{val(1), val(3), val(4), bitsOffset(13, 1)})
		t.nbColors = r.u32([4]dist{bitsOffset(8, 0), bitsOffset(10, 256), bitsOffset(12, 1280), bitsOffset(16, 5376)})
		t.nbDeltas = r.u32([4]dist{val(0), bitsOffset(8, 1), bitsOffset(10, 257), bitsOffset(16, 1281)})
		t.predictor = uint8(r.u(4))
		if r.err == nil && t.predictor >= numPredictors {
			r.invalid("palette predictor %d", t.predictor)
		}
	case transformSqueeze:
		// At most 296 steps.
		n := r.u32([4]dist{val(0), bitsOffset(4, 1), bitsOffset(6, 9), bitsOffset(8, 41)})
		for range n {
			if r.err != nil {
				break
			}
			var s squeezeParams
			s.horizontal = r.bool()
			s.inPlace = r.bool()
			s.beginC = r.u32(beginCDist)
			s.numC = r.u32([4]dist{val(1), val(2), val(3), bitsOffset(4, 4)})
			t.squeezes = append(t.squeezes, s)
		}
	default:
		r.invalid("Modular transform ID %d", t.id)
	}
	return t
}

// modularImage is the list of channels of a Modular stream as the
// transforms change it, of which the first nbMeta are meta-channels.
// bitDepth is the bit depth of the image, which scales the implicit
// colours of a palette.
//
// The transforms are bounded by the samples and the channels they leave,
// where libjxl's decoder has no bound but the memory it can take. The
// samples, counting an empty channel as one, may grow by at most the
// largest palette that the format codes for each channel the stream
// starts with, which a palette of every colour the fields allow, for
// each channel, would take; Squeeze keeps the samples of a channel. The
// channels may number at most 64 for each channel the stream starts
// with, and one more for each transform, which a palette adds as its
// meta-channel: the default steps of Squeeze, which halve every channel
// until the first is 8 × 8 and leave a residual for it at each step,
// leave at most 56 for a channel of a frame of 2^30 × 2^30. Each step of
// a Squeeze costs at most the channels to insert its residuals among,
// so that the up to 80,808 steps of a stream take time in proportion to
// the channels the stream starts with.
type modularImage struct {
	chans    []Channel
	nbMeta   int
	bitDepth int
	samples  uint64
	limit    uint64
	maxChans int
}

const (
	// channelsPerChannel bounds the channels that the transforms leave
	// for each channel a stream starts with.
	channelsPerChannel = 64
	// maxTransforms is the most transforms that a group header codes.
	maxTransforms = 18 + 1<<8 - 1
)

// numTransformsDist is the U32 of the number of transforms.
var numTransformsDist = [4]dist{val(0), val(1), bitsOffset(4, 2), bitsOffset(8, 18)}

func newModularImage(chans []Channel, bitDepth int) *modularImage {
	m := &modularImage{chans: chans, bitDepth: bitDepth, maxChans: channelsPerChannel*len(chans) + maxTransforms}
	for i := range chans {
		m.samples += chans[i].size()
	}
	m.limit = m.samples + uint64(len(chans))*(maxPaletteColors+maxPaletteDeltas)
	return m
}

// size returns the samples of c, and 1 for an empty channel.
func (c *Channel) size() uint64 {
	return max(uint64(c.Width)*uint64(c.Height), 1)
}

// grow accounts for the samples that a transform adds and removes, and
// records a FormatError and returns false if they exceed the limit.
func (m *modularImage) grow(r *bitReader, add, remove uint64) bool {
	m.samples = m.samples + add - remove
	if m.samples > m.limit {
		r.invalid("Modular transforms leave more than %d samples", m.limit)
		return false
	}
	return true
}

// checkChannels records a FormatError unless the channels c1 to c2 exist,
// are all meta-channels or all not, and have the same dimensions and
// shifts (CheckEqualChannels in lib/jxl/modular/transform/transform.cc).
func (m *modularImage) checkChannels(r *bitReader, c1, c2 uint64) bool {
	switch {
	case c1 > c2 || c2 >= uint64(len(m.chans)):
		r.invalid("Modular transform of channels %d to %d of %d", c1, c2, len(m.chans))
		return false
	case c1 < uint64(m.nbMeta) && c2 >= uint64(m.nbMeta):
		r.invalid("Modular transform of meta-channels and channels")
		return false
	}
	a := &m.chans[c1]
	for _, b := range m.chans[c1+1 : c2+1] {
		if a.Width != b.Width || a.Height != b.Height || a.HShift != b.HShift || a.VShift != b.VShift {
			r.invalid("Modular transform of channels of different sizes")
			return false
		}
	}
	return true
}

// metaApply changes the channels as t does (Transform::MetaApply).
func (m *modularImage) metaApply(r *bitReader, t *transform) bool {
	switch t.id {
	case transformRCT:
		return m.checkChannels(r, uint64(t.beginC), uint64(t.beginC)+2)
	case transformPalette:
		return m.metaPalette(r, t)
	}
	return m.metaSqueeze(r, t)
}

// undo undoes t, which metaApply applied (Transform::Inverse).
func (m *modularImage) undo(r *bitReader, t *transform, wp *wpHeader) bool {
	switch t.id {
	case transformRCT:
		return m.invRCT(r, t)
	case transformPalette:
		return m.invPalette(r, t, wp)
	}
	return m.invSqueeze(r, t)
}

// undoAll undoes the transforms ts in reverse order.
func (m *modularImage) undoAll(r *bitReader, ts []transform, wp *wpHeader) {
	for i := len(ts) - 1; i >= 0; i-- {
		if !m.undo(r, &ts[i], wp) {
			return
		}
	}
}

// firstGroupChannel returns the index of the first channel that the
// groups of a frame of groups of groupDim code: the first that is not a
// meta-channel and is wider or taller than a group, or len(m.chans) if
// there is none. The global stream codes those before it, and the groups
// it and every channel after it.
func (m *modularImage) firstGroupChannel(groupDim int) int {
	first := m.nbMeta
	for first < len(m.chans) && m.chans[first].Width <= groupDim && m.chans[first].Height <= groupDim {
		first++
	}
	return first
}

// checkGroupDimensions records a FormatError if a channel coded in the
// groups of the frame, those from the first that is larger than a group,
// is shifted so far that a group of groupDim, or of 8 × groupDim for a
// channel shifted by at least 3 both ways, which is coded with the LF
// groups, covers no column or no row of it (ValidateChannelDimensions in
// lib/jxl/modular/encoding/encoding.cc).
func (m *modularImage) checkGroupDimensions(r *bitReader, groupDim int) bool {
	for _, c := range m.chans[m.firstGroupChannel(groupDim):] {
		if c.Width == 0 || c.Height == 0 {
			continue
		}
		dim := groupDim
		if min(c.HShift, c.VShift) >= 3 {
			dim *= 8
		}
		if s := max(c.HShift, c.VShift); s < 0 || dim>>s == 0 {
			r.invalid("Modular channel shifted by %d in groups of %d", s, dim)
			return false
		}
	}
	return true
}

// invRCT undoes an RCT (Section 5.1.1; InvRCT in
// lib/jxl/modular/transform/rct.cc). rctType / 7 selects the permutation
// of the three channels A, B and C that the encoder applied first, and
// rctType % 7 the transform after it: 0 none, 1 C - A, 2 B - A, 3 both,
// 4 B - ⌊(A + C) / 2⌋, 5 that and C - A, and 6 YCoCg-R. The sums wrap in
// 32 bits, as in libjxl.
func (m *modularImage) invRCT(r *bitReader, t *transform) bool {
	if !m.checkChannels(r, uint64(t.beginC), uint64(t.beginC)+2) || t.rctType == 0 {
		return r.err == nil
	}
	b := int(t.beginC)
	perm, kind := int(t.rctType/7), t.rctType%7
	// The channels that A, B and C were taken from.
	o0, o1, o2 := b+perm%3, b+(perm+1+perm/3)%3, b+(perm+2-perm/3)%3
	in := [3]Channel{m.chans[b], m.chans[b+1], m.chans[b+2]}
	if kind != 0 {
		p0, p1, p2 := in[0].Pix, in[1].Pix, in[2].Pix
		for i := range p0 {
			a, bb, c := p0[i], p1[i], p2[i]
			switch kind {
			case 6:
				// Y, Co and Cg back to R, G and B.
				tmp := a - c>>1
				g := c + tmp
				bl := tmp - bb>>1
				a, bb, c = bl+bb, g, bl
			default:
				if kind&1 != 0 {
					c += a
				}
				switch kind >> 1 {
				case 1:
					bb += a
				case 2:
					bb += (a + c) >> 1
				}
			}
			p0[i], p1[i], p2[i] = a, bb, c
		}
	}
	m.chans[o0], m.chans[o1], m.chans[o2] = in[0], in[1], in[2]
	return true
}

// insertChannels inserts the channels cs at i, and records a FormatError
// and returns false if that makes more than maxChans.
func (m *modularImage) insertChannels(r *bitReader, i int, cs ...Channel) bool {
	if len(m.chans)+len(cs) > m.maxChans {
		r.invalid("Modular transforms leave more than %d channels", m.maxChans)
		return false
	}
	m.chans = slices.Insert(m.chans, i, cs...)
	return true
}
