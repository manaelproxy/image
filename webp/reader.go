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

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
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
)

func init() {
	// Every WebP file, still or animated, starts with the RIFF header,
	// whose File Size can be anything, the 'WEBP' form type and a first
	// chunk of 'VP8 ', 'VP8L' or 'VP8X', RFC 9649, Sections 2.4 to 2.7.
	image.RegisterFormat("webp", "RIFF????WEBPVP8", Decode, DecodeConfig)
}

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

// payloads holds what scan keeps of the image data of a still image or
// of a frame: the payloads of its 'ALPH' chunk, when the image has alpha,
// and of its 'VP8 ' or 'VP8L' chunk, without chunk headers or padding.
type payloads struct {
	alpha, bitstream bytes.Buffer
}

// Decode reads a WebP image from r and returns it as an image.Image: an
// *image.YCbCr for an opaque lossy image, an *image.NYCbCrA for a lossy
// image with alpha, and an *image.NRGBA for a lossless image. Its bounds
// start at the origin.
//
// Decode reads r up to the end of the image's 'VP8 ' or 'VP8L' chunk,
// checks the headers as DecodeConfig does, and only then decodes the
// bitstream and the 'ALPH' chunk. Memory use is thus bounded by the size
// of the input and of the image, at most 16383x16383 pixels. Chunks other
// than the bitstream and 'ALPH', such as metadata, are skipped without
// being kept.
//
// A truncated file returns io.ErrUnexpectedEOF and a malformed one a
// FormatError. An animated file returns an UnsupportedError, as does a
// lossless bitstream whose prefix codes would take more memory than the
// decoder allows, a limit that encoders stay far below. An error from r
// is returned as is.
func Decode(r io.Reader) (image.Image, error) {
	var p payloads
	h, err := scan(r, &p)
	if err != nil {
		return nil, err
	}
	return decodeImage(&h, &p, image.Point{})
}

// decodeImage decodes the image data p of a still image or a frame, whose
// headers scan has read into h and checked, and moves the image's bounds
// to start at offset.
//
// Each image type addresses its pixels relative to Rect.Min, so moving
// the rectangle moves the image. A frame starts at even coordinates, RFC
// 9649, Section 2.7.1.1, so the chroma samples of a YCbCr image keep their
// alignment.
func decodeImage(h *fileHeader, p *payloads, offset image.Point) (image.Image, error) {
	if h.lossless {
		m, err := vp8l.Decode(p.bitstream.Bytes())
		if err != nil {
			return nil, bitstreamError("VP8L bitstream", err)
		}
		m.Rect = m.Rect.Add(offset)
		return m, nil
	}
	frame, err := vp8.Decode(p.bitstream.Bytes())
	if err != nil {
		return nil, bitstreamError("VP8 bitstream", err)
	}
	frame.Rect = frame.Rect.Add(offset)
	if !h.alpha {
		return frame, nil
	}
	// Section 2.7.1.2: the alpha plane has the size of the frame, which
	// the chunk does not record.
	b := frame.Bounds()
	alpha, err := alph.Decode(p.alpha.Bytes(), b.Dx(), b.Dy())
	if err != nil {
		return nil, bitstreamError("ALPH chunk", err)
	}
	m, err := alph.Combine(frame, alpha)
	if err != nil {
		return nil, FormatError(err.Error())
	}
	return m, nil
}

// bitstreamError returns the error that Decode returns for err, an error
// from the decoder of what. scan has read the whole chunk, so data that
// ends before the image does is malformed rather than truncated.
func bitstreamError(what string, err error) error {
	var msg string
	switch e := err.(type) {
	case vp8l.UnsupportedError:
		return UnsupportedError(what + ": " + string(e))
	case vp8.FormatError:
		msg = string(e)
	case vp8l.FormatError:
		msg = string(e)
	case alph.FormatError:
		msg = string(e)
	default:
		if errors.Is(err, io.ErrUnexpectedEOF) {
			msg = "data ends before the image does"
		} else {
			msg = err.Error()
		}
	}
	return FormatError(what + ": " + msg)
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
	// data, when non-nil, receives the payloads of the image's 'ALPH'
	// and bitstream chunks.
	data *payloads
	// anim, when non-nil, receives the frames of an animated file, which
	// is otherwise rejected with an UnsupportedError.
	anim *animationScan
	// inFrame is set for the Frame Data of an 'ANMF' chunk, whose
	// chunks are read to their end, padding included.
	inFrame bool
	buf     [anmfHeaderSize]byte
	// skipped is the reader that skip discards from, kept here so that
	// skipping a chunk does not allocate.
	skipped io.LimitedReader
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
// With a non-nil data, scan reads the whole bitstream too, and keeps in
// data the payloads that Decode decodes: the bitstream, and the 'ALPH'
// chunk of a lossy image with alpha. Every chunk is checked before
// anything is decoded, and each payload is read into data as its bytes
// arrive, so that a size field in the stream never sets the size of an
// allocation.
func scan(r io.Reader, data *payloads) (fileHeader, error) {
	return scanFile(r, data, nil)
}

// scanFile is scan, except that with a non-nil anim an animated file is
// read into anim instead of being rejected. For an animated file, the
// returned header holds the canvas size, and data is left empty: with a
// non-nil data each frame keeps its own payloads in anim, and with a nil
// one the frames are only counted.
func scanFile(r io.Reader, data *payloads, anim *animationScan) (fileHeader, error) {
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
	s := &scanner{r: r, remaining: size - 4, data: data, anim: anim}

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
		err = FormatError(fmt.Sprintf("first chunk is %q, want 'VP8 ', 'VP8L' or 'VP8X'", string(id[:])))
	}
	return h, err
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
	return s.imageData(h)
}

