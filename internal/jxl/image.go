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

package jxl

import (
	"fmt"
	"math"
)

// An Image is the image that a codestream decodes to, on the canvas of
// the size of the image, before the orientation of the image metadata is
// applied.
type Image struct {
	Width, Height int
	// Channels holds the colour channels, one for a greyscale image and
	// three for RGB, and then each extra channel, in the order of the
	// image metadata, each of Width × Height samples.
	Channels []Samples
}

// Samples are the samples of a channel of an Image, row by row. A channel
// of integers of at most 16 bits has its samples in Int, from 0 to
// 2^bits − 1, and Float is nil. Any other channel has them in Float, and
// Int is nil: integers of more bits divided by 2^bits − 1, and
// floating-point samples converted to binary32 (Sneyers et al. 2025,
// Section 4.1.4).
type Samples struct {
	Int   []uint16
	Float []float32
}

// stillFrame returns the frame of the still image of codestream, which
// must be the only one besides the preview frame and LF frames, and the
// LF frames before it, in order, as a FrameScan checks them.
func stillFrame(codestream []byte, h *Headers, level int) (*Frame, []*Frame, error) {
	s := NewFrameScan(h)
	for offset := h.Len; ; {
		fr, err := ParseFrame(codestream, offset, h, level)
		if err != nil {
			return nil, nil, err
		}
		done, err := s.Next(fr)
		if err != nil {
			return nil, nil, err
		}
		if done {
			return fr, s.lfFrames, nil
		}
		offset = fr.End
	}
}

// A FrameScan checks the frames of a codestream one after another, from
// their headers alone, as Decode reads them before it decodes any, and
// counts the pixels that decoding them takes, so that a reader that
// skips the sections of each frame, without keeping them, returns the
// errors that Decode returns for the frame headers and reports what
// decoding the frames would cost.
//
// A second LF frame of a level, which only the frames after it could
// use, and a frame wider or taller than the image are unsupported, where
// libjxl's decoder decodes any number of LF frames and frames up to the
// limits of the level. cjxl writes neither in a still image, and both
// keep what Decode does in proportion to the size of the image, which
// DecodeConfig reports: a few bytes can code an LF frame, each of which
// is decoded, and a frame cropped from the canvas can be larger than
// the canvas, up to the limits of the level.
type FrameScan struct {
	h *Headers
	// lfFrames are the LF frames read so far, in order, and lfLevels
	// reports, for each level from 1 to 4, whether one of them is of it.
	lfFrames []*Frame
	lfLevels [4]bool
	pixels   uint64
}

// NewFrameScan returns a FrameScan of the frames of an image with
// headers h.
func NewFrameScan(h *Headers) *FrameScan { return &FrameScan{h: h} }

// Next checks fr, the next frame of the codestream, which ParseFrame or
// ParseFrameHeader read, and reports whether it is the last frame that
// Decode reads, the frame of the image. It returns the UnsupportedError
// that Decode returns for a frame that it does not decode, such as a
// second displayed frame, and a FormatError for a frame that uses an LF
// frame that no frame before it coded.
func (s *FrameScan) Next(fr *Frame) (done bool, err error) {
	if fr.Preview {
		return false, nil
	}
	f := &fr.Header
	if f.Flags&FlagUseLFFrame != 0 && (f.LFLevel >= uint32(len(s.lfLevels)) || !s.lfLevels[f.LFLevel]) {
		return false, FormatError(fmt.Sprintf("frame uses an LF frame of level %d that no frame coded", f.LFLevel+1))
	}
	if err := checkRendered(fr); err != nil {
		return false, err
	}
	if f.Type == LFFrame {
		// readFrameHeader reads a level from 1 to 4.
		if s.lfLevels[f.LFLevel-1] {
			return false, UnsupportedError(fmt.Sprintf("more than one LF frame of level %d", f.LFLevel))
		}
		s.lfLevels[f.LFLevel-1] = true
		s.lfFrames = append(s.lfFrames, fr)
		return false, nil
	}
	if !f.IsLast {
		return false, UnsupportedError("image of several frames")
	}
	d := &fr.Dimensions
	if d.UpsampledWidth > s.h.Size.Width || d.UpsampledHeight > s.h.Size.Height {
		return false, UnsupportedError(fmt.Sprintf("frame of %d×%d larger than the image of %d×%d", d.UpsampledWidth, d.UpsampledHeight, s.h.Size.Width, s.h.Size.Height))
	}
	// A frame is decoded at its upsampled size and composited onto a
	// canvas of the size of the image, so it takes the larger of the two.
	s.pixels += max(uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight), uint64(s.h.Size.Width)*uint64(s.h.Size.Height))
	return true, nil
}

