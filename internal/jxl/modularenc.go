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
	"errors"
	"fmt"
	"reflect"
	"slices"
)

// The Modular encoder writes a codestream of a single lossless Modular
// frame that DecodeModular reads (Sneyers et al. 2025, Section 5): the
// headers, the header of the frame and its table of contents, and its
// sections. A frame of one group has a single section, LfGlobal, whose
// Modular stream codes every channel; a larger frame is written in
// sections as modularframeenc.go describes. A stream has the transforms
// that chooseStream chooses and an MA tree of its own, taken from the
// trees of fixedTrees, which do not depend on the samples: the encoder
// counts the exact size of the stream with each and writes the smallest.
// It does not build a tree from the samples, which libjxl's encoder does
// (lib/jxl/modular/encoding/enc_ma.cc), for the reason PATENTS.md gives.

// maxEncodedBits is the largest bit depth that the encoder writes:
// integers of up to 16 bits, those of the images that the image packages
// give it.
const maxEncodedBits = 16

// max16BitBufferBits is the largest bit depth of the channels of a frame
// whose Modular buffers the encoder declares 16 bits to be enough for:
// libjxl's encoder declares it for 12 bits or fewer
// (JxlEncoderSetBasicInfo in lib/jxl/encode.cc), and a codestream of
// level 5 must declare it (VerifyLevelSettings there).
const max16BitBufferBits = 12

// errBeyondLevel5 is returned for an image beyond the limits of size of
// level 5.
var errBeyondLevel5 = UnsupportedError("encoding an image beyond the size that level 5 allows")

// encodeOptions are the choices of the encoder that tests and the
// encoder of animations make in its place.
type encodeOptions struct {
	// groupShift is the GroupSizeShift of the frame, or negative for
	// that of chooseGroupShift.
	groupShift int
	// preferGlobal gives a frame of several groups a global tree whenever
	// a stream can use it, whether or not its sections are smaller with
	// it.
	preferGlobal bool
	// noRCT leaves every stream without an RCT, as the frames of an
	// animation are coded, for the reason PATENTS.md gives.
	noRCT bool
	// patches, if not nil, is the patch dictionary that LfGlobal codes
	// first. EncodeLayers still refuses one in a frame of several groups;
	// a still image may have one, and the dictionary is prepended to the
	// LfGlobal section.
	patches *bitWriter
	// splines, if not nil, is the spline stream that LfGlobal codes after
	// the patch dictionary. The encoder of images does not detect curves
	// to write; EncodeLayers passes a stream the tests built.
	splines *bitWriter
	// colorChannels is the number of colour channels the frame codes, or
	// 0 for the number the image header gives. A lossy reference frame
	// codes three XYB channels even when the image is greyscale.
	colorChannels int
}

// encodeModular is EncodeModular with the choices of opts.
func encodeModular(h *Headers, chans []Channel, opts encodeOptions) ([]byte, int, error) {
	return encodeModularFrames(h, false, []uint32{0}, wholeFrame(chans, h.Size), opts)
}

// encodeModularFrames returns a codestream of the headers h and of a
// lossless Modular frame for each of durations, placed by placeFrame,
// with h describing an animation only if anim is set, and the level that
// the codestream needs: frame i codes the channels that frame(i) returns
// of the region of the image that it returns, as EncodeModular codes
// those of its one frame with the choices of opts, in groups of the size
// that chooseGroupShift chooses for the region unless opts gives one.
// It returns the errors of EncodeModular.
func encodeModularFrames(h *Headers, anim bool, durations []uint32, frame frameSource, opts encodeOptions) ([]byte, int, error) {
	out, parsed, level, err := encodeModularHeaders(h, anim)
	if err != nil {
		return nil, 0, err
	}
	for i, d := range durations {
		chans, rect := frame(i)
		size := rectDimensions(rect)
		shapes, err := frameChannels(parsed, size, chans)
		if err != nil {
			return nil, 0, err
		}
		shift := uint32(opts.groupShift)
		if opts.groupShift < 0 {
			shift = chooseGroupShift(size)
		}
		f := losslessFrameHeader(&parsed.Metadata, size, shift)
		placeFrame(&f, &parsed.Metadata, rect, parsed.Size, d, i == len(durations)-1)
		if out, err = appendModularFrame(out, parsed, &f, shapes, opts); err != nil {
			return nil, 0, err
		}
	}
	return out, level, nil
}

