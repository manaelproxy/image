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

// A compositor composites the frames of a codestream as libjxl's
// decoder composites them by default, with coalescing (Sneyers et al.
// 2025, Sections 3.2.4 and 9.3.2; PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc and FrameDecoder::FinalizeFrame in
// lib/jxl/dec_frame.cc): a displayed frame is blended onto the reference
// slots that its blending info names, and a frame that can be referenced
// is kept in the slot that its header names, as blended if it is
// blended after its colour transform, and otherwise as it is decoded,
// before its colour transform if its header says so. Each frame that is
// shown, blended, is an image: the last frame of a still image, and each
// frame of an animation that has a duration or is the last.
type compositor struct {
	h    *Headers
	refs [4]reference
	// float reports whether the image is returned with every channel in
	// floating point, as DecodeFloat returns it. The reference slots hold
	// floating-point samples either way.
	float bool
}

// A reference is what a reference slot holds: nothing, which is a canvas
// of zeros, or the samples of a frame of width × height in floating
// point, one slice for each channel of the image, the colour channels
// first. The colour channels of a frame kept before its colour transform
// are nil, since no frame is blended onto them, which FrameScan checks;
// preCT holds them instead, the three colour channels before the colour
// transform, when a later frame may draw patches from them, and is nil
// otherwise.
type reference struct {
	width, height int
	chans         [][]float32
	preCT         [3][]float32
}

// blend returns the channels of the canvas once the frame of r is blended
// onto it (Sneyers et al. 2025, Sections 3.2.4 and 9.3.2; BlendingStage
// in libjxl's lib/jxl/render_pipeline/stage_blending.cc): each channel of
// the canvas starts as that of the reference slot that the blending info
// of the channel names, from its top left corner, or as zeros for an
// empty slot, and the frame is blended onto it at its origin, with the
// mode of each channel. The part of the frame off the canvas is dropped.
// The samples of the frame that land on the canvas are converted to
// floating point, blended as libjxl's PerformBlending in
// lib/jxl/blending.cc blends them, and their channels released.
func (c *compositor) blend(r *renderer) [][]float32 {
	m := &c.h.Metadata
	width, height := int(c.h.Size.Width), int(c.h.Size.Height)
	n := len(r.chans)
	out := make([][]float32, n)
	for ch := range out {
		out[ch] = make([]float32, width*height)
		src := r.f.Blending.Source
		if ch >= r.numColor {
			src = r.f.ExtraChannelBlending[ch-r.numColor].Source
		}
		// FrameScan checked that a slot that is not empty covers the
		// canvas, and holds the colour channels of a frame kept after its
		// colour transform.
		if ref := &c.refs[src]; ref.chans != nil && ref.chans[ch] != nil {
			for y := range height {
				copy(out[ch][y*width:(y+1)*width], ref.chans[ch][y*ref.width:])
			}
		}
	}
	// The part of the frame that lands on the canvas, in the coordinates
	// of the frame.
	fx0, fy0 := max(0, -int(r.f.X0)), max(0, -int(r.f.Y0))
	fx1 := min(r.width, width-int(r.f.X0))
	fy1 := min(r.height, height-int(r.f.Y0))
	if fx0 >= fx1 || fy0 >= fy1 {
		r.release()
		return out
	}
	planes := make([][]float32, n)
	for ch := range planes {
		planes[ch] = r.plane(ch, fx0, fy0, fx1, fy1)
		r.chans[ch].Pix = nil
		if ch < len(r.filtered) {
			r.filtered[ch].Pix = nil
		}
	}
	b := newBlender(m, r.numColor)
	b.color = blendingOf(r.f.Blending)
	b.extra = make([]patchBlending, len(r.f.ExtraChannelBlending))
	for i, e := range r.f.ExtraChannelBlending {
		b.extra[i] = blendingOf(e)
	}
	w := fx1 - fx0
	for y := fy0; y < fy1; y++ {
		cy := y + int(r.f.Y0)
		for x := fx0; x < fx1; x++ {
			i := (y-fy0)*w + x - fx0
			o := cy*width + x + int(r.f.X0)
			for ch := range n {
				b.fg[ch] = planes[ch][i]
				b.bg[ch] = out[ch][o]
			}
			b.pixel()
			for ch := range n {
				out[ch][o] = b.out[ch]
			}
		}
	}
	return out
}

// release drops the channels of the frame of r.
func (r *renderer) release() {
	for ch := range r.chans {
		r.chans[ch].Pix = nil
	}
	for ch := range r.filtered {
		r.filtered[ch].Pix = nil
	}
}

// A blender blends a pixel of a frame or of a patch, fg, onto one of the
// canvas or of the frame, bg, into out, with the blending of the colour
// channels and of each extra channel (PerformBlending in libjxl's
// lib/jxl/blending.cc).
type blender struct {
	color    patchBlending
	extra    []patchBlending
	info     []ExtraChannelInfo
	numColor int
	// hasAlpha reports whether the image has an alpha channel, without
	// which the colour channels are replaced by patchBlendAbove and
	// patchBlendBelow and added by patchAlphaWeightedAddAbove and
	// patchAlphaWeightedAddBelow.
	hasAlpha    bool
	bg, fg, out []float32
}

