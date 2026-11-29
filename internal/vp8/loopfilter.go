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

package vp8

// filterParams are the loop filter parameters of a macroblock, RFC 6386,
// Section 15.4 (calculate_filter_parameters of the reference decoder).
type filterParams struct {
	// level is the macroblock's filter level, the edge limit E of
	// Section 15.3; 0 leaves the macroblock unfiltered.
	level int
	// interior is the interior limit I.
	interior int
	// hevThreshold is the high edge variance threshold.
	hevThreshold int
}

// filterParamsFor returns the loop filter parameters of a macroblock of
// the given segment, using B_PRED or not.
//
// The reference decoder clamps the level to 0 to 63 both after the
// segment's adjustment and after the deltas of loop_filter_adj_enable;
// libwebp, and so dwebp, clamps it only at the end, which gives another
// level when the segment's adjustment leaves the range and a delta brings
// it back.
func (d *decoder) filterParamsFor(segment int, bPred bool) filterParams {
	level := min(max(d.filterLevels[segment], 0), 63)
	level += d.refDelta
	if bPred {
		level += d.modeDelta
	}
	level = min(max(level, 0), 63)
	interior := level
	if d.sharpness > 0 {
		if d.sharpness > 4 {
			interior >>= 2
		} else {
			interior >>= 1
		}
		interior = min(interior, 9-d.sharpness)
	}
	interior = max(interior, 1)
	// In a key frame, the threshold is 0 below level 15, 1 below level 40
	// and 2 from there.
	hev := 0
	if level >= 15 {
		hev++
	}
	if level >= 40 {
		hev++
	}
	return filterParams{level: level, interior: interior, hevThreshold: hev}
}

// loopFilter applies the loop filter of RFC 6386, Section 15, to the
// reconstructed frame, macroblock by macroblock in raster order. Within a
// macroblock the left edge comes first, then the vertical edges between
// its subblocks, then its top edge and the horizontal edges between its
// subblocks, Section 15.1. The edges between subblocks are filtered only
// for a macroblock whose inner is set, and edges on the border of the
// frame not at all. The simple filter applies to luma alone.
func (d *decoder) loopFilter() {
	var params [4][2]filterParams
	for s := range params {
		for b := range params[s] {
			params[s][b] = d.filterParamsFor(s, b == 1)
		}
	}
	for mby := range d.mbh {
		for mbx := range d.mbw {
			mb := &d.mbs[mby*d.mbw+mbx]
			f := &params[mb.segment][btoi(mb.yMode == predB)]
			if f.level == 0 {
				continue
			}
			if d.simpleFilter {
				d.simpleFilterMacroblock(mbx, mby, mb.inner, f)
			} else {
				d.normalFilterMacroblock(mbx, mby, mb.inner, f)
			}
		}
	}
}

func (d *decoder) simpleFilterMacroblock(mbx, mby int, inner bool, f *filterParams) {
	s := d.yStride
	off := 16*mby*s + 16*mbx
	// The thresholds of Section 15.2, from the edge limits of Section
	// 15.3: the level plus 2 on macroblock edges.
	mbLimit := 2*(f.level+2) + f.interior
	subLimit := 2*f.level + f.interior
	if mbx > 0 {
		simpleEdge(d.y, off, 1, s, mbLimit)
	}
	if inner {
		for x := 4; x < 16; x += 4 {
			simpleEdge(d.y, off+x, 1, s, subLimit)
		}
	}
	if mby > 0 {
		simpleEdge(d.y, off, s, 1, mbLimit)
	}
	if inner {
		for y := 4; y < 16; y += 4 {
			simpleEdge(d.y, off+y*s, s, 1, subLimit)
		}
	}
}

func (d *decoder) normalFilterMacroblock(mbx, mby int, inner bool, f *filterParams) {
	ys, cs := d.yStride, d.uvStride
	yOff := 16*mby*ys + 16*mbx
	cOff := 8*mby*cs + 8*mbx
	mbLimit := f.level + 2
	if mbx > 0 {
		mbEdge(d.y, yOff, 1, ys, 16, mbLimit, f)
		mbEdge(d.u, cOff, 1, cs, 8, mbLimit, f)
		mbEdge(d.v, cOff, 1, cs, 8, mbLimit, f)
	}
	if inner {
		for x := 4; x < 16; x += 4 {
			subblockEdge(d.y, yOff+x, 1, ys, 16, f)
		}
		subblockEdge(d.u, cOff+4, 1, cs, 8, f)
		subblockEdge(d.v, cOff+4, 1, cs, 8, f)
	}
	if mby > 0 {
		mbEdge(d.y, yOff, ys, 1, 16, mbLimit, f)
		mbEdge(d.u, cOff, cs, 1, 8, mbLimit, f)
		mbEdge(d.v, cOff, cs, 1, 8, mbLimit, f)
	}
	if inner {
		for y := 4; y < 16; y += 4 {
			subblockEdge(d.y, yOff+y*ys, ys, 1, 16, f)
		}
		subblockEdge(d.u, cOff+4*cs, cs, 1, 8, f)
		subblockEdge(d.v, cOff+4*cs, cs, 1, 8, f)
	}
}

