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

import "math"

// maxDecodedSamples bounds the samples of an image or a frame that Decode
// decodes, so that their number, and that of the bytes they take, fits
// in an int. Only a 32-bit platform reaches it within the limits of a
// level.
const maxDecodedSamples = math.MaxInt / 8

// Decode decodes the still image of codestream, whose headers h
// ParseHeaders read for the given level, to its samples (Sneyers et al.
// 2025, Sections 4.1.4, 7.2, 7.3 and 9.3; the render pipeline that
// libjxl's PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc
// builds for a Modular frame). The codestream holds a single frame,
// besides a preview frame, which is skipped. Its channels are converted
// to samples, the colour channels filtered by the restoration filters
// that the frame header asks for, an extra channel coded at a lower
// resolution is upsampled, and a frame that is cropped or not blended by
// replacing the canvas is blended onto a canvas of zeros, the reference
// frame that no earlier frame filled.
//
// The samples are those of libjxl's decoder, in the colour space of the
// image. Integers of at most 16 bits are the samples of the channel,
// clamped to the range of the bit depth; where libjxl computes in
// floating point, to filter, blend or upsample them, they are its
// result, within the rounding of float32 for the filters, rounded to the
// nearest integer as libjxl rounds them into a buffer of 16-bit samples.
// Other samples are its floating-point samples.
//
// It returns a FormatError for a malformed codestream, io.ErrUnexpectedEOF
// when it ends early, and an UnsupportedError for one that the package
// cannot decode yet: an image of several frames, such as an animation, or
// whose frame refers to others, a VarDCT frame, XYB or YCbCr in a Modular
// frame, a frame that uses an LF frame or has patches, splines or noise,
// and the colour channels upsampled. An image or a frame of more samples
// than an int counts, which only a 32-bit platform reaches within the
// limits of a level, is unsupported too.
func Decode(codestream []byte, h *Headers, level int) (*Image, error) {
	fr, err := stillFrame(codestream, h, level)
	if err != nil {
		return nil, err
	}
	if err := checkRendered(fr); err != nil {
		return nil, err
	}
	d := &fr.Dimensions
	n := uint64(len(h.Metadata.ExtraChannels) + 3)
	if uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight)*n > maxDecodedSamples ||
		uint64(h.Size.Width)*uint64(h.Size.Height)*n > maxDecodedSamples {
		return nil, UnsupportedError("image too large for the address space")
	}
	chans, err := DecodeModular(codestream, h, fr)
	if err != nil {
		return nil, err
	}
	return render(h, fr, chans)
}
