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
	"time"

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

	// animPayloadSize covers the Background Color and Loop Count of an
	// 'ANIM' chunk, RFC 9649, Section 2.7.1.1, Figure 8.
	animPayloadSize = 6

	// maxFrames is the most frames DecodeAll returns.
	maxFrames = 1 << 16
	// maxAnimationPixels is the most pixels that the frames DecodeAll
	// returns may hold together: as many as the largest still image.
	maxAnimationPixels = maxDimension * maxDimension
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
// than the bitstream and 'ALPH' are skipped without being kept, metadata
// included, which DecodeAll returns.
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

// DecodeAll reads a WebP file from r and returns its frames and its
// metadata. An animated file, RFC 9649, Section 2.7.1.1, returns each
// frame as it is coded, as image/gif's DecodeAll does: Canvases assembles
// them into what a viewer displays. A still file returns one frame that
// covers the canvas, with a Duration of 0 and BlendOverwrite, played once.
//
// The ICC profile, Exif and XMP of the 'ICCP', 'EXIF' and 'XMP ' chunks
// are returned in the Animation, of a still file as of an animated one,
// wherever they are in the file and whatever the 'VP8X' flags say, as the
// 'ALPH' chunk is read whatever its flag says. Each is read only after its
// size has been checked: one of more than 16 MiB returns an
// UnsupportedError, and a second chunk of a kind a FormatError.
//
// For an animated file, DecodeAll reads r to the end of the RIFF file and
// checks every chunk and every frame header before it decodes any frame,
// each frame as Decode would decode it as a still image. The frames may
// hold at most as many pixels together as the largest still image,
// 16383x16383, and there may be at most 65536 of them; a larger animation
// returns an UnsupportedError before anything is decoded. Memory use is
// thus bounded by the size of the input and of the frames, and does not
// depend on the canvas size. A still file is read as Decode reads it, and
// then on to the end of the RIFF file, for the 'EXIF' and 'XMP ' chunks
// that follow the image data, so that a file cut short after its image
// data returns io.ErrUnexpectedEOF here though Decode reads it.
// DecodeAllConfig reports the number and the pixels of the frames, so that
// a caller can check them against a smaller budget first.
//
// A truncated file returns io.ErrUnexpectedEOF and a malformed one a
// FormatError, as for Decode, as does an animated file without an 'ANIM'
// chunk or frames, or with a frame outside the canvas. An error from r is
// returned as is.
func DecodeAll(r io.Reader) (*Animation, error) {
	var p payloads
	var as animationScan
	var ms metadataScan
	h, err := scanFile(r, &p, &as, &ms)
	if err != nil {
		return nil, err
	}
	a := &Animation{Config: image.Config{ColorModel: color.NRGBAModel, Width: h.width, Height: h.height}}
	a.ICCProfile, a.Exif, a.XMP = ms.result()
	if !as.animated {
		m, err := decodeImage(&h, &p, image.Point{})
		if err != nil {
			return nil, err
		}
		a.Frames = []Frame{{Image: m, Blend: BlendOverwrite}}
		a.LoopCount = 1
		return a, nil
	}
	a.Background = as.background
	a.LoopCount = as.loopCount
	a.Frames = make([]Frame, len(as.frames))
	for i := range as.frames {
		f := &as.frames[i]
		m, err := decodeImage(&f.header, f.data, f.offset)
		if err != nil {
			return nil, err
		}
		a.Frames[i] = Frame{Image: m, Duration: f.duration, Blend: f.blend, Dispose: f.dispose}
		// The payloads are no longer needed once the frame is decoded.
		f.data = nil
	}
	return a, nil
}

// DecodeAllConfig returns the canvas, the number of frames and the number
// of pixels of the frames of a WebP file without decoding any of them, so
// that a caller can check them against its budget before calling
// DecodeAll, as DecodeConfig lets it before Decode. It checks the headers
// as DecodeAll does and returns the same errors for them, including the
// UnsupportedError for an animation beyond DecodeAll's limits.
//
// For an animated file, DecodeAllConfig reads r to the end of the RIFF
// file, since each 'ANMF' chunk must be read past to reach the next one,
// and checks every chunk and frame header as DecodeAll does, but keeps none
// of the frames' data: it reads as many bytes as DecodeAll and allocates a
// fixed amount, whatever the input. A still file is read as DecodeConfig
// reads it, and is reported as the one frame that DecodeAll returns for
// it. The metadata chunks it reads past are checked as DecodeAll checks
// them but not kept, so the 'EXIF' and 'XMP ' chunks after the image data
// of a still file, which it does not read, are not checked.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	var as animationScan
	var ms metadataScan
	h, err := scanFile(r, nil, &as, &ms)
	if err != nil {
		return AnimationConfig{}, err
	}
	c := AnimationConfig{
		Config:      image.Config{ColorModel: color.NRGBAModel, Width: h.width, Height: h.height},
		Frames:      1,
		FramePixels: h.width * h.height,
	}
	if as.animated {
		c.Frames = as.count
		// The pixels are at most maxAnimationPixels, which an int holds.
		c.FramePixels = int(as.pixels)
	}
	return c, nil
}

