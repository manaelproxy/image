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
	"image"
	"image/color"
	"io"
	"strconv"
	"time"
)

// FormatError reports that the input is not a valid PNG or APNG
// datastream.
type FormatError string

func (e FormatError) Error() string { return "apng: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid datastream that uses
// a feature outside the package's scope, or that exceeds its limits.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "apng: unsupported feature: " + string(e) }

// BlendMethod says how a frame is drawn onto the output buffer, as the
// blend_op field of its fcTL chunk codes it, PNG Third Edition, Section
// 11.3.6.2.
type BlendMethod uint8

const (
	// BlendSource replaces the pixels of the frame's region, alpha
	// included, APNG_BLEND_OP_SOURCE.
	BlendSource BlendMethod = 0
	// BlendOver composites the frame onto the output buffer by its alpha,
	// APNG_BLEND_OP_OVER.
	BlendOver BlendMethod = 1
)

// DisposalMethod says what happens to a frame's region of the output
// buffer once the frame has been displayed, as the dispose_op field of its
// fcTL chunk codes it, Section 11.3.6.2.
type DisposalMethod uint8

const (
	// DisposalNone leaves the output buffer as it is,
	// APNG_DISPOSE_OP_NONE.
	DisposalNone DisposalMethod = 0
	// DisposalBackground clears the frame's region to transparent black,
	// APNG_DISPOSE_OP_BACKGROUND.
	DisposalBackground DisposalMethod = 1
	// DisposalPrevious reverts the frame's region to what it was before
	// the frame was drawn, APNG_DISPOSE_OP_PREVIOUS.
	DisposalPrevious DisposalMethod = 2
)

// Animation is an animated PNG image, with its default image and its
// frames as they are coded, as image/gif's GIF holds them. DecodeAll
// returns one.
type Animation struct {
	// Config is the size of the output buffer, the width and height of
	// the IHDR chunk, with the colour model of the canvases that Canvases
	// assembles: color.NRGBA64Model for a bit depth of 16 and
	// color.NRGBAModel otherwise.
	Config image.Config
	// LoopCount is the num_plays field of the acTL chunk: the number of
	// times the animation is played, 0 meaning without end. It is 1 for a
	// PNG datastream without an acTL chunk.
	LoopCount int
	// Default is the default image, from the IDAT chunks: the static image
	// that a decoder without APNG support displays, as image/png's Decode
	// returns it.
	Default image.Image
	// DefaultIsFrame reports whether Default is also the first frame, the
	// same image as Frames[0].Image. It is when an fcTL chunk comes before
	// the IDAT chunks, Section 4.9.1, and for a datastream without an acTL
	// chunk; otherwise the default image is not part of the animation.
	DefaultIsFrame bool
	// Frames are the frames in display order.
	Frames []Frame
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as image/png's Decode returns an image of the
	// IHDR chunk's colour type and bit depth: an *image.Gray,
	// *image.Gray16, *image.NRGBA, *image.NRGBA64, *image.RGBA,
	// *image.RGBA64 or *image.Paletted. Its bounds are the frame's region
	// of the output buffer, the width, height, x_offset and y_offset of
	// its fcTL chunk.
	Image image.Image
	// DelayNum and DelayDen are the delay_num and delay_den fields of the
	// fcTL chunk, the fraction of a second for which the frame is
	// displayed, as they are coded. Duration interprets them.
	DelayNum, DelayDen uint16
	// Blend is how the frame is drawn onto the output buffer.
	Blend BlendMethod
	// Dispose is what happens to the frame's region afterwards, as it is
	// coded. Canvases treats DisposalPrevious on the first frame as
	// DisposalBackground, as Section 11.3.6.2 says.
	Dispose DisposalMethod
}

// Duration returns how long the frame is displayed: DelayNum / DelayDen
// seconds, or DelayNum hundredths of a second when DelayDen is 0, as
// Section 11.3.6.2 says, rounded to the nearest nanosecond. A delay of 0
// asks for the next frame as quickly as possible; it is returned as 0, and
// a viewer may impose a lower bound.
func (f *Frame) Duration() time.Duration {
	den := uint64(f.DelayDen)
	if den == 0 {
		den = 100
	}
	return time.Duration((uint64(f.DelayNum)*uint64(time.Second) + den/2) / den)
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
// that image/png returns, and are read past.
//
// The default image may be at most 2^28 pixels, and the images that
// DecodeAll decodes, the default image and the frames from fdAT chunks,
// may hold at most 2^28 pixels together; there may be at most 65536
// frames. A larger datastream returns an UnsupportedError before anything
// is decoded. Memory use is thus bounded by the size of the input and of
// the images. DecodeAllConfig reports the number and the pixels of the
// frames, so that a caller can check them against a smaller budget first.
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
	a := &Animation{Config: s.config(), LoopCount: 1}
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

// AnimationConfig is what the chunks of a PNG datastream say about the
// Animation that DecodeAll returns for it. DecodeAllConfig returns one.
type AnimationConfig struct {
	// Config is the output buffer, as Animation.Config holds it.
	// Canvases assembles the frames into one image of this size.
	Config image.Config
	// Frames is the number of frames, at most 65536, and 1 for a
	// datastream without an acTL chunk.
	Frames int
	// FramePixels is the number of pixels of the images that DecodeAll
	// decodes: the default image, and each frame that does not share it,
	// at most 2^28 together. DecodeAll holds each in up to 8 bytes per
	// pixel.
	FramePixels int
}

// DecodeAllConfig returns the output buffer, the number of frames and the
// number of pixels of the images of a PNG datastream without decoding any
// of them, so that a caller can check them against its budget before
// calling DecodeAll, as png.DecodeConfig lets it before png.Decode. It
// reads r to the end of the IEND chunk and checks every chunk as DecodeAll
// does, returning the same errors for them, including the UnsupportedError
// for a datastream beyond DecodeAll's limits, but keeps none of the image
// data: it reads as many bytes as DecodeAll and allocates a fixed amount,
// whatever the input. It does not decompress the image data, whose errors
// only DecodeAll finds.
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
