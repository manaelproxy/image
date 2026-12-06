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

package jpegxl

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"time"

	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// FormatError reports that the input is not a valid JPEG XL file, or
// for RecompressJPEG not a valid JPEG file, or that Encode or EncodeAll
// was given an image, an animation or metadata that JPEG XL cannot hold.
// EncodeAll also returns one for metadata in its Options and a duration
// that rounds to 0 ms.
type FormatError string

func (e FormatError) Error() string { return "jpegxl: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid JPEG XL file that
// uses a feature outside the package's scope, such as noise, or an
// animation given to Decode, which DecodeAll decodes, that Encode or
// EncodeAll was given an image, an animation or options that the package
// does not encode, such as an ICC profile with lossy coding or more than
// 65536 frames, that RecompressJPEG
// was given a JPEG file that it does not recompress, or that
// ReconstructJPEG was given a JPEG XL file that holds no JPEG file.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "jpegxl: unsupported feature: " + string(e) }

// maxMetadataSize is the most bytes of an ICC profile, Exif or XMP that
// the package reads or writes, the bound of 16 MiB that every package of
// the module applies to metadata.
const maxMetadataSize = 16 << 20

// Animation is a JPEG XL file as DecodeAll returns it: the frames of an
// animation, or the image of a still file as an animation of one frame,
// as webp.DecodeAll and avif.DecodeAll return a still file, so that a
// caller reads every JPEG XL file and its metadata in one way.
type Animation struct {
	// Config is the colour model and size of the image, as DecodeConfig
	// returns them.
	Config image.Config
	// LoopCount is the number of times the animation is played, as its
	// animation header gives it (Sneyers et al. 2025, Section 3.1.3), 0
	// meaning without end. It is 1 for a still file.
	LoopCount int
	// Frames are the frames in display order, coalesced: each displayed
	// frame that has a duration or is the last, composited with the
	// frames of no duration before it. There is one for a still file.
	Frames []Frame

	// ICCProfile is the ICC profile embedded in the codestream, which
	// describes the colour space of the samples in place of the colour
	// encoding of the image header (Sneyers et al. 2025, Section 4.1.3),
	// Exif the Exif metadata of the 'Exif' box, from its TIFF header on,
	// and XMP the XMP packet of the 'xml ' box (Section 2.4.1), each nil
	// when the file holds none or holds it empty. They are returned as
	// the file holds them, and are not parsed or applied: the pixels are
	// not converted from the ICC profile, nor rotated by an Exif or XMP
	// orientation.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// AnimationConfig is what the headers of a JPEG XL file and of its frames
// say about the Animation that DecodeAll returns for it. DecodeAllConfig
// returns one.
type AnimationConfig struct {
	// Config is the colour model and size of the image, as
	// Animation.Config holds it.
	Config image.Config
	// Frames is the number of frames that DecodeAll returns, 1 for a
	// still image.
	Frames int
	// FramePixels is the number of pixels of the frames that Decode and
	// DecodeAll decode, all of them together: the sum, over every frame
	// of the codestream but the preview frame and LF frames, layers and
	// frames that are not displayed included, of the
	// larger of the frame's upsampled size and the size of the image,
	// so that it bounds compositing a frame onto the image as well as
	// decoding it. For a still image of one frame it is the size of the
	// image. A reference frame that holds repeated content counts as
	// well, so a still image that has one reports twice the image when
	// the reference is no larger than the image. Decoding the files of
	// the corpus of the tests, with Decode or DecodeAll, takes at most
	// 160 bytes for each of these pixels and 1 MiB besides about twice
	// the file, which the
	// package documentation describes as a measure rather than a bound.
	FramePixels int
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the whole image once the frame is composited, as Decode
	// returns a still image, turned by the orientation of the image
	// header. Each frame has an image of its own.
	Image image.Image
	// Duration is how long the frame is displayed: its ticks times the
	// denominator over the numerator of the ticks per second of the
	// animation header, rounded to the nearest nanosecond. It is 0 for a
	// still file.
	Duration time.Duration
}

// HDRImage is a still JPEG XL image as DecodeHDR reads it: its samples at
// their decoded precision, the colour encoding of the image header that
// describes them, and its Exif and XMP. It is the way to read the images
// that Decode does not return: those of floating-point samples or of
// integers of more than 16 bits, of high bit depth, and those of the PQ
// and HLG transfer functions, of HDR.
type HDRImage struct {
	// Pixels is the image turned by the orientation of the image header,
	// as Decode turns it. Integer samples of at most 16 bits, in the
	// colour and the alpha channel, are returned in the types that Decode
	// returns, scaled as it scales them, for any transfer function: a PQ
	// or HLG image is its non-linear signal, not converted to light. An
	// image whose colour or alpha samples are floating-point numbers or
	// integers of more than 16 bits is a *FloatImage, of the samples that
	// the codestream decodes to, not clipped.
	Pixels image.Image
	// Color is the colour encoding of the samples.
	Color Color

	// Exif and XMP are the metadata that DecodeAll returns for the file,
	// each nil for none. They are not parsed or applied.
	Exif []byte
	XMP  []byte
}

// ErrNoGainMap is returned by GainMapImage.HDR for an image without a
// gain map, which a display shows as its base image.
var ErrNoGainMap = errors.New("jpegxl: image has no gain map")

// GainMapImage is a still JPEG XL image with a gain map, as DecodeGainMap
// reads it: the base image, which is the primary image that every JPEG XL
// decoder shows, and the gain map that turns it into the alternate
// rendition. It is the way to read the HDR rendition of a JPEG XL file
// whose primary image is SDR.
type GainMapImage struct {
	// Base is the primary image as Decode returns it.
	Base image.Image
	// Color is the colour encoding of Base, as DecodeHDR returns it.
	Color Color
	// Exif and XMP are the metadata that DecodeAll returns for the file,
	// each nil for none. They are not parsed or applied.
	Exif []byte
	XMP  []byte

	// GainMap is the gain map image, the samples of the codestream in the
	// 'jhgm' box, as Decode would return that codestream: an *image.Gray
	// or *image.Gray16 for a single-channel gain map, and an *image.RGBA
	// or *image.RGBA64 for a multi-channel one. The samples are the gain
	// map, not a colour-managed photograph. It is nil when the file has
	// no gain map that can be used, which GainMapError explains.
	GainMap image.Image
	// Metadata describes GainMap, and is nil when it is.
	Metadata *GainMapMetadata
	// Alternate is the colour encoding of the alternate rendition: the
	// colour-encoding bundle of the 'jhgm' box, or a copy of Color when
	// Metadata says to use the colour space of the base image. It is the
	// zero Color when GainMap is nil.
	Alternate Color
	// AlternateICC is the ICC profile of the alternate rendition, the
	// compressed profile of the 'jhgm' box decompressed, or nil when the
	// bundle has none. It is nil when GainMap is nil.
	AlternateICC []byte
	// GainMapError reports why a file that signals a gain map is returned
	// without one: the bundle or the gain map codestream is invalid, a
	// FormatError, or uses what the package does not decode, an
	// UnsupportedError. A display shows the base image then. It is nil
	// when GainMap is set, and for a file that signals no gain map.
	GainMapError error
}

// GainMapMetadata describes how a gain map turns the base image into the
// alternate rendition. It has the fields and units of avif.GainMapMetadata
// and ultrahdr.Metadata, so that metadata is copied between a JPEG XL
// file, an AVIF file and an Ultra HDR JPEG file field by field:
// GainMapMin, GainMapMax, HDRCapacityMin and HDRCapacityMax are base-2
// logarithms of boosts, not the boosts themselves. DecodeGainMap converts
// the fractions of the bundle to them as internal/gainmap converts those
// of ISO 21496-1 metadata, as libultrahdr converts them.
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
	// colour space of the base image.
	UseBaseColorSpace bool
}

// HDRConfig is the configuration of a JPEG XL image as DecodeHDRConfig
// reads it from the headers: the colour model and size of the Pixels that
// DecodeHDR returns, and the colour encoding.
type HDRConfig struct {
	// Config is the colour model and size of HDRImage.Pixels, turned by
	// the orientation, as DecodeConfig reports them for an SDR image.
	image.Config
	// Float reports that Pixels is a *FloatImage, of 16 bytes for each
	// pixel, whose ColorModel is that of Config.
	Float bool
	// Color is the colour encoding of the samples.
	Color Color
	// FramePixels is the number of pixels of the frames that DecodeHDR
	// decodes, all of them together, counted as AnimationConfig counts
	// them, so that it bounds what DecodeHDR does, which the size of
	// Config does not for a still image of several frames.
	FramePixels int
}

// Color is the colour encoding of the samples of an HDRImage, as the image
// header codes it (Sneyers et al. 2025, Sections 4.1.2, 4.1.3 and 4.1.5),
// rather than translated to the code points of ITU-T H.273, which cannot
// hold the custom chromaticities and gammas that it can. Space picks the
// colour space that HDRImage.Linear converts from.
type Color struct {
	// ICCProfile is the ICC profile embedded in the codestream, which
	// describes the colour space of the samples in place of the fields
	// below, nil when the image header describes it. ColorSpace is then
	// the only one of them that the header codes; the others are zero.
	// The package does not read the profile.
	ICCProfile []byte

	ColorSpace ColorSpace
	// WhitePoint is the white point, and White its chromaticity when it is
	// WhitePointCustom.
	WhitePoint WhitePoint
	White      Chromaticity
	// ColorPrimaries are the primaries of an RGB colour space, and Red,
	// Green and Blue their chromaticities when they are
	// ColorPrimariesCustom.
	ColorPrimaries   ColorPrimaries
	Red, Green, Blue Chromaticity
	// Gamma is the exponent, in units of 10^-7, of a transfer function
	// that is a pure gamma, which converts linear light to the samples,
	// such as 4545455 for 1/2.2, and TransferFunction is then zero.
	// Otherwise Gamma is 0 and TransferFunction names the transfer
	// function.
	Gamma            uint32
	TransferFunction TransferFunction
	RenderingIntent  RenderingIntent

	// ToneMapping holds the luminances of the image header, which the
	// header has whether or not the image has an ICC profile.
	ToneMapping ToneMapping
}

// ColorSpace is the kind of colour space of the samples, by the value
// that the image header codes.
type ColorSpace uint8

// The colour spaces of a JPEG XL colour encoding.
const (
	ColorSpaceRGB ColorSpace = 0
	// ColorSpaceGray has one colour channel.
	ColorSpaceGray ColorSpace = 1
	// ColorSpaceXYB is the XYB colour space of the codestream itself,
	// which Decode and DecodeHDR do not return samples in.
	ColorSpaceXYB ColorSpace = 2
	// ColorSpaceUnknown is neither RGB nor grey, and only an ICC profile
	// describes it.
	ColorSpaceUnknown ColorSpace = 3
)

// WhitePoint is the white point of a colour encoding, by the value that
// the image header codes: that of the colour primaries of ITU-T H.273,
// Table 2, that have it, but for WhitePointCustom.
type WhitePoint uint8

// The white points of a JPEG XL colour encoding.
const (
	WhitePointD65 WhitePoint = 1
	// WhitePointCustom is given by Color.White.
	WhitePointCustom WhitePoint = 2
	// WhitePointE is CIE Standard Illuminant E.
	WhitePointE WhitePoint = 10
	// WhitePointDCI is the white point of DCI-P3.
	WhitePointDCI WhitePoint = 11
)

// ColorPrimaries are the primaries of a colour encoding, by the value
// that the image header codes: the code points of ITU-T H.273, Table 2,
// but for ColorPrimariesCustom.
type ColorPrimaries uint8

// The colour primaries of a JPEG XL colour encoding.
const (
	// ColorPrimariesSRGB are those of sRGB and ITU-R BT.709.
	ColorPrimariesSRGB ColorPrimaries = 1
	// ColorPrimariesCustom are given by Color.Red, Green and Blue.
	ColorPrimariesCustom ColorPrimaries = 2
	// ColorPrimariesBT2100 are those of ITU-R BT.2100, the same as those
	// of ITU-R BT.2020.
	ColorPrimariesBT2100 ColorPrimaries = 9
	// ColorPrimariesP3 are those of DCI-P3, which have the D65 white
	// point in Display P3.
	ColorPrimariesP3 ColorPrimaries = 11
)

// TransferFunction is the transfer function of a colour encoding, by the
// value that the image header codes, the code points of ITU-T H.273,
// Table 3.
type TransferFunction uint8

// The transfer functions of a JPEG XL colour encoding.
const (
	TransferFunctionBT709 TransferFunction = 1
	// TransferFunctionUnknown is coded only with an ICC profile.
	TransferFunctionUnknown TransferFunction = 2
	TransferFunctionLinear  TransferFunction = 8
	TransferFunctionSRGB    TransferFunction = 13
	TransferFunctionPQ      TransferFunction = 16
	TransferFunctionDCI     TransferFunction = 17
	TransferFunctionHLG     TransferFunction = 18
)

// RenderingIntent is the ICC rendering intent of a colour encoding.
type RenderingIntent uint8

// The rendering intents, with the values of the ICC specification.
const (
	RenderingIntentPerceptual RenderingIntent = 0
	RenderingIntentRelative   RenderingIntent = 1
	RenderingIntentSaturation RenderingIntent = 2
	RenderingIntentAbsolute   RenderingIntent = 3
)

// Chromaticity is a CIE 1931 xy chromaticity, each coordinate in units of
// 10^-6, as the image header codes it.
type Chromaticity struct {
	X, Y int32
}

// ToneMapping holds the luminances of the image header (Sneyers et al.
// 2025, Section 4.1.5), as it codes them, in binary16, which describe an
// HDR image for tone mapping. The package does not tone-map by them.
type ToneMapping struct {
	// IntensityTarget is an upper bound on the luminance of the image, in
	// cd/m², 255 unless the header gives it: the luminance that a linear
	// sample of 1.0 stands for, and the peak of the display that libjxl
	// renders HLG for.
	IntensityTarget float32
	// MinNits is a lower bound on the luminance of the image, in cd/m².
	MinNits float32
	// LinearBelow is the luminance below which tone mapping leaves the
	// image as it is, in cd/m², or as a fraction of the peak luminance of
	// the display when RelativeToMaxDisplay is set.
	LinearBelow          float32
	RelativeToMaxDisplay bool
}

// Primaries names the red, green and blue primaries of an image that
// HDRImage.Linear converts. All of them have the D65 white point.
type Primaries uint8

// The primaries that the package converts between.
const (
	// BT709 is the primaries of ITU-R BT.709, which sRGB also uses.
	BT709 Primaries = iota + 1
	// DisplayP3 is the primaries of Display P3, those of DCI-P3 with the
	// D65 white point.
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

// Transfer names the transfer function of the samples of an image that
// HDRImage.Linear converts.
type Transfer uint8

// The transfer functions that the package converts from.
const (
	// TransferSRGB is the sRGB transfer function, IEC 61966-2-1, that of
	// an SDR image in sRGB or Display P3.
	TransferSRGB Transfer = iota + 1
	// TransferLinear is linear light.
	TransferLinear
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
	case TransferLinear:
		return "linear"
	case TransferPQ:
		return "PQ"
	case TransferHLG:
		return "HLG"
	}
	return "unknown"
}

// HDR reports whether t is PQ or HLG, a transfer function of HDR. A
// floating-point sample does not make an image HDR; its transfer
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
// profiles. Otherwise the fields give them: an RGB colour space of the
// D65 white point and of the sRGB, P3 or BT.2100 primaries is BT709,
// DisplayP3 or BT2100, and a greyscale one of the D65 white point, whose
// samples are achromatic in any of them, BT709; the sRGB, linear, PQ and
// HLG transfer functions are TransferSRGB, TransferLinear, TransferPQ and
// TransferHLG. Any other colour space, white point, primaries or transfer
// function, custom chromaticities and gammas among them, returns an
// UnsupportedError rather than being taken for sRGB, and so do the
// transfer functions of BT.709 and DCI, which differ from the sRGB one.
func (c *Color) Space() (Primaries, Transfer, error) {
	if len(c.ICCProfile) != 0 {
		return 0, 0, UnsupportedError("colour space of an ICC profile")
	}
	if c.WhitePoint != WhitePointD65 {
		return 0, 0, UnsupportedError(fmt.Sprintf("white point %d", c.WhitePoint))
	}
	var p Primaries
	switch {
	case c.ColorSpace == ColorSpaceGray:
		p = BT709
	case c.ColorSpace != ColorSpaceRGB:
		return 0, 0, UnsupportedError(fmt.Sprintf("colour space %d", c.ColorSpace))
	case c.ColorPrimaries == ColorPrimariesSRGB:
		p = BT709
	case c.ColorPrimaries == ColorPrimariesP3:
		p = DisplayP3
	case c.ColorPrimaries == ColorPrimariesBT2100:
		p = BT2100
	default:
		return 0, 0, UnsupportedError(fmt.Sprintf("colour primaries %d", c.ColorPrimaries))
	}
	if c.Gamma != 0 {
		return 0, 0, UnsupportedError(fmt.Sprintf("transfer function of gamma %g", float64(c.Gamma)/1e7))
	}
	switch c.TransferFunction {
	case TransferFunctionSRGB:
		return p, TransferSRGB, nil
	case TransferFunctionLinear:
		return p, TransferLinear, nil
	case TransferFunctionPQ:
		return p, TransferPQ, nil
	case TransferFunctionHLG:
		return p, TransferHLG, nil
	}
	return 0, 0, UnsupportedError(fmt.Sprintf("transfer function %d", c.TransferFunction))
}

// colorOf returns the colour encoding of the image of headers h.
func colorOf(h *jxl.Headers) Color {
	md := &h.Metadata
	e := &md.Color
	t := &md.ToneMapping
	c := Color{
		ColorSpace: ColorSpace(e.ColorSpace),
		ToneMapping: ToneMapping{
			IntensityTarget:      t.IntensityTarget,
			MinNits:              t.MinNits,
			LinearBelow:          t.LinearBelow,
			RelativeToMaxDisplay: t.RelativeToMaxDisplay,
		},
	}
	if e.WantICC {
		if len(h.ICC) != 0 {
			c.ICCProfile = h.ICC
		}
		return c
	}
	c.WhitePoint = WhitePoint(e.WhitePoint)
	if e.WhitePoint == jxl.CustomWhitePoint {
		c.White = Chromaticity(e.White)
	}
	if e.ColorSpace != jxl.Gray && e.ColorSpace != jxl.XYB {
		c.ColorPrimaries = ColorPrimaries(e.Primaries)
		if e.Primaries == jxl.CustomPrimaries {
			c.Red, c.Green, c.Blue = Chromaticity(e.Red), Chromaticity(e.Green), Chromaticity(e.Blue)
		}
	}
	if e.HaveGamma {
		c.Gamma = e.Gamma
	} else {
		c.TransferFunction = TransferFunction(e.TransferFunction)
	}
	c.RenderingIntent = RenderingIntent(e.RenderingIntent)
	return c
}

// FloatImage is an image of floating-point samples, as DecodeHDR returns
// one for samples that no type of image/color holds: floating-point
// numbers and integers of more than 16 bits. Pix holds four float32
// samples per pixel, red, green, blue and alpha, in rows of Stride
// samples; the pixel at (x, y) starts at
// Pix[(y-Rect.Min.Y)*Stride+(x-Rect.Min.X)*4]. A greyscale image has its
// grey in each of red, green and blue, and an image without alpha an
// alpha of 1.
//
// The samples are those of the colour encoding of the image, of which 1.0
// is the largest that integers stand for, and are not limited to [0, 1]:
// a floating-point sample, such as linear light above SDR white, can be
// larger or negative, and even infinite or NaN. Premultiplied reports
// that the colour is premultiplied by the alpha, which the image codes as
// associated with it.
//
// FloatImage is an image.Image, whose At rounds and clamps: each sample is
// clamped to [0, 1], a NaN taken as 0, and rounded to 16 bits, to a
// color.NRGBA64, or to a color.RGBA64 whose colour is clamped to its
// alpha when Premultiplied. The samples themselves are only read by
// FloatAt or from Pix.
type FloatImage struct {
	Pix           []float32
	Stride        int
	Rect          image.Rectangle
	Premultiplied bool
}

// NewFloatImage returns a FloatImage of bounds r whose samples are all 0,
// with colour that is not premultiplied.
func NewFloatImage(r image.Rectangle) *FloatImage {
	return &FloatImage{Pix: make([]float32, 4*r.Dx()*r.Dy()), Stride: 4 * r.Dx(), Rect: r}
}

// ColorModel returns color.RGBA64Model when the colour is premultiplied,
// and color.NRGBA64Model otherwise: the models of the colours that At
// returns.
func (m *FloatImage) ColorModel() color.Model {
	if m.Premultiplied {
		return color.RGBA64Model
	}
	return color.NRGBA64Model
}

// Bounds returns the image's bounds.
func (m *FloatImage) Bounds() image.Rectangle { return m.Rect }

// PixOffset returns the index of the first sample of Pix that corresponds
// to the pixel at (x, y).
func (m *FloatImage) PixOffset(x, y int) int {
	return (y-m.Rect.Min.Y)*m.Stride + (x-m.Rect.Min.X)*4
}

// FloatAt returns the samples of the pixel at (x, y) as they are, or
// zeros outside the bounds.
func (m *FloatImage) FloatAt(x, y int) (r, g, b, a float32) {
	if !(image.Point{x, y}.In(m.Rect)) {
		return 0, 0, 0, 0
	}
	i := m.PixOffset(x, y)
	s := m.Pix[i : i+4 : i+4]
	return s[0], s[1], s[2], s[3]
}

// SetFloat sets the samples of the pixel at (x, y), and does nothing
// outside the bounds.
func (m *FloatImage) SetFloat(x, y int, r, g, b, a float32) {
	if !(image.Point{x, y}.In(m.Rect)) {
		return
	}
	i := m.PixOffset(x, y)
	s := m.Pix[i : i+4 : i+4]
	s[0], s[1], s[2], s[3] = r, g, b, a
}

// At returns the pixel at (x, y) rounded and clamped to 16 bits, as the
// type documentation describes.
func (m *FloatImage) At(x, y int) color.Color {
	r, g, b, a := m.FloatAt(x, y)
	if m.Premultiplied {
		return m.rgba64(r, g, b, a)
	}
	return color.NRGBA64{R: unit16(r), G: unit16(g), B: unit16(b), A: unit16(a)}
}

// RGBA64At returns the pixel at (x, y) as At does, premultiplied, so that
// FloatImage is an image.RGBA64Image.
func (m *FloatImage) RGBA64At(x, y int) color.RGBA64 {
	r, g, b, a := m.FloatAt(x, y)
	if m.Premultiplied {
		return m.rgba64(r, g, b, a)
	}
	cr, cg, cb, ca := color.NRGBA64{R: unit16(r), G: unit16(g), B: unit16(b), A: unit16(a)}.RGBA()
	return color.RGBA64{R: uint16(cr), G: uint16(cg), B: uint16(cb), A: uint16(ca)}
}

// rgba64 returns premultiplied samples rounded and clamped to 16 bits,
// the colour no larger than the alpha.
func (m *FloatImage) rgba64(r, g, b, a float32) color.RGBA64 {
	ca := unit16(a)
	return color.RGBA64{R: min(unit16(r), ca), G: min(unit16(g), ca), B: min(unit16(b), ca), A: ca}
}

// unit16 returns v clamped to [0, 1], a NaN taken as 0, and rounded to 16
// bits.
func unit16(v float32) uint16 {
	switch {
	case !(v > 0):
		return 0
	case v >= 1:
		return 0xffff
	}
	return uint16(float64(v)*0xffff + 0.5)
}

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as io.ErrUnexpectedEOF or an error from the
// reader or the writer.
func convertError(err error) error {
	var (
		jf jxl.FormatError
		ju jxl.UnsupportedError
		cf jxlcontainer.FormatError
		cu jxlcontainer.UnsupportedError
		df jpegdata.FormatError
		du jpegdata.UnsupportedError
	)
	switch {
	case errors.As(err, &df):
		return FormatError(df)
	case errors.As(err, &du):
		return UnsupportedError(du)
	case errors.As(err, &jf):
		return FormatError(jf)
	case errors.As(err, &ju):
		return UnsupportedError(ju)
	case errors.As(err, &cf):
		return FormatError(cf)
	case errors.As(err, &cu):
		return UnsupportedError(cu)
	}
	return err
}
