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
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	stdpng "image/png"
	"io"
	"math"
	"slices"
	"strconv"
	"unicode/utf8"
)

// xmpPrefix is the keyword of an iTXt chunk of XMP with the null
// separator that ends it, Section 11.3.3.4, as the chunk's data starts.
const xmpPrefix = xmpKeyword + "\x00"

const (
	// maxPixels is the most pixels that the images DecodeAll decodes may
	// hold together, the default image included.
	maxPixels = 1 << 28
	// maxCanvas is the most pixels of the default image, and so of the
	// output buffer: maxPixels where an int is 64 bits, and one fewer
	// where it is 32 bits, so that the output buffer that Canvases
	// allocates at 8 bytes per pixel, and the default image that
	// image/png allocates at up to as many, can be indexed by an int.
	maxCanvas = min(maxPixels, math.MaxInt/8)
	// maxFrames is the most frames DecodeAll returns.
	maxFrames = 1 << 16
)

// colorChunks are the colour chunks that the scanner reads, in the order
// of the bits that record which of them it has seen. Each may appear
// once, before PLTE and IDAT, Section 5.6, Table 7.
var colorChunks = [...]chunkType{typeCICP, typeMDCV, typeCLLI, typeICCP, typeSRGB, typeGAMA, typeCHRM}

// Decode reads a PNG image from r and returns it as image/png's Decode
// does: the samples of the default image, at the bit depth of the
// datastream and with its alpha, as they are coded. The colour chunks
// are not applied, so the samples of a PQ or HLG image are returned as
// they are coded, as image.Decode returns them; DecodeHDR returns them
// with the colour chunks that describe them. An error of image/png is
// returned as a FormatError or UnsupportedError of the package with the
// same message, and any other error as image/png returns it.
func Decode(r io.Reader) (image.Image, error) {
	m, err := stdpng.Decode(r)
	if err != nil {
		return nil, stdError(err)
	}
	return m, nil
}

// DecodeConfig returns the colour model and dimensions of a PNG image
// without decoding the entire image, as image/png's DecodeConfig does,
// and returns its errors as Decode does.
func DecodeConfig(r io.Reader) (image.Config, error) {
	c, err := stdpng.DecodeConfig(r)
	if err != nil {
		return image.Config{}, stdError(err)
	}
	return c, nil
}

// stdError returns an error of image/png's Decode, DecodeConfig or
// Encode as one of the package, with the same message, which both
// packages prefix with "png: ".
func stdError(err error) error {
	switch e := err.(type) {
	case stdpng.FormatError:
		return FormatError(e)
	case stdpng.UnsupportedError:
		return UnsupportedError(e)
	}
	return err
}

// DecodeAll reads a PNG datastream from r and returns its default image
// and frames. An APNG datastream, PNG Third Edition, Section 4.9, returns
// each frame as it is coded: Canvases assembles them into what a viewer
// displays. A datastream without an acTL chunk returns its image as the
// default image and as one frame, displayed for 0 seconds and played once.
//
// DecodeAll reads r to the end of the IEND chunk, and checks every chunk
// before it decodes any image: the signature, the CRCs, the order of the
// chunks, the sequence numbers, the fields of IHDR, PLTE, tRNS, acTL and
// fcTL, and the colour chunks, as DecodeHDR checks them. Each image is
// then decoded by image/png from a datastream that carries the frame's
// width and height and every chunk that image/png reads from the
// original: the rest of IHDR, PLTE and tRNS, which Section 11.3.6.3 has
// every frame inherit. Other chunks do not change the pixels that
// image/png returns.
//
// The colour chunks are returned in the Animation's Color as DecodeHDR
// returns them, with or without an acTL chunk, and are not applied to the
// samples. The Exif and XMP of the datastream are returned in the
// Animation, as DecodeHDR returns them: the Exif of the eXIf chunk,
// Section 11.3.4.5, and, as XMP, the text of the first iTXt chunk with the
// keyword XML:com.adobe.xmp, Section 11.3.3.1, Table 21, decompressed if
// it is compressed. Other iTXt chunks, the other text chunks and the
// other ancillary chunks are read past. Section 5.6, Table 7, allows one
// eXIf chunk, before IDAT; a second one, or one after IDAT, returns a
// FormatError, as does an eXIf chunk that does not start with a
// byte-order mark, "II*\x00" or "MM\x00*", which Section 11.3.4.5.2 has a
// decoder check. Once every chunk has been checked, and before any image
// is decoded, the iCCP chunk and the iTXt chunk of XMP are parsed, and one
// that Section 11.3.2.3 or 11.3.3.4 does not allow returns a FormatError.
// An item of more than 16 MiB returns an UnsupportedError: Exif before
// anything is allocated for it, and an ICC profile or compressed XMP once
// 16 MiB and one more byte have been decompressed. The metadata is not
// parsed or applied, so XMP is returned without a check that it is UTF-8.
//
// The default image may be at most 2^28 pixels, and the images that
// DecodeAll decodes, the default image and the frames from fdAT chunks,
// may hold at most 2^28 pixels together; there may be at most 65536
// frames. Where an int is 32 bits, the default image may be at most
// 2^28-1 pixels, so that an output buffer of 8 bytes per pixel can be
// indexed by an int. A larger datastream returns an UnsupportedError
// before anything is decoded. Memory use is thus bounded by the size of
// the input, by 16 MiB for each of a decompressed ICC profile and XMP,
// and by the size of the images: image/png holds each image in up to 8
// bytes per pixel, and allocates as much again for an interlaced one while
// it decodes it, an image for each pass that it merges into the result.
// DecodeAllConfig reports the number and the pixels of the frames, so that
// a caller can check them against a smaller budget first.
//
// A truncated datastream returns io.ErrUnexpectedEOF and a malformed one a
// FormatError; Section 13.1 makes an out-of-order APNG chunk an error. An
// unknown critical chunk returns an UnsupportedError. A viewer that falls
// back to the default image on such an error, as Section 13.1 recommends,
// reads it with Decode. An error from r is returned as is.
func DecodeAll(r io.Reader) (*Animation, error) {
	s, err := scan(r, scanAll)
	if err != nil {
		return nil, err
	}
	xmp, err := s.metadata()
	if err != nil {
		return nil, err
	}
	a := &Animation{Config: s.config(), LoopCount: 1, Color: s.color, Exif: s.exif, XMP: xmp}
	a.Default, err = s.decodeImage(s.defaultData, image.Rect(0, 0, s.width, s.height))
	if err != nil {
		return nil, wrapError("default image", err)
	}
	s.defaultData = nil
	if !s.animated {
		a.DefaultIsFrame = true
		a.Frames = []Frame{{Image: a.Default}}
		return a, nil
	}
	a.LoopCount = s.numPlays
	a.DefaultIsFrame = s.defaultIsFrame
	a.Frames = make([]Frame, len(s.frames))
	for i := range s.frames {
		f := &s.frames[i]
		m := a.Default
		if i > 0 || !s.defaultIsFrame {
			m, err = s.decodeImage(f.data, f.rect)
			if err != nil {
				return nil, wrapError("frame "+strconv.Itoa(i), err)
			}
			// The data is no longer needed once the frame is decoded.
			f.data = nil
		}
		a.Frames[i] = Frame{Image: m, DelayNum: f.delayNum, DelayDen: f.delayDen, Blend: f.blend, Dispose: f.dispose}
	}
	return a, nil
}

