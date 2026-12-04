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

package png

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"math"
	"strconv"
	"unicode/utf8"
)

// CompressionLevel is the compression level of the image data and of an
// ICC profile, as image/png's CompressionLevel is, of which it is an
// alias, so that the constants of either package can be given.
type CompressionLevel = stdpng.CompressionLevel

// The compression levels of image/png.
const (
	DefaultCompression = stdpng.DefaultCompression
	NoCompression      = stdpng.NoCompression
	BestSpeed          = stdpng.BestSpeed
	BestCompression    = stdpng.BestCompression
)

// Options are the encoding parameters of Encode, EncodeHDR and EncodeAll.
type Options struct {
	// CompressionLevel is the compression level of the image data, as
	// image/png's Encoder sets it, of the default image and of every
	// frame for EncodeAll, and of the ICC profile of an iCCP chunk. The
	// zero value is DefaultCompression.
	CompressionLevel CompressionLevel
	// ReduceFrames has EncodeAll write each frame over only the part of
	// its region that it changes, rather than over the whole region it is
	// given, so that an animation of frames that each cover the output
	// buffer is written with smaller frames where its pixels stay the
	// same. Each frame keeps its image, delay, blending and disposal, and
	// is reduced to the bounding rectangle of the pixels whose displayed
	// colour differs from the output buffer before the frame, together
	// with, for DisposalBackground, those that its disposal clears from a
	// colour other than transparent black, so that Canvases assembles the
	// same canvases from the datastream as without it. A frame that
	// changes no pixel is written as one pixel at the top left of its
	// region, since APNG has no empty frame. A first frame that is the
	// default image keeps its region, which Section 11.3.6.2 requires to
	// be the whole output buffer. Encode and EncodeHDR ignore it.
	ReduceFrames bool
}

// level returns the compression level of o, which may be nil.
func (o *Options) level() CompressionLevel {
	if o == nil {
		return DefaultCompression
	}
	return o.CompressionLevel
}

// maxChunkData is the most image data EncodeAll puts in one IDAT or fdAT
// chunk. Section 12.8 lets an encoder divide the image data into chunks
// however it wishes; this is far below the limit of Section 5.3, so that a
// decoder that reads a whole chunk at a time needs no more.
const maxChunkData = 1 << 20

// maxWidth is the widest image that EncodeHDR and EncodeAll write, in any
// format: image/png counts the bits of a row in an int, at up to 64 bits
// per pixel for 16-bit truecolour with alpha, and EncodeAll counts the
// bytes of a row of up to 8 bytes per pixel. Where an int is 64 bits it is
// beyond the widest PNG image, and where it is 32 bits it is 2^25-1.
const maxWidth = (math.MaxInt - 7) / 64

// Encode writes the image m to w in PNG format, as image/png's Encoder
// does at o.CompressionLevel, and returns its errors as Decode does. A nil
// o uses the default compression level. It writes no colour chunk and no
// metadata; EncodeHDR writes them.
func Encode(w io.Writer, m image.Image, o *Options) error {
	enc := stdpng.Encoder{CompressionLevel: o.level()}
	return stdError(enc.Encode(w, m))
}

// srgbGamma and srgbChromaticities are the gAMA and cHRM values that PNG
// Third Edition, Section 11.3.2.5, Table 17, allows alongside an sRGB
// chunk.
const srgbGamma = 45455

var srgbChromaticities = Chromaticities{
	WhitePoint: [2]uint32{31270, 32900},
	Red:        [2]uint32{64000, 33000},
	Green:      [2]uint32{30000, 60000},
	Blue:       [2]uint32{15000, 6000},
}

// errHeader reports that image/png did not start its datastream with the
// signature and an IHDR chunk, after which EncodeHDR puts the colour
// chunks.
var errHeader = errors.New("png: image/png did not write the PNG signature and IHDR chunk first")

// EncodeHDR writes the image m to w as a PNG datastream with its colour
// chunks, PNG Third Edition, Section 11.3.2, so that DecodeHDR returns the
// same colour chunks and the samples that Decode returns for what Encode
// writes of m.Pixels. A nil o uses the default compression level, and
// o.ReduceFrames is ignored.
//
// The image data is Encode's, at o.CompressionLevel: m.Pixels is written
// in the colour type and at the bit depth that Encode chooses for it,
// with its alpha, and its filtering and compression are the standard
// library's. EncodeHDR adds the colour chunks of m.Color between
// the IHDR chunk and the PLTE or IDAT chunk, as Section 5.6, Table 7,
// requires, in the order cICP, mDCV, cLLI, iCCP, sRGB, gAMA, cHRM, and
// writes each as it is given: it converts no sample and chooses no colour
// chunk, so an HDRImage that DecodeHDR returns is written again with the
// colour chunks it was read with. The ICC profile is compressed with zlib at
// o.CompressionLevel; it is not read, so that its colour space is RGB for
// a colour image and greyscale for a greyscale one, as Section 11.3.2.3
// requires, is for the caller to ensure.
//
// After the colour chunks come an eXIf chunk of m.Exif, Section 11.3.4.5,
// and an iTXt chunk of m.XMP, Section 11.3.3.4, with the keyword
// XML:com.adobe.xmp, the compression flag 0, and an empty language tag
// and translated keyword, as Section 11.3.3.1, Table 21, recommends; Table
// 7 has eXIf before IDAT and leaves iTXt anywhere. Each is written when
// its field is not empty, so an HDRImage without colour chunks or
// metadata is written byte for byte as Encode writes its Pixels.
//
// EncodeHDR checks m before it writes anything, and returns a FormatError
// for a nil m or m.Pixels, an empty image or one more than 2^31-1 pixels
// in either direction, a paletted image whose palette has no colours or
// more than 256, or an index beyond them, for Exif that does not start
// with a byte-order mark, for XMP that is not UTF-8 or holds a null byte,
// which the text of an iTXt chunk cannot, Section 11.3.3.4, and for
// colour chunks that PNG Third Edition does not allow:
//
//   - a CICP whose MatrixCoefficients is not 0, Section 11.3.2.6;
//   - a MasteringDisplay without a CICP, Section 11.3.2.7;
//   - an ICCProfileName without an ICCProfile, an empty ICCProfile, or a
//     profile name that is not 1 to 79 printable Latin-1 characters, code
//     points U+0020 to U+007E and U+00A1 to U+00FF, without leading,
//     trailing or consecutive spaces, Section 11.3.2.3;
//   - an ICCProfile with an SRGB, which Section 5.6, Table 7, says should
//     not be together;
//   - an SRGB rendering intent other than those of Table 16;
//   - with an SRGB, a Gamma or Chromaticities other than the values of
//     Table 17, the only ones Section 11.3.2.5 allows with it;
//   - a Gamma, Chromaticities, MasteringDisplay luminance or
//     ContentLightLevel value above 2^31-1, the largest PNG four-byte
//     unsigned integer, Section 7.1, or an iCCP chunk longer than that,
//     Section 5.3.
//
// Gamma 0 stands for no gAMA chunk, and a full-range flag other than 0
// or 1 cannot be given, so neither is written. EncodeHDR returns an
// UnsupportedError for an ICC profile, Exif or XMP of more than 16 MiB,
// the most that DecodeHDR reads back of a profile, and for an image too wide
// for image/png to count the bits of a row of 64 bits per pixel in an
// int: more than 2^25-1 pixels where an int is 32 bits. An error from w
// is returned as is.
//
// Like Encode, EncodeHDR writes to w as it compresses the image, so an
// error from w can leave a partial datastream, and holds no more of the
// datastream in memory than image/png's Encoder does, besides the colour
// and metadata chunks.
func EncodeHDR(w io.Writer, m *HDRImage, o *Options) error {
	if m == nil || m.Pixels == nil {
		return FormatError("nil image")
	}
	if err := checkPixels(m.Pixels); err != nil {
		return err
	}
	level := o.level()
	// The bounds are checked before the ICC profile is compressed.
	if err := checkMetadata(m.Color.ICCProfile, m.Exif, m.XMP); err != nil {
		return err
	}
	chunks, err := m.Color.chunks(level)
	if err != nil {
		return err
	}
	if len(m.Exif) != 0 {
		chunks = appendChunk(chunks, typeEXIF, m.Exif)
	}
	if len(m.XMP) != 0 {
		chunks = appendChunk(chunks, typeITXT, xmpData(m.XMP))
	}
	cw := &chunkWriter{w: w, chunks: chunks}
	enc := stdpng.Encoder{CompressionLevel: level}
	if err := enc.Encode(cw, m.Pixels); err != nil {
		return stdError(err)
	}
	if cw.n < len(cw.head) {
		return errHeader
	}
	return nil
}