// encodeModularHeaders returns the headers h as EncodeModular writes
// them, the headers that ParseHeaders reads of them and the level that
// they need, and the errors of EncodeModular for headers, an animation
// header among them unless anim is set.
func encodeModularHeaders(h *Headers, anim bool) ([]byte, *Headers, int, error) {
	hh := *h
	hh.Len = 0
	m := &hh.Metadata
	if err := checkEncodable(&hh, anim); err != nil {
		return nil, nil, 0, err
	}
	if w, ht := uint64(hh.Size.Width), uint64(hh.Size.Height); w > level5.maxDimension || ht > level5.maxDimension || w*ht > level5.maxPixels {
		return nil, nil, 0, errBeyondLevel5
	}
	m.Modular16BitBuffers = m.BitDepth.BitsPerSample <= max16BitBufferBits
	for _, e := range m.ExtraChannels {
		m.Modular16BitBuffers = m.Modular16BitBuffers && e.BitDepth.BitsPerSample <= max16BitBufferBits
	}
	level := encodedLevel(&hh)

	var w bitWriter
	w.u(8, uint64(signature[0]))
	w.u(8, uint64(signature[1]))
	w.size(hh.Size)
	w.metadata(*m)
	w.transform(hh.Transform, false)
	if m.Color.WantICC {
		if err := writeICC(&w, hh.ICC); err != nil {
			return nil, nil, 0, err
		}
	}
	w.pad()
	parsed, err := ParseHeaders(w.b, level)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("jxl: headers that cannot be encoded: %w", err)
	}
	if !sameHeaders(parsed, &hh) {
		return nil, nil, 0, errors.New("jxl: headers that do not survive coding")
	}
	return w.b, parsed, level, nil
}

// appendModularFrame appends to out the lossless Modular frame of header
// f of an image of headers h, with the channels shapes, which
// frameChannels checks against the size of the frame, coded as
// EncodeModular codes them with the choices of opts.
func appendModularFrame(out []byte, h *Headers, f *FrameHeader, shapes []Channel, opts encodeOptions) ([]byte, error) {
	d := f.dimensions()
	numColor, bits := numColorChannels(&h.Metadata), encodedBits(&h.Metadata)
	if opts.colorChannels != 0 {
		numColor = opts.colorChannels
	}
	var sections [][]byte
	if d.NumGroups() == 1 {
		// LfGlobal: the patch dictionary, the splines, the default LF
		// dequantisation factors, no global tree, and the Modular stream
		// that codes every channel.
		var sec bitWriter
		if opts.patches != nil {
			sec.append(opts.patches)
		}
		if opts.splines != nil {
			sec.append(opts.splines)
		}
		sec.bool(true)
		sec.bool(false)
		stream, _ := chooseStream(shapes, numColor, 0, bits, !opts.noRCT)
		sec.append(stream)
		sec.pad()
		sections = [][]byte{sec.b}
	} else {
		e := &groupEncoder{chans: shapes, numColor: numColor, bits: bits, preferGlobal: opts.preferGlobal, noRCT: opts.noRCT}
		sections = e.encode(&d)
		// LfGlobal of a frame of several groups is its own section. The
		// dictionary and the splines come before the LF factors that the
		// section starts with, and the section stays padded to a byte.
		if opts.patches != nil || opts.splines != nil {
			var lf bitWriter
			if opts.patches != nil {
				lf.append(opts.patches)
			}
			if opts.splines != nil {
				lf.append(opts.splines)
			}
			lf.appendBits(sections[0], uint64(len(sections[0]))*8)
			lf.pad()
			sections[0] = lf.b
		}
	}
	sizes := make([]uint32, len(sections))
	total := 0
	for i, s := range sections {
		if uint64(len(s)) > maxSectionSize {
			return nil, fmt.Errorf("jxl: section of %d bytes", len(s))
		}
		sizes[i] = uint32(len(s))
		total += len(s)
	}
	var w bitWriter
	w.frameHeader(f, &h.Metadata, h.Size)
	if err := writeTOC(&w, sizes, nil); err != nil {
		return nil, err
	}
	out = slices.Grow(out, len(w.b)+total)
	out = append(out, w.b...)
	for _, s := range sections {
		out = append(out, s...)
	}
	return out, nil
}

