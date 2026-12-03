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

// A Channel is a channel of a Modular image (Sneyers et al. 2025,
// Section 5): Width × Height integer samples, row by row in Pix. HShift
// and VShift give the scale of the channel against the frame, which is
// 2^HShift wider and 2^VShift taller than it is; they are -1 for the
// meta-channel of a palette, which has no place in the frame.
type Channel struct {
	Width, Height  int
	HShift, VShift int
	Pix            []int32
}

// modularStream is what a Modular stream shares between its channels:
// the MA tree and the entropy code, either its own or the global ones of
// the frame, the parameters of the self-correcting predictor, and its
// index among the streams of the frame (ModularStreamId::ID in libjxl's
// lib/jxl/dec_modular.h), which is property 1.
type modularStream struct {
	tree   []maNode
	code   *entropyCode
	wp     wpHeader
	stream int32
}

// groupHeader is the header of a Modular stream (GroupHeader in
// lib/jxl/modular/encoding/encoding.h): whether it uses the global tree,
// the parameters of the self-correcting predictor and its transforms
// (Section 5.1), in the order the encoder applied them.
type groupHeader struct {
	useGlobalTree bool
	wp            wpHeader
	transforms    []transform
}

// readGroupHeader reads the header of a Modular stream, with at most
// maxTransforms transforms.
func readGroupHeader(r *bitReader) groupHeader {
	var h groupHeader
	h.useGlobalTree = r.bool()
	h.wp = readWPHeader(r)
	n := r.u32(numTransformsDist)
	for range n {
		if r.err != nil {
			break
		}
		h.transforms = append(h.transforms, readTransform(r))
	}
	return h
}

// decodeModular decodes the Modular stream that r reads into the
// channels of m, whose index among the streams of the frame is stream,
// with the global tree and entropy code of the frame if it has them
// (Section 5; ModularDecode in lib/jxl/modular/encoding/encoding.cc).
// The channels of m give the dimensions of each. The transforms of the
// stream change them first, and groupDim bounds the shifts that they
// leave; it returns the header of the stream, whose transforms the
// caller undoes once every channel is decoded. The samples are allocated
// as each channel is decoded, so that a stream that ends early has not
// taken what its channels would. An empty channel is skipped.
//
// The stream codes the meta-channels and then the channels up to the
// first that is wider or taller than groupDim, which the groups of the
// frame code (Sneyers et al. 2025, Section 9.1.1); a stream of a group
// is given a groupDim of ungrouped, and codes every channel.
func decodeModular(r *bitReader, m *modularImage, stream int32, groupDim int, globalTree []maNode, globalCode *entropyCode) groupHeader {
	// A stream of no channels, such as the global stream of a VarDCT
	// frame without extra channels, codes nothing, not even its group
	// header (ModularDecode in lib/jxl/modular/encoding/encoding.cc).
	if len(m.chans) == 0 {
		return groupHeader{}
	}
	h := readGroupHeader(r)
	if r.err != nil {
		return h
	}
	for i := range h.transforms {
		if !m.metaApply(r, &h.transforms[i]) {
			return h
		}
	}
	if !m.checkGroupDimensions(r, groupDim) {
		return h
	}
	chans := m.chans[:m.firstGroupChannel(groupDim)]
	// The width of the widest channel is the row width of the special
	// distances of LZ77 (Section 8.1.5).
	var pixels uint64
	widest := 0
	for _, c := range chans {
		if c.Width != 0 && c.Height != 0 {
			pixels += uint64(c.Width) * uint64(c.Height)
			widest = max(widest, c.Width)
		}
	}
	if widest == 0 {
		return h
	}
	s := &modularStream{wp: h.wp, stream: stream}
	if h.useGlobalTree {
		if globalTree == nil {
			r.invalid("Modular stream without a global tree uses it")
			return h
		}
		s.tree, s.code = globalTree, globalCode
	} else {
		// A local tree has at most 1024 nodes more than the samples of
		// the stream, and at most 2^20 (ModularDecode).
		if s.tree, s.code = readTree(r, min(1<<20, 1024+pixels)); s.tree == nil {
			return h
		}
	}
	d := newSymbolDecoder(r, s.code, uint32(widest))
	for i := range chans {
		if chans[i].Width == 0 || chans[i].Height == 0 {
			continue
		}
		if s.decodeChannel(r, d, chans, i); r.err != nil {
			return h
		}
	}
	d.checkFinalState(r)
	return h
}