// checkPixels checks that Encode writes m as a valid PNG datastream,
// before anything is written.
func checkPixels(m image.Image) error {
	b := m.Bounds()
	// Section 11.2.1: the width and height are four-byte unsigned
	// integers, of which zero is invalid. Dx and Dy are negative for
	// bounds whose size overflows an int.
	if w, h := b.Dx(), b.Dy(); b.Empty() || w < 1 || h < 1 || w > maxUint31 || h > maxUint31 {
		return FormatError(fmt.Sprintf("image bounds %v are outside 1x1 to %dx%d pixels", b, maxUint31, maxUint31))
	}
	if b.Dx() > maxWidth {
		return UnsupportedError(fmt.Sprintf("image is %d pixels wide, more than the %d whose rows image/png can count with an int of %d bits", b.Dx(), maxWidth, strconv.IntSize))
	}
	// Encode writes an image.PalettedImage with a color.Palette as
	// indexed colour, Section 11.2.2, which has 1 to 256 palette entries,
	// and copies its indices as they are; an index beyond the palette is
	// an error that Decode reports.
	pm, ok := m.(image.PalettedImage)
	if !ok {
		return nil
	}
	p, ok := m.ColorModel().(color.Palette)
	if !ok {
		return nil
	}
	if len(p) < 1 || len(p) > 256 {
		return FormatError(fmt.Sprintf("palette of %d colours, not 1 to 256", len(p)))
	}
	if i, _ := maxIndex(pm); i >= len(p) {
		return FormatError(fmt.Sprintf("palette index %d is beyond the %d colours of the palette", i, len(p)))
	}
	return nil
}

// chunkWriter passes what image/png's Encoder writes on to w, and writes the
// colour and metadata chunks after the signature and the IHDR chunk,
// which image/png's Encoder writes first, Sections 5.2 and 5.6.
type chunkWriter struct {
	w      io.Writer
	chunks []byte
	// head is the signature and the IHDR chunk, of which n bytes have
	// been written.
	head [len(signature) + 12 + ihdrLength]byte
	n    int
}

func (c *chunkWriter) Write(p []byte) (int, error) {
	if c.n == len(c.head) {
		return c.w.Write(p)
	}
	k := copy(c.head[c.n:], p)
	c.n += k
	if c.n < len(c.head) {
		return k, nil
	}
	h := c.head[:]
	if string(h[:len(signature)]) != signature ||
		binary.BigEndian.Uint32(h[len(signature):]) != ihdrLength ||
		chunkType(h[len(signature)+4:len(signature)+8]) != typeIHDR {
		return 0, errHeader
	}
	if _, err := c.w.Write(h); err != nil {
		return 0, err
	}
	if _, err := c.w.Write(c.chunks); err != nil {
		return 0, err
	}
	if k == len(p) {
		return k, nil
	}
	n, err := c.w.Write(p[k:])
	return k + n, err
}

