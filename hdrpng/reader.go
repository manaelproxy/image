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
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"math"
	"slices"

	"manael.org/x/image/internal/pngmeta"
)

// signature is the PNG signature, PNG Third Edition, Section 5.2.
const signature = "\x89PNG\r\n\x1a\n"

// chunkType is the type of a chunk, four bytes compared as a binary value,
// Section 5.3.
type chunkType [4]byte

func (t chunkType) String() string { return string(t[:]) }

var (
	typeIHDR = chunkType{'I', 'H', 'D', 'R'}
	typePLTE = chunkType{'P', 'L', 'T', 'E'}
	typeIDAT = chunkType{'I', 'D', 'A', 'T'}
	typeIEND = chunkType{'I', 'E', 'N', 'D'}
	typeTRNS = chunkType{'t', 'R', 'N', 'S'}
	typeCICP = chunkType{'c', 'I', 'C', 'P'}
	typeMDCV = chunkType{'m', 'D', 'C', 'V'}
	typeCLLI = chunkType{'c', 'L', 'L', 'I'}
	typeICCP = chunkType{'i', 'C', 'C', 'P'}
	typeSRGB = chunkType{'s', 'R', 'G', 'B'}
	typeGAMA = chunkType{'g', 'A', 'M', 'A'}
	typeCHRM = chunkType{'c', 'H', 'R', 'M'}
	typeEXIF = chunkType(pngmeta.TypeEXIf)
	typeITXT = chunkType(pngmeta.TypeITXt)
)

// xmpKeyword is the keyword of an iTXt chunk of XMP with the null
// separator that ends it, Section 11.3.3.4, as the chunk's data starts.
const xmpKeyword = pngmeta.XMPKeyword + "\x00"

// exifMarkLength is the length of the byte-order mark that starts the
// Exif of an eXIf chunk, Section 11.3.4.5.2.
const exifMarkLength = 4

// colorChunks are the colour chunks that the scanner reads, in the order
// of the bits that record which of them it has seen. Each may appear
// once, before PLTE and IDAT, Section 5.6, Table 7.
var colorChunks = [...]chunkType{typeCICP, typeMDCV, typeCLLI, typeICCP, typeSRGB, typeGAMA, typeCHRM}

const (
	// maxUint31 is the largest PNG four-byte unsigned integer, Section
	// 7.1, and the longest chunk data, Section 5.3.
	maxUint31 = 1<<31 - 1

	// ihdrLength is the length of the IHDR chunk, Section 11.2.1.
	ihdrLength = 13

	// maxPixels is the most pixels of an image that Decode decodes:
	// 2^28, for which image/png allocates up to 8 bytes per pixel, and
	// one fewer where an int is 32 bits, so that an int counts those
	// bytes.
	maxPixels = min(1<<28, math.MaxInt/8)
)

// The colour types of Section 11.2.1, Table 12.
const (
	colorGray           = 0
	colorTrueColor      = 2
	colorIndexed        = 3
	colorGrayAlpha      = 4
	colorTrueColorAlpha = 6
)

// scanner reads the chunks of a PNG datastream, checks them against the
// rules of Sections 5 and 11 that bear on the colour chunks, the metadata
// chunks and the datastream that it gives image/png, and reads the colour
// and metadata chunks. It keeps, in out, a datastream of the chunks that
// image/png decodes the image from, IHDR, PLTE, tRNS, IDAT and IEND, so
// that the other ancillary chunks that image/png ignores take no memory,
// but for the eXIf chunk and the first iTXt chunk of XMP, which Decode
// keeps.
type scanner struct {
	r io.Reader
	// config stops the scanner at the first IDAT chunk, for DecodeConfig.
	config bool
	out    []byte
	buf    [4096]byte
	crcBuf [4]byte
	crc    uint32

	colorType, depth  uint8
	width, height     int
	seenColor         uint8
	havePLTE          bool
	inIDAT, afterIDAT bool
	color             Color

	// haveEXIF is set once the eXIf chunk has been read, which may occur
	// once, and haveXMP once the first iTXt chunk of XMP has.
	haveEXIF, haveXMP bool
	// exif is the Exif of the eXIf chunk, checked as it is read, and xmp
	// the data of the first iTXt chunk of XMP, which Decode parses once
	// every chunk has been checked. DecodeConfig keeps neither.
	exif, xmp []byte
	// exifMark holds the start of the eXIf chunk's data, its byte-order
	// mark, until the chunk's CRC has been checked.
	exifMark [exifMarkLength]byte
}

