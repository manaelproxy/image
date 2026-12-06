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
	"cmp"
	"slices"
)

// The Modular encoder applies RCT (Sneyers et al. 2025, Section 5.1.1)
// and Palette (Section 5.1.2) to the channels of a stream before it codes
// them, and lists them in its group header, from which the decoder undoes
// them (transform.go). Each is kept only if the stream is smaller with it,
// counted exactly. The candidates are, in turn:
//
//   - for an image in colour, each RCT of rctTypes, a fixed set of the
//     types and permutations of Section 5.1.1, or none, compared by the
//     size of the stream with the first of the fixed trees, which is
//     quick to count, unless the stream is of a frame of an animation,
//     which never has an RCT;
//   - and then, for each channel, a palette of its values, if they leave
//     a quarter of its range unused;
//   - for an image of at most maxColorPalette colours, a palette of the
//     colours of its channels of the size of the first, in place of the
//     RCT, and then the palettes of the values of each channel left.
//
// A palette is compared by the size of the stream with each of the
// fixed trees, since one that makes the stream smaller with a tree
// can make it larger with the tree that suits the channels best. It lists
// only the colours or values that the channels have, in increasing order,
// of their sums for colours, and has neither delta entries nor a predictor, nor does it refer to the
// implicit colours; its index channel is coded in a context of its own,
// as fixedTrees describes. The encoder applies no Squeeze (Section
// 5.1.3). PATENTS.md gives the reasons for each.

// rctTypes are the RCTs that the encoder tries for an image in colour
// (Section 5.1.1): B − ⌊(A + C) / 2⌋ with C − A, and YCoCg-R, after each
// of the six permutations of the channels, and B − A with C − A after
// each of the three that give A a different channel, which those that
// swap B and C would only reorder.
var rctTypes = []uint32{3, 5, 6, 10, 12, 13, 17, 19, 20, 26, 27, 33, 34, 40, 41}

const (
	// maxColorPalette is the most colours of an image whose palette the
	// encoder tries, so that one of many colours is not counted to the
	// end: a palette of more than a few thousand colours rarely makes a
	// stream smaller.
	maxColorPalette = 1 << 12
	// maxColorPaletteChannels is the most channels that a palette of
	// colours takes, so that a colour fits a uint64 of 16 bits for each.
	maxColorPaletteChannels = 4
)

// transformed is a Modular stream to write: its index among the streams
// of its frame, the largest bit depth of the samples of the image, its
// transforms, the channels that it codes after them, of which the first
// nbMeta are the meta-channels of its palettes, and which of them are the
// index channels of palettes.
type transformed struct {
	stream int32
	bits   uint32
	ts     []transform
	chans  []Channel
	index  []bool
	nbMeta int
	// treeBins, once planBest has planned the stream with each fixed
	// tree, holds the values of its residuals with each, as streamPlan
	// does, for the global tree of a frame of several groups.
	treeBins [][]*valueBins
}

// streamPlan is the stream of a transformed with a tree, as the encoder
// plans it: its group header, the plans of its tree and its residuals,
// and its size in bits, counted without writing it; and the values of
// the residuals in the context of each leaf, nil for a leaf that codes
// none.
type streamPlan struct {
	head            *bitWriter
	tree, residuals *entropyPlan
	n               uint64
	bins            []*valueBins
}

// write returns the stream.
func (s *streamPlan) write() *bitWriter {
	w := new(bitWriter)
	w.append(s.head)
	s.tree.write(w)
	s.residuals.write(w)
	return w
}

// release returns the buffers of the plan to their pools, once it is no
// longer used.
func (s *streamPlan) release() {
	s.tree.release()
	s.residuals.release()
}

