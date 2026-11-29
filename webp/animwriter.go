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
	"io"
	"time"

	"manael.org/x/image/internal/riff"
)

const (
	// maxFrameDuration is the largest Frame Duration of an 'ANMF' chunk,
	// a 24-bit count of milliseconds, RFC 9649, Section 2.7.1.1.
	maxFrameDuration = 1<<24 - 1
	// maxLoopCount is the largest Loop Count of an 'ANIM' chunk, a
	// uint16, Section 2.7.1.1.
	maxLoopCount = 1<<16 - 1
)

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
