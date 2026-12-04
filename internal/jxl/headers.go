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
	"io"
)

// signature is the codestream signature 0xff 0x0a (Sneyers et al. 2025,
// Section 3.1; kCodestreamMarker in libjxl's lib/jxl/headers.h).
var signature = [2]byte{0xff, 0x0a}

// Headers are the headers at the start of a codestream: its image
// dimensions, the image metadata and the custom transform data.
type Headers struct {
	// Size is the size of the image.
	Size Dimensions
	// Metadata is the image metadata.
	Metadata ImageMetadata
	// Transform holds the custom upsampling weights and XYB parameters.
	Transform CustomTransformData
	// ICC is the embedded ICC profile, which follows the other headers
	// when Metadata.Color.WantICC is set, and is nil otherwise.
	ICC []byte
	// Len is the number of bytes of the codestream, signature included,
	// that the headers take: the frames start at this offset.
	Len int
}

// Dimensions are a width and a height in pixels, both at least 1.
type Dimensions struct {
	Width, Height uint32
}

// Level limits (Sneyers et al. 2025, Section 2.4.6, for the pixel counts
// and the number of extra channels; libjxl's VerifyLevelSettings in
// lib/jxl/encode.cc for the limit on each dimension).
type levelLimits struct {
	maxDimension    uint64
	maxPixels       uint64
	maxExtraChannel uint32
}

var (
	level5  = levelLimits{maxDimension: 1 << 18, maxPixels: 1 << 28, maxExtraChannel: 4}
	level10 = levelLimits{maxDimension: 1 << 30, maxPixels: 1 << 40, maxExtraChannel: 256}
)

// limitsOf returns the limits of level, 5 or 10, and an UnsupportedError
// for any other level.
func limitsOf(level int) (levelLimits, error) {
	switch level {
	case 5:
		return level5, nil
	case 10:
		return level10, nil
	}
	return levelLimits{}, UnsupportedError(fmt.Sprintf("level %d", level))
}

// ParseHeaders reads the headers at the start of codestream, which begins
// with the signature, for a codestream of the given level, 5 or 10 as
// jxlcontainer.Reader.Level returns it.
//
// It returns a FormatError for a malformed header or one that exceeds the
// limits of the level, io.ErrUnexpectedEOF when codestream ends before
// the headers do, and an UnsupportedError for a valid codestream that
// this package cannot parse yet: one with an extra channel of a type it
// does not know.
func ParseHeaders(codestream []byte, level int) (*Headers, error) {
	h, _, err := parseHeaders(codestream, level, maxICCSize)
	return h, err
}

// ParseHeadersMaxICC is ParseHeaders, but returns an UnsupportedError for
// an embedded ICC profile of more than maxICC bytes, which it reports
// once the first bytes of the profile's stream, which give its size, are
// decoded, so that it allocates no more than about maxICC bytes for the
// profile. A maxICC of more than 2^28, the most that the format codes,
// is taken as 2^28.
func ParseHeadersMaxICC(codestream []byte, level, maxICC int) (*Headers, error) {
	h, _, err := parseHeaders(codestream, level, min(uint64(max(maxICC, 0)), maxICCSize))
	return h, err
}

// parseHeaders is ParseHeaders, with an embedded ICC profile of at most
// maxICC bytes, and also returns the position, in bits after the
// signature, at which the headers end before the ICC profile and the
// padding.
func parseHeaders(codestream []byte, level int, maxICC uint64) (*Headers, uint64, error) {
	limits, err := limitsOf(level)
	if err != nil {
		return nil, 0, err
	}
	if len(codestream) < len(signature) {
		if string(codestream) == string(signature[:len(codestream)]) {
			return nil, 0, io.ErrUnexpectedEOF
		}
		return nil, 0, FormatError("missing codestream signature")
	}
	if [2]byte(codestream) != signature {
		return nil, 0, FormatError("missing codestream signature")
	}

	// The order of the headers is that of libjxl's JxlDecoderReadBasicInfo
	// and JxlDecoderReadAllHeaders in lib/jxl/decode.cc: the SizeHeader,
	// the ImageMetadata, the CustomTransformData, the ICC profile if the
	// colour encoding wants one, and then zero bits up to a byte boundary.
	r := newBitReader(codestream[len(signature):])
	h := new(Headers)
	h.Size = readSizeHeader(r)
	if r.err == nil {
		checkLevel(r, h.Size, limits)
	}
	if r.err != nil {
		return nil, 0, r.err
	}
	h.Metadata = readImageMetadata(r, limits)
	if r.err != nil {
		return nil, 0, r.err
	}
	h.Transform = readCustomTransformData(r, h.Metadata.XYBEncoded)
	if r.err != nil {
		return nil, 0, r.err
	}
	iccPos := r.pos
	if h.Metadata.Color.WantICC {
		if h.ICC = readICC(r, maxICC); r.err != nil {
			return nil, 0, r.err
		}
	}
	r.zeroPadToByte()
	if r.err != nil {
		return nil, 0, r.err
	}
	h.Len = len(signature) + int(r.pos/8)
	return h, iccPos, nil
}

