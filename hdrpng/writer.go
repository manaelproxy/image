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
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"strconv"
	"unicode/utf8"
)

// Options are the encoding parameters of Encode.
type Options struct {
	// CompressionLevel is the compression level of the image data, as
	// png.Encoder's CompressionLevel sets it, and of the ICC profile of
	// an iCCP chunk. The zero value is png.DefaultCompression.
	CompressionLevel png.CompressionLevel
}

// maxWidth is the widest image that Encode writes: image/png counts the
// bits of a row in an int, at up to 64 bits per pixel for 16-bit
// truecolour with alpha. Where an int is 64 bits it is beyond the widest
// PNG image, and where it is 32 bits it is 2^25-1.
const maxWidth = (math.MaxInt - 7) / 64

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
// signature and an IHDR chunk, after which Encode puts the colour chunks.
var errHeader = errors.New("hdrpng: image/png did not write the PNG signature and IHDR chunk first")

// Encode writes the image m to w as a PNG datastream with its colour
// chunks, PNG Third Edition, Section 11.3.2, so that Decode returns the
// same colour chunks and the samples that png.Decode returns for what
// png.Encode writes of m.Pixels. A nil o uses the default compression
// level.
//
// The image data is png.Encoder's, at o.CompressionLevel: m.Pixels is
// written in the colour type and at the bit depth that png.Encode chooses
// for it, with its alpha, and its filtering and compression are the
// standard library's. Encode adds the colour chunks of m.Color between
// the IHDR chunk and the PLTE or IDAT chunk, as Section 5.6, Table 7,
// requires, in the order cICP, mDCV, cLLI, iCCP, sRGB, gAMA, cHRM, and
// writes each as it is given: it converts no sample and chooses no colour
// chunk, so an Image that Decode returns is written again with the colour
// chunks it was read with, and one without colour chunks is written byte
// for byte as png.Encode writes its Pixels. The ICC profile is compressed
// with zlib at o.CompressionLevel; it is not read, so that its colour
// space is RGB for a colour image and greyscale for a greyscale one, as
// Section 11.3.2.3 requires, is for the caller to ensure. Decode reads
// back profiles of up to 16 MiB.
//
// Encode checks m before it writes anything, and returns a FormatError
// for a nil m or m.Pixels, an empty image or one more than 2^31-1 pixels
// in either direction, a paletted image whose palette has no colours or
// more than 256, or an index beyond them, and for colour chunks that PNG
// Third Edition does not allow:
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
// or 1 cannot be given, so neither is written. Encode returns an
// UnsupportedError for an image too wide for image/png to count the bits
// of a row of 64 bits per pixel in an int: more than 2^25-1 pixels where
// an int is 32 bits. An error from w is returned as is.
//
// Like png.Encode, Encode writes to w as it compresses the image, so an
// error from w can leave a partial datastream, and holds no more of the
// datastream in memory than png.Encoder does, besides the colour chunks.
func Encode(w io.Writer, m *Image, o *Options) error {
	if m == nil || m.Pixels == nil {
		return FormatError("nil image")
	}
	if err := checkPixels(m.Pixels); err != nil {
		return err
	}
	var level png.CompressionLevel
	if o != nil {
		level = o.CompressionLevel
	}
	chunks, err := m.Color.chunks(level)
	if err != nil {
		return err
	}
	cw := &colorWriter{w: w, chunks: chunks}
	enc := png.Encoder{CompressionLevel: level}
	if err := enc.Encode(cw, m.Pixels); err != nil {
		switch e := err.(type) {
		case png.FormatError:
			return FormatError(e)
		case png.UnsupportedError:
			return UnsupportedError(e)
		}
		return err
	}
	if cw.n < len(cw.head) {
		return errHeader
	}
	return nil
}