// chooseGroupShift returns the GroupSizeShift of the frame of an image
// of the given size: a single group of 128 × 128 for an image that it
// holds, and groups of 256 × 256 otherwise. Smaller streams adapt their
// transforms, trees and entropy codes to the part of the image that they
// code, and the costs of their headers, trees and codes grow with their
// number: on the photograph of the corpus, of 750 × 562 pixels, the
// streams take 1.2% less in groups of 256 than in a single group of 1024,
// and 0.1% less than in groups of 128 and 0.5% less than in groups of
// 512.
func chooseGroupShift(size Dimensions) uint32 {
	if max(size.Width, size.Height) <= 128 {
		return 0
	}
	return 1
}

// checkEncodable returns an error for headers that the encoder does not
// write, an animation header among them unless anim is set, or whose
// fields do not fit their coding.
func checkEncodable(h *Headers, anim bool) error {
	m := &h.Metadata
	switch {
	case m.XYBEncoded || m.Color.ColorSpace == XYB:
		return UnsupportedError("encoding XYB")
	case m.Preview != nil:
		return UnsupportedError("encoding a preview")
	case m.Animation != nil && !anim:
		return UnsupportedError("encoding an animation")
	case m.Extensions != 0:
		return UnsupportedError("encoding extensions")
	case h.Transform.OpsinInverse != nil:
		return errors.New("jxl: XYB parameters for an image not XYB encoded")
	}
	if err := checkEncodedBitDepth(m.BitDepth); err != nil {
		return err
	}
	// The fields that a bitWriter would refuse, as a value outside the
	// distributions of a U32 or the bits of a field.
	sizeOK := func(d Dimensions) bool {
		return d.Width >= 1 && d.Width <= 1<<30 && d.Height >= 1 && d.Height <= 1<<30
	}
	if !sizeOK(h.Size) || m.IntrinsicSize != nil && !sizeOK(*m.IntrinsicSize) {
		return errors.New("jxl: image size outside 1 to 2^30")
	}
	if m.Orientation < 1 || m.Orientation > 8 {
		return fmt.Errorf("jxl: orientation %d", m.Orientation)
	}
	c := &m.Color
	if !u32Fits(enumDist, uint32(c.ColorSpace)) || !u32Fits(enumDist, uint32(c.WhitePoint)) ||
		!u32Fits(enumDist, uint32(c.Primaries)) || !u32Fits(enumDist, uint32(c.TransferFunction)) ||
		!u32Fits(enumDist, uint32(c.RenderingIntent)) || c.Gamma >= 1<<24 {
		return errors.New("jxl: colour encoding outside its coding")
	}
	for _, xy := range []Chromaticity{c.White, c.Red, c.Green, c.Blue} {
		if !u32Fits(customxyDist, packSigned(xy.X)) || !u32Fits(customxyDist, packSigned(xy.Y)) {
			return errors.New("jxl: chromaticity outside its coding")
		}
	}
	if c.WantICC && (len(h.ICC) == 0 || len(h.ICC) > maxICCSize) {
		return errICCSize
	}
	t := &m.ToneMapping
	if !f16Exact(t.IntensityTarget, t.MinNits, t.LinearBelow) {
		return errors.New("jxl: tone mapping not exact in binary16")
	}
	for _, u := range [][]float32{h.Transform.Upsampling2, h.Transform.Upsampling4, h.Transform.Upsampling8} {
		if !f16Exact(u...) {
			return errors.New("jxl: upsampling weights not exact in binary16")
		}
	}
	// More extra channels than level 10 allows would not fit the U32 that
	// codes their number.
	if len(m.ExtraChannels) > int(level10.maxExtraChannel) {
		return fmt.Errorf("jxl: %d extra channels, more than %d", len(m.ExtraChannels), level10.maxExtraChannel)
	}
	for i, e := range m.ExtraChannels {
		if err := checkEncodedBitDepth(e.BitDepth); err != nil {
			return err
		}
		if !u32Fits(enumDist, uint32(e.Type)) || e.DimShift > 8 || len(e.Name) > 1071 ||
			e.CFAChannel > 274 || !f16Exact(e.SpotColor[:]...) {
			return fmt.Errorf("jxl: extra channel %d outside its coding", i)
		}
	}
	return nil
}

// checkEncodedBitDepth returns an UnsupportedError for a bit depth that
// the encoder does not write.
func checkEncodedBitDepth(d BitDepth) error {
	if d.FloatingPoint {
		return UnsupportedError("encoding floating-point samples")
	}
	if d.BitsPerSample < 1 || d.BitsPerSample > maxEncodedBits {
		return UnsupportedError(fmt.Sprintf("encoding %d-bit samples", d.BitsPerSample))
	}
	return nil
}