// DecodeAllConfig returns the output buffer, the number of frames and the
// number of pixels of the images of a PNG datastream without decoding any
// of them, so that a caller can check them against its budget before
// calling DecodeAll, as DecodeConfig lets it before Decode. It reads r to
// the end of the IEND chunk and checks every chunk as DecodeAll does,
// returning the same errors for them, including the UnsupportedError for
// a datastream beyond DecodeAll's limits, but keeps none of the image
// data or metadata: it reads as many bytes as DecodeAll and allocates a
// fixed amount, whatever the input. It checks the place and number of the
// metadata chunks and the size and byte-order mark of the Exif, but does
// not decompress the image data, nor parse the iCCP chunk and the iTXt
// chunk of XMP, whose errors only DecodeAll finds.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	s, err := scan(r, scanAllConfig)
	if err != nil {
		return AnimationConfig{}, err
	}
	c := AnimationConfig{Config: s.config(), Frames: 1, FramePixels: int(s.pixels)}
	if s.animated {
		c.Frames = s.count
	}
	return c, nil
}

// DecodeHDR reads a PNG image from r and returns its samples, as Decode
// returns them, its colour chunks, as Color describes them, and its Exif
// and XMP.
//
// It reads the datastream to the end of its IEND chunk, and checks every
// chunk before it decodes the image, as DecodeAll does: the signature,
// every CRC, the order of the chunks, the fields of IHDR, PLTE, tRNS and
// of the chunks of an animation, and the colour chunks as Color describes
// them. It then decodes the image with image/png from the IHDR, PLTE,
// tRNS and IDAT chunks, which hold everything that image/png reads, so
// that the samples are exactly those that Decode returns. An APNG
// datastream is read as a still image: its default image, which a decoder
// without APNG support displays, and its frames are checked but not kept.
//
// The Exif is that of the eXIf chunk, Section 11.3.4.5, and the XMP the
// text of the first iTXt chunk with the keyword XML:com.adobe.xmp,
// Section 11.3.3.1, Table 21, decompressed if it is compressed. Other
// iTXt chunks, the other text chunks and later iTXt chunks of XMP are
// read past. Section 5.6, Table 7, allows one eXIf chunk, before IDAT; a
// second one, or one after IDAT, returns a FormatError, as does one that
// does not start with a byte-order mark, "II*\x00" or "MM\x00*", which
// Section 11.3.4.5.2 has a decoder check. Once every chunk has been
// checked, and before the image is decoded, the iCCP chunk and the iTXt
// chunk of XMP are parsed, and one that Section 11.3.2.3 or 11.3.3.4 does
// not allow returns a FormatError. Exif of more than 16 MiB returns an
// UnsupportedError before anything is allocated for it, and an ICC
// profile or compressed XMP once 16 MiB and one more byte have been
// decompressed. The metadata is not parsed or applied, so XMP is returned
// without a check that it is UTF-8.
//
// DecodeHDR returns a FormatError for a malformed datastream, including
// one that image/png reads but that breaks a rule of PNG Third Edition on
// the colour chunks, on the metadata chunks or on the order of chunks, an
// UnsupportedError for an unknown critical chunk, an image of more than
// 2^28 pixels or an ICC profile, Exif or XMP of more than 16 MiB, and
// io.ErrUnexpectedEOF for a datastream that ends before its IEND chunk.
func DecodeHDR(r io.Reader) (*HDRImage, error) {
	s, err := scan(r, scanHDR)
	if err != nil {
		return nil, err
	}
	xmp, err := s.metadata()
	if err != nil {
		return nil, err
	}
	m, err := s.decodeImage(s.defaultData, image.Rect(0, 0, s.width, s.height))
	if err != nil {
		return nil, wrapError("image data", err)
	}
	return &HDRImage{Pixels: m, Color: s.color, Exif: s.exif, XMP: xmp}, nil
}

// DecodeHDRConfig returns the configuration of a PNG image, as
// DecodeConfig does, with its colour chunks, without decoding its image
// data. It reads r up to the header of the first IDAT chunk, since every
// colour chunk comes before it, and checks what it reads as DecodeHDR
// does, returning the same errors for it, but for the iTXt chunk of XMP,
// which it does not parse, since such a chunk may also follow the image
// data. It checks the place and number of the eXIf chunk, and the size and
// byte-order mark of its Exif, but returns neither the Exif nor the XMP.
// It keeps only the IHDR, PLTE and tRNS chunks, of at most 1037 bytes,
// and the colour chunks, so that it allocates a fixed amount whatever the
// input, but for an ICC profile, which takes up to the size of its iCCP
// chunk and 16 MiB decompressed.
func DecodeHDRConfig(r io.Reader) (HDRConfig, error) {
	s, err := scan(r, scanHDRConfig)
	if err != nil {
		return HDRConfig{}, err
	}
	if _, err := s.metadata(); err != nil {
		return HDRConfig{}, err
	}
	c, err := stdpng.DecodeConfig(s.stream(nil, image.Rect(0, 0, s.width, s.height)))
	if err != nil {
		return HDRConfig{}, wrapError("image data", err)
	}
	return HDRConfig{Config: c, Color: s.color}, nil
}