// imageData reads the image data of a single frame, Section 2.7, up to the
// end of its bitstream chunk: an optional 'ALPH' chunk and the 'VP8 ' or
// 'VP8L' chunk, skipping other chunks. h holds the frame size.
func (s *scanner) imageData(h *fileHeader) error {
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
			if err := s.alphaChunk(h, n); err != nil {
				return err
			}
			h.alpha = true

		case fourCCVP8, fourCCVP8L:
			if err := s.bitstream(h, id, n, true); err != nil {
				return err
			}
			if h.lossless && h.alpha {
				// A frame with a 'VP8L' chunk SHOULD NOT contain an
				// 'ALPH' chunk, and VP8L carries its own alpha, so the
				// chunk is ignored.
				h.alpha = false
				if s.data != nil {
					s.data.alpha = bytes.Buffer{}
				}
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
	// ignore Rsv, and every F is defined. The undefined values of P and C
	// are rejected here, as alph.Decode rejects them, so that
	// DecodeConfig rejects them too, and so is raw data of other than one
	// byte per pixel, which the chunk size settles.
	if p := header[0] >> 4 & 0x03; p > alphaPreprocessingLevelReduction {
		return FormatError(fmt.Sprintf("ALPH preprocessing %d is undefined", p))
	}
	switch c := header[0] & 0x03; c {
	case alphaCompressionNone:
		if want := uint64(h.width) * uint64(h.height); uint64(n-1) != want {
			return FormatError(fmt.Sprintf("raw ALPH data is %d bytes, want %d", n-1, want))
		}
	case alphaCompressionLossless:
	default:
		return FormatError(fmt.Sprintf("ALPH compression method %d is undefined", c))
	}
	if s.data == nil {
		return s.skip(n, 1)
	}
	return s.copyPayload(&s.data.alpha, n, header, true)
}

// bitstream reads a 'VP8 ' or 'VP8L' chunk of size n and sets h from its
// header. In the extended format, the bitstream must have the canvas size
// already in h, Section 2.7.1.1, and in an 'ANMF' chunk the frame size,
// Section 2.7.2.
func (s *scanner) bitstream(h *fileHeader, id riff.FourCC, n uint32, extended bool) error {
	var head []byte
	var c image.Config
	if id == fourCCVP8 {
		if n < vp8HeaderSize {
			return FormatError(fmt.Sprintf("VP8 chunk is %d bytes, shorter than its header", n))
		}
		head = s.buf[:vp8HeaderSize]
		if err := s.readFull(head); err != nil {
			return err
		}
		var err error
		if c, err = vp8.DecodeConfig(head); err != nil {
			return bitstreamError("VP8 bitstream", err)
		}
	} else {
		if n < vp8lHeaderSize {
			return FormatError(fmt.Sprintf("VP8L chunk is %d bytes, shorter than its header", n))
		}
		head = s.buf[:vp8lHeaderSize]
		if err := s.readFull(head); err != nil {
			return err
		}
		var err error
		if c, err = vp8l.DecodeConfig(head); err != nil {
			return bitstreamError("VP8L bitstream", err)
		}
		h.lossless = true
	}
	if extended {
		if c.Width != h.width || c.Height != h.height {
			what := "canvas"
			if s.inFrame {
				what = "frame"
			}
			return FormatError(fmt.Sprintf("bitstream is %dx%d, but the %s is %dx%d", c.Width, c.Height, what, h.width, h.height))
		}
	} else {
		h.width, h.height = c.Width, c.Height
		if err := checkLimit(c.Width, c.Height); err != nil {
			return err
		}
	}
	if s.data == nil {
		// Chunks follow the bitstream in Frame Data, so it is read past.
		// A still file ends with it, and is read no further.
		if s.inFrame {
			return s.skip(n, uint32(len(head)))
		}
		return nil
	}
	// The padding byte of the last chunk of a file is not needed, so it
	// is not read, and it may be missing. In Frame Data, chunks follow.
	return s.copyPayload(&s.data.bitstream, n, head, s.inFrame)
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
		return riff.FourCC{}, 0, FormatError(fmt.Sprintf("%q chunk of %d bytes beyond the %s", string(id[:]), n, s.bound()))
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
	s.skipped = io.LimitedReader{R: s.r, N: int64(padded)}
	if _, err := io.Copy(io.Discard, &s.skipped); err != nil {
		return err
	}
	if s.skipped.N != 0 {
		return io.ErrUnexpectedEOF
	}
	s.remaining -= uint32(padded)
	return nil
}

// copyPayload copies a chunk payload of size n to dst: head, the part of
// the payload already read, then the rest of the payload as it arrives.
// The padding byte, Section 2.3, is read and discarded too when
// readPadding is set, and is otherwise left unread.
func (s *scanner) copyPayload(dst *bytes.Buffer, n uint32, head []byte, readPadding bool) error {
	if readPadding && n&1 != 0 && uint64(n)-uint64(len(head))+1 > uint64(s.remaining) {
		return FormatError("chunk padding beyond the " + s.bound())
	}
	dst.Write(head)
	rest := int64(n) - int64(len(head))
	if _, err := io.CopyN(dst, s.r, rest); err != nil {
		return unexpectedEOF(err)
	}
	s.remaining -= uint32(rest)
	if readPadding && n&1 != 0 {
		return s.readFull(s.buf[:1])
	}
	return nil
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
