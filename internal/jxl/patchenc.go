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
	"cmp"
	"fmt"
	"math"
	"slices"
)

// Patches copy repeated content from a reference frame (Sneyers et al.
// 2025, Section 7.1.2). The still-image encoders use one fixed rule, the
// one PATENTS.md records, for a lossy frame and a lossless one alike, and
// no other: a candidate is an 8-connected component of the pixels that
// are not part of a run of one colour larger than maxPatchDim on a side,
// up to that size itself, whose every existing 8-neighbour outside it is
// one colour. Candidates match when that colour and every sample of
// their rectangles are equal. The comparison sorts them; nothing is
// hashed. A match that occurs at least twice, and whose rectangle does
// not overlap one already kept, is a patch. The rectangle is the
// component's own, with no padding. There is no tolerance, no second
// match, no merging, no estimate of the bits and no choice by the size
// of the file.
//
// The patches are packed into one reference-only Modular frame, in the
// reference slot, and the displayed frame draws them back with the blend
// that adds, after the samples they replace have been subtracted. A
// lossless image then keeps every sample. An animation is not coded this
// way: a patch taken from another frame would need the search that
// PATENTS.md records made again.

// maxPatchDim is the largest width and height of a patch. A run of one
// colour that is larger on either side is background, and so is an
// 8-connected component of the pixels that remain. The bound is fixed:
// it is not a search over sizes.
const maxPatchDim = 32

// patchReferenceSlot is the reference slot of the frame that holds the
// patches. An animation keeps its canvas in another slot.
const patchReferenceSlot = 3

// maxPatchSample is the largest absolute sample of a reference frame
// whose Modular buffers the encoder declares to be 16 bits, the bound of
// the LF samples. A reference sample past it is not coded as a patch:
// the buffer would not hold it, which is a limit of the codestream, not
// a choice by the size of the file.
const maxPatchSample = 1<<15 - 1

// maxPatchSpan is the most a channel of a reference frame may span, from
// its least sample to its greatest. A palette of a wider channel would
// ask for a buffer the transform does not size for samples of a picture.
const maxPatchSpan = 1 << 18

// A patchAt is the top left corner of one drawn copy of a patch.
type patchAt struct{ x, y int }

// A patchCand is one component that the search kept: its rectangle, and
// the colour of the pixels around it.
type patchCand struct {
	x, y, w, h int
	bg         []int32
}

// A patchUse is a patch that occurs at least twice and was packed into
// the reference frame at (refX, refY). at is every copy, the first the
// one whose samples the reference stores, in the order of the rows.
type patchUse struct {
	w, h       int
	bg         []int32
	refX, refY int
	at         []patchAt
}

// A patchSet is the patches of one image and the size of the reference
// frame that holds them.
type patchSet struct {
	uses       []patchUse
	refW, refH int
}

// encodeImagePatches returns the codestream of a lossless image whose
// repeated content encodeImage documents as patches, and the level it
// needs. ok is false, and chans is left as it was, when the image has no
// such content or a residual does not fit the reference frame; the
// caller then codes the image as a single Modular frame. opts is the
// choice EncodeModular was given, and it applies to the displayed frame.
func encodeImagePatches(h *Headers, chans []Channel, opts encodeOptions) ([]byte, int, bool, error) {
	if !patchSamples(h) {
		return nil, 0, false, nil
	}
	set := findPatches(chans)
	if set == nil {
		return nil, 0, false, nil
	}
	ref := set.residuals(chans)
	if !referenceFits(h, ref, true) || !residualsAdd(h, chans, set, 0) {
		return nil, 0, false, nil
	}
	set.subtract(chans, 0)
	out, parsed, level, err := encodeModularHeaders(h, false)
	if err != nil {
		return nil, 0, false, err
	}
	out, err = appendPatchReference(out, parsed, ref, set.refSize(), 0, false)
	if err != nil {
		return nil, 0, false, err
	}
	out, err = appendPatchedModular(out, parsed, chans, set, opts)
	if err != nil {
		return nil, 0, false, err
	}
	return out, level, true, nil
}