// u32Fits reports whether a distribution of d codes v.
func u32Fits(d [4]dist, v uint32) bool {
	for _, x := range d {
		if x.bits == 0 && v == x.offset || x.bits != 0 && v >= x.offset && uint64(v-x.offset) < 1<<x.bits {
			return true
		}
	}
	return false
}

// f16Exact reports whether binary16 holds every value of vs exactly.
func f16Exact(vs ...float32) bool {
	for _, v := range vs {
		if !f16Representable(v) {
			return false
		}
	}
	return true
}

// encodedLevel returns the level that a codestream of headers h needs:
// 10 for what level 5 does not allow (Sneyers et al. 2025, Section 2.4.6;
// VerifyLevelSettings in libjxl's lib/jxl/encode.cc), Modular buffers of
// more than 16 bits, an ICC profile of more than 2^22 bytes, more than 4
// extra channels or a black channel, and 5 otherwise. The encoder
// refuses an image beyond the size that level 5 allows.
func encodedLevel(h *Headers) int {
	m := &h.Metadata
	switch {
	case !m.Modular16BitBuffers,
		m.Color.WantICC && len(h.ICC) > 1<<22,
		len(m.ExtraChannels) > int(level5.maxExtraChannel):
		return 10
	}
	for _, e := range m.ExtraChannels {
		if e.Type == Black {
			return 10
		}
	}
	return 5
}

// sameHeaders reports whether ParseHeaders read back from the headers
// that it wrote the headers h that the encoder was given.
func sameHeaders(parsed, h *Headers) bool {
	a, b := *parsed, *h
	a.Len, b.Len = 0, 0
	if len(a.Metadata.ExtraChannels) == 0 && len(b.Metadata.ExtraChannels) == 0 {
		a.Metadata.ExtraChannels, b.Metadata.ExtraChannels = nil, nil
	}
	if !bytes.Equal(a.ICC, b.ICC) {
		return false
	}
	a.ICC, b.ICC = nil, nil
	return reflect.DeepEqual(a, b)
}

// frameChannels checks chans against the channels of a frame of the
// given size of the image of headers h, and returns them with the shifts
// of those channels.
func frameChannels(h *Headers, size Dimensions, chans []Channel) ([]Channel, error) {
	return frameChannelsChecked(h, size, chans, 0, false)
}

// frameChannelsChecked is frameChannels with the colour channels numbered
// numColor, or those of the image when numColor is 0. signed is set for a
// reference frame, whose residuals are not samples of the bit depth and
// may be negative; the range is then left to the caller.
func frameChannelsChecked(h *Headers, size Dimensions, chans []Channel, numColor int, signed bool) ([]Channel, error) {
	m := &h.Metadata
	if numColor == 0 {
		numColor = numColorChannels(m)
	}
	if len(chans) != numColor+len(m.ExtraChannels) {
		return nil, fmt.Errorf("jxl: %d channels for an image of %d", len(chans), numColor+len(m.ExtraChannels))
	}
	shapes := make([]Channel, len(chans))
	for i, c := range chans {
		bd, shift := m.BitDepth, uint32(0)
		if i >= numColor {
			e := &m.ExtraChannels[i-numColor]
			bd, shift = e.BitDepth, e.DimShift
		}
		w := int(divCeil(uint64(size.Width), 1<<shift))
		ht := int(divCeil(uint64(size.Height), 1<<shift))
		if c.Width != w || c.Height != ht || len(c.Pix) != w*ht {
			return nil, fmt.Errorf("jxl: channel %d of %d×%d with %d samples, want %d×%d", i, c.Width, c.Height, len(c.Pix), w, ht)
		}
		if !signed {
			top := int32(1)<<bd.BitsPerSample - 1
			for j, v := range c.Pix {
				if v < 0 || v > top {
					return nil, fmt.Errorf("jxl: channel %d: sample %d at (%d, %d) outside the %d-bit range", i, v, j%w, j/w, bd.BitsPerSample)
				}
			}
		}
		shapes[i] = Channel{Width: w, Height: ht, HShift: int(shift), VShift: int(shift), Pix: c.Pix}
	}
	return shapes, nil
}