// scanMode is what a scanner reads a datastream for, which says what it
// keeps of it and which limits it applies.
type scanMode uint8

const (
	// scanAll is for DecodeAll: the scanner keeps the image data of the
	// default image and of the frames, and the metadata, within the
	// limits on pixels and frames.
	scanAll scanMode = iota
	// scanAllConfig is for DecodeAllConfig: it keeps nothing that depends
	// on the input, within the same limits.
	scanAllConfig
	// scanHDR is for DecodeHDR: it keeps the image data of the default
	// image and the metadata, and checks the frames without keeping or
	// counting them, since only the default image is decoded.
	scanHDR
	// scanHDRConfig is for DecodeHDRConfig: it stops at the first IDAT
	// chunk, and keeps the iCCP chunk but no other metadata.
	scanHDRConfig
	// scanEncoded is for EncodeAll, to check what image/png wrote for an
	// image: it keeps the image data, without the limits, since the image
	// is not decoded and EncodeAll writes images up to the size that PNG
	// allows.
	scanEncoded
)

// keepImage reports whether the scanner keeps the image data of the
// default image, keepFrames that of the frames, keepICCP the iCCP chunk,
// and keepMetadata the eXIf chunk and the first iTXt chunk of XMP.
func (m scanMode) keepImage() bool    { return m == scanAll || m == scanHDR || m == scanEncoded }
func (m scanMode) keepFrames() bool   { return m == scanAll }
func (m scanMode) keepICCP() bool     { return m == scanAll || m == scanHDR || m == scanHDRConfig }
func (m scanMode) keepMetadata() bool { return m == scanAll || m == scanHDR }

// limitFrames reports whether the scanner applies DecodeAll's limits on
// the frames and their pixels, and limitImage the limit on the pixels of
// the default image.
func (m scanMode) limitFrames() bool { return m == scanAll || m == scanAllConfig }
func (m scanMode) limitImage() bool  { return m != scanEncoded }

// codedFrame is a frame whose fcTL chunk has been read and checked, but
// whose image has not been decoded.
type codedFrame struct {
	rect               image.Rectangle
	delayNum, delayDen uint16
	dispose            DisposalMethod
	blend              BlendMethod
	// data is the concatenated frame_data of the frame's fdAT chunks, when
	// the scanner keeps it. It is empty for a frame whose image is the
	// default image.
	data []byte
}

// scanner reads the chunks of a PNG datastream and checks them against
// the rules of Sections 5 and 11 that bear on decoding the default image
// and the frames, on the colour chunks and on the metadata chunks, and
// reads the colour chunks. What it keeps of the image data and the
// metadata its mode says; without them, it allocates nothing that depends
// on the input.
type scanner struct {
	r    io.Reader
	mode scanMode
	// crc is the CRC of the current chunk so far, Section 5.5.
	crc uint32
	// buf holds the data of the small chunks and is the buffer through
	// which chunks are skipped, and crcBuf holds a CRC as it is read.
	buf    [4096]byte
	crcBuf [4]byte

	// ihdr is the data of the IHDR chunk, from which width, height and
	// the fields below are parsed.
	ihdr                     [ihdrLength]byte
	width, height            int
	depth, colorType         uint8
	plte                     [3 * 256]byte
	plteLen                  int
	havePLTE                 bool
	trns                     [256]byte
	trnsLen                  int
	haveTRNS                 bool
	inIDAT, afterIDAT        bool
	defaultData              []byte
	animated, defaultIsFrame bool

	// numFrames and numPlays are the fields of the acTL chunk.
	numFrames, numPlays int
	// seq is the sequence number that the next fcTL or fdAT chunk must
	// have, Section 4.9.2.
	seq uint32
	// count is the number of fcTL chunks so far.
	count int
	// fdatFrame is set when the frame of the last fcTL chunk takes its
	// image from fdAT chunks, and fdatChunks counts those chunks so far.
	fdatFrame  bool
	fdatChunks int
	// pixels is the number of pixels of the images to be decoded so far:
	// the default image and the frames that come from fdAT chunks.
	pixels uint64
	// frames holds the frames when the scanner keeps them.
	frames []codedFrame

	// seenColor has bit i set once the chunk colorChunks[i] has been
	// read, and color holds what those chunks code, but for the iCCP
	// chunk, which metadata parses.
	seenColor uint8
	color     Color
	// haveICCP and haveEXIF are set once the iCCP and eXIf chunks have
	// been read, each of which may occur once, and haveXMP once the first
	// iTXt chunk of XMP has.
	haveICCP, haveEXIF, haveXMP bool
	// iccp, exif and xmp hold the data of the iCCP and eXIf chunks and
	// of the first iTXt chunk of XMP when the scanner keeps them. Those
	// of iCCP and iTXt are parsed once every chunk has been checked, and
	// exif is the Exif, checked as it is read.
	iccp, exif, xmp []byte
	// exifMark holds the start of the eXIf chunk's data, its byte-order
	// mark, until the chunk's CRC has been checked.
	exifMark [exifMarkLength]byte
}

// config returns the output buffer that the IHDR chunk declares.
func (s *scanner) config() image.Config {
	m := color.NRGBAModel
	if s.depth == 16 {
		m = color.NRGBA64Model
	}
	return image.Config{ColorModel: m, Width: s.width, Height: s.height}
}

// eof turns the io.EOF of a stream that ends before its IEND chunk, or of
// a zlib datastream that ends before its header, into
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

