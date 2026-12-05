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
	"bytes"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/bits"
	"time"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// DefaultQuality is the quality Encode uses when it is given nil options,
// as in image/jpeg.
const DefaultQuality = 75

// maxDimension is the largest width and height of an image, that of an
// AV1 frame whose frame_width_minus_1 and frame_height_minus_1 are coded
// in 16 bits (AV1 specification, Section 5.5.1).
const maxDimension = 1 << 16

// Options are the encoding parameters.
type Options struct {
	// Quality ranges from 1 to 100 inclusive, higher is better, as in
	// jpeg.Options. A value outside that range is clamped to it, so the
	// zero value means 1. At 100 the AV1 frame is coded losslessly,
	// which keeps the Y′CbCr samples that the image is converted to,
	// but not its RGB colour, which the conversion rounds.
	Quality int

	// ICCProfile, Exif and XMP are the metadata that Encode writes with
	// the image, which an image.Image cannot carry, each nil or empty for
	// none, as in webp.Options. EncodeHDR and EncodeAll take them from
	// the HDRImage and the Animation instead, and reject Options that set
	// them. They are written as they are given and not parsed, so a
	// caller that rotates the pixels passes Exif and XMP whose
	// orientation it has reset, or none.
	//
	// ICCProfile is an ICC profile, written in a 'colr' property of
	// colour_type 'prof' of the colour image, beside the 'nclx' property
	// that gives the matrix coefficients and range of its samples, which
	// the profile does not. The colour values of the image are then taken
	// to be in the profile's colour space rather than sRGB, so the colour
	// primaries and transfer characteristics that the file declares in
	// the 'nclx' property and the sequence header are unspecified (2).
	// The alpha image gets no profile, as AVIF Section 4.1 says.
	//
	// Exif is the TIFF-structured Exif data, starting with its byte-order
	// mark, "II*\x00" or "MM\x00*", without the "Exif\x00\x00" identifier
	// that JPEG puts before it, as PNG's eXIf chunk holds it; it is
	// written in an 'Exif' item whose exif_tiff_header_offset is 0. XMP is
	// the serialized XMP packet in UTF-8, written in a 'mime' item of
	// content type application/rdf+xml. Both items describe the colour
	// image by a 'cdsc' reference (ISO/IEC 23008-12, Annex A, to which
	// AVIF Section 2.3 refers).
	ICCProfile []byte
	Exif       []byte
	XMP        []byte

	// GainMapQuality is the quality of the gain map image that
	// EncodeGainMap writes, which it ranges and clamps as Quality, the
	// quality of the base image; the other functions do not read it. Its
	// error is an error in the log2 gain, which the range of the gain
	// map, GainMapMax − GainMapMin, scales.
	GainMapQuality int

	// MaxGoroutines is the most goroutines that the AV1 encoder's search
	// runs in, as libavif's maxThreads and avifenc's -j set the threads
	// of the encoder. Zero or a negative value means GOMAXPROCS, and a
	// value above GOMAXPROCS changes nothing, so that the search runs in
	// min(MaxGoroutines, GOMAXPROCS) goroutines at most, and in fewer for
	// a small image. The file is the same whatever the value; Untrusted
	// input in the package documentation describes when to set it.
	MaxGoroutines int
}

