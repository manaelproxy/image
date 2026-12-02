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

// Constants of Section 3 for the segmentation and delta syntax of a
// block.
const (
	segmentIDContexts = 3 // SEGMENT_ID_CONTEXTS
	deltaQSmall       = 3 // DELTA_Q_SMALL
	deltaLFSmall      = 3 // DELTA_LF_SMALL
	frameLFCount      = 4 // FRAME_LF_COUNT
)

// segFeatureActive is seg_feature_active_idx() of Section 5.11.14.
func (f *FrameHeader) segFeatureActive(segmentID, feature int) bool {
	return f.Segmentation.Enabled && f.Segmentation.FeatureEnabled[segmentID][feature]
}

// setSegment sets segment_id of the current block to id, and Lossless
// to LosslessArray[ id ] as intra_segment_id() of Section 5.11.8 sets
// it, with the transform size that Lossless gives the block without
// TX_MODE_SELECT. A chooser that codes a frame with segmentation calls
// it in modes, before it chooses what depends on Lossless.
func (t *tileCoder) setSegment(id int) {
	b := &t.b
	b.segmentID = id
	b.lossless = t.f.hdr.LosslessArray[id]
	// read_tx_size() (Section 5.11.15) reads nothing without
	// TX_MODE_SELECT, so that TxSize depends only on the block size and
	// Lossless; with it, read_block_tx_size() sets it once the mode info
	// is coded.
	b.txSize = maxTxSizeRect[b.miSize]
	if b.lossless {
		b.txSize = tx4x4
	}
}

// segmentPred returns the prediction of segment_id that read_segment_id(),
// Section 5.11.9, derives from the blocks above, to the left and above
// left of the current block, and the context of Section 8.3.2 with which
// segment_id is coded.
func (t *tileCoder) segmentPred() (pred, ctx int) {
	f, b := t.f, &t.b
	prevUL, prevU, prevL := -1, -1, -1
	if b.availU && b.availL {
		prevUL = int(f.segmentIDs[t.mi(b.miRow-1, b.miCol-1)])
	}
	if b.availU {
		prevU = int(f.segmentIDs[t.mi(b.miRow-1, b.miCol)])
	}
	if b.availL {
		prevL = int(f.segmentIDs[t.mi(b.miRow, b.miCol-1)])
	}
	switch {
	case prevU == -1 && prevL == -1:
		pred = 0
	case prevU == -1:
		pred = prevL
	case prevL == -1 || prevUL == prevU:
		pred = prevU
	default:
		pred = prevL
	}
	switch {
	case prevUL < 0:
		ctx = 0
	case prevUL == prevU && prevUL == prevL:
		ctx = 2
	case prevUL == prevU || prevUL == prevL || prevU == prevL:
		ctx = 1
	}
	return pred, ctx
}

// negDeinterleave is neg_deinterleave( diff, ref, max ) of Section
// 5.11.9, with n for max.
func negDeinterleave(diff, ref, n int) int {
	switch {
	case ref == 0:
		return diff
	case ref >= n-1:
		return n - diff - 1
	case 2*ref < n:
		if diff <= 2*ref {
			if diff&1 != 0 {
				return ref + (diff+1)>>1
			}
			return ref - diff>>1
		}
		return diff
	}
	if diff <= 2*(n-ref-1) {
		if diff&1 != 0 {
			return ref + (diff+1)>>1
		}
		return ref - diff>>1
	}
	return n - (diff + 1)
}

// intraSegmentID codes intra_segment_id(), Section 5.11.8, with
// read_segment_id() of Section 5.11.9, where skip is the skip flag as it
// stands, and sets segment_id and Lossless: when writing, to
// b.segmentID, which must be one that the syntax can code: the
// prediction that segmentPred gives, if skip is set.
func (t *tileCoder) intraSegmentID(skip bool) {
	b := &t.b
	if !t.f.hdr.Segmentation.Enabled {
		// block() has set segment 0.
		return
	}
	id := t.readSegmentID(skip)
	if t.err != nil {
		return
	}
	if t.enc != nil && id != b.segmentID {
		panic("av1: encoder chose a segment_id the syntax cannot code")
	}
	// When writing, the chooser has set the segment, and may have chosen
	// TxSize with it, which setSegment would set back.
	if t.dec != nil {
		t.setSegment(id)
	}
}

