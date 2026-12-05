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
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
)

// FrameType is the type of a frame (Sneyers et al. 2025, Section 3.2.1),
// with the values of libjxl's FrameType in lib/jxl/frame_header.h.
type FrameType uint32

const (
	// RegularFrame is a frame that is part of the decoded image.
	RegularFrame FrameType = 0
	// LFFrame holds the LF image, downsampled by 8 per level, of a later
	// frame, and is not displayed.
	LFFrame FrameType = 1
	// ReferenceOnly is a frame that is not displayed, kept as a source of
	// patches or of blending.
	ReferenceOnly FrameType = 2
	// SkipProgressive is a frame that is part of the decoded image but
	// does not update a progressive preview.
	SkipProgressive FrameType = 3
)

// displayed reports whether a frame of type t is part of the decoded
// image, rather than an auxiliary frame.
func (t FrameType) displayed() bool { return t == RegularFrame || t == SkipProgressive }

// FrameEncoding is the mode in which the colour channels of a frame are
// coded (Sneyers et al. 2025, Section 3.2.2).
type FrameEncoding uint32

const (
	VarDCT  FrameEncoding = 0
	Modular FrameEncoding = 1
)

// Frame flags, which say which coding tools of Sneyers et al. 2025,
// Section 7, a frame uses, with the bits of libjxl's FrameHeader::Flags
// in lib/jxl/frame_header.h. The other bits are reserved and ignored.
const (
	FlagNoise   uint64 = 1
	FlagPatches uint64 = 2
	FlagSplines uint64 = 16
	// FlagUseLFFrame says that the LF image is that of an earlier LF frame
	// (Section 9.2.3).
	FlagUseLFFrame uint64 = 32
	// FlagSkipAdaptiveLFSmoothing turns off the smoothing of the LF image
	// of a VarDCT frame.
	FlagSkipAdaptiveLFSmoothing uint64 = 128
)

// ColorTransform is the transform from the coded colour channels of a
// frame to the colour space of the image (Sneyers et al. 2025,
// Section 4.2), with the values of libjxl's ColorTransform in
// lib/jxl/frame_header.h.
type ColorTransform uint32

const (
	// ColorTransformXYB is the inverse XYB transform, the transform of
	// every frame of an XYB-encoded image.
	ColorTransformXYB ColorTransform = 0
	// ColorTransformNone leaves the channels in the colour space of the
	// image.
	ColorTransformNone ColorTransform = 1
	// ColorTransformYCbCr is the YCbCr transform of JPEG.
	ColorTransformYCbCr ColorTransform = 2
)

// ChromaSubsampling gives the sampling of each channel of a YCbCr frame,
// in the order Cb, Y, Cr, as a mode: 0 for 1×1, 1 for 2×2, 2 for 2×1 and
// 3 for 1×2, horizontally by vertically (Sneyers et al. 2025,
// Section 4.2.3). As in JPEG, these are sampling factors: a channel is
// subsampled in a direction when another channel has the factor 2 in it
// and it does not. The modes are those of libjxl's
// YCbCrChromaSubsampling in lib/jxl/frame_header.h.
type ChromaSubsampling [3]uint32

// Factors of each mode, as shifts: kHShift and kVShift in libjxl's
// lib/jxl/frame_header.cc.
var (
	modeHShift = [4]uint{0, 1, 1, 0}
	modeVShift = [4]uint{0, 1, 0, 1}
)

// MaxHShift returns the largest horizontal sampling factor, as a shift.
func (s ChromaSubsampling) MaxHShift() uint {
	return max(modeHShift[s[0]], modeHShift[s[1]], modeHShift[s[2]])
}

// MaxVShift returns the largest vertical sampling factor, as a shift.
func (s ChromaSubsampling) MaxVShift() uint {
	return max(modeVShift[s[0]], modeVShift[s[1]], modeVShift[s[2]])
}

// HShift returns the horizontal subsampling of channel c, as a shift.
func (s ChromaSubsampling) HShift(c int) uint { return s.MaxHShift() - modeHShift[s[c]] }

// VShift returns the vertical subsampling of channel c, as a shift.
func (s ChromaSubsampling) VShift(c int) uint { return s.MaxVShift() - modeVShift[s[c]] }

// Is444 reports whether no channel is subsampled.
func (s ChromaSubsampling) Is444() bool { return s[0] == s[1] && s[1] == s[2] }

// Passes describes the passes in which the HF coefficients of a frame are
// coded (Sneyers et al. 2025, Section 9.2.1).
type Passes struct {
	// NumPasses is the number of passes, 1 to 11.
	NumPasses uint32
	// Shift holds, for each pass, the shift to the left of the
	// coefficients it codes. The last is 0.
	Shift []uint32
	// Downsample and LastPass pair a downsampling factor, 1, 2, 4 or 8,
	// with the last pass after which the image is complete at that
	// factor. They have the same length, at most 4 and at most
	// NumPasses; Downsample decreases and LastPass increases.
	Downsample, LastPass []uint32
}

