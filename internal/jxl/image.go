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
	"slices"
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

// Samples are the samples of a channel of an Image, row by row. In an
// Image of Decode, a channel of integers of at most 16 bits has its
// samples in Int, from 0 to 2^bits − 1, and Float is nil. Any other
// channel, and every channel of an Image of DecodeFloat, has them in
// Float, and Int is nil: integers divided by 2^bits − 1, and
// floating-point samples converted to binary32 (Sneyers et al. 2025,
// Section 4.1.4).
type Samples struct {
	Int   []uint16
	Float []float32
}

// A plannedFrame is what Decode and DecodeFrames keep of a frame, but
// the preview frame, from reading the frame headers to decoding the
// frames, so that they hold a few bytes for each frame rather than its
// header and table of contents: where the frame starts and what it does
// with the reference slots.
type plannedFrame struct {
	offset int
	// xyb reports whether the frame is not an LF frame and is XYB.
	xyb bool
	// slot is the reference slot that the frame is kept in, or -1 if it
	// cannot be referenced, and blends the set of slots, a bit for each,
	// that it is blended onto.
	slot   int8
	blends uint8
	// patches reports whether the frame has patches, which may be drawn
	// from any slot that holds a frame kept before its colour transform,
	// as beforeCT reports the frame is.
	patches, beforeCT bool
	// keep reports whether a later frame is blended onto what the frame
	// leaves in its slot or may draw patches from it, and keepPreCT
	// whether one may draw patches from its colour channels before its
	// colour transform, which markReferenced sets.
	keep, keepPreCT bool
}

// newPlannedFrame returns the plannedFrame of a frame of header f that
// starts at offset. A blended frame is blended onto the slot of its
// colour channels and onto that of each extra channel.
func newPlannedFrame(offset int, f *FrameHeader) plannedFrame {
	s := plannedFrame{
		offset:  offset,
		xyb:     f.Type != LFFrame && f.ColorTransform == ColorTransformXYB,
		slot:    -1,
		patches: f.Flags&FlagPatches != 0,
	}
	if f.canBeReferenced() {
		s.slot = int8(f.SaveAsReference)
		s.beforeCT = f.SaveBeforeColorTransform
	}
	if needsBlending(f) {
		s.blends = 1 << f.Blending.Source
		for _, b := range f.ExtraChannelBlending {
			s.blends |= 1 << b.Source
		}
	}
	return s
}

// markReferenced sets keep for each of frames, the frames of a
// codestream in order, that a later frame is blended onto, or may draw
// patches from, before another frame replaces what it leaves in its
// slot, so that a frame is kept only when it may be used, and keepPreCT
// for each of them that a later frame may draw patches from. The slots
// that a frame draws patches from are known only once its LfGlobal is
// read, so a frame with patches may use each slot.
func markReferenced(frames []plannedFrame) {
	var used, patched uint8
	for i := len(frames) - 1; i >= 0; i-- {
		s := &frames[i]
		if s.slot >= 0 {
			bit := uint8(1) << s.slot
			s.keepPreCT = s.beforeCT && patched&bit != 0
			s.keep = used&bit != 0 || s.keepPreCT
			used &^= bit
			patched &^= bit
		}
		used |= s.blends
		if s.patches {
			patched = 1<<len(compositor{}.refs) - 1
		}
	}
}

// planFrames returns the frames of codestream, in order, as a FrameScan
// checks them: every frame but the preview frame, the LF frames among
// them, up to the last, with keep set by markReferenced. Unless anim is
// set, for DecodeFrames, it returns an UnsupportedError for an animation
// of more than one displayed frame, which Decode does not decode.
func planFrames(codestream []byte, h *Headers, level int, anim bool) ([]plannedFrame, error) {
	s := NewFrameScan(h)
	var frames []plannedFrame
	for offset := h.Len; ; {
		fr, err := ParseFrame(codestream, offset, h, level)
		if err != nil {
			return nil, err
		}
		done, err := s.Next(fr)
		if err != nil {
			return nil, err
		}
		if !anim && s.Frames() > 1 {
			return nil, UnsupportedError("animation of more than one frame")
		}
		if !fr.Preview {
			frames = append(frames, newPlannedFrame(offset, &fr.Header))
		}
		if done {
			markReferenced(frames)
			return frames, nil
		}
		offset = fr.End
	}
}