// readSegmentID codes read_segment_id(), Section 5.11.9, where skip is
// the skip flag as it stands, and returns segment_id: the prediction
// that segmentPred gives if skip is set, and otherwise the segment that
// it codes, b.segmentID when writing. A segment_id outside 0 to
// LastActiveSegId, which Section 6.10.8 forbids, is a FormatError.
func (t *tileCoder) readSegmentID(skip bool) int {
	b := &t.b
	s := &t.f.hdr.Segmentation
	pred, ctx := t.segmentPred()
	if skip {
		return pred
	}
	n := s.LastActiveSegID + 1
	diff := 0
	if t.enc != nil {
		for diff < maxSegments-1 && negDeinterleave(diff, pred, n) != b.segmentID {
			diff++
		}
	}
	id := negDeinterleave(t.symbol(t.cdf.segmentID[ctx][:], diff), pred, n)
	if id < 0 || id > s.LastActiveSegID {
		t.err = FormatError("segment_id past LastActiveSegId")
	}
	return id
}

// skipFlag codes read_skip() of Section 5.11.11, which sets skip without
// coding it in a segment that skips, and sets skip: when writing, to
// b.skip, which must then be set.
func (t *tileCoder) skipFlag() {
	b := &t.b
	if t.f.hdr.Segmentation.SegIDPreSkip && t.f.hdr.segFeatureActive(b.segmentID, segLvlSkip) {
		if t.enc != nil && !b.skip {
			panic("av1: encoder chose not to skip a block of a segment that skips")
		}
		b.skip = true
		return
	}
	b.skip = t.symbol(t.skipCDF(), b2i(b.skip)) == 1
}

// deltasCoded reports whether read_delta_qindex() and read_delta_lf(),
// Sections 5.11.12 and 5.11.13, code anything for the current block,
// whose skip flag is set: only in the first block of a superblock in a
// frame with delta_q_present, unless that block is the whole superblock
// and skipped.
func (t *tileCoder) deltasCoded() bool {
	return t.readDeltas && (t.b.miSize != t.f.sbSize || !t.b.skip)
}

// deltaQIndex codes read_delta_qindex(), Section 5.11.12, sets b.deltaQ
// to the delta it codes, in units of 1 << delta_q_res, and updates
// CurrentQIndex: when writing, with b.deltaQ, which must be 0 unless
// deltasCoded.
func (t *tileCoder) deltaQIndex() {
	b := &t.b
	if !t.deltasCoded() {
		if b.deltaQ != 0 {
			panic("av1: encoder chose a delta q the syntax cannot code")
		}
		return
	}
	b.deltaQ = t.deltaValue(t.cdf.deltaQ[:], b.deltaQ)
	if b.deltaQ != 0 {
		t.currentQIndex = min(max(t.currentQIndex+b.deltaQ<<t.f.hdr.DeltaQRes, 1), 255)
	}
}

// deltaLF codes read_delta_lf(), Section 5.11.13, sets b.deltaLF to the
// deltas it codes, in units of 1 << delta_lf_res, and updates DeltaLF:
// when writing, with b.deltaLF, which must be 0 unless deltasCoded with
// delta_lf_present, and past frameLfCount.
func (t *tileCoder) deltaLF() {
	b := &t.b
	h := t.f.hdr
	n := 0
	if t.deltasCoded() && h.DeltaLFPresent {
		n = 1
		if h.DeltaLFMulti {
			n = frameLFCount
			if t.f.numPlanes == 1 {
				n = frameLFCount - 2
			}
		}
	}
	for i, d := range b.deltaLF {
		if i >= n {
			if d != 0 {
				panic("av1: encoder chose a delta lf the syntax cannot code")
			}
			continue
		}
		cdf := t.cdf.deltaLF[:]
		if h.DeltaLFMulti {
			cdf = t.cdf.deltaLFMulti[i][:]
		}
		b.deltaLF[i] = t.deltaValue(cdf, d)
		if d = b.deltaLF[i]; d != 0 {
			t.deltaLFs[i] = int8(min(max(int(t.deltaLFs[i])+d<<h.DeltaLFRes, -maxLoopFilter), maxLoopFilter))
		}
	}
}