// shifts returns the range of shifts, from lo to hi, of the channels of a
// Modular frame that pass codes in its groups (Sneyers et al. 2025,
// Section 9.2.1; Passes::GetDownsamplingBracket in libjxl's
// lib/jxl/frame_header.h): a channel whose smaller shift lies in it. The
// first pass codes those shifted by at most 2, and each later one those
// shifted by less than the pass before; the pass after which the image is
// complete at a downsampling factor of 2^k codes those down to k, and
// the last those down to 0. Channels shifted by 3 or more are coded in
// the LF groups.
func (p *Passes) shifts(pass int) (lo, hi int) {
	lo, hi = 3, 2
	for i := 0; ; i++ {
		for j, last := range p.LastPass {
			if uint64(i) == uint64(last) {
				lo = bits.TrailingZeros32(p.Downsample[j])
			}
		}
		if uint64(i)+1 == uint64(p.NumPasses) {
			lo = 0
		}
		if i >= pass {
			return lo, hi
		}
		hi = lo - 1
	}
}

// BlendMode is the way a frame is blended onto the frame it is drawn on
// (Sneyers et al. 2025, Section 9.3.2), with the values of libjxl's
// BlendMode in lib/jxl/frame_header.h.
type BlendMode uint32

const (
	BlendReplace          BlendMode = 0
	BlendAdd              BlendMode = 1
	BlendBlend            BlendMode = 2
	BlendAlphaWeightedAdd BlendMode = 3
	BlendMul              BlendMode = 4
)

// BlendingInfo says how one channel of a frame is blended.
type BlendingInfo struct {
	Mode BlendMode
	// AlphaChannel is the index of the extra channel that is the alpha of
	// BlendBlend and BlendAlphaWeightedAdd.
	AlphaChannel uint32
	// Clamp reports whether alpha, or the value of BlendMul, is clamped to
	// [0, 1].
	Clamp bool
	// Source is the reference slot, 0 to 3, of the frame that this frame
	// is blended onto.
	Source uint32
}

// RestorationFilter holds the parameters of the restoration filters of a
// frame (Sneyers et al. 2025, Section 7.2), with the fields and defaults
// of libjxl's LoopFilter in lib/jxl/loop_filter.h.
type RestorationFilter struct {
	// Gaborish reports whether the Gabor-like transform is applied
	// (Section 7.2.1).
	Gaborish bool
	// GaborishWeights are its weights for each colour channel: of the four
	// adjacent samples, and of the four diagonal ones.
	GaborishWeights [3][2]float32
	// EPFIterations is the number of iterations, 0 to 3, of the
	// edge-preserving filter (Section 7.2.2); 0 turns it off.
	EPFIterations uint32
	// EPFSharpness maps the sharpness of a block to a factor of sigma.
	// Only a VarDCT frame signals it.
	EPFSharpness [8]float32
	// EPFChannelScale is the weight of each channel in the distance
	// between samples, and EPFPass1ZeroFlush and EPFPass2ZeroFlush the
	// weights below which the first and the second stage ignore a sample.
	EPFChannelScale                      [3]float32
	EPFPass1ZeroFlush, EPFPass2ZeroFlush float32
	// EPFQuantMul scales sigma with the quantisation of a VarDCT frame,
	// EPFPass0SigmaScale and EPFPass2SigmaScale scale it in the first
	// stage of three iterations and in the second stage, and
	// EPFBorderSADMul scales distances at the borders of blocks.
	EPFQuantMul, EPFPass0SigmaScale, EPFPass2SigmaScale, EPFBorderSADMul float32
	// EPFSigmaForModular is sigma for a Modular frame, which has no
	// quantisation to derive it from.
	EPFSigmaForModular float32
	// Extensions is the bit set of extensions present, which are skipped:
	// none are defined.
	Extensions uint64
}

// defaultRestorationFilter returns the defaults of LoopFilter::VisitFields
// in libjxl's lib/jxl/loop_filter.cc, computed as libjxl computes them: a
// default Gabor-like weight is 1.1, a double, times a float constant, and
// the default sharpness is i / 7 in float.
func defaultRestorationFilter() RestorationFilter {
	adjacent := float32(1.1 * float64(float32(0.104699568)))
	diagonal := float32(1.1 * float64(float32(0.055680538)))
	f := RestorationFilter{
		Gaborish:           true,
		EPFIterations:      2,
		EPFChannelScale:    [3]float32{40, 5, 3.5},
		EPFPass1ZeroFlush:  0.45,
		EPFPass2ZeroFlush:  0.6,
		EPFQuantMul:        0.46,
		EPFPass0SigmaScale: 0.9,
		EPFPass2SigmaScale: 6.5,
		EPFBorderSADMul:    0.6666666666666666,
		EPFSigmaForModular: 1,
	}
	for c := range f.GaborishWeights {
		f.GaborishWeights[c] = [2]float32{adjacent, diagonal}
	}
	for i := range f.EPFSharpness {
		f.EPFSharpness[i] = float32(i) / 7
	}
	return f
}