// encodeLossyPatches returns the codestream of a lossy image whose
// repeated content EncodeLossyImage documents as patches, at quality,
// and the level it needs. ok is false, and neither h nor chans is
// changed, when the image has no such content or a residual does not fit
// the reference frame; the caller then codes the image as a single
// VarDCT frame. The colour is subtracted in XYB, as the displayed frame
// reconstructs it, and an extra channel in the samples, which stay exact.
func encodeLossyPatches(h *Headers, chans []Channel, quality int) ([]byte, int, bool, error) {
	if !patchSamples(h) {
		return nil, 0, false, nil
	}
	set := findPatches(chans)
	if set == nil {
		return nil, 0, false, nil
	}
	nc := numColorChannels(&h.Metadata)
	ref, xyb, ok := set.xybResiduals(h, chans, nc)
	if !ok || !referenceFits(h, ref, false) || !residualsAdd(h, chans, set, nc) {
		return nil, 0, false, nil
	}
	set.subtract(chans, nc)
	m := &h.Metadata
	m.XYBEncoded = true
	// The flag is the one encodeXYBFrames sets. The reference frame is
	// Modular and shares it, so referenceFits used the same one.
	m.Modular16BitBuffers = lossyModular16(m)
	q, quant := qualityQuantizer(min(max(quality, 1), 100))
	var w bitWriter
	writeXYBHeaders(&w, h)
	out, err := appendPatchReference(w.b, h, ref, set.refSize(), 3, true)
	if err != nil {
		return nil, 0, false, err
	}
	f := vardctFrameHeader(m, h.Size)
	f.Flags = FlagPatches
	pw, err := writePatchDictionary(set.dictionary(len(m.ExtraChannels)), len(m.ExtraChannels))
	if err != nil {
		return nil, 0, false, err
	}
	var body bitWriter
	if err := writeVarDCTFrame(&body, &f, m, h.Size, xyb, chans[nc:], q, quant, pw); err != nil {
		return nil, 0, false, err
	}
	return append(out, body.b...), encodedLevel(h), true, nil
}

// patchSamples reports whether the samples of h are integers of at most
// 16 bits, the only ones the still-image encoders write, and no extra
// channel is subsampled. Anything else is coded without patches.
func patchSamples(h *Headers) bool {
	m := &h.Metadata
	if m.BitDepth.FloatingPoint || m.BitDepth.BitsPerSample == 0 || m.BitDepth.BitsPerSample > maxEncodedBits {
		return false
	}
	for _, e := range m.ExtraChannels {
		if e.BitDepth.FloatingPoint || e.BitDepth.BitsPerSample == 0 || e.BitDepth.BitsPerSample > maxEncodedBits || e.DimShift != 0 {
			return false
		}
	}
	return true
}

// findPatches returns the patches of chans, which share one size and
// have no shift, or nil when there are none. It does not change chans.
func findPatches(chans []Channel) *patchSet {
	if len(chans) == 0 {
		return nil
	}
	w, h := chans[0].Width, chans[0].Height
	if w <= 0 || h <= 0 || h > len(chans[0].Pix)/w {
		return nil
	}
	n := w * h
	for _, c := range chans {
		if c.HShift != 0 || c.VShift != 0 || c.Width != w || c.Height != h || len(c.Pix) != n {
			return nil
		}
	}
	label := make([]uint8, n)
	markLargeRuns(chans, label)
	cands := connectedPatches(chans, label)
	return packPatches(chans, cands)
}

