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
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"time"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

const (
	// vp8lSignature is the first byte of a VP8L bitstream, RFC 9649,
	// Section 3.4.
	vp8lSignature = 0x2f

	// vp8xAlphaFlag is the Alpha (L) bit of the VP8X flags byte. Bits are
	// numbered MSB 0 (RFC 9649, Section 2.2), so the 'L' at bit 3 of
	// Figure 7 is 0x10.
	vp8xAlphaFlag = 0x10

	// maxFrameDuration is the largest Frame Duration of an 'ANMF' chunk,
	// a 24-bit count of milliseconds, RFC 9649, Section 2.7.1.1.
	maxFrameDuration = 1<<24 - 1
	// maxLoopCount is the largest Loop Count of an 'ANIM' chunk, a
	// uint16, Section 2.7.1.1.
	maxLoopCount = 1<<16 - 1
)

// Alpha filtering methods, RFC 9649, Section 2.7.1.2.
const (
	alphaFilterNone       = alph.FilterNone
	alphaFilterHorizontal = alph.FilterHorizontal
	alphaFilterVertical   = alph.FilterVertical
	alphaFilterGradient   = alph.FilterGradient
)

// Alpha preprocessing values, RFC 9649, Section 2.7.1.2.
const (
	alphaPreprocessingNone           = alph.PreprocessingNone
	alphaPreprocessingLevelReduction = alph.PreprocessingLevelReduction
)

// DefaultQuality is the quality Encode uses when it is given nil options,
// as in image/jpeg.
const DefaultQuality = 75

// Options are the encoding parameters.
type Options struct {
	// Quality ranges from 1 to 100 inclusive, higher is better, as in
	// jpeg.Options. A value outside that range is clamped to it, so the
	// zero value means 1. It is ignored when Lossless is set.
	Quality int
	// Lossless selects the lossless format of RFC 9649, Section 3, which
	// keeps every pixel exactly, instead of the lossy VP8 format.
	Lossless bool
}

// Encode writes the image m to w in WebP format. A nil o encodes lossily
// at DefaultQuality.
//
// m may be from 1x1 to 16383x16383 pixels, and its bounds need not start at
// the origin; a nil image or one of any other size returns a FormatError
// before anything is written. Alpha is kept exactly in both formats, and an
// image whose alpha is 255 everywhere is written without an alpha channel.
// The lossless format also keeps the colour of fully transparent pixels;
// the lossy format replaces it. The colour of a premultiplied image, such
// as *image.RGBA, is divided by its alpha first, as color.NRGBAModel does.
//
// The file holds one still image and no metadata, in the layout RFC 9649
// recommends for it: the simple lossy format (Section 2.5) for an opaque
// lossy image, the extended format with an 'ALPH' chunk (Section 2.7) for a
// lossy image with alpha, and the simple lossless format (Section 2.6) for
// a lossless one. An error from w is returned as is.
func Encode(w io.Writer, m image.Image, o *Options) error {
	if m == nil {
		return FormatError("nil image")
	}
	b := m.Bounds()
	if b.Dx() < 1 || b.Dy() < 1 || b.Dx() > maxDimension || b.Dy() > maxDimension {
		return FormatError(fmt.Sprintf("image size %dx%d is outside 1x1 to %dx%d", b.Dx(), b.Dy(), maxDimension, maxDimension))
	}

	quality, lossless := o.settings()
	s, err := encodeImage(m, quality, lossless)
	if err != nil {
		return err
	}
	return writeContainer(w, s)
}

// settings returns the quality and the format that o selects, with the
// quality clamped to its range.
func (o *Options) settings() (quality int, lossless bool) {
	if o == nil {
		return DefaultQuality, false
	}
	return min(max(o.Quality, vp8.MinQuality), vp8.MaxQuality), o.Lossless
}

