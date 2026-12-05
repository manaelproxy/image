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
	"io"
	"math"
	"math/bits"
	"slices"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// maxDecodedSamples bounds the samples of an image that Decode decodes,
// and so of its frames, which are no larger, so that their number, and
// that of the bytes they take, fits in an int. Only a 32-bit platform
// reaches it within the limits of a level.
const maxDecodedSamples = math.MaxInt / 8

// Decode decodes the still image of codestream, whose headers h
// ParseHeaders read for the given level, to its samples (Sneyers et al.
// 2025, Sections 3.2.4, 4.1.4, 4.2, 4.3.6, 6, 7.2, 7.3 and 9.3; the render
// pipeline that libjxl's PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc builds). The codestream holds frames up to the
// last, besides a preview frame, which is skipped: LF frames, which code
// the LF image of the frames after them, and frames that are composited
// as a compositor composites them, the last of which is the image. The
// colour channels of a Modular frame are converted to samples, and
// those of a VarDCT frame reconstructed; they are filtered by the
// restoration filters that the frame header asks for, and those of an
// XYB frame converted to the colour encoding of the image. Colour and
// extra channels coded at a lower resolution are upsampled, and a frame
// that is cropped or not blended by replacing the canvas is blended onto
// the reference slots that it names. Spot colour channels are rendered
// into the colour channels of the image. Each frame is decoded, so that
// a malformed one returns its error, but a frame that is neither the
// last nor blended onto by a later one is not rendered.
//
// The samples are those of libjxl's decoder, in the colour space of the
// image. Integers of at most 16 bits of a lossless frame are the samples
// of the channel, clamped to the range of the bit depth; where libjxl
// computes in floating point, to reconstruct, filter, convert, blend,
// upsample them or render spot colours into them, they are its result,
// within the rounding of float32 and its approximations of powers,
// rounded to the nearest integer as libjxl rounds them into a buffer of
// 16-bit samples. Other samples are its floating-point samples.
//
// It returns a FormatError for a malformed codestream, io.ErrUnexpectedEOF
// when it ends early, and an UnsupportedError for one that the package
// cannot decode yet: an animation of more than one displayed frame,
// which DecodeFrames decodes, more than 65536 frames, more than one
// LF frame of a level before the same frame, a frame with patches,
// splines or noise, and an XYB image of a colour encoding that libjxl
// converts to only with a colour management system. An image or a frame of more samples
// than an int counts, or frames of more pixels together, which only a
// 32-bit platform reaches within the limits of a level, are unsupported
// too.
func Decode(codestream []byte, h *Headers, level int) (*Image, error) {
	return decode(codestream, h, level, false)
}

// DecodeFloat decodes the image of codestream as Decode does, with the
// errors of Decode, but returns every channel in floating point, as
// libjxl's decoder returns floating-point output (WriteToOutputStage in
// lib/jxl/render_pipeline/stage_write.cc, which writes the samples of a
// floating-point buffer as the render pipeline gives them): the samples
// that Decode rounds to integers of at most 16 bits are returned as they
// are, neither rounded nor clamped, and the integers of a lossless frame
// are multiplied by 1 / (2^bits − 1), as libjxl converts them
// (ModularFrameDecoder::ModularImageToDecodedRect in
// lib/jxl/dec_modular.cc), without being clamped to the range of the bit
// depth. It is for an image whose colour or alpha samples are returned
// in floating point, so that the others are those of libjxl too.
func DecodeFloat(codestream []byte, h *Headers, level int) (*Image, error) {
	return decode(codestream, h, level, true)
}

// DecodeFrames decodes the frames of codestream, whose headers h
// ParseHeaders read for the given level, as Decode decodes those of a
// still image, and calls yield with each frame that a decoder that
// coalesces frames returns, in order, and its duration in ticks of the
// animation (Sneyers et al. 2025, Sections 3.1.3 and 3.2.4;
// JxlDecoderProcessCodestream in libjxl's lib/jxl/decode.cc): each
// displayed frame that has a duration or is the last, as the canvas once
// it and the frames of duration 0 before it, its layers, are composited,
// with the samples of Decode. A still image is the one frame of its last,
// of duration 0. The canvas and the reference slots are held from one
// frame to the next, and an Image given to yield shares no samples with
// them, so that yield may keep it. An error from yield stops decoding and
// is returned.
//
// It returns the errors of Decode, but decodes an animation of any number
// of displayed frames up to the 65536 frames of the codestream that
// Decode decodes.
func DecodeFrames(codestream []byte, h *Headers, level int, yield func(img *Image, duration uint32) error) error {
	return decodeFrames(codestream, h, level, false, true, yield)
}

// decode decodes the image of codestream, as DecodeFloat does if float
// is set and as Decode does otherwise.
func decode(codestream []byte, h *Headers, level int, float bool) (*Image, error) {
	var img *Image
	err := decodeFrames(codestream, h, level, float, false, func(m *Image, _ uint32) error {
		img = m
		return nil
	})
	return img, err
}

