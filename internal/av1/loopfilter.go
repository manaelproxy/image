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

package av1

// wrapUp applies to CurrFrame, once every tile of the frame is decoded,
// the filters of the decode frame wrapup process of Section 7.4, in its
// order: the loop filter process of Section 7.14 if loop_filter_level[
// 0 ] or loop_filter_level[ 1 ] is not 0, then the CDEF process of
// Section 7.15, which makes CdefFrame of CurrFrame, then the upscaling
// process of Section 7.16, which widens CdefFrame and CurrFrame of a
// frame that uses superres to UpscaledWidth, and then the loop
// restoration process of Section 7.17, which filters UpscaledCdefFrame
// with the samples of UpscaledCurrFrame around each stripe. The frame
// that the last of them makes takes the place of CurrFrame. CurrFrame
// before CDEF is kept and upscaled only for loop restoration, and only
// if CDEF has filtered the frame: otherwise CdefFrame is CurrFrame.
func (f *frameState) wrapUp() {
	if filtersLoop(f.hdr) {
		f.loopFilter()
	}
	curr := f.cur
	filtered := f.cdef()
	f.cur = f.upscale(f.cur)
	if !f.restores() {
		return
	}
	if filtered {
		curr = f.upscale(curr)
	} else {
		curr = f.cur
	}
	f.loopRestore(&curr)
}

// filtersLoop reports whether the decode frame wrapup process applies
// the loop filter to the frame hdr, so that the tile syntax records
// LoopfilterTxSizes for it.
func filtersLoop(hdr *FrameHeader) bool {
	return hdr.LoopFilter.Level[0] != 0 || hdr.LoopFilter.Level[1] != 0
}

// setLoopfilterTxSize records txSz as LoopfilterTxSizes over the
// transform block of plane at startX, startY in samples, as
// transform_block() does (Section 5.11.35). Planes 1 and 2 take the same
// sizes, so only luma and plane 1 are kept.
func (f *frameState) setLoopfilterTxSize(plane, startX, startY int, txSz txSize) {
	sizes := f.lfTxSizes[plane]
	stride := f.cur[plane].stride >> 2
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	for i := range h4 {
		row := sizes[(startY>>2+i)*stride+startX>>2:][:w4]
		for j := range row {
			row[j] = txSz
		}
	}
}

// loopFilter is the loop filter process of Section 7.14.1: it filters
// every vertical edge of a plane, then every horizontal one, with the
// edge loop filter process. A chroma plane whose loop_filter_level is 0
// is left as it is.
func (f *frameState) loopFilter() {
	for p := range f.numPlanes {
		if p > 0 && f.hdr.LoopFilter.Level[1+p] == 0 {
			continue
		}
		subX, subY := f.planeSubsampling(p)
		for pass := range 2 {
			for row := 0; row < f.miRows; row += 1 << subY {
				for col := 0; col < f.miCols; col += 1 << subX {
					f.filterEdge(p, pass, row, col)
				}
			}
		}
	}
}