// encodeImage encodes m, whose size has been checked, as a still image in
// the format that quality and lossless select.
func encodeImage(m image.Image, quality int, lossless bool) (*stillImage, error) {
	if !lossless {
		return encodeLossy(m, quality)
	}
	bitstream, err := vp8l.Encode(m)
	if err != nil {
		return nil, err
	}
	b := m.Bounds()
	return &stillImage{width: b.Dx(), height: b.Dy(), lossless: true, bitstream: bitstream}, nil
}

// EncodeAll writes the animation a to w in WebP format, RFC 9649, Section
// 2.7.1.1, as image/gif's EncodeAll does for GIF. A nil o encodes every
// frame lossily at DefaultQuality, and otherwise o applies to every frame
// as it does to a still image in Encode.
//
// a.Config gives the size of the canvas, from 1x1 to 16383x16383 pixels;
// its ColorModel is ignored. Each frame is written as it is given: its
// image's bounds are its rectangle on the canvas, which must be inside the
// canvas and start at even coordinates, and its Blend and Dispose methods
// and its Duration are written as they are, the Duration rounded to the
// nearest millisecond. a.Background is written as the Background Color,
// and a.LoopCount as the Loop Count, 0 meaning without end. EncodeAll
// makes no choice of its own: it neither compares frames with each other,
// nor reduces them to the rectangle that changes, nor chooses their
// blending, disposal or format.
//
// The animation is checked before anything is written. A nil animation,
// one without frames, a frame with a nil image, a frame outside the canvas
// or at an odd offset, a canvas outside 1x1 to 16383x16383, a negative
// duration or one of more than 16777215 milliseconds, a loop count outside
// 0 to 65535, and an undefined blending or disposal method all return a
// FormatError, as does an animation whose file would exceed the 4 GiB
// that RIFF can hold, which is known once every frame is encoded and still
// before anything is written. An error from w is returned as is.
//
// The file is in the extended format, Section 2.7: a 'VP8X' chunk with the
// Animation flag, and the Alpha flag when any frame has alpha, an 'ANIM'
// chunk and one 'ANMF' chunk per frame, in order. Each frame's image data
// is the same as Encode writes for the frame's image: a lossy bitstream,
// preceded by an 'ALPH' chunk when the frame has alpha, or a lossless one.
// DecodeAll returns the frames' rectangles, durations and methods as they
// were given, for an animation within the limits on frames and pixels
// that DecodeAll documents.
//
// Every frame is encoded before the file is written, so EncodeAll holds
// the whole file in memory.
func EncodeAll(w io.Writer, a *Animation, o *Options) error {
	if err := a.check(); err != nil {
		return err
	}
	quality, lossless := o.settings()

	// RFC 9649, Section 2.7.1.1, Figure 8: the Background Color in
	// [Blue, Green, Red, Alpha] byte order, then the Loop Count.
	bg := a.Background
	anim := binary.LittleEndian.AppendUint16([]byte{bg.B, bg.G, bg.R, bg.A}, uint16(a.LoopCount))

	// Section 2.7: 'VP8X', then 'ANIM', then the 'ANMF' chunks. The
	// 'VP8X' flags are set once every frame is known.
	vp8x := make([]byte, vp8xPayloadSize)
	vp8x[0] = vp8xAnimationFlag
	putUint24(vp8x[4:], uint32(a.Config.Width-1))
	putUint24(vp8x[7:], uint32(a.Config.Height-1))
	chunks := make([]riff.Chunk, 0, 2+len(a.Frames))
	chunks = append(chunks,
		riff.Chunk{ID: fourCCVP8X, Data: [][]byte{vp8x}},
		riff.Chunk{ID: fourCCANIM, Data: [][]byte{anim}},
	)
	for i := range a.Frames {
		f := &a.Frames[i]
		s, err := encodeImage(f.Image, quality, lossless)
		if err != nil {
			return err
		}
		if err := s.validate(); err != nil {
			return err
		}
		if s.hasAlpha() {
			// Section 2.7: the Alpha flag is set if any of the frames
			// contains transparency information.
			vp8x[0] |= vp8xAlphaFlag
		}
		chunks = append(chunks, riff.Nest(fourCCANMF, f.header(), s.appendChunks(nil)))
	}

	// Section 2.4 limits the RIFF File Size to 2^32 - 10 bytes.
	if size := riff.FormSize(chunks); size > maxRIFFSize {
		return FormatError(fmt.Sprintf("file size %d exceeds the RIFF limit of %d bytes", size, uint64(maxRIFFSize)))
	}
	return riff.WriteForm(w, fourCCWEBP, chunks)
}

