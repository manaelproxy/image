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
	"math"
	"time"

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
// documentation describes. Repeated content is stored once in a
// reference-only frame and drawn back; an image with none is the single
// frame. Its colour values are taken to be sRGB, which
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
	return writeFile(w, codestream, level, boxes)
}

// writeFile writes to w the codestream of the given level, 5 or 10, with
// the metadata boxes: the bare codestream for level 5 without boxes, and
// otherwise a container with the codestream in a 'jxlc' box, its level in
// a 'jxll' box if it is 10, and the boxes before the codestream.
func writeFile(w io.Writer, codestream []byte, level int, boxes []jxlcontainer.Box) error {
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

// maxEncodedFrames is the most frames that EncodeAll writes, the most
// that DecodeAll decodes.
const maxEncodedFrames = 65536

// EncodeAll writes the animation a to w in JPEG XL format, as image/gif's
// EncodeAll does for GIF. A nil o encodes every frame lossily at
// DefaultQuality, and otherwise o applies to every frame as it does to a
// still image in Encode.
//
// Each Frame holds an image of the whole animation, of the size of the
// first frame, from 1x1 to 262144x262144 pixels and at most 2^28, the
// size that level 5 allows; the bounds of its image need not start at
// the origin. a.Config is ignored. The first frame is coded over the
// whole image, and each frame after it over the bounding rectangle of the
// pixels whose colour or alpha, as they are coded, differs from the frame
// before it, or over the pixel at the top left when none does, replacing
// that region of the canvas that the frame before leaves (Sneyers et al.
// 2025, Section 3.2.4), with the encoders of Encode. The region is the
// only choice that EncodeAll makes about the frames, and a fixed rule,
// for the reason PATENTS.md gives: it is never chosen by the size that a
// frame codes to, no frame is coded whole in its place, and no frame
// refers to anything but the canvas before it or draws a patch. A
// lossless animation decodes to the same samples as if every frame were
// coded whole, and
// the pixels of a lossy frame outside its region are those of the frames
// before it, as DecodeAll returns them.
//
// The image header holds one colour form for every frame, chosen as
// Encode chooses that of one image: greyscale only when every pixel of
// every frame is grey, or, with an ICC profile, when every frame's colour
// model is color.GrayModel or color.Gray16Model; an alpha channel when
// any pixel of any frame is not opaque; 16 bits when any sample of any
// frame needs them; and an alpha channel associated with the colour only
// when every frame's colour is multiplied by alpha, as that of an
// *image.RGBA is. When a frame has colour that is not, as an
// *image.NRGBA has, the colour of the others is divided by alpha, as
// color.NRGBA64Model divides it, which can make it need 16 bits.
// DecodeAll returns every frame in the image type of that form, so that a
// frame of a colour animation that was grey is returned in colour, and a
// frame of a 16-bit animation that was 8-bit as a 16-bit image.
//
// With Options.Lossless, each frame is coded as a lossless Modular frame,
// as Encode codes an image but without a reversible colour transform, for
// the reason PATENTS.md gives, so that its files are larger than those
// of Encode would be for the same images; DecodeAll returns the samples of
// each frame exactly. Otherwise each is coded as a lossy XYB VarDCT frame
// at Options.Quality, with its alpha coded losslessly.
//
// The animation header has 1000 ticks per second (Section 3.1.3), and
// each Duration is rounded to the nearest millisecond and written in
// ticks, as webp.EncodeAll and avif.EncodeAll round theirs, and DecodeAll
// returns it so rounded. a.LoopCount is written as the loop count of the
// header, 0 meaning without end.
//
// a.ICCProfile, a.Exif and a.XMP are written as Options describes them
// for Encode, the ICC profile only with Options.Lossless, and o, whose
// metadata fields apply only to Encode, must leave them empty, as in
// webp.EncodeAll and avif.EncodeAll.
//
// The animation is checked before anything is written. A nil animation,
// one without frames, a frame with a nil image or of another size than
// the first, a first frame of no pixels, a negative duration, one that
// rounds to 0 ms, which would make the frame a layer of the next rather
// than a frame that is shown, or one of more than 4294967295 ms, a loop
// count outside 0 to 4294967295, metadata set in o, and Exif without a
// byte-order mark all return a FormatError. More than 65536 frames,
// which DecodeAll does not decode, a first frame larger than level 5
// allows, an ICC profile, Exif or XMP of more than 16 MiB, and an ICC
// profile without Options.Lossless return an UnsupportedError. An error
// from w is returned as is.
//
// The file is the bare codestream, or a container as Encode writes one
// when the animation holds Exif or XMP or needs level 10. Every frame is
// coded before the file is written, so EncodeAll holds the codestream of
// the whole animation in memory, besides the samples of the frame it is
// coding and of the frame before it, and it reads each frame twice: once
// to choose the colour form, and once to code it.
func EncodeAll(w io.Writer, a *Animation, o *Options) error {
	switch {
	case a == nil:
		return FormatError("nil animation")
	case len(a.Frames) == 0:
		return FormatError("animation without frames")
	case len(a.Frames) > maxEncodedFrames:
		return UnsupportedError(fmt.Sprintf("animation of more than %d frames", maxEncodedFrames))
	case a.LoopCount < 0 || uint64(a.LoopCount) > math.MaxUint32:
		return FormatError(fmt.Sprintf("loop count %d outside 0 to %d", a.LoopCount, uint32(math.MaxUint32)))
	case o != nil && (len(o.ICCProfile) != 0 || len(o.Exif) != 0 || len(o.XMP) != 0):
		return FormatError("metadata in the Options of EncodeAll, which writes that of the Animation")
	}
	md := &Options{ICCProfile: a.ICCProfile, Exif: a.Exif, XMP: a.XMP, Lossless: o != nil && o.Lossless}
	boxes, err := md.boxes()
	if err != nil {
		return err
	}
	frames := make([]image.Image, len(a.Frames))
	durations := make([]uint32, len(a.Frames))
	var size image.Point
	for i, fr := range a.Frames {
		if fr.Image == nil {
			return FormatError(fmt.Sprintf("frame %d: nil image", i))
		}
		switch s := fr.Image.Bounds().Size(); {
		case i == 0:
			size = s
			if s.X <= 0 || s.Y <= 0 {
				return FormatError("frame 0 of no pixels")
			}
			if wd, ht := uint64(s.X), uint64(s.Y); wd > maxDimension || ht > maxDimension || wd*ht > maxPixels {
				return UnsupportedError(fmt.Sprintf("frame size %dx%d beyond the size that level 5 allows", wd, ht))
			}
		case s != size:
			return FormatError(fmt.Sprintf("frame %d of %dx%d, not the size of the first frame, %dx%d", i, s.X, s.Y, size.X, size.Y))
		}
		ms := fr.Duration.Round(time.Millisecond) / time.Millisecond
		switch {
		case fr.Duration < 0:
			return FormatError(fmt.Sprintf("frame %d: negative duration %v", i, fr.Duration))
		case ms == 0:
			return FormatError(fmt.Sprintf("frame %d: duration %v rounds to 0 ms", i, fr.Duration))
		case ms > math.MaxUint32:
			return FormatError(fmt.Sprintf("frame %d: duration %v is more than %d ms", i, fr.Duration, uint32(math.MaxUint32)))
		}
		frames[i], durations[i] = fr.Image, uint32(ms)
	}
	opts := &jxl.AnimationOptions{Lossless: md.Lossless, Quality: DefaultQuality, NumLoops: uint32(a.LoopCount), ICC: a.ICCProfile}
	if o != nil {
		opts.Quality = o.Quality
	}
	codestream, level, err := jxl.EncodeAnimationCodestream(frames, durations, opts)
	if err != nil {
		return convertError(err)
	}
	return writeFile(w, codestream, level, boxes)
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

// EncodeGainMap writes the still image m to w as a JPEG XL file with a
// gain map: the base image, which every JPEG XL decoder shows, and a
// 'jhgm' box holding the gain map, as JxlGainMapWriteBundle in libjxl's
// lib/extras/gain_map.cc writes that bundle. A nil o encodes the base
// image lossily at DefaultQuality.
//
// The base image is coded as Encode codes an image, at Options.Quality
// or losslessly when Options.Lossless is set, and its Exif and XMP are
// those of m, written as Encode writes them. The ICC profile, Exif and
// XMP of o must be empty, since m carries them. The tone mapping of the
// base image stays the default Encode writes, an intensity target of 255.
// A lossy base is converted to XYB as sRGB, so its colour encoding must
// be the sRGB one Encode writes, in BT.709 primaries, or the greyscale
// encoding Encode writes for a grey image, which stands for those
// primaries. A lossless base may name other primaries: the colour
// encoding of m.Color then replaces the one Encode writes, when the
// header writer can write it and it matches the channels of the image.
//
// The gain map is coded by the lossless path of the still-image encoder,
// so Decode returns its samples exactly, as one naked codestream of level
// 5. A single-channel gain map is greyscale and a multi-channel one is
// RGB, except that an image whose red, green and blue are equal in every
// pixel is greyscale, as that encoder codes it. The codestream uses the
// tools that encoder already uses, patches included, and no others. It is
// not lossy: the recovery values are a small 8-bit image. There is no
// gain map on an animation.
//
// The bundle is version 0, the metadata that internal/gainmap serializes,
// the colour encoding of Alternate when the header writer can write it,
// AlternateICC compressed with the ICC writer of internal/jxl when it is
// set, and the naked codestream. The box is not Brotli-compressed. The
// backward direction, which would make the base image the HDR rendition,
// is never written. EncodeGainMap writes Alternate as it is given;
// GenerateGainMap sets it to the primaries of the base image and the PQ
// transfer function.
//
// A GainMapImage whose GainMap is nil is written as Encode would write
// its base image, without a gain map, which DecodeGainMap reads as such;
// its Metadata must be nil too. Alternate is then ignored, and so is
// GainMapError always.
//
// EncodeGainMap checks m before anything is written, and returns:
//
//   - a FormatError for a nil m, a nil or empty base image, a gain map
//     without metadata or metadata without a gain map, an empty gain map
//     or one of another aspect ratio than the base image, metadata that
//     breaks the constraints of Ultra HDR v1.1, "HDR Gain map metadata",
//     or whose values the fractions of the metadata cannot hold or round
//     to values that break them, and Exif that does not start with a
//     byte-order mark, or metadata set in o;
//   - an UnsupportedError for a base image whose transfer function is not
//     sRGB, for a lossy base that is not in BT.709 primaries, for tone
//     mapping other than the default, for a colour encoding of the base
//     image that does not match its channels, for metadata whose
//     alternate headroom is not greater than the base one, which is how
//     an HDR base is asked for, and for the backward direction if the
//     metadata that would be written carried it, for a gain map with an
//     alpha channel, for a gain map larger than the base image or whose
//     codestream level 5 does not hold, for an alternate colour encoding
//     that cannot be written when the metadata does not say to use the
//     colour space of the base image, for an ICC profile, Exif or XMP of
//     more than 16 MiB, and for a base image or a gain map too large for
//     an int to count the bytes of.
//
// An error from w is returned as is.
func EncodeGainMap(w io.Writer, m *GainMapImage, o *Options) error {
	cs, level, boxes, err := encodeGainMap(m, o)
	if err != nil {
		return err
	}
	return writeFile(w, cs, level, boxes)
}