// chunks checks the colour chunks of c, as EncodeHDR documents, and returns
// them as they are written, Section 5.3, with the ICC profile compressed
// at level.
func (c *Color) chunks(level CompressionLevel) ([]byte, error) {
	if err := c.check(); err != nil {
		return nil, err
	}
	var out []byte
	if c.CICP != nil {
		full := uint8(0)
		if c.CICP.FullRange {
			full = 1
		}
		out = appendChunk(out, typeCICP, []byte{c.CICP.ColorPrimaries, c.CICP.TransferFunction, c.CICP.MatrixCoefficients, full})
	}
	if d := c.MasteringDisplay; d != nil {
		// Section 11.3.2.7, Table 19.
		var b []byte
		for _, xy := range d.Primaries {
			b = binary.BigEndian.AppendUint16(b, xy[0])
			b = binary.BigEndian.AppendUint16(b, xy[1])
		}
		b = binary.BigEndian.AppendUint16(b, d.WhitePoint[0])
		b = binary.BigEndian.AppendUint16(b, d.WhitePoint[1])
		b = binary.BigEndian.AppendUint32(b, d.MaxLuminance)
		b = binary.BigEndian.AppendUint32(b, d.MinLuminance)
		out = appendChunk(out, typeMDCV, b)
	}
	if l := c.ContentLightLevel; l != nil {
		// Section 11.3.2.8, Table 20.
		out = appendChunk(out, typeCLLI, binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, l.MaxCLL), l.MaxFALL))
	}
	if c.ICCProfile != nil {
		b, err := iccpData(c.ICCProfileName, c.ICCProfile, level)
		if err != nil {
			return nil, err
		}
		out = appendChunk(out, typeICCP, b)
	}
	if c.SRGB != nil {
		out = appendChunk(out, typeSRGB, []byte{byte(*c.SRGB)})
	}
	if c.Gamma != 0 {
		out = appendChunk(out, typeGAMA, binary.BigEndian.AppendUint32(nil, c.Gamma))
	}
	if ch := c.Chromaticities; ch != nil {
		// Section 11.3.2.1, Table 13.
		var b []byte
		for _, xy := range [...][2]uint32{ch.WhitePoint, ch.Red, ch.Green, ch.Blue} {
			b = binary.BigEndian.AppendUint32(b, xy[0])
			b = binary.BigEndian.AppendUint32(b, xy[1])
		}
		out = appendChunk(out, typeCHRM, b)
	}
	return out, nil
}

// check checks the colour chunks of c against the rules of PNG Third
// Edition that EncodeHDR documents, but for the length of the iCCP chunk,
// which iccpData checks once it has compressed the profile.
func (c *Color) check() error {
	if c.CICP != nil && c.CICP.MatrixCoefficients != 0 {
		// Section 11.3.2.6: RGB is the only colour model of PNG.
		return FormatError(fmt.Sprintf("cICP matrix coefficients %d, not 0 for RGB", c.CICP.MatrixCoefficients))
	}
	if d := c.MasteringDisplay; d != nil {
		// Section 11.3.2.7: a cICP chunk must accompany the use of mDCV.
		if c.CICP == nil {
			return FormatError("mDCV chunk without a cICP chunk")
		}
		if err := checkUint31("mDCV", d.MaxLuminance, d.MinLuminance); err != nil {
			return err
		}
	}
	if l := c.ContentLightLevel; l != nil {
		if err := checkUint31("cLLI", l.MaxCLL, l.MaxFALL); err != nil {
			return err
		}
	}
	switch {
	case c.ICCProfile == nil && c.ICCProfileName != "":
		return FormatError(fmt.Sprintf("iCCP profile name %q without a profile", c.ICCProfileName))
	case c.ICCProfile != nil && len(c.ICCProfile) == 0:
		return FormatError("empty iCCP profile")
	case c.ICCProfile != nil && c.SRGB != nil:
		// Section 5.6, Table 7, and Section 11.3.2.5.
		return FormatError("iCCP and sRGB chunks together")
	}
	if c.ICCProfile != nil {
		if _, err := profileNameBytes(c.ICCProfileName); err != nil {
			return err
		}
	}
	if c.SRGB != nil {
		// Section 11.3.2.5: the rendering intents of Table 16, and the
		// gAMA and cHRM values of Table 17.
		if *c.SRGB > AbsoluteColorimetric {
			return FormatError(fmt.Sprintf("sRGB rendering intent %d", *c.SRGB))
		}
		if c.Gamma != 0 && c.Gamma != srgbGamma {
			return FormatError(fmt.Sprintf("gAMA chunk of %d with an sRGB chunk, not %d", c.Gamma, srgbGamma))
		}
		if c.Chromaticities != nil && *c.Chromaticities != srgbChromaticities {
			return FormatError(fmt.Sprintf("cHRM chunk %v with an sRGB chunk, not %v", *c.Chromaticities, srgbChromaticities))
		}
	}
	if err := checkUint31("gAMA", c.Gamma); err != nil {
		return err
	}
	if ch := c.Chromaticities; ch != nil {
		if err := checkUint31("cHRM", ch.WhitePoint[0], ch.WhitePoint[1], ch.Red[0], ch.Red[1], ch.Green[0], ch.Green[1], ch.Blue[0], ch.Blue[1]); err != nil {
			return err
		}
	}
	return nil
}

// checkUint31 returns a FormatError for a value of a chunk of type t
// above 2^31-1, which a PNG four-byte unsigned integer cannot hold,
// Section 7.1.
func checkUint31(t string, vs ...uint32) error {
	for _, v := range vs {
		if v > maxUint31 {
			return FormatError(fmt.Sprintf("%s chunk value %d exceeds 2^31-1", t, v))
		}
	}
	return nil
}