// animationScan holds what scanFile reads from an animated file.
type animationScan struct {
	animated   bool
	background color.NRGBA
	loopCount  int
	// count is the number of frames so far.
	count int
	// frames holds the frames when scanFile keeps the image data, and is
	// otherwise empty.
	frames []codedFrame
	// pixels is the number of pixels of the frames so far.
	pixels uint64
	// frame reads the Frame Data of each 'ANMF' chunk in turn, kept here
	// so that reading a frame does not allocate.
	frame scanner
}

// Metadata chunk kinds, the indices of metadataScan's arrays.
const (
	metadataICCP = iota
	metadataEXIF
	metadataXMP
	metadataKinds
)

// metadataFourCCs are the FourCCs of the metadata chunk kinds, RFC 9649,
// Sections 2.7.1.4 and 2.7.1.5.
var metadataFourCCs = [metadataKinds]riff.FourCC{fourCCICCP, fourCCEXIF, fourCCXMP}

// exifIdentifier is the identifier code of the APP1 segment of a JPEG file
// that holds Exif, which some encoders write at the start of an 'EXIF'
// chunk too, before the TIFF byte-order mark.
const exifIdentifier = "Exif\x00\x00"

// metadataScan holds what scanFile reads of the metadata chunks of a
// file.
type metadataScan struct {
	// seen records the kinds of the chunks read so far, so that a second
	// chunk of a kind is rejected.
	seen [metadataKinds]bool
	// data holds the payloads of the chunks when scanFile keeps the image
	// data, and is otherwise empty.
	data [metadataKinds]bytes.Buffer
}

// result returns the ICC profile, Exif and XMP of ms in the form that
// Animation documents, each nil when the file holds none.
func (ms *metadataScan) result() (icc, exif, xmp []byte) {
	icc = ms.data[metadataICCP].Bytes()
	exif = ms.data[metadataEXIF].Bytes()
	xmp = ms.data[metadataXMP].Bytes()
	// RFC 9649 does not give the form of the Exif metadata, and the
	// package returns it as Options takes it, from the byte-order mark.
	// Exif in another form is returned as it is, and not parsed.
	exif = bytes.TrimPrefix(exif, []byte(exifIdentifier))
	return nilIfEmpty(icc), nilIfEmpty(exif), nilIfEmpty(xmp)
}

// nilIfEmpty returns nil for an empty b, and b otherwise.
func nilIfEmpty(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	return b
}

// codedFrame is a frame that has been read and checked but not decoded.
type codedFrame struct {
	offset   image.Point
	duration time.Duration
	blend    BlendMethod
	dispose  DisposalMethod
	// header is what the frame's bitstream and 'ALPH' chunk say about
	// its image, whose size is the frame's.
	header fileHeader
	// data holds the payloads of those chunks, as scan keeps them for a
	// still file.
	data *payloads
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
	// meta, when non-nil, receives the metadata chunks, which are
	// otherwise skipped. With a nil data, they are checked but not kept.
	meta *metadataScan
	// padding is set when the payload last copied was of odd size and its
	// padding byte has not been read.
	padding bool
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
	return scanFile(r, data, nil, nil)
}

// scanFile is scan, except that with a non-nil anim an animated file is
// read into anim instead of being rejected. For an animated file, the
// returned header holds the canvas size, and data is left empty: with a
// non-nil data each frame keeps its own payloads in anim, and with a nil
// one the frames are only counted.
//
// With a non-nil meta, the metadata chunks are read into meta, kept with
// a non-nil data and otherwise only checked. A still file is then read
// past its image data to the end of the RIFF file when data is non-nil,
// for the metadata chunks that follow the image data.
func scanFile(r io.Reader, data *payloads, anim *animationScan, meta *metadataScan) (fileHeader, error) {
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
	s := &scanner{r: r, remaining: size - 4, data: data, anim: anim, meta: meta}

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
	if err == nil && meta != nil && data != nil && (anim == nil || !anim.animated) {
		err = s.trailer()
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
			if err := s.otherChunk(id, n); err != nil {
				return err
			}
		}
	}
}

