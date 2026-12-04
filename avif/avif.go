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

package avif

import (
	"errors"
	"fmt"
	"image"
	"time"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// FormatError reports that the input is not a valid AVIF file, or that
// Encode or EncodeHDR was given an image or metadata that AVIF cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "avif: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid AVIF file that
// uses a feature outside the package's scope, such as an image
// sequence, that Encode or EncodeHDR was given an image that the package
// does not encode, such as one too large for its memory to be counted, or
// that Color.Space or EncodeHDR was given a colour description that the
// package does not convert to linear light.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "avif: unsupported feature: " + string(e) }

// Animation is an AVIF file as DecodeAll returns it: the frames of an
// image sequence, or the image of a still file as an animation of one
// frame, as webp.DecodeAll returns a still WebP file, so that a caller
// reads the metadata of every AVIF file in one way. EncodeAll writes one
// as an image sequence.
type Animation struct {
	// Config is the colour model and size of the frames: those of the
	// image that DecodeConfig returns for a still file, and for a
	// sequence the size of the sample entry of its colour track, which
	// every frame has. EncodeAll ignores it, and takes the size of the
	// frames from their images.
	Config image.Config
	// LoopCount is the number of times the animation is played, 0
	// meaning without end. It is 1 for a still file, and for a sequence
	// whose colour track has no edit list or an edit list that is not
	// repeated (ISO/IEC 14496-12, EditListBox); for a repeated edit, 0
	// if the track's duration is indefinite, and otherwise the number of
	// times the edit fits in the track's duration, rounded up, as
	// libavif reads it.
	LoopCount int
	// Frames are the frames in display order: one, for a still file.
	Frames []Frame

	// ICCProfile is the ICC profile of the primary item's 'colr'
	// property of colour_type 'prof' or 'rICC', Exif the Exif metadata of
	// the 'Exif' item that describes the primary item, from its TIFF
	// header on, and XMP the XMP packet of the 'mime' item of content
	// type application/rdf+xml that describes it, each nil when the file
	// holds none or holds it empty. They are returned as the file holds
	// them, and are not parsed or applied: the pixels are not converted
	// from the ICC profile, nor rotated by an Exif or XMP orientation.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// AnimationConfig is what the container and the sequence headers of an
// AVIF file say about the Animation that DecodeAll returns for it.
// DecodeAllConfig returns one.
type AnimationConfig struct {
	// Config is the colour model and size of the frames, as
	// Animation.Config holds it.
	Config image.Config
	// Frames is the number of frames, at most 65536, and 1 for a still
	// file.
	Frames int
	// FramePixels is the number of pixels of the frames that DecodeAll
	// decodes, all of them together: Frames times the size of the
	// sample entry of the colour track for a sequence, and for a still
	// file the size of the frame that DecodeFrameConfig reports, before
	// the transformative properties. DecodeAll holds the frames it
	// returns in at most 10 bytes per pixel and 512 bytes per frame, and
	// what it holds besides follows the size of one frame, as the
	// package documentation describes.
	FramePixels int
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as Decode returns it: for a still file after
	// the transformative properties of the primary item, which a
	// sequence does not have.
	Image image.Image
	// Duration is how long the frame is displayed: that of its sample,
	// in the timescale of its track, rounded to the nearest nanosecond,
	// and 0 for a still file. EncodeAll writes it rounded to the nearest
	// millisecond.
	Duration time.Duration
}

// av1Config returns the 'av1C' property whose fields are those of the
// sequence header s, as AVIF Section 2.2.1 requires them to be, without
// the initial presentation delay, which the sequence header does not
// fix, and without configuration OBUs.
func av1Config(s *av1.SequenceHeader) heif.AV1Config {
	cc, op := &s.ColorConfig, &s.OperatingPoints[0]
	return heif.AV1Config{
		SeqProfile:           s.Profile,
		SeqLevelIdx0:         op.SeqLevelIdx,
		SeqTier0:             op.SeqTier == 1,
		HighBitdepth:         cc.BitDepth > 8,
		TwelveBit:            cc.BitDepth == 12,
		Monochrome:           cc.MonoChrome,
		ChromaSubsamplingX:   cc.SubsamplingX,
		ChromaSubsamplingY:   cc.SubsamplingY,
		ChromaSamplePosition: cc.ChromaSamplePosition,
	}
}

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as an error from the reader or the writer. In
// encoding, the size and the colour description are checked before the
// internal packages see them, so only the size limits of
// ycbcr.FromImage, av1.CheckSize and heif.Metadata.Check are expected to
// reach the caller this way; in decoding, the errors of the container, the AV1 bitstream,
// the conversion of its samples and the gain map metadata all do.
func convertError(err error) error {
	var (
		af av1.FormatError
		au av1.UnsupportedError
		hf heif.FormatError
		hu heif.UnsupportedError
		yu ycbcr.UnsupportedError
		gf gainmap.FormatError
		gu gainmap.UnsupportedError
	)
	switch {
	case errors.As(err, &af):
		return FormatError(af)
	case errors.As(err, &hf):
		return FormatError(hf)
	case errors.As(err, &gf):
		return FormatError(gf)
	case errors.As(err, &au):
		return UnsupportedError(au)
	case errors.As(err, &hu):
		return UnsupportedError(hu)
	case errors.As(err, &yu):
		return UnsupportedError(yu)
	case errors.As(err, &gu):
		return UnsupportedError(gu)
	}
	return err
}

// HDRImage is a still AVIF image as DecodeHDR reads it and EncodeHDR
// writes it: its pixels, the colour description and HDR metadata that
// describe them, and its Exif and XMP. It is the way to read and write an
// image of the PQ or HLG transfer characteristics, which Decode does not
// return and Encode does not write.
type HDRImage struct {
	// Pixels is the image that Decode returns for the samples, of the
	// types that the package documentation lists, with the alpha
	// auxiliary image and the transformative properties applied as
	// Decode applies them, for any transfer characteristics: the
	// non-linear signal, R′G′B′ converted from Y′CbCr by the matrix
	// coefficients and range of Color.CICP, and not converted to light.
	// A 10-bit image is an *image.NRGBA64, *image.RGBA64 or
	// *image.Gray16, which keep its precision. EncodeHDR takes any
	// image, and codes it at 10 bits.
	Pixels image.Image
	// Color is the colour description of the samples.
	Color Color

	// Exif and XMP are the metadata that DecodeAll returns for the file,
	// each nil for none. They are not parsed or applied.
	Exif []byte
	XMP  []byte
}

// ErrNoGainMap is returned by GainMapImage.HDR for an image without a
// gain map, which a display shows as its base image.
var ErrNoGainMap = errors.New("avif: image has no gain map")

// GainMapImage is a still AVIF image with a gain map, as DecodeGainMap
// reads it: the base image, which is the primary image that every AVIF
// decoder shows, and the gain map that turns it into the alternate
// rendition, with its metadata and the colour description of that
// rendition (AVIF Section 4.2.2). It is the way to read the HDR rendition
// of an AVIF file whose primary image is SDR.
type GainMapImage struct {
	// Base is the primary image as Decode returns it, with its alpha
	// auxiliary image and transformative properties applied.
	Base image.Image
	// Color is the colour description of Base, as DecodeHDR returns it
	// for the primary item, its ICC profile among it.
	Color Color
	// Exif and XMP are the metadata that DecodeAll returns for the
	// file, each nil for none. They are not parsed or applied.
	Exif []byte
	XMP  []byte

	// GainMap is the gain map image, the hidden image item that the
	// 'tmap' item derives the alternate rendition from, as Decode would
	// return it for the item, with the transformative properties of the
	// primary item applied: an *image.Gray or *image.Gray16 for a
	// single-channel gain map, and another type, such as an
	// *image.YCbCr, for a multi-channel one. It is nil when the file has
	// no gain map that can be used, which GainMapError explains.
	GainMap image.Image
	// Metadata describes GainMap, and is nil when it is.
	Metadata *GainMapMetadata
	// Alternate is the colour description of the alternate rendition,
	// from the 'colr', 'mdcv' and 'clli' properties of the 'tmap' item:
	// its CICP is that of the 'nclx' colour information, or 2, 2 and 2,
	// unspecified, in the full range without one, as libavif reads it.
	// It is the zero Color when GainMap is nil.
	Alternate Color
	// GainMapError reports why a file that signals a gain map is
	// returned without one: the 'tmap' item, the gain map image or its
	// metadata is invalid, a FormatError, or uses what the package does
	// not decode, an UnsupportedError, or the gain map image lies past
	// the end of the file, io.ErrUnexpectedEOF. A display shows the base
	// image then. It is nil when GainMap is set, and for a file that
	// signals no gain map.
	GainMapError error
}

// GainMapMetadata describes how a gain map turns the base image into the
// alternate rendition. It has the fields and units of ultrahdr.Metadata,
// so that metadata is copied between an Ultra HDR JPEG file and an AVIF
// file field by field: GainMapMin, GainMapMax, HDRCapacityMin and
// HDRCapacityMax are base-2 logarithms of boosts, not the boosts
// themselves, as the hdrgm XMP metadata of Ultra HDR v1.1, "HDR Gain map
// metadata", has them. DecodeGainMap converts the fractions of the file to
// them as libultrahdr converts those of ISO 21496-1 metadata.
//
// The per-channel fields hold the red, green and blue values in that
// order. Metadata that gives one value for every channel repeats it.
type GainMapMetadata struct {
	// GainMapMin and GainMapMax are log2 of the minimum and maximum
	// content boost, the gains that a gain map sample of 0 and of its
	// greatest value stand for.
	GainMapMin, GainMapMax [3]float64
	// Gamma is the gamma that the gain map samples are encoded with.
	Gamma [3]float64
	// OffsetSDR and OffsetHDR are the base and alternate offsets: added
	// to the base image and subtracted from the result, so that black
	// pixels have a gain.
	OffsetSDR, OffsetHDR [3]float64
	// HDRCapacityMin and HDRCapacityMax are log2 of the display boosts
	// at which the gain map starts to be applied and is applied in full:
	// the HDR headrooms of the base and of the alternate rendition.
	HDRCapacityMin, HDRCapacityMax float64
	// UseBaseColorSpace reports that the gain map is applied in the
	// colour space of the base image, rather than in that of the
	// alternate rendition. Ultra HDR metadata always applies it in the
	// colour space of the base image, so a caller that copies it from
	// ultrahdr.Metadata sets UseBaseColorSpace.
	UseBaseColorSpace bool
}

// HDRConfig is the configuration of an AVIF image as DecodeHDRConfig
// reads it: the colour model and size of the Pixels that DecodeHDR
// returns, the size of the coded frame that it decodes, and the colour
// description.
type HDRConfig struct {
	// Config is the colour model and size of HDRImage.Pixels, after the
	// transformative properties, as DecodeConfig reports them for an SDR
	// image.
	image.Config
	// FrameWidth and FrameHeight are the size of the coded frame, before
	// the transformative properties, as DecodeFrameConfig reports it for
	// an SDR image. What DecodeHDR allocates follows this size.
	FrameWidth, FrameHeight int
	// Color is the colour description of the samples.
	Color Color
}

// Color is the colour description of the samples of an HDRImage, as the
// file codes it. Space picks the colour space that it describes.
type Color struct {
	// CICP is the colour description that applies to the samples, that
	// of the 'colr' property of colour_type 'nclx' of the primary item,
	// or that of the AV1 sequence header when it has none, as Decode
	// takes it.
	CICP CICP
	// MasteringDisplay is the 'mdcv' property of the primary item, and
	// ContentLightLevel its 'clli' property, each nil when it has none.
	MasteringDisplay  *MasteringDisplay
	ContentLightLevel *ContentLightLevel
	// ICCProfile is the ICC profile of the 'colr' property of
	// colour_type 'prof' or 'rICC' of the primary item, nil for none, as
	// DecodeAll returns it. The package does not read the profile.
	ICCProfile []byte
}

// CICP is a colour description by the code points of ITU-T H.273,
// Section 8, as a 'colr' property of colour_type 'nclx' codes them, and
// an AV1 sequence header in its color_config (AV1 specification, Section
// 5.5.2).
type CICP struct {
	// ColorPrimaries, TransferCharacteristics and MatrixCoefficients are
	// the code points of Tables 2, 3 and 4, such as 9, 16 and 9 for
	// BT.2100 PQ with the BT.2020 non-constant luminance matrix. They are
	// 16 bits in a 'colr' property and 8 in a sequence header.
	ColorPrimaries          uint16
	TransferCharacteristics uint16
	MatrixCoefficients      uint16
	// FullRange is the VideoFullRangeFlag: true for samples that span
	// the whole range of the bit depth, false for those of the limited
	// range of Section 8.3. The Pixels of an HDRImage are in the full
	// range whatever it is, since DecodeHDR converts the samples to them.
	FullRange bool
}

// The code points of ITU-T H.273 that Space recognises: colour primaries
// in Table 2 and transfer characteristics in Table 3.
const (
	cicpBT709     = 1
	cicpBT2020    = 9
	cicpDisplayP3 = 12
	cicpSRGB      = 13
	cicpPQ        = 16
	cicpHLG       = 18
)

// MasteringDisplay is an 'mdcv' property (ISO/IEC 14496-12,
// MasteringDisplayColourVolumeBox): the colour volume of the display on
// which the content was mastered, SMPTE ST 2086, in the fields and units
// of the mastering display colour volume SEI message of ITU-T H.265,
// Annex D. The fields keep the units of the property, so that nothing is
// rounded.
type MasteringDisplay struct {
	// Primaries are the CIE 1931 x and y chromaticities of the three
	// primaries, display_primaries_x and display_primaries_y, in units of
	// 0.00002, in the order coded, which ITU-T H.265 recommends be green,
	// blue and red.
	Primaries [3][2]uint16
	// WhitePoint is the x and y chromaticity of the white point, in
	// units of 0.00002.
	WhitePoint [2]uint16
	// MaxLuminance and MinLuminance are the maximum and minimum
	// luminance of the display, in units of 0.0001 cd/m².
	MaxLuminance, MinLuminance uint32
}

// ContentLightLevel is a 'clli' property (ISO/IEC 14496-12,
// ContentLightLevelBox), in the fields and units of the content light
// level information SEI message of ITU-T H.265, Annex D: cd/m², 0 being
// unknown.
type ContentLightLevel struct {
	// MaxCLL is max_content_light_level, the maximum light level of any
	// pixel.
	MaxCLL uint16
	// MaxFALL is max_pic_average_light_level, the maximum of the
	// average light level of a frame.
	MaxFALL uint16
}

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
// sample depth of 10 bits does not make an image HDR; its transfer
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
// 1.2.
const DefaultHLGPeak = 1000.0

// Space returns the primaries and transfer function of the samples. An
// ICC profile describes the colour space when there is one, so Space
// returns an UnsupportedError for it, since the package does not read ICC
// profiles. Otherwise the code points of CICP give them: the colour
// primaries 1, 12 and 9 of ITU-T H.273, Table 2, are BT709, DisplayP3
// (SMPTE EG 432-1) and BT2100 (BT.2020), and the transfer
// characteristics 13, 16 and 18 of Table 3 are TransferSRGB, TransferPQ
// and TransferHLG. Any other code point, the unspecified 2 among them,
// returns an UnsupportedError rather than being taken for sRGB, and so do
// the transfer characteristics of BT.709 and BT.2020, whose OETF differs
// from the sRGB transfer function. The matrix coefficients and the range
// are not part of the colour space: they describe how the samples are
// coded, and the Pixels of an HDRImage are converted from them.
func (c *Color) Space() (Primaries, Transfer, error) {
	if len(c.ICCProfile) != 0 {
		return 0, 0, UnsupportedError("colour space of an ICC profile")
	}
	return c.CICP.space()
}

// space returns the primaries and transfer function of the code points
// of c, as Space documents them.
func (c CICP) space() (Primaries, Transfer, error) {
	var p Primaries
	switch c.ColorPrimaries {
	case cicpBT709:
		p = BT709
	case cicpBT2020:
		p = BT2100
	case cicpDisplayP3:
		p = DisplayP3
	default:
		return 0, 0, UnsupportedError(fmt.Sprintf("colour primaries %d", c.ColorPrimaries))
	}
	var t Transfer
	switch c.TransferCharacteristics {
	case cicpSRGB:
		t = TransferSRGB
	case cicpPQ:
		t = TransferPQ
	case cicpHLG:
		t = TransferHLG
	default:
		return 0, 0, UnsupportedError(fmt.Sprintf("transfer characteristics %d", c.TransferCharacteristics))
	}
	return p, t, nil
}

// codePoints returns the colour primaries of ITU-T H.273, Table 2, for
// p, and the matrix coefficients of Table 4 by which EncodeHDR converts
// samples in p to Y′CbCr: the BT.2020 non-constant luminance matrix (9)
// for BT2100, as ITU-R BT.2100, Table 6, specifies it for its primaries,
// and the BT.601 matrix (6) of Encode for the others. p is one that Space
// returns.
func codePoints(p Primaries) (primaries, matrix uint16) {
	switch p {
	case BT709:
		return cicpBT709, ycbcr.BT601
	case DisplayP3:
		return cicpDisplayP3, ycbcr.BT601
	case BT2100:
		return cicpBT2020, ycbcr.BT2020NCL
	}
	panic(fmt.Sprintf("avif: primaries %d", p))
}
