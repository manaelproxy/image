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

// The enumerations of a ColorEncoding (Sneyers et al. 2025, Section 4.1.2),
// with the values of libjxl's lib/jxl/cms/color_encoding_cms.h. Those of
// WhitePoint, Primaries and TransferFunction are code points of ITU-T
// H.273, except for the custom values and for the white points, whose
// values are those of the H.273 primaries that use them.

// ColorSpace is the kind of colour space.
type ColorSpace uint32

const (
	RGB ColorSpace = 0
	// Gray has one colour channel.
	Gray ColorSpace = 1
	// XYB is the colour space of Section 4.2.1, which implies its white
	// point and transfer function and has no primaries.
	XYB ColorSpace = 2
	// UnknownColorSpace is for data that is neither RGB nor grey, which
	// only an ICC profile can describe.
	UnknownColorSpace ColorSpace = 3
)

const colorSpaces = 1<<RGB | 1<<Gray | 1<<XYB | 1<<UnknownColorSpace

// WhitePoint is the white point of the colour space.
type WhitePoint uint32

const (
	D65 WhitePoint = 1
	// CustomWhitePoint is given by the White field of a ColorEncoding.
	CustomWhitePoint WhitePoint = 2
	// E is CIE Standard Illuminant E.
	E WhitePoint = 10
	// DCIWhitePoint is the white point of DCI-P3.
	DCIWhitePoint WhitePoint = 11
)

const whitePoints = 1<<D65 | 1<<CustomWhitePoint | 1<<E | 1<<DCIWhitePoint

// Primaries are the red, green and blue primaries of an RGB colour space.
type Primaries uint32

const (
	SRGBPrimaries Primaries = 1
	// CustomPrimaries are given by the Red, Green and Blue fields of a
	// ColorEncoding.
	CustomPrimaries Primaries = 2
	// BT2100Primaries are those of ITU-R BT.2100, the same as BT.2020.
	BT2100Primaries Primaries = 9
	// P3Primaries are those of DCI-P3.
	P3Primaries Primaries = 11
)

const primaries = 1<<SRGBPrimaries | 1<<CustomPrimaries | 1<<BT2100Primaries | 1<<P3Primaries

// TransferFunction is a transfer function that is not a pure gamma.
type TransferFunction uint32

const (
	BT709 TransferFunction = 1
	// UnknownTransferFunction is valid only with an ICC profile.
	UnknownTransferFunction TransferFunction = 2
	Linear                  TransferFunction = 8
	SRGB                    TransferFunction = 13
	PQ                      TransferFunction = 16
	DCI                     TransferFunction = 17
	HLG                     TransferFunction = 18
)

const transferFunctions = 1<<BT709 | 1<<UnknownTransferFunction | 1<<Linear |
	1<<SRGB | 1<<PQ | 1<<DCI | 1<<HLG

// RenderingIntent is the ICC rendering intent.
type RenderingIntent uint32

const (
	Perceptual RenderingIntent = 0
	Relative   RenderingIntent = 1
	Saturation RenderingIntent = 2
	Absolute   RenderingIntent = 3
)

const renderingIntents = 1<<Perceptual | 1<<Relative | 1<<Saturation | 1<<Absolute

// Chromaticity is a CIE xy chromaticity in millionths, each coordinate
// from -2097152 to 2097151.
type Chromaticity struct {
	X, Y int32
}

// ColorEncoding describes the colour space of an image (Sneyers et al.
// 2025, Section 4.1.2).
type ColorEncoding struct {
	// WantICC reports whether an ICC profile, which follows the headers,
	// describes the colour space. ColorSpace is then the only other field
	// that is read; the others keep their defaults.
	WantICC    bool
	ColorSpace ColorSpace
	WhitePoint WhitePoint
	// White is the white point when WhitePoint is CustomWhitePoint.
	White Chromaticity
	// Primaries are meaningful only for an RGB or unknown colour space.
	Primaries Primaries
	// Red, Green and Blue are the primaries when Primaries is
	// CustomPrimaries.
	Red, Green, Blue Chromaticity
	// HaveGamma reports whether the transfer function is the pure gamma
	// Gamma, in ten-millionths, from 1/8192 to 1 times 10^7. It is the
	// exponent that converts linear light to the coded values. Otherwise
	// TransferFunction is the transfer function.
	HaveGamma        bool
	Gamma            uint32
	TransferFunction TransferFunction
	RenderingIntent  RenderingIntent
}

// defaultColorEncoding is sRGB, what the all_default bit of the bundle
// stands for (Sneyers et al. 2025, Section 4.1.2), with the relative
// rendering intent that ColorEncoding gives in libjxl's
// lib/jxl/cms/color_encoding_cms.h.
var defaultColorEncoding = ColorEncoding{
	ColorSpace:       RGB,
	WhitePoint:       D65,
	Primaries:        SRGBPrimaries,
	TransferFunction: SRGB,
	RenderingIntent:  Relative,
}

// The gamma of a CustomTransferFunction in libjxl's
// lib/jxl/cms/color_encoding_cms.h: kGammaMul is its denominator, and
// kMaxGamma the inverse of the smallest gamma.
const (
	gammaMul = 10_000_000
	maxGamma = 8192
	// xybGamma is the gamma of 1/3 that XYB implies, rounded as
	// CustomTransferFunction::SetGamma rounds it.
	xybGamma = 3_333_333
)

