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
	"errors"
	"image"
	"image/color"
	"io"
	"reflect"
	"slices"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// The "avif" format is registered with the 'ftyp' box of a file whose
// major_brand is 'avif' (AVIF Section 6.2), which is how libavif and
// Encode write a still image. A file that lists the brand only among its
// compatible_brands is read by Decode, but not recognised by
// image.Decode.
func init() {
	image.RegisterFormat("avif", "????ftypavif", Decode, DecodeConfig)
}

// Decode reads an AVIF image from r and returns it as an image.Image,
// whose bounds start at the origin. The type of the image is described
// in the package documentation.
//
// Decode reads r to its end. A file cut short returns
// io.ErrUnexpectedEOF, a malformed file a FormatError, and a file that
// uses a feature outside the package's scope, an image sequence among
// them, an UnsupportedError. An error from r is returned as is.
func Decode(r io.Reader) (image.Image, error) {
	f, err := read(r, heif.WithData)
	if err != nil {
		return nil, err
	}
	return decode(f)
}

// decode decodes the image of a file that read has read.
func decode(f *file) (image.Image, error) {
	p, err := f.color.Decode()
	if err != nil {
		return nil, convertError(err)
	}
	var a *ycbcr.Planes
	if f.alpha != nil {
		if a, err = f.alpha.Decode(); err != nil {
			return nil, convertError(err)
		}
	}
	m, err := ycbcr.ToImage(p, f.description, a, f.premultiplied)
	if err != nil {
		return nil, convertError(err)
	}
	return f.placement.apply(m), nil
}

// DecodeConfig returns the colour model and dimensions of an AVIF image
// without decoding it. The colour model and dimensions are those of the
// image that Decode returns, after its transformative properties;
// DecodeFrameConfig returns those of the frame that Decode decodes.
//
// DecodeConfig reads r to its end, as Decode does, and parses the
// container and the headers of the AV1 data, but decodes no tile, so it
// allocates in proportion to the file and not to the image. It returns
// the errors that Decode returns for them, and those that Decode returns
// for a colour description or a format that the package does not
// convert.
func DecodeConfig(r io.Reader) (image.Config, error) {
	f, err := read(r, heif.WithData)
	if err != nil {
		return image.Config{}, err
	}
	return f.config(), nil
}

// DecodeFrameConfig returns the colour model and dimensions of the
// coded frame of an AVIF image, before its transformative properties,
// without decoding it. Decode decodes and converts the whole frame
// before it crops, rotates or mirrors it, so the time and memory that
// Decode takes follow this size, not the size that DecodeConfig
// reports, which a clean aperture can make far smaller than the frame.
// A caller that decodes untrusted input checks this size against its
// budget, as the example shows.
//
// DecodeFrameConfig reads r to its end and returns the errors that
// DecodeConfig returns, for the same files. The colour model is that of
// the image that Decode returns.
func DecodeFrameConfig(r io.Reader) (image.Config, error) {
	f, err := read(r, heif.WithData)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: f.model, Width: f.color.Header.UpscaledWidth, Height: f.color.Header.FrameHeight}, nil
}

// DecodeAll reads an AVIF file from r and returns it as an Animation of
// one frame, the image that Decode returns, with the ICC profile, Exif
// and XMP metadata of the primary item, which Decode skips.
//
// The ICC profile is that of the 'colr' property of colour_type 'prof' or
// 'rICC'. The Exif and XMP are the data of the metadata items that a
// 'cdsc' reference links to the primary item: an 'Exif' item, from the
// TIFF header that its exif_tiff_header_offset locates, returned whatever
// the bytes there are, and a 'mime' item of content type
// application/rdf+xml. Of several items of a kind, the first in the order
// of the 'iinf' box is returned and the others are not read.
//
// DecodeAll returns the errors that Decode returns, and checks the
// metadata besides, so that it may fail on a file that Decode reads. Each
// item is checked against a bound of 16 MiB before anything is allocated
// for it, and one larger returns an UnsupportedError, as do a protected
// metadata item and XMP with a content encoding, which DecodeAll does not
// undo. An exif_tiff_header_offset past the end of its item returns a
// FormatError.
func DecodeAll(r io.Reader) (*Animation, error) {
	f, err := read(r, heif.WithMetadata)
	if err != nil {
		return nil, err
	}
	m, err := decode(f)
	if err != nil {
		return nil, err
	}
	// The metadata is copied out of the file, which DecodeAll does not
	// keep, so that it does not hold the whole file in memory.
	return &Animation{
		Config:     f.config(),
		Frames:     []Frame{{Image: m}},
		ICCProfile: bytes.Clone(f.metadata.ICCProfile),
		Exif:       bytes.Clone(f.metadata.Exif),
		XMP:        bytes.Clone(f.metadata.XMP),
	}, nil
}