// check checks a against what EncodeAll can write, RFC 9649, Section
// 2.7.1.1, and the package's limits.
func (a *Animation) check() error {
	if a == nil {
		return FormatError("nil animation")
	}
	w, h := a.Config.Width, a.Config.Height
	if w < 1 || h < 1 || w > maxDimension || h > maxDimension {
		return FormatError(fmt.Sprintf("canvas size %dx%d is outside 1x1 to %dx%d", w, h, maxDimension, maxDimension))
	}
	if a.LoopCount < 0 || a.LoopCount > maxLoopCount {
		return FormatError(fmt.Sprintf("loop count %d is outside 0 to %d", a.LoopCount, maxLoopCount))
	}
	if len(a.Frames) == 0 {
		// Section 2.7.2 requires at least one 'ANMF' chunk.
		return FormatError("animation without frames")
	}
	canvas := image.Rect(0, 0, w, h)
	for i := range a.Frames {
		f := &a.Frames[i]
		if f.Image == nil {
			return FormatError(fmt.Sprintf("frame %d has a nil image", i))
		}
		b := f.Image.Bounds()
		// Section 2.7.2: the frame MUST be inside the canvas.
		if b.Empty() || !b.In(canvas) {
			return FormatError(fmt.Sprintf("frame %d at %v is outside the %dx%d canvas", i, b, w, h))
		}
		// Section 2.7.1.1: Frame X and Frame Y store half the offset.
		if b.Min.X%2 != 0 || b.Min.Y%2 != 0 {
			return FormatError(fmt.Sprintf("frame %d at %v starts at odd coordinates", i, b))
		}
		if f.Duration < 0 || f.milliseconds() > maxFrameDuration {
			return FormatError(fmt.Sprintf("frame %d duration %v is outside 0 to %d ms", i, f.Duration, maxFrameDuration))
		}
		if f.Blend > BlendOverwrite {
			return FormatError(fmt.Sprintf("frame %d blending method %d is undefined", i, f.Blend))
		}
		if f.Dispose > DisposalBackground {
			return FormatError(fmt.Sprintf("frame %d disposal method %d is undefined", i, f.Dispose))
		}
	}
	return nil
}

// milliseconds returns f's Duration rounded to the nearest millisecond,
// halves away from zero.
func (f *Frame) milliseconds() int64 {
	return int64(f.Duration.Round(time.Millisecond) / time.Millisecond)
}

// header returns the fields of f's 'ANMF' chunk before its Frame Data, RFC
// 9649, Section 2.7.1.1, Figure 9. f has been checked.
func (f *Frame) header() []byte {
	b := f.Image.Bounds()
	h := make([]byte, anmfHeaderSize)
	putUint24(h[0:], uint32(b.Min.X/2))
	putUint24(h[3:], uint32(b.Min.Y/2))
	putUint24(h[6:], uint32(b.Dx()-1))
	putUint24(h[9:], uint32(b.Dy()-1))
	putUint24(h[12:], uint32(f.milliseconds()))
	// The 6 reserved bits MUST be 0.
	if f.Blend == BlendOverwrite {
		h[15] |= anmfBlendBit
	}
	if f.Dispose == DisposalBackground {
		h[15] |= anmfDisposeBit
	}
	return h
}

// alphaData is the content of an 'ALPH' chunk, RFC 9649, Section 2.7.1.2.
type alphaData struct {
	preprocessing uint8 // P: 0 or 1.
	filtering     uint8 // F: one of the alphaFilter constants.
	compression   uint8 // C: one of the alphaCompression constants.
	// bitstream follows the header byte. With alphaCompressionNone it is
	// width × height raw alpha values in scan order; with
	// alphaCompressionLossless it is a headerless VP8L image-stream.
	bitstream []byte
}

