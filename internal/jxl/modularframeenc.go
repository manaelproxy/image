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
	"reflect"
	"slices"
)

// The Modular encoder writes a frame larger than a group in sections
// (Sneyers et al. 2025, Section 9.1.1), as DecodeModular reads them:
// LfGlobal, with no transforms and no channel of its own, since the
// first channel, of the size of the frame, is larger than a group; an
// LF group for each 8 × 8 groups, which codes the extra channels
// subsampled by 8 both ways; HfGlobal, empty in a Modular frame; and a
// group for each region of the size of a group, which codes the other
// channels. The regions at the right and bottom edges are as much of a
// group as the frame has left. Each section that codes a channel is a
// Modular stream of its own, of the index that ModularStreamId::ID in
// libjxl's lib/jxl/dec_modular.h gives it, with its own transforms, which
// chooseStream chooses for its channels as it does for a frame of one
// group.
//
// A stream either has its own tree, the fixed tree that makes it
// smallest, or uses the global tree of the frame, which LfGlobal codes
// with an entropy code that the streams that use it share (Section 5).
// The global tree is one of the fixed trees for the channels of a group,
// and the candidates to use it are the streams of the groups whose
// transforms leave their channels the roles that the tree is made for:
// for each fixed tree, the encoder counts the residuals of the
// candidates as their streams would code them with it, and keeps the
// tree whose code and residuals are estimated to take the fewest bits.
// Then either every candidate uses the global tree or none does, which
// the sizes of the sections in all decide, counted exactly: no group is
// given the shared code, or its own, by the statistics of its residuals,
// for the reason PATENTS.md gives.

// groupRegion is the region of the frame that a section of a frame of
// several groups codes: its index among the sections of the frame and
// that of its stream among the Modular streams of the frame, and the dim
// × dim samples from column x0 and row y0 of the frame of the channels
// whose smaller shift is at least lo and at most hi.
type groupRegion struct {
	section             int
	stream              int32
	x0, y0, dim, lo, hi int
}

// groupRegions returns the regions of the LF groups and of the groups of
// a Modular frame of layout d and one pass (decodeGroups reads them).
func groupRegions(d *FrameDimensions) []groupRegion {
	gd := int(d.GroupDim)
	lfGroups, groups := int(d.NumLFGroups()), int(d.NumGroups())
	regions := make([]groupRegion, 0, lfGroups+groups)
	for g := range lfGroups {
		gx, gy := g%int(d.LFGroupsX), g/int(d.LFGroupsX)
		regions = append(regions, groupRegion{
			section: 1 + g, stream: int32(1 + lfGroups + g),
			x0: gx * 8 * gd, y0: gy * 8 * gd, dim: 8 * gd, lo: 3, hi: maxShift,
		})
	}
	lo, hi := (&Passes{NumPasses: 1}).shifts(0)
	for g := range groups {
		gx, gy := g%int(d.GroupsX), g/int(d.GroupsX)
		regions = append(regions, groupRegion{
			section: 2 + lfGroups + g, stream: int32(1 + 3*lfGroups + numQuantTables + g),
			x0: gx * gd, y0: gy * gd, dim: gd, lo: lo, hi: hi,
		})
	}
	return regions
}

// groupEncoder writes the sections of a frame of several groups of the
// channels chans, of which the first numColor are the colour channels
// and whose samples have at most bits bits. With preferGlobal, which the
// tests set, the frame has a global tree whenever a stream can use it,
// and with noRCT, for a frame of an animation, no stream has an RCT.
type groupEncoder struct {
	chans        []Channel
	numColor     int
	bits         uint32
	preferGlobal bool
	noRCT        bool
}

