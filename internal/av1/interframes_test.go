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

import (
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/ycbcr"
)

// interChooser is randomChooser extended to the blocks of inter frames:
// each is intra, with the choices of randomChooser, or an inter block
// predicting from a random reference frame, or a random pair of them
// where the frame allows compound prediction, with a random mode, entry
// of the motion vector stack, motion vector differences, interpolation
// filters and compound_type, or with skip mode where the frame allows
// it, a block that predicts from one perhaps with inter-intra
// prediction, OBMC or LOCALWARP, with the segment, the transform sizes
// and the levels chosen at random among those the syntax can code.
type interChooser struct{ randomChooser }

func (c *interChooser) modes(t *tileCoder) {
	h, b, r := t.f.hdr, &t.b, c.r
	c.randomChooser.modes(t)
	if h.frameIsIntra() {
		return
	}
	interSegment(r, t)
	seg := b.segmentID
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		b.isInter = h.Segmentation.FeatureData[seg][segLvlRefFrame] != intraFrame
	case h.segFeatureActive(seg, segLvlGlobalMV):
		b.isInter = true
	default:
		b.isInter = r.IntN(4) > 0
	}
	if !b.isInter {
		if b.uvMode == uvCflPred && !t.cflAllowed() {
			b.uvMode = dcPred
		}
		// The segment may have changed Lossless since randomChooser chose
		// the transform size.
		t.setSegment(b.segmentID)
		randomTxSize(r, t)
		return
	}
	b.paletteSizeY, b.paletteSizeUV, b.useFilterIntra = 0, 0, false
	if r.IntN(4) == 0 && chooseSkipMode(t) {
		interTxSize(r, t)
		return
	}
	if r.IntN(2) == 0 && chooseCompound(r, t, 64) {
		for dir := range b.interpFilter {
			b.interpFilter[dir] = InterpolationFilter(r.IntN(interpFilters))
		}
		interTxSize(r, t)
		return
	}
	forced := h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV)
	switch {
	case h.segFeatureActive(seg, segLvlRefFrame):
		b.refFrame[0] = int8(h.Segmentation.FeatureData[seg][segLvlRefFrame])
	case forced:
		b.refFrame[0] = lastFrame
	default:
		b.refFrame[0] = int8(lastFrame + r.IntN(refsPerFrame))
	}
	t.findMVStack()
	s := &t.stack
	b.yMode = nearestMV + predMode(r.IntN(4))
	if forced {
		b.yMode = globalMV
	}
	switch b.yMode {
	case newMV:
		b.refMvIdx = r.IntN(min(2, max(0, s.n-1)) + 1)
	case nearMV:
		b.refMvIdx = 1 + r.IntN(min(3, max(1, s.n-1)))
	}
	b.mv[0] = t.interPredMV(0)
	if b.yMode == newMV {
		b.mv[0] = randomMVDiff(r, t, b.mv[0], 64)
	}
	chooseInterIntra(r, t)
	chooseMotionMode(r, t)
	for dir := range b.interpFilter {
		b.interpFilter[dir] = InterpolationFilter(r.IntN(interpFilters))
	}
	interTxSize(r, t)
}

// randomMVDiff returns pred plus a random difference of up to span
// units of the motion vector precision of the frame in each component,
// one of them perhaps zero, which keeps the motion vector inside the
// range that is_mv_valid() allows.
func randomMVDiff(r *rand.Rand, t *tileCoder, pred motionVector, span int32) motionVector {
	h := t.f.hdr
	unit := int32(1)
	switch {
	case h.ForceIntegerMV:
		unit = 8
	case !h.AllowHighPrecisionMV:
		unit = 2
	}
	for {
		mv := pred
		for i := range mv {
			if r.IntN(3) > 0 {
				mv[i] += unit * (r.Int32N(2*span+1) - span)
			}
		}
		if max(mv[0], -mv[0]) < 1<<14 && max(mv[1], -mv[1]) < 1<<14 {
			return mv
		}
	}
}

