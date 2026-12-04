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
	"fmt"
	"math"
)

// maxDecodedSamples bounds the samples of an image or a frame that Decode
// decodes, so that their number, and that of the bytes they take, fits
// in an int. Only a 32-bit platform reaches it within the limits of a
// level.
const maxDecodedSamples = math.MaxInt / 8

// Decode decodes the still image of codestream, whose headers h
// ParseHeaders read for the given level, to its samples (Sneyers et al.
// 2025, Sections 4.1.4, 4.2, 6, 7.2, 7.3 and 9.3; the render pipeline
// that libjxl's PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc builds). The codestream holds a single frame,
// besides a preview frame, which is skipped, and the LF frames that
// code its LF image, which are decoded first. The colour channels of a
// Modular frame are converted to samples, and those of a VarDCT frame
// reconstructed; they are filtered by the restoration filters that the
// frame header asks for, and those of an XYB frame converted to the
// colour encoding of the image. An extra channel coded at a lower
// resolution is upsampled, and a frame that is cropped or not blended by
// replacing the canvas is blended onto a canvas of zeros, the reference
// frame that no earlier frame filled.
//
// The samples are those of libjxl's decoder, in the colour space of the
// image. Integers of at most 16 bits of a lossless frame are the samples
// of the channel, clamped to the range of the bit depth; where libjxl
// computes in floating point, to reconstruct, filter, convert, blend or
// upsample them, they are its result, within the rounding of float32 and
// its approximations of powers, rounded to the nearest integer as libjxl
// rounds them into a buffer of 16-bit samples. Other samples are its
// floating-point samples.
//
// It returns a FormatError for a malformed codestream, io.ErrUnexpectedEOF
// when it ends early, and an UnsupportedError for one that the package
// cannot decode yet: an image of several frames, such as an animation, or
// whose frame refers to others, YCbCr in a Modular frame, a frame with
// patches, splines or noise, the colour channels upsampled, and an XYB
// image of a colour encoding that libjxl converts to only with a colour
// management system, or of the PQ or HLG transfer function. An image or
// a frame of more samples than an int counts, which only a 32-bit
// platform reaches within the limits of a level, is unsupported too.
func Decode(codestream []byte, h *Headers, level int) (*Image, error) {
	fr, lfFrames, err := stillFrame(codestream, h, level)
	if err != nil {
		return nil, err
	}
	for _, f := range append(lfFrames, fr) {
		if err := checkRendered(f); err != nil {
			return nil, err
		}
	}
	if err := CheckImageSize(h); err != nil {
		return nil, err
	}
	d := &fr.Dimensions
	if uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight)*numChannels(h) > maxDecodedSamples {
		return nil, UnsupportedError("image too large for the address space")
	}
	f := &fr.Header
	var out *xybOutput
	if f.ColorTransform == ColorTransformXYB {
		if out, err = newXYBOutput(h); err != nil {
			return nil, err
		}
	}
	lfImages, err := decodeLFFrames(codestream, h, lfFrames)
	if err != nil {
		return nil, err
	}
	if f.Encoding == Modular && f.ColorTransform == ColorTransformNone {
		if _, err := lfImages.of(fr); err != nil {
			return nil, err
		}
		chans, err := DecodeModular(codestream, h, fr)
		if err != nil {
			return nil, err
		}
		return render(h, fr, chans, nil)
	}

	color, extra, err := frameColor(codestream, h, fr, &lfImages)
	if err != nil {
		return nil, err
	}
	switch f.ColorTransform {
	case ColorTransformXYB:
		out.convert(&color)
	case ColorTransformYCbCr:
		ycbcrToRGB(&color)
	}
	// A greyscale image takes the first channel, which is grey in an XYB
	// image and, in a YCbCr one, R, G and B of the same value
	// (WriteToOutputStage in libjxl's
	// lib/jxl/render_pipeline/stage_write.cc).
	numColor := 3
	if h.Metadata.Color.ColorSpace == Gray {
		numColor = 1
	}
	chans := append(make([]Channel, numColor, numColor+len(extra)), extra...)
	return render(h, fr, chans, color[:numColor])
}

// CheckImageSize returns the UnsupportedError that Decode returns for an
// image of headers h of more samples than maxDecodedSamples, which only
// an int of 32 bits reaches within the limits of a level, and nil
// otherwise, without decoding a frame. Decode checks the size of each
// frame besides, which only the frame header gives.
func CheckImageSize(h *Headers) error {
	if uint64(h.Size.Width)*uint64(h.Size.Height)*numChannels(h) > maxDecodedSamples {
		return UnsupportedError("image too large for the address space")
	}
	return nil
}

// numChannels returns the number of channels that Decode counts for each
// pixel of the image of headers h: three colour channels, as many as it
// reconstructs for a greyscale VarDCT frame too, and the extra channels.
func numChannels(h *Headers) uint64 {
	return uint64(len(h.Metadata.ExtraChannels) + 3)
}

