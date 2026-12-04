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

package png

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"time"

	"manael.org/x/image/internal/hdrcolor"
)

// FormatError reports that the input is not a valid PNG or APNG
// datastream, or that one of its chunks is invalid, or that an encoder
// was given an image, an animation or colour chunks that PNG cannot
// hold. Decode, DecodeConfig and Encode return the format errors of
// image/png as FormatErrors with the same message.
type FormatError string

func (e FormatError) Error() string { return "png: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid datastream that uses
// a feature outside the package's scope, such as an unknown critical
// chunk or a colour description that it does not convert to linear
// light, or that exceeds its limits, or that an encoder was given an
// image too large for an int to count or index, as an int of 32 bits can
// be. Decode, DecodeConfig and Encode return the unsupported-feature
// errors of image/png as UnsupportedErrors with the same message.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "png: unsupported feature: " + string(e) }

// signature is the PNG signature, PNG Third Edition, Section 5.2.
const signature = "\x89PNG\r\n\x1a\n"

// chunkType is the type of a chunk, four bytes compared as a binary value,
// Section 5.3.
type chunkType [4]byte

func (t chunkType) String() string { return string(t[:]) }

var (
	typeIHDR = chunkType{'I', 'H', 'D', 'R'}
	typePLTE = chunkType{'P', 'L', 'T', 'E'}
	typeIDAT = chunkType{'I', 'D', 'A', 'T'}
	typeIEND = chunkType{'I', 'E', 'N', 'D'}
	typeTRNS = chunkType{'t', 'R', 'N', 'S'}
	typeACTL = chunkType{'a', 'c', 'T', 'L'}
	typeFCTL = chunkType{'f', 'c', 'T', 'L'}
	typeFDAT = chunkType{'f', 'd', 'A', 'T'}
	typeCICP = chunkType{'c', 'I', 'C', 'P'}
	typeMDCV = chunkType{'m', 'D', 'C', 'V'}
	typeCLLI = chunkType{'c', 'L', 'L', 'I'}
	typeICCP = chunkType{'i', 'C', 'C', 'P'}
	typeSRGB = chunkType{'s', 'R', 'G', 'B'}
	typeGAMA = chunkType{'g', 'A', 'M', 'A'}
	typeCHRM = chunkType{'c', 'H', 'R', 'M'}
	typeEXIF = chunkType{'e', 'X', 'I', 'f'}
	typeITXT = chunkType{'i', 'T', 'X', 't'}
)

const (
	// maxUint31 is the largest PNG four-byte unsigned integer, Section
	// 7.1, and the longest chunk data, Section 5.3.
	maxUint31 = 1<<31 - 1

	// The lengths of the chunks whose data has a fixed size: IHDR,
	// Section 11.2.1, acTL, Section 11.3.6.1, and fcTL, Table 27.
	ihdrLength = 13
	actlLength = 8
	fctlLength = 26
	// seqLength is the size of the sequence_number that starts the data of
	// an fdAT chunk, Table 28.
	seqLength = 4

	// maxMetaSize is the largest ICC profile, Exif or XMP that the
	// package writes or reads, 16 MiB, so that a small chunk cannot
	// decompress to an unbounded profile.
	maxMetaSize = 1 << 24

	// maxKeyword is the longest profile name of an iCCP chunk, Section
	// 11.3.2.3, and keyword of an iTXt chunk, Section 11.3.3.1.
	maxKeyword = 79
)

// The colour types of Section 11.2.1, Table 12.
const (
	colorGray           = 0
	colorTrueColor      = 2
	colorIndexed        = 3
	colorGrayAlpha      = 4
	colorTrueColorAlpha = 6
)

// The values of dispose_op and blend_op, Section 11.3.6.2.
const (
	maxDisposeOp = 2
	maxBlendOp   = 1
)

// xmpKeyword is the keyword of the iTXt chunk that holds XMP, Section
// 11.3.3.1, Table 21.
const xmpKeyword = "XML:com.adobe.xmp"

// Exif byte-order marks, the first four bytes of the Exif profile of an
// eXIf chunk, Section 11.3.4.5.2: "II" for little-endian or "MM" for
// big-endian, then the number 42 as a uint16 in that byte order.
var (
	exifLittleEndian = []byte("II*\x00")
	exifBigEndian    = []byte("MM\x00*")
)

// exifMarkLength is the length of the byte-order mark that starts the
// Exif of an eXIf chunk, Section 11.3.4.5.2.
const exifMarkLength = 4

// hasByteOrderMark reports whether exif starts with a byte-order mark.
func hasByteOrderMark(exif []byte) bool {
	return bytes.HasPrefix(exif, exifLittleEndian) || bytes.HasPrefix(exif, exifBigEndian)
}

// printableLatin1 reports whether c is a character that a PNG keyword or
// profile name may hold, Sections 11.3.2.3 and 11.3.3.1: code points 0x20
// to 0x7E and 0xA1 to 0xFF.
func printableLatin1(c rune) bool {
	return c >= 0x20 && c <= 0x7e || c >= 0xa1 && c <= 0xff
}

// appendChunk appends a chunk of type t and data b to dst, Section 5.3:
// its Length, Chunk Type, Chunk Data and CRC.
func appendChunk(dst []byte, t chunkType, b []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(b)))
	dst = append(dst, t[:]...)
	dst = append(dst, b...)
	crc := crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, b)
	return binary.BigEndian.AppendUint32(dst, crc)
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

	// Color holds the colour chunks of the datastream, which describe
	// the samples of the default image and of every frame, the ICC
	// profile of the iCCP chunk among them. DecodeAll returns them as
	// they are coded, with or without an acTL chunk, and EncodeAll writes
	// them as they are given, as DecodeHDR and EncodeHDR do for a still
	// image, so that an Animation that DecodeAll returns is written again
	// with the chunks it was read with. The samples are not converted to
	// or from the colour space they describe: an animation of PQ or HLG
	// samples is read and written as it is coded, and Color.Space and
	// HDRImage.Linear interpret it.
	Color Color

	// Exif is the Exif profile of the eXIf chunk, PNG Third Edition,
	// Section 11.3.4.5, and XMP the XMP packet of the iTXt chunk with the
	// keyword XML:com.adobe.xmp, Section 11.3.3.1, Table 21, each nil or
	// empty when the datastream holds none. They are not parsed or
	// applied, and EncodeAll writes them as they are given: Exif is the
	// TIFF-structured Exif data starting with its byte-order mark,
	// "II*\x00" or "MM\x00*", without the "Exif\x00\x00" identifier that
	// JPEG puts before it, and XMP is the serialized XMP packet in UTF-8.
	// No Exif or XMP orientation is applied to the pixels, so a caller
	// that rotates the pixels passes Exif and XMP whose orientation it
	// has reset, or none. DecodeAll returns them as the datastream holds
	// them, with or without an acTL chunk, and nil for each it does not
	// hold, so that EncodeAll writes a datastream read again with its
	// metadata; XMP that is not UTF-8, which DecodeAll returns as it is,
	// EncodeAll rejects.
	Exif []byte
	XMP  []byte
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