// EncodeAll writes the animation a to w as an APNG datastream, PNG Third
// Edition, Section 4.9, as image/gif's EncodeAll does for GIF. A nil o
// uses the default compression level. Each image is compressed by
// image/png: EncodeAll writes the chunks of Section 11.3.6 around the
// image data that image/png's Encoder writes for the default image and for each
// frame, so that its filtering and deflate compression are the standard
// library's.
//
// a.Config gives the size of the output buffer, from 1x1 to 2^31-1 pixels
// in each direction; its ColorModel is ignored. When a.DefaultIsFrame is
// set, the default image is Frames[0].Image, which must cover the output
// buffer with bounds starting at the origin, and a.Default is ignored, as
// Section 4.9.1 has the fcTL chunk of the first frame before IDAT.
// Otherwise a.Default is the default image, outside the animation, and
// must be the size of the output buffer; its bounds need not start at the
// origin. a.LoopCount is written as num_plays, 0 meaning without end.
//
// Each frame is written as it is given: its image's bounds are its region
// of the output buffer, which must be inside it, and its delay fraction
// and its blending and disposal methods are written as they are coded.
// EncodeAll chooses no frame's blending or disposal, and leaves its
// region as it is given unless o.ReduceFrames is set, when it reduces
// the region as Options documents. To find what a frame changes, it
// assembles the output buffer from the frames, as Canvases does from the
// datastream, into a buffer of 4 bytes per pixel of a.Config, or 8 when
// the datastream has a bit depth of 16, so a program that encodes
// animations whose size it does not control checks a.Config.Width times
// a.Config.Height against its budget before setting it.
//
// Every frame of an APNG datastream has the colour type and bit depth of
// its IHDR chunk, and the palette of its PLTE chunk, Section 11.3.6.3.
// EncodeAll chooses them from what Encode writes for each image alone,
// and writes every image with the same colours as Encode writes for it
// alone:
//
//   - When every image is an image.PalettedImage whose color.Palette has
//     the same 1 to 256 colours, the datastream is indexed colour, at the
//     bit depth that Encode chooses for that number of colours, with
//     a tRNS chunk when a colour is not opaque.
//   - When every image has color.GrayModel or color.Gray16Model, it is
//     greyscale, at 16 bits when any image has color.Gray16Model.
//   - Otherwise it is truecolour. It is 16 bits per sample when any image
//     has a colour model that Encode writes at 16 bits, which is any
//     model other than color.RGBAModel, color.NRGBAModel,
//     color.AlphaModel, color.GrayModel or a palette, and 8 otherwise. It
//     has an alpha channel when any image, at the precision Encode
//     writes it, has a pixel that is not opaque. A paletted image of more
//     than 256 colours, which Encode cannot write, counts as an image
//     of 8-bit truecolour.
//
// An image that Encode would write in another colour type, or at 8
// bits in a 16-bit datastream, is converted first without loss: a palette
// and greyscale become truecolour, 8-bit greyscale becomes 16-bit, and an
// 8-bit sample v becomes v*257, so that its colour is the one Encode
// writes for it at 8 bits. As with Encode, an image of a premultiplied
// colour model, such as *image.RGBA, is divided by its alpha first, which
// may round its translucent pixels; other images keep their pixels
// exactly. The datastream has no interlacing, and DecodeAll returns the
// frames and their fields as they were given, for an animation within the
// limits that DecodeAll documents.
//
// The only ancillary chunks besides those of the animation are the
// colour chunks of a.Color and the metadata of a, before the first image
// data, as Section 5.6, Table 7, orders them. The colour chunks are
// written after the acTL chunk and before the PLTE chunk, as EncodeHDR
// writes them: each as it is given, in the order cICP, mDCV, cLLI, iCCP,
// sRGB, gAMA, cHRM, with the ICC profile compressed with zlib at
// o.CompressionLevel. They describe the samples of every image, which
// EncodeAll does not convert. Then come an eXIf chunk of a.Exif, Section
// 11.3.4.5, and an iTXt chunk of a.XMP with the keyword
// XML:com.adobe.xmp, the compression flag 0, and an empty language tag
// and translated keyword, as Section 11.3.3.1, Table 21, recommends, each
// written when its field is not empty. The ICC profile is not read, so
// that its colour space is RGB for a colour datastream and greyscale for
// a greyscale one, as Section 11.3.2.3 requires, is for the caller to
// ensure: the datastream is greyscale when every image has
// color.GrayModel or color.Gray16Model, as described above.
//
// The animation is checked before anything is written. A nil animation,
// one without frames, an output buffer outside 1x1 to 2^31-1 pixels in
// each direction, a loop count outside 0 to 2^31-1, a nil image, a default
// image of another size than the output buffer, a first frame that does
// not cover it when it is the default image, a frame outside it, an
// undefined blending or disposal method, an image whose palette is empty,
// and a paletted image with an index beyond its palette all return a
// FormatError, as do colour chunks that EncodeHDR returns a FormatError
// for, Exif that does not start with a byte-order mark, "II*\x00" or
// "MM\x00*", and XMP that is not UTF-8 or holds a null byte, which the
// text of an iTXt chunk cannot, Section 11.3.3.4. An ICC profile, Exif or
// XMP of more than 16 MiB returns an UnsupportedError. An
// image too wide for image/png to count the bits of a row of 64 bits per
// pixel in an int, and one that EncodeAll would convert into an image too
// large to be indexed by an int, return an UnsupportedError: where an int
// is 32 bits, an image more than 2^25-1 pixels wide, or one converted into
// more than 2^31-1 bytes; so does an output buffer that o.ReduceFrames
// would assemble in more bytes than an int can index. An error from w is
// returned as is.
//
// EncodeAll holds one image's compressed data in memory at a time, and
// the image converted from a frame when it converts one, besides the
// output buffer of o.ReduceFrames; it writes to w as it goes, so an error
// from w can leave a partial datastream.
func EncodeAll(w io.Writer, a *Animation, o *Options) error {
	images, err := a.check()
	if err != nil {
		return err
	}
	srcs := make([]source, len(images))
	for i, m := range images {
		if srcs[i], err = classify(m, a.imageName(i)); err != nil {
			return err
		}
	}
	e := &encoder{bw: bufio.NewWriterSize(w, 1<<16), f: chooseFormat(srcs)}
	e.enc.CompressionLevel = o.level()
	if o != nil && o.ReduceFrames {
		if e.z, err = newReducer(&e.f, a.Config.Width, a.Config.Height); err != nil {
			return err
		}
	}
	e.enc.BufferPool = &bufferPool{}
	colors, err := a.Color.chunks(e.enc.CompressionLevel)
	if err != nil {
		return err
	}

	// Section 5.2, then IHDR first, Table 7, with acTL, the colour chunks,
	// PLTE, tRNS, eXIf and iTXt before the image data, and the colour
	// chunks before PLTE.
	e.write([]byte(signature))
	var ihdr [ihdrLength]byte
	binary.BigEndian.PutUint32(ihdr[0:], uint32(a.Config.Width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(a.Config.Height))
	ihdr[8], ihdr[9] = e.f.depth, e.f.colorType
	e.chunk(typeIHDR, ihdr[:])
	// Section 11.3.6.1: num_frames counts the frames, which include the
	// default image only when it is the first frame.
	var actl [actlLength]byte
	binary.BigEndian.PutUint32(actl[0:], uint32(len(a.Frames)))
	binary.BigEndian.PutUint32(actl[4:], uint32(a.LoopCount))
	e.chunk(typeACTL, actl[:])
	e.write(colors)
	if e.f.plte != nil {
		e.chunk(typePLTE, e.f.plte)
	}
	if e.f.trns != nil {
		e.chunk(typeTRNS, e.f.trns)
	}
	if len(a.Exif) != 0 {
		e.chunk(typeEXIF, a.Exif)
	}
	if len(a.XMP) != 0 {
		e.chunk(typeITXT, xmpData(a.XMP))
	}

	// Section 4.9.1, Tables 3 and 4: the fcTL chunk of a first frame that
	// is the default image comes before IDAT, and the other frames follow
	// IDAT, each an fcTL chunk and its fdAT chunks.
	frames := a.Frames
	if a.DefaultIsFrame {
		e.frameControl(&frames[0], frames[0].Image.Bounds())
		frames = frames[1:]
	}
	for i, s := range srcs {
		name := a.imageName(i)
		m, err := e.f.prepare(&s, name)
		if err != nil {
			return err
		}
		// The frame that the image is, if any: the default image is the
		// first frame or outside the animation.
		fi := i
		if !a.DefaultIsFrame {
			fi--
		}
		if e.z != nil && fi >= 0 {
			r := e.z.frame(m, &a.Frames[fi], fi == 0)
			if i > 0 {
				m = e.f.crop(m, r)
			}
		}
		if i > 0 {
			e.frameControl(&frames[i-1], m.Bounds())
		}
		data, err := e.compress(m, name)
		if err != nil {
			return err
		}
		e.imageData(data, i > 0)
		if e.err != nil {
			return e.err
		}
	}
	e.chunk(typeIEND, nil)
	if e.err != nil {
		return e.err
	}
	return e.bw.Flush()
}

// check checks a against what EncodeAll can write, PNG Third Edition,
// Sections 4.9 and 11.3.6, and its metadata as checkMetadata does, and
// returns its images in the order they are written: the default image,
// then the frames that follow IDAT.
func (a *Animation) check() ([]image.Image, error) {
	if a == nil {
		return nil, FormatError("nil animation")
	}
	w, h := a.Config.Width, a.Config.Height
	// Section 11.2.1: the width and height are four-byte unsigned
	// integers, of which zero is invalid.
	if w < 1 || h < 1 || w > maxUint31 || h > maxUint31 {
		return nil, FormatError(fmt.Sprintf("output buffer size %dx%d is outside 1x1 to %dx%d", w, h, maxUint31, maxUint31))
	}
	if a.LoopCount < 0 || a.LoopCount > maxUint31 {
		return nil, FormatError(fmt.Sprintf("loop count %d is outside 0 to %d", a.LoopCount, maxUint31))
	}
	// Section 11.3.6.1: 0 is not a valid num_frames.
	if len(a.Frames) == 0 {
		return nil, FormatError("animation without frames")
	}
	if len(a.Frames) > maxUint31 {
		return nil, FormatError(fmt.Sprintf("animation of %d frames, more than %d", len(a.Frames), maxUint31))
	}
	canvas := image.Rect(0, 0, w, h)
	for i := range a.Frames {
		f := &a.Frames[i]
		if f.Image == nil {
			return nil, FormatError(fmt.Sprintf("frame %d has a nil image", i))
		}
		// Section 11.3.6.2: the frame may not be empty or fall outside the
		// output buffer.
		if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) {
			return nil, FormatError(fmt.Sprintf("frame %d at %v is outside the %dx%d output buffer", i, b, w, h))
		}
		if f.Blend > maxBlendOp {
			return nil, FormatError(fmt.Sprintf("frame %d blending method %d is undefined", i, f.Blend))
		}
		if f.Dispose > maxDisposeOp {
			return nil, FormatError(fmt.Sprintf("frame %d disposal method %d is undefined", i, f.Dispose))
		}
	}
	images := make([]image.Image, 0, len(a.Frames)+1)
	if a.DefaultIsFrame {
		// Section 11.3.6.2: the first frame, when it is the default image,
		// has the size of the output buffer and offsets of 0.
		if b := a.Frames[0].Image.Bounds(); b != canvas {
			return nil, FormatError(fmt.Sprintf("frame 0 at %v is the default image and does not cover the %dx%d output buffer", b, w, h))
		}
	} else {
		if a.Default == nil {
			return nil, FormatError("nil default image")
		}
		if s := a.Default.Bounds().Size(); s != canvas.Size() {
			return nil, FormatError(fmt.Sprintf("default image of %dx%d pixels, not the %dx%d output buffer", s.X, s.Y, w, h))
		}
		images = append(images, a.Default)
	}
	for i := range a.Frames {
		images = append(images, a.Frames[i].Image)
	}
	for i, m := range images {
		if dx := m.Bounds().Dx(); dx > maxWidth {
			return nil, UnsupportedError(fmt.Sprintf("%s is %d pixels wide, more than the %d whose rows image/png can count with an int of %d bits", a.imageName(i), dx, maxWidth, strconv.IntSize))
		}
	}
	if err := checkMetadata(a.Color.ICCProfile, a.Exif, a.XMP); err != nil {
		return nil, err
	}
	return images, nil
}