// maxDelta is the largest magnitude that delta_q_abs or delta_lf_abs
// with the remaining bits codes: (1 << 8) + 255 + 1.
const maxDelta = 1<<8 + 255 + 1

// deltaValue codes a delta of read_delta_qindex() or read_delta_lf(),
// whose syntax is the same, with the CDF cdf of delta_q_abs or
// delta_lf_abs, and returns it: reducedDeltaQIndex or
// reducedDeltaLfLevel, which is d when writing. DELTA_Q_SMALL and
// DELTA_LF_SMALL are equal.
func (t *tileCoder) deltaValue(cdf []uint16, d int) int {
	a := max(d, -d)
	if t.enc != nil && a > maxDelta {
		panic("av1: encoder chose a delta the syntax cannot code")
	}
	abs := t.symbol(cdf, min(a, deltaQSmall))
	if abs == deltaQSmall {
		// The magnitude is ( 1 << n ) + bits + 1, n from 1 to 8.
		n := 0
		if t.enc != nil {
			n = floorLog2(uint32(a - 1))
		}
		n = t.literal(3, n-1) + 1
		abs = t.literal(n, a-1-1<<n) + 1<<n + 1
	}
	if abs != 0 && t.bit(d < 0) {
		return -abs
	}
	return abs
}

// blockQIndex is get_qindex( 0, segment_id ) of Section 7.12.2 for the
// current block.
func (t *tileCoder) blockQIndex() int {
	h := t.f.hdr
	if !h.DeltaQPresent {
		return h.qindex(t.b.segmentID)
	}
	q := t.currentQIndex
	if h.segFeatureActive(t.b.segmentID, segLvlAltQ) {
		q = min(max(q+int(h.Segmentation.FeatureData[t.b.segmentID][segLvlAltQ]), 0), 255)
	}
	return q
}

// setQuantizers sets the quantizers of the current block, get_dc_quant()
// and get_ac_quant() of Section 7.12.2, after its segment_id and delta q
// are coded.
func (t *tileCoder) setQuantizers() {
	if q := t.blockQIndex(); q != t.qindex {
		t.qindex = q
		t.dcQ, t.acQ = planeQuantizers(&t.f.hdr.Quantization, q, t.f.bitDepth)
	}
}

// filterLevel is lvl of the adaptive filter strength process of Section
// 7.14.4, with the adaptive filter strength selection process of
// Section 7.14.5, for the edges of plane in direction pass, 0 for
// vertical and 1 for horizontal, of the block at mode info position
// row, col. It applies the loop filter level of the segment and the
// delta lf of the block, which decoding the tiles records, to the levels
// of loop_filter_params(), and the deltas of its reference frame and its
// mode with loop_filter_delta_enabled.
func (f *frameState) filterLevel(row, col, plane, pass int) int {
	h := f.hdr
	mi := row*f.miCols + col
	i := pass
	if plane > 0 {
		i = plane + 1
	}
	deltaLF := 0
	if f.deltaLFs != nil {
		j := 0
		if h.DeltaLFMulti {
			j = i
		}
		deltaLF = int(f.deltaLFs[mi][j])
	}
	segment := 0
	if f.segmentIDs != nil {
		segment = int(f.segmentIDs[mi])
	}
	lvl := min(max(deltaLF+int(h.LoopFilter.Level[i]), 0), maxLoopFilter)
	if feature := segLvlAltLFYV + i; h.segFeatureActive(segment, feature) {
		lvl = min(max(lvl+int(h.Segmentation.FeatureData[segment][feature]), 0), maxLoopFilter)
	}
	if h.LoopFilter.DeltaEnabled {
		nShift := lvl >> 5
		ref := int8(intraFrame)
		if f.refs != nil {
			ref = max(f.refs[mi].refFrame[0], intraFrame)
		}
		lvl += int(h.LoopFilter.RefDeltas[ref]) << nShift
		if ref != intraFrame {
			// modeType is 1 for an inter mode other than GLOBALMV and
			// GLOBAL_GLOBALMV.
			modeType := b2i(f.yModes[mi] != globalMV && f.yModes[mi] != globalGlobalMV)
			lvl += int(h.LoopFilter.ModeDeltas[modeType]) << nShift
		}
		lvl = min(max(lvl, 0), maxLoopFilter)
	}
	return lvl
}