// Decode reads a PNG image from r and returns its samples, as png.Decode
// returns them, its colour chunks, as Color describes them, and its Exif
// and XMP.
//
// It reads the datastream to the end of its IEND chunk, and checks every
// chunk before it decodes the image: the signature, every CRC, the colour
// chunks as Color describes them, and the order of the chunks that it
// reads. It then decodes the image with image/png from the IHDR, PLTE,
// tRNS, IDAT and IEND chunks, which hold everything that image/png reads,
// so that the samples are exactly those that png.Decode returns. An APNG
// datastream is read as a still image: its default image, which a decoder
// without APNG support displays.
//
// The Exif is that of the eXIf chunk, Section 11.3.4.5, and the XMP the
// text of the first iTXt chunk with the keyword XML:com.adobe.xmp,
// Section 11.3.3.1, Table 21, decompressed if it is compressed. Other
// iTXt chunks, the other text chunks and later iTXt chunks of XMP are
// read past. Section 5.6, Table 7, allows one eXIf chunk, before IDAT; a
// second one, or one after IDAT, returns a FormatError, as does one that
// does not start with a byte-order mark, "II*\x00" or "MM\x00*", which
// Section 11.3.4.5.2 has a decoder check. Once every chunk has been
// checked, and before the image is decoded, the iTXt chunk of XMP is
// parsed, and one that Section 11.3.3.4 does not allow returns a
// FormatError. Exif of more than 16 MiB returns an UnsupportedError
// before anything is allocated for it, and compressed XMP once 16 MiB and
// one more byte have been decompressed. The metadata is not parsed or
// applied, so XMP is returned without a check that it is UTF-8.
//
// Decode returns a FormatError for a malformed datastream, including one
// that image/png reads but that breaks a rule of PNG Third Edition on the
// colour chunks, on the metadata chunks or on the order of chunks, an
// UnsupportedError for an unknown critical chunk, an image of more than
// 2^28 pixels or an ICC profile, Exif or XMP of more than 16 MiB, and
// io.ErrUnexpectedEOF for a datastream that ends before its IEND chunk.
func Decode(r io.Reader) (*Image, error) {
	s := &scanner{r: r}
	if err := s.scan(); err != nil {
		return nil, err
	}
	xmp, err := s.parseXMP()
	if err != nil {
		return nil, err
	}
	m, err := png.Decode(bytes.NewReader(s.out))
	if err != nil {
		return nil, imageError(err)
	}
	if b := m.Bounds(); b != image.Rect(0, 0, s.width, s.height) {
		return nil, FormatError(fmt.Sprintf("image/png decoded a %v image for a %dx%d datastream", b, s.width, s.height))
	}
	return &Image{Pixels: m, Color: s.color, Exif: s.exif, XMP: xmp}, nil
}

// DecodeConfig returns the configuration of a PNG image, as
// png.DecodeConfig does, with its colour chunks, without decoding its
// image data. It reads r up to the header of the first IDAT chunk, since
// every colour chunk comes before it, and checks what it reads as Decode
// does, returning the same errors for it, but for the iTXt chunk of XMP,
// which it does not parse, since such a chunk may also follow the image
// data. It checks the place and number of the eXIf chunk, and the size and
// byte-order mark of its Exif, but returns neither the Exif nor the XMP.
// It keeps only the IHDR, PLTE and tRNS chunks, of at most 768 bytes, and
// the colour chunks, so that it allocates a fixed amount whatever the
// input, but for an ICC profile, which takes up to the size of its iCCP
// chunk and 16 MiB decompressed.
func DecodeConfig(r io.Reader) (Config, error) {
	s := &scanner{r: r, config: true}
	if err := s.scan(); err != nil {
		return Config{}, err
	}
	c, err := png.DecodeConfig(bytes.NewReader(s.out))
	if err != nil {
		return Config{}, imageError(err)
	}
	return Config{Config: c, Color: s.color}, nil
}

// imageError returns an error of image/png as one of the package. The
// datastream it decodes is complete, so an error of its zlib data,
// including one that ends early, is a FormatError.
func imageError(err error) error {
	switch e := err.(type) {
	case png.FormatError:
		return FormatError("image data: " + string(e))
	case png.UnsupportedError:
		return UnsupportedError("image data: " + string(e))
	}
	return FormatError("image data: " + err.Error())
}