// stillImage describes a still WebP file to be written by writeContainer,
// or the image data of an animation frame that EncodeAll writes. Metadata
// chunks are outside the package's scope and are never written.
type stillImage struct {
	width, height int
	// lossless selects a 'VP8L' bitstream chunk; otherwise it is 'VP8 '.
	lossless bool
	// bitstream is the VP8 frame (RFC 6386) or VP8L stream (RFC 9649,
	// Section 3), including its own header.
	bitstream []byte
	// alpha, when non-nil, is written as an 'ALPH' chunk. It is valid only
	// with a lossy bitstream, since VP8L carries its own alpha.
	alpha *alphaData
}

// errContainer is wrapped by every validation error writeContainer returns,
// so that callers and tests can tell them apart from errors of the writer.
var errContainer = errors.New("webp: invalid container")

func containerError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errContainer}, args...)...)
}

// writeContainer writes m to w as a RIFF/WEBP file. It chooses the layout
// RFC 9649 recommends for m:
//
//   - the simple lossy format, RIFF + 'VP8 ' (Section 2.5), for an opaque
//     lossy image;
//   - the simple lossless format, RIFF + 'VP8L' (Section 2.6), for a
//     lossless image, with or without alpha;
//   - the extended format, RIFF + 'VP8X' + 'ALPH' + 'VP8 ' (Sections 2.7
//     and 2.7.3, Figure 15), for a lossy image with alpha.
//
// m is validated before anything is written, so a validation error leaves w
// untouched. An error from w is returned as is.
func writeContainer(w io.Writer, m *stillImage) error {
	if err := m.validate(); err != nil {
		return err
	}

	var chunks []riff.Chunk
	if m.alpha != nil {
		// RFC 9649, Section 2.7, Figure 7. Only the Alpha flag is set: the
		// writer emits no ICC profile, metadata or animation, and the
		// reserved bits MUST be 0.
		vp8x := make([]byte, vp8xPayloadSize)
		vp8x[0] = vp8xAlphaFlag
		putUint24(vp8x[4:], uint32(m.width-1))
		putUint24(vp8x[7:], uint32(m.height-1))
		chunks = append(chunks, riff.Chunk{ID: fourCCVP8X, Data: [][]byte{vp8x}})
	}
	chunks = m.appendChunks(chunks)

	// RFC 9649, Section 2.4 limits the RIFF File Size to 2^32 - 10 bytes,
	// below what the 32-bit field itself can hold.
	if size := riff.FormSize(chunks); size > maxRIFFSize {
		return containerError("file size %d exceeds the RIFF limit of %d bytes", size, uint64(maxRIFFSize))
	}
	return riff.WriteForm(w, fourCCWEBP, chunks)
}

// appendChunks appends to chunks the chunks of m's image data: an 'ALPH'
// chunk when m has one, and the bitstream chunk, in the order that RFC
// 9649, Section 2.7.1.1, gives for the Frame Data of an animation frame and
// Section 2.7.3 for a still image.
func (m *stillImage) appendChunks(chunks []riff.Chunk) []riff.Chunk {
	if a := m.alpha; a != nil {
		// RFC 9649, Section 2.7.1.2, Figure 10: Rsv (2 bits, 0), P, F and
		// C (2 bits each) from the most significant bit down.
		header := a.preprocessing<<4 | a.filtering<<2 | a.compression
		chunks = append(chunks, riff.Chunk{ID: fourCCALPH, Data: [][]byte{{header}, a.bitstream}})
	}
	id := fourCCVP8
	if m.lossless {
		id = fourCCVP8L
	}
	return append(chunks, riff.Chunk{ID: id, Data: [][]byte{m.bitstream}})
}