// markLargeRuns labels each 4-connected run of one colour. A run larger
// than maxPatchDim on either side is background, label 1; a smaller run
// is label 2, the pixels an 8-connected component may join.
func markLargeRuns(chans []Channel, label []uint8) {
	w, h := chans[0].Width, chans[0].Height
	stack := make([]int, 0, 64)
	stored := make([]int, 0, maxPatchDim*maxPatchDim)
	for y := range h {
		for x := range w {
			origin := y*w + x
			if label[origin] != 0 {
				continue
			}
			stack = stack[:0]
			stored = stored[:0]
			label[origin] = 2
			stack = append(stack, origin)
			minX, maxX, minY, maxY := x, x, y, y
			big := false
			for len(stack) > 0 {
				p := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if !big {
					px, py := p%w, p/w
					minX, maxX = min(minX, px), max(maxX, px)
					minY, maxY = min(minY, py), max(maxY, py)
					if maxX-minX+1 > maxPatchDim || maxY-minY+1 > maxPatchDim {
						big = true
						label[p] = 1
						for _, q := range stored {
							label[q] = 1
						}
						for _, q := range stack {
							label[q] = 1
						}
						stored = stored[:0]
					} else {
						stored = append(stored, p)
					}
				}
				px, py := p%w, p/w
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nx, ny := px+d[0], py+d[1]
					if uint(nx) >= uint(w) || uint(ny) >= uint(h) {
						continue
					}
					j := ny*w + nx
					if label[j] != 0 || !samePixel(chans, origin, j) {
						continue
					}
					if big {
						label[j] = 1
					} else {
						label[j] = 2
					}
					stack = append(stack, j)
				}
			}
		}
	}
}

// connectedPatches returns the 8-connected components of the pixels that
// markLargeRuns left as label 2, in the order of their top left corners,
// dropping one that is larger than maxPatchDim, that has no pixel of a
// single colour around it, or whose rectangle overlaps a component
// already kept. A component that is kept is label 3.
func connectedPatches(chans []Channel, label []uint8) []patchCand {
	w, h := chans[0].Width, chans[0].Height
	occ := make([]uint8, len(label))
	stack := make([]int, 0, 64)
	stored := make([]int, 0, maxPatchDim*maxPatchDim)
	var cands []patchCand
	for y := range h {
		for x := range w {
			origin := y*w + x
			if label[origin] != 2 {
				continue
			}
			stack = stack[:0]
			stored = stored[:0]
			label[origin] = 255
			stack = append(stack, origin)
			minX, maxX, minY, maxY := x, x, y, y
			big := false
			for len(stack) > 0 {
				p := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if !big {
					px, py := p%w, p/w
					minX, maxX = min(minX, px), max(maxX, px)
					minY, maxY = min(minY, py), max(maxY, py)
					if maxX-minX+1 > maxPatchDim || maxY-minY+1 > maxPatchDim {
						big = true
						label[p] = 1
						for _, q := range stored {
							label[q] = 1
						}
						for _, q := range stack {
							label[q] = 1
						}
						stored = stored[:0]
					} else {
						stored = append(stored, p)
					}
				}
				px, py := p%w, p/w
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if dx == 0 && dy == 0 {
							continue
						}
						nx, ny := px+dx, py+dy
						if uint(nx) >= uint(w) || uint(ny) >= uint(h) {
							continue
						}
						j := ny*w + nx
						if label[j] != 2 {
							continue
						}
						if big {
							label[j] = 1
						} else {
							label[j] = 255
						}
						stack = append(stack, j)
					}
				}
			}
			if big {
				continue
			}
			bg, ok := surround(chans, label, stored)
			cw, ch := maxX-minX+1, maxY-minY+1
			if !ok || overlaps(occ, w, minX, minY, cw, ch) {
				for _, p := range stored {
					label[p] = 1
				}
				continue
			}
			for yy := minY; yy < minY+ch; yy++ {
				for xx := minX; xx < minX+cw; xx++ {
					occ[yy*w+xx] = 1
				}
			}
			for _, p := range stored {
				label[p] = 3
			}
			cands = append(cands, patchCand{x: minX, y: minY, w: cw, h: ch, bg: bg})
		}
	}
	return cands
}

