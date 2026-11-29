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
	"io"

	"manael.org/x/image/internal/alph"
	"manael.org/x/image/internal/riff"
	"manael.org/x/image/internal/vp8"
	"manael.org/x/image/internal/vp8l"
)

// FourCCs of the form type and the chunks the writer emits, RFC 9649,
// Sections 2.4 to 2.7. The fourth character of 'VP8 ' is an ASCII space.
var (
	fourCCWEBP = riff.FourCC{'W', 'E', 'B', 'P'}
	fourCCVP8  = riff.FourCC{'V', 'P', '8', ' '}
	fourCCVP8L = riff.FourCC{'V', 'P', '8', 'L'}
	fourCCVP8X = riff.FourCC{'V', 'P', '8', 'X'}
	fourCCALPH = riff.FourCC{'A', 'L', 'P', 'H'}
)

const (
	// maxDimension is the largest width or height the package writes. VP8
	// stores each in 14 bits (RFC 6386, Section 9.1), and the README sets
	// the same limit for VP8L, whose 14-bit fields store the size minus
	// one (RFC 9649, Section 3.4).
	maxDimension = 1<<14 - 1

	// maxRIFFSize is the largest value of the RIFF header's File Size
	// field, RFC 9649, Section 2.4.
	maxRIFFSize = 1<<32 - 10

	vp8xPayloadSize = 10 // RFC 9649, Section 2.7, Figure 7.

	// vp8lSignature is the first byte of a VP8L bitstream, RFC 9649,
	// Section 3.4.
	vp8lSignature = 0x2f

	// vp8xAlphaFlag is the Alpha (L) bit of the VP8X flags byte. Bits are
	// numbered MSB 0 (RFC 9649, Section 2.2), so the 'L' at bit 3 of
	// Figure 7 is 0x10.
	vp8xAlphaFlag = 0x10
)

// Alpha filtering methods, RFC 9649, Section 2.7.1.2.
const (
	alphaFilterNone       = alph.FilterNone
	alphaFilterHorizontal = alph.FilterHorizontal
	alphaFilterVertical   = alph.FilterVertical
	alphaFilterGradient   = alph.FilterGradient
)

// Alpha compression methods, RFC 9649, Section 2.7.1.2.
const (
	alphaCompressionNone     = alph.CompressionNone
	alphaCompressionLossless = alph.CompressionLossless
)

// Alpha preprocessing values, RFC 9649, Section 2.7.1.2.
const (
	alphaPreprocessingNone           = alph.PreprocessingNone
	alphaPreprocessingLevelReduction = alph.PreprocessingLevelReduction
)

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
