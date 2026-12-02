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

package apng

import (
	"image"
	"time"

	"manael.org/x/image/internal/pngmeta"
)

// FormatError reports that the input is not a valid PNG or APNG
// datastream, or that EncodeAll was given an animation that APNG cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "apng: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid datastream that uses
// a feature outside the package's scope, or that exceeds its limits, or
// that EncodeAll was given an image too large for an int to count or
// index, as an int of 32 bits can be.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "apng: unsupported feature: " + string(e) }

// metaError returns an error of internal/pngmeta as one of the package.
func metaError(err error) error {
	switch e := err.(type) {
	case pngmeta.FormatError:
		return FormatError(e)
	case pngmeta.UnsupportedError:
		return UnsupportedError(e)
	}
	return err
}

// BlendMethod says how a frame is drawn onto the output buffer, as the
// blend_op field of its fcTL chunk codes it, PNG Third Edition, Section
// 11.3.6.2.
type BlendMethod uint8

const (
	// BlendSource replaces the pixels of the frame's region, alpha
	// included, APNG_BLEND_OP_SOURCE.
	BlendSource BlendMethod = 0
	// BlendOver composites the frame onto the output buffer by its alpha,
	// APNG_BLEND_OP_OVER.
	BlendOver BlendMethod = 1
)

// DisposalMethod says what happens to a frame's region of the output
// buffer once the frame has been displayed, as the dispose_op field of its
// fcTL chunk codes it, Section 11.3.6.2.
type DisposalMethod uint8

const (
	// DisposalNone leaves the output buffer as it is,
	// APNG_DISPOSE_OP_NONE.
	DisposalNone DisposalMethod = 0
	// DisposalBackground clears the frame's region to transparent black,
	// APNG_DISPOSE_OP_BACKGROUND.
	DisposalBackground DisposalMethod = 1
	// DisposalPrevious reverts the frame's region to what it was before
	// the frame was drawn, APNG_DISPOSE_OP_PREVIOUS.
	DisposalPrevious DisposalMethod = 2
)

// Animation is an animated PNG image, with its default image and its
// frames as they are coded, as image/gif's GIF holds them. DecodeAll
// returns one, and EncodeAll writes one.
type Animation struct {
	// Config is the size of the output buffer, the width and height of
	// the IHDR chunk, with the colour model of the canvases that Canvases
	// assembles: color.NRGBA64Model for a bit depth of 16 and
	// color.NRGBAModel otherwise. EncodeAll ignores the colour model.
	Config image.Config
	// LoopCount is the num_plays field of the acTL chunk: the number of
	// times the animation is played, 0 meaning without end. It is 1 for a
	// PNG datastream without an acTL chunk.
	LoopCount int
	// Default is the default image, from the IDAT chunks: the static image
	// that a decoder without APNG support displays, as image/png's Decode
	// returns it.
	Default image.Image
	// DefaultIsFrame reports whether Default is also the first frame, the
	// same image as Frames[0].Image. It is when an fcTL chunk comes before
	// the IDAT chunks, Section 4.9.1, and for a datastream without an acTL
	// chunk; otherwise the default image is not part of the animation.
	DefaultIsFrame bool
	// Frames are the frames in display order.
	Frames []Frame

	// ICCProfile is the ICC profile of the iCCP chunk, PNG Third Edition,
	// Section 11.3.2.3, Exif the Exif profile of the eXIf chunk, Section
	// 11.3.4.5, and XMP the XMP packet of the iTXt chunk with the keyword
	// XML:com.adobe.xmp, Section 11.3.3.1, Table 21, each nil or empty
	// when the datastream holds none. They are not parsed or applied, and
	// EncodeAll writes them as they are given: Exif is the TIFF-structured
	// Exif data starting with its byte-order mark, "II*\x00" or
	// "MM\x00*", without the "Exif\x00\x00" identifier that JPEG puts
	// before it, and XMP is the serialized XMP packet in UTF-8. The pixels
	// are not converted to or from the ICC profile, and no Exif or XMP
	// orientation is applied to them, so a caller that rotates the pixels
	// passes Exif and XMP whose orientation it has reset, or none.
	// DecodeAll returns them as the datastream holds them, with or
	// without an acTL chunk, and nil for each it does not hold, so that
	// EncodeAll writes a datastream read again with its metadata; XMP that
	// is not UTF-8, which DecodeAll returns as it is, EncodeAll rejects.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as image/png's Decode returns an image of the
	// IHDR chunk's colour type and bit depth: an *image.Gray,
	// *image.Gray16, *image.NRGBA, *image.NRGBA64, *image.RGBA,
	// *image.RGBA64 or *image.Paletted. Its bounds are the frame's region
	// of the output buffer, the width, height, x_offset and y_offset of
	// its fcTL chunk. EncodeAll takes an image of any type.
	Image image.Image
	// DelayNum and DelayDen are the delay_num and delay_den fields of the
	// fcTL chunk, the fraction of a second for which the frame is
	// displayed, as they are coded. Duration interprets them.
	DelayNum, DelayDen uint16
	// Blend is how the frame is drawn onto the output buffer.
	Blend BlendMethod
	// Dispose is what happens to the frame's region afterwards, as it is
	// coded. Canvases treats DisposalPrevious on the first frame as
	// DisposalBackground, as Section 11.3.6.2 says.
	Dispose DisposalMethod
}

// Duration returns how long the frame is displayed: DelayNum / DelayDen
// seconds, or DelayNum hundredths of a second when DelayDen is 0, as
// Section 11.3.6.2 says, rounded to the nearest nanosecond. A delay of 0
// asks for the next frame as quickly as possible; it is returned as 0, and
// a viewer may impose a lower bound.
func (f *Frame) Duration() time.Duration {
	den := uint64(f.DelayDen)
	if den == 0 {
		den = 100
	}
	return time.Duration((uint64(f.DelayNum)*uint64(time.Second) + den/2) / den)
}

// AnimationConfig is what the chunks of a PNG datastream say about the
// Animation that DecodeAll returns for it. DecodeAllConfig returns one.
type AnimationConfig struct {
	// Config is the output buffer, as Animation.Config holds it.
	// Canvases assembles the frames into one image of this size.
	Config image.Config
	// Frames is the number of frames, at most 65536, and 1 for a
	// datastream without an acTL chunk.
	Frames int
	// FramePixels is the number of pixels of the images that DecodeAll
	// decodes: the default image, and each frame that does not share it,
	// at most 2^28 together. DecodeAll holds each in up to 8 bytes per
	// pixel, and allocates as much again for an interlaced image while it
	// decodes it, since image/png decodes each of the seven passes into an
	// image of its own and merges them.
	FramePixels int
}
