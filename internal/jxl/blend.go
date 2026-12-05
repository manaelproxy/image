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

// A compositor composites the frames of a still image as libjxl's
// decoder composites them by default, with coalescing (Sneyers et al.
// 2025, Sections 3.2.4 and 9.3.2; PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc and FrameDecoder::FinalizeFrame in
// lib/jxl/dec_frame.cc): a displayed frame is blended onto the reference
// slots that its blending info names, and a frame that can be referenced
// is kept in the slot that its header names, as blended if it is
// blended after its colour transform, and otherwise as it is decoded,
// before its colour transform if its header says so. The last frame,
// blended, is the image.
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
// are nil, since no frame is blended onto them, which FrameScan checks.
type reference struct {
	width, height int
	chans         [][]float32
}

// save keeps the frame of r in its reference slot: its extra channels if
// it is kept before its colour transform, the frame blended onto the
// canvas if it is blended, and otherwise each of its channels.
func (c *compositor) save(r *renderer, blend bool) {
	n := len(r.chans)
	ref := reference{width: r.width, height: r.height, chans: make([][]float32, n)}
	switch {
	case r.f.SaveBeforeColorTransform:
		for ch := r.numColor; ch < n; ch++ {
			ref.chans[ch] = r.plane(ch, 0, 0, r.width, r.height)
			r.chans[ch].Pix = nil
		}
	case blend:
		ref.width, ref.height = int(c.h.Size.Width), int(c.h.Size.Height)
		ref.chans = c.blend(r)
	default:
		for ch := range n {
			ref.chans[ch] = r.plane(ch, 0, 0, r.width, r.height)
			r.chans[ch].Pix = nil
			if ch < len(r.filtered) {
				r.filtered[ch].Pix = nil
			}
		}
	}
	c.refs[r.f.SaveAsReference] = ref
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
	b := blender{
		color:    r.f.Blending,
		extra:    r.f.ExtraChannelBlending,
		info:     m.ExtraChannels,
		numColor: r.numColor,
		bg:       make([]float32, n),
		fg:       make([]float32, n),
		out:      make([]float32, n),
	}
	for _, e := range m.ExtraChannels {
		b.hasAlpha = b.hasAlpha || e.Type == Alpha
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

// A blender blends a pixel of a frame, fg, onto one of the canvas, bg,
// into out, with the blending of the colour channels and of each extra
// channel of the frame.
type blender struct {
	color    BlendingInfo
	extra    []BlendingInfo
	info     []ExtraChannelInfo
	numColor int
	// hasAlpha reports whether the image has an alpha channel, without
	// which BlendBlend replaces the colour channels and
	// BlendAlphaWeightedAdd adds them.
	hasAlpha    bool
	bg, fg, out []float32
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

// alphaOf returns the sample of fg that is the alpha of a channel blended
// with b, clamped if b says so.
func (b *blender) alphaOf(info BlendingInfo) float32 {
	a := b.fg[b.numColor+int(info.AlphaChannel)]
	if info.Clamp {
		a = clamp01(a)
	}
	return a
}

// over returns the alpha of a pixel of alpha fa over one of alpha ba.
func over(fa, ba float32) float32 { return 1 - float32((1-fa)*(1-ba)) }

// pixel blends b.fg onto b.bg into b.out: the extra channels, each from
// the samples before blending, and then the colour channels, whose
// alpha blending also gives the alpha channel it uses (PerformBlending,
// PerformAlphaBlending, PerformAlphaWeightedAdd and PerformMulBlending in
// libjxl's lib/jxl/blending.cc and lib/jxl/alpha.cc). Each product is
// rounded to float32 before it is added, as libjxl, compiled without
// fused multiply-adds, rounds it.
func (b *blender) pixel() {
	nc := b.numColor
	for i, e := range b.extra {
		c := nc + i
		bg, fg := b.bg[c], b.fg[c]
		a := nc + int(e.AlphaChannel)
		switch e.Mode {
		case BlendReplace:
			b.out[c] = fg
		case BlendAdd:
			b.out[c] = bg + fg
		case BlendBlend:
			fa := b.alphaOf(e)
			switch {
			case a == c:
				b.out[c] = over(fa, b.bg[a])
			case b.info[e.AlphaChannel].AlphaAssociated:
				b.out[c] = fg + float32(bg*(1-fa))
			default:
				b.out[c] = blendStraight(fg, fa, bg, b.bg[a])
			}
		case BlendAlphaWeightedAdd:
			if a == c {
				b.out[c] = bg
			} else {
				b.out[c] = bg + float32(fg*b.alphaOf(e))
			}
		case BlendMul:
			if e.Clamp {
				fg = clamp01(fg)
			}
			b.out[c] = float32(bg * fg)
		}
	}
	a := nc + int(b.color.AlphaChannel)
	for c := range nc {
		bg, fg := b.bg[c], b.fg[c]
		switch b.color.Mode {
		case BlendReplace:
			b.out[c] = fg
		case BlendAdd:
			b.out[c] = bg + fg
		case BlendBlend:
			if !b.hasAlpha {
				b.out[c] = fg
				break
			}
			fa := b.alphaOf(b.color)
			if b.info[b.color.AlphaChannel].AlphaAssociated {
				b.out[c] = fg + float32(bg*(1-fa))
			} else {
				b.out[c] = blendStraight(fg, fa, bg, b.bg[a])
			}
			b.out[a] = over(fa, b.bg[a])
		case BlendAlphaWeightedAdd:
			if !b.hasAlpha {
				b.out[c] = bg + fg
				break
			}
			b.out[c] = bg + float32(fg*b.alphaOf(b.color))
		case BlendMul:
			if b.color.Clamp {
				fg = clamp01(fg)
			}
			b.out[c] = float32(bg * fg)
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
