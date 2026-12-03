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
	"io"

	"manael.org/x/image/internal/av1"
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
	// none, as in webp.Options. They are written as they are given and
	// not parsed, so a caller that rotates the pixels passes Exif and XMP
	// whose orientation it has reset, or none.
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

// metadata returns the metadata of o, checked against the forms and
// bounds that Options documents: Exif that does not start with a
// byte-order mark returns a FormatError, and an item of more than 16 MiB
// an UnsupportedError.
func (o *Options) metadata() (heif.Metadata, error) {
	if o == nil {
		return heif.Metadata{}, nil
	}
	md := heif.Metadata{ICCProfile: o.ICCProfile, Exif: o.Exif, XMP: o.XMP}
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

// encoded is what encode makes of an image: the file, and the AV1
// frames of its colour image and of its alpha image, which is nil for
// an opaque image.
type encoded struct {
	file         *heif.File
	color, alpha *av1.Encoded
}

// encode checks m's size and the metadata of o, converts m to Y′CbCr
// samples and its alpha image, codes both and lays out the items of the
// file.
func encode(m image.Image, o *Options) (*encoded, error) {
	if m == nil {
		return nil, FormatError("nil image")
	}
	b := m.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxDimension || b.Dy() > maxDimension {
		return nil, FormatError(fmt.Sprintf("image size %dx%d is outside 1x1 to %dx%d", b.Dx(), b.Dy(), maxDimension, maxDimension))
	}
	// The colour image and the alpha image are frames of the same
	// size, so one check covers both before anything is allocated.
	if err := av1.CheckSize(b.Dx(), b.Dy()); err != nil {
		return nil, convertError(err)
	}
	md, err := o.metadata()
	if err != nil {
		return nil, err
	}
	quality, goroutines := DefaultQuality, 0
	if o != nil {
		quality = min(max(o.Quality, av1.MinQuality), av1.MaxQuality)
		goroutines = o.MaxGoroutines
	}
	c, n := sequenceColor, itemColor
	if len(md.ICCProfile) != 0 {
		c, n = profileSequenceColor, profileItemColor
	}

	// The alpha image is monochrome, of the bit depth of the colour
	// image and in the full range, which AVIF Section 4.1 requires and
	// the AV1 encoder codes when it is given no colour description. It
	// has no 'colr' property, which Section 4.1 says should be omitted.
	co := &av1.Options{Quality: quality, Color: &c, MaxGoroutines: goroutines}
	ao := &av1.Options{Quality: av1.MaxQuality, MaxGoroutines: goroutines}
	var ce, ae *av1.Encoded
	if bitDepth(m) == 10 {
		ce, ae, err = encode10(m, co, ao)
	} else {
		ce, ae, err = encode8(m, co, ao)
	}
	if err != nil {
		return nil, convertError(err)
	}
	e := &encoded{file: &heif.File{Primary: item(ce), Metadata: md}, color: ce}
	e.file.Primary.Color = &n
	if ae != nil {
		a := item(ae)
		e.file.Alpha, e.alpha = &a, ae
	}
	return e, nil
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

// sampleFormat is the format of the samples that Encode codes: the BT.601
// matrix in the full range, which the colour description declares.
var sampleFormat = ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true}

// encode8 converts m to 8-bit samples and codes its colour image with
// the options co and its alpha image, if it has one, with ao.
func encode8(m image.Image, co, ao *av1.Options) (ce, ae *av1.Encoded, err error) {
	planes, alpha, err := ycbcr.FromImage(m, sampleFormat)
	if err != nil {
		return nil, nil, err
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

// encode10 converts m to 10-bit samples, each rounded once from the
// 16-bit colour values, and codes them as encode8 does.
func encode10(m image.Image, co, ao *av1.Options) (ce, ae *av1.Encoded, err error) {
	planes, alpha, err := ycbcr.ToPlanes(m, sampleFormat, 10)
	if err != nil {
		return nil, nil, err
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
