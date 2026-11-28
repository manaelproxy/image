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

package webp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"

	xwebp "golang.org/x/image/webp"

	"manael.org/x/image/internal/riff"
)

const (
	// riffHeaderSize covers 'RIFF', the File Size and 'WEBP', RFC 9649,
	// Section 2.4.
	riffHeaderSize = 12
	// chunkHeaderSize covers the Chunk FourCC and Chunk Size, RFC 9649,
	// Section 2.3.
	chunkHeaderSize = 8
	// vp8HeaderSize covers the frame tag, the start code and the two
	// 16-bit sizes of a VP8 key frame, RFC 6386, Section 9.1.
	vp8HeaderSize = 10
	// vp8lHeaderSize covers the signature, the two 14-bit sizes, the
	// alpha hint and the version of a VP8L bitstream, RFC 9649, Section
	// 3.4.
	vp8lHeaderSize = 5

	// vp8xAnimationFlag is the Animation (A) bit of the VP8X flags byte,
	// bit 6 in the MSB 0 numbering of RFC 9649, Section 2.7, Figure 7.
	vp8xAnimationFlag = 0x02
	// vp8xFlagsOffset is the offset of the VP8X flags byte in the file
	// that scan copies: the RIFF header, then the 'VP8X' chunk header.
	vp8xFlagsOffset = riffHeaderSize + chunkHeaderSize
)

// fileHeader is what the headers of a still WebP file say about its image.
type fileHeader struct {
	width, height int
	// lossless is set for a 'VP8L' bitstream, which carries its own
	// alpha.
	lossless bool
	// alpha is set for a 'VP8 ' bitstream with an 'ALPH' chunk.
	alpha bool
}

// colorModel returns the colour model of the image that Decode returns.
func (h *fileHeader) colorModel() color.Model {
	switch {
	case h.lossless:
		return color.NRGBAModel
	case h.alpha:
		return color.NYCbCrAModel
	default:
		return color.YCbCrModel
	}
}

// Decode reads a WebP image from r and returns it as an image.Image: an
// *image.YCbCr for an opaque lossy image, an *image.NYCbCrA for a lossy
// image with alpha, and an *image.NRGBA for a lossless image. Its bounds
// start at the origin.
//
// Decode reads r up to the end of the image's 'VP8 ' or 'VP8L' chunk,
// checks the headers as DecodeConfig does, and only then decodes the
// bitstream, with golang.org/x/image/webp. Memory use is thus bounded by
// the size of the input and of the image, at most 16383x16383 pixels.
// Chunks other than the bitstream and 'ALPH', such as metadata, are
// skipped without being kept.
//
// A truncated file returns io.ErrUnexpectedEOF, a malformed one a
// FormatError, and an animated one an UnsupportedError. An error from r is
// returned as is.
func Decode(r io.Reader) (image.Image, error) {
	var file bytes.Buffer
	if _, err := scan(r, &file); err != nil {
		return nil, err
	}
	m, err := xwebp.Decode(bytes.NewReader(file.Bytes()))
	if err != nil {
		// The file is complete and its headers are valid, so any error
		// is one in the bitstream.
		return nil, FormatError(err.Error())
	}
	return m, nil
}

// DecodeConfig returns the colour model and dimensions of a WebP image
// without decoding it. It reads the headers of r up to the start of the
// image's 'VP8 ' or 'VP8L' chunk, skipping the chunks before it, and
// returns the same errors as Decode for them.
func DecodeConfig(r io.Reader) (image.Config, error) {
	h, err := scan(r, nil)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: h.colorModel(), Width: h.width, Height: h.height}, nil
}

// scanner reads the chunks of a RIFF/WEBP file, or the chunks that make
// up the Frame Data of an 'ANMF' chunk.
type scanner struct {
	r io.Reader
	// remaining is the number of bytes of the RIFF payload, or of the
	// Frame Data, not yet read.
	remaining uint32
	// file, when non-nil, receives a copy of the file that holds only
	// the chunks that golang.org/x/image/webp needs.
	file *bytes.Buffer
	// anim, when non-nil, receives the frames of an animated file, which
	// is otherwise rejected with an UnsupportedError.
	anim *animationScan
	// inFrame is set for the Frame Data of an 'ANMF' chunk, whose
	// chunks are read to their end, padding included.
	inFrame bool
	buf     [anmfHeaderSize]byte
}

// bound names what s.remaining counts down, for error messages.
func (s *scanner) bound() string {
	if s.inFrame {
		return "ANMF chunk"
	}
	return "RIFF file size"
}

