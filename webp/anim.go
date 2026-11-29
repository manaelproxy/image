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
	"fmt"
	"image"
	"image/color"
	"io"
	"time"

	"manael.org/x/image/internal/riff"
)

var (
	fourCCANIM = riff.FourCC{'A', 'N', 'I', 'M'}
	fourCCANMF = riff.FourCC{'A', 'N', 'M', 'F'}
)

const (
	// animPayloadSize covers the Background Color and Loop Count of an
	// 'ANIM' chunk, RFC 9649, Section 2.7.1.1, Figure 8.
	animPayloadSize = 6
	// anmfHeaderSize covers the fields of an 'ANMF' chunk before its
	// Frame Data: Frame X, Frame Y, Frame Width Minus One, Frame Height
	// Minus One and Frame Duration, 24 bits each, and the byte that holds
	// the B and D bits, Section 2.7.1.1, Figure 9.
	anmfHeaderSize = 16

	// The B and D bits are the two least significant bits of the last
	// byte of the 'ANMF' header, Figure 9.
	anmfBlendBit   = 0x02
	anmfDisposeBit = 0x01

	// maxFrames is the most frames DecodeAll returns.
	maxFrames = 1 << 16
	// maxAnimationPixels is the most pixels that the frames DecodeAll
	// returns may hold together: as many as the largest still image.
	maxAnimationPixels = maxDimension * maxDimension
)

// BlendMethod says how a frame is drawn onto the canvas, as the Blending
// method (B) bit of its 'ANMF' chunk codes it, RFC 9649, Section 2.7.1.1.
type BlendMethod uint8

const (
	// BlendAlpha alpha-blends the frame onto the canvas, B = 0.
	BlendAlpha BlendMethod = 0
	// BlendOverwrite replaces the pixels of the frame's rectangle, alpha
	// included, B = 1.
	BlendOverwrite BlendMethod = 1
)

// DisposalMethod says what happens to a frame's rectangle once the frame
// has been displayed, as the Disposal method (D) bit of its 'ANMF' chunk
// codes it, RFC 9649, Section 2.7.1.1.
type DisposalMethod uint8

const (
	// DisposalNone leaves the canvas as it is, D = 0.
	DisposalNone DisposalMethod = 0
	// DisposalBackground clears the frame's rectangle to the background
	// colour before the next frame is drawn, D = 1.
	DisposalBackground DisposalMethod = 1
)

// Animation is an animated WebP image, with its frames as they are coded,
// as image/gif's GIF holds them. DecodeAll returns one, and EncodeAll
// writes one.
type Animation struct {
	// Config is the size of the canvas, from the 'VP8X' chunk, with
	// color.NRGBAModel, the colour model of the canvas that Canvases
	// assembles. EncodeAll ignores the colour model.
	Config image.Config
	// Background is the Background Color of the 'ANIM' chunk. RFC 9649
	// makes it a hint that a viewer need not use, and Canvases does not.
	Background color.NRGBA
	// LoopCount is the number of times the animation is played, 0 meaning
	// without end. It is 1 for a still file.
	LoopCount int
	// Frames are the frames in display order.
	Frames []Frame
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as it is coded: an *image.YCbCr, *image.NYCbCrA
	// or *image.NRGBA as Decode returns them, or any image for
	// EncodeAll. Its bounds are the frame's rectangle on the canvas,
	// which starts at even coordinates.
	Image image.Image
	// Duration is how long the canvas is displayed with this frame, in
	// whole milliseconds, to which EncodeAll rounds it. RFC 9649 leaves
	// the meaning of 0 to the application, so it is returned and written
	// as it is.
	Duration time.Duration
	// Blend is how the frame is drawn onto the canvas.
	Blend BlendMethod
	// Dispose is what happens to the frame's rectangle afterwards.
	Dispose DisposalMethod
}

// DecodeAll reads a WebP file from r and returns its frames. An animated
// file, RFC 9649, Section 2.7.1.1, returns each frame as it is coded, as
// image/gif's DecodeAll does: Canvases assembles them into what a viewer
// displays. A still file returns one frame that covers the canvas, with a
// Duration of 0 and BlendOverwrite, played once.
//
// For an animated file, DecodeAll reads r to the end of the RIFF file and
// checks every chunk and every frame header before it decodes any frame,
// each frame as Decode would decode it as a still image. The frames may
// hold at most as many pixels together as the largest still image,
// 16383x16383, and there may be at most 65536 of them; a larger animation
// returns an UnsupportedError before anything is decoded. Memory use is
// thus bounded by the size of the input and of the frames, and does not
// depend on the canvas size. A still file is read as Decode reads it.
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
	h, err := scanFile(r, &p, &as)
	if err != nil {
		return nil, err
	}
	a := &Animation{Config: image.Config{ColorModel: color.NRGBAModel, Width: h.width, Height: h.height}}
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

// AnimationConfig is what the headers of a WebP file say about the
// Animation that DecodeAll returns for it. DecodeAllConfig returns one.
type AnimationConfig struct {
	// Config is the canvas, as Animation.Config holds it: the 'VP8X'
	// canvas size, or the size of a still image, with color.NRGBAModel.
	// Canvases assembles the frames into one image of this size.
	Config image.Config
	// Frames is the number of frames, at most 65536, and 1 for a still
	// file.
	Frames int
	// FramePixels is the number of pixels of all the frames together,
	// the sum of each frame's width times its height, at most
	// 16383x16383. DecodeAll holds each frame in up to 4 bytes per
	// pixel.
	FramePixels int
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
// it.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	var as animationScan
	h, err := scanFile(r, nil, &as)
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

// animation reads the chunks of an animated file after its 'VP8X' chunk,
// RFC 9649, Sections 2.7 and 2.7.1.1, to the end of the RIFF payload. h
// holds the canvas size. 'ANIM' must come before the frames, and the
// image data consists of 'ANMF' chunks only; other chunks, such as
// 'ICCP', metadata and unknown chunks, are skipped.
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
			if err := s.skip(n, 0); err != nil {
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