// eof turns the io.EOF of a stream that ends before its IEND chunk into
// io.ErrUnexpectedEOF; any other error is returned as is.
func eof(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// isLetter reports whether c is an ISO 646 letter, the only bytes a chunk
// type may hold, Section 5.3.
func isLetter(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z'
}

// scan reads the datastream of s.r.
func (s *scanner) scan() error {
	b := s.buf[:len(signature)]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return eof(err)
	}
	// Section 13.1: decoders should verify all eight bytes of the
	// signature.
	if string(b) != signature {
		return FormatError("not a PNG file")
	}
	s.out = append(s.out, signature...)
	// Section 5.6, Table 7: IHDR shall be first.
	t, n, err := s.next()
	if err != nil {
		return err
	}
	if t != typeIHDR {
		return FormatError(fmt.Sprintf("first chunk is %v, not IHDR", t))
	}
	if err := s.header(n); err != nil {
		return err
	}
	for {
		t, n, err := s.next()
		if err != nil {
			return err
		}
		if s.inIDAT && t != typeIDAT {
			s.inIDAT, s.afterIDAT = false, true
		}
		switch t {
		case typeIHDR:
			return FormatError("more than one IHDR chunk")
		case typePLTE:
			switch {
			case s.havePLTE:
				return FormatError("more than one PLTE chunk")
			case s.inIDAT || s.afterIDAT:
				return FormatError("PLTE chunk after IDAT")
			}
			// image/png checks the PLTE and tRNS chunks and their place;
			// they are bounded here, so that a long one is not kept, by
			// their largest lengths, of 256 entries, Sections 11.2.2 and
			// 11.3.1.1.
			if n > 3*256 {
				return FormatError(fmt.Sprintf("PLTE chunk of %d bytes", n))
			}
			s.havePLTE = true
			err = s.keep(t, n)
		case typeTRNS:
			if n > 256 {
				return FormatError(fmt.Sprintf("tRNS chunk of %d bytes", n))
			}
			err = s.keep(t, n)
		case typeIDAT:
			if s.afterIDAT {
				// Table 7: multiple IDAT chunks shall be consecutive.
				// image/png ignores IDAT chunks after the image data, and
				// the scanner drops the chunks between them, so it
				// rejects them rather than change what image/png reads.
				return FormatError("IDAT chunks are not consecutive")
			}
			if s.colorType == colorIndexed && !s.havePLTE {
				return FormatError("indexed-colour image without a PLTE chunk before IDAT")
			}
			if s.config {
				// png.DecodeConfig reads an indexed-colour image up to
				// the header of the first IDAT chunk, for its tRNS chunk.
				s.out = binary.BigEndian.AppendUint32(s.out, n)
				s.out = append(s.out, t[:]...)
				return s.checkColor()
			}
			s.inIDAT = true
			err = s.keep(t, n)
		case typeIEND:
			if !s.inIDAT && !s.afterIDAT {
				return FormatError("no IDAT chunk")
			}
			if err := s.keep(t, n); err != nil {
				return err
			}
			return s.checkColor()
		case typeEXIF:
			err = s.exifChunk(n)
		case typeITXT:
			err = s.textChunk(n)
		default:
			if i := slices.Index(colorChunks[:], t); i >= 0 {
				err = s.colorChunk(i, t, n)
				break
			}
			// Section 13.1: an unknown critical chunk is fatal to a
			// decoder that extracts the image, and an unknown ancillary
			// chunk is never an error. Bit 5 of the first byte is 0 for a
			// critical chunk, Section 5.4.
			if t[0]&0x20 == 0 {
				return UnsupportedError(fmt.Sprintf("unknown critical chunk %v", t))
			}
			err = s.skip(t, n)
		}
		if err != nil {
			return err
		}
	}
}

// next reads the Length and Chunk Type of the next chunk, Section 5.3, and
// starts its CRC.
func (s *scanner) next() (chunkType, uint32, error) {
	b := s.buf[:8]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return chunkType{}, 0, eof(err)
	}
	n := binary.BigEndian.Uint32(b)
	t := chunkType(b[4:8])
	for _, c := range t {
		if !isLetter(c) {
			return chunkType{}, 0, FormatError(fmt.Sprintf("invalid chunk type %q", t.String()))
		}
	}
	if n > maxUint31 {
		return chunkType{}, 0, FormatError(fmt.Sprintf("%v chunk length %d exceeds 2^31-1", t, n))
	}
	s.crc = crc32.Update(0, crc32.IEEETable, b[4:8])
	return t, n, nil
}