// checkPixels checks that png.Encode writes m as a valid PNG datastream,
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
	// png.Encode writes an image.PalettedImage with a color.Palette as
	// indexed colour, Section 11.2.2, which has 1 to 256 palette entries,
	// and copies its indices as they are; an index beyond the palette is
	// an error that png.Decode reports.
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
	if i := maxIndex(pm); i >= len(p) {
		return FormatError(fmt.Sprintf("palette index %d is beyond the %d colours of the palette", i, len(p)))
	}
	return nil
}

// maxIndex returns the largest palette index of m, whose bounds are not
// empty.
func maxIndex(m image.PalettedImage) int {
	b := m.Bounds()
	var hi uint8
	if p, ok := m.(*image.Paletted); ok {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for _, c := range p.Pix[p.PixOffset(b.Min.X, y):p.PixOffset(b.Max.X, y)] {
				hi = max(hi, c)
			}
		}
		return int(hi)
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			hi = max(hi, m.ColorIndexAt(x, y))
		}
	}
	return int(hi)
}

// colorWriter passes what png.Encoder writes on to w, and writes the
// colour chunks after the signature and the IHDR chunk, which png.Encoder
// writes first, Sections 5.2 and 5.6.
type colorWriter struct {
	w      io.Writer
	chunks []byte
	// head is the signature and the IHDR chunk, of which n bytes have
	// been written.
	head [len(signature) + 12 + ihdrLength]byte
	n    int
}

func (c *colorWriter) Write(p []byte) (int, error) {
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

// chunks checks the colour chunks of c, as Encode documents, and returns
// them as they are written, Section 5.3, with the ICC profile compressed
// at level.
func (c *Color) chunks(level png.CompressionLevel) ([]byte, error) {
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
		b, err := c.iccp(level)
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
// Edition that Encode documents, but for the length of the iCCP chunk,
// which iccp checks once it has compressed the profile.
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
		if _, err := latin1Name(c.ICCProfileName); err != nil {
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

// iccp returns the data of the iCCP chunk of c, Section 11.3.2.3: the
// profile name, a null separator, the compression method 0 and the
// profile compressed into a zlib datastream at level, Section 10.3.
func (c *Color) iccp(level png.CompressionLevel) ([]byte, error) {
	name, err := latin1Name(c.ICCProfileName)
	if err != nil {
		return nil, err
	}
	buf := bytes.NewBuffer(append(name, 0, 0))
	zw, err := zlib.NewWriterLevel(buf, zlibLevel(level))
	if err != nil {
		return nil, err
	}
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(c.ICCProfile); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	// Section 5.3: the length of a chunk's data is at most 2^31-1 bytes.
	if buf.Len() > maxUint31 {
		return nil, FormatError(fmt.Sprintf("iCCP chunk of %d bytes, more than 2^31-1", buf.Len()))
	}
	return buf.Bytes(), nil
}

// zlibLevel returns the zlib compression level for the png compression
// level l, as png.Encoder chooses it for the image data.
func zlibLevel(l png.CompressionLevel) int {
	switch l {
	case png.NoCompression:
		return zlib.NoCompression
	case png.BestSpeed:
		return zlib.BestSpeed
	case png.BestCompression:
		return zlib.BestCompression
	}
	return zlib.DefaultCompression
}

// latin1Name returns the profile name s, whose Latin-1 characters Color
// holds as a Go string, in the bytes of an iCCP chunk, or a FormatError
// for a name that Section 11.3.2.3 does not allow, as Decode checks it.
func latin1Name(s string) ([]byte, error) {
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
	if len(b) == 0 || len(b) > maxProfileName {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q of %d characters, not 1 to %d", s, len(b), maxProfileName))
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q has leading, trailing or consecutive spaces", s))
	}
	return b, nil
}

// appendChunk appends a chunk of type t and data b to out, Section 5.3:
// its Length, Chunk Type, Chunk Data and CRC.
func appendChunk(out []byte, t chunkType, b []byte) []byte {
	out = binary.BigEndian.AppendUint32(out, uint32(len(b)))
	out = append(out, t[:]...)
	out = append(out, b...)
	crc := crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, b)
	return binary.BigEndian.AppendUint32(out, crc)
}
