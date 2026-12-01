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
)

// The Modular encoder writes a codestream of a single lossless Modular
// frame that DecodeModular reads (Sneyers et al. 2025, Section 5): the
// headers, the header of the frame and its table of contents, and the
// Modular stream of LfGlobal, which codes every channel of a frame of one
// group. The stream has no transforms and an MA tree of its own, taken
// from the trees of fixedTrees, which are the same for every image: the
// encoder writes the stream with each and keeps the smallest. It does not
// build a tree from the samples, which libjxl's encoder does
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

// maxEncodedGroupShift is the largest GroupSizeShift, for groups of 1024
// × 1024, and the encoder writes frames of a single group.
const maxEncodedGroupShift = 3

// errOneGroup is returned for an image larger than a group of the
// largest size, which needs a frame of several groups.
var errOneGroup = UnsupportedError("encoding an image larger than 1024 × 1024")

// EncodeModular returns a codestream of the headers h and a single
// lossless Modular frame of the samples chans, and the level, 5 or 10,
// that the codestream needs. The channels are those that DecodeModular
// returns for the frame: the colour channels, one for a greyscale image
// and three otherwise, and then each extra channel, of the size of the
// image divided by 2^DimShift, rounded up. Their shifts are ignored.
//
// The headers are written as h gives them, except Modular16BitBuffers,
// which the encoder sets: to true when every channel has 12 bits or
// fewer, which level 5 needs, and to false otherwise. It returns an
// UnsupportedError for headers that it does not write, XYB, floating-point
// samples or more than 16 bits, a preview, an animation or extensions,
// and for an image larger than one group of 1024 × 1024, and another error
// for headers that do not survive coding, as a field that is out of the
// range of its coding or not the default that a field which is not coded
// takes, and for channels that do not match the headers or samples
// outside the range of the bit depth.
func EncodeModular(h *Headers, chans []Channel) ([]byte, int, error) {
	hh := *h
	hh.Len = 0
	m := &hh.Metadata
	if err := checkEncodable(&hh); err != nil {
		return nil, 0, err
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
			return nil, 0, err
		}
	}
	w.pad()
	parsed, err := ParseHeaders(w.b, level)
	if err != nil {
		return nil, 0, fmt.Errorf("jxl: headers that cannot be encoded: %w", err)
	}
	if !sameHeaders(parsed, &hh) {
		return nil, 0, errors.New("jxl: headers that do not survive coding")
	}

	shapes, err := frameChannels(parsed, chans)
	if err != nil {
		return nil, 0, err
	}
	shift := uint32(0)
	for 128<<shift < max(parsed.Size.Width, parsed.Size.Height) {
		if shift == maxEncodedGroupShift {
			return nil, 0, errOneGroup
		}
		shift++
	}
	f := losslessFrameHeader(&parsed.Metadata, parsed.Size, shift)

	// LfGlobal: the default LF dequantisation factors, no global tree,
	// and the Modular stream that codes every channel.
	var sec bitWriter
	sec.bool(true)
	sec.bool(false)
	sec.append(encodeModularStream(shapes, 0, encodedBits(&parsed.Metadata)))
	sec.pad()
	if uint64(len(sec.b)) > maxSectionSize {
		return nil, 0, fmt.Errorf("jxl: section of %d bytes", len(sec.b))
	}
	w.frameHeader(&f, &parsed.Metadata, parsed.Size)
	if err := writeTOC(&w, []uint32{uint32(len(sec.b))}, nil); err != nil {
		return nil, 0, err
	}
	return append(w.b, sec.b...), level, nil
}