// compoundPairs are the pairs of reference frames that read_ref_frames()
// can code for a compound block: the four of comp_ref_type
// UNIDIR_COMP_REFERENCE, then each of LAST_FRAME to GOLDEN_FRAME with
// each of BWDREF_FRAME to ALTREF_FRAME.
var compoundPairs = func() [][2]int8 {
	pairs := [][2]int8{{lastFrame, last2Frame}, {lastFrame, last3Frame}, {lastFrame, goldenFrame}, {bwdrefFrame, altrefFrame}}
	for ref0 := int8(lastFrame); ref0 <= goldenFrame; ref0++ {
		for ref1 := int8(bwdrefFrame); ref1 <= altrefFrame; ref1++ {
			pairs = append(pairs, [2]int8{ref0, ref1})
		}
	}
	return pairs
}()

// chooseSkipMode gives the current block, an inter block whose segment
// is chosen, skip mode if the frame and the segment that read_skip_mode()
// reads allow it, and reports whether it did: the block is skipped, of
// the segment that read_segment_id() predicts if its segment follows
// skip, and takes the reference frames of SkipModeFrame, the mode
// NEAREST_NEARESTMV and its motion vectors, and COMPOUND_AVERAGE.
func chooseSkipMode(t *tileCoder) bool {
	h, b := t.f.hdr, &t.b
	s := &h.Segmentation
	preSeg := 0
	if s.Enabled && (!s.UpdateMap || s.SegIDPreSkip) {
		preSeg = b.segmentID
	}
	if !h.SkipModePresent || blockWidth(b.miSize) < 8 || blockHeight(b.miSize) < 8 ||
		h.segFeatureActive(preSeg, segLvlSkip) || h.segFeatureActive(preSeg, segLvlRefFrame) || h.segFeatureActive(preSeg, segLvlGlobalMV) {
		return false
	}
	b.skipMode, b.skip, b.isInter = true, true, true
	if s.Enabled && s.UpdateMap && !s.SegIDPreSkip {
		id, _ := t.segmentPred()
		b.segIDPredicted = false
		t.setSegment(id)
	}
	if !t.deltasCoded() {
		b.deltaQ, b.deltaLF = 0, [frameLFCount]int{}
	}
	b.refFrame = [2]int8{int8(h.SkipModeFrame[0]), int8(h.SkipModeFrame[1])}
	t.findMVStack()
	b.yMode, b.refMvIdx, b.compoundType = nearestNearestMV, 0, compoundAverage
	b.mv = [2]motionVector{t.interPredMV(0), t.interPredMV(1)}
	return true
}

// chooseCompound gives the current block, an inter block, compound
// prediction if the frame and its segment allow it, and reports whether
// it did: a random pair of reference frames, mode, entry of the motion
// vector stack and differences of up to span units for the lists of
// NEWMV, and a compound_type of chooseCompoundType.
func chooseCompound(r *rand.Rand, t *tileCoder, span int32) bool {
	h, b := t.f.hdr, &t.b
	seg := b.segmentID
	if !h.ReferenceSelect || min(numW4[b.miSize], numH4[b.miSize]) < 2 ||
		h.segFeatureActive(seg, segLvlRefFrame) || h.segFeatureActive(seg, segLvlSkip) || h.segFeatureActive(seg, segLvlGlobalMV) {
		return false
	}
	b.refFrame = compoundPairs[r.IntN(len(compoundPairs))]
	t.findMVStack()
	s := &t.stack
	b.yMode = nearestNearestMV + predMode(r.IntN(compoundModes))
	b.refMvIdx = 0
	switch {
	case b.yMode == newNewMV:
		b.refMvIdx = r.IntN(min(2, max(0, s.n-1)) + 1)
	case hasNearMV(b.yMode):
		b.refMvIdx = 1 + r.IntN(min(3, max(1, s.n-1)))
	}
	for list := range b.mv {
		b.mv[list] = t.interPredMV(list)
		if listMode(b.yMode, list) == newMV {
			b.mv[list] = randomMVDiff(r, t, b.mv[list], span)
		}
	}
	chooseCompoundType(r, t)
	return true
}