// decodeChannel decodes channel i of chans, which follows the channels
// before it (Section 5.2; DecodeModularChannelMAANS in
// lib/jxl/modular/encoding/encoding.cc). Each sample is its prediction
// plus the offset of its leaf and the residual decoded in its context
// times its multiplier, in 64 bits and then kept in 32, as libjxl keeps
// it.
//
// libjxl's decoder takes faster paths for trees of one leaf or that test
// only some properties; they decode the same samples, and this takes
// the general one.
func (s *modularStream) decodeChannel(r *bitReader, d *symbolDecoder, chans []Channel, i int) {
	c := &chans[i]
	c.Pix = make([]int32, c.Width*c.Height)
	pix := c.Pix
	s.predictChannel(chans, i, func(leaf *maNode, prediction int64, at int) int32 {
		residual := int64(unpackSigned(d.readUint(r, int(leaf.context))))
		v := int32(residual*int64(leaf.multiplier) + int64(leaf.offset) + prediction)
		pix[at] = v
		return v
	}, func() bool { return r.err != nil })
}

// predictChannel walks channel i of chans, which follows the channels
// before it, sample by sample in the order they are coded, and computes
// for each what the decoder and the encoder of a Modular stream compute
// alike (Section 5.2): the properties of the sample, the leaf of the tree
// that they reach and the prediction of the leaf's predictor. It calls
// sample with the leaf, the prediction and the index of the sample in
// the channel's Pix, and sample returns the value of the sample, which
// it has stored there: the predictions of the samples after it are made
// from Pix. After each row, a stop that returns true ends the walk; a
// nil stop never does.
func (s *modularStream) predictChannel(chans []Channel, i int, sample func(leaf *maNode, prediction int64, at int) int32, stop func() bool) {
	t := filterTree(s.tree, [numStaticProperties]int32{int32(i), s.stream})
	s.predictFiltered(&t, chans, i, sample, stop)
}

// predictFiltered is predictChannel with t, the tree of the stream as
// filterTree filters it for channel i, whose leaves are those passed to
// sample.
func (s *modularStream) predictFiltered(t *channelTree, chans []Channel, i int, sample func(leaf *maNode, prediction int64, at int) int32, stop func() bool) {
	c := &chans[i]
	w, h := c.Width, c.Height
	var wp *wpState
	if t.usesWP {
		wp = newWPState(&s.wp, w)
	}
	// A tree of one leaf needs no properties.
	needProps := len(t.nodes) > 1
	refs := s.references(chans, i, t.numRefs)
	var refRow []int32
	if len(refs) > 0 {
		refRow = make([]int32, w*len(refs)*propsPerReference)
	}

	var props [numProperties]int32
	props[0], props[1] = int32(i), s.stream
	for y := range h {
		row := c.Pix[y*w : (y+1)*w]
		var above, above2 []int32
		if y > 0 {
			above = c.Pix[(y-1)*w : y*w]
		}
		if y > 1 {
			above2 = c.Pix[(y-2)*w : (y-1)*w]
		}
		props[2] = int32(y)
		props[9] = 0
		if refRow != nil {
			fillReferences(refRow, refs, y)
		}
		for x := range w {
			nb := neighbours(row, above, above2, x, y, w)
			if needProps {
				nb.properties(&props, x)
			}
			var wpPred int64
			if wp != nil {
				var maxError int32
				wpPred, maxError = wp.predict(x, y, nb.n, nb.w, nb.ne, nb.nw, nb.nn)
				props[wpProperty] = maxError
			}
			if refRow != nil {
				n := len(refs) * propsPerReference
				copy(props[numNonRefProperties:numNonRefProperties+n], refRow[x*n:(x+1)*n])
			}
			leaf := &t.nodes[0]
			if needProps {
				leaf = t.lookup(&props)
			}
			v := sample(leaf, nb.predict(leaf.predictor, wpPred), y*w+x)
			if wp != nil {
				wp.update(v, x, y)
			}
		}
		if stop != nil && stop() {
			return
		}
	}
}

// references returns the up to n channels before channel i whose
// properties the tree of channel i can test, nearest first: those of
// the same dimensions and shifts (PrecomputeReferences in
// lib/jxl/modular/encoding/context_predict.h). The properties of a
// missing one are 0.
func (s *modularStream) references(chans []Channel, i, n int) []*Channel {
	refs := make([]*Channel, 0, n)
	if n == 0 {
		return refs
	}
	c := &chans[i]
	for j := i - 1; j >= 0 && len(refs) < n; j-- {
		o := &chans[j]
		if o.Width == c.Width && o.Height == c.Height && o.HShift == c.HShift && o.VShift == c.VShift {
			refs = append(refs, o)
		}
	}
	return refs[:n:n]
}