// FrameHeader is the header of a frame (Sneyers et al. 2025, Section 3.2).
// Fields that a frame does not signal hold the defaults that libjxl's
// FrameHeader in lib/jxl/frame_header.h gives them.
type FrameHeader struct {
	Type     FrameType
	Encoding FrameEncoding
	// Flags is the bit set of the Flag constants.
	Flags          uint64
	ColorTransform ColorTransform
	// ChromaSubsampling is the subsampling of a YCbCr frame that does not
	// use an LF frame, and 1×1 for every channel otherwise.
	ChromaSubsampling ChromaSubsampling
	// Upsampling is the factor, 1, 2, 4 or 8, by which the colour channels
	// are upsampled (Section 3.2.3), and ExtraChannelUpsampling that of
	// each extra channel, from the resolution at which it is coded, so
	// that it includes the DimShift of the channel; it is at least
	// Upsampling and at most 8. A frame that uses an LF frame has
	// Upsampling 1 and 2^DimShift for each extra channel.
	Upsampling             uint32
	ExtraChannelUpsampling []uint32
	// GroupSizeShift sets the size of a group of a Modular frame to 128 <<
	// GroupSizeShift; a VarDCT frame has 1, for groups of 256.
	GroupSizeShift uint32
	// XQMScale and BQMScale adjust the quantisation of X and B in a VarDCT
	// frame of an XYB-encoded image (Section 3.2.2), and are 2 otherwise.
	XQMScale, BQMScale uint32
	// Passes describes the passes of the HF coefficients. A ReferenceOnly
	// frame has one.
	Passes Passes
	// LFLevel is, for an LF frame, 1 to 4, the level of downsampling by 8,
	// and 0 for any other frame.
	LFLevel uint32
	// CustomSizeOrOrigin reports whether the frame is cropped (Section
	// 3.2.4): X0 and Y0 are then the position on the canvas of a
	// RegularFrame or SkipProgressive frame, which may be negative, and 0
	// for a ReferenceOnly frame, and Width and Height its size, at least
	// 1. Otherwise X0 and Y0 are 0 and Width and Height the size of the
	// image, or of the preview for the preview frame.
	CustomSizeOrOrigin bool
	X0, Y0             int32
	Width, Height      uint32
	// Blending and ExtraChannelBlending say how the colour channels and
	// each extra channel are blended. Only a displayed frame signals them;
	// others have BlendReplace.
	Blending             BlendingInfo
	ExtraChannelBlending []BlendingInfo
	// Duration is the duration of the frame in ticks of the animation, and
	// Timecode its SMPTE timecode, 0xHHMMSSFF, if the animation has them.
	Duration, Timecode uint32
	// IsLast reports whether the frame is the last of the codestream.
	IsLast bool
	// SaveAsReference is the reference slot, 0 to 3, in which the frame is
	// kept for later frames.
	SaveAsReference uint32
	// SaveBeforeColorTransform reports whether the frame is kept before
	// its colour transform rather than after.
	SaveBeforeColorTransform bool
	// Name is the name of the frame, of at most 1071 bytes, meant to be
	// UTF-8 but not checked.
	Name string
	// Filter holds the parameters of the restoration filters.
	Filter RestorationFilter
	// Extensions is the bit set of extensions present, which are skipped:
	// none are defined.
	Extensions uint64
}

// canBeReferenced reports whether the frame may be kept for a later
// frame, as libjxl's FrameHeader::CanBeReferenced decides it.
func (f *FrameHeader) canBeReferenced() bool {
	return !f.IsLast && f.Type != LFFrame && (f.Duration == 0 || f.SaveAsReference != 0)
}

// shown reports whether the frame is one that a decoder that coalesces
// frames returns: a displayed frame that has a duration or is the last
// (Sneyers et al. 2025, Section 3.2.4; JxlDecoderProcessCodestream in
// libjxl's lib/jxl/decode.cc, which with coalescing returns no other
// frame). A frame of duration 0 that is not the last is a layer of the
// next frame shown, and every frame of a still image but the last is one.
func (f *FrameHeader) shown() bool {
	return f.Type.displayed() && (f.IsLast || f.Duration > 0)
}

// Distributions of frame header fields, from FrameHeader::VisitFields
// and its helpers in libjxl's lib/jxl/frame_header.cc.
var (
	upsamplingDist = [4]dist{val(1), val(2), val(4), val(8)}
	referenceDist  = [4]dist{val(0), val(1), val(2), val(3)}
	cropDist       = [4]dist{bitsOffset(8, 0), bitsOffset(11, 256), bitsOffset(14, 2304), bitsOffset(30, 18688)}
)

