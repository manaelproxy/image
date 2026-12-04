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
	"bytes"
	"fmt"
	"image"
	"io"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// DefaultQuality is the quality Encode uses when it is given nil options,
// as in image/jpeg.
const DefaultQuality = jxl.DefaultQuality

// The limits of level 5 of JPEG XL on the size of an image (Sneyers et
// al. 2025, Section 2.4.6), the level that the encoder codes images to:
// 2^18 pixels on each side and 2^28 in all.
const (
	maxDimension = 1 << 18
	maxPixels    = 1 << 28
)

// The bounds of the JPEG files that RecompressJPEG reads.
const (
	// maxJPEGFileSize is the most bytes of a JPEG file that it reads, 1
	// GiB, 4 bytes for each pixel of an image of maxPixels pixels, about
	// four times what the photograph of the test corpus takes at quality
	// 100 without chroma subsampling.
	maxJPEGFileSize = 1 << 30
	// maxJPEGBlocks bounds the blocks of 8 × 8 coefficients of the
	// components of a JPEG file that jpegdata.Decode allocates. A file of
	// three components and at most maxPixels pixels has at most 3 ×
	// 2^22 blocks and those of the padding of its MCUs, at most 32
	// samples on each side, so that only a file of four components,
	// which RecompressJPEG rejects, takes more.
	maxJPEGBlocks = 1 << 24
)

// Options are the encoding parameters.
type Options struct {
	// Quality ranges from 1 to 100 inclusive, higher is better, as in
	// jpeg.Options. A value outside that range is clamped to it, so the
	// zero value means 1. It sets the quantisation of the lossy VarDCT
	// frame, as cjxl -q sets it, and is ignored when Lossless is set.
	Quality int

	// Lossless codes the image as a lossless Modular frame, from which
	// Decode returns its samples exactly, and ignores Quality.
	Lossless bool

	// ICCProfile, Exif and XMP are the metadata that Encode writes with
	// the image, which an image.Image cannot carry, each nil or empty for
	// none, as in webp.Options and avif.Options. They are written as they
	// are given and not parsed, so a caller that rotates the pixels
	// passes Exif and XMP whose orientation it has reset, or none.
	//
	// ICCProfile is an ICC profile, embedded in the codestream as the
	// colour encoding of the image (Sneyers et al. 2025, Section 4.1.3),
	// which describes the colour space of the samples in place of sRGB.
	// It is written only with Lossless, whose samples are coded as they
	// are: a lossy frame is coded in XYB, which needs the colour converted
	// from the profile's colour space, and the package has no colour
	// management system to convert it, so Encode returns an
	// UnsupportedError for a profile without Lossless. With a profile,
	// the image is coded as greyscale exactly when its colour model is
	// color.GrayModel or color.Gray16Model, so a caller gives a greyscale
	// profile with such an image and an RGB profile otherwise.
	//
	// Exif is the TIFF-structured Exif data, starting with its byte-order
	// mark, "II*\x00" or "MM\x00*", without the "Exif\x00\x00" identifier
	// that JPEG puts before it, as PNG's eXIf chunk holds it; it is
	// written in an 'Exif' box whose offset to the TIFF header is 0. XMP
	// is the serialized XMP packet in UTF-8, written in an 'xml ' box
	// (Section 2.4.1). Either puts the codestream in the container format.
	// The boxes are not compressed with Brotli.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// Exif byte-order marks, the first four bytes of TIFF-structured Exif
// data: "II" for little-endian or "MM" for big-endian, then the number 42
// as a uint16 in that byte order.
var (
	exifLittleEndian = []byte("II*\x00")
	exifBigEndian    = []byte("MM\x00*")
)

// boxes returns the metadata boxes of o, checked against the forms and
// bounds that Options documents: Exif that does not start with a
// byte-order mark returns a FormatError, an item of more than 16 MiB an
// UnsupportedError, and so does an ICC profile without Lossless.
func (o *Options) boxes() ([]jxlcontainer.Box, error) {
	if o == nil {
		return nil, nil
	}
	for _, md := range []struct {
		name string
		data []byte
	}{{"ICC profile", o.ICCProfile}, {"Exif", o.Exif}, {"XMP", o.XMP}} {
		if len(md.data) > maxMetadataSize {
			return nil, UnsupportedError(fmt.Sprintf("%s of %d bytes, more than 16 MiB", md.name, len(md.data)))
		}
	}
	if len(o.ICCProfile) != 0 && !o.Lossless {
		return nil, UnsupportedError("ICC profile with lossy coding, which converts the colour to XYB")
	}
	var boxes []jxlcontainer.Box
	if len(o.Exif) != 0 {
		// The 'Exif' box holds a 4-byte offset to the TIFF header before
		// the Exif, as libjxl's encoder writes it (JxlEncoderAddBox in
		// lib/jxl/encode.cc). A caller that passes JPEG's form, with the
		// "Exif\x00\x00" identifier, gets an error rather than a file
		// whose offset points at the identifier.
		if !bytes.HasPrefix(o.Exif, exifLittleEndian) && !bytes.HasPrefix(o.Exif, exifBigEndian) {
			return nil, FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")
		}
		data := append(make([]byte, 4, 4+len(o.Exif)), o.Exif...)
		boxes = append(boxes, jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: data})
	}
	if len(o.XMP) != 0 {
		boxes = append(boxes, jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: o.XMP})
	}
	return boxes, nil
}