// imageName names the image numbered i in the order EncodeAll writes
// them, which check returns, in an error.
func (a *Animation) imageName(i int) string {
	if !a.DefaultIsFrame {
		if i == 0 {
			return "default image"
		}
		i--
	}
	return "frame " + strconv.Itoa(i)
}

// sourceKind is the colour type and bit depth that Encode writes for
// an image alone, by its colour model.
type sourceKind uint8

const (
	// kindPaletted is an image.PalettedImage whose colour model is a
	// color.Palette, which Encode writes in indexed colour.
	kindPaletted sourceKind = iota
	// kindGray8 and kindGray16 have color.GrayModel and
	// color.Gray16Model, which Encode writes in greyscale.
	kindGray8
	kindGray16
	// kindRGB8 has color.RGBAModel, color.NRGBAModel or
	// color.AlphaModel, which Encode writes in 8-bit truecolour.
	kindRGB8
	// kindRGB16 has any other colour model, which Encode writes in
	// 16-bit truecolour.
	kindRGB16
)

// source is an image to be written, with what Encode makes of it.
type source struct {
	m    image.Image
	kind sourceKind
	// pal is the palette of a kindPaletted image.
	pal color.Palette
	// opaque reports, once chooseFormat has chosen a truecolour format,
	// whether the image as it is given to Encode is opaque.
	opaque bool
}