// surround returns the colour of every 8-neighbour of pix that is outside
// the component, whose pixels are labeled 255, when there is at least one
// such neighbour and all of them are that one colour.
func surround(chans []Channel, label []uint8, pix []int) ([]int32, bool) {
	w := chans[0].Width
	h := chans[0].Height
	var bg []int32
	for _, p := range pix {
		px, py := p%w, p/w
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				nx, ny := px+dx, py+dy
				if uint(nx) >= uint(w) || uint(ny) >= uint(h) {
					continue
				}
				j := ny*w + nx
				if label[j] == 255 {
					continue
				}
				if bg == nil {
					bg = make([]int32, len(chans))
					for c := range chans {
						bg[c] = chans[c].Pix[j]
					}
					continue
				}
				if !sampleColour(chans, bg, j) {
					return nil, false
				}
			}
		}
	}
	return bg, bg != nil
}

// overlaps reports whether the rectangle overlaps a rectangle already
// marked in occ. Two components that are not 8-connected can still have
// rectangles that share a pixel, and subtracting both would not commute.
func overlaps(occ []uint8, stride, x, y, w, h int) bool {
	for yy := y; yy < y+h; yy++ {
		for xx := x; xx < x+w; xx++ {
			if occ[yy*stride+xx] != 0 {
				return true
			}
		}
	}
	return false
}

// packPatches groups the candidates that are equal, keeps each group that
// occurs at least twice, and packs those groups into a reference frame no
// larger than the image. The groups are packed in the order of their
// first copy, each on the current row or at the start of the next, and
// the first that does not fit ends the packing. The frame is the bounding
// rectangle of the rows that were packed.
func packPatches(chans []Channel, cands []patchCand) *patchSet {
	if len(cands) < 2 {
		return nil
	}
	slices.SortFunc(cands, func(a, b patchCand) int {
		if c := slices.Compare(a.bg, b.bg); c != 0 {
			return c
		}
		if c := cmp.Compare(a.w, b.w); c != 0 {
			return c
		}
		if c := cmp.Compare(a.h, b.h); c != 0 {
			return c
		}
		if c := compareRect(chans, a, b); c != 0 {
			return c
		}
		if c := cmp.Compare(a.y, b.y); c != 0 {
			return c
		}
		return cmp.Compare(a.x, b.x)
	})
	var groups []patchUse
	for i := 0; i < len(cands); {
		j := i + 1
		for j < len(cands) && samePatch(chans, cands[i], cands[j]) {
			j++
		}
		if j-i >= 2 {
			u := patchUse{w: cands[i].w, h: cands[i].h, bg: cands[i].bg}
			for _, c := range cands[i:j] {
				u.at = append(u.at, patchAt{c.x, c.y})
			}
			groups = append(groups, u)
		}
		i = j
	}
	if len(groups) == 0 {
		return nil
	}
	slices.SortFunc(groups, func(a, b patchUse) int {
		if c := cmp.Compare(a.at[0].y, b.at[0].y); c != 0 {
			return c
		}
		return cmp.Compare(a.at[0].x, b.at[0].x)
	})
	imgW, imgH := chans[0].Width, chans[0].Height
	x, y, rowH := 0, 0, 0
	right, bottom := 0, 0
	var uses []patchUse
	for _, g := range groups {
		if g.w > imgW || g.h > imgH {
			break
		}
		if x > 0 && x+g.w > imgW {
			y += rowH
			x, rowH = 0, 0
		}
		if y+g.h > imgH {
			break
		}
		g.refX, g.refY = x, y
		uses = append(uses, g)
		right = max(right, x+g.w)
		bottom = max(bottom, y+g.h)
		x += g.w
		rowH = max(rowH, g.h)
	}
	if len(uses) == 0 {
		return nil
	}
	return &patchSet{uses: uses, refW: right, refH: bottom}
}

// samePixel reports whether every channel holds the same sample at i
// and j.
func samePixel(chans []Channel, i, j int) bool {
	for c := range chans {
		if chans[c].Pix[i] != chans[c].Pix[j] {
			return false
		}
	}
	return true
}

// sampleColour reports whether the samples at i are bg.
func sampleColour(chans []Channel, bg []int32, i int) bool {
	for c := range chans {
		if chans[c].Pix[i] != bg[c] {
			return false
		}
	}
	return true
}