// Encode writes the image m to w in JPEG XL format. A nil o encodes
// lossily at DefaultQuality.
//
// m may be from 1x1 to 262144x262144 pixels and hold at most 2^28, the
// size that level 5 of JPEG XL allows, and its bounds need not start at
// the origin. A nil image or one of no pixels returns a FormatError, and
// a larger one an UnsupportedError, before anything is written.
//
// The image is coded as a lossy XYB VarDCT frame at the quality of o, or
// as a lossless Modular frame when o sets Lossless, as the package
// documentation describes. Its colour values are taken to be sRGB, which
// the image header says, or to be in the colour space of the ICC profile
// of o, which the codestream then embeds. It is coded as greyscale when
// every pixel is grey, or, with an ICC profile, when its colour model is
// greyscale; with an alpha channel only when a pixel is not opaque; and
// in 8 bits per sample unless a sample needs 16. Alpha is kept exactly
// at every quality.
//
// The metadata of o is checked before anything is written, too: Exif
// that does not start with a byte-order mark returns a FormatError, an
// ICC profile, Exif or XMP of more than 16 MiB an UnsupportedError, and
// so does an ICC profile without Lossless.
//
// The file is the bare codestream, unless o holds Exif or XMP or the
// codestream needs level 10, as a Modular channel of more than 12 bits
// does: those of a lossless image of 16 bits per sample, and the alpha of
// a lossy one. It is then a container with the codestream in a 'jxlc' box, its
// level in a 'jxll' box if it is 10, and the metadata boxes before the
// codestream. An error from w is returned as is.
func Encode(w io.Writer, m image.Image, o *Options) error {
	if m == nil {
		return FormatError("nil image")
	}
	b := m.Bounds()
	if b.Empty() {
		return FormatError("image of no pixels")
	}
	if wd, ht := uint64(b.Dx()), uint64(b.Dy()); wd > maxDimension || ht > maxDimension || wd*ht > maxPixels {
		return UnsupportedError(fmt.Sprintf("image size %dx%d beyond the size that level 5 allows", wd, ht))
	}
	boxes, err := o.boxes()
	if err != nil {
		return err
	}
	var (
		codestream []byte
		level      int
	)
	switch {
	case o != nil && o.Lossless:
		codestream, level, err = jxl.EncodeImageCodestream(m, o.ICCProfile, nil)
	default:
		quality := DefaultQuality
		if o != nil {
			quality = o.Quality
		}
		codestream, level, err = jxl.EncodeLossyImageCodestream(m, &jxl.LossyOptions{Quality: quality})
	}
	if err != nil {
		return convertError(err)
	}
	if level == 5 && len(boxes) == 0 {
		_, err := w.Write(codestream)
		return err
	}
	if level == 5 {
		// A file of level 5 declares no level, as cjxl writes it.
		level = 0
	}
	return convertError(jxlcontainer.Write(w, codestream, &jxlcontainer.WriteOptions{Level: level, Boxes: boxes}))
}

// RecompressJPEG reads a JPEG file from r and writes to w a JPEG XL file
// that holds it losslessly, from which a decoder such as djxl writes the
// JPEG file again byte for byte, and which Decode decodes. Unlike
// Encode, it does not decode the pixels: it codes the quantised DCT
// coefficients of the JPEG file as one VarDCT frame, in the colour space
// and the chroma subsampling of the file, and keeps the rest of the file
// in a 'jbrd' box, as the package documentation describes. The ICC
// profile of the JPEG file is the colour encoding of the image, its
// first Exif and XMP are written in 'Exif' and 'xml ' boxes, which
// DecodeAll returns, and the orientation of the Exif is that of the
// image.
//
// It reads a JPEG file of at most 1 GiB, of an image of at most 2^28
// pixels, and returns an UnsupportedError for a larger file or image
// before it allocates the coefficients. A file that is not a JPEG file
// returns a FormatError, one that ends early io.ErrUnexpectedEOF, and one
// that it does not recompress, which the package documentation lists, an
// UnsupportedError. Nothing is written to w before the file is known to
// recompress. An error from r or w is returned as is.
func RecompressJPEG(w io.Writer, r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, maxJPEGFileSize+1))
	if err != nil {
		return err
	}
	return recompressJPEG(w, data, maxJPEGBlocks)
}

// recompressJPEG recompresses the JPEG file data, of a frame of at most
// maxBlocks blocks of 8 × 8 coefficients, as RecompressJPEG does.
func recompressJPEG(w io.Writer, data []byte, maxBlocks int) error {
	if len(data) > maxJPEGFileSize {
		return UnsupportedError("JPEG file of more than 1 GiB")
	}
	// The size is checked before jpegdata.Decode allocates the
	// coefficients; the errors of a file that FrameSize cannot read are
	// those of Decode.
	if wd, ht, err := jpegdata.FrameSize(data); err == nil && uint64(wd)*uint64(ht) > maxPixels {
		return UnsupportedError(fmt.Sprintf("JPEG image of %dx%d pixels, more than 2^28", wd, ht))
	}
	j, err := jpegdata.Decode(data, maxBlocks)
	if err != nil {
		return convertError(err)
	}
	return convertError(jxl.RecompressJPEG(w, j))
}
