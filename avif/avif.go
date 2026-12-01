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
}

// FormatError reports that Encode was given an image that AVIF cannot
// hold.
type FormatError string

func (e FormatError) Error() string { return "avif: invalid format: " + string(e) }

// UnsupportedError reports that Encode was given an image that the
// package does not encode, such as one too large for its memory to be
// counted.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "avif: unsupported feature: " + string(e) }

// The colour description that Encode writes, in the sequence header and
// in the 'colr' property of the colour image: the colour primaries of
// BT.709 (1) and the transfer characteristics of sRGB (13), which the
// colour values of an image.Image are taken to have, and the matrix
// coefficients of BT.601 (6) in the full range, by which image/color
// defines the samples of an *image.YCbCr (ITU-T H.273, Tables 2 to 4).
var (
	sequenceColor = av1.Color{ColorPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}
	itemColor     = heif.NCLX{ColourPrimaries: 1, TransferCharacteristics: 13, MatrixCoefficients: ycbcr.BT601, FullRange: true}
)

// Encode writes the image m to w in AVIF format. A nil o encodes at
// DefaultQuality.
//
// m may be from 1x1 to 65536x65536 pixels, and its bounds need not start
// at the origin; a nil image or one of any other size returns a
// FormatError before anything is written. An image too large for the
// memory the encoder needs to be counted in an int returns an
// UnsupportedError, which happens only where an int is 32 bits.
//
// The image is converted to 8-bit Y′CbCr with 4:2:0 chroma subsampling,
// by the BT.601 matrix in the full range, and coded as an AV1 intra
// frame; an image whose colour model is color.GrayModel or
// color.Gray16Model is coded as a monochrome frame of its luma. Its
// colour values are taken to be sRGB, which the file says in both the
// sequence header and a 'colr' property. An *image.YCbCr with 4:2:0
// subsampling whose bounds start at even coordinates is coded as it is,
// since image/color defines its samples by the same equations, and so is
// an *image.Gray.
//
// Alpha is kept exactly, rounded to 8 bits: an image that is not opaque
// gets an alpha auxiliary image (AVIF Section 4.1), coded losslessly
// whatever the quality, and an image whose alpha rounds to 255
// everywhere is written without one. The colour is coded straight; the colour of a
// premultiplied image, such as *image.RGBA, is divided by its alpha
// first, as color.NRGBA64Model does, and that of a fully transparent
// pixel becomes black.
//
// The file holds one still image and no metadata. An error from w is
// returned as is.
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

// encode checks m's size, converts it to Y′CbCr samples and its alpha
// image, codes both and lays out the items of the file.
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
	quality := DefaultQuality
	if o != nil {
		quality = min(max(o.Quality, av1.MinQuality), av1.MaxQuality)
	}

	planes, alpha, err := ycbcr.FromImage(m, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true})
	if err != nil {
		return nil, convertError(err)
	}
	c := sequenceColor
	ce, err := av1.Encode(planes, &av1.Options{Quality: quality, Color: &c})
	if err != nil {
		return nil, convertError(err)
	}
	e := &encoded{file: &heif.File{Primary: item(ce)}, color: ce}
	n := itemColor
	e.file.Primary.Color = &n
	if alpha != nil {
		// The alpha image is monochrome, of the bit depth of the colour
		// image and in the full range, which AVIF Section 4.1 requires
		// and av1.Encode codes when it is given no colour description.
		// It has no 'colr' property, which Section 4.1 says should be
		// omitted.
		ae, err := av1.Encode(alpha, &av1.Options{Quality: av1.MaxQuality})
		if err != nil {
			return nil, convertError(err)
		}
		a := item(ae)
		e.file.Alpha, e.alpha = &a, ae
	}
	return e, nil
}

// item returns the AV1 image item of an encoded frame: its size, which
// is that of the frame, as AVIF Section 2.2.2 requires of 'ispe', and
// the 'av1C' property, whose fields are those of the sequence header
// (Section 2.2.1). The record carries no configuration OBUs, since
// Section 2.2.1 says that a sequence header should not be present in
// it; the item data holds the only one.
func item(e *av1.Encoded) heif.Image {
	s, cc := e.Sequence, &e.Sequence.ColorConfig
	op := &s.OperatingPoints[0]
	return heif.Image{
		Width:  uint32(s.MaxFrameWidth),
		Height: uint32(s.MaxFrameHeight),
		Config: heif.AV1Config{
			SeqProfile:           s.Profile,
			SeqLevelIdx0:         op.SeqLevelIdx,
			SeqTier0:             op.SeqTier == 1,
			HighBitdepth:         cc.BitDepth > 8,
			TwelveBit:            cc.BitDepth == 12,
			Monochrome:           cc.MonoChrome,
			ChromaSubsamplingX:   cc.SubsamplingX,
			ChromaSubsamplingY:   cc.SubsamplingY,
			ChromaSamplePosition: cc.ChromaSamplePosition,
		},
		Data: e.Data,
	}
}

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as an error from the writer. The size and the
// colour description are checked before the internal packages see
// them, so only the size limits of ycbcr.FromImage and av1.CheckSize
// are expected to reach the caller this way.
func convertError(err error) error {
	var (
		af av1.FormatError
		au av1.UnsupportedError
		hf heif.FormatError
		hu heif.UnsupportedError
		yu ycbcr.UnsupportedError
	)
	switch {
	case errors.As(err, &af):
		return FormatError(af)
	case errors.As(err, &hf):
		return FormatError(hf)
	case errors.As(err, &au):
		return UnsupportedError(au)
	case errors.As(err, &hu):
		return UnsupportedError(hu)
	case errors.As(err, &yu):
		return UnsupportedError(yu)
	}
	return err
}