// filterEdge is the edge loop filter process of Section 7.14.2, for the
// edge of plane in direction pass, 0 for vertical and 1 for horizontal,
// at mode info position row, col, with the filter size process of
// Section 7.14.3 and the adaptive filter strength process of Section
// 7.14.4. It filters the edges of transform blocks, but inside a skipped
// inter block, whose RefFrames[ row ][ col ][ 0 ] is not INTRA_FRAME,
// only those that are edges of the block's prediction too.
func (f *frameState) filterEdge(plane, pass, row, col int) {
	h := f.hdr
	subX, subY := f.planeSubsampling(plane)
	dx, dy := 1-pass, pass
	x, y := col*4, row*4
	row, col = row|subY, col|subX
	if x >= h.FrameWidth || y >= h.FrameHeight || pass == 0 && x == 0 || pass == 1 && y == 0 {
		return // onScreen is 0.
	}
	xP, yP := x>>subX, y>>subY
	prevRow, prevCol := row-dy<<subY, col-dx<<subX
	sizes := f.lfTxSizes[min(plane, 1)]
	stride := f.cur[plane].stride >> 2
	txSz := sizes[(row>>subY)*stride+col>>subX]
	prevTxSz := sizes[(prevRow>>subY)*stride+prevCol>>subX]
	mi := row*f.miCols + col
	planeSize := subsampledSize[f.miSizes[mi]][subX][subY]
	isIntra := f.refs == nil || f.refs[mi].refFrame[0] <= intraFrame
	var baseSize int
	if pass == 0 {
		if xP%int(txWidth[txSz]) != 0 {
			return // isTxEdge is 0.
		}
		if f.skips[mi] && !isIntra && xP%blockWidth(planeSize) != 0 {
			return // isBlockEdge is 0.
		}
		baseSize = int(min(txWidth[prevTxSz], txWidth[txSz]))
	} else {
		if yP%int(txHeight[txSz]) != 0 {
			return
		}
		if f.skips[mi] && !isIntra && yP%blockHeight(planeSize) != 0 {
			return
		}
		baseSize = int(min(txHeight[prevTxSz], txHeight[txSz]))
	}
	filterSize := min(16, baseSize)
	if plane > 0 {
		filterSize = min(8, baseSize)
	}
	lvl := f.filterLevel(row, col, plane, pass)
	if lvl == 0 {
		lvl = f.filterLevel(prevRow, prevCol, plane, pass)
		if lvl == 0 {
			return
		}
	}
	s := edgeStrength(lvl, int(h.LoopFilter.Sharpness), f.bitDepth)
	pl := &f.cur[plane]
	pos, step := yP*pl.stride+xP, dx+dy*pl.stride
	along := dy + dx*pl.stride
	for i := range 4 {
		filterSample(pl.pix, pos+i*along, step, plane > 0, filterSize, &s, f.bitDepth)
	}
}

// strength holds limit, blimit and thresh of the adaptive filter
// strength process of Section 7.14.4, shifted left by BitDepth - 8 as
// the filter mask process of Section 7.14.6.2 compares them, as limitBd,
// blimitBd and threshBd.
type strength struct{ limit, blimit, thresh int }