// scan reads a PNG datastream from r up to and including its IEND chunk,
// or for scanHDRConfig up to the header of its first IDAT chunk, as mode
// says.
func scan(r io.Reader, mode scanMode) (*scanner, error) {
	s := &scanner{r: r, mode: mode}
	if _, err := io.ReadFull(r, s.buf[:len(signature)]); err != nil {
		return nil, eof(err)
	}
	// Section 13.1: decoders should verify all eight bytes of the
	// signature.
	if string(s.buf[:len(signature)]) != signature {
		return nil, FormatError("not a PNG file")
	}
	// Section 5.6, Table 7: IHDR shall be first.
	t, n, err := s.next()
	if err != nil {
		return nil, err
	}
	if t != typeIHDR {
		return nil, FormatError(fmt.Sprintf("first chunk is %v, not IHDR", t))
	}
	if err := s.header(n); err != nil {
		return nil, err
	}
	for {
		t, n, err := s.next()
		if err != nil {
			return nil, err
		}
		if s.inIDAT && t != typeIDAT {
			s.inIDAT, s.afterIDAT = false, true
		}
		switch t {
		case typeIHDR:
			return nil, FormatError("more than one IHDR chunk")
		case typePLTE:
			err = s.palette(n)
		case typeTRNS:
			err = s.transparency(n)
		case typeIDAT:
			if err := s.checkIDAT(); err != nil {
				return nil, err
			}
			if s.mode == scanHDRConfig {
				// Every colour chunk comes before the image data, and
				// image/png's DecodeConfig reads up to the header of the first
				// IDAT chunk.
				return s, s.checkColor()
			}
			err = s.imageData(n)
		case typeACTL:
			err = s.animationControl(n)
		case typeFCTL:
			err = s.frameControl(n)
		case typeFDAT:
			err = s.frameData(n)
		case typeEXIF:
			err = s.exifProfile(n)
		case typeITXT:
			err = s.text(n)
		case typeIEND:
			return s, s.end(n)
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
				return nil, UnsupportedError(fmt.Sprintf("unknown critical chunk %v", t))
			}
			err = s.skip(t, n)
		}
		if err != nil {
			return nil, err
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
	// The CRC is taken over b rather than t, which would then escape to
	// the heap with every chunk.
	s.crc = crc32.Update(0, crc32.IEEETable, b[4:8])
	return t, n, nil
}

// read reads the data of a chunk of type t into b, and the CRC that
// follows it, which it checks, so that the data is checked before it is
// processed, Section 13.1.
func (s *scanner) read(t chunkType, b []byte) error {
	if _, err := io.ReadFull(s.r, b); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, b)
	return s.checkCRC(t)
}

// checkCRC reads the CRC of a chunk of type t whose data has been read,
// and checks it against the data, Section 5.5.
func (s *scanner) checkCRC(t chunkType) error {
	b := s.crcBuf[:]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return eof(err)
	}
	if binary.BigEndian.Uint32(b) != s.crc {
		return FormatError(fmt.Sprintf("%v chunk CRC mismatch", t))
	}
	return nil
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
	return s.checkCRC(t)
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

// data reads the n bytes of data of a chunk of type t, appending them to
// dst unless dst is nil, when the scanner does not keep them, and its
// CRC.
func (s *scanner) data(t chunkType, dst *[]byte, n uint32) error {
	if dst == nil {
		return s.skip(t, n)
	}
	d, err := s.appendData(*dst, n)
	if err != nil {
		return err
	}
	*dst = d
	return s.checkCRC(t)
}

// header reads an IHDR chunk of n bytes, Section 11.2.1.
func (s *scanner) header(n uint32) error {
	if n != ihdrLength {
		return FormatError(fmt.Sprintf("IHDR chunk is %d bytes, want %d", n, ihdrLength))
	}
	b := s.ihdr[:]
	if err := s.read(typeIHDR, b); err != nil {
		return err
	}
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
	if uint64(w)*uint64(h) > maxCanvas && s.mode.limitImage() {
		return UnsupportedError(fmt.Sprintf("image of %dx%d pixels, more than %d", w, h, maxCanvas))
	}
	s.width, s.height = int(w), int(h)
	s.pixels = uint64(w) * uint64(h)
	return nil
}

// seenIDAT reports whether the IDAT chunks have begun.
func (s *scanner) seenIDAT() bool { return s.inIDAT || s.afterIDAT }

// palette reads a PLTE chunk of n bytes, Section 11.2.2. It is kept for an
// indexed-colour image, whose frames use it too, and checked and ignored
// for a truecolor one, as Section 11.2.2 allows.
func (s *scanner) palette(n uint32) error {
	switch {
	case s.havePLTE:
		return FormatError("more than one PLTE chunk")
	case s.seenIDAT():
		return FormatError("PLTE chunk after IDAT")
	case s.haveTRNS:
		// Table 7: tRNS comes after PLTE.
		return FormatError("PLTE chunk after tRNS")
	case s.colorType == colorGray || s.colorType == colorGrayAlpha:
		return FormatError(fmt.Sprintf("PLTE chunk in an image of color type %d", s.colorType))
	}
	entries := n / 3
	maxEntries := uint32(256)
	if s.colorType == colorIndexed {
		maxEntries = 1 << s.depth
	}
	if n%3 != 0 || entries == 0 || entries > maxEntries {
		return FormatError(fmt.Sprintf("PLTE chunk of %d bytes", n))
	}
	if err := s.read(typePLTE, s.plte[:n]); err != nil {
		return err
	}
	s.havePLTE = true
	if s.colorType == colorIndexed {
		s.plteLen = int(n)
	}
	return nil
}