// checkLevel checks the image dimensions against the limits of the
// level, in 64 bits so that the pixel count cannot overflow.
func checkLevel(r *bitReader, d Dimensions, limits levelLimits) {
	w, h := uint64(d.Width), uint64(d.Height)
	if w > limits.maxDimension || h > limits.maxDimension || w*h > limits.maxPixels {
		r.invalid("image of %d×%d exceeds the limits of the level", w, h)
	}
}

// aspectRatios are the seven fixed ratios of width to height that a
// SizeHeader or PreviewHeader selects with a ratio of 1 to 7 (Sneyers
// et al. 2025, Section 3.1.1; FixedAspectRatios in libjxl's
// lib/jxl/headers.cc gives their order).
var aspectRatios = [7]struct{ num, den uint64 }{
	{1, 1}, {12, 10}, {4, 3}, {3, 2}, {16, 9}, {5, 4}, {2, 1},
}

// widthFromRatio returns floor(height × ratio), which the 64 bits make
// exact: a height below 2^31 times a numerator of at most 16 cannot
// overflow, and the width is below 2^32.
func widthFromRatio(ratio uint32, height uint32) uint32 {
	a := aspectRatios[ratio-1]
	return uint32(uint64(height) * a.num / a.den)
}

// sizeDist is the U32 of a dimension of a SizeHeader that is not small:
// 1 + u(9), 1 + u(13), 1 + u(18) or 1 + u(30).
var sizeDist = [4]dist{bitsOffset(9, 1), bitsOffset(13, 1), bitsOffset(18, 1), bitsOffset(30, 1)}

// readSizeHeader reads a SizeHeader (Sneyers et al. 2025, Section 3.1.1;
// the fields and their coding are those of SizeHeader::VisitFields in
// libjxl's lib/jxl/headers.cc). The height comes first, as a multiple of
// 8 up to 256 in 5 bits when small is set; the width is then either
// derived from the height by one of the fixed aspect ratios, or coded as
// the height is. The bundle has no all_default bit.
func readSizeHeader(r *bitReader) Dimensions {
	small := r.bool()
	var d Dimensions
	if small {
		d.Height = (r.u(5) + 1) * 8
	} else {
		d.Height = r.u32(sizeDist)
	}
	switch ratio := r.u(3); {
	case ratio != 0:
		d.Width = widthFromRatio(ratio, d.Height)
	case small:
		d.Width = (r.u(5) + 1) * 8
	default:
		d.Width = r.u32(sizeDist)
	}
	return d
}

// Distributions of the dimensions of a PreviewHeader: in multiples of 8
// when div8 is set, and otherwise in pixels.
var (
	previewDiv8Dist = [4]dist{val(16), val(32), bitsOffset(5, 1), bitsOffset(9, 33)}
	previewDist     = [4]dist{bitsOffset(6, 1), bitsOffset(8, 65), bitsOffset(10, 321), bitsOffset(12, 1345)}
)

// readPreviewHeader reads a PreviewHeader, the dimensions of the preview
// frame (Sneyers et al. 2025, Section 3.1.1; PreviewHeader::VisitFields
// in libjxl's lib/jxl/headers.cc). It is coded as a SizeHeader is, with
// other distributions and with div8 in place of small. No distribution
// can give a zero, and a preview is at most 10880 pixels wide.
func readPreviewHeader(r *bitReader) Dimensions {
	div8 := r.bool()
	var d Dimensions
	if div8 {
		d.Height = r.u32(previewDiv8Dist) * 8
	} else {
		d.Height = r.u32(previewDist)
	}
	switch ratio := r.u(3); {
	case ratio != 0:
		d.Width = widthFromRatio(ratio, d.Height)
	case div8:
		d.Width = r.u32(previewDiv8Dist) * 8
	default:
		d.Width = r.u32(previewDist)
	}
	return d
}

// AnimationHeader describes an animation (Sneyers et al. 2025,
// Section 3.1.3).
type AnimationHeader struct {
	// TicksPerSecondNumerator and TicksPerSecondDenominator give the
	// number of ticks per second, the unit of frame durations, as a
	// rational number. Neither is zero.
	TicksPerSecondNumerator, TicksPerSecondDenominator uint32
	// NumLoops is the number of times the animation plays, 0 for ever.
	NumLoops uint32
	// HaveTimecodes reports whether each frame has an SMPTE timecode.
	HaveTimecodes bool
}

// readAnimationHeader reads an AnimationHeader, with the fields and
// coding of AnimationHeader::VisitFields in libjxl's lib/jxl/headers.cc.
// The bundle has no all_default bit.
func readAnimationHeader(r *bitReader) AnimationHeader {
	return AnimationHeader{
		TicksPerSecondNumerator:   r.u32([4]dist{val(100), val(1000), bitsOffset(10, 1), bitsOffset(30, 1)}),
		TicksPerSecondDenominator: r.u32([4]dist{val(1), val(1001), bitsOffset(8, 1), bitsOffset(10, 1)}),
		NumLoops:                  r.u32([4]dist{val(0), bitsOffset(3, 0), bitsOffset(16, 0), bitsOffset(32, 0)}),
		HaveTimecodes:             r.bool(),
	}
}