// fillReferences sets row to the properties that the channels refs give
// in row y (Section 5.2.1): for each sample, and each channel in turn,
// its magnitude, its value, and the magnitude and value of its error
// against the clamped gradient of its own neighbours, 0 for a channel
// that is missing.
func fillReferences(row []int32, refs []*Channel, y int) {
	n := len(refs) * propsPerReference
	for k, o := range refs {
		if o == nil {
			for x := 0; x < len(row)/n; x++ {
				clear(row[x*n+k*propsPerReference : x*n+(k+1)*propsPerReference])
			}
			continue
		}
		w := o.Width
		cur := o.Pix[y*w : (y+1)*w]
		var above []int32
		if y > 0 {
			above = o.Pix[(y-1)*w : y*w]
		}
		for x, v := range cur {
			var left int64
			if x > 0 {
				left = int64(cur[x-1])
			}
			top, topLeft := left, left
			if y > 0 {
				top = int64(above[x])
				if x > 0 {
					topLeft = int64(above[x-1])
				}
			}
			e := int64(v) - int64(clampedGradient(int32(left), int32(top), int32(topLeft)))
			p := row[x*n+k*propsPerReference:]
			p[0], p[1], p[2], p[3] = int32(abs64(int64(v))), v, int32(abs64(e)), int32(e)
		}
	}
}

// neighbourhood holds the samples around a sample that the predictors
// and the properties use (Section 5.2.1). Those outside the channel take
// the value of another: W is N on the first column and 0 at the origin,
// N is W on the first row, NW, WW and NN are W, W and N where they are
// missing, NE is N, and NEE is NE (detail::Predict in
// lib/jxl/modular/encoding/context_predict.h).
type neighbourhood struct {
	w, n, nw, ne, ww, nn, nee int64
}

func neighbours(row, above, above2 []int32, x, y, width int) neighbourhood {
	var nb neighbourhood
	switch {
	case x > 0:
		nb.w = int64(row[x-1])
	case y > 0:
		nb.w = int64(above[x])
	}
	nb.n, nb.nw, nb.ww = nb.w, nb.w, nb.w
	if y > 0 {
		nb.n = int64(above[x])
		if x > 0 {
			nb.nw = int64(above[x-1])
		}
	}
	nb.ne, nb.nn = nb.n, nb.n
	if y > 0 && x+1 < width {
		nb.ne = int64(above[x+1])
	}
	nb.nee = nb.ne
	if y > 0 && x+2 < width {
		nb.nee = int64(above[x+2])
	}
	if x > 1 {
		nb.ww = int64(row[x-2])
	}
	if y > 1 {
		nb.nn = int64(above2[x])
	}
	return nb
}

// properties sets the properties 3 to 14 of the sample at column x
// (Section 5.2.1): x, |N|, |W|, N, W, W minus property 9 of the sample
// before, the gradient W + N - NW, W - NW, NW - N, N - NE, N - NN and
// W - WW, computed in 64 bits and kept in 32, as libjxl keeps them.
func (nb *neighbourhood) properties(p *[numProperties]int32, x int) {
	p[3] = int32(x)
	p[4] = int32(abs64(nb.n))
	p[5] = int32(abs64(nb.w))
	p[6] = int32(nb.n)
	p[7] = int32(nb.w)
	p[8] = int32(nb.w - int64(p[9]))
	p[9] = int32(nb.w + nb.n - nb.nw)
	p[10] = int32(nb.w - nb.nw)
	p[11] = int32(nb.nw - nb.n)
	p[12] = int32(nb.n - nb.ne)
	p[13] = int32(nb.n - nb.nn)
	p[14] = int32(nb.w - nb.ww)
}

// predict returns the prediction of predictor p (Section 5.2.3;
// PredictOne in lib/jxl/modular/encoding/context_predict.h), given that
// of the self-correcting predictor. The averages round toward zero.
func (nb *neighbourhood) predict(p uint8, weighted int64) int64 {
	switch p {
	case predictorW:
		return nb.w
	case predictorN:
		return nb.n
	case predictorAvgWN:
		return (nb.w + nb.n) / 2
	case predictorSelect:
		// W if N is closer to NW than W is, N otherwise.
		if abs64(nb.n-nb.nw) < abs64(nb.w-nb.nw) {
			return nb.w
		}
		return nb.n
	case predictorGradient:
		return int64(clampedGradient(int32(nb.w), int32(nb.n), int32(nb.nw)))
	case predictorWeighted:
		return weighted
	case predictorNE:
		return nb.ne
	case predictorNW:
		return nb.nw
	case predictorWW:
		return nb.ww
	case predictorAvgWNW:
		return (nb.w + nb.nw) / 2
	case predictorAvgNNW:
		return (nb.n + nb.nw) / 2
	case predictorAvgNNE:
		return (nb.n + nb.ne) / 2
	case predictorAvgAll:
		return (6*nb.n - 2*nb.nn + 7*nb.w + nb.ww + nb.nee + 3*nb.ne + 8) / 16
	}
	return 0
}

// clampedGradient returns W + N - NW clamped to the range of W and N, the
// median of the three (ClampedGradient in
// lib/jxl/modular/encoding/context_predict.h). The sum wraps in 32 bits
// where it overflows, but is then outside the range and not returned.
func clampedGradient(w, n, nw int32) int32 {
	lo, hi := min(w, n), max(w, n)
	switch {
	case nw > hi:
		return lo
	case nw < lo:
		return hi
	}
	return w + n - nw
}