// losslessFrameHeader returns the header of the only frame of an image of
// metadata m and the given size: a Modular frame without a colour
// transform, filters or other features, of one pass and groups of 128 <<
// groupShift, that replaces the canvas and is the last.
func losslessFrameHeader(m *ImageMetadata, size Dimensions, groupShift uint32) FrameHeader {
	f := FrameHeader{
		Type:           RegularFrame,
		Encoding:       Modular,
		ColorTransform: ColorTransformNone,
		Upsampling:     1,
		GroupSizeShift: groupShift,
		Passes:         Passes{NumPasses: 1, Shift: []uint32{0}},
		Width:          size.Width,
		Height:         size.Height,
		Blending:       BlendingInfo{Mode: BlendReplace},
		IsLast:         true,
		Filter:         defaultRestorationFilter(),
	}
	f.Filter.Gaborish = false
	f.Filter.EPFIterations = 0
	if n := len(m.ExtraChannels); n != 0 {
		f.ExtraChannelUpsampling = make([]uint32, n)
		f.ExtraChannelBlending = make([]BlendingInfo, n)
		for i, e := range m.ExtraChannels {
			f.ExtraChannelUpsampling[i] = 1 << e.DimShift
			f.ExtraChannelBlending[i].Mode = BlendReplace
		}
	}
	return f
}

// numColorChannels returns the number of colour channels of an image of
// metadata m: one for greyscale, and three otherwise.
func numColorChannels(m *ImageMetadata) int {
	if m.Color.ColorSpace == Gray {
		return 1
	}
	return 3
}

// encodedBits returns the largest bit depth of the channels of an image
// of metadata m.
func encodedBits(m *ImageMetadata) uint32 {
	bits := m.BitDepth.BitsPerSample
	for _, e := range m.ExtraChannels {
		bits = max(bits, e.BitDepth.BitsPerSample)
	}
	return bits
}

// planTreeStream returns the plans of the tree, as readTree reads it, and
// of the residuals of chans, with the tree as the stream of the given
// index uses it and the LZ77 distances of rows of the given width, and
// the values of the residuals in the context of each leaf, nil for a
// leaf that codes none. The contexts are those of the tree and of its
// leaves, and the symbols are in them. The residuals are taken from rc,
// or put in it, unless it is nil.
func planTreeStream(tree []maNode, chans []Channel, stream int32, rowWidth uint32, rc *residualCache) (*entropyPlan, *entropyPlan, []*valueBins) {
	syms := rc.symbols(tree, chans, stream)
	defer symbolBufs.put(syms)
	leaves := treeLeaves(tree)
	bins := make([]*valueBins, leaves)
	addSymbolBins(bins, syms)
	return planEntropyStream(numTreeContexts, maTreeSymbols(tree), entropyOptions{lz77: true}),
		planEntropyStream(leaves, syms, entropyOptions{lz77: true, distanceMultiplier: rowWidth}), bins
}

// treeLeaves returns the number of leaves of tree, the contexts of the
// residuals coded with it.
func treeLeaves(tree []maNode) int {
	leaves := 0
	for _, n := range tree {
		if n.property < 0 {
			leaves++
		}
	}
	return leaves
}

// residualSymbols returns the residual of each sample of chans, its
// value less the prediction of the leaf of tree that it reaches as the
// stream of the given index codes it, in the context of the leaf. The
// caller may put them back in symbolBufs once it is done with them.
func residualSymbols(tree []maNode, chans []Channel, stream int32) []entropySymbol {
	var rc *residualCache
	return rc.symbols(tree, chans, stream)
}

// residualCache holds the residuals of the channels of the streams that
// the encoder plans while it chooses between their transforms and trees,
// so that each is predicted once. The residuals of a channel depend only
// on its samples, on its tree as filterTree filters it, and on the
// samples of the channels before it whose properties that tree tests
// (Sneyers et al. 2025, Section 5.2.1), not on the trees of the other
// channels or on the transforms that gave the others: the fixed trees
// give a channel the same tree for several of them, and a palette of one
// channel leaves the others unchanged, and several RCTs give the same
// channels. Channels are compared by their samples, which the encoder
// never changes once made.
type residualCache struct {
	entries []*residualEntry
}

// residualEntry holds the residuals of a channel with a tree.
type residualEntry struct {
	// nodes are those of the tree of the channel as filterTree filters
	// it, with the context of each leaf its index among the leaves.
	nodes []maNode
	// ch is the channel and refs the samples of the channels whose
	// properties the tree tests, nil for one that is missing.
	ch   Channel
	refs [][]int32
	// syms are the residuals, in the contexts of the leaves of nodes.
	syms []entropySymbol
}

