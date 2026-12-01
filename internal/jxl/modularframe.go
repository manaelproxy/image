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
// It returns a FormatError for a malformed stream, io.ErrUnexpectedEOF
// when a section ends early, and an UnsupportedError for a frame that
// the package cannot decode yet: a VarDCT frame, one of several groups,
// one with patches, splines or noise, and one whose stream has
// transforms.
func DecodeModular(codestream []byte, h *Headers, fr *Frame) ([]Channel, error) {
	f := &fr.Header
	d := &fr.Dimensions
	if f.Encoding != Modular {
		return nil, UnsupportedError("VarDCT frame")
	}
	if d.NumGroups() > 1 {
		return nil, UnsupportedError("Modular frame of several groups")
	}
	switch {
	case f.Flags&FlagPatches != 0:
		return nil, UnsupportedError("patches")
	case f.Flags&FlagSplines != 0:
		return nil, UnsupportedError("splines")
	case f.Flags&FlagNoise != 0:
		return nil, UnsupportedError("noise")
	}
	sec := fr.LFGlobal()
	if sec.Start < 0 || sec.Start > sec.End || sec.End > len(codestream) {
		return nil, errors.New("jxl: section outside the codestream")
	}
	r := newBitReader(codestream[sec.Start:sec.End])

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