// FramePixels returns the pixels of the frames that Next has checked,
// all of them together, but the preview frame and LF frames: for each,
// the larger of its upsampled size and the size of the image.
func (s *FrameScan) FramePixels() uint64 { return s.pixels }

// checkRendered returns an UnsupportedError for a frame that is decoded
// with a stage that the package does not apply.
func checkRendered(fr *Frame) error {
	f := &fr.Header
	switch {
	case f.Encoding == Modular && f.ColorTransform == ColorTransformYCbCr:
		return UnsupportedError("YCbCr in a Modular frame")
	case f.Upsampling != 1:
		return UnsupportedError("upsampling of the colour channels")
	}
	return nil
}

// needsBlending reports whether frame f is blended onto the canvas,
// rather than replacing it: whether it is cropped or blends a channel
// by another mode than BlendReplace (NeedsBlending in libjxl's
// lib/jxl/blending.cc).
func needsBlending(f *FrameHeader) bool {
	if !f.Type.displayed() {
		return false
	}
	if f.CustomSizeOrOrigin || f.Blending.Mode != BlendReplace {
		return true
	}
	for _, b := range f.ExtraChannelBlending {
		if b.Mode != BlendReplace {
			return true
		}
	}
	return false
}

// A renderer turns the channels of a frame into the samples of the image.
type renderer struct {
	h        *Headers
	f        *FrameHeader
	chans    []Channel
	numColor int
	// width and height are the size of the frame.
	width, height int
	// filtered holds the colour channels in floating point once the
	// restoration filters have applied to them, or is nil when the frame
	// has none.
	filtered []Plane
}

// render returns the image that the channels chans of frame fr decode to.
// If color is not nil, it holds the colour channels in floating point,
// filtered and in the colour space of the image, and the colour channels
// of chans are not used; otherwise those of chans are filtered, if the
// frame has restoration filters, or used as they are.
func render(h *Headers, fr *Frame, chans []Channel, color []Plane) (*Image, error) {
	m := &h.Metadata
	r := &renderer{
		h: h, f: &fr.Header, chans: chans,
		numColor: len(chans) - len(m.ExtraChannels),
		width:    int(fr.Dimensions.UpsampledWidth),
		height:   int(fr.Dimensions.UpsampledHeight),
	}
	img := &Image{Width: int(h.Size.Width), Height: int(h.Size.Height), Channels: make([]Samples, len(chans))}
	blend := needsBlending(r.f)
	// A frame that replaces the canvas has its size.
	if !blend && (r.width != img.Width || r.height != img.Height) {
		return nil, FormatError(fmt.Sprintf("frame of %d×%d replaces an image of %d×%d", r.width, r.height, img.Width, img.Height))
	}
	if color != nil {
		r.filtered = color
	} else {
		r.filter()
	}
	if blend {
		r.blend(img)
		return img, nil
	}
	for c := range chans {
		bd := r.bitDepth(c)
		if c < len(r.filtered) {
			img.Channels[c] = fromFloat(r.filtered[c].Pix, bd)
			r.filtered[c].Pix = nil
		} else if r.upsampling(c) == 1 {
			img.Channels[c] = r.samples(c)
		} else {
			img.Channels[c] = fromFloat(r.plane(c, 0, 0, r.width, r.height), bd)
		}
		chans[c].Pix = nil
	}
	return img, nil
}