// chooseCompoundType gives the current block, a compound block, a
// random compound_type among those that the sequence enables:
// COMPOUND_AVERAGE, COMPOUND_DISTANCE with enable_jnt_comp, and with
// enable_masked_compound COMPOUND_DIFFWTD with a random mask_type and,
// for a size that Wedge_Bits gives wedges, COMPOUND_WEDGE with a random
// wedge_index and wedge_sign.
func chooseCompoundType(r *rand.Rand, t *tileCoder) {
	seq, b := t.f.seq, &t.b
	types := []compoundType{compoundAverage}
	if seq.EnableJntComp {
		types = append(types, compoundDistance)
	}
	if seq.EnableMaskedCompound {
		types = append(types, compoundDiffWtd)
		if wedgeBits[b.miSize] > 0 {
			types = append(types, compoundWedge)
		}
	}
	b.compoundType = types[r.IntN(len(types))]
	b.wedgeIndex, b.wedgeSign, b.maskType = r.IntN(wedgeTypes), r.IntN(2), r.IntN(2)
}

// chooseInterIntra gives the current block, an inter block that
// predicts from one reference frame without skip mode, inter-intra
// prediction one time in three where the sequence enables it and the
// block is from 8 × 8 to 32 × 32 samples, with a random interintra_mode,
// and a random wedge_index for wedge_interintra one time in two.
func chooseInterIntra(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if !t.f.seq.EnableInterintraCompound || b.miSize < block8x8 || b.miSize > block32x32 || r.IntN(3) > 0 {
		return
	}
	b.interintra, b.interintraMode = true, interIntraMode(r.IntN(interIntraModes))
	b.wedgeInterintra, b.wedgeIndex = r.IntN(2) == 0, r.IntN(wedgeTypes)
}

// chooseMotionMode gives the current block, an inter block that predicts
// from one reference frame without skip mode, whose mode, motion vector
// and inter-intra prediction are chosen, a motion_mode other than SIMPLE
// one time in two where read_motion_mode() codes it, which chooseWarp
// chooses.
func chooseMotionMode(r *rand.Rand, t *tileCoder) {
	b := &t.b
	if r.IntN(2) > 0 {
		return
	}
	// The RefFrame[ 1 ] that read_ref_frames() and
	// read_interintra_mode() set.
	b.refFrame[1] = noneFrame
	if b.interintra {
		b.refFrame[1] = intraFrame
	}
	if t.readsMotionMode() {
		b.motionMode = chooseWarp(r, t)
	}
}

// chooseWarp returns OBMC or LOCALWARP, at random, for the current
// block, for which read_motion_mode() codes use_obmc or motion_mode:
// LOCALWARP only where it codes motion_mode, which the find warp samples
// process decides.
func chooseWarp(r *rand.Rand, t *tileCoder) motionMode {
	t.findWarpSamples()
	if t.allowsLocalWarp() && r.IntN(2) == 0 {
		return motionLocalWarp
	}
	return motionOBMC
}

// interSegment gives the current block of an inter frame, whose skip
// flag is chosen, a segment_id that inter_segment_id() can code: the
// predicted one where the frame does not update the map or
// seg_id_predicted is chosen, the one that read_segment_id() predicts for
// a skipped block whose segment follows skip, or a random one.
func interSegment(r *rand.Rand, t *tileCoder) {
	b, h := &t.b, t.f.hdr
	s := &h.Segmentation
	if !s.Enabled {
		return
	}
	id := r.IntN(s.LastActiveSegID + 1)
	b.segIDPredicted = false
	switch {
	case !s.UpdateMap:
		id = t.predictedSegmentID()
	case !s.SegIDPreSkip && b.skip:
		id, _ = t.segmentPred()
	case s.TemporalUpdate && r.IntN(2) == 0:
		b.segIDPredicted, id = true, t.predictedSegmentID()
	}
	t.setSegment(id)
	if s.SegIDPreSkip && h.segFeatureActive(id, segLvlSkip) {
		b.skip = true
	}
	if !t.deltasCoded() {
		b.deltaQ, b.deltaLF = 0, [frameLFCount]int{}
	}
}