// decodeFrames decodes the frames of codestream, as DecodeFrames does if
// anim is set and as Decode does otherwise, with every channel in
// floating point, as DecodeFloat returns them, if float is set.
func decodeFrames(codestream []byte, h *Headers, level int, float, anim bool, yield func(*Image, uint32) error) error {
	if err := CheckImageSize(h); err != nil {
		return err
	}
	frames, err := planFrames(codestream, h, level, anim)
	if err != nil {
		return err
	}
	var out *xybOutput
	if slices.ContainsFunc(frames, func(s plannedFrame) bool { return s.xyb }) {
		if out, err = newXYBOutput(h); err != nil {
			return err
		}
	}
	c := &compositor{h: h, float: float}
	var lf lfImages
	for _, s := range frames {
		// The frame is read again, as planFrames read it, rather than
		// kept from then.
		fr, err := ParseFrame(codestream, s.offset, h, level)
		if err != nil {
			return err
		}
		f := &fr.Header
		if f.Type == LFFrame {
			// An LF frame is kept as its colour channels at its size,
			// filtered and before its colour transform, as the render
			// pipeline of libjxl's decoder keeps it for the frames that
			// use it (the stage that PassesDecoderState::PreparePipeline
			// in lib/jxl/dec_cache.cc adds for a frame of a dc_level),
			// until another LF frame of its level replaces it. Its extra
			// channels are decoded and dropped.
			color, _, err := frameColor(codestream, h, fr, &lf)
			if err != nil {
				return err
			}
			lf[f.LFLevel-1] = &color
			continue
		}
		// A frame that is shown returns its image, and the others nil.
		img, err := c.decodeFrame(codestream, fr, &lf, out, s.keep)
		if err != nil {
			return err
		}
		if img != nil {
			if err := yield(img, f.Duration); err != nil {
				return err
			}
		}
	}
	return nil
}

// decodeFrame decodes frame fr, which is not an LF frame, and renders it
// with c.render, the LF image of the frame, if it uses one, being that of
// lf and the XYB colour being converted by out.
func (c *compositor) decodeFrame(codestream []byte, fr *Frame, lf *lfImages, out *xybOutput, save bool) (*Image, error) {
	h := c.h
	f := &fr.Header
	// The colour channels of a Modular frame that is neither XYB nor
	// YCbCr are converted as they are rendered, unless they are upsampled,
	// which frameColor does first.
	if f.Encoding == Modular && f.ColorTransform == ColorTransformNone && f.Upsampling == 1 {
		if _, err := lf.of(fr); err != nil {
			return nil, err
		}
		chans, err := DecodeModular(codestream, h, fr)
		if err != nil {
			return nil, err
		}
		return c.render(fr, chans, nil, nil, save)
	}

	color, extra, err := frameColor(codestream, h, fr, lf)
	if err != nil {
		return nil, err
	}
	// render converts the colour of an XYB frame, so that it renders spot
	// colours into its linear light where libjxl's render pipeline does.
	var xyb *xybOutput
	switch f.ColorTransform {
	case ColorTransformXYB:
		xyb = out
	case ColorTransformYCbCr:
		ycbcrToRGB(&color)
	}
	numColor := 3
	if h.Metadata.Color.ColorSpace == Gray {
		numColor = 1
	}
	chans := append(make([]Channel, numColor, numColor+len(extra)), extra...)
	return c.render(fr, chans, &color, xyb, save)
}

// ReconstructJPEG writes to w the JPEG file that a JPEG XL file
// recompressed losslessly (Sneyers et al. 2025, Sections 1.1.13 and
// 2.4.3), as libjxl's decoder writes it: codestream, of the given level,
// and boxes, the other boxes of the file, as jxlcontainer.Reader returns
// them, among which the 'jbrd' box of the reconstruction data. The JPEG
// file is the one that the reconstruction data describe, as
// jpegdata.Encode writes it, completed with the quantised DCT
// coefficients and the quantisation tables of the one VarDCT frame of
// the codestream, and with the ICC profile of the codestream and the
// Exif and the XMP of the first 'Exif' and 'xml ' boxes, decompressed
// from a 'brob' box, for the APPn segments that the reconstruction data
// mark as theirs. libjxl's decoder uses a 'jbrd' box only before the
// first frame, which the caller checks with
// jxlcontainer.Reader.JPEGReconstructionOffset.
//
// It returns an UnsupportedError for a file without a 'jbrd' box, the
// errors of ParseHeaders, ParseFrame, DecodeLF and DecodeHF for the
// codestream, and a FormatError for reconstruction data that are
// malformed or that describe a JPEG file that the rest of the file does
// not complete, as the package documentation lists. A FormatError that
// jpegdata.Encode finds as it writes the file may follow part of it;
// errors from w are returned as they are.
func ReconstructJPEG(w io.Writer, codestream []byte, level int, boxes []jxlcontainer.Box) error {
	var jbrd []byte
	found := false
	for _, b := range boxes {
		if b.Type == jxlcontainer.TypeJPEGReconstruction {
			if found {
				return FormatError("more than one 'jbrd' box")
			}
			jbrd, found = b.Data, true
		}
	}
	if !found {
		return UnsupportedError("JPEG XL file without JPEG reconstruction data")
	}
	h, err := ParseHeaders(codestream, level)
	if err != nil {
		return err
	}
	rec, err := readJPEGReconstruction(jbrd)
	if err != nil {
		return err
	}
	if err := rec.readMetadata(h.ICC, boxes); err != nil {
		return err
	}
	fr, err := jpegFrame(codestream, h, level)
	if err != nil {
		return err
	}
	if err := rec.readFrame(codestream, h, fr); err != nil {
		return err
	}
	rec.j.Width, rec.j.Height = int(fr.Dimensions.Width), int(fr.Dimensions.Height)
	err = jpegdata.Encode(w, rec.j)
	var fe jpegdata.FormatError
	if errors.As(err, &fe) {
		return FormatError("JPEG reconstruction data of a JPEG file that cannot be written: " + string(fe))
	}
	return err
}