// filter applies the restoration filters of the frame, if it has any, to
// its colour channels, converted to floating point into r.filtered
// (Sneyers et al. 2025, Section 7.2), with the sigma of the frame header
// for every block of the edge-preserving filter (FrameDecoder::FinalizeDC
// in libjxl's lib/jxl/dec_frame.cc). The channel of a greyscale image is
// filtered as three equal ones, as libjxl's decoder copies it into each
// of R, G and B (ModularFrameDecoder::ModularImageToDecodedRect in
// lib/jxl/dec_modular.cc), and the first of them is kept. The integer
// channels are released.
func (r *renderer) filter() {
	f := &r.f.Filter
	if !f.Gaborish && f.EPFIterations == 0 {
		return
	}
	var ch [3]Plane
	for c := range ch {
		src := min(c, r.numColor-1)
		ch[c] = Plane{Width: r.width, Height: r.height, Pix: make([]float32, r.width*r.height)}
		r.toFloat(ch[c].Pix, r.chans[src].Pix, r.bitDepth(src))
	}
	for c := range r.numColor {
		r.chans[c].Pix = nil
	}
	var invSigma []float32
	blocksX := 0
	if f.EPFIterations > 0 {
		invSigma, blocksX = modularInvSigma(f, r.width, r.height)
	}
	restore(&ch, f, invSigma, blocksX)
	r.filtered = ch[:r.numColor]
}

// bitDepth returns the bit depth of channel c.
func (r *renderer) bitDepth(c int) BitDepth {
	if c < r.numColor {
		return r.h.Metadata.BitDepth
	}
	return r.h.Metadata.ExtraChannels[c-r.numColor].BitDepth
}

// upsampling returns the factor by which channel c is upsampled: 1 for a
// colour channel, which the package does not upsample.
func (r *renderer) upsampling(c int) int {
	if c < r.numColor {
		return 1
	}
	return int(r.f.ExtraChannelUpsampling[c-r.numColor])
}

// samples returns the samples of channel c, which is not upsampled.
func (r *renderer) samples(c int) Samples {
	bd := r.bitDepth(c)
	pix := r.chans[c].Pix
	if !bd.FloatingPoint && bd.BitsPerSample <= 16 {
		hi := int32(1)<<bd.BitsPerSample - 1
		s := make([]uint16, len(pix))
		for i, v := range pix {
			s[i] = uint16(min(max(v, 0), hi))
		}
		return Samples{Int: s}
	}
	f := make([]float32, len(pix))
	r.toFloat(f, pix, bd)
	return Samples{Float: f}
}

// toFloat converts the samples src of a channel of bit depth bd to the
// floating-point samples of libjxl's decoder, into dst
// (ModularFrameDecoder::ModularImageToDecodedRect in lib/jxl/dec_modular.cc).
// An integer is multiplied by 1 / (2^bits − 1): in float32, or, when the
// colour channels have 23 bits or more, in float64. A floating-point
// sample is converted to binary32.
func (r *renderer) toFloat(dst []float32, src []int32, bd BitDepth) {
	if bd.FloatingPoint {
		for i, v := range src {
			dst[i] = customFloat(uint32(v), bd.BitsPerSample, bd.ExponentBits)
		}
		return
	}
	factor := 1 / float64(uint64(1)<<bd.BitsPerSample-1)
	if r.h.Metadata.BitDepth.BitsPerSample >= 23 {
		for i, v := range src {
			dst[i] = float32(float64(v) * factor)
		}
		return
	}
	f := float32(factor)
	for i, v := range src {
		dst[i] = float32(float32(v) * f)
	}
}