// HDRImage is a still PNG image as DecodeHDR reads it and EncodeHDR
// writes it: its samples, as image/png decodes them, the colour chunks
// that describe them, and its Exif and XMP.
type HDRImage struct {
	// Pixels is the image that Decode returns for the datastream: an
	// *image.Gray, *image.Gray16, *image.RGBA, *image.RGBA64,
	// *image.NRGBA, *image.NRGBA64 or *image.Paletted, with the samples
	// at the bit depth of the datastream, and its alpha, if it has any.
	Pixels image.Image
	// Color holds the colour chunks of the datastream.
	Color Color

	// Exif is the Exif profile of the eXIf chunk, PNG Third Edition,
	// Section 11.3.4.5, and XMP the XMP packet of the iTXt chunk with the
	// keyword XML:com.adobe.xmp, Section 11.3.3.1, Table 21, each nil or
	// empty for none. They are not parsed or applied: DecodeHDR returns
	// them as the datastream holds them, nil for a missing chunk or empty
	// XMP, and EncodeHDR writes them as they are given. Exif is the
	// TIFF-structured Exif data starting with its byte-order mark,
	// "II*\x00" or "MM\x00*", without the "Exif\x00\x00" identifier that
	// JPEG puts before it, and XMP is the serialized XMP packet, which
	// EncodeHDR requires to be UTF-8 and DecodeHDR returns without that
	// check. No Exif or XMP orientation is applied to the pixels, so a
	// caller that rotates them passes Exif and XMP whose orientation it
	// has reset, or none.
	Exif []byte
	XMP  []byte
}

// HDRConfig is the configuration of a PNG datastream as DecodeHDRConfig
// reads it: the image.Config that DecodeConfig returns, and the colour
// chunks. It has no Exif or XMP, since DecodeHDRConfig stops at the image
// data, which an iTXt chunk of XMP may follow.
type HDRConfig struct {
	image.Config
	Color Color
}