// plan returns the plan of the stream of p, as decodeModular reads it,
// with the given tree: a group header of the default parameters of the
// self-correcting predictor and the transforms of p, the tree, and the
// residuals of each channel, taken from rc or put in it unless it is nil.
func (p *transformed) plan(tree []maNode, rc *residualCache) *streamPlan {
	w := p.header()
	// The width of the widest channel, meta-channels included, is the
	// row width of the distances of LZ77, as decodeModular takes it.
	widest := 0
	for _, c := range p.chans {
		widest = max(widest, c.Width)
	}
	t, r, bins := planTreeStream(tree, p.chans, p.stream, uint32(widest), rc)
	return &streamPlan{head: w, tree: t, residuals: r, n: w.n + t.n + r.n, bins: bins}
}

// header returns the group header of the stream of p, as plan writes it.
func (p *transformed) header() *bitWriter {
	w := new(bitWriter)
	w.bool(false) // use_global_tree
	w.bool(true)  // the default parameters of the self-correcting predictor
	w.u32(numTransformsDist, uint32(len(p.ts)))
	for _, t := range p.ts {
		w.modularTransform(t)
	}
	return w
}

// write returns the stream of p with the given tree, as plan describes.
func (p *transformed) write(tree []maNode) *bitWriter {
	s := p.plan(tree, nil)
	defer s.release()
	return s.write()
}

// trialPlan returns the plan of the stream of p with the first of the
// fixed trees, by whose size the encoder compares RCTs, with the
// residuals taken from rc or put in it.
func (p *transformed) trialPlan(rc *residualCache) *streamPlan {
	return p.plan(fixedTrees(channelRoles(p.chans, p.index), p.bits)[0], rc)
}

// planBest returns the plan of the stream of p with the fixed tree that
// makes it smallest, and keeps the values of the residuals with each
// tree in p.treeBins. first, if not nil, is the plan with the first of
// the trees, which is then not planned again. The residuals are taken
// from rc or put in it, unless it is nil.
func (p *transformed) planBest(first *streamPlan, rc *residualCache) *streamPlan {
	best := first
	trees := fixedTrees(channelRoles(p.chans, p.index), p.bits)
	p.treeBins = make([][]*valueBins, len(trees))
	for i, tree := range trees {
		if i == 0 && first != nil {
			p.treeBins[0] = first.bins
			continue
		}
		s := p.plan(tree, rc)
		p.treeBins[i] = s.bins
		if best != nil && s.n >= best.n {
			s.release()
			continue
		}
		if best != nil {
			best.release()
		}
		best = s
	}
	return best
}

// writeBest returns the stream of p written with the fixed tree that
// makes it smallest.
func (p *transformed) writeBest() *bitWriter {
	var rc residualCache
	defer rc.release()
	s := p.planBest(nil, &rc)
	defer s.release()
	return s.write()
}

// chooseStream returns the stream of chans, of which the first numColor
// are the colour channels and whose samples have at most bits bits, with
// the transforms and the fixed tree that make it smallest of those
// tried, as described above, and those transforms, with no RCT unless
// rct is set. The candidates share the residuals of the channels that
// they have in common.
func chooseStream(chans []Channel, numColor int, stream int32, bits uint32, rct bool) (*bitWriter, *transformed) {
	var rc residualCache
	defer rc.release()
	base := &transformed{stream: stream, bits: bits, chans: chans, index: make([]bool, len(chans))}
	withRCT := base
	var trial *streamPlan
	if numColor == 3 && rct {
		withRCT, trial = base.chooseRCT(&rc)
	}
	s := withRCT.planBest(trial, &rc)
	best, bestS := withRCT.withChannelPalettes(s, withRCT, s, &rc)
	if p := base.withColorPalette(); p != nil {
		best, bestS = p.withChannelPalettes(p.planBest(nil, &rc), best, bestS, &rc)
	}
	w := bestS.write()
	bestS.release()
	return w, best
}

