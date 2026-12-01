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

import "math/bits"

// packSigned is the inverse of unpackSigned.
func packSigned(v int32) uint32 {
	if v >= 0 {
		return uint32(v) << 1
	}
	return uint32(-(int64(v)+1))<<1 | 1
}

// extensions writes the extensions field ext, with extensions of
// extensionBits bits, as metadata writes them.
func (w *bitWriter) extensions(ext uint64) {
	w.u64(ext)
	for range bits.OnesCount64(ext) {
		w.u64(extensionBits)
	}
	for range bits.OnesCount64(ext) {
		w.u(extensionBits, 0b101)
	}
}

// frameHeader writes f as the header of a frame of an image with metadata
// m whose frames are of size image by default. It writes every field that
// f signals, never the all_default bit set, from the coding that Sneyers
// et al. 2025, Section 3.2, describes and readFrameHeader reads.
func (w *bitWriter) frameHeader(f *FrameHeader, m *ImageMetadata, image Dimensions) {
	w.bool(false) // all_default
	w.u32(referenceDist, uint32(f.Type))
	w.bool(f.Encoding == Modular)
	w.u64(f.Flags)
	if !m.XYBEncoded {
		w.bool(f.ColorTransform == ColorTransformYCbCr)
	}
	useLF := f.Flags&FlagUseLFFrame != 0
	if f.ColorTransform == ColorTransformYCbCr && !useLF {
		for _, mode := range f.ChromaSubsampling {
			w.u(2, uint64(mode))
		}
	}
	if !useLF {
		w.u32(upsamplingDist, f.Upsampling)
		for i, e := range m.ExtraChannels {
			w.u32(upsamplingDist, f.ExtraChannelUpsampling[i]>>e.DimShift)
		}
	}
	if f.Encoding == Modular {
		w.u(2, uint64(f.GroupSizeShift))
	} else if f.ColorTransform == ColorTransformXYB {
		w.u(3, uint64(f.XQMScale))
		w.u(3, uint64(f.BQMScale))
	}
	if f.Type != ReferenceOnly {
		w.passes(f.Passes)
	}
	if f.Type == LFFrame {
		w.u32([4]dist{val(1), val(2), val(3), val(4)}, f.LFLevel)
	}
	partial := false
	if f.Type != LFFrame {
		w.bool(f.CustomSizeOrOrigin)
	}
	if f.CustomSizeOrOrigin {
		if f.Type.displayed() {
			w.u32(cropDist, packSigned(f.X0))
			w.u32(cropDist, packSigned(f.Y0))
			partial = f.X0 > 0 || f.Y0 > 0 ||
				int64(f.Width)+int64(f.X0) < int64(image.Width) ||
				int64(f.Height)+int64(f.Y0) < int64(image.Height)
		}
		w.u32(cropDist, f.Width)
		w.u32(cropDist, f.Height)
	}
	if f.Type.displayed() {
		n := len(m.ExtraChannels)
		w.blending(f.Blending, n, partial)
		for _, b := range f.ExtraChannelBlending {
			w.blending(b, n, partial)
		}
		if m.Animation != nil {
			w.u32([4]dist{val(0), val(1), bitsOffset(8, 0), bitsOffset(32, 0)}, f.Duration)
			if m.Animation.HaveTimecodes {
				w.u(32, uint64(f.Timecode))
			}
		}
		w.bool(f.IsLast)
	}
	if f.Type != LFFrame && !f.IsLast {
		w.u32(referenceDist, f.SaveAsReference)
	}
	switch {
	case f.Type == LFFrame:
	case f.canBeReferenced() && f.Blending.Mode == BlendReplace && !partial && f.Type.displayed(),
		f.Type == ReferenceOnly:
		w.bool(f.SaveBeforeColorTransform)
	}
	w.name(f.Name)
	w.restorationFilter(f.Filter, f.Encoding == Modular)
	w.extensions(f.Extensions)
}