// readFrameHeader reads a FrameHeader, with the fields, coding, defaults
// and checks of FrameHeader::VisitFields in libjxl's
// lib/jxl/frame_header.cc, for an image with metadata m whose frames are
// of size image by default. A preview frame must be a RegularFrame that
// replaces the whole canvas.
//
// It also rejects a VarDCT frame that subsamples chroma and smooths its
// LF image, as libjxl's FrameDecoder::InitFrame in lib/jxl/dec_frame.cc
// does after reading the header.
func readFrameHeader(r *bitReader, m *ImageMetadata, image Dimensions, preview bool) FrameHeader {
	f := FrameHeader{
		Upsampling:     1,
		GroupSizeShift: 1,
		XQMScale:       2,
		BQMScale:       2,
		Passes:         Passes{NumPasses: 1, Shift: []uint32{0}},
		Width:          image.Width,
		Height:         image.Height,
		IsLast:         true,
		Filter:         defaultRestorationFilter(),
	}
	if !m.XYBEncoded {
		f.ColorTransform = ColorTransformNone
	}
	if n := len(m.ExtraChannels); n != 0 {
		f.ExtraChannelUpsampling = make([]uint32, n)
		for i, e := range m.ExtraChannels {
			f.ExtraChannelUpsampling[i] = 1 << e.DimShift
		}
		f.ExtraChannelBlending = make([]BlendingInfo, n)
	}
	if r.bool() { // all_default
		if f.ColorTransform == ColorTransformXYB {
			f.XQMScale = 3
		}
		return f
	}

	f.Type = FrameType(r.u32(referenceDist))
	if r.err == nil && preview && f.Type != RegularFrame {
		r.invalid("preview frame of type %d", f.Type)
	}
	if r.bool() {
		f.Encoding = Modular
	}
	f.Flags = r.u64()
	if !m.XYBEncoded && r.bool() {
		f.ColorTransform = ColorTransformYCbCr
	}
	useLF := f.Flags&FlagUseLFFrame != 0
	if f.ColorTransform == ColorTransformYCbCr && !useLF {
		for c := range f.ChromaSubsampling {
			f.ChromaSubsampling[c] = r.u(2)
		}
	}
	if !useLF {
		f.Upsampling = r.u32(upsamplingDist)
		for i, e := range m.ExtraChannels {
			u := r.u32(upsamplingDist) << e.DimShift
			if r.err != nil {
				return f
			}
			if u < f.Upsampling || u > 8 {
				r.invalid("extra channel %d upsampled by %d with colour upsampled by %d", i, u, f.Upsampling)
				return f
			}
			f.ExtraChannelUpsampling[i] = u
		}
	}
	if f.Encoding == Modular {
		f.GroupSizeShift = r.u(2)
	} else if f.ColorTransform == ColorTransformXYB {
		f.XQMScale = r.u(3)
		f.BQMScale = r.u(3)
	}
	if f.Type != ReferenceOnly {
		f.Passes = readPasses(r)
	}
	if f.Type == LFFrame {
		f.LFLevel = r.u32([4]dist{val(1), val(2), val(3), val(4)})
	}

	// A displayed frame that leaves part of the canvas uncovered is
	// partial, and is blended onto a source frame even when it replaces.
	partial := false
	if f.Type != LFFrame {
		f.CustomSizeOrOrigin = r.bool()
	}
	if f.CustomSizeOrOrigin {
		if f.Type.displayed() {
			f.X0 = unpackSigned(r.u32(cropDist))
			f.Y0 = unpackSigned(r.u32(cropDist))
		}
		f.Width = r.u32(cropDist)
		f.Height = r.u32(cropDist)
		if r.err != nil {
			return f
		}
		if f.Width == 0 || f.Height == 0 {
			r.invalid("frame of %d×%d", f.Width, f.Height)
			return f
		}
		if f.Type.displayed() {
			partial = f.X0 > 0 || f.Y0 > 0 ||
				int64(f.Width)+int64(f.X0) < int64(image.Width) ||
				int64(f.Height)+int64(f.Y0) < int64(image.Height)
		}
	}

	if f.Type.displayed() {
		n := len(m.ExtraChannels)
		f.Blending = readBlendingInfo(r, n, partial)
		replaceAll := f.Blending.Mode == BlendReplace
		for i := range f.ExtraChannelBlending {
			f.ExtraChannelBlending[i] = readBlendingInfo(r, n, partial)
			replaceAll = replaceAll && f.ExtraChannelBlending[i].Mode == BlendReplace
		}
		if r.err == nil && preview && (!replaceAll || f.CustomSizeOrOrigin) {
			r.invalid("preview frame that is blended or cropped")
		}
		if a := m.Animation; a != nil {
			f.Duration = r.u32([4]dist{val(0), val(1), bitsOffset(8, 0), bitsOffset(32, 0)})
			if a.HaveTimecodes {
				f.Timecode = r.u(32)
			}
		}
		f.IsLast = r.bool()
	} else {
		f.IsLast = false
	}
	if f.Type != LFFrame && !f.IsLast {
		f.SaveAsReference = r.u32(referenceDist)
	}

	// A frame blended after its colour transform, or partial, is kept
	// after it; a ReferenceOnly frame kept after it must cover the
	// canvas, and an LF frame is always kept before.
	switch {
	case f.Type == LFFrame:
		f.SaveBeforeColorTransform = true
	case f.canBeReferenced() && f.Blending.Mode == BlendReplace && !partial && f.Type.displayed():
		f.SaveBeforeColorTransform = r.bool()
	case f.Type == ReferenceOnly:
		f.SaveBeforeColorTransform = r.bool()
		if r.err == nil && !f.SaveBeforeColorTransform && (f.Width < image.Width || f.Height < image.Height) {
			r.invalid("reference frame of %d×%d kept after the colour transform", f.Width, f.Height)
		}
	}
	f.Name = readName(r)
	f.Filter = readRestorationFilter(r, f.Encoding == Modular)
	f.Extensions = readExtensions(r)
	if r.err == nil && f.Encoding == VarDCT && !f.ChromaSubsampling.Is444() && f.Flags&FlagSkipAdaptiveLFSmoothing == 0 {
		r.invalid("chroma subsampling with adaptive LF smoothing")
	}
	return f
}

