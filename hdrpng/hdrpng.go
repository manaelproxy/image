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

package hdrpng

import (
	"errors"
	"fmt"
	"image"
	"strings"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/pngmeta"
)

// FormatError reports that the input is not a valid PNG datastream, or
// that one of its colour chunks is invalid.
type FormatError string

func (e FormatError) Error() string { return "hdrpng: invalid format: " + string(e) }

// UnsupportedError reports that the input is valid but uses a feature
// that the package does not decode, such as an unknown critical chunk,
// or a colour description that it does not convert to linear light.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "hdrpng: unsupported feature: " + string(e) }

// Image is a still PNG image as Decode reads it: its samples, as
// image/png decodes them, the colour chunks that describe them, and its
// Exif and XMP.
type Image struct {
	// Pixels is the image that png.Decode returns for the datastream: an
	// *image.Gray, *image.Gray16, *image.RGBA, *image.RGBA64,
	// *image.NRGBA, *image.NRGBA64 or *image.Paletted, with the samples
	// at the bit depth of the datastream, and its alpha, if it has any.
	Pixels image.Image
	// Color holds the colour chunks of the datastream.
	Color Color

	// Exif is the Exif profile of the eXIf chunk, PNG Third Edition,
	// Section 11.3.4.5, and XMP the XMP packet of the iTXt chunk with the
	// keyword XML:com.adobe.xmp, Section 11.3.3.1, Table 21, each nil or
	// empty for none. They are not parsed or applied: Decode returns them
	// as the datastream holds them, nil for a missing chunk or empty XMP,
	// and Encode writes them as they are given. Exif is the
	// TIFF-structured Exif data starting with its byte-order mark,
	// "II*\x00" or "MM\x00*", without the "Exif\x00\x00" identifier that
	// JPEG puts before it, and XMP is the serialized XMP packet, which
	// Encode requires to be UTF-8 and Decode returns without that check.
	// No Exif or XMP orientation is applied to the pixels, so a caller
	// that rotates them passes Exif and XMP whose orientation it has
	// reset, or none.
	Exif []byte
	XMP  []byte
}

// Config is the configuration of a PNG datastream as DecodeConfig reads
// it: the image.Config that png.DecodeConfig returns, and the colour
// chunks. It has no Exif or XMP, since DecodeConfig stops at the image
// data, which an iTXt chunk of XMP may follow.
type Config struct {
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

// ReferenceWhite is the luminance, in cd/m², that Image.Linear and
// LinearImage.PQ and LinearImage.HLG usually give to a sample of 1.0, the
// SDR white point: the HDR Reference White of ITU-R BT.2100 and Report
// ITU-R BT.2408.
const ReferenceWhite = hdrcolor.ReferenceWhite

// DefaultHLGPeak is the nominal peak luminance, in cd/m², of the display
// for which Image.Linear and LinearImage.HLG usually render HLG: 1000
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

// Linear converts the samples of m to linear light, in the colour space
// that m.Color.Space returns, relative to the SDR white point, which is
// 1.0. sRGB samples are decoded with the sRGB transfer function, so that
// their white is 1.0. PQ carries absolute luminance, so a PQ sample
// becomes its luminance divided by white cd/m²; HLG carries scene light,
// which the HLG OOTF of ITU-R BT.2100, Table 5, renders for a display of
// nominal peak luminance peak cd/m², and the result is divided by white
// as well. ReferenceWhite and DefaultHLGPeak are the usual values. white
// and peak are from 1 to 10^7, and are checked whatever the transfer
// function.
//
// The result has the primaries that Space returns and is not clipped or
// tone-mapped: a PQ or HLG image goes above 1.0 where it is brighter than
// SDR white. A LinearImage has no alpha: the colour of each pixel is taken
// without it, the stored colour of an *image.NRGBA or *image.NRGBA64 and
// the colour divided out of a premultiplied one otherwise, and m.Pixels
// keeps the alpha.
//
// Linear returns the error of Space for a colour description that it does
// not convert, and an UnsupportedError, before it reads a pixel, when the
// 12 bytes per pixel of the result would take more bytes than an int
// counts.
func (m *Image) Linear(white, peak float64) (*LinearImage, error) {
	if m.Pixels == nil || m.Pixels.Bounds().Empty() {
		return nil, errors.New("hdrpng: empty image")
	}
	if err := hdrcolor.CheckNits("white", white); err != nil {
		return nil, publicError(err)
	}
	if err := hdrcolor.CheckNits("peak", peak); err != nil {
		return nil, publicError(err)
	}
	p, t, err := m.Color.Space()
	if err != nil {
		return nil, err
	}
	var out *hdrcolor.Image
	switch t {
	case TransferSRGB:
		out, err = hdrcolor.FromSRGB(m.Pixels, hdrcolor.Primaries(p))
	case TransferPQ:
		out, err = hdrcolor.FromPQ(m.Pixels, hdrcolor.Primaries(p), white)
	case TransferHLG:
		out, err = hdrcolor.FromHLG(m.Pixels, hdrcolor.Primaries(p), white, peak)
	}
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: p}, nil
}

// publicError returns an error of internal/hdrcolor as one of the
// package.
func publicError(err error) error {
	if err == nil {
		return nil
	}
	var ce hdrcolor.UnsupportedError
	if errors.As(err, &ce) {
		return UnsupportedError(ce)
	}
	if s, ok := strings.CutPrefix(err.Error(), "hdrcolor: "); ok {
		return errors.New("hdrpng: " + s)
	}
	return err
}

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