// transparency reads a tRNS chunk of n bytes, Section 11.3.1.1.
func (s *scanner) transparency(n uint32) error {
	switch {
	case s.haveTRNS:
		return FormatError("more than one tRNS chunk")
	case s.seenIDAT():
		return FormatError("tRNS chunk after IDAT")
	}
	var want uint32
	switch s.colorType {
	case colorGray:
		want = 2
	case colorTrueColor:
		want = 6
	case colorIndexed:
		if !s.havePLTE {
			return FormatError("tRNS chunk before PLTE")
		}
		// It shall not contain more alpha values than there are palette
		// entries.
		if n > uint32(s.plteLen/3) {
			return FormatError(fmt.Sprintf("tRNS chunk of %d entries for a palette of %d", n, s.plteLen/3))
		}
		want = n
	default:
		return FormatError(fmt.Sprintf("tRNS chunk in an image of color type %d", s.colorType))
	}
	if n != want {
		return FormatError(fmt.Sprintf("tRNS chunk is %d bytes, want %d", n, want))
	}
	if err := s.read(typeTRNS, s.trns[:n]); err != nil {
		return err
	}
	s.haveTRNS = true
	s.trnsLen = int(n)
	return nil
}

// checkIDAT checks the place of an IDAT chunk, Section 11.2.3, before its
// data is read.
func (s *scanner) checkIDAT() error {
	if s.afterIDAT {
		// Table 7: multiple IDAT chunks shall be consecutive.
		return FormatError("IDAT chunks are not consecutive")
	}
	if s.colorType == colorIndexed && !s.havePLTE {
		return FormatError("indexed-color image without a PLTE chunk before IDAT")
	}
	return nil
}

// imageData reads an IDAT chunk of n bytes, Section 11.2.3, which holds
// the default image, and whose place checkIDAT has checked.
func (s *scanner) imageData(n uint32) error {
	s.inIDAT = true
	var dst *[]byte
	if s.mode.keepImage() {
		dst = &s.defaultData
	}
	return s.data(typeIDAT, dst, n)
}

// animationControl reads an acTL chunk of n bytes, Section 11.3.6.1.
func (s *scanner) animationControl(n uint32) error {
	switch {
	case s.animated:
		return FormatError("more than one acTL chunk")
	case s.seenIDAT():
		// Section 4.9.1: an APNG has its acTL chunk before any IDAT
		// chunk, and Section 13.1 makes an out-of-order APNG chunk an
		// error.
		return FormatError("acTL chunk after IDAT")
	case n != actlLength:
		return FormatError(fmt.Sprintf("acTL chunk is %d bytes, want %d", n, actlLength))
	}
	b := s.buf[:actlLength]
	if err := s.read(typeACTL, b); err != nil {
		return err
	}
	frames, plays := binary.BigEndian.Uint32(b[0:]), binary.BigEndian.Uint32(b[4:])
	switch {
	case frames == 0:
		return FormatError("acTL chunk declares 0 frames")
	case frames > maxUint31 || plays > maxUint31:
		return FormatError(fmt.Sprintf("acTL chunk declares %d frames and %d plays, more than 2^31-1", frames, plays))
	case frames > maxFrames && s.mode.limitFrames():
		return UnsupportedError(fmt.Sprintf("animation of %d frames, more than %d", frames, maxFrames))
	}
	s.animated = true
	s.numFrames, s.numPlays = int(frames), int(plays)
	return nil
}

// sequence checks the sequence_number of an fcTL or fdAT chunk of type t,
// Section 4.9.2: it starts at 0 and counts the chunks of both types in
// turn, without gaps or duplicates.
func (s *scanner) sequence(t chunkType, b []byte) error {
	if seq := binary.BigEndian.Uint32(b); seq != s.seq {
		return FormatError(fmt.Sprintf("%v chunk has sequence number %d, want %d", t, seq, s.seq))
	}
	s.seq++
	return nil
}

// endFrame checks that the frame of the last fcTL chunk, if it takes its
// image from fdAT chunks, has at least one, Section 11.3.6.3.
func (s *scanner) endFrame() error {
	if s.fdatFrame && s.fdatChunks == 0 {
		return FormatError(fmt.Sprintf("frame %d has no fdAT chunk", s.count-1))
	}
	return nil
}

// frameControl reads an fcTL chunk of n bytes, Section 11.3.6.2.
func (s *scanner) frameControl(n uint32) error {
	switch {
	case !s.animated:
		return FormatError("fcTL chunk without an acTL chunk before it")
	case n != fctlLength:
		return FormatError(fmt.Sprintf("fcTL chunk is %d bytes, want %d", n, fctlLength))
	}
	b := s.buf[:fctlLength]
	if err := s.read(typeFCTL, b); err != nil {
		return err
	}
	if err := s.sequence(typeFCTL, b); err != nil {
		return err
	}
	if s.count == s.numFrames {
		return FormatError(fmt.Sprintf("more fcTL chunks than the %d frames of the acTL chunk", s.numFrames))
	}
	if err := s.endFrame(); err != nil {
		return err
	}
	w, h := binary.BigEndian.Uint32(b[4:]), binary.BigEndian.Uint32(b[8:])
	x, y := binary.BigEndian.Uint32(b[12:]), binary.BigEndian.Uint32(b[16:])
	f := codedFrame{
		delayNum: binary.BigEndian.Uint16(b[20:]),
		delayDen: binary.BigEndian.Uint16(b[22:]),
		dispose:  DisposalMethod(b[24]),
		blend:    BlendMethod(b[25]),
	}
	switch {
	case w == 0 || h == 0 || w > maxUint31 || h > maxUint31 || x > maxUint31 || y > maxUint31:
		return FormatError(fmt.Sprintf("frame %d: invalid size %dx%d or offset (%d,%d)", s.count, w, h, x, y))
	case uint64(x)+uint64(w) > uint64(s.width) || uint64(y)+uint64(h) > uint64(s.height):
		// The region may not fall outside the default image.
		return FormatError(fmt.Sprintf("frame %d: %dx%d at (%d,%d) is outside the %dx%d image", s.count, w, h, x, y, s.width, s.height))
	case f.dispose > maxDisposeOp:
		return FormatError(fmt.Sprintf("frame %d: invalid dispose_op %d", s.count, f.dispose))
	case f.blend > maxBlendOp:
		return FormatError(fmt.Sprintf("frame %d: invalid blend_op %d", s.count, f.blend))
	}
	// Both fit in an int, since the frame is inside the default image.
	f.rect = image.Rect(int(x), int(y), int(x)+int(w), int(y)+int(h))

	if !s.seenIDAT() {
		// Table 7: one fcTL chunk may occur before IDAT, and makes the
		// default image the first frame, Section 4.9.1, with the size and
		// position of Section 11.3.6.2.
		if s.count > 0 {
			return FormatError("more than one fcTL chunk before IDAT")
		}
		if f.rect != image.Rect(0, 0, s.width, s.height) {
			return FormatError(fmt.Sprintf("frame 0 of the default image is %dx%d at (%d,%d), not the %dx%d image", w, h, x, y, s.width, s.height))
		}
		s.defaultIsFrame = true
		s.fdatFrame = false
	} else {
		s.pixels += uint64(w) * uint64(h)
		if s.pixels > maxPixels && s.mode.limitFrames() {
			return UnsupportedError(fmt.Sprintf("images of more than %d pixels in all", maxPixels))
		}
		s.fdatFrame, s.fdatChunks = true, 0
	}
	s.count++
	if s.mode.keepFrames() {
		s.frames = append(s.frames, f)
	}
	return nil
}

