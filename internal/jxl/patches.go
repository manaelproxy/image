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

import "fmt"

// patchMode is the way a patch is blended onto a channel of a frame
// (Sneyers et al. 2025, Section 7.1.2), with the values of libjxl's
// PatchBlendMode in lib/jxl/dec_patch_dictionary.h. The modes of
// blending frames are among them (BlendingStage in libjxl's
// lib/jxl/render_pipeline/stage_blending.cc), which modeOf maps.
type patchMode uint8

const (
	// patchNone leaves the channel as it is.
	patchNone patchMode = iota
	patchReplace
	patchAdd
	patchMul
	// patchBlendAbove blends the patch over the frame by alpha, and
	// patchBlendBelow the frame over the patch.
	patchBlendAbove
	patchBlendBelow
	// patchAlphaWeightedAddAbove adds the patch, weighted by its alpha,
	// to the frame, and patchAlphaWeightedAddBelow the frame, weighted by
	// its alpha, to the patch.
	patchAlphaWeightedAddAbove
	patchAlphaWeightedAddBelow
	numPatchModes
)

// usesAlpha reports whether mode m weighs by an alpha channel.
func (m patchMode) usesAlpha() bool {
	return m == patchBlendAbove || m == patchBlendBelow || m == patchAlphaWeightedAddAbove || m == patchAlphaWeightedAddBelow
}

// usesClamp reports whether mode m clamps the alpha or the factor that it
// uses.
func (m patchMode) usesClamp() bool { return m.usesAlpha() || m == patchMul }

// modeOf returns the patchMode by which a frame blended with mode m is
// blended (BlendingStage in libjxl's
// lib/jxl/render_pipeline/stage_blending.cc).
func modeOf(m BlendMode) patchMode {
	switch m {
	case BlendAdd:
		return patchAdd
	case BlendBlend:
		return patchBlendAbove
	case BlendAlphaWeightedAdd:
		return patchAlphaWeightedAddAbove
	case BlendMul:
		return patchMul
	}
	return patchReplace
}

// A patchBlending is how a patch is blended onto one channel: its mode,
// the extra channel that is its alpha, and whether that alpha, or the
// factor of patchMul, is clamped to [0, 1].
type patchBlending struct {
	mode  patchMode
	alpha uint32
	clamp bool
}

// blendingOf returns the patchBlending of a channel of a frame blended
// as b says.
func blendingOf(b BlendingInfo) patchBlending {
	return patchBlending{mode: modeOf(b.Mode), alpha: b.AlphaChannel, clamp: b.Clamp}
}

// A patchSource is a rectangle of a reference slot that patches copy:
// the slot, and the corner, width and height of the rectangle in the
// frame that the slot holds.
type patchSource struct {
	slot                  uint32
	x0, y0, width, height uint32
}

// A patchPosition is where a patch is drawn: the top left corner of the
// rectangle of the frame onto which the rectangle of source is copied,
// an index into patchDictionary.sources.
type patchPosition struct {
	x, y   uint32
	source int
}

// A patchDictionary is what the patch dictionary of a frame codes
// (Sneyers et al. 2025, Section 7.1.2; PatchDictionary in libjxl's
// lib/jxl/dec_patch_dictionary.h): the rectangles of the reference slots
// that it copies, and each patch, in the order in which they are drawn,
// with how it is blended onto the colour channels and onto each extra
// channel, blendings[i*stride:(i+1)*stride] for the patch of index i.
type patchDictionary struct {
	sources   []patchSource
	positions []patchPosition
	blendings []patchBlending
	stride    int
}

// The contexts of the stream of a patch dictionary (the Contexts of
// libjxl's lib/jxl/patch_dictionary_internal.h).
const (
	patchNumSourcesContext = iota
	patchSlotContext
	patchSizeContext
	patchSourcePositionContext
	patchPositionContext
	patchModeContext
	patchOffsetContext
	patchCountContext
	patchAlphaContext
	patchClampContext
	numPatchContexts
)

// maxPatchArea is the most pixels that the patches of a frame draw
// together, within the frame, for each pixel of the frame. libjxl bounds
// only the number of patches, about one for each pixel, each as large as
// the frame and cheap to code, so that a few bytes would make drawing
// them take time of the square of the size of the frame. cjxl draws each
// pixel once at most.
const maxPatchArea = 16