// scan reads the headers of a still WebP file from r and checks them
// against RFC 9649 and the package's limits. It stops after the header of
// the 'VP8 ' or 'VP8L' bitstream, which ends the image's data.
//
// With a non-nil file, scan reads the whole bitstream too and writes to
// file a copy of the image that golang.org/x/image/webp can decode: the
// RIFF header, the 'VP8X' and 'ALPH' chunks when the image has alpha, and
// the bitstream chunk. Every chunk is checked before anything is decoded,
// and each is read into file as its bytes arrive, so that a size field in
// the stream never sets the size of an allocation.
func scan(r io.Reader, file *bytes.Buffer) (fileHeader, error) {
	return scanFile(r, file, nil)
}

// scanFile is scan, except that with a non-nil anim an animated file is
// read into anim instead of being rejected. For an animated file, the
// returned header holds the canvas size, and file holds no image.
func scanFile(r io.Reader, file *bytes.Buffer, anim *animationScan) (fileHeader, error) {
	var h fileHeader
	var b [riffHeaderSize]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return h, unexpectedEOF(err)
	}
	// RFC 9649, Section 2.4.
	if string(b[0:4]) != "RIFF" || riff.FourCC(b[8:12]) != fourCCWEBP {
		return h, FormatError("missing RIFF WEBP header")
	}
	size := binary.LittleEndian.Uint32(b[4:])
	if size < 4 || size > maxRIFFSize {
		return h, FormatError(fmt.Sprintf("RIFF file size %d is outside 4 to %d", size, uint32(maxRIFFSize)))
	}
	s := &scanner{r: r, remaining: size - 4, file: file, anim: anim}
	if file != nil {
		// The File Size is set once the copy is complete.
		file.Write(b[:])
	}

	id, n, err := s.next()
	if err != nil {
		return h, err
	}
	switch id {
	case fourCCVP8, fourCCVP8L:
		// The simple file formats, Sections 2.5 and 2.6.
		err = s.bitstream(&h, id, n, false)
	case fourCCVP8X:
		err = s.extended(&h, n)
	default:
		err = FormatError(fmt.Sprintf("first chunk is %q, want 'VP8 ', 'VP8L' or 'VP8X'", id[:]))
	}
	if err != nil {
		return h, err
	}
	if file != nil {
		binary.LittleEndian.PutUint32(file.Bytes()[4:], uint32(file.Len()-8))
	}
	return h, nil
}

// extended reads the extended file format, RFC 9649, Section 2.7, from
// its 'VP8X' chunk of size n to the end of the bitstream.
func (s *scanner) extended(h *fileHeader, n uint32) error {
	if n != vp8xPayloadSize {
		return FormatError(fmt.Sprintf("VP8X chunk is %d bytes, want %d", n, vp8xPayloadSize))
	}
	b := s.buf[:vp8xPayloadSize]
	if err := s.readFull(b); err != nil {
		return err
	}
	animated := b[0]&vp8xAnimationFlag != 0
	if animated && s.anim == nil {
		return UnsupportedError("animation")
	}
	// Figure 7: Canvas Width Minus One and Canvas Height Minus One are
	// 24-bit little-endian values.
	h.width = int(uint24(b[4:])) + 1
	h.height = int(uint24(b[7:])) + 1
	if err := checkLimit(h.width, h.height); err != nil {
		return err
	}
	if animated {
		return s.animation(h)
	}
	if s.file != nil {
		// The flags are rewritten once the chunks are known: the copy
		// holds no ICC profile or metadata, and has alpha exactly when
		// it has an 'ALPH' chunk.
		s.writeChunkHeader(fourCCVP8X, n)
		s.file.Write(b)
	}
	return s.imageData(h)
}

// imageData reads the image data of a single frame, Section 2.7, up to the
// end of its bitstream chunk: an optional 'ALPH' chunk and the 'VP8 ' or
// 'VP8L' chunk, skipping other chunks. h holds the frame size, and s.file,
// when non-nil, the copy up to a 'VP8X' chunk whose flags imageData sets.
func (s *scanner) imageData(h *fileHeader) error {
	// The offset of the 'ALPH' chunk in the copy, which a 'VP8L'
	// bitstream drops.
	alphaOffset := -1
	for {
		id, n, err := s.next()
		if err != nil {
			return err
		}
		switch id {
		case fourCCALPH:
			// Section 2.7.1.2. The Alpha flag of 'VP8X' is not
			// required to match: like the alpha_is_used bit of VP8L,
			// it is information that the chunks themselves settle.
			if h.alpha {
				return FormatError("more than one ALPH chunk")
			}
			if s.file != nil {
				alphaOffset = s.file.Len()
			}
			if err := s.alphaChunk(h, n); err != nil {
				return err
			}
			h.alpha = true

		case fourCCVP8, fourCCVP8L:
			bitstreamOffset := 0
			if s.file != nil {
				bitstreamOffset = s.file.Len()
			}
			if err := s.bitstream(h, id, n, true); err != nil {
				return err
			}
			if h.lossless && h.alpha {
				// A frame with a 'VP8L' chunk SHOULD NOT contain an
				// 'ALPH' chunk, and VP8L carries its own alpha, so the
				// chunk is ignored and dropped from the copy.
				h.alpha = false
				if s.file != nil {
					b := s.file.Bytes()
					k := copy(b[alphaOffset:], b[bitstreamOffset:])
					s.file.Truncate(alphaOffset + k)
				}
			}
			if s.file != nil {
				flags := byte(0)
				if h.alpha {
					flags = vp8xAlphaFlag
				}
				s.file.Bytes()[vp8xFlagsOffset] = flags
			}
			return nil

		default:
			// 'ICCP', 'EXIF', 'XMP ' and unknown chunks are not used,
			// and Section 2.7 tells readers to ignore unknown ones.
			if err := s.skip(n, 0); err != nil {
				return err
			}
		}
	}
}