// maxFrames is the most frames, but the preview frame, that a codestream
// that Decode decodes holds, the most frames that webp.DecodeAll and
// avif.DecodeAll return.
const maxFrames = 65536

// A FrameScan checks the frames of a codestream one after another, from
// their headers alone, as Decode reads them before it decodes any, and
// counts the pixels that decoding them takes, so that a reader that
// skips the sections of each frame, without keeping them, returns the
// errors that Decode returns for the frame headers and reports what
// decoding the frames would cost.
//
// It keeps, for each of the four reference slots, the size of the frame
// that the frame headers say is kept in it and whether it is kept before
// its colour transform, and checks that a frame that is blended onto a
// slot can be, as libjxl's BlendingStage in
// lib/jxl/render_pipeline/stage_blending.cc checks it: the slot is
// empty, which is a canvas of zeros, or holds a frame that covers the
// canvas from its top left corner, kept after its colour transform for
// the colour channels.
//
// A second LF frame of a level before the same frame, which only that
// frame could use, is unsupported, and so are more than maxFrames frames,
// where libjxl's decoder decodes any number of both. cjxl writes neither
// in a still image, and a few bytes can code an LF frame, each of which
// is decoded.
type FrameScan struct {
	h *Headers
	// lfLevels reports, for each level from 1 to 4, whether an LF frame
	// of it has been read, and lfPending whether one has been read since
	// the last frame that is not an LF frame.
	lfLevels, lfPending [4]bool
	refs                [4]refSlot
	// frames counts the frames, but the preview frame, and displayed
	// those that a decoder that coalesces frames returns.
	frames, displayed int
	pixels            uint64
}

// A refSlot is what a FrameScan knows of a reference slot from the frame
// headers: whether a frame is kept in it, the size of what is kept, and
// whether it is kept before its colour transform.
type refSlot struct {
	set           bool
	width, height uint32
	beforeCT      bool
}

// NewFrameScan returns a FrameScan of the frames of an image with
// headers h.
func NewFrameScan(h *Headers) *FrameScan { return &FrameScan{h: h} }

// Next checks fr, the next frame of the codestream, which ParseFrame or
// ParseFrameHeader read, and reports whether it is the last frame that
// Decode reads, the frame of the image. It returns the UnsupportedError
// that Decode returns for a frame that it does not decode, and a
// FormatError for a frame that uses an LF frame that no frame before it
// coded or that is blended onto a reference slot that it cannot be
// blended onto.
func (s *FrameScan) Next(fr *Frame) (done bool, err error) {
	if fr.Preview {
		return false, nil
	}
	f := &fr.Header
	if f.Flags&FlagUseLFFrame != 0 && (f.LFLevel >= uint32(len(s.lfLevels)) || !s.lfLevels[f.LFLevel]) {
		return false, FormatError(fmt.Sprintf("frame uses an LF frame of level %d that no frame coded", f.LFLevel+1))
	}
	if s.frames++; s.frames > maxFrames {
		return false, UnsupportedError(fmt.Sprintf("more than %d frames", maxFrames))
	}
	if f.shown() {
		s.displayed++
	}
	if f.Type == LFFrame {
		// readFrameHeader reads a level from 1 to 4.
		if s.lfPending[f.LFLevel-1] {
			return false, UnsupportedError(fmt.Sprintf("more than one LF frame of level %d before a frame", f.LFLevel))
		}
		s.lfLevels[f.LFLevel-1] = true
		s.lfPending[f.LFLevel-1] = true
		return false, nil
	}
	s.lfPending = [4]bool{}
	d := &fr.Dimensions
	size := &s.h.Size
	framePixels := uint64(d.UpsampledWidth) * uint64(d.UpsampledHeight)
	if framePixels*numChannels(s.h) > maxDecodedSamples {
		return false, UnsupportedError("frame too large for the address space")
	}
	blend := needsBlending(f)
	if blend {
		if err := s.checkSources(f); err != nil {
			return false, err
		}
	}
	if f.canBeReferenced() {
		r := refSlot{set: true, width: d.UpsampledWidth, height: d.UpsampledHeight, beforeCT: f.SaveBeforeColorTransform}
		// A frame blended after its colour transform is kept as blended,
		// on the canvas.
		if blend && !r.beforeCT {
			r.width, r.height = size.Width, size.Height
		}
		s.refs[f.SaveAsReference] = r
	}
	// A frame is decoded at its upsampled size and composited onto a
	// canvas of the size of the image, so it takes the larger of the two.
	s.pixels += max(framePixels, uint64(size.Width)*uint64(size.Height))
	if s.pixels > math.MaxInt {
		return false, UnsupportedError("frames too large for the address space")
	}
	return f.IsLast, nil
}