// Color holds the colour chunks of a PNG datastream, PNG Third Edition,
// Section 11.3.2, as they are coded. A pointer field is nil, a slice nil
// and Gamma 0 when the datastream has no such chunk. The chunks may
// describe the colour space of the samples in several ways; Space picks
// the one that Section 4.3, Table 1, gives precedence to.
type Color struct {
	// CICP is the cICP chunk, Section 11.3.2.6.
	CICP *CICP
	// MasteringDisplay is the mDCV chunk, Section 11.3.2.7.
	MasteringDisplay *MasteringDisplay
	// ContentLightLevel is the cLLI chunk, Section 11.3.2.8.
	ContentLightLevel *ContentLightLevel
	// ICCProfileName is the profile name of the iCCP chunk, Section
	// 11.3.2.3, its Latin-1 characters as a Go string, and ICCProfile the
	// profile, decompressed. The package does not read the profile.
	ICCProfileName string
	ICCProfile     []byte
	// SRGB is the rendering intent of the sRGB chunk, Section 11.3.2.5,
	// which says that the samples are in the sRGB colour space.
	SRGB *RenderingIntent
	// Gamma is the gAMA chunk, Section 11.3.2.2: the image gamma times
	// 100000, such as 45455 for 1/2.2.
	Gamma uint32
	// Chromaticities is the cHRM chunk, Section 11.3.2.1.
	Chromaticities *Chromaticities
}

// CICP is a cICP chunk: the code points of ITU-T H.273 that identify the
// colour space of the samples, PNG Third Edition, Section 11.3.2.6.
type CICP struct {
	// ColorPrimaries and TransferFunction are the code points of ITU-T
	// H.273, Tables 2 and 3, such as 9 and 16 for BT.2100 PQ.
	ColorPrimaries   uint8
	TransferFunction uint8
	// MatrixCoefficients is 0, for RGB, the only colour model of PNG.
	MatrixCoefficients uint8
	// FullRange is the video full range flag: true for samples that
	// span the whole range of the bit depth, as almost every PNG image
	// does, false for narrow-range samples.
	FullRange bool
}

// The code points of ITU-T H.273 that Space recognises: colour primaries
// in Table 2 and transfer characteristics in Table 3. Display P3 is the
// primaries of SMPTE EG 432-1 with the sRGB transfer function, PNG Third
// Edition, Section 11.3.2.6, Example 4.
const (
	cicpBT709     = 1
	cicpBT2020    = 9
	cicpDisplayP3 = 12
	cicpSRGB      = 13
	cicpPQ        = 16
	cicpHLG       = 18
)

// MasteringDisplay is an mDCV chunk, the colour volume of the display on
// which the content was mastered, SMPTE ST 2086, PNG Third Edition,
// Section 11.3.2.7. The fields keep the units of the chunk, so that it is
// written again exactly.
type MasteringDisplay struct {
	// Primaries are the CIE 1931 x and y chromaticities of the red, green
	// and blue primaries, in units of 0.00002.
	Primaries [3][2]uint16
	// WhitePoint is the x and y chromaticity of the white point, in
	// units of 0.00002.
	WhitePoint [2]uint16
	// MaxLuminance and MinLuminance are the maximum and minimum
	// luminance of the display, in units of 0.0001 cd/m².
	MaxLuminance, MinLuminance uint32
}

// ContentLightLevel is a cLLI chunk, PNG Third Edition, Section
// 11.3.2.8, in units of 0.0001 cd/m². A value of 0 is unknown.
type ContentLightLevel struct {
	// MaxCLL is the maximum light level of any pixel.
	MaxCLL uint32
	// MaxFALL is the maximum of the average light level of a frame.
	MaxFALL uint32
}

// Chromaticities is a cHRM chunk, PNG Third Edition, Section 11.3.2.1:
// the CIE 1931 x and y chromaticities of the white point and the red,
// green and blue primaries, each times 100000.
type Chromaticities struct {
	WhitePoint, Red, Green, Blue [2]uint32
}

// RenderingIntent is the rendering intent of an sRGB chunk, PNG Third
// Edition, Section 11.3.2.5, Table 16.
type RenderingIntent uint8

// The rendering intents of Table 16.
const (
	Perceptual RenderingIntent = iota
	RelativeColorimetric
	Saturation
	AbsoluteColorimetric
)

// Primaries names the red, green and blue primaries of an image. All of
// them have the D65 white point.
type Primaries uint8

// The primaries that the package converts between.
const (
	// BT709 is the primaries of ITU-R BT.709, which sRGB also uses.
	BT709 Primaries = iota + 1
	// DisplayP3 is the primaries of Display P3, those of SMPTE EG 432-1.
	DisplayP3
	// BT2100 is the primaries of ITU-R BT.2100, the same as those of
	// ITU-R BT.2020.
	BT2100
)

func (p Primaries) String() string {
	if p == 0 {
		return "unknown"
	}
	return hdrcolor.Primaries(p).String()
}

// valid reports whether p is one of the named primaries.
func (p Primaries) valid() bool { return p >= BT709 && p <= BT2100 }

// Transfer names the transfer function that the samples of an image are
// encoded with.
type Transfer uint8