// trailer reads the chunks of a still file that follow its bitstream
// chunk, to the end of the RIFF payload: Section 2.7 places the 'EXIF' and
// 'XMP ' chunks after the image data. Chunks other than metadata are
// skipped, image data included, which Decode does not read either.
func (s *scanner) trailer() error {
	if s.padding {
		// The padding byte of the bitstream chunk, which a file that ends
		// with the chunk may lack.
		if s.remaining <= 1 {
			return nil
		}
		if err := s.readFull(s.buf[:1]); err != nil {
			return err
		}
	}
	for s.remaining > 0 {
		id, n, err := s.next()
		if err != nil {
			return err
		}
		if err := s.otherChunk(id, n); err != nil {
			return err
		}
	}
	return nil
}

// otherChunk reads a chunk of size n outside the image data: a metadata
// chunk into s.meta when it is non-nil, and otherwise skips it, as Section
// 2.7 tells readers to skip unknown chunks.
func (s *scanner) otherChunk(id riff.FourCC, n uint32) error {
	if s.meta != nil {
		for k, fourCC := range metadataFourCCs {
			if id == fourCC {
				return s.metadataChunk(k, n)
			}
		}
	}
	return s.skip(n, 0)
}

// metadataChunk reads a metadata chunk of kind k and size n, Sections
// 2.7.1.4 and 2.7.1.5, and keeps its payload when s keeps the image data.
// The size is checked against the package's bound before anything is
// read, and the payload is copied as its bytes arrive.
func (s *scanner) metadataChunk(k int, n uint32) error {
	m := s.meta
	name := string(metadataFourCCs[k][:])
	if m.seen[k] {
		return FormatError(fmt.Sprintf("more than one %q chunk", name))
	}
	m.seen[k] = true
	if n > maxMetadataSize {
		return UnsupportedError(fmt.Sprintf("%q chunk of %d bytes, more than %d", name, n, maxMetadataSize))
	}
	if s.data == nil {
		return s.skip(n, 0)
	}
	return s.copyPayload(&m.data[k], n, nil, true)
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

// animation reads the chunks of an animated file after its 'VP8X' chunk,
// RFC 9649, Sections 2.7 and 2.7.1.1, to the end of the RIFF payload. h
// holds the canvas size. 'ANIM' must come before the frames, and the
// image data consists of 'ANMF' chunks only; metadata chunks are read as
// otherChunk reads them, and unknown chunks skipped.
func (s *scanner) animation(h *fileHeader) error {
	a := s.anim
	a.animated = true
	haveANIM := false
	for s.remaining > 0 {
		id, n, err := s.next()
		if err != nil {
			return err
		}
		switch id {
		case fourCCANIM:
			if haveANIM {
				return FormatError("more than one ANIM chunk")
			}
			haveANIM = true
			if err := s.animChunk(n); err != nil {
				return err
			}
		case fourCCANMF:
			if !haveANIM {
				return FormatError("ANMF chunk before the ANIM chunk")
			}
			if err := s.anmfChunk(h, n); err != nil {
				return err
			}
		case fourCCALPH, fourCCVP8, fourCCVP8L:
			return FormatError(fmt.Sprintf("%q chunk outside an ANMF chunk in an animated file", string(id[:])))
		default:
			if err := s.otherChunk(id, n); err != nil {
				return err
			}
		}
	}
	if !haveANIM {
		// Section 2.7.1.1: the chunk MUST appear if the Animation flag
		// is set.
		return FormatError("animated file without an ANIM chunk")
	}
	if a.count == 0 {
		// Section 2.7: the image data of an animated image consists of
		// frames, and Section 2.7.2 requires an 'ANMF' chunk after
		// 'ANIM'.
		return FormatError("animated file without ANMF chunks")
	}
	return nil
}

// animChunk reads an 'ANIM' chunk of size n, Section 2.7.1.1, Figure 8.
// Bytes after the fields it defines are ignored.
func (s *scanner) animChunk(n uint32) error {
	if n < animPayloadSize {
		return FormatError(fmt.Sprintf("ANIM chunk is %d bytes, want %d", n, animPayloadSize))
	}
	b := s.buf[:animPayloadSize]
	if err := s.readFull(b); err != nil {
		return err
	}
	// The Background Color is in [Blue, Green, Red, Alpha] byte order.
	s.anim.background = color.NRGBA{R: b[2], G: b[1], B: b[0], A: b[3]}
	s.anim.loopCount = int(binary.LittleEndian.Uint16(b[4:]))
	return s.skip(n, animPayloadSize)
}

// anmfChunk reads an 'ANMF' chunk of size n on a canvas of h's size,
// Section 2.7.1.1, Figure 9. When s keeps the image data, it copies the
// frame's image data, as scan does for a still file, and records the
// frame; otherwise it only counts the frame and its pixels.
func (s *scanner) anmfChunk(h *fileHeader, n uint32) error {
	a := s.anim
	if n < anmfHeaderSize {
		return FormatError(fmt.Sprintf("ANMF chunk is %d bytes, shorter than its header", n))
	}
	b := s.buf[:anmfHeaderSize]
	if err := s.readFull(b); err != nil {
		return err
	}
	x := 2 * int(uint24(b[0:]))
	y := 2 * int(uint24(b[3:]))
	fh := fileHeader{width: int(uint24(b[6:])) + 1, height: int(uint24(b[9:])) + 1}
	duration := time.Duration(uint24(b[12:])) * time.Millisecond
	// Readers ignore the 6 reserved bits.
	blend := BlendAlpha
	if b[15]&anmfBlendBit != 0 {
		blend = BlendOverwrite
	}
	dispose := DisposalNone
	if b[15]&anmfDisposeBit != 0 {
		dispose = DisposalBackground
	}

	// Section 2.7.2: the frame MUST be inside the canvas.
	if x+fh.width > h.width || y+fh.height > h.height {
		return FormatError(fmt.Sprintf("frame %dx%d at (%d,%d) is outside the %dx%d canvas", fh.width, fh.height, x, y, h.width, h.height))
	}
	if a.count == maxFrames {
		return UnsupportedError(fmt.Sprintf("animation of more than %d frames", maxFrames))
	}
	a.pixels += uint64(fh.width) * uint64(fh.height)
	if a.pixels > maxAnimationPixels {
		return UnsupportedError(fmt.Sprintf("animation frames of more than %d pixels in all", maxAnimationPixels))
	}

	// The Frame Data is a sequence of padded chunks: an optional 'ALPH'
	// chunk, a bitstream chunk and unknown chunks, Section 2.7.1.1. Its
	// image data is read as that of a still file whose canvas is the
	// frame.
	//
	// The Frame Data is read over the chunk's padded size, as the 'RIFF'
	// payload is: a writer that counts the padding byte of the last
	// chunk of the Frame Data in that chunk but not in the 'ANMF' chunk
	// still writes it, as the padding byte of the 'ANMF' chunk.
	data := n - anmfHeaderSize
	if n&1 != 0 {
		if s.remaining <= data {
			return FormatError("chunk padding beyond the RIFF file size")
		}
		data++
	}
	var p *payloads
	if s.data != nil {
		p = new(payloads)
	}
	fs := &a.frame
	*fs = scanner{r: s.r, remaining: data, data: p, inFrame: true}
	if err := fs.imageData(&fh); err != nil {
		return err
	}
	for fs.remaining > 0 {
		id, n, err := fs.next()
		if err != nil {
			return err
		}
		switch id {
		case fourCCALPH:
			return FormatError("ALPH chunk after the bitstream of a frame")
		case fourCCVP8, fourCCVP8L:
			return FormatError("more than one bitstream in a frame")
		}
		// Section 2.7.1.6: readers SHOULD ignore unknown chunks.
		if err := fs.skip(n, 0); err != nil {
			return err
		}
	}
	// fs has read the Frame Data and the 'ANMF' chunk's padding byte.
	s.remaining -= data
	a.count++
	if p != nil {
		a.frames = append(a.frames, codedFrame{
			offset:   image.Pt(x, y),
			duration: duration,
			blend:    blend,
			dispose:  dispose,
			header:   fh,
			data:     p,
		})
	}
	return nil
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
	s.padding = n&1 != 0 && !readPadding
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