// tile returns the channels that region r codes, with their samples
// copied from those of the frame, and the number of colour channels
// among them, which come first.
func (e *groupEncoder) tile(r *groupRegion) ([]Channel, int) {
	chans, tiles := sectionTiles(e.chans, 0, r.x0, r.y0, r.dim, r.lo, r.hi)
	numColor := 0
	for i, t := range tiles {
		fc := &e.chans[t.c]
		c := &chans[i]
		c.Pix = make([]int32, c.Width*c.Height)
		for y := range c.Height {
			copy(c.Pix[y*c.Width:(y+1)*c.Width], fc.Pix[(t.y+y)*fc.Width+t.x:])
		}
		if t.c < e.numColor {
			numColor++
		}
	}
	return chans, numColor
}

// sectionStream is the stream of a section as the encoder chose it: the
// stream with a tree of its own, or with the global tree once that is
// chosen, the transforms that it applies, and whether its channels have
// the roles that the global tree is made for.
type sectionStream struct {
	w         *bitWriter
	ts        []transform
	candidate bool
}

// encode returns the sections of the frame of layout d, in the order of
// Frame.Sections: LfGlobal, the LF groups, HfGlobal and the groups. A
// section that codes no channel is empty.
func (e *groupEncoder) encode(d *FrameDimensions) [][]byte {
	global, streams := e.streams(d)
	sections := make([][]byte, len(streams))
	lf := new(bitWriter)
	lf.bool(true) // the default LF dequantisation factors
	lf.append(global)
	lf.pad()
	sections[0] = lf.b
	for i, s := range streams[1:] {
		if s != nil {
			s.pad()
			sections[1+i] = s.b
		}
	}
	return sections
}

// streams returns what the Modular streams of the frame of layout d write
// in its sections: what LfGlobal codes of them, the global tree of the
// frame, if it has one, and the global stream, which codes no channel;
// and the stream of each other section, by its index in Frame.Sections,
// or nil for a section that codes no channel. None is padded, so that a
// VarDCT frame can write them after what its sections code first. It
// encodes a section at a time, so that it allocates the channels of a
// single section, besides the streams written, and the counts of the
// residuals for each fixed tree.
func (e *groupEncoder) streams(d *FrameDimensions) (*bitWriter, []*bitWriter) {
	regions := groupRegions(d)
	streams := make([]*sectionStream, len(regions))

	// The roles that the global tree is made for, those of the channels
	// of a group with no palette; every group codes the same channels.
	var roles []channelRole
	var trees [][]maNode
	var bins [][]*valueBins
	for i := range regions {
		r := &regions[i]
		chans, numColor := e.tile(r)
		if len(chans) == 0 {
			continue
		}
		if roles == nil && r.lo == 0 {
			roles = channelRoles(chans, make([]bool, len(chans)))
			trees = fixedTrees(roles, e.bits)
			bins = make([][]*valueBins, len(trees))
			for t, tree := range trees {
				bins[t] = make([]*valueBins, treeLeaves(tree))
			}
		}
		w, p := chooseStream(chans, numColor, r.stream, e.bits, !e.noRCT)
		s := &sectionStream{w: w, ts: p.ts}
		streams[i] = s
		if r.lo == 0 && slices.Equal(channelRoles(p.chans, p.index), roles) {
			// The trees are those that chooseStream planned the stream
			// with, which counted its residuals with each.
			s.candidate = true
			for t := range trees {
				for ctx, pb := range p.treeBins[t] {
					if pb == nil {
						continue
					}
					b := &bins[t][ctx]
					if *b == nil {
						*b = new(valueBins)
					}
					for v, n := range pb {
						(*b)[v] += n
					}
				}
			}
		}
	}

	global := e.chooseGlobal(regions, streams, trees, bins)
	lf := new(bitWriter)
	lf.bool(global != nil)
	if global != nil {
		lf.append(global)
	}
	// The stream of LfGlobal: the default parameters of the
	// self-correcting predictor, no transforms and no channel.
	lf.bool(false)
	lf.bool(true)
	lf.u32(numTransformsDist, 0)
	sections := make([]*bitWriter, 2+len(regions))
	for i, s := range streams {
		if s != nil {
			sections[regions[i].section] = s.w
		}
	}
	return lf, sections
}