// frameData reads an fdAT chunk of n bytes, Section 11.3.6.3.
func (s *scanner) frameData(n uint32) error {
	switch {
	case !s.animated:
		return FormatError("fdAT chunk without an acTL chunk before it")
	case !s.seenIDAT():
		// Table 7: fdAT comes after IDAT.
		return FormatError("fdAT chunk before IDAT")
	case !s.fdatFrame:
		// Only a frame whose fcTL chunk follows IDAT has fdAT chunks.
		return FormatError("fdAT chunk without an fcTL chunk after IDAT before it")
	case n < seqLength:
		return FormatError(fmt.Sprintf("fdAT chunk of %d bytes, shorter than its sequence number", n))
	}
	b := s.buf[:seqLength]
	if _, err := io.ReadFull(s.r, b); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, b)
	if err := s.sequence(typeFDAT, b); err != nil {
		return err
	}
	s.fdatChunks++
	var dst *[]byte
	if s.mode.keepFrames() {
		dst = &s.frames[len(s.frames)-1].data
	}
	return s.data(typeFDAT, dst, n-seqLength)
}

// colorChunk reads the colour chunk of type t, colorChunks[i], with n
// bytes of data, Section 11.3.2.
func (s *scanner) colorChunk(i int, t chunkType, n uint32) error {
	// Table 7: each colour chunk appears at most once, before PLTE and
	// IDAT.
	switch {
	case s.seenColor&(1<<i) != 0:
		return FormatError(fmt.Sprintf("more than one %v chunk", t))
	case s.seenIDAT():
		return FormatError(fmt.Sprintf("%v chunk after IDAT", t))
	case s.havePLTE:
		return FormatError(fmt.Sprintf("%v chunk after PLTE", t))
	}
	s.seenColor |= 1 << i
	if t == typeICCP {
		s.haveICCP = true
		// The profile is parsed by metadata, once every chunk has been
		// checked.
		var dst *[]byte
		if s.mode.keepICCP() {
			dst = &s.iccp
		}
		return s.data(typeICCP, dst, n)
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
	b := s.buf[:n]
	if err := s.read(t, b); err != nil {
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

// checkColor checks the colour chunks together, once the last of them
// has been read: Section 11.3.2.7 has a cICP chunk accompany the use of
// mDCV.
func (s *scanner) checkColor() error {
	if s.color.MasteringDisplay != nil && s.color.CICP == nil {
		return FormatError("mDCV chunk without a cICP chunk")
	}
	return nil
}

// exifProfile reads an eXIf chunk of n bytes, Section 11.3.4.5, whose
// data is the Exif, and checks its size and byte-order mark.
func (s *scanner) exifProfile(n uint32) error {
	// Section 5.6, Table 7: one eXIf chunk, before IDAT.
	switch {
	case s.haveEXIF:
		return FormatError("more than one eXIf chunk")
	case s.seenIDAT():
		return FormatError("eXIf chunk after IDAT")
	case n > maxMetaSize:
		return UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than %d", n, maxMetaSize))
	}
	s.haveEXIF = true
	// The byte-order mark is kept apart from the data, which the scanner
	// does not keep in every mode, and checked after the CRC.
	mark := s.exifMark[:min(n, exifMarkLength)]
	if _, err := io.ReadFull(s.r, mark); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, mark)
	var dst *[]byte
	if s.mode.keepMetadata() {
		s.exif = append(s.exif, mark...)
		dst = &s.exif
	}
	if err := s.data(typeEXIF, dst, n-uint32(len(mark))); err != nil {
		return err
	}
	// Section 11.3.4.5.2: decoders should check the byte-order mark.
	_, err := parseEXIf(mark)
	return err
}

// text reads an iTXt chunk of n bytes, Section 11.3.3.4. The data of the
// first one with the keyword of XMP, Section 11.3.3.1, Table 21, is kept
// for metadata to parse when the scanner keeps the metadata; any other is
// read past, after as much of its keyword as tells it apart.
func (s *scanner) text(n uint32) error {
	if s.haveXMP || !s.mode.keepMetadata() {
		return s.skip(typeITXT, n)
	}
	key := s.buf[:min(n, uint32(len(xmpPrefix)))]
	if _, err := io.ReadFull(s.r, key); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, key)
	k := uint32(len(key))
	if string(key) != xmpPrefix {
		return s.skip(typeITXT, n-k)
	}
	s.haveXMP = true
	s.xmp = append(s.xmp, key...)
	return s.data(typeITXT, &s.xmp, n-k)
}

// metadata parses the iCCP chunk and the iTXt chunk of XMP that the
// scanner kept, puts the ICC profile and its name in s.color, and returns
// the XMP, nil when the datastream holds none or its text is empty.
func (s *scanner) metadata() (xmp []byte, err error) {
	if s.haveICCP && s.mode.keepICCP() {
		if s.color.ICCProfileName, s.color.ICCProfile, err = parseICCP(s.iccp); err != nil {
			return nil, err
		}
		s.iccp = nil
	}
	if s.haveXMP {
		if xmp, _, err = parseXMP(s.xmp); err != nil {
			return nil, err
		}
		s.xmp = nil
		if len(xmp) == 0 {
			xmp = nil
		}
	}
	return xmp, nil
}

// end reads an IEND chunk of n bytes, Section 11.2.4, and checks that the
// datastream before it is complete.
func (s *scanner) end(n uint32) error {
	if n != 0 {
		return FormatError(fmt.Sprintf("IEND chunk of %d bytes", n))
	}
	if err := s.checkCRC(typeIEND); err != nil {
		return err
	}
	if !s.seenIDAT() {
		return FormatError("no IDAT chunk")
	}
	if err := s.checkColor(); err != nil {
		return err
	}
	if !s.animated {
		return nil
	}
	if err := s.endFrame(); err != nil {
		return err
	}
	// Section 11.3.6.1: num_frames must equal the number of fcTL chunks.
	if s.count != s.numFrames {
		return FormatError(fmt.Sprintf("acTL chunk declares %d frames, found %d", s.numFrames, s.count))
	}
	return nil
}

// parseICCP returns the profile name and the ICC profile of the data of
// an iCCP chunk, Section 11.3.2.3: a profile name of 1 to 79 bytes, a
// null separator, the compression method 0 and a zlib datastream, Section
// 10.3, that decompresses to the profile, which is not empty and ends the
// chunk. The name is returned as a Go string of its Latin-1 characters.
func parseICCP(data []byte) (name string, profile []byte, err error) {
	sep := bytes.IndexByte(data[:min(len(data), maxKeyword+1)], 0)
	if sep < 0 {
		return "", nil, FormatError("iCCP profile name is not terminated within 79 bytes")
	}
	if name, err = profileName(data[:sep]); err != nil {
		return "", nil, err
	}
	rest := data[sep+1:]
	if len(rest) == 0 {
		return "", nil, FormatError("iCCP chunk without a compression method")
	}
	if rest[0] != 0 {
		return "", nil, FormatError(fmt.Sprintf("iCCP compression method %d", rest[0]))
	}
	if profile, err = inflate("iCCP", "profile", rest[1:]); err != nil {
		return "", nil, err
	}
	if len(profile) == 0 {
		return "", nil, FormatError("iCCP chunk with an empty profile")
	}
	return name, profile, nil
}

// profileName returns the profile name of an iCCP chunk, Section
// 11.3.2.3, as a Go string: 1 to 79 printable Latin-1 characters, without
// leading, trailing or consecutive spaces.
func profileName(b []byte) (string, error) {
	if len(b) == 0 {
		return "", FormatError("empty iCCP profile name")
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return "", FormatError(fmt.Sprintf("iCCP profile name %q has leading, trailing or consecutive spaces", b))
	}
	r := make([]byte, 0, 2*len(b))
	for _, c := range b {
		if !printableLatin1(rune(c)) {
			return "", FormatError(fmt.Sprintf("iCCP profile name %q has a byte 0x%02x", b, c))
		}
		r = utf8.AppendRune(r, rune(c))
	}
	return string(r), nil
}

// parseEXIf returns the Exif profile of the data of an eXIf chunk,
// Section 11.3.4.5, which is the data itself. It returns a FormatError
// for data that does not start with a byte-order mark, "II*\x00" or
// "MM\x00*", which Section 11.3.4.5.2 has a decoder check, and an
// UnsupportedError for more than maxMetaSize bytes.
func parseEXIf(data []byte) ([]byte, error) {
	if len(data) > maxMetaSize {
		return nil, UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than %d", len(data), maxMetaSize))
	}
	if !hasByteOrderMark(data) {
		return nil, FormatError("eXIf chunk does not start with a byte-order mark, II*\\x00 or MM\\x00*")
	}
	return data, nil
}

// parseXMP returns the text of the data of an iTXt chunk, Section
// 11.3.3.4, and true when its keyword is xmpKeyword, and false for any
// other keyword, whose chunk is not read further. The chunk is a keyword
// of 1 to 79 bytes, as Section 11.3.3.1 allows it, a null separator, the
// compression flag, 0 or 1, the compression method, a language tag and a
// translated keyword, each ended by a null separator, and the text, which
// for the compression flag 1 is a zlib datastream of compression method
// 0 that ends the chunk. The text is returned as it is coded, without a
// check that it is UTF-8; it is an UnsupportedError for it to be more
// than maxMetaSize bytes, decompressed.
func parseXMP(data []byte) ([]byte, bool, error) {
	sep := bytes.IndexByte(data[:min(len(data), maxKeyword+1)], 0)
	if sep < 0 {
		return nil, false, FormatError("iTXt keyword is not terminated within 79 bytes")
	}
	if err := checkKeyword(data[:sep]); err != nil {
		return nil, false, err
	}
	if string(data[:sep]) != xmpKeyword {
		return nil, false, nil
	}
	rest := data[sep+1:]
	if len(rest) < 2 {
		return nil, false, FormatError("iTXt chunk without a compression flag and method")
	}
	flag, method := rest[0], rest[1]
	if flag > 1 {
		return nil, false, FormatError(fmt.Sprintf("iTXt compression flag %d", flag))
	}
	// Section 11.3.3.4: a decoder ignores the compression method of
	// uncompressed text.
	if flag == 1 && method != 0 {
		return nil, false, FormatError(fmt.Sprintf("iTXt compression method %d", method))
	}
	rest = rest[2:]
	// The language tag and the translated keyword.
	for _, field := range [...]string{"language tag", "translated keyword"} {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return nil, false, FormatError("iTXt " + field + " is not terminated")
		}
		rest = rest[i+1:]
	}
	if flag == 0 {
		if len(rest) > maxMetaSize {
			return nil, false, UnsupportedError(fmt.Sprintf("XMP of %d bytes, more than %d", len(rest), maxMetaSize))
		}
		return rest, true, nil
	}
	text, err := inflate("iTXt", "text", rest)
	if err != nil {
		return nil, false, err
	}
	return text, true, nil
}