// frameColor decodes frame fr, a VarDCT frame or an XYB Modular one, and
// returns its colour channels at the size at which it codes them, in
// floating point, filtered by the restoration filters of the frame and
// before its colour transform, and its extra channels. The LF image of a
// frame that uses an LF frame is that of lfImages.
func frameColor(codestream []byte, h *Headers, fr *Frame, lfImages *lfImages) ([3]Plane, []Channel, error) {
	var color [3]Plane
	lfImage, err := lfImages.of(fr)
	if err != nil {
		return color, nil, err
	}
	f := &fr.Header
	if f.Encoding == VarDCT {
		lf, err := decodeLF(codestream, h, fr, lfImage)
		if err != nil {
			return color, nil, err
		}
		hf, err := DecodeHF(codestream, h, fr, lf)
		if err != nil {
			return color, nil, err
		}
		color, err = lf.reconstruct(h, fr, hf)
		return color, hf.Channels, err
	}

	chans, factors, err := decodeModularFrame(codestream, h, fr)
	if err != nil {
		return color, nil, err
	}
	numColor := len(chans) - len(h.Metadata.ExtraChannels)
	if f.ColorTransform == ColorTransformXYB {
		color = modularXYB(chans, &factors)
	} else {
		// An LF frame of an image that is not XYB encoded holds the colour
		// channels as the render pipeline converts them, the channel of
		// greyscale in each of the three.
		r := &renderer{h: h}
		for c := range color {
			src := &chans[min(c, numColor-1)]
			color[c] = Plane{Width: src.Width, Height: src.Height, Pix: make([]float32, len(src.Pix))}
			r.toFloat(color[c].Pix, src.Pix, h.Metadata.BitDepth)
		}
	}
	for c := range numColor {
		chans[c].Pix = nil
	}
	if fl := &f.Filter; fl.Gaborish || fl.EPFIterations > 0 {
		var invSigma []float32
		blocksX := 0
		if fl.EPFIterations > 0 {
			invSigma, blocksX = modularInvSigma(fl, color[0].Width, color[0].Height)
		}
		restore(&color, fl, invSigma, blocksX)
	}
	return color, chans[numColor:], nil
}

// modularXYB returns the X, Y and B of the colour channels of an XYB
// Modular frame, which code Y, X and B − Y as integers in steps of the
// dequantisation factors of the LF image factors
// (ModularFrameDecoder::ModularImageToDecodedRect in libjxl's
// lib/jxl/dec_modular.cc, which sums B − Y and Y in 32 bits, wrapping,
// before it converts them).
func modularXYB(chans []Channel, factors *[3]float32) [3]Plane {
	var out [3]Plane
	y := chans[0].Pix
	for c := range out {
		src := &chans[lfOrder[c]]
		p := Plane{Width: src.Width, Height: src.Height, Pix: make([]float32, len(src.Pix))}
		f := factors[c]
		for i, v := range src.Pix {
			if c == 2 {
				v += y[i]
			}
			p.Pix[i] = float32(v) * f
		}
		out[c] = p
	}
	return out
}

// lfImages holds, for each level of LF frame from 1 to 4, the X, Y and B
// of the last LF frame of that level decoded, or nil.
type lfImages [4]*[3]Plane

// of returns the LF image of frame fr, which an LF frame of the level
// above that of fr coded, or nil if fr does not use an LF frame. It
// returns a FormatError if fr uses one that no LF frame before it coded,
// as libjxl's decoder does for any frame that uses one
// (InitializePassesSharedState in lib/jxl/passes_state.cc).
func (l *lfImages) of(fr *Frame) (*[3]Plane, error) {
	f := &fr.Header
	if f.Flags&FlagUseLFFrame == 0 {
		return nil, nil
	}
	if f.LFLevel >= uint32(len(l)) || l[f.LFLevel] == nil {
		return nil, FormatError(fmt.Sprintf("frame uses an LF frame of level %d that no frame coded", f.LFLevel+1))
	}
	return l[f.LFLevel], nil
}

// decodeLFFrames decodes the LF frames frames, in order, each to its
// colour channels at its size, filtered and before its colour transform,
// as the render pipeline of libjxl's decoder keeps them for the frames
// that use them (the stage that PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc adds for a frame of a dc_level), and returns the
// last of each level. Its extra channels are decoded and dropped.
func decodeLFFrames(codestream []byte, h *Headers, frames []*Frame) (lfImages, error) {
	var l lfImages
	for _, fr := range frames {
		color, _, err := frameColor(codestream, h, fr, &l)
		if err != nil {
			return l, err
		}
		l[fr.Header.LFLevel-1] = &color
	}
	return l, nil
}