// classify returns m, the image called name, as a source, and checks the
// indices of a paletted image.
func classify(m image.Image, name string) (source, error) {
	s := source{m: m}
	// The order of Encode: a paletted image first, then the colour
	// model.
	if pm, ok := m.(image.PalettedImage); ok {
		if p, ok := m.ColorModel().(color.Palette); ok {
			if len(p) == 0 {
				return s, FormatError(name + " has an empty palette")
			}
			// Section 11.2.2: an index beyond the palette is an error,
			// and image.Paletted's At method panics on one.
			if j, ok := maxIndex(pm); ok && j >= len(p) {
				return s, FormatError(fmt.Sprintf("%s has palette index %d, beyond its %d colours", name, j, len(p)))
			}
			s.kind, s.pal = kindPaletted, p
			return s, nil
		}
	}
	switch m.ColorModel() {
	case color.GrayModel:
		s.kind = kindGray8
	case color.Gray16Model:
		s.kind = kindGray16
	case color.RGBAModel, color.NRGBAModel, color.AlphaModel:
		s.kind = kindRGB8
	default:
		s.kind = kindRGB16
	}
	return s, nil
}

// maxIndex returns the largest palette index of m, and false for an empty
// image.
func maxIndex(m image.PalettedImage) (int, bool) {
	b := m.Bounds()
	if b.Empty() {
		return 0, false
	}
	var hi uint8
	if p, ok := m.(*image.Paletted); ok {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for _, c := range p.Pix[p.PixOffset(b.Min.X, y):p.PixOffset(b.Max.X, y)] {
				hi = max(hi, c)
			}
		}
		return int(hi), true
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			hi = max(hi, m.ColorIndexAt(x, y))
		}
	}
	return int(hi), true
}

// The colour types of IHDR that EncodeAll writes, Table 12, besides
// colorIndexed and colorGray.
const (
	colorRGB  = colorTrueColor
	colorRGBA = colorTrueColorAlpha
)

// pngFormat is the colour type and bit depth of a datastream, Section
// 11.2.1, with the data of its PLTE and tRNS chunks for indexed colour.
type pngFormat struct {
	colorType, depth uint8
	plte, trns       []byte
}

// plteTRNS returns the data of the PLTE and tRNS chunks that
// Encode writes for p, of 1 to 256 colours: each colour as
// color.NRGBAModel converts it, and the alphas up to the last that is not
// opaque, or no tRNS chunk when every colour is opaque, Section 11.3.1.1.
func plteTRNS(p color.Palette) (plte, trns []byte) {
	plte = make([]byte, 0, 3*len(p))
	alpha := make([]byte, 0, len(p))
	last := -1
	for i, c := range p {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		plte = append(plte, n.R, n.G, n.B)
		alpha = append(alpha, n.A)
		if n.A != 0xff {
			last = i
		}
	}
	if last >= 0 {
		trns = alpha[:last+1]
	}
	return plte, trns
}

// chooseFormat returns the format of the datastream for the sources, as
// EncodeAll documents it, and sets the opaque field of each source for a
// truecolour format.
func chooseFormat(srcs []source) pngFormat {
	indexed, gray, deep := true, true, false
	var plte, trns []byte
	for i, s := range srcs {
		switch s.kind {
		case kindPaletted:
			gray = false
			if !indexed {
				break
			}
			if len(s.pal) > 256 {
				indexed = false
				break
			}
			p, t := plteTRNS(s.pal)
			if i == 0 {
				plte, trns = p, t
			} else if !bytes.Equal(p, plte) || !bytes.Equal(t, trns) {
				indexed = false
			}
		case kindGray8, kindGray16:
			indexed = false
		default:
			indexed, gray = false, false
		}
		deep = deep || s.kind == kindGray16 || s.kind == kindRGB16
	}
	switch {
	case indexed:
		// The bit depth that Encode chooses for the number of
		// colours, Table 12.
		f := pngFormat{colorType: colorIndexed, plte: plte, trns: trns}
		switch n := len(srcs[0].pal); {
		case n <= 2:
			f.depth = 1
		case n <= 4:
			f.depth = 2
		case n <= 16:
			f.depth = 4
		default:
			f.depth = 8
		}
		return f
	case gray:
		if deep {
			return pngFormat{colorType: colorGray, depth: 16}
		}
		return pngFormat{colorType: colorGray, depth: 8}
	}
	f := pngFormat{colorType: colorRGB, depth: 8}
	if deep {
		f.depth = 16
	}
	for i := range srcs {
		s := &srcs[i]
		s.opaque = f.opaque(s)
		if !s.opaque {
			f.colorType = colorRGBA
		}
	}
	return f
}

// passThrough reports whether Encode writes the image of s, as it is,
// in the colour type of f, apart from alpha, and at its bit depth.
func (f *pngFormat) passThrough(s *source) bool {
	switch f.colorType {
	case colorIndexed, colorGray:
		return s.kind != kindGray8 || f.depth == 8
	}
	return s.kind == kindRGB16 || s.kind == kindRGB8 && f.depth == 8
}

// opaque reports whether the image of s, as EncodeAll gives it to
// Encode in the truecolour format f, is opaque, as Encode judges
// it: by its Opaque method, which every image of the standard library
// has, or by its pixels. An image that EncodeAll converts is opaque when
// its colours, as color.NRGBAModel converts them, all are.
func (f *pngFormat) opaque(s *source) bool {
	switch {
	case s.kind == kindGray8 || s.kind == kindGray16:
		return true
	case f.passThrough(s):
		return opaque(s.m)
	}
	return nrgbaOpaque(s.m)
}

// opaque reports whether m is opaque as Encode judges it.
func opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// nrgbaOpaque reports whether every pixel of m has an alpha of 255 as
// color.NRGBAModel converts it.
func nrgbaOpaque(m image.Image) bool {
	b := m.Bounds()
	row := make([]byte, 4*b.Dx())
	var p palette
	for y := b.Min.Y; y < b.Max.Y; y++ {
		nrgbaRow(row, m, b.Min.X, b.Max.X, y, &p)
		for i := 3; i < len(row); i += 4 {
			if row[i] != 0xff {
				return false
			}
		}
	}
	return true
}