// readPasses reads a Passes, with the fields, coding and checks of
// Passes::VisitFields in libjxl's lib/jxl/frame_header.cc. No
// distribution can give more than 11 passes or 4 downsampling factors, so
// the slices are of bounded size.
func readPasses(r *bitReader) Passes {
	p := Passes{NumPasses: r.u32([4]dist{val(1), val(2), val(3), bitsOffset(3, 4)})}
	p.Shift = make([]uint32, p.NumPasses)
	if p.NumPasses == 1 {
		return p
	}
	n := r.u32([4]dist{val(0), val(1), val(2), bitsOffset(1, 3)})
	if r.err == nil && n > p.NumPasses {
		r.invalid("%d downsampling factors for %d passes", n, p.NumPasses)
	}
	for i := range p.NumPasses - 1 {
		p.Shift[i] = r.u(2)
	}
	if r.err != nil || n == 0 {
		return p
	}
	p.Downsample = make([]uint32, n)
	for i := range p.Downsample {
		p.Downsample[i] = r.u32(upsamplingDist)
		if r.err == nil && i > 0 && p.Downsample[i] >= p.Downsample[i-1] {
			r.invalid("downsampling factors that do not decrease")
		}
	}
	p.LastPass = make([]uint32, n)
	for i := range p.LastPass {
		p.LastPass[i] = r.u32([4]dist{val(0), val(1), val(2), bitsOffset(3, 0)})
		switch {
		case r.err != nil:
		case i > 0 && p.LastPass[i] <= p.LastPass[i-1]:
			r.invalid("last passes that do not increase")
		case p.LastPass[i] >= p.NumPasses:
			r.invalid("last pass %d of %d passes", p.LastPass[i], p.NumPasses)
		}
	}
	return p
}

// readBlendingInfo reads a BlendingInfo, with the fields, coding and
// checks of BlendingInfo::VisitFields in libjxl's
// lib/jxl/frame_header.cc, for an image of n extra channels. The source
// is signalled only when it is used: when the mode is not BlendReplace,
// or the frame is partial.
func readBlendingInfo(r *bitReader, n int, partial bool) BlendingInfo {
	var b BlendingInfo
	b.Mode = BlendMode(r.u32([4]dist{val(0), val(1), val(2), bitsOffset(2, 3)}))
	if r.err == nil && b.Mode > BlendMul {
		r.invalid("blend mode %d is not defined", b.Mode)
	}
	withAlpha := n > 0 && (b.Mode == BlendBlend || b.Mode == BlendAlphaWeightedAdd)
	if withAlpha {
		b.AlphaChannel = r.u32([4]dist{val(0), val(1), val(2), bitsOffset(3, 3)})
		if r.err == nil && uint64(b.AlphaChannel) >= uint64(n) {
			r.invalid("blending alpha channel %d of %d extra channels", b.AlphaChannel, n)
		}
	}
	if withAlpha || b.Mode == BlendMul {
		b.Clamp = r.bool()
	}
	if b.Mode != BlendReplace || partial {
		b.Source = r.u32(referenceDist)
	}
	return b
}