// interTxSize gives the current block, an inter block, the transform
// sizes that read_block_tx_size() codes for it: a random tree where the
// frame has TX_MODE_SELECT and the block is larger than 4 × 4, neither
// skipped nor lossless, and otherwise the largest size it allows.
func interTxSize(r *rand.Rand, t *tileCoder) {
	b := &t.b
	b.txSize = maxTxSizeRect[b.miSize]
	if b.lossless {
		b.txSize = tx4x4
	}
	if t.f.hdr.TxMode != TxModeSelect || b.lossless || b.miSize == block4x4 || b.skip {
		return
	}
	maxTxSz := maxTxSizeRect[b.miSize]
	txW4, txH4 := int(txWidth[maxTxSz])>>2, int(txHeight[maxTxSz])>>2
	for row := b.miRow; row < b.miRow+int(numH4[b.miSize]); row += txH4 {
		for col := b.miCol; col < b.miCol+int(numW4[b.miSize]); col += txW4 {
			randomVarTx(r, t, row, col, maxTxSz, 0)
		}
	}
}

// writeFrameTiles writes the tiles of the frame hdr of seq with the
// tile syntax in the writing direction, the choices made by choose,
// against what in gives of the frames before it, and returns them with
// the state of the frame once the decode frame wrapup process has
// filtered it, which holds the CDFs it saves.
func writeFrameTiles(seq *SequenceHeader, hdr *FrameHeader, in *frameInputs, choose blockChooser) ([][]byte, *frameState) {
	f := newFrameState(seq, hdr)
	f.frameInputs = *in
	ti := &hdr.TileInfo
	var tiles [][]byte
	for row := range ti.TileRows {
		for col := range ti.TileCols {
			cdf := newDefaultCDFs(hdr.Quantization.BaseQIdx)
			if in.cdf != nil {
				*cdf = *in.cdf
			}
			t := newTileCoderCDFs(f, row, col, cdf)
			t.enc, t.choose = &symbolEncoder{}, choose
			t.enc.init(hdr.DisableCDFUpdate)
			t.tile()
			tiles = append(tiles, t.enc.finish())
			if !hdr.DisableFrameEndUpdateCDF && row*ti.TileCols+col == ti.ContextUpdateTileID {
				f.savedCDF = cdf
			}
		}
	}
	f.wrapUp()
	return tiles, f
}

// interStreamBuilder writes a stream that starts with a key frame and
// goes on with inter frames, each with tiles that interChooser writes
// against the frames before it, and decodes each unit as it writes it,
// so that the next frame is written against what the decoder holds.
type interStreamBuilder struct {
	tb   testing.TB
	seq  *SequenceHeader
	refs refState
	d    streamDecoder
	r    *rand.Rand
	// key is the header of the key frame that starts the stream, as
	// the parser read it.
	key   *FrameHeader
	units [][]byte
	// want holds what the frames shown decode to, and decoded what
	// streamDecoder output for them.
	want, decoded []*ycbcr.Planes
}

// interSequence returns a sequence header of frames of w × h samples
// at bitDepth, monochrome if mono, with order hints, dual filters and
// CDEF, changed by mutate if it is not nil.
func interSequence(w, h, bitDepth int, mono bool, mutate func(*SequenceHeader)) *SequenceHeader {
	planes := 3
	if mono {
		planes = 1
	}
	seq := encoderSequence(&source{width: w, height: h, numPlanes: planes})
	seq.StillPicture, seq.ReducedStillPictureHeader = false, false
	seq.ColorConfig.BitDepth = bitDepth
	seq.EnableOrderHint, seq.OrderHintBits = true, 7
	seq.EnableDualFilter, seq.EnableCDEF = true, true
	if mutate != nil {
		mutate(seq)
	}
	return seq
}

// newInterStreamBuilder returns a builder of a stream of seq that starts
// with a shown key frame whose tiles, as many as the layout of tiles
// gives, randomChooser writes with the seed seed, which the inter frames
// take too.
func newInterStreamBuilder(tb testing.TB, seq *SequenceHeader, tiles TileInfo, seed uint64) *interStreamBuilder {
	tb.Helper()
	b := &interStreamBuilder{tb: tb, seq: seq, r: rand.New(rand.NewPCG(seed, 0))}
	hdr := keyFrame(seq, testBaseQIdx)
	if seq.ColorConfig.MonoChrome {
		hdr.LoopFilter.Level[2], hdr.LoopFilter.Level[3] = 0, 0
	}
	hdr.TileInfo = tiles
	derive(seq, hdr)
	data, f := writeFrameTiles(seq, hdr, &frameInputs{}, &randomChooser{b.r})
	u := &unitBuilder{t: tb}
	u.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil).seq(seq).frame(seq, OBUHeader{}, hdr, data)
	tu := b.add(u.data)
	b.key = tu.Frames[0].Header
	b.want = append(b.want, f.output())
	return b
}