// chooseRCT returns the stream of p, which has no transforms, with the
// RCT of rctTypes that makes it smallest with the first of the fixed
// trees, or p itself if none makes it smaller, and its plan with that
// tree.
//
// An RCT that gives the same channels as one tried before codes them as
// that one does, in a stream that differs only in its header: its size
// is counted from that one's, and it is planned only if that makes it
// the smallest. The residuals are taken from rc or put in it.
func (p *transformed) chooseRCT(rc *residualCache) (*transformed, *streamPlan) {
	type tried struct {
		chans []Channel
		body  uint64
	}
	best, trial := p, p.trialPlan(rc)
	seen := []tried{{p.chans, trial.n - trial.head.n}}
	for _, k := range rctTypes {
		q := p.withRCT(k)
		if i := slices.IndexFunc(seen, func(t tried) bool { return sameChannels(t.chans, q.chans) }); i >= 0 {
			if q.header().n+seen[i].body >= trial.n {
				continue
			}
		}
		s := q.trialPlan(rc)
		seen = append(seen, tried{q.chans, s.n - s.head.n})
		if s.n < trial.n {
			trial.release()
			best, trial = q, s
		} else {
			s.release()
		}
	}
	return best, trial
}

// withRCT returns the stream of p, which has no transforms, with the RCT
// of type rctType applied to its first three channels.
func (p *transformed) withRCT(rctType uint32) *transformed {
	return &transformed{
		stream: p.stream,
		bits:   p.bits,
		ts:     []transform{{id: transformRCT, rctType: rctType}},
		chans:  forwardRCT(p.chans, 0, int(rctType)),
		index:  p.index,
	}
}

// withChannelPalettes tries a palette of the values of each channel of p
// in turn that is neither a meta-channel nor an index channel, keeping
// each that makes the stream smaller, from pw, the plan of the stream of
// p. It returns the smallest of the streams so kept and best, whose plan
// is bestW, with their transforms. Each is planned with every fixed tree,
// since a palette that makes the stream smaller with one tree can make it
// larger with the tree that suits the channels best. The residuals are
// taken from rc or put in it.
func (p *transformed) withChannelPalettes(pw *streamPlan, best *transformed, bestW *streamPlan, rc *residualCache) (*transformed, *streamPlan) {
	// The plans not returned are released, except bestW, which pw may
	// be.
	drop := func(s *streamPlan) {
		if s != bestW {
			s.release()
		}
	}
	cur := p
	for j := p.nbMeta; j < len(p.chans); j++ {
		// Each palette adds a meta-channel before the channels.
		at := j + cur.nbMeta - p.nbMeta
		if cur.index[at] {
			continue
		}
		next := cur.withChannelPalette(at)
		if next == nil {
			continue
		}
		if w := next.planBest(nil, rc); w.n < pw.n {
			drop(pw)
			cur, pw = next, w
		} else {
			w.release()
		}
	}
	if pw.n < bestW.n {
		bestW.release()
		return cur, pw
	}
	drop(pw)
	return best, bestW
}

// withChannelPalette returns the stream of p with a palette of the
// values of channel at, or nil if they take more than three quarters of
// its range, from the least to the greatest, or are more than the
// fields of a palette code: a palette rarely makes a stream smaller then,
// and trying it would take as long as writing the stream with every tree
// again.
func (p *transformed) withChannelPalette(at int) *transformed {
	pix := p.chans[at].Pix
	lo, hi := slices.Min(pix), slices.Max(pix)
	// The samples span at most 2^16 values, or 2^17 after an RCT.
	seen := make([]int32, int(hi-lo)+1)
	for _, v := range pix {
		seen[v-lo] = 1
	}
	var values []int32
	for i, s := range seen {
		if s != 0 {
			// The index of each value, in increasing order.
			seen[i] = int32(len(values))
			values = append(values, lo+int32(i))
		}
	}
	if 4*len(values) > 3*len(seen) || len(values) > maxPaletteColors {
		return nil
	}
	idx := make([]int32, len(pix))
	for i, v := range pix {
		idx[i] = seen[v-lo]
	}
	return p.withPalette(at, 1, values, idx)
}