// compareRect compares the samples of the rectangles of a and b, which
// have one size, a pixel at a time and the channels of a pixel in order.
func compareRect(chans []Channel, a, b patchCand) int {
	stride := chans[0].Width
	for y := range a.h {
		for x := range a.w {
			ia := (a.y+y)*stride + a.x + x
			ib := (b.y+y)*stride + b.x + x
			for c := range chans {
				if d := cmp.Compare(chans[c].Pix[ia], chans[c].Pix[ib]); d != 0 {
					return d
				}
			}
		}
	}
	return 0
}

// samePatch reports whether a and b are the same patch: the same
// rectangle of samples on the same surrounding colour.
func samePatch(chans []Channel, a, b patchCand) bool {
	return a.w == b.w && a.h == b.h && slices.Equal(a.bg, b.bg) && compareRect(chans, a, b) == 0
}

// refSize returns the size of the reference frame.
func (s *patchSet) refSize() Dimensions {
	return Dimensions{Width: uint32(s.refW), Height: uint32(s.refH)}
}

// residuals returns the channels of the reference frame: in each packed
// rectangle, the samples of the first copy less the colour around it, and
// 0 everywhere else.
func (s *patchSet) residuals(chans []Channel) []Channel {
	out := make([]Channel, len(chans))
	for c := range out {
		out[c] = Channel{Width: s.refW, Height: s.refH, Pix: make([]int32, s.refW*s.refH)}
	}
	stride := chans[0].Width
	for _, u := range s.uses {
		src := u.at[0]
		for y := range u.h {
			for x := range u.w {
				di := (u.refY+y)*s.refW + u.refX + x
				si := (src.y+y)*stride + src.x + x
				for c := range chans {
					out[c].Pix[di] = chans[c].Pix[si] - u.bg[c]
				}
			}
		}
	}
	return out
}

// xybResiduals returns the channels of the reference frame of a lossy
// image and the XYB of chans with the patches subtracted. The reference
// holds Y, X and B − Y of the quantised residual of each colour, in the
// steps of the default LF factors, and the integer residual of each extra
// channel. ok is false when a quantised sample or B − Y does not fit in
// the channel. The planes are those linearRGB and linearToXYB give, so a
// lossless VarDCT frame would reconstruct the XYB the subtraction undoes.
func (s *patchSet) xybResiduals(h *Headers, chans []Channel, numColor int) ([]Channel, *[3]Plane, bool) {
	m := &h.Metadata
	rgb := linearRGB(m, chans[:numColor])
	linearToXYB(&rgb, m.ToneMapping.IntensityTarget)
	nExtra := len(chans) - numColor
	ref := make([]Channel, 3+nExtra)
	for c := range ref {
		ref[c] = Channel{Width: s.refW, Height: s.refH, Pix: make([]int32, s.refW*s.refH)}
	}
	stride := chans[0].Width
	for _, u := range s.uses {
		base, ok := colourXYB(m, u.bg[:numColor])
		if !ok {
			return nil, nil, false
		}
		src := u.at[0]
		for y := range u.h {
			for x := range u.w {
				si := (src.y+y)*stride + src.x + x
				var q [3]int32
				for c := range q {
					d, ok := quantDelta(rgb[c].Pix[si], base[c], defaultLFFactors[c])
					if !ok {
						return nil, nil, false
					}
					q[c] = d
				}
				bmy := int64(q[2]) - int64(q[1])
				if bmy != int64(int32(bmy)) {
					return nil, nil, false
				}
				di := (u.refY+y)*s.refW + u.refX + x
				// The stream of an XYB Modular frame is Y, X, B − Y
				// (modularXYB).
				ref[0].Pix[di] = q[1]
				ref[1].Pix[di] = q[0]
				ref[2].Pix[di] = int32(bmy)
				for e := range nExtra {
					ref[3+e].Pix[di] = chans[numColor+e].Pix[si] - u.bg[numColor+e]
				}
				for _, at := range u.at {
					oi := (at.y+y)*stride + at.x + x
					for c := range q {
						rgb[c].Pix[oi] -= float32(q[c]) * defaultLFFactors[c]
					}
				}
			}
		}
	}
	return ref, &rgb, true
}