// checkCRC reads the CRC of a chunk of type t whose data has been read,
// and checks it against the data, Section 5.5, so that the data is
// checked before it is used, Section 13.1. It returns the CRC as it is
// stored.
func (s *scanner) checkCRC(t chunkType) ([]byte, error) {
	b := s.crcBuf[:]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return nil, eof(err)
	}
	if binary.BigEndian.Uint32(b) != s.crc {
		return nil, FormatError(fmt.Sprintf("%v chunk CRC mismatch", t))
	}
	return b, nil
}

// skip reads past the n bytes of data of a chunk of type t and its CRC,
// which it checks.
func (s *scanner) skip(t chunkType, n uint32) error {
	for n > 0 {
		b := s.buf[:min(n, uint32(len(s.buf)))]
		if _, err := io.ReadFull(s.r, b); err != nil {
			return eof(err)
		}
		s.crc = crc32.Update(s.crc, crc32.IEEETable, b)
		n -= uint32(len(b))
	}
	_, err := s.checkCRC(t)
	return err
}

// appendData reads n bytes of chunk data and appends them to dst. dst
// grows as the data arrives, so that its size follows the input rather
// than the chunk's Length.
func (s *scanner) appendData(dst []byte, n uint32) ([]byte, error) {
	for n > 0 {
		k := min(n, 1<<16)
		dst = slices.Grow(dst, int(k))
		b := dst[len(dst) : len(dst)+int(k)]
		if _, err := io.ReadFull(s.r, b); err != nil {
			return nil, eof(err)
		}
		s.crc = crc32.Update(s.crc, crc32.IEEETable, b)
		dst = dst[:len(dst)+int(k)]
		n -= k
	}
	return dst, nil
}

// keep reads a chunk of type t with n bytes of data, checks its CRC, and
// appends the whole chunk to the datastream for image/png.
func (s *scanner) keep(t chunkType, n uint32) error {
	s.out = binary.BigEndian.AppendUint32(s.out, n)
	s.out = append(s.out, t[:]...)
	var err error
	if s.out, err = s.appendData(s.out, n); err != nil {
		return err
	}
	crc, err := s.checkCRC(t)
	if err != nil {
		return err
	}
	s.out = append(s.out, crc...)
	return nil
}

// read reads the n bytes of data of a chunk of type t, which the caller
// has bounded, and checks its CRC.
func (s *scanner) read(t chunkType, n uint32) ([]byte, error) {
	b := s.buf[:n]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return nil, eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, b)
	if _, err := s.checkCRC(t); err != nil {
		return nil, err
	}
	return b, nil
}

// header reads an IHDR chunk of n bytes, Section 11.2.1, and keeps it.
func (s *scanner) header(n uint32) error {
	if n != ihdrLength {
		return FormatError(fmt.Sprintf("IHDR chunk is %d bytes, want %d", n, ihdrLength))
	}
	if err := s.keep(typeIHDR, n); err != nil {
		return err
	}
	b := s.out[len(s.out)-4-ihdrLength : len(s.out)-4]
	w, h := binary.BigEndian.Uint32(b[0:]), binary.BigEndian.Uint32(b[4:])
	// Zero is an invalid value, and both are four-byte unsigned integers.
	if w == 0 || h == 0 || w > maxUint31 || h > maxUint31 {
		return FormatError(fmt.Sprintf("invalid image size %dx%d", w, h))
	}
	s.depth, s.colorType = b[8], b[9]
	// Table 12: the allowed bit depths of each colour type.
	var ok bool
	switch s.colorType {
	case colorGray:
		ok = s.depth == 1 || s.depth == 2 || s.depth == 4 || s.depth == 8 || s.depth == 16
	case colorIndexed:
		ok = s.depth == 1 || s.depth == 2 || s.depth == 4 || s.depth == 8
	case colorTrueColor, colorGrayAlpha, colorTrueColorAlpha:
		ok = s.depth == 8 || s.depth == 16
	}
	if !ok {
		return FormatError(fmt.Sprintf("bit depth %d with color type %d", s.depth, s.colorType))
	}
	// Section 13.2: decoders shall report an unrecognized compression
	// method. Only method 0 of each field is defined, Sections 10.1, 9.1
	// and 8.1.
	if b[10] != 0 {
		return FormatError(fmt.Sprintf("unknown compression method %d", b[10]))
	}
	if b[11] != 0 {
		return FormatError(fmt.Sprintf("unknown filter method %d", b[11]))
	}
	if b[12] > 1 {
		return FormatError(fmt.Sprintf("unknown interlace method %d", b[12]))
	}
	if uint64(w)*uint64(h) > maxPixels {
		return UnsupportedError(fmt.Sprintf("image of %dx%d pixels, more than %d", w, h, maxPixels))
	}
	s.width, s.height = int(w), int(h)
	return nil
}