// checkKeyword checks a keyword of an iTXt chunk, Section 11.3.3.1: 1 to
// 79 printable Latin-1 characters, without leading, trailing or
// consecutive spaces. Its length is checked by the caller.
func checkKeyword(b []byte) error {
	if len(b) == 0 {
		return FormatError("empty iTXt keyword")
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return FormatError(fmt.Sprintf("iTXt keyword %q has leading, trailing or consecutive spaces", b))
	}
	for _, c := range b {
		if !printableLatin1(rune(c)) {
			return FormatError(fmt.Sprintf("iTXt keyword %q has a byte 0x%02x", b, c))
		}
	}
	return nil
}

// inflate returns the decompressed data of the zlib datastream b, Section
// 10.3, that ends a chunk of type t and holds its field what, or an
// UnsupportedError for more than maxMetaSize bytes, which it decompresses no
// further than one byte past.
func inflate(t, what string, b []byte) ([]byte, error) {
	br := bytes.NewReader(b)
	zr, err := zlib.NewReader(br)
	if err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, eof(err)))
	}
	out, err := io.ReadAll(io.LimitReader(zr, maxMetaSize+1))
	if err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, eof(err)))
	}
	if len(out) > maxMetaSize {
		return nil, UnsupportedError(fmt.Sprintf("%s %s of more than %d bytes", t, what, maxMetaSize))
	}
	// The zlib datastream ends with its checksum, which zlib.Reader
	// checks when it reaches it; the chunk ends there too.
	if err := zr.Close(); err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, err))
	}
	if br.Len() != 0 {
		return nil, FormatError(fmt.Sprintf("%s chunk has data after its zlib datastream", t))
	}
	return out, nil
}