// readPatches reads the patch dictionary of a frame, which LfGlobal codes
// first (Sneyers et al. 2025, Section 7.1.2; PatchDictionary::Decode in
// libjxl's lib/jxl/dec_patch_dictionary.cc), for patches drawn onto a
// frame d at the size at which it is coded, of an image of numExtra extra
// channels, from the frames that refs holds. The patches must lie within
// width × height pixels, that size padded to whole blocks for a VarDCT
// frame. It returns nil when it records an error.
//
// The dictionary is an entropy-coded stream: the number of rectangles of
// the reference slots, and for each its slot, its corner, its size less
// one, and the number of its patches less one; for each patch, its
// position, the first absolute and the others relative to the patch
// before, and its blending for the colour channels and each extra
// channel, the alpha channel of a mode that uses one coded when the
// image has several extra channels.
//
// As libjxl bounds them, the rectangles are at most 1024 more than a
// quarter of the pixels of the frame, and their patches four times that,
// so that what is read is bounded by the size of the frame, and the
// stride of their blendings times a bound of the patches that doubles up
// to that limit is at most four times the limit. That bound may fall
// behind the patches, which libjxl allows; more blendings than four times
// the limit are unsupported. Each rectangle must lie
// within the frame that its slot holds, which a frame kept before its
// colour transform must be, and each patch within the frame, before
// anything is kept of it. Patches that draw more than maxPatchArea times
// the pixels of the frame, within it, are unsupported.
func readPatches(r *bitReader, d *FrameDimensions, width, height uint32, numExtra int, refs *[4]reference) *patchDictionary {
	code := readEntropyCode(r, numPatchContexts, false)
	if code == nil {
		return nil
	}
	sd := newSymbolDecoder(r, code, 0)
	read := func(ctx int) uint64 { return uint64(sd.readUint(r, ctx)) }

	p := &patchDictionary{stride: numExtra + 1}
	maxSources := 1024 + uint64(width)*uint64(height)/4
	maxPatches := maxSources * 4
	maxBlendings := maxPatches * 4
	numSources := read(patchNumSourcesContext)
	if r.err != nil {
		return nil
	}
	if numSources > maxSources {
		r.invalid("%d rectangles in a patch dictionary", numSources)
		return nil
	}
	var total, area uint64
	maxArea := maxPatchArea * uint64(d.Width) * uint64(d.Height)
	next := uint64(1)
	chooseAlpha := numExtra > 1
	for range numSources {
		var src patchSource
		slot := read(patchSlotContext)
		if r.err != nil {
			return nil
		}
		if slot >= uint64(len(refs)) || refs[slot].chans == nil {
			r.invalid("patches of reference slot %d, which holds no frame", slot)
			return nil
		}
		ref := &refs[slot]
		if ref.preCT[0] == nil {
			r.invalid("patches of reference slot %d, which holds a frame kept after its colour transform", slot)
			return nil
		}
		x0, y0 := read(patchSourcePositionContext), read(patchSourcePositionContext)
		w, h := read(patchSizeContext)+1, read(patchSizeContext)+1
		if r.err != nil {
			return nil
		}
		rw, rh := uint64(ref.width), uint64(ref.height)
		if w > rw || h > rh || x0 > rw-w || y0 > rh-h {
			r.invalid("patch of %d×%d at %d, %d of a frame of %d×%d", w, h, x0, y0, rw, rh)
			return nil
		}
		src = patchSource{slot: uint32(slot), x0: uint32(x0), y0: uint32(y0), width: uint32(w), height: uint32(h)}
		count := read(patchCountContext)
		if r.err != nil {
			return nil
		}
		if count > maxPatches {
			r.invalid("%d patches of a rectangle", count+1)
			return nil
		}
		count++
		if total += count; total > maxPatches {
			r.invalid("more than %d patches", maxPatches)
			return nil
		}
		if next < total {
			next = min(next*2, maxPatches)
		}
		if next*uint64(p.stride) > maxBlendings {
			r.invalid("%d patches of %d blendings each", total, p.stride)
			return nil
		}
		// next doubles once for each rectangle, so that the patches of
		// one rectangle may hold more blendings than it bounds, which
		// libjxl stores; the package stores no more than maxBlendings.
		if total*uint64(p.stride) > maxBlendings {
			r.fail(UnsupportedError(fmt.Sprintf("patches of more than %d blendings", maxBlendings)))
			return nil
		}
		for i := range count {
			var x, y uint64
			if i == 0 {
				x, y = read(patchPositionContext), read(patchPositionContext)
			} else {
				// Each offset is checked as it is read.
				last := &p.positions[len(p.positions)-1]
				x = offset(r, sd, last.x)
				y = offset(r, sd, last.y)
			}
			if r.err != nil {
				return nil
			}
			if w > uint64(width) || h > uint64(height) || x > uint64(width)-w || y > uint64(height)-h {
				r.invalid("patch of %d×%d at %d, %d of a frame of %d×%d", w, h, x, y, width, height)
				return nil
			}
			// The part of the patch within the frame, which the padding of
			// a VarDCT frame may cut.
			if area += min(w, uint64(d.Width)-min(x, uint64(d.Width))) * min(h, uint64(d.Height)-min(y, uint64(d.Height))); area > maxArea {
				r.fail(UnsupportedError(fmt.Sprintf("patches that draw more than %d times the pixels of the frame", maxPatchArea)))
				return nil
			}
			for range p.stride {
				var b patchBlending
				mode := read(patchModeContext)
				if r.err == nil && mode >= uint64(numPatchModes) {
					r.invalid("patch blend mode %d", mode)
				}
				if r.err != nil {
					return nil
				}
				b.mode = patchMode(mode)
				if b.mode.usesAlpha() && chooseAlpha {
					alpha := read(patchAlphaContext)
					if r.err == nil && alpha >= uint64(numExtra) {
						r.invalid("patch blended by extra channel %d of %d", alpha, numExtra)
					}
					b.alpha = uint32(alpha)
				}
				if b.mode.usesClamp() {
					b.clamp = read(patchClampContext) != 0
				}
				if r.err != nil {
					return nil
				}
				p.blendings = append(p.blendings, b)
			}
			p.positions = append(p.positions, patchPosition{x: uint32(x), y: uint32(y), source: len(p.sources)})
		}
		p.sources = append(p.sources, src)
	}
	sd.checkFinalState(r)
	if r.err != nil {
		return nil
	}
	return p
}