// The filters below work on the pixels across an edge, at off + k*step
// for k from -4 to 3 (p3 to q3 of Section 15.2), for n positions along it,
// each along apart. Each filters a whole edge in one loop, so that every
// pixel is loaded once.

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// s8 saturates x to a signed 8-bit value, c of Section 15.2.
func s8(x int) int {
	return min(max(x, -128), 127)
}

// commonAdjust returns the adjustments of common_adjust, Section 15.2,
// for a, the filter value: f1 to subtract from q0 and f2 to add to p0.
func commonAdjust(a int) (f1, f2 int) {
	a = s8(a)
	return min(a+4, 127) >> 3, min(a+3, 127) >> 3
}

// simpleEdge applies the simple filter of Section 15.2 along a luma edge
// of 16 pixels, with the edge limit limit.
func simpleEdge(pix []uint8, off, step, along, limit int) {
	for i := range 16 {
		o := off + i*along
		p1, p0 := int(pix[o-2*step]), int(pix[o-step])
		q0, q1 := int(pix[o]), int(pix[o+step])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > limit {
			continue
		}
		f1, f2 := commonAdjust(3*(q0-p0) + s8(p1-q1))
		pix[o-step] = clamp255(p0 + f2)
		pix[o] = clamp255(q0 - f1)
	}
}

// mbEdge applies the normal filter of Section 15.3 to a macroblock edge,
// with edge limit e: where the edge varies little it adjusts 3 pixels on
// either side, and otherwise only the two next to it, using p1 and q1.
func mbEdge(pix []uint8, off, step, along, n, e int, f *filterParams) {
	limit, interior, hev := 2*e+f.interior, f.interior, f.hevThreshold
	for i := range n {
		o := off + i*along
		p3, p2, p1, p0 := int(pix[o-4*step]), int(pix[o-3*step]), int(pix[o-2*step]), int(pix[o-step])
		q0, q1, q2, q3 := int(pix[o]), int(pix[o+step]), int(pix[o+2*step]), int(pix[o+3*step])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > limit ||
			abs(p3-p2) > interior || abs(p2-p1) > interior || abs(p1-p0) > interior ||
			abs(q3-q2) > interior || abs(q2-q1) > interior || abs(q1-q0) > interior {
			continue
		}
		if abs(p1-p0) > hev || abs(q1-q0) > hev {
			f1, f2 := commonAdjust(3*(q0-p0) + s8(p1-q1))
			pix[o-step] = clamp255(p0 + f2)
			pix[o] = clamp255(q0 - f1)
			continue
		}
		w := s8(s8(p1-q1) + 3*(q0-p0))
		a := (27*w + 63) >> 7
		pix[o-step] = clamp255(p0 + a)
		pix[o] = clamp255(q0 - a)
		a = (18*w + 63) >> 7
		pix[o-2*step] = clamp255(p1 + a)
		pix[o+step] = clamp255(q1 - a)
		a = (9*w + 63) >> 7
		pix[o-3*step] = clamp255(p2 + a)
		pix[o+2*step] = clamp255(q2 - a)
	}
}

// subblockEdge applies the normal filter of Section 15.3 to an edge
// between subblocks, whose edge limit is the level: where the edge varies
// much it adjusts the two pixels next to it, using p1 and q1, and
// otherwise also p1 and q1, without using them.
func subblockEdge(pix []uint8, off, step, along, n int, f *filterParams) {
	limit, interior, hev := 2*f.level+f.interior, f.interior, f.hevThreshold
	for i := range n {
		o := off + i*along
		p3, p2, p1, p0 := int(pix[o-4*step]), int(pix[o-3*step]), int(pix[o-2*step]), int(pix[o-step])
		q0, q1, q2, q3 := int(pix[o]), int(pix[o+step]), int(pix[o+2*step]), int(pix[o+3*step])
		if abs(p0-q0)*2+abs(p1-q1)>>1 > limit ||
			abs(p3-p2) > interior || abs(p2-p1) > interior || abs(p1-p0) > interior ||
			abs(q3-q2) > interior || abs(q2-q1) > interior || abs(q1-q0) > interior {
			continue
		}
		if abs(p1-p0) > hev || abs(q1-q0) > hev {
			f1, f2 := commonAdjust(3*(q0-p0) + s8(p1-q1))
			pix[o-step] = clamp255(p0 + f2)
			pix[o] = clamp255(q0 - f1)
			continue
		}
		f1, f2 := commonAdjust(3 * (q0 - p0))
		pix[o-step] = clamp255(p0 + f2)
		pix[o] = clamp255(q0 - f1)
		a := (f1 + 1) >> 1
		pix[o-2*step] = clamp255(p1 + a)
		pix[o+step] = clamp255(q1 - a)
	}
}