// readRestorationFilter reads a RestorationFilter, with the fields,
// coding and checks of LoopFilter::VisitFields in libjxl's
// lib/jxl/loop_filter.cc: a Gabor-like kernel must not sum to about 0,
// and the sigma of a Modular frame must be positive.
func readRestorationFilter(r *bitReader, modular bool) RestorationFilter {
	f := defaultRestorationFilter()
	if r.bool() { // all_default
		return f
	}
	f.Gaborish = r.bool()
	if f.Gaborish && r.bool() { // gab_custom
		for c := range f.GaborishWeights {
			w := [2]float32{r.f16(), r.f16()}
			// The kernel is normalised by its sum, computed in float as
			// libjxl does; adding four times the sum of two F16 values is
			// exact, so fusing it cannot change the result.
			sum := float32(1 + float32(w[0]+w[1])*4)
			if r.err == nil && math.Abs(float64(sum)) < 1e-8 {
				r.invalid("Gabor-like weights of channel %d sum to 0", c)
			}
			f.GaborishWeights[c] = w
		}
	}
	f.EPFIterations = r.u(2)
	if f.EPFIterations > 0 {
		if !modular && r.bool() { // epf_sharp_custom
			for i := range f.EPFSharpness {
				f.EPFSharpness[i] = r.f16()
			}
		}
		if r.bool() { // epf_weight_custom
			for i := range f.EPFChannelScale {
				f.EPFChannelScale[i] = r.f16()
			}
			f.EPFPass1ZeroFlush = r.f16()
			f.EPFPass2ZeroFlush = r.f16()
		}
		if r.bool() { // epf_sigma_custom
			if !modular {
				f.EPFQuantMul = r.f16()
			}
			f.EPFPass0SigmaScale = r.f16()
			f.EPFPass2SigmaScale = r.f16()
			f.EPFBorderSADMul = r.f16()
		}
		if modular {
			f.EPFSigmaForModular = r.f16()
			if r.err == nil && f.EPFSigmaForModular < 1e-8 {
				r.invalid("EPF sigma %g of a Modular frame", f.EPFSigmaForModular)
			}
		}
	}
	f.Extensions = readExtensions(r)
	return f
}

// FrameDimensions is the layout of a frame: its size at each stage and
// its groups (Sneyers et al. 2025, Sections 2.3.3 and 9.1), computed as
// FrameHeader::ToFrameDimensions and FrameDimensions::Set in libjxl's
// lib/jxl/frame_header.h and lib/jxl/frame_dimensions.h compute them.
type FrameDimensions struct {
	// UpsampledWidth and UpsampledHeight are the size of the frame on the
	// canvas: the size of its header, divided by 8^LFLevel, rounded up,
	// for an LF frame.
	UpsampledWidth, UpsampledHeight uint32
	// Width and Height are the size at which the colour channels are
	// coded: the upsampled size divided by Upsampling, rounded up.
	Width, Height uint32
	// BlocksX and BlocksY are the number of 8×8 blocks across and down,
	// rounded up to a multiple of the chroma sampling factors.
	BlocksX, BlocksY uint32
	// GroupDim is the size of a group, 128 to 1024; an LF group covers
	// GroupDim × GroupDim blocks.
	GroupDim uint32
	// GroupsX and GroupsY are the number of groups across and down, and
	// LFGroupsX and LFGroupsY the number of LF groups.
	GroupsX, GroupsY     uint32
	LFGroupsX, LFGroupsY uint32
}

// divCeil returns ⌈a / b⌉.
func divCeil(a, b uint64) uint64 { return (a + b - 1) / b }

// dimensions returns the layout of a frame with header f. The header's
// sizes are below 2^31, so every value fits in 32 bits.
func (f *FrameHeader) dimensions() FrameDimensions {
	w, h := uint64(f.Width), uint64(f.Height)
	if f.LFLevel != 0 {
		w = divCeil(w, 1<<(3*f.LFLevel))
		h = divCeil(h, 1<<(3*f.LFLevel))
	}
	d := FrameDimensions{UpsampledWidth: uint32(w), UpsampledHeight: uint32(h)}
	w = divCeil(w, uint64(f.Upsampling))
	h = divCeil(h, uint64(f.Upsampling))
	hs, vs := f.ChromaSubsampling.MaxHShift(), f.ChromaSubsampling.MaxVShift()
	bx := divCeil(w, 8<<hs) << hs
	by := divCeil(h, 8<<vs) << vs
	g := uint64(128) << f.GroupSizeShift
	d.Width, d.Height = uint32(w), uint32(h)
	d.BlocksX, d.BlocksY = uint32(bx), uint32(by)
	d.GroupDim = uint32(g)
	d.GroupsX, d.GroupsY = uint32(divCeil(w, g)), uint32(divCeil(h, g))
	d.LFGroupsX, d.LFGroupsY = uint32(divCeil(bx, g)), uint32(divCeil(by, g))
	return d
}

// NumGroups returns the number of groups.
func (d *FrameDimensions) NumGroups() uint64 { return uint64(d.GroupsX) * uint64(d.GroupsY) }