// maxIDATLength is the most data decodeImage puts in one IDAT chunk of
// the datastream it builds, below the limit of Section 5.3.
const maxIDATLength = 1 << 30

// stream returns a PNG datastream of the image whose zlib datastream is
// data and whose region of the output buffer is r. The datastream holds
// the chunks that image/png reads: an IHDR chunk with r's size and the
// other fields of the original IHDR chunk, the original PLTE and tRNS
// chunks, which every frame inherits, Section 11.3.6.3, IDAT chunks of
// data, and IEND. It reads data in place, without copying it.
func (s *scanner) stream(data []byte, r image.Rectangle) io.Reader {
	head := make([]byte, 0, len(signature)+3*12+ihdrLength+s.plteLen+s.trnsLen)
	head = append(head, signature...)
	ihdr := s.ihdr
	binary.BigEndian.PutUint32(ihdr[0:], uint32(r.Dx()))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(r.Dy()))
	head = appendChunk(head, typeIHDR, ihdr[:])
	if s.plteLen > 0 {
		head = appendChunk(head, typePLTE, s.plte[:s.plteLen])
	}
	if s.trnsLen > 0 {
		head = appendChunk(head, typeTRNS, s.trns[:s.trnsLen])
	}
	parts := []io.Reader{bytes.NewReader(head)}
	for first := true; first || len(data) > 0; first = false {
		b := data[:min(len(data), maxIDATLength)]
		data = data[len(b):]
		// The Length and Chunk Type come before the data, and the CRC
		// after it.
		frame := make([]byte, 0, 12)
		frame = binary.BigEndian.AppendUint32(frame, uint32(len(b)))
		frame = append(frame, typeIDAT[:]...)
		crc := crc32.Update(crc32.Update(0, crc32.IEEETable, typeIDAT[:]), crc32.IEEETable, b)
		frame = binary.BigEndian.AppendUint32(frame, crc)
		parts = append(parts, bytes.NewReader(frame[:8]), bytes.NewReader(b), bytes.NewReader(frame[8:]))
	}
	parts = append(parts, bytes.NewReader(appendChunk(nil, typeIEND, nil)))
	return io.MultiReader(parts...)
}

// decodeImage decodes with image/png the image whose zlib datastream is
// data and whose region of the output buffer is r, and returns it with
// r as its bounds.
func (s *scanner) decodeImage(data []byte, r image.Rectangle) (image.Image, error) {
	m, err := stdpng.Decode(s.stream(data, r))
	if err != nil {
		return nil, err
	}
	if m.Bounds() != image.Rect(0, 0, r.Dx(), r.Dy()) {
		return nil, FormatError(fmt.Sprintf("image/png decoded a %v image for a %dx%d frame", m.Bounds(), r.Dx(), r.Dy()))
	}
	p := r.Min
	switch m := m.(type) {
	case *image.Gray:
		m.Rect = m.Rect.Add(p)
	case *image.Gray16:
		m.Rect = m.Rect.Add(p)
	case *image.NRGBA:
		m.Rect = m.Rect.Add(p)
	case *image.NRGBA64:
		m.Rect = m.Rect.Add(p)
	case *image.RGBA:
		m.Rect = m.Rect.Add(p)
	case *image.RGBA64:
		m.Rect = m.Rect.Add(p)
	case *image.Paletted:
		m.Rect = m.Rect.Add(p)
	default:
		return nil, FormatError(fmt.Sprintf("image/png decoded an image of type %T", m))
	}
	return m, nil
}

// wrapError returns the error that image/png returned for the image name,
// a well-formed datastream built from checked chunks, as an error of the
// package. image/png's FormatError and UnsupportedError keep their kind;
// anything else, such as a zlib error, or image data that ends before the
// image does, is in the image data and is a FormatError.
func wrapError(name string, err error) error {
	switch e := err.(type) {
	case FormatError, UnsupportedError:
		return e
	case stdpng.FormatError:
		return FormatError(name + ": " + string(e))
	case stdpng.UnsupportedError:
		return UnsupportedError(name + ": " + string(e))
	}
	return FormatError(name + ": " + err.Error())
}
