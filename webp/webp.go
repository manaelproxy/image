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

package webp

import (
	"image"
	"image/color"
	"time"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/riff"
)

// FourCCs of the form type and the chunks of a WebP file, RFC 9649,
// Sections 2.4 to 2.7. The fourth character of 'VP8 ' is an ASCII space.
var (
	fourCCWEBP = riff.FourCC{'W', 'E', 'B', 'P'}
	fourCCVP8  = riff.FourCC{'V', 'P', '8', ' '}
	fourCCVP8L = riff.FourCC{'V', 'P', '8', 'L'}
	fourCCVP8X = riff.FourCC{'V', 'P', '8', 'X'}
	fourCCALPH = riff.FourCC{'A', 'L', 'P', 'H'}
	fourCCANIM = riff.FourCC{'A', 'N', 'I', 'M'}
	fourCCANMF = riff.FourCC{'A', 'N', 'M', 'F'}
	fourCCICCP = riff.FourCC{'I', 'C', 'C', 'P'}
	fourCCEXIF = riff.FourCC{'E', 'X', 'I', 'F'}
	fourCCXMP  = riff.FourCC{'X', 'M', 'P', ' '}
)

const (
	// maxDimension is the largest width or height the package reads or
	// writes, the limit the package documentation states. VP8 stores each
	// in 14 bits (RFC 6386, Section 9.1), and VP8L uses the same limit:
	// its 14-bit fields store the size minus one (RFC 9649, Section 3.4).
	maxDimension = 1<<14 - 1

	// maxRIFFSize is the largest value of the RIFF header's File Size
	// field, RFC 9649, Section 2.4.
	maxRIFFSize = 1<<32 - 10

	// maxMetadataSize is the largest ICC profile, Exif or XMP that the
	// package writes, and the largest metadata chunk that DecodeAll reads,
	// 16 MiB, the bound that the png package applies to ICC profiles.
	maxMetadataSize = 1 << 24

	vp8xPayloadSize = 10 // RFC 9649, Section 2.7, Figure 7.

	// vp8HeaderSize covers the frame tag, the start code and the two
	// 16-bit sizes of a VP8 key frame, RFC 6386, Section 9.1.
	vp8HeaderSize = 10
	// vp8lHeaderSize covers the signature, the two 14-bit sizes, the
	// alpha hint and the version of a VP8L bitstream, RFC 9649, Section
	// 3.4.
	vp8lHeaderSize = 5

	// vp8xAnimationFlag is the Animation (A) bit of the VP8X flags byte,
	// bit 6 in the MSB 0 numbering of RFC 9649, Section 2.7, Figure 7.
	vp8xAnimationFlag = 0x02

	// anmfHeaderSize covers the fields of an 'ANMF' chunk before its
	// Frame Data: Frame X, Frame Y, Frame Width Minus One, Frame Height
	// Minus One and Frame Duration, 24 bits each, and the byte that holds
	// the B and D bits, Section 2.7.1.1, Figure 9.
	anmfHeaderSize = 16

	// The B and D bits are the two least significant bits of the last
	// byte of the 'ANMF' header, Figure 9.
	anmfBlendBit   = 0x02
	anmfDisposeBit = 0x01
)

// Alpha compression methods, RFC 9649, Section 2.7.1.2.
const (
	alphaCompressionNone     = alph.CompressionNone
	alphaCompressionLossless = alph.CompressionLossless
)

// FormatError reports that the input is not a valid WebP image, or that
// Encode or EncodeAll was given an image or animation that WebP cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "webp: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid WebP file that uses a
// feature outside the package's scope, such as animation.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "webp: unsupported feature: " + string(e) }

// BlendMethod says how a frame is drawn onto the canvas, as the Blending
// method (B) bit of its 'ANMF' chunk codes it, RFC 9649, Section 2.7.1.1.
type BlendMethod uint8

const (
	// BlendAlpha alpha-blends the frame onto the canvas, B = 0.
	BlendAlpha BlendMethod = 0
	// BlendOverwrite replaces the pixels of the frame's rectangle, alpha
	// included, B = 1.
	BlendOverwrite BlendMethod = 1
)

// DisposalMethod says what happens to a frame's rectangle once the frame
// has been displayed, as the Disposal method (D) bit of its 'ANMF' chunk
// codes it, RFC 9649, Section 2.7.1.1.
type DisposalMethod uint8

const (
	// DisposalNone leaves the canvas as it is, D = 0.
	DisposalNone DisposalMethod = 0
	// DisposalBackground clears the frame's rectangle to the background
	// colour before the next frame is drawn, D = 1.
	DisposalBackground DisposalMethod = 1
)

// Animation is an animated WebP image, with its frames as they are coded,
// as image/gif's GIF holds them. DecodeAll returns one, and EncodeAll
// writes one.
type Animation struct {
	// Config is the size of the canvas, from the 'VP8X' chunk, with
	// color.NRGBAModel, the colour model of the canvas that Canvases
	// assembles. EncodeAll ignores the colour model.
	Config image.Config
	// Background is the Background Color of the 'ANIM' chunk. RFC 9649
	// makes it a hint that a viewer need not use, and Canvases does not.
	Background color.NRGBA
	// LoopCount is the number of times the animation is played, 0 meaning
	// without end. It is 1 for a still file.
	LoopCount int
	// Frames are the frames in display order.
	Frames []Frame

	// ICCProfile is the ICC profile of the 'ICCP' chunk, RFC 9649,
	// Section 2.7.1.4, Exif the Exif metadata of the 'EXIF' chunk and XMP
	// the XMP packet of the 'XMP ' chunk, Section 2.7.1.5, each nil or
	// empty when the file holds none. They are not parsed or applied, and
	// EncodeAll writes them as they are given, in the forms that Options
	// describes. DecodeAll returns them as the file holds them, still or
	// animated, nil for a missing or empty chunk, except that it removes
	// the "Exif\x00\x00" identifier that some encoders write before the
	// byte-order mark of Exif.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as it is coded: an *image.YCbCr, *image.NYCbCrA
	// or *image.NRGBA as Decode returns them, or any image for
	// EncodeAll. Its bounds are the frame's rectangle on the canvas,
	// which starts at even coordinates.
	Image image.Image
	// Duration is how long the canvas is displayed with this frame, in
	// whole milliseconds, to which EncodeAll rounds it. RFC 9649 leaves
	// the meaning of 0 to the application, so it is returned and written
	// as it is.
	Duration time.Duration
	// Blend is how the frame is drawn onto the canvas.
	Blend BlendMethod
	// Dispose is what happens to the frame's rectangle afterwards.
	Dispose DisposalMethod
}

// AnimationConfig is what the headers of a WebP file say about the
// Animation that DecodeAll returns for it. DecodeAllConfig returns one.
type AnimationConfig struct {
	// Config is the canvas, as Animation.Config holds it: the 'VP8X'
	// canvas size, or the size of a still image, with color.NRGBAModel.
	// Canvases assembles the frames into one image of this size.
	Config image.Config
	// Frames is the number of frames, at most 65536, and 1 for a still
	// file.
	Frames int
	// FramePixels is the number of pixels of all the frames together,
	// the sum of each frame's width times its height, at most
	// 16383x16383. DecodeAll holds each frame in up to 4 bytes per
	// pixel.
	FramePixels int
}