// NumLFGroups returns the number of LF groups.
func (d *FrameDimensions) NumLFGroups() uint64 { return uint64(d.LFGroupsX) * uint64(d.LFGroupsY) }

// tocEntries returns the number of sections of a frame of layout d and
// num passes: LfGlobal, the LF groups, HfGlobal and each group in each
// pass, or a single section for a frame of one group and one pass
// (Sneyers et al. 2025, Section 9.1.1; NumTocEntries in libjxl's
// lib/jxl/toc.h). It cannot overflow: there are fewer than 2^48 groups.
func tocEntries(d *FrameDimensions, passes uint32) uint64 {
	groups := d.NumGroups()
	if groups == 1 && passes == 1 {
		return 1
	}
	return 2 + d.NumLFGroups() + groups*uint64(passes)
}

// A Section is the byte range codestream[Start:End] of a section of a
// frame (Sneyers et al. 2025, Section 9.1.1).
type Section struct {
	Start, End int
}

// Frame is the frame header and table of contents of a frame.
type Frame struct {
	Header FrameHeader
	// Dimensions is the layout of the frame.
	Dimensions FrameDimensions
	// Preview reports whether the frame is the preview frame.
	Preview bool
	// Sections holds the byte range of each section in the codestream, in
	// the order LfGlobal, the LF groups, HfGlobal, and the groups of each
	// pass in turn, groups and LF groups in raster order, whatever order a
	// permuted table of contents stores them in. A frame of one
	// group and one pass has a single section, in which these follow one
	// another without byte alignment.
	Sections []Section
	// End is the offset in the codestream of the byte after the frame,
	// where the next frame starts.
	End int
}

// LFGlobal returns the section of LfGlobal.
func (f *Frame) LFGlobal() Section { return f.Sections[0] }

// LFGroup returns the section of LF group i.
func (f *Frame) LFGroup(i int) Section {
	if len(f.Sections) == 1 {
		return f.Sections[0]
	}
	return f.Sections[1+i]
}

// HFGlobal returns the section of HfGlobal.
func (f *Frame) HFGlobal() Section {
	if len(f.Sections) == 1 {
		return f.Sections[0]
	}
	return f.Sections[1+int(f.Dimensions.NumLFGroups())]
}

// HFGroup returns the section of group i in the given pass.
func (f *Frame) HFGroup(pass, i int) Section {
	if len(f.Sections) == 1 {
		return f.Sections[0]
	}
	groups := int(f.Dimensions.NumGroups())
	return f.Sections[2+int(f.Dimensions.NumLFGroups())+pass*groups+i]
}

// tocDist is the U32 of the size of a section: up to about 2^30 bytes
// (Sneyers et al. 2025, Section 9.1.2; kTocDist in libjxl's
// lib/jxl/toc.h).
var tocDist = [4]dist{bitsOffset(10, 0), bitsOffset(14, 1024), bitsOffset(22, 17408), bitsOffset(30, 4211712)}

// minTOCEntryBits is the fewest bits a section size takes: its 2-bit
// selector and 10 bits.
const minTOCEntryBits = 12

// ParseFrame reads the frame header and the table of contents of the
// frame that starts at codestream[offset:], for an image with headers h,
// read by ParseHeaders from the same codestream for the same level. The
// first frame starts at h.Len and is the preview frame when
// h.Metadata.Preview is set; each later frame starts at the End of the
// one before.
//
// It returns a FormatError for a malformed frame header or table of
// contents, io.ErrUnexpectedEOF when codestream ends before the last
// section of the frame does, and an UnsupportedError for a valid frame
// that this package cannot handle: one larger than the level allows the
// image to be.
func ParseFrame(codestream []byte, offset int, h *Headers, level int) (*Frame, error) {
	fr, _, err := parseFrame(codestream, offset, h, level)
	return fr, err
}

// parseFrame is ParseFrame, and also returns the position, in bits after
// offset, at which the table of contents starts.
func parseFrame(codestream []byte, offset int, h *Headers, level int) (*Frame, uint64, error) {
	if offset < h.Len || offset > len(codestream) {
		return nil, 0, errors.New("jxl: frame offset outside the codestream")
	}
	t, err := readFrameTOC(codestream[offset:], offset == h.Len && h.Metadata.Preview != nil, h, level)
	if err != nil {
		return nil, 0, err
	}

	// The sections follow the table of contents in the order of the
	// sizes. Their sum is compared with what is left of the codestream as
	// it grows, so that it cannot overflow. With a permutation, section i
	// is the one at position perm[i].
	fr, n := t.frame, len(t.sizes)
	start := offset + t.headerLen
	left := uint64(len(codestream) - start)
	stored := make([]Section, n)
	var sum uint64
	for i, size := range t.sizes {
		if uint64(size) > left-sum {
			return nil, 0, io.ErrUnexpectedEOF
		}
		stored[i] = Section{Start: start + int(sum), End: start + int(sum) + int(size)}
		sum += uint64(size)
	}
	fr.Sections = stored
	if t.perm != nil {
		fr.Sections = make([]Section, n)
		for i, p := range t.perm {
			fr.Sections[i] = stored[p]
		}
	}
	fr.End = start + int(sum)
	return fr, t.tocPos, nil
}