// CheckImageSize returns the UnsupportedError that Decode returns for an
// image of headers h of more samples than maxDecodedSamples, which only
// an int of 32 bits reaches within the limits of a level, and nil
// otherwise, without decoding a frame. FrameScan checks each frame, which
// may be larger than the image, against the same bound.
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

// frameColor decodes frame fr, a VarDCT frame, a Modular frame in XYB or
// YCbCr, an upsampled Modular frame or an LF frame, and returns its
// colour channels at the upsampled size of the frame, in floating point,
// Cb and Cr of a YCbCr frame upsampled from their chroma subsampling,
// filtered by the restoration filters of the frame at the size at which
// they are coded, then upsampled, and before its colour transform, and
// its extra channels. The LF image of a frame that uses an LF frame is
// that of lfImages.
func frameColor(codestream []byte, h *Headers, fr *Frame, lfImages *lfImages) ([3]Plane, []Channel, error) {
	var color [3]Plane
	lfImage, err := lfImages.of(fr)
	if err != nil {
		return color, nil, err
	}
	f := &fr.Header
	if f.Encoding == VarDCT {
		lf, err := decodeLF(codestream, h, fr, lfImage, false)
		if err != nil {
			return color, nil, err
		}
		hf, err := DecodeHF(codestream, h, fr, lf)
		if err != nil {
			return color, nil, err
		}
		if color, err = lf.reconstruct(h, fr, hf); err != nil {
			return color, nil, err
		}
		upsampleColor(&color, fr, &h.Transform)
		return color, hf.Channels, nil
	}

	chans, factors, err := decodeModularFrame(codestream, h, fr)
	if err != nil {
		return color, nil, err
	}
	numColor := len(chans) - len(h.Metadata.ExtraChannels)
	if f.ColorTransform == ColorTransformXYB {
		color = modularXYB(chans, &factors)
	} else {
		// The colour channels of a frame that is not XYB encoded are
		// converted as the render pipeline converts them, the channel of
		// greyscale into each of the three (ModularImageToDecodedRect in
		// libjxl's lib/jxl/dec_modular.cc). Cb and Cr of a YCbCr frame,
		// coded at their chroma subsampling, are then upsampled before the
		// restoration filters, as those of a VarDCT frame are (Sneyers et
		// al. 2025, Section 4.2.3; the chroma upsampling stages that
		// PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc adds
		// first).
		r := &renderer{h: h}
		cs := f.ChromaSubsampling
		width, height := int(fr.Dimensions.Width), int(fr.Dimensions.Height)
		for c := range color {
			src := &chans[min(c, numColor-1)]
			p := Plane{Width: src.Width, Height: src.Height, Pix: make([]float32, len(src.Pix))}
			r.toFloat(p.Pix, src.Pix, h.Metadata.BitDepth)
			if cs.HShift(c) != 0 {
				p = upsampleChroma(p, true, width)
			}
			if cs.VShift(c) != 0 {
				p = upsampleChroma(p, false, height)
			}
			color[c] = p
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
	upsampleColor(&color, fr, &h.Transform)
	return color, chans[numColor:], nil
}

// upsampleColor upsamples color, the colour channels of frame fr at the
// size at which they are coded, filtered and before the colour transform,
// to the upsampled size of the frame, if the frame upsamples them, with
// the filter that upsamples extra channels and the weights of t. libjxl's
// render pipeline upsamples them there, after the restoration filters
// and before the colour transform (Sneyers et al. 2025, Section 7.3; the
// upsampling stages that PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc adds for the colour channels). Each channel at the
// size at which it is coded is released once it is upsampled.
func upsampleColor(color *[3]Plane, fr *Frame, t *CustomTransformData) {
	up := fr.Header.Upsampling
	if up == 1 {
		return
	}
	shift := bits.Len32(up) - 1
	kernels := upsamplingKernels(shift, t)
	w, h := int(fr.Dimensions.UpsampledWidth), int(fr.Dimensions.UpsampledHeight)
	for c := range color {
		p := &color[c]
		*p = Plane{Width: w, Height: h, Pix: upsample(p.Pix, p.Width, p.Height, shift, kernels, 0, 0, w, h)}
	}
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
