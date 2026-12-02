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

package apng

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"slices"
	"strconv"

	"manael.org/x/image/internal/pngmeta"
)

// signature is the PNG signature, Section 5.2.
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
	typeACTL = chunkType{'a', 'c', 'T', 'L'}
	typeFCTL = chunkType{'f', 'c', 'T', 'L'}
	typeFDAT = chunkType{'f', 'd', 'A', 'T'}
	typeICCP = chunkType(pngmeta.TypeICCP)
	typeEXIF = chunkType(pngmeta.TypeEXIf)
	typeITXT = chunkType(pngmeta.TypeITXt)
)

// xmpKeyword is the keyword of an iTXt chunk of XMP with the null
// separator that ends it, Section 11.3.3.4, as the chunk's data starts.
const xmpKeyword = pngmeta.XMPKeyword + "\x00"

// exifMarkLength is the length of the byte-order mark that starts the
// Exif of an eXIf chunk, Section 11.3.4.5.2.
const exifMarkLength = 4

const (
	// maxUint31 is the largest PNG four-byte unsigned integer, Section
	// 7.1, and the longest chunk data, Section 5.3.
	maxUint31 = 1<<31 - 1

	// The lengths of the chunks whose data has a fixed size: IHDR,
	// Section 11.2.1, acTL, Section 11.3.6.1, and fcTL, Table 27.
	ihdrLength = 13
	actlLength = 8
	fctlLength = 26
	// seqLength is the size of the sequence_number that starts the data of
	// an fdAT chunk, Table 28.
	seqLength = 4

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

// The colour types of Section 11.2.1, Table 12.
const (
	colorGray           = 0
	colorTrueColor      = 2
	colorIndexed        = 3
	colorGrayAlpha      = 4
	colorTrueColorAlpha = 6
)

// The values of dispose_op and blend_op, Section 11.3.6.2.
const (
	maxDisposeOp = 2
	maxBlendOp   = 1
)

// codedFrame is a frame whose fcTL chunk has been read and checked, but
// whose image has not been decoded.
type codedFrame struct {
	rect               image.Rectangle
	delayNum, delayDen uint16
	dispose            DisposalMethod
	blend              BlendMethod
	// data is the concatenated frame_data of the frame's fdAT chunks, when
	// the scanner keeps the image data. It is empty for a frame whose
	// image is the default image.
	data []byte
}

// scanner reads the chunks of a PNG datastream and checks them against
// the rules of Sections 5 and 11 that bear on decoding the default image
// and the frames. It keeps the image data only when keep is set; without
// it, it allocates nothing that depends on the input.
type scanner struct {
	r    io.Reader
	keep bool
	// unlimited lifts the limits on pixels and frames that DecodeAll
	// applies, which bound what it decodes, for a datastream that is
	// checked but not decoded.
	unlimited bool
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
	// frames holds the frames when the scanner keeps the image data.
	frames []codedFrame

	// haveICCP and haveEXIF are set once the iCCP and eXIf chunks have
	// been read, each of which may occur once, and haveXMP once the first
	// iTXt chunk of XMP has.
	haveICCP, haveEXIF, haveXMP bool
	// iccp, exif and xmp hold the data of those chunks when the scanner
	// keeps the image data. Those of iCCP and iTXt are parsed once every
	// chunk has been checked, and exif is the Exif, checked as it is read.
	iccp, exif, xmp []byte
	// exifMark holds the start of the eXIf chunk's data, its byte-order
	// mark, until the chunk's CRC has been checked.
	exifMark [exifMarkLength]byte
}

// DecodeAll reads a PNG datastream from r and returns its default image
// and frames. An APNG datastream, PNG Third Edition, Section 4.9, returns
// each frame as it is coded: Canvases assembles them into what a viewer
// displays. A datastream without an acTL chunk returns its image as the
// default image and as one frame, displayed for 0 seconds and played once.
//
// DecodeAll reads r to the end of the IEND chunk, and checks every chunk
// before it decodes any image: the signature, the CRCs, the order of the
// chunks, the sequence numbers, and the fields of IHDR, PLTE, tRNS, acTL
// and fcTL. Each image is then decoded by image/png from a datastream that
// carries the frame's width and height and every chunk that image/png
// reads from the original: the rest of IHDR, PLTE and tRNS, which Section
// 11.3.6.3 has every frame inherit. Other chunks do not change the pixels
// that image/png returns.
//
// The ICC profile, Exif and XMP of the datastream are returned in the
// Animation, with or without an acTL chunk: the profile of the iCCP
// chunk, Section 11.3.2.3, without its profile name; the Exif of the
// eXIf chunk, Section 11.3.4.5; and, as XMP, the text of the first iTXt
// chunk with the keyword XML:com.adobe.xmp, Section 11.3.3.1, Table 21,
// decompressed if it is compressed. Other iTXt chunks, the other text
// chunks and the other ancillary chunks are read past. Section 5.6, Table
// 7, allows one iCCP chunk, before PLTE and IDAT, and one eXIf chunk,
// before IDAT; a second one, or one out of place, returns a FormatError,
// as does an eXIf chunk that does not start with a byte-order mark,
// "II*\x00" or "MM\x00*", which Section 11.3.4.5.2 has a decoder check.
// Once every chunk has been checked, and before any image is decoded, the
// iCCP chunk and the iTXt chunk of XMP are parsed, and one that Section
// 11.3.2.3 or 11.3.3.4 does not allow returns a FormatError. An item of
// more than 16 MiB returns an UnsupportedError: Exif before anything is
// allocated for it, and an ICC profile or compressed XMP once 16 MiB and
// one more byte have been decompressed. The metadata is not parsed or
// applied, so XMP is returned without a check that it is UTF-8.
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
// reads it with image/png's Decode. An error from r is returned as is.
func DecodeAll(r io.Reader) (*Animation, error) {
	s, err := scan(r, true)
	if err != nil {
		return nil, err
	}
	a := &Animation{Config: s.config(), LoopCount: 1, Exif: s.exif}
	if a.ICCProfile, a.XMP, err = s.metadata(); err != nil {
		return nil, err
	}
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
// calling DecodeAll, as png.DecodeConfig lets it before png.Decode. It
// reads r to the end of the IEND chunk and checks every chunk as DecodeAll
// does, returning the same errors for them, including the UnsupportedError
// for a datastream beyond DecodeAll's limits, but keeps none of the image
// data or metadata: it reads as many bytes as DecodeAll and allocates a
// fixed amount, whatever the input. It checks the place and number of the
// metadata chunks and the size and byte-order mark of the Exif, but does
// not decompress the image data, nor parse the iCCP chunk and the iTXt
// chunk of XMP, whose errors only DecodeAll finds.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	s, err := scan(r, false)
	if err != nil {
		return AnimationConfig{}, err
	}
	c := AnimationConfig{Config: s.config(), Frames: 1, FramePixels: int(s.pixels)}
	if s.animated {
		c.Frames = s.count
	}
	return c, nil
}

// config returns the output buffer that the IHDR chunk declares.
func (s *scanner) config() image.Config {
	m := color.NRGBAModel
	if s.depth == 16 {
		m = color.NRGBA64Model
	}
	return image.Config{ColorModel: m, Width: s.width, Height: s.height}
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

// scan reads a PNG datastream from r up to and including its IEND chunk,
// within DecodeAll's limits.
func scan(r io.Reader, keep bool) (*scanner, error) {
	return (&scanner{r: r, keep: keep}).scan()
}

// scanUnlimited reads a PNG datastream from r as scan does, keeping the
// image data, but without DecodeAll's limits on pixels and frames, for
// EncodeAll to check what image/png wrote, which it does not decode.
func scanUnlimited(r io.Reader) (*scanner, error) {
	return (&scanner{r: r, keep: true, unlimited: true}).scan()
}

// scan reads the datastream of s.r.
func (s *scanner) scan() (*scanner, error) {
	r := s.r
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
			err = s.imageData(n)
		case typeACTL:
			err = s.animationControl(n)
		case typeFCTL:
			err = s.frameControl(n)
		case typeFDAT:
			err = s.frameData(n)
		case typeICCP:
			err = s.iccProfile(n)
		case typeEXIF:
			err = s.exifProfile(n)
		case typeITXT:
			err = s.text(n)
		case typeIEND:
			return s, s.end(n)
		default:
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

// data reads the n bytes of image data of a chunk of type t, appending
// them to dst when the scanner keeps the image data, and its CRC.
func (s *scanner) data(t chunkType, dst *[]byte, n uint32) error {
	if !s.keep {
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
	if uint64(w)*uint64(h) > maxCanvas && !s.unlimited {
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

// imageData reads an IDAT chunk of n bytes, Section 11.2.3, which holds
// the default image.
func (s *scanner) imageData(n uint32) error {
	if s.afterIDAT {
		// Table 7: multiple IDAT chunks shall be consecutive.
		return FormatError("IDAT chunks are not consecutive")
	}
	if s.colorType == colorIndexed && !s.havePLTE {
		return FormatError("indexed-color image without a PLTE chunk before IDAT")
	}
	s.inIDAT = true
	return s.data(typeIDAT, &s.defaultData, n)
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
	case frames > maxFrames && !s.unlimited:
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
		if s.pixels > maxPixels && !s.unlimited {
			return UnsupportedError(fmt.Sprintf("images of more than %d pixels in all", maxPixels))
		}
		s.fdatFrame, s.fdatChunks = true, 0
	}
	s.count++
	if s.keep {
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
	if s.keep {
		dst = &s.frames[len(s.frames)-1].data
	}
	return s.data(typeFDAT, dst, n-seqLength)
}

// iccProfile reads an iCCP chunk of n bytes, Section 11.3.2.3, keeping
// its data for metadata to parse.
func (s *scanner) iccProfile(n uint32) error {
	// Section 5.6, Table 7: one iCCP chunk, before PLTE and IDAT.
	switch {
	case s.haveICCP:
		return FormatError("more than one iCCP chunk")
	case s.seenIDAT():
		return FormatError("iCCP chunk after IDAT")
	case s.havePLTE:
		return FormatError("iCCP chunk after PLTE")
	}
	s.haveICCP = true
	return s.data(typeICCP, &s.iccp, n)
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
	case n > pngmeta.MaxSize:
		return UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than %d", n, pngmeta.MaxSize))
	}
	s.haveEXIF = true
	// The byte-order mark is kept apart from the data, which the scanner
	// does not keep for DecodeAllConfig, and checked after the CRC.
	mark := s.exifMark[:min(n, exifMarkLength)]
	if _, err := io.ReadFull(s.r, mark); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, mark)
	if s.keep {
		s.exif = append(s.exif, mark...)
	}
	if err := s.data(typeEXIF, &s.exif, n-uint32(len(mark))); err != nil {
		return err
	}
	// Section 11.3.4.5.2: decoders should check the byte-order mark.
	if _, err := pngmeta.ParseEXIf(mark); err != nil {
		return metaError(err)
	}
	return nil
}

// text reads an iTXt chunk of n bytes, Section 11.3.3.4. The data of the
// first one with the keyword of XMP, Section 11.3.3.1, Table 21, is kept
// for metadata to parse; any other is read past, after as much of its
// keyword as tells it apart.
func (s *scanner) text(n uint32) error {
	if s.haveXMP {
		return s.skip(typeITXT, n)
	}
	key := s.buf[:min(n, uint32(len(xmpKeyword)))]
	if _, err := io.ReadFull(s.r, key); err != nil {
		return eof(err)
	}
	s.crc = crc32.Update(s.crc, crc32.IEEETable, key)
	k := uint32(len(key))
	if string(key) != xmpKeyword {
		return s.skip(typeITXT, n-k)
	}
	s.haveXMP = true
	if s.keep {
		s.xmp = append(s.xmp, key...)
	}
	return s.data(typeITXT, &s.xmp, n-k)
}

// metadata parses the iCCP chunk and the iTXt chunk of XMP that the
// scanner kept, and returns the ICC profile and the XMP, each nil when
// the datastream holds none.
func (s *scanner) metadata() (icc, xmp []byte, err error) {
	if s.haveICCP {
		if _, icc, err = pngmeta.ParseICCP(s.iccp); err != nil {
			return nil, nil, metaError(err)
		}
		s.iccp = nil
	}
	if s.haveXMP {
		if xmp, _, err = pngmeta.ParseXMP(s.xmp); err != nil {
			return nil, nil, metaError(err)
		}
		s.xmp = nil
		if len(xmp) == 0 {
			xmp = nil
		}
	}
	return icc, xmp, nil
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

// maxIDATLength is the most data decodeImage puts in one IDAT chunk of
// the datastream it builds, below the limit of Section 5.3.
const maxIDATLength = 1 << 30

// appendChunk appends a chunk of type t and data b, with its Length and
// CRC, Section 5.3, to dst.
func appendChunk(dst []byte, t chunkType, b []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(b)))
	dst = append(dst, t[:]...)
	dst = append(dst, b...)
	crc := crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, b)
	return binary.BigEndian.AppendUint32(dst, crc)
}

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
	m, err := png.Decode(s.stream(data, r))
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
	case png.FormatError:
		return FormatError(name + ": " + string(e))
	case png.UnsupportedError:
		return UnsupportedError(name + ": " + string(e))
	}
	return FormatError(name + ": " + err.Error())
}