// prepare returns the image of s, called name, that EncodeAll gives
// Encode, for it to write in the format f: the image itself, or the
// image converted as EncodeAll documents, and, for an opaque image in a
// format with alpha, one that Encode writes with an alpha channel. It
// returns an UnsupportedError when the converted image would be too large
// to be indexed by an int.
func (f *pngFormat) prepare(s *source, name string) (image.Image, error) {
	if f.passThrough(s) {
		if f.colorType == colorRGBA && s.opaque {
			return withAlpha{s.m}, nil
		}
		return s.m, nil
	}
	b := s.m.Bounds()
	// The bytes per pixel of the image that the conversion allocates.
	bpp := 8
	switch {
	case f.colorType == colorGray:
		bpp = 2
	case s.kind != kindGray16 && f.depth == 8:
		bpp = 4
	}
	// Both sides are at most 2^31-1, so their product fits in a uint64.
	if uint64(b.Dx())*uint64(b.Dy()) > math.MaxInt/uint64(bpp) {
		return nil, UnsupportedError(fmt.Sprintf("%s of %dx%d pixels would be converted at %d bytes per pixel into more bytes than an int of %d bits can index", name, b.Dx(), b.Dy(), bpp, strconv.IntSize))
	}
	var m image.Image
	switch {
	case f.colorType == colorGray:
		// An 8-bit greyscale image in a 16-bit datastream.
		g := image.NewGray16(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := uint16(color.GrayModel.Convert(s.m.At(x, y)).(color.Gray).Y)
				g.SetGray16(x, y, color.Gray16{Y: v * 0x101})
			}
		}
		return g, nil
	case s.kind == kindGray16:
		// A 16-bit greyscale image in 16-bit truecolour.
		n := image.NewNRGBA64(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := color.Gray16Model.Convert(s.m.At(x, y)).(color.Gray16).Y
				n.SetNRGBA64(x, y, color.NRGBA64{v, v, v, 0xffff})
			}
		}
		m = n
	case f.depth == 8:
		// A palette or an 8-bit greyscale image in 8-bit truecolour.
		n := image.NewNRGBA(b)
		var p palette
		for y := b.Min.Y; y < b.Max.Y; y++ {
			nrgbaRow(n.Pix[n.PixOffset(b.Min.X, y):n.PixOffset(b.Max.X, y)], s.m, b.Min.X, b.Max.X, y, &p)
		}
		m = n
	default:
		// An image of 8 bits per sample in 16-bit truecolour: each sample
		// v becomes v*257, the linear scaling of Section 12.4, which is
		// exact from 8 to 16 bits.
		n := image.NewNRGBA64(b)
		row := make([]byte, 4*b.Dx())
		var p palette
		for y := b.Min.Y; y < b.Max.Y; y++ {
			nrgbaRow(row, s.m, b.Min.X, b.Max.X, y, &p)
			d := n.Pix[n.PixOffset(b.Min.X, y):n.PixOffset(b.Max.X, y)]
			for i, v := range row {
				d[2*i], d[2*i+1] = v, v
			}
		}
		m = n
	}
	if f.colorType == colorRGBA && s.opaque {
		return withAlpha{m}, nil
	}
	return m, nil
}

// withAlpha is an opaque image that Encode writes with an alpha
// channel. Encode writes an image without one when its Opaque method,
// or its pixels, say it is opaque, which would give the frame another
// colour type than its datastream; an Opaque method that says it is not
// makes Encode write the alpha channel instead, all 255 or 65535.
// EncodeAll checks the colour type that Encode writes, so a change to
// that rule returns an error rather than an invalid datastream.
type withAlpha struct{ image.Image }

func (withAlpha) Opaque() bool { return false }

// bufferPool keeps the buffers of the image/png's Encoder of one EncodeAll call
// from one image to the next.
type bufferPool struct{ b *stdpng.EncoderBuffer }

func (p *bufferPool) Get() *stdpng.EncoderBuffer {
	b := p.b
	p.b = nil
	return b
}

func (p *bufferPool) Put(b *stdpng.EncoderBuffer) { p.b = b }

// errEncoder is returned when Encode writes an image in another
// format than EncodeAll chose for the datastream, which the image/png of
// this Go release does not.
var errEncoder = errors.New("png: image/png wrote an image in another format than the datastream")

// encoder writes the chunks of a datastream to bw, keeping the first error.
type encoder struct {
	bw  *bufio.Writer
	f   pngFormat
	enc stdpng.Encoder
	buf bytes.Buffer
	// z assembles the output buffer for Options.ReduceFrames, and is nil
	// without it.
	z *reducer
	// seq is the sequence number of the next fcTL or fdAT chunk, Section
	// 4.9.2.
	seq uint32
	err error
}

// compress returns the zlib datastream of m, the image called name as
// prepare returns it, as Encode writes it, and checks that Encode
// wrote it in the format of the datastream.
func (e *encoder) compress(m image.Image, name string) ([]byte, error) {
	e.buf.Reset()
	if err := e.enc.Encode(&e.buf, m); err != nil {
		return nil, err
	}
	// The scanner reads the still datastream as it reads an APNG one,
	// checking its chunks, and keeps the image data. DecodeAll's limits do
	// not apply: the image is not decoded, and EncodeAll writes images up
	// to the size that PNG allows.
	still, err := scan(bytes.NewReader(e.buf.Bytes()), scanEncoded)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", errEncoder, name, err)
	}
	b := m.Bounds()
	if still.width != b.Dx() || still.height != b.Dy() ||
		still.colorType != e.f.colorType || still.depth != e.f.depth || still.ihdr[12] != 0 ||
		still.animated || still.havePLTE != (e.f.plte != nil) || still.haveTRNS != (e.f.trns != nil) ||
		!bytes.Equal(still.plte[:still.plteLen], e.f.plte) || !bytes.Equal(still.trns[:still.trnsLen], e.f.trns) {
		return nil, fmt.Errorf("%w: %s is %dx%d of colour type %d and bit depth %d, want colour type %d and bit depth %d",
			errEncoder, name, still.width, still.height, still.colorType, still.depth, e.f.colorType, e.f.depth)
	}
	return still.defaultData, nil
}

// write writes b to bw.
func (e *encoder) write(b []byte) {
	if e.err == nil {
		_, e.err = e.bw.Write(b)
	}
}

// chunk writes a chunk of type t and data b, Section 5.3.
func (e *encoder) chunk(t chunkType, b []byte) {
	e.chunkParts(t, nil, b)
}

// chunkParts writes a chunk of type t whose data is head followed by b,
// with its Length and CRC, Section 5.3.
func (e *encoder) chunkParts(t chunkType, head, b []byte) {
	var tmp [8]byte
	binary.BigEndian.PutUint32(tmp[0:], uint32(len(head)+len(b)))
	copy(tmp[4:], t[:])
	e.write(tmp[:])
	e.write(head)
	e.write(b)
	crc := crc32.Update(crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, head), crc32.IEEETable, b)
	binary.BigEndian.PutUint32(tmp[:4], crc)
	e.write(tmp[:4])
}