// ParseFrameHeader reads the frame header and the table of contents of
// the frame at the start of data, for an image with headers h, read by
// ParseHeaders for the same level, as ParseFrame reads them, without the
// sections, which data need not hold. preview reports whether the frame
// is the preview frame: the first frame, when h.Metadata.Preview is set.
// It returns the frame without its Sections and End, the bytes of data
// that the header and the table of contents take, after which the
// sections start, and the bytes of the sections together, which follow
// them, so that a reader can skip the frame without holding it.
//
// It returns the errors of ParseFrame, io.ErrUnexpectedEOF when data ends
// before the table of contents does.
func ParseFrameHeader(data []byte, preview bool, h *Headers, level int) (fr *Frame, headerLen int, sectionsLen uint64, err error) {
	t, err := readFrameTOC(data, preview, h, level)
	if err != nil {
		return nil, 0, 0, err
	}
	for _, size := range t.sizes {
		sectionsLen += uint64(size)
	}
	return t.frame, t.headerLen, sectionsLen, nil
}

// frameTOC is the frame header and the table of contents of a frame.
type frameTOC struct {
	// frame holds the header and the dimensions of the frame, and
	// whether it is the preview frame, without its sections.
	frame *Frame
	// perm is the permutation of the sections, or nil, and sizes the size
	// of each section in the order in which they are stored.
	perm  []uint32
	sizes []uint32
	// tocPos is the position, in bits after the start of the frame, at
	// which the table of contents starts, and headerLen the bytes that
	// the header and the table of contents take.
	tocPos    uint64
	headerLen int
}

// readFrameTOC reads the frame header and the table of contents at the
// start of data, of the preview frame if preview is set, for an image
// with headers h at the given level.
func readFrameTOC(data []byte, preview bool, h *Headers, level int) (*frameTOC, error) {
	limits, err := limitsOf(level)
	if err != nil {
		return nil, err
	}
	image := h.Size
	if preview {
		image = *h.Metadata.Preview
	}

	r := newBitReader(data)
	fr := &Frame{Preview: preview}
	fr.Header = readFrameHeader(r, &h.Metadata, image, preview)
	if r.err != nil {
		return nil, r.err
	}
	f := &fr.Header

	// The frame is checked against the limits of the image, so that what
	// is allocated for it later is bounded as the image is. libjxl's
	// decoder only checks that its size does not overflow; a frame can be
	// larger than the canvas, but one larger than the level allows the
	// canvas to be is unsupported rather than invalid.
	fr.Dimensions = f.dimensions()
	d := &fr.Dimensions
	uw, uh := uint64(d.UpsampledWidth), uint64(d.UpsampledHeight)
	if uw > limits.maxDimension || uh > limits.maxDimension || uw*uh > limits.maxPixels {
		return nil, UnsupportedError(fmt.Sprintf("frame of %d×%d at level %d", uw, uh, level))
	}

	// The table of contents follows the header: a bit for the permutation,
	// the permutation, zero padding, the size of each section and zero
	// padding again (Sneyers et al. 2025, Sections 9.1.2 and 9.1.3;
	// ReadToc and ReadGroupOffsets in libjxl's lib/jxl/toc.cc). The number
	// of sections follows from dimensions within the level, and each size
	// takes at least 12 bits, so the permutation and the sizes are
	// allocated only once those bits are known to be present, as ReadToc
	// checks them before each. libjxl's ReadToc also refuses more than
	// 65536 sections, which the limits of level 5 can exceed; this does
	// not.
	n := tocEntries(d, f.Passes.NumPasses)
	tocPos := r.pos
	permuted := r.bool()
	if r.err != nil {
		return nil, r.err
	}
	var perm []uint32
	if permuted {
		if n > r.remaining()/minTOCEntryBits {
			return nil, io.ErrUnexpectedEOF
		}
		if perm = readPermutation(r, n); r.err != nil {
			return nil, r.err
		}
	}
	r.zeroPadToByte()
	if r.err != nil {
		return nil, r.err
	}
	if n > r.remaining()/minTOCEntryBits {
		return nil, io.ErrUnexpectedEOF
	}
	sizes := make([]uint32, n)
	for i := range sizes {
		sizes[i] = r.u32(tocDist)
	}
	r.zeroPadToByte()
	if r.err != nil {
		return nil, r.err
	}
	return &frameTOC{frame: fr, perm: perm, sizes: sizes, tocPos: tocPos, headerLen: int(r.pos / 8)}, nil
}