// file is what read makes of an AVIF file: the parsed AV1 data of its
// colour image and of its alpha image, nil when it has none, the colour
// description that applies, whether the colour is premultiplied by
// alpha, the placement of the decoded frame in the image that Decode
// returns, that image's colour model and size, and the metadata when read
// is told to read it.
type file struct {
	color, alpha  *av1.Image
	description   ycbcr.Description
	premultiplied bool
	placement     placement
	model         color.Model
	width, height int
	metadata      heif.Metadata
}

// config returns the colour model and size of the image that Decode
// returns.
func (f *file) config() image.Config {
	return image.Config{ColorModel: f.model, Width: f.width, Height: f.height}
}

// read reads the container from r, as much of it as d says, and parses
// the headers of the AV1 data of its items, checking everything that
// Decode checks before it decodes a tile.
func read(r io.Reader, d heif.Detail) (*file, error) {
	h, err := heif.Read(r, d)
	if err != nil {
		return nil, convertError(err)
	}
	f := &file{premultiplied: h.Premultiplied, metadata: h.Metadata}
	if f.color, err = parseItem(&h.Primary); err != nil {
		return nil, err
	}
	cc := &f.color.Sequence.ColorConfig
	if h.Alpha != nil {
		if f.alpha, err = parseItem(h.Alpha); err != nil {
			return nil, err
		}
		// AVIF Section 4.1 requires the alpha image to be monochrome, in
		// the full range and of the bit depth of the colour image.
		// heif.Read checks that its 'av1C' is monochrome and of that bit
		// depth and that its 'ispe' is the colour image's size, and
		// parseItem that the sequence header matches 'av1C' and the
		// frame 'ispe', so only the range is left to check.
		if !f.alpha.Sequence.ColorConfig.ColorRange {
			return nil, FormatError("alpha image in the limited range")
		}
		// The alpha image is transformed as the colour image is, so
		// that each alpha sample stays with its pixel. libavif
		// associates the colour image's transformative properties with
		// the alpha image too; an alpha image with others would be
		// placed differently from its colour image.
		if t := h.Alpha.Transforms; len(t) > 0 && !slices.Equal(t, h.Primary.Transforms) {
			return nil, UnsupportedError("alpha image with transformative properties other than the primary item's")
		}
	}
	var colr *ycbcr.Description
	if n := h.Primary.Color; n != nil {
		colr = &ycbcr.Description{
			ColourPrimaries:         n.ColourPrimaries,
			TransferCharacteristics: n.TransferCharacteristics,
			MatrixCoefficients:      n.MatrixCoefficients,
			FullRange:               n.FullRange,
		}
	}
	f.description = ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	if f.placement, err = place(f.color.Header.UpscaledWidth, f.color.Header.FrameHeight, h.Primary.Transforms, h.Uncropped); err != nil {
		return nil, err
	}
	f.width, f.height = f.placement.width, f.placement.height
	if f.model, err = ycbcr.ColorModel(format(f.color), f.description, format(f.alpha), f.premultiplied); err != nil {
		return nil, convertError(err)
	}
	return f, nil
}

// parseItem parses the AV1 data of the image item m and checks it
// against the item's properties.
func parseItem(m *heif.Image) (*av1.Image, error) {
	img, err := av1.ParseImage(m.Data)
	if err != nil {
		// The item data is complete, as heif.Read has read its extents,
		// so an OBU that does not fit in it is malformed rather than cut
		// short.
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, FormatError("OBU past the end of the AV1 image item data")
		}
		return nil, convertError(err)
	}
	// AVIF Section 2.2.1 requires the fields of 'av1C' to match the
	// sequence header in the item data, and Section 2.2.2 the size in
	// 'ispe' to be UpscaledWidth × FrameHeight of the frame.
	want := av1Config(img.Sequence)
	got := m.Config
	got.InitialPresentationDelayPresent, got.InitialPresentationDelayMinusOne, got.ConfigOBUs = false, 0, nil
	if !reflect.DeepEqual(got, want) {
		return nil, FormatError("'av1C' property that does not match the sequence header")
	}
	if uint64(m.Width) != uint64(img.Header.UpscaledWidth) || uint64(m.Height) != uint64(img.Header.FrameHeight) {
		return nil, FormatError("'ispe' property that does not match the size of the frame")
	}
	return img, nil
}

// format returns planes of the size, bit depth and layout of the frame
// of m, without samples, as ycbcr.ColorModel reads them, or nil for a
// nil m.
func format(m *av1.Image) *ycbcr.Planes {
	if m == nil {
		return nil
	}
	cc := &m.Sequence.ColorConfig
	return &ycbcr.Planes{
		Width: m.Header.UpscaledWidth, Height: m.Header.FrameHeight, BitDepth: cc.BitDepth,
		Monochrome: cc.MonoChrome, SubsamplingX: cc.SubsamplingX, SubsamplingY: cc.SubsamplingY,
	}
}