// alphaChunk reads an 'ALPH' chunk of size n for an image of h's canvas
// size, RFC 9649, Section 2.7.1.2.
func (s *scanner) alphaChunk(h *fileHeader, n uint32) error {
	if n < 1 {
		return FormatError("empty ALPH chunk")
	}
	header := s.buf[:1]
	if err := s.readFull(header); err != nil {
		return err
	}
	// Figure 10: Rsv, P, F and C from the most significant bits. Readers
	// ignore Rsv, and decoders need not use P; every F is defined.
	switch c := header[0] & 0x03; c {
	case alphaCompressionNone:
		if want := uint64(h.width) * uint64(h.height); uint64(n-1) < want {
			return FormatError(fmt.Sprintf("raw ALPH data is %d bytes, want %d", n-1, want))
		}
	case alphaCompressionLossless:
	default:
		return FormatError(fmt.Sprintf("ALPH compression method %d is undefined", c))
	}
	if s.file == nil {
		return s.skip(n, 1)
	}
	return s.copyChunk(fourCCALPH, n, header, true)
}

// bitstream reads a 'VP8 ' or 'VP8L' chunk of size n and sets h from its
// header. In the extended format, the bitstream must have the canvas size
// already in h, Section 2.7.1.1, and in an 'ANMF' chunk the frame size,
// Section 2.7.2.
func (s *scanner) bitstream(h *fileHeader, id riff.FourCC, n uint32, extended bool) error {
	var head []byte
	var width, height int
	var err error
	if id == fourCCVP8 {
		if n < vp8HeaderSize {
			return FormatError(fmt.Sprintf("VP8 chunk is %d bytes, shorter than its header", n))
		}
		head = s.buf[:vp8HeaderSize]
		if err := s.readFull(head); err != nil {
			return err
		}
		width, height, err = vp8FrameSize(head)
	} else {
		if n < vp8lHeaderSize {
			return FormatError(fmt.Sprintf("VP8L chunk is %d bytes, shorter than its header", n))
		}
		head = s.buf[:vp8lHeaderSize]
		if err := s.readFull(head); err != nil {
			return err
		}
		width, height, err = vp8lImageSize(head)
		h.lossless = true
	}
	if err != nil {
		return FormatError(err.Error())
	}
	if extended {
		if width != h.width || height != h.height {
			what := "canvas"
			if s.inFrame {
				what = "frame"
			}
			return FormatError(fmt.Sprintf("bitstream is %dx%d, but the %s is %dx%d", width, height, what, h.width, h.height))
		}
	} else {
		h.width, h.height = width, height
		if err := checkLimit(width, height); err != nil {
			return err
		}
	}
	if s.file == nil {
		return nil
	}
	// The padding byte of the last chunk of a file is not needed, so it
	// is not read, and it may be missing. In Frame Data, chunks follow.
	return s.copyChunk(id, n, head, s.inFrame)
}

// next reads the header of the next chunk, RFC 9649, Section 2.3, and
// checks that its payload fits in the RIFF payload.
func (s *scanner) next() (riff.FourCC, uint32, error) {
	if s.remaining == 0 {
		return riff.FourCC{}, 0, FormatError("no VP8 or VP8L chunk")
	}
	if s.remaining < chunkHeaderSize {
		return riff.FourCC{}, 0, FormatError("chunk header beyond the " + s.bound())
	}
	b := s.buf[:chunkHeaderSize]
	if err := s.readFull(b); err != nil {
		return riff.FourCC{}, 0, err
	}
	id := riff.FourCC(b[:4])
	n := binary.LittleEndian.Uint32(b[4:])
	if n > s.remaining {
		return riff.FourCC{}, 0, FormatError(fmt.Sprintf("%q chunk of %d bytes beyond the %s", id[:], n, s.bound()))
	}
	return id, n, nil
}