// colourXYB returns the XYB of one pixel whose colour channels are
// samples, or false when it is not finite.
func colourXYB(m *ImageMetadata, samples []int32) ([3]float32, bool) {
	tmp := make([]Channel, len(samples))
	for c, v := range samples {
		tmp[c] = Channel{Width: 1, Height: 1, Pix: []int32{v}}
	}
	p := linearRGB(m, tmp)
	linearToXYB(&p, m.ToneMapping.IntensityTarget)
	var out [3]float32
	for c := range out {
		out[c] = p[c].Pix[0]
		if math.IsNaN(float64(out[c])) || math.IsInf(float64(out[c]), 0) {
			return out, false
		}
	}
	return out, true
}

// quantDelta returns the quantised sample of a less that of b, in steps
// of factor, the quantisation modularXYB undoes. ok is false when the
// difference is not a finite int32.
func quantDelta(a, b, factor float32) (int32, bool) {
	if factor == 0 {
		return 0, false
	}
	d := math.Round(float64(a)/float64(factor)) - math.Round(float64(b)/float64(factor))
	if math.IsNaN(d) || math.IsInf(d, 0) || d < math.MinInt32 || d > math.MaxInt32 {
		return 0, false
	}
	return int32(d), true
}

// subtract replaces each sample of chans from from on, inside every copy
// of a patch, with the colour around that patch. The colour channels of
// a lossy frame are subtracted in XYB instead, so from is the first extra
// channel there and 0 for a lossless frame.
func (s *patchSet) subtract(chans []Channel, from int) {
	if from >= len(chans) {
		return
	}
	stride := chans[0].Width
	for _, u := range s.uses {
		for _, at := range u.at {
			for y := range u.h {
				for x := range u.w {
					i := (at.y+y)*stride + at.x + x
					for c := from; c < len(chans); c++ {
						chans[c].Pix[i] = u.bg[c]
					}
				}
			}
		}
	}
}

// referenceFits reports whether every channel of the reference frame ref
// spans at most maxPatchSpan and, when the codestream declares 16-bit
// Modular buffers, lies in ±maxPatchSample. modular16 follows
// encodeModularHeaders when lossless is set and encodeXYBFrames otherwise.
func referenceFits(h *Headers, ref []Channel, lossless bool) bool {
	m := &h.Metadata
	narrow := modular16Bit(m)
	if !lossless {
		narrow = lossyModular16(m)
	}
	for i := range ref {
		if !spanFits(ref[i].Pix, narrow) {
			return false
		}
	}
	return true
}

// modular16Bit reports whether encodeModularHeaders declares 16-bit
// Modular buffers for an image of metadata m.
func modular16Bit(m *ImageMetadata) bool {
	ok := m.BitDepth.BitsPerSample <= max16BitBufferBits
	for _, e := range m.ExtraChannels {
		ok = ok && e.BitDepth.BitsPerSample <= max16BitBufferBits
	}
	return ok
}

// lossyModular16 reports whether encodeXYBFrames declares 16-bit Modular
// buffers: it starts from 16 and an extra channel of more than
// max16BitBufferBits clears the flag. The colour channels are VarDCT and
// do not enter it.
func lossyModular16(m *ImageMetadata) bool {
	ok := true
	for _, e := range m.ExtraChannels {
		ok = ok && e.BitDepth.BitsPerSample <= max16BitBufferBits
	}
	return ok
}

// spanFits reports whether pix spans at most maxPatchSpan and, when
// narrow is set, lies in ±maxPatchSample.
func spanFits(pix []int32, narrow bool) bool {
	if len(pix) == 0 {
		return true
	}
	lo, hi := int64(pix[0]), int64(pix[0])
	for _, v := range pix[1:] {
		lo = min(lo, int64(v))
		hi = max(hi, int64(v))
	}
	if hi-lo > maxPatchSpan {
		return false
	}
	return !narrow || lo >= -maxPatchSample && hi <= maxPatchSample
}