// sequence returns the sequence number of the next fcTL or fdAT chunk,
// Section 4.9.2, a PNG four-byte unsigned integer, Section 7.1.
func (e *encoder) sequence() []byte {
	if e.seq > maxUint31 && e.err == nil {
		e.err = FormatError(fmt.Sprintf("more than %d fcTL and fdAT chunks", uint64(maxUint31)+1))
	}
	b := binary.BigEndian.AppendUint32(nil, e.seq)
	e.seq++
	return b
}

// frameControl writes the fcTL chunk of f, with r as its region, Section
// 11.3.6.2, Table 27.
func (e *encoder) frameControl(f *Frame, r image.Rectangle) {
	b := e.sequence()
	b = binary.BigEndian.AppendUint32(b, uint32(r.Dx()))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Dy()))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Min.X))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Min.Y))
	b = binary.BigEndian.AppendUint16(b, f.DelayNum)
	b = binary.BigEndian.AppendUint16(b, f.DelayDen)
	b = append(b, uint8(f.Dispose), uint8(f.Blend))
	e.chunk(typeFCTL, b)
}

// imageData writes the zlib datastream data as IDAT chunks, Section
// 11.2.3, or as fdAT chunks, Section 11.3.6.3, when fdat is set, each of
// at most maxChunkData bytes of image data.
func (e *encoder) imageData(data []byte, fdat bool) {
	for first := true; first || len(data) > 0; first = false {
		b := data[:min(len(data), maxChunkData)]
		data = data[len(b):]
		if fdat {
			e.chunkParts(typeFDAT, e.sequence(), b)
		} else {
			e.chunk(typeIDAT, b)
		}
	}
}

// checkMetadata checks an ICC profile, Exif and XMP that are to be written,
// before anything is: an empty item is not written, and is valid. Exif
// that does not start with a byte-order mark, "II*\x00" or "MM\x00*", and
// XMP that is not UTF-8 or holds a null byte, which the text of an iTXt
// chunk cannot, Section 11.3.3.4, return a FormatError; an item of more
// than maxMetaSize bytes returns an UnsupportedError.
func checkMetadata(iccProfile, exif, xmp []byte) error {
	for _, item := range []struct {
		name string
		data []byte
	}{{"ICC profile", iccProfile}, {"Exif", exif}, {"XMP", xmp}} {
		if len(item.data) > maxMetaSize {
			return UnsupportedError(fmt.Sprintf("%s of %d bytes, more than %d", item.name, len(item.data), maxMetaSize))
		}
	}
	// Section 11.3.4.5: the eXIf chunk holds the Exif profile without
	// the identifier code of JPEG's APP1 segment, so it starts with the
	// TIFF byte-order mark that Section 11.3.4.5.2 has a decoder check.
	// A caller that passes JPEG's form instead gets an error rather than
	// a datastream that decoders reject.
	if len(exif) != 0 && !hasByteOrderMark(exif) {
		return FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")
	}
	if !utf8.Valid(xmp) {
		return FormatError("XMP is not valid UTF-8")
	}
	if bytes.IndexByte(xmp, 0) >= 0 {
		return FormatError("XMP holds a null byte")
	}
	return nil
}

// profileNameBytes returns the profile name s of an iCCP chunk, whose Latin-1
// characters a Go string holds, in the bytes of the chunk, or a
// FormatError for a name that Section 11.3.2.3 does not allow: one that
// is not 1 to 79 printable Latin-1 characters, code points U+0020 to
// U+007E and U+00A1 to U+00FF, or has leading, trailing or consecutive
// spaces.
func profileNameBytes(s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q is not valid UTF-8", s))
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if !printableLatin1(r) {
			return nil, FormatError(fmt.Sprintf("iCCP profile name %q has the character %U, outside printable Latin-1", s, r))
		}
		b = append(b, byte(r))
	}
	if len(b) == 0 || len(b) > maxKeyword {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q of %d characters, not 1 to %d", s, len(b), maxKeyword))
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q has leading, trailing or consecutive spaces", s))
	}
	return b, nil
}

// iccpData returns the data of the iCCP chunk of the profile name and the
// ICC profile, Section 11.3.2.3: the name, as profileNameBytes checks it, a
// null separator, the compression method 0 and the profile compressed
// into a zlib datastream, Section 10.3, at the zlib level that
// image/png's Encoder uses for level. It returns a FormatError for a chunk longer
// than 2^31-1 bytes, Section 5.3. It does not check the profile.
func iccpData(name string, profile []byte, level CompressionLevel) ([]byte, error) {
	b, err := profileNameBytes(name)
	if err != nil {
		return nil, err
	}
	buf := bytes.NewBuffer(append(b, 0, 0))
	zw, err := zlib.NewWriterLevel(buf, zlibLevel(level))
	if err != nil {
		return nil, err
	}
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(profile); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > maxUint31 {
		return nil, FormatError(fmt.Sprintf("iCCP chunk of %d bytes, more than 2^31-1", buf.Len()))
	}
	return buf.Bytes(), nil
}

// zlibLevel returns the zlib compression level for the png compression
// level l, as image/png's Encoder chooses it for the image data.
func zlibLevel(l CompressionLevel) int {
	switch l {
	case NoCompression:
		return zlib.NoCompression
	case BestSpeed:
		return zlib.BestSpeed
	case BestCompression:
		return zlib.BestCompression
	}
	return zlib.DefaultCompression
}

// xmpData returns the data of the iTXt chunk of the XMP packet xmp, as
// Section 11.3.3.1, Table 21, recommends it: the keyword xmpKeyword, the
// compression flag 0 for uncompressed text, the compression method 0,
// which Section 11.3.3.4 has an encoder set for uncompressed text, an
// empty language tag and translated keyword, and the packet as the text.
// The packet is the one that checkMetadata accepts, which the text can hold.
func xmpData(xmp []byte) []byte {
	b := make([]byte, 0, len(xmpKeyword)+5+len(xmp))
	// Keyword, null separator, compression flag, compression method,
	// language tag and its null separator, translated keyword and its
	// null separator.
	b = append(b, xmpKeyword...)
	b = append(b, 0, 0, 0, 0, 0)
	return append(b, xmp...)
}