// chooseGlobal chooses the global tree of the frame among trees, of
// which bins counts the residuals of the candidate streams, as described
// above. If the frame has one, it replaces the stream of each candidate
// with one that uses it, and returns the global tree and its code as
// LfGlobal writes them; it returns nil if the sections are smaller
// without it.
func (e *groupEncoder) chooseGlobal(regions []groupRegion, streams []*sectionStream, trees [][]maNode, bins [][]*valueBins) *bitWriter {
	var tree []maNode
	var code *sharedCode
	var head *bitWriter
	bestCost := 0.0
	for t := range trees {
		if !slices.ContainsFunc(bins[t], func(b *valueBins) bool { return b != nil }) {
			continue
		}
		c := newSharedCode(len(bins[t]), bins[t])
		h := new(bitWriter)
		// The contexts are those of a tree and its symbols: this cannot
		// fail.
		_ = writeEntropyStream(h, numTreeContexts, maTreeSymbols(trees[t]), entropyOptions{lz77: true})
		h.append(c.code)
		if cost := float64(h.n) + c.dataBits; head == nil || cost < bestCost {
			tree, code, head, bestCost = trees[t], c, h, cost
		}
	}
	if head == nil {
		return nil
	}

	// Every candidate stream uses the global tree, or none does: which
	// streams share its code is fixed by the roles of their channels,
	// and the sizes of the sections in all, in bytes, decide only
	// whether the frame has the tree, so that no section is given the
	// code by its statistics, for the reason PATENTS.md gives.
	without, with := uint64(0), divCeil(head.n, 8)
	replaced := make([]*bitWriter, len(streams))
	for i, s := range streams {
		if s == nil {
			continue
		}
		local := divCeil(s.w.n, 8)
		without += local
		if !s.candidate {
			with += local
			continue
		}
		r := &regions[i]
		chans, _ := e.tile(r)
		base := &transformed{stream: r.stream, bits: e.bits, chans: chans, index: make([]bool, len(chans))}
		// The transforms replay as chosen, and the code, made for the
		// residuals of the candidates, codes each of them.
		p := base.replay(s.ts)
		if p == nil || !reflect.DeepEqual(p.ts, s.ts) {
			return nil
		}
		w, ok := p.writeGlobal(tree, code)
		if !ok {
			return nil
		}
		replaced[i] = w
		with += divCeil(w.n, 8)
	}
	if with >= without && !e.preferGlobal {
		return nil
	}
	for i, w := range replaced {
		if w != nil {
			streams[i].w = w
		}
	}
	return head
}

// replay returns the stream of p, which has no transforms, with the
// transforms ts that chooseStream chose for it applied again, or nil if
// one of them cannot be.
func (p *transformed) replay(ts []transform) *transformed {
	for _, t := range ts {
		switch {
		case t.id == transformRCT:
			p = p.withRCT(t.rctType)
		case t.numC > 1:
			p = p.withColorPalette()
		default:
			p = p.withChannelPalette(int(t.beginC))
		}
		if p == nil {
			return nil
		}
	}
	return p
}

// writeGlobal returns the stream of p that uses the global tree of the
// frame, tree, and its code: a group header of the default parameters of
// the self-correcting predictor and the transforms of p, and the
// residuals of each channel. It returns false if the code cannot code a
// residual.
func (p *transformed) writeGlobal(tree []maNode, code *sharedCode) (*bitWriter, bool) {
	w := new(bitWriter)
	w.bool(true) // use_global_tree
	w.bool(true) // the default parameters of the self-correcting predictor
	w.u32(numTransformsDist, uint32(len(p.ts)))
	for _, t := range p.ts {
		w.modularTransform(t)
	}
	syms := residualSymbols(tree, p.chans, p.stream)
	ok := code.write(w, syms)
	symbolBufs.put(syms)
	return w, ok
}