// colorChunk reads the colour chunk of type t, colorChunks[i], with n
// bytes of data.
func (s *scanner) colorChunk(i int, t chunkType, n uint32) error {
	// Table 7: each colour chunk appears at most once, before PLTE and
	// IDAT.
	switch {
	case s.seenColor&(1<<i) != 0:
		return FormatError(fmt.Sprintf("more than one %v chunk", t))
	case s.inIDAT || s.afterIDAT:
		return FormatError(fmt.Sprintf("%v chunk after IDAT", t))
	case s.havePLTE:
		return FormatError(fmt.Sprintf("%v chunk after PLTE", t))
	}
	s.seenColor |= 1 << i
	if t == typeICCP {
		return s.iccp(n)
	}
	// The other colour chunks have a fixed length, which a decoder should
	// check, Section 13.2.
	var want uint32
	switch t {
	case typeCICP:
		want = 4
	case typeMDCV:
		want = 24
	case typeCLLI:
		want = 8
	case typeSRGB:
		want = 1
	case typeGAMA:
		want = 4
	case typeCHRM:
		want = 32
	}
	if n != want {
		return FormatError(fmt.Sprintf("%v chunk is %d bytes, want %d", t, n, want))
	}
	b, err := s.read(t, n)
	if err != nil {
		return err
	}
	// Section 7.1: a PNG four-byte unsigned integer is at most 2^31-1.
	for i := 0; t != typeCICP && t != typeSRGB && i < len(b); i += 4 {
		if t == typeMDCV && i < 16 {
			continue
		}
		if v := binary.BigEndian.Uint32(b[i:]); v > maxUint31 {
			return FormatError(fmt.Sprintf("%v chunk value %d exceeds 2^31-1", t, v))
		}
	}
	c := &s.color
	switch t {
	case typeCICP:
		// Section 11.3.2.6: matrix coefficients shall be 0, since RGB is
		// the only colour model of PNG, and the video full range flag
		// of ITU-T H.273 is 0 or 1.
		if b[2] != 0 {
			return FormatError(fmt.Sprintf("cICP matrix coefficients %d, not 0 for RGB", b[2]))
		}
		if b[3] > 1 {
			return FormatError(fmt.Sprintf("cICP video full range flag %d", b[3]))
		}
		c.CICP = &CICP{ColorPrimaries: b[0], TransferFunction: b[1], FullRange: b[3] == 1}
	case typeMDCV:
		// Table 19: the chromaticities are two-byte unsigned integers.
		d := &MasteringDisplay{}
		for k := range 3 {
			d.Primaries[k] = [2]uint16{binary.BigEndian.Uint16(b[4*k:]), binary.BigEndian.Uint16(b[4*k+2:])}
		}
		d.WhitePoint = [2]uint16{binary.BigEndian.Uint16(b[12:]), binary.BigEndian.Uint16(b[14:])}
		d.MaxLuminance, d.MinLuminance = binary.BigEndian.Uint32(b[16:]), binary.BigEndian.Uint32(b[20:])
		c.MasteringDisplay = d
	case typeCLLI:
		c.ContentLightLevel = &ContentLightLevel{MaxCLL: binary.BigEndian.Uint32(b), MaxFALL: binary.BigEndian.Uint32(b[4:])}
	case typeSRGB:
		// Section 11.3.2.5: only the values of Table 16 shall be used.
		if b[0] > uint8(AbsoluteColorimetric) {
			return FormatError(fmt.Sprintf("sRGB rendering intent %d", b[0]))
		}
		ri := RenderingIntent(b[0])
		c.SRGB = &ri
	case typeGAMA:
		g := binary.BigEndian.Uint32(b)
		if g == 0 {
			return FormatError("gAMA chunk with a gamma of 0")
		}
		c.Gamma = g
	case typeCHRM:
		ch := &Chromaticities{}
		for k, xy := range []*[2]uint32{&ch.WhitePoint, &ch.Red, &ch.Green, &ch.Blue} {
			*xy = [2]uint32{binary.BigEndian.Uint32(b[8*k:]), binary.BigEndian.Uint32(b[8*k+4:])}
		}
		c.Chromaticities = ch
	}
	return nil
}