// checkEncodable returns an error for headers that the encoder does not
// write, or whose fields do not fit their coding.
func checkEncodable(h *Headers) error {
	m := &h.Metadata
	switch {
	case m.XYBEncoded || m.Color.ColorSpace == XYB:
		return UnsupportedError("encoding XYB")
	case m.Preview != nil:
		return UnsupportedError("encoding a preview")
	case m.Animation != nil:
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
// more than 16 bits, an image beyond its limits, an ICC profile of more
// than 2^22 bytes, more than 4 extra channels or a black channel, and 5
// otherwise.
func encodedLevel(h *Headers) int {
	m := &h.Metadata
	w, ht := uint64(h.Size.Width), uint64(h.Size.Height)
	switch {
	case !m.Modular16BitBuffers,
		w > level5.maxDimension || ht > level5.maxDimension || w*ht > level5.maxPixels,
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
// image of headers h, and returns them with the shifts of those
// channels.
func frameChannels(h *Headers, chans []Channel) ([]Channel, error) {
	m := &h.Metadata
	numColor := 3
	if m.Color.ColorSpace == Gray {
		numColor = 1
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
		w := int(divCeil(uint64(h.Size.Width), 1<<shift))
		ht := int(divCeil(uint64(h.Size.Height), 1<<shift))
		if c.Width != w || c.Height != ht || len(c.Pix) != w*ht {
			return nil, fmt.Errorf("jxl: channel %d of %d×%d with %d samples, want %d×%d", i, c.Width, c.Height, len(c.Pix), w, ht)
		}
		top := int32(1)<<bd.BitsPerSample - 1
		for j, v := range c.Pix {
			if v < 0 || v > top {
				return nil, fmt.Errorf("jxl: channel %d: sample %d at (%d, %d) outside the %d-bit range", i, v, j%w, j/w, bd.BitsPerSample)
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

// encodedBits returns the largest bit depth of the channels of an image
// of metadata m.
func encodedBits(m *ImageMetadata) uint32 {
	bits := m.BitDepth.BitsPerSample
	for _, e := range m.ExtraChannels {
		bits = max(bits, e.BitDepth.BitsPerSample)
	}
	return bits
}

// encodeModularStream returns the Modular stream, of index stream among
// those of its frame, that codes chans, whose samples have at most bits
// bits: a group header with no transforms and the default parameters of
// the self-correcting predictor, a tree of its own and the residuals of
// each channel in turn (Section 5; the stream that decodeModular reads).
// The tree is that of fixedTrees whose stream is the smallest.
func encodeModularStream(chans []Channel, stream int32, bits uint32) *bitWriter {
	widest := 0
	for _, c := range chans {
		widest = max(widest, c.Width)
	}
	var best *bitWriter
	for _, tree := range fixedTrees(len(chans), bits) {
		w := new(bitWriter)
		w.bool(false) // use_global_tree
		w.bool(true)  // the default parameters of the self-correcting predictor
		w.u32(numTransformsDist, 0)
		writeTreeStream(w, tree, chans, stream, uint32(widest))
		if best == nil || w.n < best.n {
			best = w
		}
	}
	return best
}

// writeTreeStream writes the tree, as readTree reads it, and the residuals
// of chans, with the tree as the stream of the given index uses it and
// the LZ77 distances of rows of the given width.
func writeTreeStream(w *bitWriter, tree []maNode, chans []Channel, stream int32, rowWidth uint32) {
	// The contexts are those of the tree and of its leaves, and the
	// symbols in them: neither write can fail.
	_ = writeEntropyStream(w, numTreeContexts, maTreeSymbols(tree), entropyOptions{lz77: true})
	leaves := 0
	total := 0
	for _, n := range tree {
		if n.property < 0 {
			leaves++
		}
	}
	for _, c := range chans {
		total += len(c.Pix)
	}
	syms := make([]entropySymbol, 0, total)
	s := &modularStream{tree: tree, wp: defaultWPHeader, stream: stream}
	for i := range chans {
		pix := chans[i].Pix
		s.predictChannel(chans, i, func(leaf *maNode, prediction int64, at int) int32 {
			v := pix[at]
			syms = append(syms, entropySymbol{ctx: leaf.context, value: packSigned(int32(int64(v) - prediction))})
			return v
		}, nil)
	}
	_ = writeEntropyStream(w, leaves, syms, entropyOptions{lz77: true, distanceMultiplier: rowWidth})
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
