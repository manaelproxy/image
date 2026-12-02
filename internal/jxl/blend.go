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

// blend draws the frame on the canvas of img, which it fills: the frame
// at its origin, blended with the mode of each channel onto a canvas of
// zeros, and zeros where the frame does not cover it (Sneyers et al.
// 2025, Sections 3.2.4 and 9.3.2; BlendingStage in libjxl's
// lib/jxl/render_pipeline/stage_blending.cc). The canvas is the
// reference frame that the frame blends onto, which no earlier frame
// filled and which is therefore zero. The samples of the frame that land
// on the canvas are converted to floating point, blended as libjxl's
// PerformBlending in lib/jxl/blending.cc blends them, and converted to
// samples again.
func (r *renderer) blend(img *Image) {
	m := &r.h.Metadata
	// The part of the frame that lands on the canvas, in the coordinates
	// of the frame.
	fx0, fy0 := max(0, -int(r.f.X0)), max(0, -int(r.f.Y0))
	fx1 := min(r.width, img.Width-int(r.f.X0))
	fy1 := min(r.height, img.Height-int(r.f.Y0))
	n := len(r.chans)
	size := img.Width * img.Height
	var planes [][]float32
	if fx0 < fx1 && fy0 < fy1 {
		planes = make([][]float32, n)
		for c := range planes {
			planes[c] = r.plane(c, fx0, fy0, fx1, fy1)
			r.chans[c].Pix = nil
			if c < len(r.filtered) {
				r.filtered[c].Pix = nil
			}
		}
	}
	out := make([][]float32, n)
	for c := range out {
		out[c] = make([]float32, size)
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
	if planes != nil {
		w := fx1 - fx0
		for y := fy0; y < fy1; y++ {
			cy := y + int(r.f.Y0)
			for x := fx0; x < fx1; x++ {
				i := (y-fy0)*w + x - fx0
				for c := range n {
					b.fg[c] = planes[c][i]
				}
				// The canvas is zero, as b.bg stays.
				b.pixel()
				o := cy*img.Width + x + int(r.f.X0)
				for c := range n {
					out[c][o] = b.out[c]
				}
			}
		}
	}
	for c := range out {
		img.Channels[c] = fromFloat(out[c], r.bitDepth(c))
		out[c] = nil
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