// The colour description that Encode writes, in the sequence header and
// in the 'colr' property of the colour image: the colour primaries of
// BT.709 (1) and the transfer characteristics of sRGB (13), which the
// colour values of an image.Image are taken to have, and the matrix
// coefficients of BT.601 (6) in the full range, by which image/color
// defines the samples of an *image.YCbCr (ITU-T H.273, Tables 2 to 4).
// With an ICC profile, which gives the colour space instead, the colour
// primaries and transfer characteristics are unspecified (2), so that
// the file does not claim sRGB for colour values in, say, Display P3,
// and the matrix coefficients and range stay those of the samples.
var (
	sequenceColor = av1.Color{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	itemColor     = heif.NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}

	profileSequenceColor = av1.Color{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	profileItemColor     = heif.NCLX{ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: ycbcr.BT601, FullRange: true}
)

// Exif byte-order marks, the first four bytes of TIFF-structured Exif
// data: "II" for little-endian or "MM" for big-endian, then the number 42
// as a uint16 in that byte order.
var (
	exifLittleEndian = []byte("II*\x00")
	exifBigEndian    = []byte("MM\x00*")
)

// metadata returns the metadata of o, checked as checkMetadata checks
// it.
func (o *Options) metadata() (heif.Metadata, error) {
	if o == nil {
		return heif.Metadata{}, nil
	}
	return checkMetadata(heif.Metadata{ICCProfile: o.ICCProfile, Exif: o.Exif, XMP: o.XMP})
}

// checkMetadata returns md, checked against the forms and bounds that
// Options documents: Exif that does not start with a byte-order mark
// returns a FormatError, and an item of more than 16 MiB an
// UnsupportedError.
func checkMetadata(md heif.Metadata) (heif.Metadata, error) {
	// heif.MaxMetadataSize is the bound of 16 MiB, which heif.Write
	// checks too, but only once the frames have been coded.
	if err := md.Check(); err != nil {
		return heif.Metadata{}, convertError(err)
	}
	// The Exif item holds the Exif from the TIFF header on, which starts
	// with its byte-order mark (ISO/IEC 23008-12, Annex A, ExifDataBlock,
	// whose exif_tiff_header_offset Encode writes as 0). A caller that
	// passes JPEG's form, with the "Exif\x00\x00" identifier, gets an
	// error rather than a file whose offset points at the identifier.
	if len(md.Exif) != 0 && !bytes.HasPrefix(md.Exif, exifLittleEndian) && !bytes.HasPrefix(md.Exif, exifBigEndian) {
		return heif.Metadata{}, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")
	}
	return md, nil
}

// Encode writes the image m to w in AVIF format. A nil o encodes at
// DefaultQuality.
//
// m may be from 1x1 to 65536x65536 pixels, and its bounds need not start
// at the origin; a nil image or one of any other size returns a
// FormatError before anything is written. An image too large for the
// memory the encoder needs to be counted in an int returns an
// UnsupportedError, which happens only where an int is 32 bits.
//
// The image is converted to Y′CbCr with 4:2:0 chroma subsampling, by the
// BT.601 matrix in the full range, and coded as an AV1 intra frame; an
// image whose colour model is color.GrayModel or color.Gray16Model is
// coded as a monochrome frame of its luma. An *image.Gray16,
// *image.NRGBA64 or *image.RGBA64 is converted to 10-bit samples, each
// rounded once from its 16-bit values, and any other image to 8-bit
// samples. Its colour values are taken to be sRGB, which the file says
// in both the sequence header and a 'colr' property, or to be in the
// colour space of the ICC profile of o, which the file then holds, at
// either bit depth. An *image.YCbCr with 4:2:0 subsampling whose bounds
// start at even coordinates is coded as it is, since image/color defines
// its samples by the same equations, and so is an *image.Gray.
//
// The metadata of o is checked before anything is written, too: Exif
// that does not start with a byte-order mark returns a FormatError, and
// an ICC profile, Exif or XMP of more than 16 MiB an UnsupportedError.
//
// Alpha is kept exactly, rounded to the bit depth of the samples: an
// image that is not opaque gets an alpha auxiliary image (AVIF Section
// 4.1) of that bit depth, coded losslessly whatever the quality, and an
// image whose alpha rounds to the maximum, 255 or 1023, everywhere is
// written without one. The colour is coded straight; the colour of a
// premultiplied image, such as *image.RGBA, is divided by its alpha
// first, as color.NRGBA64Model does, and that of a fully transparent
// pixel becomes black.
//
// The file holds one still image and the metadata of o, as Options
// describes. An error from w is returned as is.
func Encode(w io.Writer, m image.Image, o *Options) error {
	e, err := encode(m, o)
	if err != nil {
		return err
	}
	return convertError(heif.Write(w, e.file))
}

// EncodeHDR writes the image m to w in AVIF format with the colour
// description of m.Color, so that DecodeHDR returns its Pixels, within
// the error of their coding, with the same Color, Exif and XMP. It is the
// way to write an image of the PQ or HLG transfer characteristics, which
// Encode, whose colour values are sRGB, does not. A nil o encodes at
// DefaultQuality.
//
// m.Pixels is converted to Y′CbCr samples of 10 bits, whatever its type,
// since PQ and HLG at 8 bits band visibly, with 4:2:0 chroma subsampling
// in the full range, and coded as Encode codes them, as a monochrome
// frame for a greyscale image and with its alpha as Encode keeps it. The
// matrix coefficients are those of the BT.2020 non-constant luminance
// matrix (9 in ITU-T H.273, Table 4) for the BT.2100 primaries, which
// ITU-R BT.2100, Table 6, specifies for them, and of the BT.601 matrix (6)
// for the others. They and the range describe the encoder's own
// conversion to Y′CbCr, so EncodeHDR writes them whatever m.Color.CICP
// says, and takes only its colour primaries and transfer characteristics,
// which it writes in the sequence header and in a 'colr' property of
// colour_type 'nclx'. The colour values of m.Pixels are taken to be the
// signal that they describe, and are not converted: LinearImage.PQImage
// and LinearImage.HLGImage make such an image from linear light, with the
// matrix coefficients that EncodeHDR writes, so that the Color that
// DecodeHDR returns for the file is the one they give.
//
// m.Color.MasteringDisplay and m.Color.ContentLightLevel are written in
// 'mdcv' and 'clli' properties of the colour image, field for field, and
// m.Color.ICCProfile, m.Exif and m.XMP where Encode writes the metadata
// of Options, beside the 'nclx' property, whose colour primaries and
// transfer characteristics stay those of m.Color.CICP. The ICCProfile,
// Exif and XMP of o must be empty, since m carries them, and only the
// Quality and MaxGoroutines of o are read.
//
// EncodeHDR checks m before anything is written, and returns the errors
// of Encode for m.Pixels and the metadata, a FormatError for a nil m,
// and:
//
//   - an UnsupportedError for colour primaries or transfer
//     characteristics other than those that Color.Space converts, the
//     colour primaries 1, 9 and 12 and the transfer characteristics 13,
//     16 and 18 of ITU-T H.273, so that the file describes samples that
//     Linear converts, and an ICC profile does not stand in for them;
//   - a FormatError for a MaxLuminance and MinLuminance of the mastering
//     display that are both 50 000, which ITU-T H.265, Section D.3.28,
//     forbids, and for ICCProfile, Exif or XMP set in o.
//
// The other values of MasteringDisplay and ContentLightLevel are written
// as they are given, since every value of their fields is allowed: one
// outside the ranges for which Section D.3.28 specifies a meaning, such
// as 0, says that the value is unknown, and a ContentLightLevel of 0 that
// no bound is given (Section D.3.35). An error from w is returned as is.
func EncodeHDR(w io.Writer, m *HDRImage, o *Options) error {
	e, err := encodeHDR(m, o)
	if err != nil {
		return err
	}
	return convertError(heif.Write(w, e.file))
}

// encodeHDR checks m and o, as EncodeHDR documents, and codes m.
func encodeHDR(m *HDRImage, o *Options) (*encoded, error) {
	if m == nil {
		return nil, FormatError("nil image")
	}
	if err := checkImage(m.Pixels); err != nil {
		return nil, err
	}
	if o != nil && (len(o.ICCProfile) != 0 || len(o.Exif) != 0 || len(o.XMP) != 0) {
		return nil, FormatError("Options with an ICC profile, Exif or XMP, which EncodeHDR takes from the HDRImage")
	}
	md, err := (&Options{ICCProfile: m.Color.ICCProfile, Exif: m.Exif, XMP: m.XMP}).metadata()
	if err != nil {
		return nil, err
	}
	t, err := m.Color.target()
	if err != nil {
		return nil, err
	}
	t.metadata = md
	return encodeImage(m.Pixels, o, t)
}

// target checks c as EncodeHDR documents, and returns how EncodeHDR codes
// an image of its colour description: at 10 bits, in the full range, by
// the matrix coefficients that codePoints gives for its primaries.
func (c *Color) target() (*target, error) {
	p, _, err := c.CICP.space()
	if err != nil {
		return nil, err
	}
	cp, mc := codePoints(p)
	tc := c.CICP.TransferCharacteristics
	t := &target{
		// space has checked that the code points fit in the 8 bits of
		// the sequence header.
		sequence: av1.Color{ColorPrimaries: uint8(cp), TransferCharacteristics: uint8(tc), MatrixCoefficients: uint8(mc), FullRange: true},
		item:     heif.NCLX{ColourPrimaries: cp, TransferCharacteristics: tc, MatrixCoefficients: mc, FullRange: true},
		bitDepth: 10,
	}
	if t.masteringDisplay, t.lightLevel, err = c.hdrMetadata(); err != nil {
		return nil, err
	}
	return t, nil
}

// hdrMetadata returns the MasteringDisplay and ContentLightLevel of c as
// the 'mdcv' and 'clli' properties that EncodeHDR writes, each nil when c
// has none, and a FormatError for a mastering display that ITU-T H.265
// forbids.
func (c *Color) hdrMetadata() (*heif.MasteringDisplay, *heif.ContentLightLevel, error) {
	var md *heif.MasteringDisplay
	var cl *heif.ContentLightLevel
	if d := c.MasteringDisplay; d != nil {
		// ITU-T H.265, Section D.3.28: when
		// max_display_mastering_luminance is 50 000,
		// min_display_mastering_luminance shall not be 50 000.
		if d.MaxLuminance == mdcvLuminanceBound && d.MinLuminance == mdcvLuminanceBound {
			return nil, nil, FormatError(fmt.Sprintf("mastering display of maximum and minimum luminance %d", mdcvLuminanceBound))
		}
		md = &heif.MasteringDisplay{Primaries: d.Primaries, WhitePoint: d.WhitePoint, MaxLuminance: d.MaxLuminance, MinLuminance: d.MinLuminance}
	}
	if l := c.ContentLightLevel; l != nil {
		cl = &heif.ContentLightLevel{MaxCLL: l.MaxCLL, MaxFALL: l.MaxFALL}
	}
	return md, cl, nil
}

// mdcvLuminanceBound is 5 cd/m² in the units of 0.0001 cd/m² of a
// MasteringDisplay: the lowest maximum luminance and the highest minimum
// luminance for which ITU-T H.265, Section D.3.28, specifies a meaning.
const mdcvLuminanceBound = 50000

// encoded is what encode makes of an image: the file, and the AV1
// frames of its colour image and of its alpha image, which is nil for
// an opaque image.
type encoded struct {
	file         *heif.File
	color, alpha *av1.Encoded
}

// target is how encodeImage codes an image and what it writes with it:
// the colour description of the sequence header and of the 'nclx'
// property, whose matrix coefficients and range are the format of the
// samples, the HDR metadata and other metadata of the colour image, and
// the bit depth, 0 for the one that bitDepth gives.
type target struct {
	sequence         av1.Color
	item             heif.NCLX
	metadata         heif.Metadata
	masteringDisplay *heif.MasteringDisplay
	lightLevel       *heif.ContentLightLevel
	bitDepth         int
}

// encode checks m's size and the metadata of o, and codes m as Encode
// does.
func encode(m image.Image, o *Options) (*encoded, error) {
	if err := checkImage(m); err != nil {
		return nil, err
	}
	md, err := o.metadata()
	if err != nil {
		return nil, err
	}
	return encodeImage(m, o, sdrTarget(md))
}

// sdrTarget returns the target of an image.Image with the metadata md,
// as Encode and EncodeAll code it: sRGB, or the colour space of the ICC
// profile of md, as Options describes, by the BT.601 matrix in the full
// range, at the bit depth that bitDepth gives.
func sdrTarget(md heif.Metadata) *target {
	t := &target{sequence: sequenceColor, item: itemColor, metadata: md}
	if len(md.ICCProfile) != 0 {
		t.sequence, t.item = profileSequenceColor, profileItemColor
	}
	return t
}

// checkImage returns a FormatError for a nil image or one of a size that
// an AV1 frame cannot have, and the error of av1.CheckSize for one too
// large for its memory to be counted.
func checkImage(m image.Image) error {
	if m == nil {
		return FormatError("nil image")
	}
	b := m.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxDimension || b.Dy() > maxDimension {
		return FormatError(fmt.Sprintf("image size %dx%d is outside 1x1 to %dx%d", b.Dx(), b.Dy(), maxDimension, maxDimension))
	}
	// The colour image and the alpha image are frames of the same
	// size, so one check covers both before anything is allocated.
	return convertError(av1.CheckSize(b.Dx(), b.Dy()))
}

// The colour description of a gain map image, in its sequence header and
// its 'colr' property: the colour primaries and transfer characteristics
// unspecified (2), since its samples are gains rather than colours, as
// libavif requires of a gain map image (avifEncoderAddImageInternal in
// src/write.c), and the matrix coefficients of BT.601 (6) in the full
// range, by which a multi-channel gain map is converted to Y′CbCr as
// Encode converts an image.
var (
	gainMapSequenceColor = av1.Color{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	gainMapItemColor     = heif.NCLX{ColourPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: ycbcr.BT601, FullRange: true}
)

// EncodeGainMap writes m to w as a still AVIF file with a gain map: the
// base image as the primary image, which every AVIF decoder shows, and
// the gain map as a hidden image item, which a tone map derived image
// item ('tmap', AVIF Section 4.2.2) applies to the primary image with
// the gain map metadata, to make the alternate rendition that
// m.Alternate describes. A nil o encodes both images at DefaultQuality,
// as libavif codes a gain map at the quality of the colour image unless
// it is given another. EncodeGainMap writes what DecodeGainMap reads, so a
// GainMapImage that DecodeGainMap or GenerateGainMap returns is written
// again, with both images coded anew.
//
// The base image is coded as EncodeHDR codes an image, but at 8 bits,
// with its alpha, which it keeps as Encode keeps it: the colour values of
// m.Base are taken to be the signal that m.Color describes, whose colour
// primaries and transfer characteristics are written in the sequence
// header and a 'colr' property of colour_type 'nclx', with the matrix
// coefficients that EncodeHDR writes for those primaries in the full
// range, and the MasteringDisplay, ContentLightLevel and ICCProfile of
// m.Color, m.Exif and m.XMP as EncodeHDR writes those of an HDRImage. The
// base image is the SDR rendition, so its transfer characteristics are
// those of sRGB (13).
//
// The gain map is coded with the same AV1 encoder at 8 bits, at the
// GainMapQuality of o: a gain map whose colour model is color.GrayModel
// or color.Gray16Model, a single-channel one, as a monochrome frame, and
// any other as a multi-channel one in 4:2:0, the subsampling of the
// encoder, converted to Y′CbCr by the BT.601 matrix in the full range as
// Encode converts an image, as ultrahdr.EncodeAll codes a gain map in
// JPEG. It is written as libavif v1.4.2 writes a gain map image
// (avifEncoderAddImage in src/write.c), a hidden AV1 image item with its
// 'av1C', 'ispe' and 'pixi' properties and a 'colr' property of the
// BT.601 matrix in the full range whose colour primaries and transfer
// characteristics are unspecified (2). The 'tmap' item has the 'ispe'
// property of the primary item, and the colour description of
// m.Alternate as it is given, as libavif writes that of the alternate
// rendition: its CICP in a 'colr' property of colour_type 'nclx', which
// it always has, and its ICCProfile, MasteringDisplay and
// ContentLightLevel each in a property of its own when it has them. Its
// item data is its version, 0, and the gain map metadata, written as
// ISO 21496-1 metadata in the layout that libultrahdr writes and libavif
// reads: minimum and writer versions 0, each value as the nearest
// fraction of 32-bit integers with a denominator of its own, as
// ultrahdr.EncodeAll writes it, for one channel when the channels have
// the same values and three otherwise, and the use base colour space flag
// of m.Metadata.UseBaseColorSpace. The 'ftyp' box lists the 'tmap' brand,
// and an 'altr' entity group (AVIF Section 5.1) lists the 'tmap' item
// before the primary item, so that a decoder that knows it shows the
// alternate rendition.
//
// A GainMapImage whose GainMap is nil is written as EncodeHDR would write
// its base image at 8 bits, without a gain map, which DecodeGainMap reads
// as such; its Metadata must be nil too. Alternate is then ignored, and
// so is GainMapError always. The ICCProfile, Exif and XMP of o must be
// empty, since m carries them, and only the Quality, GainMapQuality and
// MaxGoroutines of o are read.
//
// EncodeGainMap checks m before anything is written, and returns the
// errors of EncodeHDR for m.Base, m.Color and the metadata, a FormatError
// for a nil m, and:
//
//   - an UnsupportedError for transfer characteristics of m.Color other
//     than those of sRGB, since the base image is the SDR rendition;
//   - a FormatError for a gain map without metadata or metadata without a
//     gain map, an empty gain map or one of another aspect ratio than the
//     base image, which gainmap metadata cannot scale to it, metadata
//     that breaks the constraints of Ultra HDR v1.1, "HDR Gain map
//     metadata", or whose values the fractions of ISO 21496-1 metadata
//     cannot hold or round to values that break them, and a MaxLuminance
//     and MinLuminance of the mastering display of m.Alternate that are
//     both 50 000, as EncodeHDR rejects them;
//   - an UnsupportedError for a gain map larger than the base image in
//     either direction, which DecodeGainMap does not read, a gain map
//     whose alpha does not round to 255 everywhere, which Encode would
//     keep in an alpha image, since a gain map image has none, and an ICC
//     profile of m.Alternate of more than 16 MiB.
//
// The other values of the CICP, MasteringDisplay and ContentLightLevel of
// m.Alternate are written as they are given. An error from w is returned
// as is.
func EncodeGainMap(w io.Writer, m *GainMapImage, o *Options) error {
	f, err := encodeGainMap(m, o)
	if err != nil {
		return err
	}
	return convertError(heif.Write(w, f))
}

// encodeGainMap checks m and o, as EncodeGainMap documents, codes the
// gain map and then the base image, so that a gain map that is not
// opaque is rejected before the base image is coded, and lays out the
// file. Its gain map is converted to 8-bit samples as encode8 converts
// an image, but coded without an alpha image.
func encodeGainMap(m *GainMapImage, o *Options) (*heif.File, error) {
	if m == nil {
		return nil, FormatError("nil image")
	}
	if err := checkImage(m.Base); err != nil {
		return nil, err
	}
	if o != nil && (len(o.ICCProfile) != 0 || len(o.Exif) != 0 || len(o.XMP) != 0) {
		return nil, FormatError("Options with an ICC profile, Exif or XMP, which EncodeGainMap takes from the GainMapImage")
	}
	md, err := (&Options{ICCProfile: m.Color.ICCProfile, Exif: m.Exif, XMP: m.XMP}).metadata()
	if err != nil {
		return nil, err
	}
	t, err := m.Color.target()
	if err != nil {
		return nil, err
	}
	if tc := m.Color.CICP.TransferCharacteristics; tc != cicpSRGB {
		return nil, UnsupportedError(fmt.Sprintf("transfer characteristics %d of the base image, which is the SDR rendition", tc))
	}
	t.metadata, t.bitDepth = md, 8
	g, err := m.checkGainMap()
	if err != nil {
		return nil, err
	}
	if g != nil {
		quality, goroutines := DefaultQuality, 0
		if o != nil {
			quality = min(max(o.GainMapQuality, av1.MinQuality), av1.MaxQuality)
			goroutines = o.MaxGoroutines
		}
		c := gainMapSequenceColor
		planes, alpha, err := ycbcr.FromImage(m.GainMap, ycbcr.Format{MatrixCoefficients: c.MatrixCoefficients, FullRange: c.FullRange})
		switch {
		case err != nil:
			return nil, convertError(err)
		case alpha != nil:
			return nil, UnsupportedError("gain map that is not opaque, which has no alpha image")
		}
		ce, err := av1.Encode(planes, &av1.Options{Quality: quality, Color: &c, MaxGoroutines: goroutines})
		if err != nil {
			return nil, convertError(err)
		}
		g.Image = item(ce)
		n := gainMapItemColor
		g.Image.Color = &n
	}
	e, err := encodeImage(m.Base, o, t)
	if err != nil {
		return nil, err
	}
	e.file.GainMap = g
	return e.file, nil
}

// checkGainMap checks the gain map of m, its metadata and the colour
// description of the alternate rendition as EncodeGainMap documents, and
// returns the 'tmap' item that EncodeGainMap writes for them, but for the
// gain map image, which it codes, or nil for an image without a gain map.
func (m *GainMapImage) checkGainMap() (*heif.GainMap, error) {
	switch {
	case m.GainMap == nil && m.Metadata == nil:
		return nil, nil
	case m.GainMap == nil:
		return nil, FormatError("gain map metadata without a gain map")
	case m.Metadata == nil:
		return nil, FormatError("gain map without metadata")
	}
	bb, gb := m.Base.Bounds(), m.GainMap.Bounds()
	if gb.Empty() {
		return nil, FormatError("empty gain map")
	}
	if err := gainmap.CheckDimensions(bb.Dx(), bb.Dy(), gb.Dx(), gb.Dy()); err != nil {
		return nil, convertError(err)
	}
	md := m.Metadata.internal()
	if err := md.Validate(); err != nil {
		return nil, convertError(err)
	}
	iso, err := gainmap.ToISO(&md)
	if err != nil {
		return nil, convertError(err)
	}
	// The rounding to fractions must not make the metadata invalid, for
	// example by making HDRCapacityMax equal HDRCapacityMin.
	if rounded := iso.Metadata(); rounded.Validate() != nil {
		return nil, convertError(rounded.Validate())
	}
	alt := &m.Alternate
	if err := (&heif.Metadata{ICCProfile: alt.ICCProfile}).Check(); err != nil {
		return nil, convertError(err)
	}
	mdcv, clli, err := alt.hdrMetadata()
	if err != nil {
		return nil, err
	}
	c := alt.CICP
	g := &heif.GainMap{
		Metadata:          gainmap.AppendISO(nil, &iso, m.Metadata.UseBaseColorSpace),
		Color:             &heif.NCLX{ColourPrimaries: c.ColorPrimaries, TransferCharacteristics: c.TransferCharacteristics, MatrixCoefficients: c.MatrixCoefficients, FullRange: c.FullRange},
		MasteringDisplay:  mdcv,
		ContentLightLevel: clli,
	}
	if len(alt.ICCProfile) != 0 {
		g.ICCProfile = alt.ICCProfile
	}
	return g, nil
}

// encodeImage converts m, which checkImage has checked, to Y′CbCr
// samples and its alpha image as t describes, codes both at the quality
// of o and lays out the items of the file.
func encodeImage(m image.Image, o *Options, t *target) (*encoded, error) {
	f := ycbcr.Format{MatrixCoefficients: t.sequence.MatrixCoefficients, FullRange: t.sequence.FullRange}
	depth := t.bitDepth
	if depth == 0 {
		depth = bitDepth(m)
	}
	co, ao := o.av1Options(t.sequence, false)
	var (
		ce, ae *av1.Encoded
		err    error
	)
	if depth == 10 {
		ce, ae, err = encode10(m, f, co, ao, false)
	} else {
		ce, ae, err = encode8(m, f, co, ao, false)
	}
	if err != nil {
		return nil, convertError(err)
	}
	e := &encoded{file: &heif.File{Primary: item(ce), Metadata: t.metadata}, color: ce}
	n := t.item
	e.file.Primary.Color = &n
	e.file.Primary.MasteringDisplay = t.masteringDisplay
	e.file.Primary.ContentLightLevel = t.lightLevel
	if ae != nil {
		a := item(ae)
		e.file.Alpha, e.alpha = &a, ae
	}
	return e, nil
}

// av1Options returns the options that the colour image, of the colour
// description c, and the alpha image are coded with, at the quality of
// the options o, which may be nil. The alpha image is monochrome, of the
// bit depth of the colour image and in the full range, which AVIF Section
// 4.1 requires and the AV1 encoder codes when it is given no colour
// description, and coded losslessly. It has no 'colr' property, which
// Section 4.1 says should be omitted, nor HDR metadata. sequence codes
// the frames as key frames of an image sequence.
func (o *Options) av1Options(c av1.Color, sequence bool) (co, ao *av1.Options) {
	quality, goroutines := DefaultQuality, 0
	if o != nil {
		quality = min(max(o.Quality, av1.MinQuality), av1.MaxQuality)
		goroutines = o.MaxGoroutines
	}
	co = &av1.Options{Quality: quality, Color: &c, MaxGoroutines: goroutines, ImageSequence: sequence}
	ao = &av1.Options{Quality: av1.MaxQuality, MaxGoroutines: goroutines, ImageSequence: sequence}
	return co, ao
}

// bitDepth returns the bit depth at which Encode codes m: 10 for the
// image types whose samples are 16 bits, *image.Gray16, *image.NRGBA64
// and *image.RGBA64, as image/png writes them at 16 bits, so that the
// precision that they carry beyond 8 bits is kept, and 8 for every other
// type.
func bitDepth(m image.Image) int {
	switch m.(type) {
	case *image.Gray16, *image.NRGBA64, *image.RGBA64:
		return 10
	}
	return 8
}

// encode8 converts m to 8-bit samples of the format f and codes its
// colour image with the options co and its alpha image, if it has one,
// with ao. color codes an image of a greyscale colour model in colour
// too, as grey: its luma with neutral chroma, the samples that the
// conversion gives a grey colour, whose E′PB and E′PR are 0.
func encode8(m image.Image, f ycbcr.Format, co, ao *av1.Options, color bool) (ce, ae *av1.Encoded, err error) {
	planes, alpha, err := ycbcr.FromImage(m, f)
	if err != nil {
		return nil, nil, err
	}
	if g, ok := planes.(*image.Gray); ok && color {
		planes = grayYCbCr(g)
	}
	if ce, err = av1.Encode(planes, co); err != nil {
		return nil, nil, err
	}
	if alpha != nil {
		if ae, err = av1.Encode(alpha, ao); err != nil {
			return nil, nil, err
		}
	}
	return ce, ae, nil
}

// encode10 converts m to 10-bit samples of the format f, each rounded
// once from the 16-bit colour values, and codes them as encode8 does.
func encode10(m image.Image, f ycbcr.Format, co, ao *av1.Options, color bool) (ce, ae *av1.Encoded, err error) {
	planes, alpha, err := ycbcr.ToPlanes(m, f, 10)
	if err != nil {
		return nil, nil, err
	}
	if planes.Monochrome && color {
		addNeutralChroma(planes)
	}
	if ce, err = av1.EncodePlanes(planes, co); err != nil {
		return nil, nil, err
	}
	if alpha != nil {
		if ae, err = av1.EncodePlanes(alpha, ao); err != nil {
			return nil, nil, err
		}
	}
	return ce, ae, nil
}

// item returns the AV1 image item of an encoded frame: its size, which
// is that of the frame, as AVIF Section 2.2.2 requires of 'ispe', and
// the 'av1C' property, whose fields are those of the sequence header
// (Section 2.2.1). The record carries no configuration OBUs, since
// Section 2.2.1 says that a sequence header should not be present in
// it; the item data holds the only one.
func item(e *av1.Encoded) heif.Image {
	s := e.Sequence
	return heif.Image{
		Width:  uint32(s.MaxFrameWidth),
		Height: uint32(s.MaxFrameHeight),
		Config: av1Config(s),
		Data:   e.Data,
	}
}

// grayYCbCr returns g as an *image.YCbCr with 4:2:0 subsampling and the
// size of g, at the origin: its samples as luma, and chroma of 128, which
// is 0 for E′PB and E′PR in the full range at 8 bits (ITU-T H.273,
// equations 37 and 38). The image starts at the origin, as
// ycbcr.FromImage places the images it converts, since image.NewYCbCr
// sizes the chroma of bounds that start at odd coordinates by the
// truncated halves of those coordinates, which leaves a frame of odd
// negative bounds without the chroma that its luma needs.
func grayYCbCr(g *image.Gray) *image.YCbCr {
	b := g.Bounds()
	m := image.NewYCbCr(image.Rect(0, 0, b.Dx(), b.Dy()), image.YCbCrSubsampleRatio420)
	for y := range b.Dy() {
		copy(m.Y[y*m.YStride:][:b.Dx()], g.Pix[g.PixOffset(b.Min.X, b.Min.Y+y):][:b.Dx()])
	}
	for i := range m.Cb {
		m.Cb[i], m.Cr[i] = 128, 128
	}
	return m
}

// addNeutralChroma makes the monochrome planes p 4:2:0 planes of the same
// luma and of chroma of 1 << (BitDepth − 1), which is 0 for E′PB and E′PR
// in the full range (ITU-T H.273, equations 37 and 38).
func addNeutralChroma(p *ycbcr.Planes) {
	cw, ch := (p.Width+1)/2, (p.Height+1)/2
	p.Cb, p.Cr, p.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
	for i := range p.Cb {
		p.Cb[i], p.Cr[i] = 1<<(p.BitDepth-1), 1<<(p.BitDepth-1)
	}
	p.Monochrome = false
}

// maxSequenceDimension is the largest width and height of the frames of
// an image sequence: AV1-ISOBMFF Section 2.2.4 requires the width and
// height of the sample entry to be those of the frames, and the
// VisualSampleEntry codes them in 16 bits (ISO/IEC 14496-12, Section
// 12.1.3).
const maxSequenceDimension = 1<<16 - 1

// sequenceTimescale is the timescale of the tracks that EncodeAll writes,
// so that their durations count milliseconds.
const sequenceTimescale = 1000

// EncodeAll writes the animation a to w as an AVIF image sequence (AVIF
// Section 3), as image/gif's EncodeAll does for GIF. A nil o encodes
// every frame at DefaultQuality, and otherwise o applies to every frame
// as it does to a still image in Encode, MaxGoroutines bounding the
// goroutines of the whole animation, whose frames are coded one after
// another.
//
// Each frame is a whole frame of the animation, of the size of the
// first, from 1x1 to 65535x65535 pixels, the largest that the sample
// entry of a track holds; the bounds of its image need not start at the
// origin. a.Config is ignored. Each frame is converted to Y′CbCr as
// Encode converts an image, and coded as an AV1 key frame with the
// encoder that Encode uses, every sample a sync sample (AV1-ISOBMFF
// Section 2.4) that holds the sequence header and the frame, so that
// every frame can be decoded on its own. No frame is predicted from
// another. The frames are coded in one colour form, since every sample of
// a track has the same sequence header, as AVIF Section 3 requires: as
// monochrome frames only when every frame's colour model is
// color.GrayModel or color.Gray16Model, and otherwise in colour, the grey
// frames among them with neutral chroma; and at 10 bits when any frame is
// an *image.Gray16, *image.NRGBA64 or *image.RGBA64, which Encode codes at
// 10 bits, so that none of them loses its precision, and otherwise at 8
// bits. DecodeAll returns every frame in the image type of that form, so
// that a frame of a colour sequence that was grey is returned in colour,
// and a frame of a 10-bit sequence that was 8-bit as a 10-bit image.
//
// An animation with a frame that is not opaque has an alpha sequence (AVIF
// Section 4.1), coded losslessly as the alpha image of Encode is, in
// which the opaque frames are opaque; the colour is coded straight, as
// Encode codes it. The first frame is also written as the primary image
// item of the file, with its alpha image, sharing their data with the
// first samples, as AVIF Section 6.3 expects of a sequence file, so that
// a reader of still images shows the first frame.
//
// Each Duration is rounded to the nearest millisecond and written in a
// timescale of 1000, as webp.EncodeAll rounds it, and DecodeAll returns
// it so rounded. a.LoopCount is written in the edit list of each track
// (ISO/IEC 14496-12, Section 8.6.6), as DecodeAll reads it back: 1 as an
// edit list played once, 0 as one repeated for a track of indefinite
// duration, and n as one repeated for n times its length.
//
// a.ICCProfile, a.Exif and a.XMP are written as Options describes them
// for Encode, the ICC profile in the sample entry of the colour track
// too, and o, whose metadata fields apply only to Encode, must leave them
// empty, as in webp.EncodeAll.
//
// The animation is checked before anything is written. A nil animation,
// one without frames, a frame with a nil image or of another size than
// the first, a first frame outside 1x1 to 65535x65535, a negative
// duration, one that rounds to 0 ms, as avifenc rejects a duration of 0,
// or one of more than 4294967295 ms, a negative loop count, a loop count
// whose track duration in milliseconds the 64 bits of a track header
// cannot hold, metadata set in o, and Exif without a byte-order mark all
// return a FormatError. More than 65536 frames, which DecodeAll does
// not decode, an ICC profile, Exif or XMP of more than 16 MiB, and frames
// too large for the memory the encoder needs to be counted in an int
// return an UnsupportedError. An error from w is returned as is.
//
// Every frame is coded before the file is written, so EncodeAll holds the
// coded frames, and the samples of the frame it is coding, in memory.
func EncodeAll(w io.Writer, a *Animation, o *Options) error {
	f, err := encodeAll(a, o)
	if err != nil {
		return err
	}
	return convertError(heif.Write(w, f))
}

// encodeAll checks a and o, codes the frames of a and lays out the file.
func encodeAll(a *Animation, o *Options) (*heif.File, error) {
	switch {
	case a == nil:
		return nil, FormatError("nil animation")
	case len(a.Frames) == 0:
		return nil, FormatError("animation without frames")
	case len(a.Frames) > heif.MaxSamples:
		return nil, UnsupportedError(fmt.Sprintf("animation of more than %d frames", heif.MaxSamples))
	case a.LoopCount < 0:
		return nil, FormatError(fmt.Sprintf("negative loop count %d", a.LoopCount))
	case o != nil && (len(o.ICCProfile) != 0 || len(o.Exif) != 0 || len(o.XMP) != 0):
		return nil, FormatError("metadata in the Options of EncodeAll, which writes that of the Animation")
	}
	md, err := checkMetadata(heif.Metadata{ICCProfile: a.ICCProfile, Exif: a.Exif, XMP: a.XMP})
	if err != nil {
		return nil, err
	}
	durations := make([]uint32, len(a.Frames))
	var total uint64
	mono, depth := true, 8
	var size image.Point
	for i, fr := range a.Frames {
		if fr.Image == nil {
			return nil, FormatError(fmt.Sprintf("frame %d: nil image", i))
		}
		if s := fr.Image.Bounds().Size(); i == 0 {
			size = s
			if s.X < 1 || s.Y < 1 || s.X > maxSequenceDimension || s.Y > maxSequenceDimension {
				return nil, FormatError(fmt.Sprintf("frame size %dx%d is outside 1x1 to %dx%d", s.X, s.Y, maxSequenceDimension, maxSequenceDimension))
			}
		} else if s != size {
			return nil, FormatError(fmt.Sprintf("frame %d of %dx%d, not the size of the first frame, %dx%d", i, s.X, s.Y, size.X, size.Y))
		}
		ms := fr.Duration.Round(time.Millisecond) / time.Millisecond
		switch {
		case fr.Duration < 0:
			return nil, FormatError(fmt.Sprintf("frame %d: negative duration %v", i, fr.Duration))
		case ms == 0:
			return nil, FormatError(fmt.Sprintf("frame %d: duration %v rounds to 0 ms", i, fr.Duration))
		case ms > math.MaxUint32:
			return nil, FormatError(fmt.Sprintf("frame %d: duration %v is more than %d ms", i, fr.Duration, uint32(math.MaxUint32)))
		}
		durations[i] = uint32(ms)
		total += uint64(ms)
		mono = mono && grayModel(fr.Image)
		depth = max(depth, bitDepth(fr.Image))
	}
	// The track header holds the duration of the repeated tracks, n
	// times theirs, in 64 bits, all ones meaning an indefinite duration.
	if n := uint64(a.LoopCount); n > 1 {
		if hi, lo := bits.Mul64(total, n); hi != 0 || lo == math.MaxUint64 {
			return nil, FormatError(fmt.Sprintf("loop count %d of an animation of %d ms, longer than a track header holds", a.LoopCount, total))
		}
	}
	if err := av1.CheckSize(size.X, size.Y); err != nil {
		return nil, convertError(err)
	}

	t := sdrTarget(md)
	format := ycbcr.Format{MatrixCoefficients: t.sequence.MatrixCoefficients, FullRange: t.sequence.FullRange}
	co, ao := o.av1Options(t.sequence, true)
	n := &t.item
	encode := encode8
	if depth == 10 {
		encode = encode10
	}
	seq := &heif.Sequence{LoopCount: a.LoopCount}
	// alphas holds the alpha sample of each frame, nil for an opaque
	// frame, and only the coded data of each frame is kept.
	alphas := make([][]byte, len(a.Frames))
	var alphaFrame *av1.Encoded
	for i, fr := range a.Frames {
		ce, ae, err := encode(fr.Image, format, co, ao, !mono)
		if err != nil {
			return nil, convertError(err)
		}
		if i == 0 {
			it := item(ce)
			seq.Color = heif.Track{Width: it.Width, Height: it.Height, Config: it.Config, Color: n, Timescale: sequenceTimescale}
		}
		seq.Color.Samples = append(seq.Color.Samples, heif.Sample{Data: ce.Data, Duration: durations[i], Sync: true})
		if ae != nil {
			alphas[i] = ae.Data
			alphaFrame = ae
		}
	}
	f := &heif.File{Primary: heif.Image{
		Width: seq.Color.Width, Height: seq.Color.Height, Config: seq.Color.Config, Color: n,
		Data: seq.Color.Samples[0].Data,
	}, Metadata: md, Sequence: seq}
	if alphaFrame == nil {
		return f, nil
	}
	var opaque []byte
	it := item(alphaFrame)
	seq.Alpha = &heif.Track{Width: it.Width, Height: it.Height, Config: it.Config, Timescale: sequenceTimescale}
	for i, data := range alphas {
		if data == nil {
			if opaque == nil {
				// Every opaque frame has the same alpha frame, which is
				// coded once.
				e, err := encodeOpaque(size, depth, ao)
				if err != nil {
					return nil, convertError(err)
				}
				opaque = e.Data
			}
			data = opaque
		}
		seq.Alpha.Samples = append(seq.Alpha.Samples, heif.Sample{Data: data, Duration: durations[i], Sync: true})
	}
	f.Alpha = &heif.Image{Width: it.Width, Height: it.Height, Config: it.Config, Data: seq.Alpha.Samples[0].Data}
	return f, nil
}

// grayModel reports whether m's colour model is greyscale, which Encode
// codes as a monochrome frame.
func grayModel(m image.Image) bool {
	model := m.ColorModel()
	return model == color.GrayModel || model == color.Gray16Model
}

// encodeOpaque codes the alpha frame of an opaque frame of the given
// size and bit depth, every sample the maximum, with the options ao.
func encodeOpaque(size image.Point, depth int, ao *av1.Options) (*av1.Encoded, error) {
	if depth == 8 {
		g := image.NewGray(image.Rectangle{Max: size})
		for i := range g.Pix {
			g.Pix[i] = 0xff
		}
		return av1.Encode(g, ao)
	}
	p := &ycbcr.Planes{
		Width: size.X, Height: size.Y, BitDepth: depth, Monochrome: true, SubsamplingX: true, SubsamplingY: true,
		Y: make([]uint16, size.X*size.Y), YStride: size.X,
	}
	for i := range p.Y {
		p.Y[i] = 1<<depth - 1
	}
	return av1.EncodePlanes(p, ao)
}