// add decodes the temporal unit data and appends it to the stream, and
// returns what the parser read of it.
func (b *interStreamBuilder) add(data []byte) *TemporalUnit {
	b.tb.Helper()
	tu, err := parseTemporalUnit(data, b.seq, &b.refs, false)
	if err != nil {
		b.tb.Fatalf("unit %d: %v", len(b.units), err)
	}
	out, err := b.d.decodeTemporalUnit(data)
	if err != nil {
		b.tb.Fatalf("unit %d: %v", len(b.units), err)
	}
	b.units = append(b.units, data)
	b.decoded = append(b.decoded, out...)
	return tu
}

// interHeader returns the header of a shown inter frame of the size and
// the tiles of the key frame that predicts from slots 0 to 6, without a
// primary reference frame and refreshing no slot, with switchable
// interpolation filters, TX_MODE_SELECT, and the frame end update of the
// CDFs. Its order hint is the number of units before it.
func (b *interStreamBuilder) interHeader() *FrameHeader {
	h := *b.key
	h.OrderHint = uint32(len(b.units)) & (1<<b.seq.OrderHintBits - 1)
	h.FrameType, h.ShowFrame, h.ShowableFrame, h.ErrorResilientMode = InterFrame, true, true, false
	h.ForceIntegerMV = false
	h.PrimaryRefFrame, h.RefreshFrameFlags, h.DisableFrameEndUpdateCDF = primaryRefNone, 0, false
	h.RefFrameIdx = [refsPerFrame]uint8{0, 1, 2, 3, 4, 5, 6}
	h.InterpolationFilter = Switchable
	h.TxMode = TxModeSelect
	return &h
}

// header writes the inter frame header h against the reference frames,
// with the order hints of the slots in an error resilient frame, the
// size of a switch frame and what its segments derive, and returns what
// the parser reads of it.
func (b *interStreamBuilder) header(h *FrameHeader) *FrameHeader {
	b.tb.Helper()
	if h.ErrorResilientMode && b.seq.EnableOrderHint {
		h.RefOrderHintPresent = true
		for i := range h.RefOrderHint {
			h.RefOrderHint[i] = b.refs.slots[i].orderHint
		}
	}
	h.FrameSizeOverride = h.FrameSizeOverride || h.FrameType == SwitchFrame
	h.Segmentation.derive()
	h.deriveLossless()
	var w bitWriter
	refs := b.refs
	obu := OBUHeader{Type: OBUFrame}
	h.write(&w, b.seq, obu, &refs)
	refs = b.refs
	hdr, err := parseUncompressedHeader(&bitReader{data: w.buf}, b.seq, obu, &refs)
	if err != nil {
		b.tb.Fatalf("unit %d: %v", len(b.units), err)
	}
	return hdr
}

// unit returns a temporal unit with the frame hdr, which the parser
// read, with tiles.
func (b *interStreamBuilder) unit(hdr *FrameHeader, tiles [][]byte) []byte {
	u := &unitBuilder{t: b.tb}
	u.obu(OBUHeader{Type: OBUTemporalDelimiter}, nil)
	refs := b.refs
	u.interFrame(b.seq, hdr, tiles, &refs)
	return u.data
}

// inter writes a temporal unit with the inter frame h, which the parser
// completes with what it derives against the reference frames as header
// writes it, and whose tiles interChooser writes, and decodes it. It
// returns the header that the parser read.
func (b *interStreamBuilder) inter(h *FrameHeader) *FrameHeader {
	b.tb.Helper()
	hdr := b.header(h)
	in, err := b.d.inputs(hdr)
	if err != nil {
		b.tb.Fatalf("unit %d: %v", len(b.units), err)
	}
	tiles, f := writeFrameTiles(b.seq, hdr, in, &interChooser{randomChooser{b.r}})
	b.add(b.unit(hdr, tiles))
	if hdr.ShowFrame {
		b.want = append(b.want, f.output())
	}
	return hdr
}