// withColorPalette returns the stream of p, which has no transforms,
// with a palette of the colours of its channels from the first that have
// its size, up to maxColorPaletteChannels and at least two, or nil if
// there are fewer than two, more than maxColorPalette colours, or a
// sample outside 0 .. 2^16 − 1. A colour is packed into 16 bits for each
// channel, which holds a sample of a picture. A residual can be negative:
// the low bits of it would be kept, and its sign would fill the channels
// packed after it.
func (p *transformed) withColorPalette() *transformed {
	first := &p.chans[0]
	n := 1
	for n < min(len(p.chans), maxColorPaletteChannels) && sameSize(&p.chans[n], first) {
		n++
	}
	if n < 2 {
		return nil
	}
	pixels := len(first.Pix)
	colorAt := func(i int) uint64 {
		var key uint64
		for c := range n {
			key |= uint64(p.chans[c].Pix[i]) << (16 * c)
		}
		return key
	}
	indexOf := make(map[uint64]int32)
	for i := range pixels {
		for c := range n {
			if uint32(p.chans[c].Pix[i]) > 0xffff {
				return nil
			}
		}
		key := colorAt(i)
		if _, ok := indexOf[key]; !ok {
			if len(indexOf) == maxColorPalette {
				return nil
			}
			indexOf[key] = 0
		}
	}
	colors := make([][]int32, 0, len(indexOf))
	for key := range indexOf {
		col := make([]int32, n)
		for c := range col {
			col[c] = int32(key >> (16 * c) & 0xffff)
		}
		colors = append(colors, col)
	}
	// The colours in increasing order of their sums, and of their
	// channels in turn for the same sum, so that colours that are close
	// tend to have indices that are.
	sum := func(col []int32) int64 {
		var s int64
		for _, v := range col {
			s += int64(v)
		}
		return s
	}
	slices.SortFunc(colors, func(a, b []int32) int {
		return cmp.Or(cmp.Compare(sum(a), sum(b)), slices.Compare(a, b))
	})
	pal := make([]int32, n*len(colors))
	for i, col := range colors {
		for c, v := range col {
			pal[c*len(colors)+i] = v
		}
		key := uint64(0)
		for c, v := range col {
			key |= uint64(v) << (16 * c)
		}
		indexOf[key] = int32(i)
	}
	idx := make([]int32, pixels)
	for i := range idx {
		idx[i] = indexOf[colorAt(i)]
	}
	return p.withPalette(0, n, pal, idx)
}

// withPalette returns the stream of p with a palette of the n channels
// from at, whose meta-channel holds pal, n rows of len(pal) / n colours,
// and whose index channel holds idx.
func (p *transformed) withPalette(at, n int, pal, idx []int32) *transformed {
	t := transform{id: transformPalette, beginC: uint32(at), numC: uint32(n), nbColors: uint32(len(pal) / n), predictor: predictorZero}
	index := make([]bool, 0, len(p.index)+2-n)
	index = append(index, false)
	index = append(index, p.index[:at]...)
	index = append(index, true)
	index = append(index, p.index[at+n:]...)
	return &transformed{
		stream: p.stream,
		bits:   p.bits,
		ts:     append(slices.Clip(p.ts), t),
		chans:  forwardPalette(p.chans, at, n, pal, idx),
		index:  index,
		nbMeta: p.nbMeta + 1,
	}
}

// sameChannels reports whether channels a and b have the same channels,
// of the same dimensions, shifts and samples.
func sameChannels(a, b []Channel) bool {
	return slices.EqualFunc(a, b, func(x, y Channel) bool {
		return sameSize(&x, &y) && slices.Equal(x.Pix, y.Pix)
	})
}

// sameSize reports whether channels a and b have the same dimensions and
// shifts.
func sameSize(a, b *Channel) bool {
	return a.Width == b.Width && a.Height == b.Height && a.HShift == b.HShift && a.VShift == b.VShift
}