// iccp reads an iCCP chunk of n bytes, Section 11.3.2.3.
func (s *scanner) iccp(n uint32) error {
	data, err := s.appendData(nil, n)
	if err != nil {
		return err
	}
	if _, err := s.checkCRC(typeICCP); err != nil {
		return err
	}
	name, profile, err := pngmeta.ParseICCP(data)
	if err != nil {
		return metaError(err)
	}
	s.color.ICCProfileName, s.color.ICCProfile = name, profile
	return nil
}

// exifChunk reads an eXIf chunk of n bytes, Section 11.3.4.5, whose data
// is the Exif, and checks its size and byte-order mark.
func (s *scanner) exifChunk(n uint32) error {
	// Section 5.6, Table 7: one eXIf chunk, before IDAT.
	switch {
	case s.haveEXIF:
		return FormatError("more than one eXIf chunk")
	case s.inIDAT || s.afterIDAT:
		return FormatError("eXIf chunk after IDAT")
	case n > pngmeta.MaxSize:
		return UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than %d", n, pngmeta.MaxSize))
	}
	s.haveEXIF = true
	// The byte-order mark is read apart from the rest of the data, which
	// DecodeConfig does not keep, and checked after the CRC.
	mark := s.exifMark[:min(n, exifMarkLength)]
	if _, err := io.ReadFull(s.r, mark); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, mark)
	rest := n - uint32(len(mark))
	if s.config {
		if err := s.skip(typeEXIF, rest); err != nil {
			return err
		}
	} else {
		exif, err := s.appendData(append([]byte(nil), mark...), rest)
		if err != nil {
			return err
		}
		if _, err := s.checkCRC(typeEXIF); err != nil {
			return err
		}
		s.exif = exif
	}
	// Section 11.3.4.5.2: decoders should check the byte-order mark.
	if _, err := pngmeta.ParseEXIf(mark); err != nil {
		return metaError(err)
	}
	return nil
}

// textChunk reads an iTXt chunk of n bytes, Section 11.3.3.4. Decode
// keeps the data of the first one with the keyword of XMP, Section
// 11.3.3.1, Table 21, for parseXMP; any other is read past, after as much
// of its keyword as tells it apart, as DecodeConfig reads past them all.
func (s *scanner) textChunk(n uint32) error {
	if s.config || s.haveXMP {
		return s.skip(typeITXT, n)
	}
	key := s.buf[:min(n, uint32(len(xmpKeyword)))]
	if _, err := io.ReadFull(s.r, key); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, key)
	rest := n - uint32(len(key))
	if string(key) != xmpKeyword {
		return s.skip(typeITXT, rest)
	}
	s.haveXMP = true
	data, err := s.appendData(append([]byte(nil), key...), rest)
	if err != nil {
		return err
	}
	if _, err := s.checkCRC(typeITXT); err != nil {
		return err
	}
	s.xmp = data
	return nil
}

// parseXMP parses the iTXt chunk of XMP that the scanner kept, and returns
// its text, or nil when the datastream holds none or its text is empty.
func (s *scanner) parseXMP() ([]byte, error) {
	if !s.haveXMP {
		return nil, nil
	}
	xmp, _, err := pngmeta.ParseXMP(s.xmp)
	s.xmp = nil
	if err != nil {
		return nil, metaError(err)
	}
	if len(xmp) == 0 {
		return nil, nil
	}
	return xmp, nil
}

// checkColor checks the colour chunks together, once the last of them
// has been read: Section 11.3.2.7 has a cICP chunk accompany the use of
// mDCV.
func (s *scanner) checkColor() error {
	if s.color.MasteringDisplay != nil && s.color.CICP == nil {
		return FormatError("mDCV chunk without a cICP chunk")
	}
	return nil
}