// offset reads the offset of the coordinate of a patch from v, that of
// the patch before, and returns the coordinate, recording a FormatError
// if it is negative.
func offset(r *bitReader, d *symbolDecoder, v uint32) uint64 {
	delta := int64(unpackSigned(d.readUint(r, patchOffsetContext)))
	if r.err == nil && int64(v)+delta < 0 {
		r.invalid("patch at a negative coordinate %d", int64(v)+delta)
	}
	return uint64(int64(v) + delta)
}

// draw draws the patches of p onto a frame, whose channels, at the size
// at which the frame is coded, are color, its three colour channels
// before its colour transform, and extra, its extra channels, from the
// frames that refs holds, in their order, each blended as blender b,
// which has the information of the extra channels, blends it (the stage
// that libjxl's PassesDecoderState::PreparePipeline in
// lib/jxl/dec_cache.cc adds for patches, and PatchDictionary::AddOneRow
// in lib/jxl/dec_patch_dictionary.cc). The part of a patch outside the
// frame, in the padding of a VarDCT frame, is dropped.
func (p *patchDictionary) draw(color *[3]Plane, extra []Plane, refs *[4]reference, b *blender) {
	width, height := color[0].Width, color[0].Height
	nc := 3
	for i := range p.positions {
		pos := &p.positions[i]
		src := &p.sources[pos.source]
		ref := &refs[src.slot]
		// The extra channels of the slot follow its colour channels, one
		// for a greyscale image that is not XYB encoded and three
		// otherwise.
		refExtra := ref.chans[len(ref.chans)-len(extra):]
		b.color = p.blendings[i*p.stride]
		b.extra = p.blendings[i*p.stride+1 : (i+1)*p.stride]
		x0, y0 := int(pos.x), int(pos.y)
		x1 := min(x0+int(src.width), width)
		y1 := min(y0+int(src.height), height)
		if x0 >= x1 || y0 >= y1 {
			// The patch lies in the padding, where it draws nothing, and
			// readPatches counted none of its rows, so none is visited.
			continue
		}
		for y := y0; y < y1; y++ {
			ry := int(src.y0) + y - y0
			for x := x0; x < x1; x++ {
				ro := ry*ref.width + int(src.x0) + x - x0
				o := y*width + x
				for c := range nc {
					b.fg[c] = ref.preCT[c][ro]
					b.bg[c] = color[c].Pix[o]
				}
				for e := range extra {
					b.fg[nc+e] = refExtra[e][ro]
					b.bg[nc+e] = extra[e].Pix[o]
				}
				b.pixel()
				for c := range nc {
					color[c].Pix[o] = b.out[c]
				}
				for e := range extra {
					extra[e].Pix[o] = b.out[nc+e]
				}
			}
		}
	}
}

// checkPatchUpsampling returns a FormatError for a frame f with patches
// that upsamples its colour channels and an extra channel by different
// factors, as libjxl's decoder does (FrameDecoder::ProcessDCGlobal in
// lib/jxl/dec_frame.cc): patches are drawn onto every channel at the size
// at which the colour channels are coded.
func checkPatchUpsampling(f *FrameHeader) error {
	if f.Upsampling == 1 {
		return nil
	}
	for i, up := range f.ExtraChannelUpsampling {
		if up != f.Upsampling {
			return FormatError(fmt.Sprintf("patches in a frame that upsamples its colour by %d and extra channel %d by %d", f.Upsampling, i, up))
		}
	}
	return nil
}