// residualsAdd reports whether adding each residual of s, from the
// channels of chans starting at from, back onto the surrounding colour
// returns the sample, through the conversion the renderer uses. A sample
// that does not is not coded as a patch: the decoded image would differ,
// which is a limit of the conversion, not a choice by the size of the
// file. The colour channels of a lossy frame are not integers and start
// at the extra channels.
func residualsAdd(h *Headers, chans []Channel, s *patchSet, from int) bool {
	if from >= len(chans) {
		return true
	}
	r := &renderer{h: h}
	stride := chans[0].Width
	nc := numColorChannels(&h.Metadata)
	for _, u := range s.uses {
		src := u.at[0]
		for y := range u.h {
			for x := range u.w {
				si := (src.y+y)*stride + src.x + x
				for c := from; c < len(chans); c++ {
					bd := h.Metadata.BitDepth
					if c >= nc {
						bd = h.Metadata.ExtraChannels[c-nc].BitDepth
					}
					if !residualAdds(r, bd, u.bg[c], chans[c].Pix[si]) {
						return false
					}
				}
			}
		}
	}
	return true
}

// residualAdds reports whether bg plus the floating-point value of
// fg − bg converts back to fg, as the renderer converts a channel of bit
// depth bd.
func residualAdds(r *renderer, bd BitDepth, bg, fg int32) bool {
	if fg < 0 || bd.FloatingPoint || bd.BitsPerSample == 0 || bd.BitsPerSample > 16 {
		return false
	}
	var src [1]int32
	var dst [1]float32
	src[0] = bg
	r.toFloat(dst[:], src[:], bd)
	sum := dst[0]
	src[0] = fg - bg
	r.toFloat(dst[:], src[:], bd)
	hi := float32(uint32(1)<<bd.BitsPerSample - 1)
	return toInt(sum+dst[0], hi) == uint16(fg)
}

// dictionary returns the patch dictionary of s. Every channel is blended
// by adding, so an extra channel is restored exactly, as the colour is.
func (s *patchSet) dictionary(numExtra int) *patchDictionary {
	d := &patchDictionary{stride: numExtra + 1}
	mode := patchBlending{mode: patchAdd}
	for i, u := range s.uses {
		d.sources = append(d.sources, patchSource{
			slot:   patchReferenceSlot,
			x0:     uint32(u.refX),
			y0:     uint32(u.refY),
			width:  uint32(u.w),
			height: uint32(u.h),
		})
		for _, at := range u.at {
			d.positions = append(d.positions, patchPosition{x: uint32(at.x), y: uint32(at.y), source: i})
			for range d.stride {
				d.blendings = append(d.blendings, mode)
			}
		}
	}
	return d
}

// appendPatchReference appends the reference-only frame of the channels
// ref, of the given size, to out. numColor is the number of colour
// channels the frame codes, or 0 for that of the image. xyb sets the
// colour transform of an XYB image, which the frame header of such an
// image does not itself code.
func appendPatchReference(out []byte, h *Headers, ref []Channel, size Dimensions, numColor int, xyb bool) ([]byte, error) {
	f := referenceHeader(&h.Metadata, h.Size, size, xyb)
	shapes, err := frameChannelsChecked(h, size, ref, numColor, true)
	if err != nil {
		return nil, err
	}
	return appendModularFrame(out, h, &f, shapes, encodeOptions{colorChannels: numColor})
}

// appendPatchedModular appends the displayed Modular frame of chans, with
// the patches of set drawn onto it, coded with the choices of opts.
func appendPatchedModular(out []byte, h *Headers, chans []Channel, set *patchSet, opts encodeOptions) ([]byte, error) {
	shapes, err := frameChannels(h, h.Size, chans)
	if err != nil {
		return nil, err
	}
	shift := uint32(opts.groupShift)
	if opts.groupShift < 0 {
		shift = chooseGroupShift(h.Size)
	}
	f := losslessFrameHeader(&h.Metadata, h.Size, shift)
	f.Flags = FlagPatches
	pw, err := writePatchDictionary(set.dictionary(len(h.Metadata.ExtraChannels)), len(h.Metadata.ExtraChannels))
	if err != nil {
		return nil, err
	}
	opts.patches = pw
	return appendModularFrame(out, h, &f, shapes, opts)
}