func (w *bitWriter) passes(p Passes) {
	w.u32([4]dist{val(1), val(2), val(3), bitsOffset(3, 4)}, p.NumPasses)
	if p.NumPasses == 1 {
		return
	}
	w.u32([4]dist{val(0), val(1), val(2), bitsOffset(1, 3)}, uint32(len(p.Downsample)))
	for _, s := range p.Shift[:p.NumPasses-1] {
		w.u(2, uint64(s))
	}
	for _, d := range p.Downsample {
		w.u32(upsamplingDist, d)
	}
	for _, l := range p.LastPass {
		w.u32([4]dist{val(0), val(1), val(2), bitsOffset(3, 0)}, l)
	}
}

func (w *bitWriter) blending(b BlendingInfo, n int, partial bool) {
	w.u32([4]dist{val(0), val(1), val(2), bitsOffset(2, 3)}, uint32(b.Mode))
	withAlpha := n > 0 && (b.Mode == BlendBlend || b.Mode == BlendAlphaWeightedAdd)
	if withAlpha {
		w.u32([4]dist{val(0), val(1), val(2), bitsOffset(3, 3)}, b.AlphaChannel)
	}
	if withAlpha || b.Mode == BlendMul {
		w.bool(b.Clamp)
	}
	if b.Mode != BlendReplace || partial {
		w.u32(referenceDist, b.Source)
	}
}

// restorationFilter writes f, never with the all_default bit set, and
// with the custom flags set whenever a value differs from its default.
func (w *bitWriter) restorationFilter(f RestorationFilter, modular bool) {
	def := defaultRestorationFilter()
	w.bool(false) // all_default
	w.bool(f.Gaborish)
	if f.Gaborish {
		custom := f.GaborishWeights != def.GaborishWeights
		w.bool(custom)
		if custom {
			for _, c := range f.GaborishWeights {
				w.f16(c[0])
				w.f16(c[1])
			}
		}
	}
	w.u(2, uint64(f.EPFIterations))
	if f.EPFIterations > 0 {
		if !modular {
			custom := f.EPFSharpness != def.EPFSharpness
			w.bool(custom)
			if custom {
				for _, v := range f.EPFSharpness {
					w.f16(v)
				}
			}
		}
		custom := f.EPFChannelScale != def.EPFChannelScale ||
			f.EPFPass1ZeroFlush != def.EPFPass1ZeroFlush || f.EPFPass2ZeroFlush != def.EPFPass2ZeroFlush
		w.bool(custom)
		if custom {
			for _, v := range f.EPFChannelScale {
				w.f16(v)
			}
			w.f16(f.EPFPass1ZeroFlush)
			w.f16(f.EPFPass2ZeroFlush)
		}
		custom = f.EPFQuantMul != def.EPFQuantMul || f.EPFPass0SigmaScale != def.EPFPass0SigmaScale ||
			f.EPFPass2SigmaScale != def.EPFPass2SigmaScale || f.EPFBorderSADMul != def.EPFBorderSADMul
		w.bool(custom)
		if custom {
			if !modular {
				w.f16(f.EPFQuantMul)
			}
			w.f16(f.EPFPass0SigmaScale)
			w.f16(f.EPFPass2SigmaScale)
			w.f16(f.EPFBorderSADMul)
		}
		if modular {
			w.f16(f.EPFSigmaForModular)
		}
	}
	w.extensions(f.Extensions)
}

// toc writes a table of contents without a permutation for sections of
// the given sizes, with its padding.
func (w *bitWriter) toc(sizes ...uint32) {
	w.bool(false)
	w.pad()
	for _, s := range sizes {
		w.u32(tocDist, s)
	}
	w.pad()
}

// encodeFrame returns the frame header f of an image with headers h,
// followed by a table of contents and sections of the given sizes, each
// filled with its index.
func encodeFrame(f *FrameHeader, h *Headers, preview bool, sizes ...uint32) []byte {
	image := h.Size
	if preview {
		image = *h.Metadata.Preview
	}
	var w bitWriter
	w.frameHeader(f, &h.Metadata, image)
	w.toc(sizes...)
	for i, s := range sizes {
		for range s {
			w.u(8, uint64(i&0xff))
		}
	}
	return w.b
}