// customFloat converts v, a floating-point number of bits bits with
// expBits bits of exponent, its sign bit the highest, to binary32 (Sneyers
// et al. 2025, Section 4.1.4; int_to_float in libjxl's
// lib/jxl/dec_modular.cc). A sample of 32 bits is binary32. A subnormal
// number of fewer than 8 bits of exponent is normalised; infinities and
// NaNs keep their mantissa. The bits above the sign bit, which a channel
// can decode to, are ignored, and any of them set makes the number
// negative, as in libjxl.
func customFloat(v, bits, expBits uint32) float32 {
	if bits == 32 {
		return math.Float32frombits(v)
	}
	signShift := bits - 1
	var sign uint32
	if v>>signShift != 0 {
		sign = 1 << 31
	}
	v &= 1<<signShift - 1
	if v == 0 {
		return math.Float32frombits(sign)
	}
	mantBits := bits - expBits - 1
	mantShift := 23 - mantBits
	exp := int32(v >> mantBits)
	mant := v & (1<<mantBits - 1)
	if exp == 1<<expBits-1 {
		return math.Float32frombits(sign | 0xff<<23 | mant<<mantShift)
	}
	mant <<= mantShift
	if exp == 0 && expBits < 8 {
		for mant&0x800000 == 0 {
			mant <<= 1
			exp--
		}
		exp++
		mant &= 0x7fffff
	}
	exp += 127 - (1<<(expBits-1) - 1)
	return math.Float32frombits(sign | uint32(exp)<<23 | mant)
}

// fromFloat returns the samples of a channel of bit depth bd from
// floating-point samples pix: these, or for integers of at most 16 bits,
// each multiplied by 2^bits − 1 in float32, clamped to the range and
// rounded to the nearest integer, half to even, as libjxl's
// WriteToOutputStage writes them into a buffer of 16-bit samples
// (MakeUnsigned in lib/jxl/render_pipeline/stage_write.cc). A NaN becomes
// 0.
func fromFloat(pix []float32, bd BitDepth) Samples {
	if bd.FloatingPoint || bd.BitsPerSample > 16 {
		return Samples{Float: pix}
	}
	hi := float32(uint32(1)<<bd.BitsPerSample - 1)
	s := make([]uint16, len(pix))
	for i, v := range pix {
		s[i] = toInt(v, hi)
	}
	return Samples{Int: s}
}

// toInt returns v multiplied by hi, clamped to [0, hi] and rounded to the
// nearest integer, half to even.
func toInt(v, hi float32) uint16 {
	v = float32(v * hi)
	if !(v > 0) {
		return 0
	}
	return uint16(math.RoundToEven(float64(min(v, hi))))
}

// plane returns the floating-point samples of channel c in the rectangle
// from x0, y0 to x1, y1 of the frame, upsampled if the channel is.
func (r *renderer) plane(c, x0, y0, x1, y1 int) []float32 {
	if c < len(r.filtered) {
		p := &r.filtered[c]
		dst := make([]float32, (x1-x0)*(y1-y0))
		for y := y0; y < y1; y++ {
			copy(dst[(y-y0)*(x1-x0):], p.Pix[y*p.Width+x0:y*p.Width+x1])
		}
		return dst
	}
	ch := &r.chans[c]
	bd := r.bitDepth(c)
	up := r.upsampling(c)
	if up == 1 {
		dst := make([]float32, (x1-x0)*(y1-y0))
		for y := y0; y < y1; y++ {
			r.toFloat(dst[(y-y0)*(x1-x0):(y-y0+1)*(x1-x0)], ch.Pix[y*ch.Width+x0:y*ch.Width+x1], bd)
		}
		return dst
	}
	// The upsampled channel, at the resolution at which it is coded, is
	// that of the frame divided by the factor and rounded up, which
	// DecodeModular checked, and its rectangle is that of the frame.
	src := make([]float32, len(ch.Pix))
	r.toFloat(src, ch.Pix, bd)
	shift := 0
	for 1<<shift < up {
		shift++
	}
	return upsample(src, ch.Width, ch.Height, shift, upsamplingKernels(shift, &r.h.Transform), x0, y0, x1, y1)
}