// referenceHeader returns the header of the reference-only frame of an
// image of metadata m and the given size that holds patches of size ref.
// It is kept before its colour transform, in patchReferenceSlot, with no
// restoration filter, so a later frame can add its samples as they are
// coded. xyb selects the XYB transform of a lossy image.
func referenceHeader(m *ImageMetadata, image, ref Dimensions, xyb bool) FrameHeader {
	f := losslessFrameHeader(m, ref, chooseGroupShift(ref))
	f.Type = ReferenceOnly
	f.IsLast = false
	f.SaveAsReference = patchReferenceSlot
	f.SaveBeforeColorTransform = true
	if ref != image {
		f.CustomSizeOrOrigin = true
	}
	if xyb {
		f.ColorTransform = ColorTransformXYB
	}
	return f
}

// writePatchDictionary writes d as the patch dictionary of a frame of an
// image of numExtra extra channels, as readPatches reads it (Sneyers et
// al. 2025, Section 7.1.2). The alpha channel of a mode that uses one is
// written only for several extra channels, and the clamp only for a mode
// that uses it. The positions of each source are those of d, in its
// order: the first absolute and each later one relative to the one
// before.
func writePatchDictionary(d *patchDictionary, numExtra int) (*bitWriter, error) {
	if d == nil {
		d = &patchDictionary{}
	}
	stride := d.stride
	if stride == 0 {
		stride = numExtra + 1
	}
	if len(d.positions) > 0 && len(d.blendings) != len(d.positions)*stride {
		return nil, fmt.Errorf("jxl: %d blendings of %d patches", len(d.blendings), len(d.positions))
	}
	byPos := make([][]patchPosition, len(d.sources))
	byBlend := make([][]patchBlending, len(d.sources))
	for i, pos := range d.positions {
		if pos.source < 0 || pos.source >= len(d.sources) {
			return nil, fmt.Errorf("jxl: patch of source %d", pos.source)
		}
		byPos[pos.source] = append(byPos[pos.source], pos)
		if stride > 0 && len(d.blendings) != 0 {
			byBlend[pos.source] = append(byBlend[pos.source], d.blendings[i*stride:(i+1)*stride]...)
		}
	}
	var syms []entropySymbol
	add := func(ctx int, v uint32) { syms = append(syms, entropySymbol{ctx: uint32(ctx), value: v}) }
	add(patchNumSourcesContext, uint32(len(d.sources)))
	for s, src := range d.sources {
		pos := byPos[s]
		if len(pos) == 0 || src.width == 0 || src.height == 0 {
			return nil, fmt.Errorf("jxl: empty patch")
		}
		add(patchSlotContext, src.slot)
		add(patchSourcePositionContext, src.x0)
		add(patchSourcePositionContext, src.y0)
		add(patchSizeContext, src.width-1)
		add(patchSizeContext, src.height-1)
		add(patchCountContext, uint32(len(pos)-1))
		blends := byBlend[s]
		for i, p := range pos {
			if i == 0 {
				add(patchPositionContext, p.x)
				add(patchPositionContext, p.y)
			} else {
				last := pos[i-1]
				add(patchOffsetContext, packSigned(int32(p.x)-int32(last.x)))
				add(patchOffsetContext, packSigned(int32(p.y)-int32(last.y)))
			}
			for _, b := range blends[i*stride : (i+1)*stride] {
				add(patchModeContext, uint32(b.mode))
				if b.mode.usesAlpha() && numExtra > 1 {
					add(patchAlphaContext, b.alpha)
				}
				if b.mode.usesClamp() {
					c := uint32(0)
					if b.clamp {
						c = 1
					}
					add(patchClampContext, c)
				}
			}
		}
	}
	w := new(bitWriter)
	if err := writeEntropyStream(w, numPatchContexts, syms, entropyOptions{}); err != nil {
		return nil, err
	}
	return w, nil
}