// checkSources returns a FormatError if frame f, which is blended, is
// blended onto a reference slot that holds a frame smaller than the
// canvas, or takes its colour channels from one that holds a frame kept
// before its colour transform, as libjxl's BlendingStage refuses them.
// The slot of every extra channel is checked, as libjxl checks it, even
// that of a channel which replaces the canvas.
func (s *FrameScan) checkSources(f *FrameHeader) error {
	size := &s.h.Size
	if r := &s.refs[f.Blending.Source]; r.set && r.beforeCT {
		return FormatError(fmt.Sprintf("frame blended onto reference slot %d, which holds a frame kept before its colour transform", f.Blending.Source))
	}
	check := func(source uint32) error {
		if r := &s.refs[source]; r.set && (r.width < size.Width || r.height < size.Height) {
			return FormatError(fmt.Sprintf("frame blended onto reference slot %d, which holds a frame of %d×%d smaller than the image of %d×%d", source, r.width, r.height, size.Width, size.Height))
		}
		return nil
	}
	if err := check(f.Blending.Source); err != nil {
		return err
	}
	for _, b := range f.ExtraChannelBlending {
		if err := check(b.Source); err != nil {
			return err
		}
	}
	return nil
}

// Frames returns the number of displayed frames among those that Next
// has checked: the frames that DecodeFrames returns, each frame that has
// a duration or is the last, and so 1 for a still image once Next has
// checked its last frame.
func (s *FrameScan) Frames() int { return s.displayed }

// FramePixels returns the pixels of the frames that Next has checked,
// all of them together, but the preview frame and LF frames: for each,
// the larger of its upsampled size and the size of the image.
func (s *FrameScan) FramePixels() uint64 { return s.pixels }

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
	// float reports whether every channel is returned in floating point,
	// as DecodeFloat returns them.
	float bool
}

// frameFloat holds what render takes of a frame in floating point,
// rather than in its Modular channels: color, the three colour channels,
// filtered; extra, the extra channels, as drawPatches returns them for a
// frame with patches; and preCT, the colour channels before the colour
// transform, which the reference slot of the frame keeps for the patches
// of later frames. Each is nil when render takes it from the channels or
// when the slot keeps no colour.
type frameFloat struct {
	color *[3]Plane
	extra []Plane
	preCT [3][]float32
}