// newBlender returns a blender of pixels of numColor colour channels and
// the extra channels of m.
func newBlender(m *ImageMetadata, numColor int) *blender {
	n := numColor + len(m.ExtraChannels)
	b := &blender{
		info:     m.ExtraChannels,
		numColor: numColor,
		bg:       make([]float32, n),
		fg:       make([]float32, n),
		out:      make([]float32, n),
	}
	for _, e := range m.ExtraChannels {
		b.hasAlpha = b.hasAlpha || e.Type == Alpha
	}
	return b
}

// clamp01 clamps v to [0, 1], leaving a NaN as it is (Clamp1 in libjxl's
// lib/jxl/base/common.h).
func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// clampIf returns v clamped to [0, 1] if clamp is set, and v otherwise.
func clampIf(v float32, clamp bool) float32 {
	if clamp {
		return clamp01(v)
	}
	return v
}

// over returns the alpha of a pixel of alpha fa over one of alpha ba.
func over(fa, ba float32) float32 { return 1 - float32((1-fa)*(1-ba)) }

// pixel blends b.fg onto b.bg into b.out: the extra channels, each from
// the samples before blending, and then the colour channels, whose
// alpha blending also gives the alpha channel it uses (PerformBlending,
// PerformAlphaBlending, PerformAlphaWeightedAdd and PerformMulBlending in
// libjxl's lib/jxl/blending.cc and lib/jxl/alpha.cc). A mode that blends
// below swaps the two: the canvas is blended onto the patch, by the alpha
// of the canvas. Each product is rounded to float32 before it is added,
// as libjxl, compiled without fused multiply-adds, rounds it.
func (b *blender) pixel() {
	nc := b.numColor
	for i, e := range b.extra {
		c := nc + i
		bg, fg := b.bg[c], b.fg[c]
		a := nc + int(e.alpha)
		switch e.mode {
		case patchNone:
			b.out[c] = bg
		case patchReplace:
			b.out[c] = fg
		case patchAdd:
			b.out[c] = bg + fg
		case patchMul:
			b.out[c] = float32(bg * clampIf(fg, e.clamp))
		case patchBlendAbove, patchBlendBelow:
			// bottom is blended under top, by the alpha of top.
			bottom, bottomA, top, topA := bg, b.bg[a], fg, b.fg[a]
			if e.mode == patchBlendBelow {
				bottom, bottomA, top, topA = fg, b.fg[a], bg, b.bg[a]
			}
			ta := clampIf(topA, e.clamp)
			switch {
			case a == c:
				b.out[c] = over(ta, bottomA)
			case b.info[e.alpha].AlphaAssociated:
				b.out[c] = top + float32(bottom*(1-ta))
			default:
				b.out[c] = blendStraight(top, ta, bottom, bottomA)
			}
		case patchAlphaWeightedAddAbove, patchAlphaWeightedAddBelow:
			// top, weighted by its alpha, is added to bottom; the alpha
			// channel, weighted by itself, is bottom's.
			bottom, top, topA := bg, fg, b.fg[a]
			if e.mode == patchAlphaWeightedAddBelow {
				bottom, top, topA = fg, bg, b.bg[a]
			}
			if a == c {
				b.out[c] = bottom
			} else {
				b.out[c] = bottom + float32(top*clampIf(topA, e.clamp))
			}
		}
	}
	a := nc + int(b.color.alpha)
	mode := b.color.mode
	if !b.hasAlpha {
		// Without an alpha channel, the modes that weigh by alpha
		// replace and add.
		switch mode {
		case patchBlendAbove, patchBlendBelow:
			mode = patchReplace
		case patchAlphaWeightedAddAbove, patchAlphaWeightedAddBelow:
			mode = patchAdd
		}
	}
	for c := range nc {
		bg, fg := b.bg[c], b.fg[c]
		switch mode {
		case patchNone:
			b.out[c] = bg
		case patchReplace:
			b.out[c] = fg
		case patchAdd:
			b.out[c] = bg + fg
		case patchMul:
			b.out[c] = float32(bg * clampIf(fg, b.color.clamp))
		case patchBlendAbove, patchBlendBelow:
			bottom, bottomA, top, topA := bg, b.bg[a], fg, b.fg[a]
			if mode == patchBlendBelow {
				bottom, bottomA, top, topA = fg, b.fg[a], bg, b.bg[a]
			}
			ta := clampIf(topA, b.color.clamp)
			if b.info[b.color.alpha].AlphaAssociated {
				b.out[c] = top + float32(bottom*(1-ta))
			} else {
				b.out[c] = blendStraight(top, ta, bottom, bottomA)
			}
			b.out[a] = over(ta, bottomA)
		case patchAlphaWeightedAddAbove:
			b.out[c] = bg + float32(fg*clampIf(b.fg[a], b.color.clamp))
		case patchAlphaWeightedAddBelow:
			b.out[c] = fg + float32(bg*clampIf(b.bg[a], b.color.clamp))
		}
	}
}

// blendStraight returns a sample fg of alpha fa blended over one, bg, of
// alpha ba, neither premultiplied: the sum of each weighted by its share
// of the alpha of the result, or 0 where that alpha is not positive.
func blendStraight(fg, fa, bg, ba float32) float32 {
	na := over(fa, ba)
	var rna float32
	if na > 0 {
		rna = 1 / na
	}
	return float32((float32(fg*fa) + float32(float32(bg*ba)*(1-fa))) * rna)
}