// symbols returns the residuals of chans with tree, as residualSymbols
// does, taken from rc or put in it if rc is not nil.
func (rc *residualCache) symbols(tree []maNode, chans []Channel, stream int32) []entropySymbol {
	total := 0
	for _, c := range chans {
		total += len(c.Pix)
	}
	syms := symbolBufs.get(total)
	s := &modularStream{tree: tree, wp: defaultWPHeader, stream: stream}
	var contexts []uint32
	for i := range chans {
		t := filterTree(tree, [numStaticProperties]int32{int32(i), stream})
		if rc == nil {
			syms = appendResiduals(syms, s, &t, chans, i)
			continue
		}
		// The leaves of t are numbered from 0 for the cache, and contexts
		// maps them back to the contexts of tree.
		contexts = contexts[:0]
		for k := range t.nodes {
			if n := &t.nodes[k]; n.property < 0 {
				contexts = append(contexts, n.context)
				n.context = uint32(len(contexts) - 1)
			}
		}
		for _, sym := range rc.residuals(s, &t, chans, i) {
			syms = append(syms, entropySymbol{ctx: contexts[sym.ctx], value: sym.value})
		}
	}
	return syms
}

// residuals returns the residuals of channel i of chans, of stream s,
// with t, its tree as filterTree filters it, taken from rc or put in it.
func (rc *residualCache) residuals(s *modularStream, t *channelTree, chans []Channel, i int) []entropySymbol {
	c := &chans[i]
	refs := s.references(chans, i, t.numRefs)
	sameRefs := func(e *residualEntry) bool {
		return slices.EqualFunc(e.refs, refs, func(pix []int32, o *Channel) bool {
			return o == nil && pix == nil || o != nil && sameSamples(pix, o.Pix)
		})
	}
	for _, e := range rc.entries {
		if sameSize(&e.ch, c) && slices.Equal(e.nodes, t.nodes) && sameSamples(e.ch.Pix, c.Pix) && sameRefs(e) {
			return e.syms
		}
	}
	e := &residualEntry{nodes: t.nodes, ch: *c, refs: make([][]int32, len(refs))}
	for k, o := range refs {
		if o != nil {
			e.refs[k] = o.Pix
		}
	}
	e.syms = appendResiduals(symbolBufs.get(len(c.Pix)), s, t, chans, i)
	rc.entries = append(rc.entries, e)
	return e.syms
}

// release returns the buffers of rc to their pools, once it is no longer
// used.
func (rc *residualCache) release() {
	for _, e := range rc.entries {
		symbolBufs.put(e.syms)
	}
	rc.entries = nil
}

// sameSamples reports whether a and b hold the same samples, which they
// do without comparing them if they are the same slice.
func sameSamples(a, b []int32) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0] || slices.Equal(a, b))
}

// appendResiduals appends to syms the residuals of channel i of chans, of
// stream s, with t, its tree as filterTree filters it, in the contexts of
// the leaves of t.
func appendResiduals(syms []entropySymbol, s *modularStream, t *channelTree, chans []Channel, i int) []entropySymbol {
	pix := chans[i].Pix
	s.predictFiltered(t, chans, i, func(leaf *maNode, prediction int64, at int) int32 {
		v := pix[at]
		syms = append(syms, entropySymbol{ctx: leaf.context, value: packSigned(int32(int64(v) - prediction))})
		return v
	}, nil)
	return syms
}

// maTreeSymbols returns the symbols that code tree, whose nodes are in the
// order that readTree reads them, breadth first. The multiplier of a leaf
// is coded as a shift, that of its lowest bit set, and a factor.
func maTreeSymbols(tree []maNode) []entropySymbol {
	var syms []entropySymbol
	for _, n := range tree {
		syms = append(syms, entropySymbol{treePropertyContext, uint32(n.property + 1)})
		if n.property >= 0 {
			syms = append(syms, entropySymbol{treeSplitValContext, packSigned(n.split)})
			continue
		}
		mulLog := uint32(0)
		for n.multiplier>>mulLog&1 == 0 && mulLog < 30 {
			mulLog++
		}
		syms = append(syms,
			entropySymbol{treePredictorContext, uint32(n.predictor)},
			entropySymbol{treeOffsetContext, packSigned(n.offset)},
			entropySymbol{treeMultiplierLogContext, mulLog},
			entropySymbol{treeMultiplierBitsContext, n.multiplier>>mulLog - 1},
		)
	}
	return syms
}