// The transfer functions that the package converts from.
const (
	// TransferSRGB is the sRGB transfer function, IEC 61966-2-1, that of
	// an SDR image in sRGB or Display P3.
	TransferSRGB Transfer = iota + 1
	// TransferPQ is the perceptual quantization of ITU-R BT.2100, Table
	// 4, whose signal stands for absolute luminance up to 10000 cd/m².
	TransferPQ
	// TransferHLG is the hybrid log-gamma of ITU-R BT.2100, Table 5,
	// whose signal stands for scene light.
	TransferHLG
)

func (t Transfer) String() string {
	switch t {
	case TransferSRGB:
		return "sRGB"
	case TransferPQ:
		return "PQ"
	case TransferHLG:
		return "HLG"
	}
	return "unknown"
}

// HDR reports whether t is PQ or HLG, a transfer function of HDR. A
// sample depth of 16 bits does not make an image HDR; its transfer
// function does.
func (t Transfer) HDR() bool { return t == TransferPQ || t == TransferHLG }

// ReferenceWhite is the luminance, in cd/m², that HDRImage.Linear and
// LinearImage.PQ and LinearImage.HLG usually give to a sample of 1.0, the
// SDR white point: the HDR Reference White of ITU-R BT.2100 and Report
// ITU-R BT.2408.
const ReferenceWhite = hdrcolor.ReferenceWhite

// DefaultHLGPeak is the nominal peak luminance, in cd/m², of the display
// for which HDRImage.Linear and LinearImage.HLG usually render HLG: 1000
// cd/m², at which the system gamma of ITU-R BT.2100, Table 5, note 5f, is
// 1.2, and which libultrahdr also uses.
const DefaultHLGPeak = 1000.0

// Space returns the primaries and transfer function of the samples, from
// the colour chunk that PNG Third Edition, Section 4.3, Table 1, gives
// precedence to: cICP, then iCCP, then sRGB, then cHRM and gAMA. It
// returns
//
//   - for a cICP chunk, the primaries and transfer function of its code
//     points, which may be BT.709, BT.2100 or Display P3 primaries with the
//     sRGB, PQ or HLG transfer function, in full range; any other code
//     point, or narrow range, is an UnsupportedError;
//   - for an iCCP chunk, an UnsupportedError, since the package does not
//     read ICC profiles;
//   - for an sRGB chunk, BT709 and TransferSRGB;
//   - for cHRM or gAMA chunks, an UnsupportedError, since they describe a
//     colour space by a power law that is no transfer function of the
//     package, even when their values are those that Table 17 gives for
//     sRGB, which approximate it;
//   - for none of them, BT709 and TransferSRGB: a PNG image without colour
//     chunks has samples in an unknown colour space, which every web
//     browser displays as sRGB, and for which Section 13.14 suggests the
//     BT.709 primaries.
//
// A chunk of lower precedence is ignored, as Section 4.3 says, even when
// it contradicts the one used. Space returns a FormatError for a CICP
// whose MatrixCoefficients is not 0, which Section 11.3.2.6 forbids.
func (c *Color) Space() (Primaries, Transfer, error) {
	switch {
	case c.CICP != nil:
		return c.CICP.space()
	case c.ICCProfile != nil:
		return 0, 0, UnsupportedError("colour space of an ICC profile")
	case c.SRGB != nil:
		return BT709, TransferSRGB, nil
	case c.Chromaticities != nil || c.Gamma != 0:
		return 0, 0, UnsupportedError("colour space of cHRM and gAMA chunks")
	}
	return BT709, TransferSRGB, nil
}

// space returns the primaries and transfer function of the code points
// of c, as Color.Space describes.
func (c *CICP) space() (Primaries, Transfer, error) {
	if c.MatrixCoefficients != 0 {
		return 0, 0, FormatError(fmt.Sprintf("cICP matrix coefficients %d, not 0 for RGB", c.MatrixCoefficients))
	}
	var p Primaries
	switch c.ColorPrimaries {
	case cicpBT709:
		p = BT709
	case cicpBT2020:
		p = BT2100
	case cicpDisplayP3:
		p = DisplayP3
	default:
		return 0, 0, UnsupportedError(fmt.Sprintf("cICP colour primaries %d", c.ColorPrimaries))
	}
	var t Transfer
	switch c.TransferFunction {
	case cicpSRGB:
		t = TransferSRGB
	case cicpPQ:
		t = TransferPQ
	case cicpHLG:
		t = TransferHLG
	default:
		return 0, 0, UnsupportedError(fmt.Sprintf("cICP transfer function %d", c.TransferFunction))
	}
	if !c.FullRange {
		return 0, 0, UnsupportedError("narrow-range samples")
	}
	return p, t, nil
}