// forwardRCT returns chans with RCT rctType applied to the three channels
// from b, as Section 5.1.1 defines it: the permutation rctType / 7 of R,
// G and B, RGB, GBR, BRG, RBG, GRB or BGR, gives A, B and C, which are
// then transformed by rctType % 7, the inverse of each that invRCT
// undoes. The other channels are shared with chans.
func forwardRCT(chans []Channel, b, rctType int) []Channel {
	perms := [6][3]int{{0, 1, 2}, {1, 2, 0}, {2, 0, 1}, {0, 2, 1}, {1, 0, 2}, {2, 1, 0}}
	p := perms[rctType/7]
	out := slices.Clone(chans)
	for k := range 3 {
		out[b+k].Pix = make([]int32, len(chans[b].Pix))
	}
	for i := range chans[b].Pix {
		a, bb, c := chans[b+p[0]].Pix[i], chans[b+p[1]].Pix[i], chans[b+p[2]].Pix[i]
		switch rctType % 7 {
		case 1:
			c -= a
		case 2:
			bb -= a
		case 3:
			bb, c = bb-a, c-a
		case 4:
			bb -= (a + c) >> 1
		case 5:
			bb, c = bb-(a+c)>>1, c-a
		case 6:
			// R, G and B to Y, Co and Cg (YCoCg-R).
			t := c + (a-c)>>1
			a, bb, c = t+(bb-t)>>1, a-c, bb-t
		}
		out[b].Pix[i], out[b+1].Pix[i], out[b+2].Pix[i] = a, bb, c
	}
	return out
}

// forwardPalette returns the channels after a palette of the n channels
// from b: the meta-channel pal of len(pal) / n columns and n rows first,
// and the indices idx in place of the n channels (MetaPalette in libjxl's
// lib/jxl/modular/transform/palette.cc changes the channels so).
func forwardPalette(chans []Channel, b, n int, pal, idx []int32) []Channel {
	out := []Channel{{Width: len(pal) / n, Height: n, HShift: -1, VShift: -1, Pix: pal}}
	out = append(out, chans[:b]...)
	ic := chans[b]
	ic.Pix = idx
	out = append(out, ic)
	return append(out, chans[b+n:]...)
}

// modularTransform writes t as readTransform reads it. The encoder
// writes RCT and Palette, and the tests Squeeze as well.
func (w *bitWriter) modularTransform(t transform) {
	w.u32([4]dist{val(transformRCT), val(transformPalette), val(transformSqueeze), val(transformInvalid)}, t.id)
	switch t.id {
	case transformRCT:
		w.u32(beginCDist, t.beginC)
		w.u32([4]dist{val(6), bitsOffset(2, 0), bitsOffset(4, 2), bitsOffset(6, 10)}, t.rctType)
	case transformPalette:
		w.u32(beginCDist, t.beginC)
		w.u32([4]dist{val(1), val(3), val(4), bitsOffset(13, 1)}, t.numC)
		w.u32([4]dist{bitsOffset(8, 0), bitsOffset(10, 256), bitsOffset(12, 1280), bitsOffset(16, 5376)}, t.nbColors)
		w.u32([4]dist{val(0), bitsOffset(8, 1), bitsOffset(10, 257), bitsOffset(16, 1281)}, t.nbDeltas)
		w.u(4, uint64(t.predictor))
	case transformSqueeze:
		w.u32([4]dist{val(0), bitsOffset(4, 1), bitsOffset(6, 9), bitsOffset(8, 41)}, uint32(len(t.squeezes)))
		for _, s := range t.squeezes {
			w.bool(s.horizontal)
			w.bool(s.inPlace)
			w.u32(beginCDist, s.beginC)
			w.u32([4]dist{val(1), val(2), val(3), bitsOffset(4, 4)}, s.numC)
		}
	}
}