// hasAlpha reports whether m, which has been validated, contains
// transparency information, as the Alpha flag of a 'VP8X' chunk records it,
// RFC 9649, Section 2.7: an 'ALPH' chunk, or a VP8L bitstream whose
// alpha_is_used bit is set (Section 3.4). The VP8L encoder sets that bit
// exactly when some alpha is below 255.
func (m *stillImage) hasAlpha() bool {
	if !m.lossless {
		return m.alpha != nil
	}
	return binary.LittleEndian.Uint32(m.bitstream[1:])>>28&1 != 0
}

// validate checks m against RFC 9649 and the package's limits.
func (m *stillImage) validate() error {
	if m.width < 1 || m.width > maxDimension || m.height < 1 || m.height > maxDimension {
		return containerError("image size %dx%d is outside 1x1 to %dx%d", m.width, m.height, maxDimension, maxDimension)
	}
	if m.lossless {
		if m.alpha != nil {
			// RFC 9649, Section 2.7.1.2: a frame containing a 'VP8L' chunk
			// SHOULD NOT contain an 'ALPH' chunk.
			return containerError("an ALPH chunk cannot accompany a VP8L bitstream")
		}
		if err := checkVP8LHeader(m.bitstream, m.width, m.height); err != nil {
			return err
		}
	} else if err := checkVP8Header(m.bitstream, m.width, m.height); err != nil {
		return err
	}
	if m.alpha != nil {
		if err := m.alpha.validate(m.width, m.height); err != nil {
			return err
		}
	}
	return nil
}

// validate checks a against RFC 9649, Section 2.7.1.2.
func (a *alphaData) validate(width, height int) error {
	if a.preprocessing > alphaPreprocessingLevelReduction {
		return containerError("ALPH preprocessing %d is undefined", a.preprocessing)
	}
	if a.filtering > alphaFilterGradient {
		return containerError("ALPH filtering method %d is undefined", a.filtering)
	}
	switch a.compression {
	case alphaCompressionNone:
		// Raw data is exactly width × height bytes. Both are at most
		// maxDimension, so the product fits in an int even on 32-bit
		// platforms.
		if len(a.bitstream) != width*height {
			return containerError("raw ALPH data is %d bytes, want %d for %dx%d", len(a.bitstream), width*height, width, height)
		}
	case alphaCompressionLossless:
		if len(a.bitstream) == 0 {
			return containerError("lossless ALPH bitstream is empty")
		}
	default:
		return containerError("ALPH compression method %d is undefined", a.compression)
	}
	return nil
}

// checkVP8Header checks that b starts with a VP8 key frame header whose
// dimensions are width × height, RFC 6386, Section 9.1. The canvas of a
// simple lossy file is taken from this header (RFC 9649, Section 2.5), and
// the VP8X canvas must agree with it.
func checkVP8Header(b []byte, width, height int) error {
	if len(b) < vp8HeaderSize {
		return containerError("VP8 bitstream is %d bytes, shorter than its %d-byte header", len(b), vp8HeaderSize)
	}
	c, err := vp8.DecodeConfig(b)
	if err != nil {
		return containerError("%v", err)
	}
	if c.Width != width || c.Height != height {
		return containerError("VP8 bitstream is %dx%d, want %dx%d", c.Width, c.Height, width, height)
	}
	return nil
}

// checkVP8LHeader checks that b starts with a VP8L header whose dimensions
// are width × height, RFC 9649, Section 3.4.
func checkVP8LHeader(b []byte, width, height int) error {
	if len(b) < vp8lHeaderSize {
		return containerError("VP8L bitstream is %d bytes, shorter than its %d-byte header", len(b), vp8lHeaderSize)
	}
	c, err := vp8l.DecodeConfig(b)
	if err != nil {
		return containerError("%v", err)
	}
	if c.Width != width || c.Height != height {
		return containerError("VP8L bitstream is %dx%d, want %dx%d", c.Width, c.Height, width, height)
	}
	return nil
}

// putUint24 stores v as a little-endian uint24, RFC 9649, Section 2.2.
func putUint24(b []byte, v uint32) {
	b[0] = byte(v)
	b[1] = byte(v >> 8)
	b[2] = byte(v >> 16)
}