// edgeStrength returns limit, blimit and thresh of Section 7.14.4 for
// the level lvl and loop_filter_sharpness sharpness, at bitDepth.
func edgeStrength(lvl, sharpness, bitDepth int) strength {
	shift := 0
	switch {
	case sharpness > 4:
		shift = 2
	case sharpness > 0:
		shift = 1
	}
	limit := max(1, lvl>>shift)
	if sharpness > 0 {
		limit = min(max(lvl>>shift, 1), 9-sharpness)
	}
	sh := bitDepth - 8
	return strength{limit: limit << sh, blimit: (2*(lvl+2) + limit) << sh, thresh: lvl >> 4 << sh}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// filterSample is the sample filtering process of Section 7.14.6.1, with
// the filter mask process of Section 7.14.6.2, for the sample of s at
// pos, the first on the far side of the edge, step being the offset in
// s from one sample to the next across it, CurrFrame[ y + dy ][ x + dx
// ] for CurrFrame[ y ][ x ]. chroma is set for plane 1 or 2.
func filterSample(s []uint16, pos, step int, chroma bool, filterSize int, st *strength, bitDepth int) {
	q0, q1 := int(s[pos]), int(s[pos+step])
	p0, p1 := int(s[pos-step]), int(s[pos-2*step])
	filterLen := 16
	switch {
	case filterSize == 4:
		filterLen = 4
	case chroma:
		filterLen = 6
	case filterSize == 8:
		filterLen = 8
	}
	if absInt(p1-p0) > st.limit || absInt(q1-q0) > st.limit || absInt(p0-q0)*2+absInt(p1-q1)/2 > st.blimit {
		return
	}
	var p2, q2, p3, q3 int
	if filterLen >= 6 {
		p2, q2 = int(s[pos-3*step]), int(s[pos+2*step])
		if absInt(p2-p1) > st.limit || absInt(q2-q1) > st.limit {
			return
		}
	}
	if filterLen >= 8 {
		p3, q3 = int(s[pos-4*step]), int(s[pos+3*step])
		if absInt(p3-p2) > st.limit || absInt(q3-q2) > st.limit {
			return
		}
	}
	hevMask := absInt(p1-p0) > st.thresh || absInt(q1-q0) > st.thresh
	threshold := 1 << (bitDepth - 8)
	flatMask := filterSize >= 8 &&
		absInt(p1-p0) <= threshold && absInt(q1-q0) <= threshold &&
		absInt(p2-p0) <= threshold && absInt(q2-q0) <= threshold &&
		(filterLen < 8 || absInt(p3-p0) <= threshold && absInt(q3-q0) <= threshold)
	switch {
	case filterSize == 4 || !flatMask:
		narrowFilter(s, pos, step, hevMask, bitDepth)
	case filterSize == 8 || !flat2(s, pos, step, p0, q0, threshold):
		wideFilter(s, pos, step, chroma, 3)
	default:
		wideFilter(s, pos, step, chroma, 4)
	}
}

// flat2 is flatMask2 of the filter mask process of Section 7.14.6.2, for
// the samples p0 and q0 either side of the edge at pos.
func flat2(s []uint16, pos, step, p0, q0, threshold int) bool {
	for k := 4; k <= 6; k++ {
		if absInt(int(s[pos-(k+1)*step])-p0) > threshold || absInt(int(s[pos+k*step])-q0) > threshold {
			return false
		}
	}
	return true
}

// narrowFilter is the narrow filter process of Section 7.14.6.3.
func narrowFilter(s []uint16, pos, step int, hevMask bool, bitDepth int) {
	lo, hi := -1<<(bitDepth-1), 1<<(bitDepth-1)-1
	filter4Clamp := func(v int) int { return min(max(v, lo), hi) }
	off := 0x80 << (bitDepth - 8)
	ps1, ps0 := int(s[pos-2*step])-off, int(s[pos-step])-off
	qs0, qs1 := int(s[pos])-off, int(s[pos+step])-off
	filter := 0
	if hevMask {
		filter = filter4Clamp(ps1 - qs1)
	}
	filter = filter4Clamp(filter + 3*(qs0-ps0))
	filter1 := filter4Clamp(filter+4) >> 3
	filter2 := filter4Clamp(filter+3) >> 3
	s[pos] = uint16(filter4Clamp(qs0-filter1) + off)
	s[pos-step] = uint16(filter4Clamp(ps0+filter2) + off)
	if !hevMask {
		filter = (filter1 + 1) >> 1 // Round2( filter1, 1 )
		s[pos+step] = uint16(filter4Clamp(qs1-filter) + off)
		s[pos-2*step] = uint16(filter4Clamp(ps1+filter) + off)
	}
}

// wideFilter is the wide filter process of Section 7.14.6.4, with
// log2Size 3 or 4.
func wideFilter(s []uint16, pos, step int, chroma bool, log2Size int) {
	n, n2 := 6, 1
	if log2Size == 3 {
		if chroma {
			n = 2
		} else {
			n, n2 = 3, 0
		}
	}
	// v holds the samples from offset -(n + 1) to n, which the taps
	// clip to, and out F[ -n ] to F[ n - 1 ].
	var v [14]int
	var out [12]int
	for k := range 2*n + 2 {
		v[k] = int(s[pos+(k-n-1)*step])
	}
	for i := -n; i < n; i++ {
		t := 0
		for j := -n; j <= n; j++ {
			tap := 1
			if absInt(j) <= n2 {
				tap = 2
			}
			t += v[min(max(i+j, -(n+1)), n)+n+1] * tap
		}
		out[i+n] = (t + 1<<(log2Size-1)) >> log2Size
	}
	for i := -n; i < n; i++ {
		s[pos+i*step] = uint16(out[i+n])
	}
}