// render returns the image that the channels chans of frame fr decode
// to, the canvas once fr is composited and its spot colour channels
// rendered into its colour channels, if fr is shown, and nil otherwise,
// and keeps what later frames blend onto in the reference slot of fr if
// save is set: the frame blended onto the canvas if it is blended after
// its colour transform, its extra channels, and its colour channels in
// fl.preCT, if it is kept before its colour transform, and otherwise each
// of its channels as it is decoded, spot colours not rendered. The image
// shares no samples with what is kept. If fl.color is not nil, it holds
// the three colour channels in floating point, filtered, and in X, Y and
// B, which out converts to the colour space of the image, if out is not
// nil, and otherwise in that colour space; the colour channels of chans
// are not used. Otherwise those of chans are filtered, if the frame has
// restoration filters, or used as they are. If fl.extra is not nil, it
// holds the extra channels in floating point, at the size of the frame,
// and those of chans are not used.
//
// Spot colours are rendered where libjxl's render pipeline renders them
// (PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc): after
// the frame is blended and kept, into the samples of the colour space of
// the image; but into linear light, before the transfer function, for
// an XYB frame that is neither blended nor kept after its colour
// transform, whose linear light that stage leaves for the last.
func (c *compositor) render(fr *Frame, chans []Channel, fl frameFloat, out *xybOutput, save bool) (*Image, error) {
	h := c.h
	m := &h.Metadata
	r := &renderer{
		h: h, f: &fr.Header, chans: chans,
		numColor: len(chans) - len(m.ExtraChannels),
		width:    int(fr.Dimensions.UpsampledWidth),
		height:   int(fr.Dimensions.UpsampledHeight),
		float:    c.float,
	}
	width, height := int(h.Size.Width), int(h.Size.Height)
	blend := needsBlending(r.f)
	// A displayed frame that replaces the canvas has its size.
	if r.f.Type.displayed() && !blend && (r.width != width || r.height != height) {
		return nil, FormatError(fmt.Sprintf("frame of %d×%d replaces an image of %d×%d", r.width, r.height, width, height))
	}
	slot := &c.refs[r.f.SaveAsReference]
	if !save && r.f.canBeReferenced() {
		// No later frame blends onto what the frame leaves in its slot,
		// so whatever the slot held is dropped with it, once the frame,
		// which may blend onto it, is composited.
		defer func() { *slot = reference{} }()
	}
	show := r.f.shown()
	if !show && !save {
		return nil, nil
	}
	beforeCT := r.f.SaveBeforeColorTransform
	var spots []int
	if show {
		spots = spotChannels(m)
	}
	if color := fl.color; color != nil {
		// A greyscale image takes the first channel, which is grey in an
		// XYB image and, in a YCbCr one, R, G and B of the same value
		// (WriteToOutputStage in libjxl's
		// lib/jxl/render_pipeline/stage_write.cc). The extra channels that
		// patches are drawn onto follow, before the spot colours read them.
		r.filtered = append(color[:r.numColor:r.numColor], fl.extra...)
		switch {
		case out == nil:
		case len(spots) > 0 && !blend && (beforeCT || !r.f.canBeReferenced()):
			out.toLinear(color)
			r.renderSpots([][]float32{color[0].Pix, color[1].Pix, color[2].Pix}, spots, r.spotPlanes(spots))
			out.fromLinear(color)
			spots = nil
		default:
			out.convert(color)
		}
	} else {
		r.filter()
		r.filtered = append(r.filtered, fl.extra...)
	}
	if save && (beforeCT || !blend) {
		// A frame that is shown keeps its channels for the image, and
		// replaces what its slot holds once it is composited, since its
		// extra channels may be blended onto it.
		ref := r.reference(!show)
		ref.preCT = fl.preCT
		if !show {
			*slot = ref
			return nil, nil
		}
		defer func() { *slot = ref }()
	}
	img := &Image{Width: width, Height: height, Channels: make([]Samples, len(chans))}
	if blend {
		canvas := c.blend(r)
		kept := save && !beforeCT
		if kept {
			*slot = reference{width: width, height: height, chans: canvas}
			if !show {
				return nil, nil
			}
		}
		if len(spots) > 0 {
			colors := canvas[:r.numColor]
			if kept {
				// The slot keeps the colour before spot colours are
				// rendered.
				colors = make([][]float32, r.numColor)
				for ch := range colors {
					colors[ch] = slices.Clone(canvas[ch])
				}
			}
			planes := make([][]float32, len(spots))
			for i, e := range spots {
				planes[i] = canvas[r.numColor+e]
			}
			r.renderSpots(colors, spots, planes)
			for ch, pix := range colors {
				img.Channels[ch] = r.output(pix, r.bitDepth(ch))
				if !kept {
					canvas[ch] = nil
				}
			}
		}
		for ch, pix := range canvas {
			if len(spots) > 0 && ch < r.numColor {
				continue
			}
			bd := r.bitDepth(ch)
			// output returns floating-point samples as they are, which
			// the slot keeps.
			if kept && (r.float || bd.FloatingPoint || bd.BitsPerSample > 16) {
				pix = slices.Clone(pix)
			}
			img.Channels[ch] = r.output(pix, bd)
			if !kept {
				canvas[ch] = nil
			}
		}
		return img, nil
	}
	if len(spots) > 0 {
		planes := r.spotPlanes(spots)
		colors := make([][]float32, r.numColor)
		for ch := range colors {
			if ch < len(r.filtered) {
				colors[ch] = r.filtered[ch].Pix
				r.filtered[ch].Pix = nil
			} else {
				colors[ch] = r.plane(ch, 0, 0, r.width, r.height)
			}
			chans[ch].Pix = nil
		}
		r.renderSpots(colors, spots, planes)
		for ch, pix := range colors {
			img.Channels[ch] = r.output(pix, r.bitDepth(ch))
		}
	}
	for ch := range chans {
		if len(spots) > 0 && ch < r.numColor {
			continue
		}
		bd := r.bitDepth(ch)
		if ch < len(r.filtered) {
			img.Channels[ch] = r.output(r.filtered[ch].Pix, bd)
			r.filtered[ch].Pix = nil
		} else if r.upsampling(ch) == 1 {
			img.Channels[ch] = r.samples(ch)
		} else {
			img.Channels[ch] = r.output(r.plane(ch, 0, 0, r.width, r.height), bd)
		}
		chans[ch].Pix = nil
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
// colour channel, which frameColor upsamples before the frame is
// rendered.
func (r *renderer) upsampling(c int) int {
	if c < r.numColor {
		return 1
	}
	return int(r.f.ExtraChannelUpsampling[c-r.numColor])
}

// samples returns the samples of channel c, which is not upsampled: in
// floating point as toFloat converts them, unless the channel holds
// integers of at most 16 bits and r.float is not set, which are clamped
// to the range of the bit depth.
func (r *renderer) samples(c int) Samples {
	bd := r.bitDepth(c)
	pix := r.chans[c].Pix
	if !r.float && !bd.FloatingPoint && bd.BitsPerSample <= 16 {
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

// output returns the samples of a channel of bit depth bd of the last
// frame from the floating-point samples pix that it decodes to: pix as
// they are if r.float is set, as libjxl's decoder returns floating-point
// output, and otherwise those that fromFloat returns.
func (r *renderer) output(pix []float32, bd BitDepth) Samples {
	if r.float {
		return Samples{Float: pix}
	}
	return fromFloat(pix, bd)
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

// reference returns the frame of r as its reference slot keeps it when it
// is not blended onto the canvas, at the size of the frame: its extra
// channels if it is kept before its colour transform, and otherwise each
// of its channels, in floating point, copied from those of r, which are
// released if release is set.
func (r *renderer) reference(release bool) reference {
	n := len(r.chans)
	ref := reference{width: r.width, height: r.height, chans: make([][]float32, n)}
	first := 0
	if r.f.SaveBeforeColorTransform {
		first = r.numColor
	}
	for ch := first; ch < n; ch++ {
		ref.chans[ch] = r.plane(ch, 0, 0, r.width, r.height)
		if release {
			r.chans[ch].Pix = nil
			if ch < len(r.filtered) {
				r.filtered[ch].Pix = nil
			}
		}
	}
	return ref
}