// readFull reads len(b) bytes of the RIFF payload, which the caller has
// checked are within it.
func (s *scanner) readFull(b []byte) error {
	if _, err := io.ReadFull(s.r, b); err != nil {
		return unexpectedEOF(err)
	}
	s.remaining -= uint32(len(b))
	return nil
}

// skip discards the rest of a chunk payload of size n, of which done bytes
// have been read, and its padding byte, Section 2.3.
func (s *scanner) skip(n, done uint32) error {
	padded := uint64(n-done) + uint64(n&1)
	if padded > uint64(s.remaining) {
		return FormatError("chunk padding beyond the " + s.bound())
	}
	if _, err := io.CopyN(io.Discard, s.r, int64(padded)); err != nil {
		return unexpectedEOF(err)
	}
	s.remaining -= uint32(padded)
	return nil
}

// copyChunk copies a chunk of size n to s.file: its header, head, the part
// of the payload already read, then the rest of the payload, and a padding
// byte, which is read from r too when readPadding is set.
func (s *scanner) copyChunk(id riff.FourCC, n uint32, head []byte, readPadding bool) error {
	if readPadding && n&1 != 0 && uint64(n)-uint64(len(head))+1 > uint64(s.remaining) {
		return FormatError("chunk padding beyond the " + s.bound())
	}
	s.writeChunkHeader(id, n)
	s.file.Write(head)
	rest := int64(n) - int64(len(head))
	if _, err := io.CopyN(s.file, s.r, rest); err != nil {
		return unexpectedEOF(err)
	}
	s.remaining -= uint32(rest)
	if n&1 != 0 {
		s.file.WriteByte(0)
		if readPadding {
			return s.readFull(s.buf[:1])
		}
	}
	return nil
}

func (s *scanner) writeChunkHeader(id riff.FourCC, n uint32) {
	s.file.Write(id[:])
	s.file.Write(binary.LittleEndian.AppendUint32(s.buf[:0:0], n))
}

// uint24 returns the 24-bit little-endian value at the start of b, the
// form of the sizes and coordinates in 'VP8X' and 'ANMF', RFC 9649,
// Section 2.7.
func uint24(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
}

// checkLimit returns an UnsupportedError for an image larger than the
// package's limit. The VP8X canvas can be larger, and a VP8L bitstream
// one pixel larger, than a VP8 frame, which is limited to 14-bit sizes.
func checkLimit(width, height int) error {
	if width > maxDimension || height > maxDimension {
		return UnsupportedError(fmt.Sprintf("image size %dx%d exceeds %dx%d", width, height, maxDimension, maxDimension))
	}
	return nil
}

// unexpectedEOF turns the io.EOF of a stream that ends before the data
// its headers describe into io.ErrUnexpectedEOF, and returns any other
// error as is.
func unexpectedEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

// vp8FrameSize returns the dimensions in the VP8 key frame header at the
// start of b, RFC 6386, Section 9.1: a 3-byte frame tag whose lowest bit is
// 0 for a key frame, the start code 9d 01 2a, and two 16-bit fields whose
// upper 2 bits are a scaling hint. b holds at least vp8HeaderSize bytes.
func vp8FrameSize(b []byte) (width, height int, err error) {
	if b[0]&1 != 0 {
		return 0, 0, errors.New("VP8 bitstream is not a key frame")
	}
	if b[3] != 0x9d || b[4] != 0x01 || b[5] != 0x2a {
		return 0, 0, errors.New("VP8 bitstream has no key frame start code")
	}
	width = int(binary.LittleEndian.Uint16(b[6:]) & 0x3fff)
	height = int(binary.LittleEndian.Uint16(b[8:]) & 0x3fff)
	if width == 0 || height == 0 {
		return 0, 0, fmt.Errorf("VP8 frame size %dx%d is empty", width, height)
	}
	return width, height, nil
}

// vp8lImageSize returns the dimensions in the VP8L header at the start of
// b, RFC 9649, Section 3.4: the signature byte, then 14 bits each of width
// and height minus one, an alpha hint bit and a 3-bit version, packed least
// significant bit first. b holds at least vp8lHeaderSize bytes.
func vp8lImageSize(b []byte) (width, height int, err error) {
	if b[0] != vp8lSignature {
		return 0, 0, fmt.Errorf("VP8L bitstream has signature %#02x, want %#02x", b[0], vp8lSignature)
	}
	bits := binary.LittleEndian.Uint32(b[1:])
	// Any version other than 0 "should be treated as an error".
	if version := bits >> 29; version != 0 {
		return 0, 0, fmt.Errorf("VP8L version %d is not 0", version)
	}
	return int(bits&0x3fff) + 1, int(bits>>14&0x3fff) + 1, nil
}