// readColorEncoding reads a ColorEncoding, with the fields, coding and
// checks of ColorEncoding::VisitFields, CustomTransferFunction::VisitFields
// and Customxy::VisitFields in libjxl's lib/jxl/color_encoding_internal.cc.
func readColorEncoding(r *bitReader) ColorEncoding {
	c := defaultColorEncoding
	if r.bool() { // all_default
		return c
	}
	c.WantICC = r.bool()
	c.ColorSpace = ColorSpace(r.enum("colour space", colorSpaces))
	if c.WantICC || r.err != nil {
		return c
	}
	if c.ColorSpace == XYB {
		c.WhitePoint = D65
	} else {
		c.WhitePoint = WhitePoint(r.enum("white point", whitePoints))
		if c.WhitePoint == CustomWhitePoint {
			c.White = readCustomxy(r)
		}
	}
	if c.ColorSpace != Gray && c.ColorSpace != XYB {
		c.Primaries = Primaries(r.enum("primaries", primaries))
		if c.Primaries == CustomPrimaries {
			c.Red = readCustomxy(r)
			c.Green = readCustomxy(r)
			c.Blue = readCustomxy(r)
		}
	}
	if c.ColorSpace == XYB {
		c.HaveGamma, c.Gamma, c.TransferFunction = true, xybGamma, UnknownTransferFunction
	} else if c.HaveGamma = r.bool(); c.HaveGamma {
		c.Gamma = r.u(24)
		c.TransferFunction = UnknownTransferFunction
		if r.err == nil && (c.Gamma > gammaMul || uint64(c.Gamma)*maxGamma < gammaMul) {
			r.invalid("gamma %d", c.Gamma)
		}
	} else {
		c.TransferFunction = TransferFunction(r.enum("transfer function", transferFunctions))
	}
	c.RenderingIntent = RenderingIntent(r.enum("rendering intent", renderingIntents))
	if r.err != nil {
		return c
	}
	checkColorEncoding(r, &c)
	return c
}

// checkColorEncoding rejects the colour encodings without an ICC profile
// for which libjxl's decoder fails to create one, in
// ColorEncoding::VisitFields and MaybeCreateProfileImpl and
// PrimariesToXYZ in lib/jxl/cms/jxl_cms_internal.h, short of the
// floating-point arithmetic of the profile.
func checkColorEncoding(r *bitReader, c *ColorEncoding) {
	switch {
	case c.ColorSpace == UnknownColorSpace:
		r.invalid("unknown colour space without an ICC profile")
	case !c.HaveGamma && c.TransferFunction == UnknownTransferFunction:
		r.invalid("unknown transfer function without an ICC profile")
	case c.ColorSpace == XYB && c.RenderingIntent != Perceptual:
		r.invalid("XYB with a rendering intent other than perceptual")
	case c.WhitePoint == CustomWhitePoint && c.White.Y == 0:
		r.invalid("white point with y = 0")
	case c.ColorSpace == RGB && c.WhitePoint == CustomWhitePoint &&
		(c.White.X < 0 || c.White.X > 1_000_000 || c.White.Y > 1_000_000 || c.White.Y < 0):
		r.invalid("white point (%d, %d) outside [0, 1]", c.White.X, c.White.Y)
	case c.ColorSpace == RGB && c.Primaries == CustomPrimaries && collinear(c.Red, c.Green, c.Blue):
		r.invalid("primaries on a line")
	}
}

// collinear reports whether three chromaticities are on a line, which
// makes the matrix from the primaries to XYZ singular. The coordinates
// are below 2^22 in magnitude, so the products fit in 64 bits.
func collinear(a, b, c Chromaticity) bool {
	ax, ay := int64(a.X), int64(a.Y)
	bx, by := int64(b.X), int64(b.Y)
	cx, cy := int64(c.X), int64(c.Y)
	return (bx-ax)*(cy-ay)-(by-ay)*(cx-ax) == 0
}

// customxyDist is the U32 of a coordinate of a Customxy, which
// UnpackSigned of libjxl's lib/jxl/pack_signed.h then maps to a signed
// value.
var customxyDist = [4]dist{bitsOffset(19, 0), bitsOffset(19, 524288), bitsOffset(20, 1048576), bitsOffset(21, 2097152)}

// readCustomxy reads a Customxy, the x and then the y of a chromaticity.
// The bundle has no all_default bit.
func readCustomxy(r *bitReader) Chromaticity {
	x := unpackSigned(r.u32(customxyDist))
	y := unpackSigned(r.u32(customxyDist))
	return Chromaticity{X: x, Y: y}
}

// unpackSigned maps 0, 1, 2, 3, ... to 0, -1, 1, -2, ..., as
// UnpackSigned in libjxl's lib/jxl/pack_signed.h does.
func unpackSigned(v uint32) int32 {
	return int32(v>>1) ^ -int32(v&1)
}

// WriteColorEncoding writes a colour encoding as the colour-encoding
// bundle of JxlGainMapWriteBundle in libjxl's lib/extras/gain_map.cc
// writes it: the ColorEncoding bundle of the image headers, padded with
// zero bits to a byte. The caller stores the length of the returned
// bytes in the gain map bundle.
func WriteColorEncoding(e ColorEncoding) []byte {
	var w bitWriter
	w.color(e)
	w.pad()
	return append([]byte(nil), w.b...)
}

// ReadColorEncoding reads a colour encoding written by
// WriteColorEncoding, as JxlGainMapReadBundle in libjxl's
// lib/extras/gain_map.cc reads the bundle with the header reader. b is
// exactly the bytes of one encoding: a bit that remains after the bundle
// is a FormatError, and so is padding that is not zero.
func ReadColorEncoding(b []byte) (ColorEncoding, error) {
	r := newBitReader(b)
	c := readColorEncoding(r)
	if r.err != nil {
		return ColorEncoding{}, r.err
	}
	r.zeroPadToByte()
	if r.err != nil {
		return ColorEncoding{}, r.err
	}
	if r.pos != uint64(len(b))*8 {
		return ColorEncoding{}, FormatError("bytes after the colour encoding")
	}
	return c, nil
}
