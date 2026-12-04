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
	"runtime"
	"sync"
	"sync/atomic"

	"manael.org/x/image/internal/ycbcr"
)

// frameState is the state of a frame that the tile syntax reads and
// updates: CurrFrame, and the arrays of Section 5.11.5 that the contexts
// of later blocks read, which hold a value for each 4 × 4 luma unit of
// the frame.
type frameState struct {
	seq *SequenceHeader
	hdr *FrameHeader
	// subX and subY are subsampling_x and subsampling_y.
	subX, subY int
	numPlanes  int
	bitDepth   int
	miRows     int
	miCols     int
	sbSize     blockSize // BLOCK_64X64 or BLOCK_128X128
	sbSize4    int       // Num_4x4_Blocks_Wide[ sbSize ]
	cur        [3]plane
	miSizes    []blockSize // MiSizes
	yModes     []predMode  // YModes
	// uvModes is UVModes, which only the intra filter type process of
	// Section 7.11.2.8 reads, so that it is kept only in a frame with
	// chroma whose sequence header sets enable_intra_edge_filter. The
	// encoder enables no edge filter, and its search keeps no copy of it.
	uvModes []predMode
	skips   []bool   // Skips
	txTypes []txType // TxTypes
	// refs is what the motion vector prediction and the inter
	// prediction read of RefFrames, IsInters, Mvs and InterpFilters, kept
	// only in an inter frame or one that allows intra block copy.
	refs []miRef
	// segmentIDs is SegmentIds, kept only in a frame with segmentation,
	// and deltaLFs is DeltaLFs, kept only in a frame with
	// delta_lf_present; without them every block is of segment 0 and
	// has no delta lf.
	segmentIDs []uint8
	deltaLFs   [][frameLFCount]int8
	// interTxSizes is InterTxSizes, kept only in a frame with
	// TX_MODE_SELECT, whose contexts of tx_depth and txfm_split read it;
	// without it every block is coded with one transform size.
	interTxSizes []txSize
	// lfTxSizes is LoopfilterTxSizes for luma and for chroma, whose two
	// planes take the same sizes, at each 4 × 4 unit of the samples of
	// the plane, kept only in a frame that the loop filter applies to.
	lfTxSizes [2][]txSize
	// cdefIdx is cdef_idx at each 64 × 64 block of luma samples, cdefCols
	// of them to a row, kept only in a frame where read_cdef() reads it.
	cdefIdx  []int8
	cdefCols int
	// lr holds the loop restoration units of each plane, which read_lr()
	// codes, kept only for a plane whose FrameRestorationType is not
	// RESTORE_NONE.
	lr [3]lrPlane
	// frameInputs holds what an inter frame reads of the frames before
	// it.
	frameInputs
	// savedCDF holds the CDFs that the tile of context_update_tile_id
	// ended with, which exit_symbol() saves for frame_end_update_cdf()
	// unless disable_frame_end_update_cdf is set (Section 8.2.4).
	savedCDF *cdfs
}

// frameInputs holds what decoding a frame reads of the frames before it,
// besides its header.
type frameInputs struct {
	// cdf holds the CDFs that load_cdfs() loads from the frame of
	// primary_ref_frame, or nil for a frame that starts with the default
	// CDFs.
	cdf *cdfs
	// refPlanes holds FrameStore of each reference frame of an inter
	// frame, by RefFrame[ 0 ] - LAST_FRAME: the frame in the slot that
	// ref_frame_idx names, RefUpscaledWidth × RefFrameHeight samples.
	refPlanes [refsPerFrame]*ycbcr.Planes
	// prevSegmentIDs is PrevSegmentIds, which load_previous_segment_ids()
	// loads, or nil where it is 0 everywhere.
	prevSegmentIDs []uint8
	// motionField is MotionFieldMvs, which the motion field estimation
	// process of Section 7.9 estimates for a frame with
	// use_ref_frame_mvs, and nil for any other frame.
	motionField *motionField
}

// newFrameState returns the state of the frame hdr before its first
// tile is decoded or encoded.
func newFrameState(seq *SequenceHeader, hdr *FrameHeader) *frameState {
	cc := &seq.ColorConfig
	f := &frameState{
		seq: seq, hdr: hdr, numPlanes: cc.NumPlanes(), bitDepth: cc.BitDepth,
		miRows: hdr.MiRows, miCols: hdr.MiCols, sbSize: block64x64,
	}
	if cc.SubsamplingX {
		f.subX = 1
	}
	if cc.SubsamplingY {
		f.subY = 1
	}
	if seq.Use128x128Superblock {
		f.sbSize = block128x128
	}
	f.sbSize4 = int(numW4[f.sbSize])
	sbCols := (f.miCols + f.sbSize4 - 1) / f.sbSize4
	sbRows := (f.miRows + f.sbSize4 - 1) / f.sbSize4
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		stride := sbCols * f.sbSize4 * 4 >> subX
		f.cur[p] = plane{pix: make([]uint16, stride*(sbRows*f.sbSize4*4>>subY)), stride: stride}
	}
	n := f.miRows * f.miCols
	f.miSizes = make([]blockSize, n)
	f.yModes = make([]predMode, n)
	if seq.EnableIntraEdgeFilter && f.numPlanes > 1 {
		f.uvModes = make([]predMode, n)
	}
	f.skips = make([]bool, n)
	f.txTypes = make([]txType, n)
	if hdr.AllowIntraBC || !hdr.frameIsIntra() {
		f.refs = make([]miRef, n)
	}
	if hdr.Segmentation.Enabled {
		f.segmentIDs = make([]uint8, n)
	}
	if hdr.DeltaLFPresent {
		f.deltaLFs = make([][frameLFCount]int8, n)
	}
	if hdr.TxMode == TxModeSelect {
		f.interTxSizes = make([]txSize, n)
	}
	if filtersLoop(hdr) {
		for p := range min(f.numPlanes, 2) {
			f.lfTxSizes[p] = make([]txSize, len(f.cur[p].pix)>>4)
		}
	}
	if readsCDEF(seq, hdr) {
		f.cdefCols = (f.miCols + cdefSize4 - 1) / cdefSize4
		f.cdefIdx = make([]int8, f.cdefCols*((f.miRows+cdefSize4-1)/cdefSize4))
	}
	f.initRestoration()
	return f
}

// planeSubsampling returns subX and subY of Section 5.11.33 for plane.
func (f *frameState) planeSubsampling(plane int) (subX, subY int) {
	if plane == 0 {
		return 0, 0
	}
	return f.subX, f.subY
}

// blockChooser makes the choices that the syntax leaves to the encoder.
type blockChooser interface {
	// partition returns the partition of the block of size bSize at
	// mode info position r, c, which must be one that decode_partition()
	// can code there, as validPartition reports, and whether it has
	// coded the block with it already, as a search may while t.est is
	// set: a block it has coded is one whose state and t.bits are those
	// that coding it leaves, and the syntax codes nothing more for it.
	// It reports a block coded only while t.est is set.
	partition(t *tileCoder, r, c int, bSize blockSize, hasRows, hasCols bool) (partition, bool)
	// modes sets the skip flag and the modes of t.b, whose position,
	// size, availability and transform size are set, to values that
	// intra_frame_mode_info() or inter_frame_mode_info() can code for it,
	// and in a frame with segmentation or delta q its segment_id, with
	// setSegment, seg_id_predicted where the syntax codes it, and its
	// deltas. Of an inter block of an inter frame it sets is_inter,
	// RefFrame[ 0 ], YMode, RefMvIdx, the motion vector of NEWMV and
	// the interpolation filters. In a frame with TX_MODE_SELECT, after
	// the segment, it may set TxSize to one that tx_depth codes, and for
	// an inter block that is neither skipped nor lossless, it sets
	// InterTxSizes over the block, with setInterTxSizes, to the transform
	// sizes of a tree that read_var_tx_size() codes. A chooser that
	// predicts the block here does so only in a frame without them,
	// since the quantizers of the block are set only once they are
	// coded. It may predict and
	// reconstruct the block to choose them, setting t.blockDecoded back
	// with clearDecoded, with t.trial set while it reconstructs. While t.est
	// is set, it may set t.b.reconstructed, if the block is not skipped
	// and it has left CurrFrame holding the reconstruction of the block
	// with those modes and the levels that quantize will give.
	modes(t *tileCoder)
	// quantize chooses the coefficients of the transform block of plane
	// of size txSz at x, y in samples in a block that is not skipped,
	// whose prediction CurrFrame holds: it returns one of types, the
	// transform types the block can code it with, and sets quant to the
	// levels, laid out as Quant, each at most maxLevel in magnitude.
	quantize(t *tileCoder, plane, x, y int, txSz txSize, types []txType, quant []int32) txType
}

// validPartition reports whether decode_partition() can code the
// partition p of a block of size bSize, as Section 5.11.4 reads it.
func validPartition(p partition, bSize blockSize, hasRows, hasCols bool) bool {
	switch {
	case bSize < block8x8:
		return p == partitionNone
	case hasRows && hasCols:
		switch bSize {
		case block8x8:
			return p <= partitionSplit
		case block128x128:
			return p < partitionHorz4
		}
		return p < numPartitions
	case hasCols:
		return p == partitionSplit || p == partitionHorz
	case hasRows:
		return p == partitionSplit || p == partitionVert
	}
	return p == partitionSplit
}

// block holds the syntax elements and variables of the block that the
// tile syntax is coding.
type block struct {
	miRow, miCol int
	miSize       blockSize
	hasChroma    bool
	// availU and availL are AvailU and AvailL, and availUChroma and
	// availLChroma AvailUChroma and AvailLChroma.
	availU, availL             bool
	availUChroma, availLChroma bool
	skip                       bool
	lossless                   bool
	// segmentID is segment_id, and deltaQ and deltaLF are the deltas
	// that read_delta_qindex() and read_delta_lf() code for the block,
	// reducedDeltaQIndex and each reducedDeltaLfLevel, or 0 where they
	// code none.
	segmentID int
	deltaQ    int
	deltaLF   [frameLFCount]int
	// cdefIdx is the cdef_idx in force for the block, which
	// read_cdef() codes in the first block of a 64 × 64 block of luma
	// samples that is not skipped, or 0 where it codes none.
	cdefIdx                   int
	yMode, uvMode             predMode
	angleDeltaY, angleDeltaUV int
	// cflAlphaU and cflAlphaV are CflAlphaU and CflAlphaV, for a block
	// whose uvMode is UV_CFL_PRED.
	cflAlphaU, cflAlphaV int
	// useFilterIntra and filterIntraMode are use_filter_intra and
	// filter_intra_mode.
	useFilterIntra  bool
	filterIntraMode filterIntraMode
	// useIntrabc is use_intrabc, and isInter is is_inter, which in an
	// intra frame is use_intrabc. refFrame is RefFrame, INTRA_FRAME and
	// NONE but for an inter block of an inter frame, and mv is Mv, the
	// motion vectors of an inter block by list, of which only the first
	// is set unless the block is compound.
	useIntrabc bool
	isInter    bool
	refFrame   [2]int8
	mv         [2]motionVector
	// skipMode is skip_mode, and compGroupIdx and compoundIdx are
	// comp_group_idx and compound_idx: of a compound block, 0 and 1 for
	// COMPOUND_AVERAGE, 0 and 0 for COMPOUND_DISTANCE, and 1 and 1 for
	// a mask.
	skipMode                  bool
	compGroupIdx, compoundIdx int
	// interintra, interintraMode and wedgeInterintra are interintra,
	// interintra_mode and wedge_interintra, of a block with inter-intra
	// prediction, whose RefFrame[ 1 ] is INTRA_FRAME.
	interintra      bool
	interintraMode  interIntraMode
	wedgeInterintra bool
	// compoundType is compound_type, of an inter block, and wedgeIndex,
	// wedgeSign and maskType are wedge_index, wedge_sign and mask_type,
	// for COMPOUND_WEDGE and COMPOUND_DIFFWTD. When writing, the
	// compound_type of a compound block is the one the chooser set.
	compoundType                    compoundType
	wedgeIndex, wedgeSign, maskType int
	// motionMode is motion_mode, which read_motion_mode() sets for an
	// inter block of an inter frame, and is SIMPLE for the others. When
	// writing, it is the one the chooser set.
	motionMode motionMode
	// refMvIdx is RefMvIdx, interpFilter is interp_filter by dir, and
	// segIDPredicted is seg_id_predicted, which the writing direction
	// codes where the syntax codes it.
	refMvIdx       int
	interpFilter   [2]InterpolationFilter
	segIDPredicted bool
	// paletteSizeY and paletteSizeUV are PaletteSizeY and PaletteSizeUV,
	// and paletteColors holds palette_colors_y, palette_colors_u and
	// palette_colors_v. paletteDeltaV asks the writing direction to code
	// the V colours as deltas, if their range allows it.
	paletteSizeY, paletteSizeUV int
	paletteColors               [3][paletteColors]uint16
	paletteDeltaV               bool
	txSize                      txSize
	// reconstructed is set while the encoder estimates a block that is
	// not skipped and whose reconstruction CurrFrame already holds, since
	// the chooser made it to choose the block's modes and levels: its
	// transform blocks are neither predicted nor reconstructed again, as
	// with tileCoder.reconstructed.
	reconstructed bool
}

// intraDir is the intraDir of the CDF selection process of Section 8.3.2
// for intra_tx_type: the mode whose CDFs code the transform type of a
// luma transform block of b.
func (b *block) intraDir() predMode {
	if b.useFilterIntra {
		return filterIntraModeToIntraDir[b.filterIntraMode]
	}
	return b.yMode
}

// tileCoder codes the syntax of one tile, decode_tile() of Section
// 5.11.2, in either direction: it reads the symbols with dec, or writes
// with enc the values that choose gives. Both directions reconstruct the
// frame as the decoding process does, so that the encoder predicts from
// what the decoder will hold.
type tileCoder struct {
	f      *frameState
	dec    *symbolDecoder
	enc    *symbolEncoder
	choose blockChooser
	// cdf holds the CDFs the tile is coded with, which the symbol coder
	// adapts.
	cdf *cdfs
	// The tile, in mode info units: MiRowStart, MiRowEnd, MiColStart
	// and MiColEnd.
	miRowStart, miRowEnd, miColStart, miColEnd int
	// blockDecoded is BlockDecoded for the current superblock, with
	// indices offset by one so that -1 is 0.
	blockDecoded [3][32 + 2][32 + 2]bool
	b            block
	// maxLumaW and maxLumaH are MaxLumaW and MaxLumaH, the extent of the
	// last luma transform block, which chroma from luma reads.
	maxLumaW, maxLumaH int
	// currentQIndex is CurrentQIndex, and deltaLFs is DeltaLF.
	// readDeltas is ReadDeltas, which is set at the start of each
	// superblock of a frame with delta_q_present. qindex is
	// get_qindex( 0, segment_id ) of Section 7.12.2 for the current
	// block, and dcQ and acQ are get_dc_quant() and get_ac_quant() for
	// each plane at it.
	currentQIndex int
	deltaLFs      [frameLFCount]int8
	readDeltas    bool
	qindex        int
	dcQ, acQ      [3]int32
	// refLrWiener and refSgrXqd are RefLrWiener and RefSgrXqd, by plane,
	// the coefficients of the last restoration unit of the tile that
	// coded them, which read_lr_unit() codes those of the next against.
	refLrWiener [3][2][wienerCoeffs]int8
	refSgrXqd   [3][2]int8
	// err is the first error the decoding direction finds; the syntax
	// stops at it.
	err error
	// trace, if not nil, records every symbol coded, in both directions,
	// for tests.
	trace *[]int
	// levels, if not nil, records the levels of every transform block
	// whose coefficients are coded, laid out as Quant: those the encoder
	// chose, or those read, for tests.
	levels *[]int32
	// uses, if not nil, counts the blocks that use the intra prediction
	// tools it counts, for tests.
	uses *intraToolUse
	// colorMap holds ColorMapY and ColorMapUV of the current block, in
	// rows of paletteMapStride: those that palette_tokens() reads, or
	// those that the chooser sets for it to write.
	colorMap [2][paletteMapStride * 64]uint8
	// abovePalette and leftPalette are PaletteSizes and PaletteColors of
	// the blocks above and to the left, for the luma and the chroma
	// palette: those of the last block coded over each column, and over
	// each row, of mode info units. They are kept only in a frame that
	// allows the screen content tools.
	abovePalette, leftPalette [2][]paletteContext
	// interBuf holds the intermediate array of the block inter
	// prediction process, for a block of up to 128 × 128 samples; it is
	// allocated only in an inter frame or one that allows intra block
	// copy.
	interBuf []int32
	// predBuf holds preds of the inter prediction process of a compound
	// block, by list, allocated for the largest block at its first
	// compound block.
	predBuf [2][]int32
	// mask is Mask of the inter prediction process, in rows of
	// maskStride: a wedge of wedgeMaskTable, or maskBuf, which holds the
	// mask of COMPOUND_DIFFWTD or COMPOUND_INTRA, allocated for the
	// largest block at the first block that needs it.
	mask       []uint8
	maskStride int
	maskBuf    []uint8
	// stack is the state of the find MV stack process for the current
	// block, and warp that of the find warp samples process.
	stack refStack
	warp  warpSamples
	// localWarp is LocalWarpParams of a block of motion_mode LOCALWARP,
	// which the warp estimation process sets before its prediction,
	// localShear the shears that the setup shear process derives from
	// them, and localValid LocalValid, which both set.
	localWarp  [6]int32
	localShear shear
	localValid bool
	// aboveRef and leftRef are AboveRefFrame and LeftRefFrame, and
	// aboveSegPred and leftSegPred AboveSegPredContext and
	// LeftSegPredContext, which only an inter frame reads, with room for
	// the blocks that extend past the frame.
	aboveRef, leftRef         [2]int8
	aboveSegPred, leftSegPred []uint8

	// aboveLevel, aboveDc, leftLevel and leftDc are AboveLevelContext,
	// AboveDcContext, LeftLevelContext and LeftDcContext, by plane, in
	// units of 4 samples of the plane, with room for the transform
	// blocks and blocks that extend past the frame.
	aboveLevel, aboveDc, leftLevel, leftDc [3][]uint8
	// quant is Quant, and dequant Dequant, for the transform block being
	// coded; residualBuf holds its Residual.
	quant, dequant [1024]int32
	residualBuf    [64 * 64]int32
	// inverseScratch is the scratch space of inverseTransformScratch.
	inverseScratch [64 * 64]int64
	// ctxLevels holds the levels of Quant that the contexts of
	// coeff_base and coeff_br read while coeffs codes them, in rows of
	// ctxStride with ctxPad rows of zeros below.
	ctxLevels [(32 + ctxPad) * ctxStride]uint8
	// planeTxType is PlaneTxType.
	planeTxType txType
	// want and wantType are the levels and the transform type that the
	// encoder chose for the transform block it is writing.
	want     [1024]int32
	wantType txType
	// chromaTxType holds the transform type of a chroma transform block
	// for txTypes.
	chromaTxType [1]txType
	// trial is set while the encoder reconstructs a block to choose its
	// skip flag: the transform blocks are predicted and reconstructed
	// with the levels that the chooser gives, but nothing is coded and
	// no context changes. trialNonzero reports whether any level was
	// not zero.
	trial, trialNonzero bool
	// trialResidual, if the chooser sets it while choosing the levels
	// of a transform block in a trial, is their Residual, which the
	// trial adds to the prediction rather than computing it again.
	trialResidual []int32
	// est is set while the encoder estimates the bits of its choices:
	// the syntax is coded as for writing, with the values the chooser
	// gives, and each symbol adds its cost to bits, in 1/costScale bit,
	// rather than being written. Neither the CDFs nor trace nor levels
	// change.
	est  bool
	bits uint64
	// reconstructed is set while the encoder writes blocks whose
	// reconstruction its search has already made, because it coded them
	// to choose them: their transform blocks are neither predicted nor
	// reconstructed again, and CurrFrame is not read.
	reconstructed bool
}

// newTileCoder returns a coder for the tile at tileRow and tileCol of
// the frame f, with the CDFs that init_symbol() starts it with, and the
// contexts that clear_above_context() clears.
func newTileCoder(f *frameState, tileRow, tileCol int) *tileCoder {
	return newTileCoderCDFs(f, tileRow, tileCol, newDefaultCDFs(f.hdr.Quantization.BaseQIdx))
}

// newTileCoderCDFs is newTileCoder with the CDFs cdf, which the coder
// adapts unless it only estimates.
func newTileCoderCDFs(f *frameState, tileRow, tileCol int, cdf *cdfs) *tileCoder {
	t := new(tileCoder)
	t.init(f, tileRow, tileCol, cdf)
	return t
}

// init sets t to the coder that newTileCoderCDFs returns, reusing the
// contexts and the scratch space that t holds from a tile of the same
// frame, if any.
func (t *tileCoder) init(f *frameState, tileRow, tileCol int, cdf *cdfs) {
	aboveLevel, aboveDc, leftLevel, leftDc := t.aboveLevel, t.aboveDc, t.leftLevel, t.leftDc
	abovePalette, leftPalette, interBuf := t.abovePalette, t.leftPalette, t.interBuf
	aboveSegPred, leftSegPred := t.aboveSegPred, t.leftSegPred
	ti := &f.hdr.TileInfo
	// tile_group_obu() sets CurrentQIndex to base_q_idx before each
	// tile, and decode_tile() clears DeltaLF.
	q := int(f.hdr.Quantization.BaseQIdx)
	*t = tileCoder{
		f: f, cdf: cdf,
		miRowStart: ti.MiRowStarts[tileRow], miRowEnd: ti.MiRowStarts[tileRow+1],
		miColStart: ti.MiColStarts[tileCol], miColEnd: ti.MiColStarts[tileCol+1],
		currentQIndex: q, qindex: q,
	}
	t.dcQ, t.acQ = planeQuantizers(&f.hdr.Quantization, q, f.bitDepth)
	t.resetLRRefs()
	// A block of 128 × 128 samples that starts inside the frame ends
	// up to 31 units of 4 samples past it.
	const pad = 32
	for p := range f.numPlanes {
		t.aboveLevel[p] = zeroed(aboveLevel[p], f.miCols+pad)
		t.aboveDc[p] = zeroed(aboveDc[p], f.miCols+pad)
		t.leftLevel[p] = zeroed(leftLevel[p], f.miRows+pad)
		t.leftDc[p] = zeroed(leftDc[p], f.miRows+pad)
	}
	if f.refs != nil {
		// The block inter prediction process writes the part of it that
		// it reads, so that it needs no clearing.
		t.interBuf = interBuf
		if len(t.interBuf) != (128+7)*128 {
			t.interBuf = make([]int32, (128+7)*128)
		}
	}
	if !f.hdr.frameIsIntra() {
		t.aboveSegPred = zeroed(aboveSegPred, f.miCols+pad)
		t.leftSegPred = zeroed(leftSegPred, f.miRows+pad)
	}
	if f.hdr.AllowScreenContentTools {
		for p := range t.abovePalette {
			t.abovePalette[p] = zeroed(abovePalette[p], f.miCols)
			t.leftPalette[p] = zeroed(leftPalette[p], f.miRows)
		}
	}
}

// zeroed returns s cleared and resliced to n elements, or a new slice
// of n if s has not the room.
func zeroed[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// newDefaultCDFs returns a copy of the default CDFs that init_symbol()
// starts a tile with, those of the coefficients chosen for baseQIdx.
func newDefaultCDFs(baseQIdx uint8) *cdfs {
	c := new(cdfs)
	c.reset(baseQIdx)
	return c
}

// reset sets c to the CDFs that newDefaultCDFs returns.
func (c *cdfs) reset(baseQIdx uint8) {
	*c = defaultCDFs
	c.coeff = defaultCoeffCDFs[coeffCDFIndex(baseQIdx)]
}

// coeffCDFIndex is the idx of init_coeff_cdfs(), Section 6.8.2, which
// selects the default CDFs of the coefficients by baseQIdx.
func coeffCDFIndex(baseQIdx uint8) int {
	switch {
	case baseQIdx <= 20:
		return 0
	case baseQIdx <= 60:
		return 1
	case baseQIdx <= 120:
		return 2
	}
	return 3
}

// symbol codes a symbol with the CDF cdf: it reads one, or writes v,
// or while the encoder estimates adds the bits v would take to t.bits.
// It returns the symbol.
func (t *tileCoder) symbol(cdf []uint16, v int) int {
	if t.est {
		t.bits += uint64(symbolCost(cdf, v))
		return v
	}
	if t.dec != nil {
		v = t.dec.readSymbol(cdf)
	} else {
		t.enc.writeSymbol(v, cdf)
	}
	if t.trace != nil {
		*t.trace = append(*t.trace, v)
	}
	return v
}

// isInside is is_inside() of Section 5.11.51.
func (t *tileCoder) isInside(r, c int) bool {
	return c >= t.miColStart && c < t.miColEnd && r >= t.miRowStart && r < t.miRowEnd
}

// mi returns the index of mode info position r, c in the arrays of f.
func (t *tileCoder) mi(r, c int) int { return r*t.f.miCols + c }

// tile codes decode_tile(), Section 5.11.2, whose DeltaLF, RefSgrXqd
// and RefLrWiener the coder starts with set, and the contexts that
// clear_above_context() clears.
func (t *tileCoder) tile() {
	sb4 := t.f.sbSize4
	for r := t.miRowStart; r < t.miRowEnd; r += sb4 {
		t.clearLeftContext()
		for c := t.miColStart; c < t.miColEnd; c += sb4 {
			t.superblock(r, c)
			if t.err != nil {
				return
			}
		}
	}
}

// clearLeftContext is clear_left_context() of Section 5.11.2, for the
// contexts that the tile syntax of this package reads.
func (t *tileCoder) clearLeftContext() {
	for p := range t.f.numPlanes {
		clear(t.leftLevel[p])
		clear(t.leftDc[p])
	}
	clear(t.leftSegPred)
}

// superblock codes the superblock at r, c, as decode_tile() codes each.
func (t *tileCoder) superblock(r, c int) {
	t.readDeltas = t.f.hdr.DeltaQPresent
	t.clearCDEF(r, c)
	t.clearBlockDecodedFlags(r, c)
	t.readLR(r, c)
	t.partition(r, c, t.f.sbSize)
}

// clearBlockDecodedFlags is clear_block_decoded_flags() of Section
// 5.11.3, for the superblock at r, c.
func (t *tileCoder) clearBlockDecodedFlags(r, c int) {
	sb4 := t.f.sbSize4
	for p := range t.f.numPlanes {
		subX, subY := t.f.planeSubsampling(p)
		sbWidth4 := (t.miColEnd - c) >> subX
		sbHeight4 := (t.miRowEnd - r) >> subY
		bd := &t.blockDecoded[p]
		for y := -1; y <= sb4>>subY; y++ {
			for x := -1; x <= sb4>>subX; x++ {
				bd[y+1][x+1] = y < 0 && x < sbWidth4 || x < 0 && y < sbHeight4
			}
		}
		bd[sb4>>subY+1][0] = false
	}
}

// decodedArea returns the first row and column, offset by one as in
// blockDecoded, and the number of rows and columns of the entries of
// BlockDecoded of plane p that the block of size bSize at r, c covers.
// The transform blocks of the block, which Section 5.11.35 marks
// decoded, lie inside it, so coding it changes no other entry; in
// 4:2:0, the chroma of a block narrower or shorter than 8 luma samples
// covers that of the blocks before it too, which have none.
func (t *tileCoder) decodedArea(p, r, c int, bSize blockSize) (y0, x0, h, w int) {
	subX, subY := t.f.planeSubsampling(p)
	mask := t.f.sbSize4 - 1
	return (r&mask)>>subY + 1, (c&mask)>>subX + 1, max(1, int(numH4[bSize])>>subY), max(1, int(numW4[bSize])>>subX)
}

// clearDecoded sets back to false the entries of BlockDecoded that
// coding the planes from first to before end of the current block set.
// No block before the current one sets an entry it covers, so they
// are all false until it is coded, and this leaves BlockDecoded as it
// was before, without the search saving a copy of it.
func (t *tileCoder) clearDecoded(first, end int) {
	b := &t.b
	for p := first; p < end; p++ {
		y0, x0, h, w := t.decodedArea(p, b.miRow, b.miCol, b.miSize)
		bd := &t.blockDecoded[p]
		for y := y0; y < y0+h; y++ {
			clear(bd[y][x0 : x0+w])
		}
	}
}

// partition codes decode_partition(), Section 5.11.4.
func (t *tileCoder) partition(r, c int, bSize blockSize) {
	f := t.f
	if r >= f.miRows || c >= f.miCols {
		return
	}
	availU, availL := t.isInside(r-1, c), t.isInside(r, c-1)
	num4x4 := int(numW4[bSize])
	halfBlock4x4 := num4x4 >> 1
	quarterBlock4x4 := halfBlock4x4 >> 1
	hasRows := r+halfBlock4x4 < f.miRows
	hasCols := c+halfBlock4x4 < f.miCols
	var p partition
	if t.enc != nil && bSize >= block8x8 {
		var coded bool
		p, coded = t.choose.partition(t, r, c, bSize, hasRows, hasCols)
		if !validPartition(p, bSize, hasRows, hasCols) {
			panic("av1: encoder chose a partition the syntax cannot code")
		}
		if coded {
			return
		}
	}
	if bSize >= block8x8 && (hasRows || hasCols) {
		// The context of Section 8.3.2 for partition, split_or_horz and
		// split_or_vert.
		bsl := int(miWidthLog2[bSize])
		ctx := 0
		if availU && int(miWidthLog2[f.miSizes[t.mi(r-1, c)]]) < bsl {
			ctx++
		}
		if availL && int(miHeightLog2[f.miSizes[t.mi(r, c-1)]]) < bsl {
			ctx += 2
		}
		cdf := t.cdf.partitionCDF(bsl, ctx)
		switch {
		case hasRows && hasCols:
			p = partition(t.symbol(cdf, int(p)))
		default:
			// split_or_horz or split_or_vert.
			tmp := splitOrCDF(cdf, bSize, hasCols)
			split := t.symbol(tmp[:], b2i(p == partitionSplit)) == 1
			switch {
			case split:
				p = partitionSplit
			case hasCols:
				p = partitionHorz
			default:
				p = partitionVert
			}
		}
	} else if bSize >= block8x8 {
		p = partitionSplit
	}
	subSize := partitionSubsize[p][bSize]
	splitSize := partitionSubsize[partitionSplit][bSize]
	// Section 6.10.4 requires get_plane_residual_size(subSize, 1) not to
	// be BLOCK_INVALID, which only a 4:2:2 frame can make it, with a
	// block taller than it is wide.
	if subsampledSize[subSize][f.subX][f.subY] == blockInvalid {
		t.err = FormatError("partition into blocks without a chroma block size")
		return
	}
	switch p {
	case partitionNone:
		t.block(r, c, subSize)
	case partitionHorz:
		t.block(r, c, subSize)
		if hasRows {
			t.block(r+halfBlock4x4, c, subSize)
		}
	case partitionVert:
		t.block(r, c, subSize)
		if hasCols {
			t.block(r, c+halfBlock4x4, subSize)
		}
	case partitionSplit:
		t.partition(r, c, subSize)
		t.partition(r, c+halfBlock4x4, subSize)
		t.partition(r+halfBlock4x4, c, subSize)
		t.partition(r+halfBlock4x4, c+halfBlock4x4, subSize)
	case partitionHorzA:
		t.block(r, c, splitSize)
		t.block(r, c+halfBlock4x4, splitSize)
		t.block(r+halfBlock4x4, c, subSize)
	case partitionHorzB:
		t.block(r, c, subSize)
		t.block(r+halfBlock4x4, c, splitSize)
		t.block(r+halfBlock4x4, c+halfBlock4x4, splitSize)
	case partitionVertA:
		t.block(r, c, splitSize)
		t.block(r+halfBlock4x4, c, splitSize)
		t.block(r, c+halfBlock4x4, subSize)
	case partitionVertB:
		t.block(r, c, subSize)
		t.block(r, c+halfBlock4x4, splitSize)
		t.block(r+halfBlock4x4, c+halfBlock4x4, splitSize)
	case partitionHorz4:
		for i := range 4 {
			if i < 3 || r+quarterBlock4x4*3 < f.miRows {
				t.block(r+quarterBlock4x4*i, c, subSize)
			}
		}
	default: // partitionVert4
		for i := range 4 {
			if i < 3 || c+quarterBlock4x4*3 < f.miCols {
				t.block(r, c+quarterBlock4x4*i, subSize)
			}
		}
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// block codes decode_block(), Section 5.11.5.
func (t *tileCoder) block(r, c int, subSize blockSize) {
	if t.err != nil {
		return
	}
	f, b := t.f, &t.b
	*b = block{miRow: r, miCol: c, miSize: subSize}
	bw4, bh4 := int(numW4[subSize]), int(numH4[subSize])
	switch {
	case bh4 == 1 && f.subY == 1 && r&1 == 0, bw4 == 1 && f.subX == 1 && c&1 == 0:
		b.hasChroma = false
	default:
		b.hasChroma = f.numPlanes > 1
	}
	b.availU, b.availL = t.isInside(r-1, c), t.isInside(r, c-1)
	if b.hasChroma {
		b.availUChroma, b.availLChroma = b.availU, b.availL
		if f.subY == 1 && bh4 == 1 {
			b.availUChroma = t.isInside(r-2, c)
		}
		if f.subX == 1 && bw4 == 1 {
			b.availLChroma = t.isInside(r, c-2)
		}
	}
	// Lossless and TxSize are set before the mode info, for segment 0,
	// so that the encoder predicts the candidates of a block in a frame
	// without segmentation or TX_MODE_SELECT with the transform blocks
	// the block is coded with.
	t.setSegment(0)
	if f.hdr.frameIsIntra() {
		t.intraFrameModeInfo()
	} else {
		t.interFrameModeInfo()
	}
	if t.err != nil {
		return
	}
	t.paletteTokens()
	t.blockTxSize()
	if t.uses != nil {
		t.uses.filterIntra += b2i(b.useFilterIntra)
		t.uses.cfl += b2i(b.hasChroma && b.uvMode == uvCflPred)
		t.uses.palette += b2i(b.paletteSizeY > 0 || b.paletteSizeUV > 0)
		t.uses.intrabc += b2i(b.useIntrabc)
	}
	if b.skip {
		t.resetBlockContext()
	}
	rows, cols := min(bh4, f.miRows-r), min(bw4, f.miCols-c)
	for y := range rows {
		for x := range cols {
			f.yModes[t.mi(r+y, c+x)] = b.yMode
		}
	}
	if b.hasChroma && f.uvModes != nil && b.refFrame[0] == intraFrame {
		for y := range rows {
			for x := range cols {
				f.uvModes[t.mi(r+y, c+x)] = b.uvMode
			}
		}
	}
	// decode_block() stores RefFrames and Mvs before
	// compute_prediction(), which reads them for the chroma of a block
	// narrower or shorter than 8 luma samples.
	if f.refs != nil {
		t.setRefs(rows, cols)
	}
	// compute_prediction() predicts an inter block whole before its
	// residual; an intra block is predicted by its transform blocks.
	if b.isInter && !t.reconstructed && !b.reconstructed {
		if b.useIntrabc {
			t.predictIntrabc()
		} else {
			t.predictInterBlock()
		}
	}
	t.residual(0, 1+2*b2i(b.hasChroma))
	if t.err != nil {
		return
	}
	for y := range rows {
		for x := range cols {
			i := t.mi(r+y, c+x)
			f.skips[i] = b.skip
			f.miSizes[i] = subSize
			if f.segmentIDs != nil {
				f.segmentIDs[i] = uint8(b.segmentID)
			}
			if f.deltaLFs != nil {
				f.deltaLFs[i] = t.deltaLFs
			}
		}
	}
	if t.abovePalette[0] != nil {
		t.setPaletteContext(rows, cols)
	}
}

// intraFrameModeInfo codes intra_frame_mode_info(), Section 5.11.7: the
// segment_id, before or after skip, cdef_idx, the deltas of the
// quantizer index and the loop filter, which set the quantizers of the
// block, and use_intrabc and the motion vector of intra block copy, or
// the modes, their angle deltas, the alphas of chroma from luma, the
// palettes and filter intra.
func (t *tileCoder) intraFrameModeInfo() {
	b := &t.b
	if t.enc != nil {
		t.choose.modes(t)
	}
	preSkip := t.f.hdr.Segmentation.SegIDPreSkip
	if preSkip {
		t.intraSegmentID(false)
	}
	t.skipFlag()
	if !preSkip {
		t.intraSegmentID(b.skip)
	}
	if t.err != nil {
		return
	}
	t.readCDEF()
	t.deltaQIndex()
	t.deltaLF()
	t.readDeltas = false
	t.setQuantizers()
	if t.uses != nil {
		t.uses.segment += b2i(b.segmentID != 0)
		t.uses.deltaQ += b2i(b.deltaQ != 0)
		t.uses.deltaLF += b2i(b.deltaLF != [frameLFCount]int{})
	}
	if t.f.hdr.AllowIntraBC {
		b.useIntrabc = t.symbol(t.cdf.intrabc[:], b2i(b.useIntrabc)) == 1
	} else if b.useIntrabc {
		panic("av1: encoder chose intra block copy in a frame that does not allow it")
	}
	b.isInter, b.refFrame = b.useIntrabc, [2]int8{intraFrame, noneFrame}
	if b.useIntrabc {
		t.intrabcModeInfo()
		return
	}
	t.intraModeInfo(t.yModeCDF())
}

// intraModeInfo codes the modes of an intra block, as
// intra_frame_mode_info() and intra_block_mode_info() code them
// (Sections 5.11.7 and 5.11.22): YMode with yCDF, the CDF of
// intra_frame_y_mode or y_mode, its angle delta, UVMode with its angle
// delta and the alphas of chroma from luma, the palettes and filter
// intra.
func (t *tileCoder) intraModeInfo(yCDF []uint16) {
	b := &t.b
	b.yMode = predMode(t.symbol(yCDF, int(b.yMode)))
	b.angleDeltaY = t.angleInfo(b.yMode, b.angleDeltaY)
	if b.hasChroma {
		b.uvMode = predMode(t.symbol(t.uvModeCDF(), int(b.uvMode)))
		if b.uvMode == uvCflPred {
			t.cflAlphas()
		}
		b.angleDeltaUV = t.angleInfo(b.uvMode, b.angleDeltaUV)
	}
	if t.paletteAllowed() {
		t.paletteModeInfo()
	} else if b.paletteSizeY > 0 || b.paletteSizeUV > 0 {
		panic("av1: encoder chose a palette for a block that cannot code one")
	}
	t.filterIntraModeInfo()
}

// cflAlphas codes read_cfl_alphas(), Section 5.11.45, and sets CflAlphaU
// and CflAlphaV: when writing, to b.cflAlphaU and b.cflAlphaV, of which
// at least one must not be 0.
func (t *tileCoder) cflAlphas() {
	b := &t.b
	signs := 0
	if t.enc != nil {
		if b.cflAlphaU == 0 && b.cflAlphaV == 0 {
			panic("av1: encoder chose chroma from luma with both alphas 0")
		}
		// cfl_alpha_signs is signU * 3 + signV - 1, Section 6.10.37.
		signs = cflSignOf(b.cflAlphaU)*3 + cflSignOf(b.cflAlphaV) - 1
	}
	signs = t.symbol(t.cdf.cflSign[:], signs)
	signU, signV := (signs+1)/3, (signs+1)%3
	// The contexts of cfl_alpha_u and cfl_alpha_v, Section 8.3.2.
	b.cflAlphaU = t.cflAlpha(signU, (signU-1)*3+signV, b.cflAlphaU)
	b.cflAlphaV = t.cflAlpha(signV, (signV-1)*3+signU, b.cflAlphaV)
}

// cflSignOf returns the sign of alpha, CFL_SIGN_ZERO, CFL_SIGN_NEG or
// CFL_SIGN_POS.
func cflSignOf(alpha int) int {
	switch {
	case alpha < 0:
		return cflSignNeg
	case alpha > 0:
		return cflSignPos
	}
	return cflSignZero
}

// cflAlpha codes cfl_alpha_u or cfl_alpha_v, with the context ctx, for
// an alpha of sign sign, and returns CflAlphaU or CflAlphaV: alpha, when
// writing.
func (t *tileCoder) cflAlpha(sign, ctx, alpha int) int {
	if sign == cflSignZero {
		return 0
	}
	a := t.symbol(t.cdf.cflAlpha[ctx][:], max(alpha, -alpha)-1) + 1
	if sign == cflSignNeg {
		return -a
	}
	return a
}

// filterIntraModeInfo codes filter_intra_mode_info(), Section 5.11.24,
// and sets use_filter_intra and filter_intra_mode: when writing, to
// b.useFilterIntra and b.filterIntraMode, if the syntax codes them.
func (t *tileCoder) filterIntraModeInfo() {
	b := &t.b
	if !t.f.seq.EnableFilterIntra || b.yMode != dcPred || b.paletteSizeY > 0 || max(blockWidth(b.miSize), blockHeight(b.miSize)) > 32 {
		b.useFilterIntra = false
		return
	}
	b.useFilterIntra = t.symbol(t.cdf.filterIntra[b.miSize][:], b2i(b.useFilterIntra)) == 1
	if b.useFilterIntra {
		b.filterIntraMode = filterIntraMode(t.symbol(t.cdf.filterIntraMode[:], int(b.filterIntraMode)))
	}
}

// filterType is the intra filter type process of Section 7.11.2.8 for
// plane of the current block: 1 if the block above or to the left uses
// a smooth mode, and 0 otherwise. Of an inter block, YModes holds an
// inter mode, which is not smooth, and is_smooth() takes it as not
// smooth for chroma either, whatever UVModes holds.
func (t *tileCoder) filterType(plane int) int {
	f, b := t.f, &t.b
	modes := f.yModes
	availU, availL := b.availU, b.availL
	if plane > 0 {
		modes = f.uvModes
		availU, availL = b.availUChroma, b.availLChroma
	}
	isSmooth := func(r, c int) bool {
		i := t.mi(r, c)
		if plane > 0 && f.refs != nil && f.refs[i].refFrame[0] > intraFrame {
			return false
		}
		m := modes[i]
		return m == smoothPred || m == smoothVPred || m == smoothHPred
	}
	if availU {
		r, c := b.miRow-1, b.miCol
		if plane > 0 {
			if f.subX == 1 && b.miCol&1 == 0 {
				c++
			}
			if f.subY == 1 && b.miRow&1 == 1 {
				r--
			}
		}
		if isSmooth(r, c) {
			return 1
		}
	}
	if availL {
		r, c := b.miRow, b.miCol-1
		if plane > 0 {
			if f.subX == 1 && b.miCol&1 == 1 {
				c--
			}
			if f.subY == 1 && b.miRow&1 == 0 {
				r++
			}
		}
		if isSmooth(r, c) {
			return 1
		}
	}
	return 0
}

// skipCDF returns the CDF of skip for the current block, with the
// context of Section 8.3.2.
func (t *tileCoder) skipCDF() []uint16 {
	f, b := t.f, &t.b
	ctx := 0
	if b.availU && f.skips[t.mi(b.miRow-1, b.miCol)] {
		ctx++
	}
	if b.availL && f.skips[t.mi(b.miRow, b.miCol-1)] {
		ctx++
	}
	return t.cdf.skip[ctx][:]
}

// yModeCDF returns the CDF of intra_frame_y_mode for the current block,
// with the context of Section 8.3.2.
func (t *tileCoder) yModeCDF() []uint16 {
	f, b := t.f, &t.b
	above, left := dcPred, dcPred
	if b.availU {
		above = f.yModes[t.mi(b.miRow-1, b.miCol)]
	}
	if b.availL {
		left = f.yModes[t.mi(b.miRow, b.miCol-1)]
	}
	return t.cdf.intraFrameYMode[intraModeContext[above]][intraModeContext[left]][:]
}

// uvModeCDF returns the CDF of uv_mode for the current block, whose
// YMode is set, with or without chroma from luma as Section 5.11.7
// allows it.
func (t *tileCoder) uvModeCDF() []uint16 {
	if t.cflAllowed() {
		return t.cdf.uvModeCflAllowed[t.b.yMode][:]
	}
	return t.cdf.uvModeCflNotAllowed[t.b.yMode][:]
}

// cflAllowed reports whether uv_mode can code UV_CFL_PRED for the
// current block, as Section 5.11.7 sets CflAllowed.
func (t *tileCoder) cflAllowed() bool {
	f, b := t.f, &t.b
	if b.lossless {
		return subsampledSize[b.miSize][f.subX][f.subY] == block4x4
	}
	return max(blockWidth(b.miSize), blockHeight(b.miSize)) <= 32
}

// angleDeltaCost returns the bits, in 1/costScale bit, of the angle delta
// that intra_angle_info_y() or intra_angle_info_uv() codes for the mode m
// of the current block, none if the syntax codes none.
func (t *tileCoder) angleDeltaCost(m predMode, delta int) uint32 {
	if t.b.miSize < block8x8 || !isDirectional(m) {
		return 0
	}
	return symbolCost(t.cdf.angleDelta[m-vPred][:], delta+maxAngleDelta)
}

// angleInfo codes intra_angle_info_y() or intra_angle_info_uv(),
// Sections 5.11.42 and 5.11.43, for the mode m, and returns AngleDeltaY
// or AngleDeltaUV: delta, when writing, if the syntax codes it, and 0
// otherwise.
func (t *tileCoder) angleInfo(m predMode, delta int) int {
	if t.b.miSize < block8x8 || !isDirectional(m) {
		return 0
	}
	return t.symbol(t.cdf.angleDelta[m-vPred][:], delta+maxAngleDelta) - maxAngleDelta
}

// residual codes residual(), Section 5.11.34, for the planes from
// first to before end. A skipped intra block's transform blocks are only
// predicted, which is how the encoder predicts the candidates of its
// modes.
func (t *tileCoder) residual(first, end int) {
	f, b := t.f, &t.b
	widthChunks := max(1, blockWidth(b.miSize)>>6)
	heightChunks := max(1, blockHeight(b.miSize)>>6)
	miSizeChunk := b.miSize
	if widthChunks > 1 || heightChunks > 1 {
		miSizeChunk = block64x64
	}
	for chunkY := range heightChunks {
		for chunkX := range widthChunks {
			for p := first; p < end; p++ {
				txSz := tx4x4
				if !b.lossless {
					txSz = t.txSize(p)
				}
				stepX, stepY := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
				subX, subY := f.planeSubsampling(p)
				planeSz := subsampledSize[miSizeChunk][subX][subY]
				num4x4W, num4x4H := int(numW4[planeSz]), int(numH4[planeSz])
				if b.isInter && !b.lossless && p == 0 {
					t.transformTree((b.miCol+chunkX<<4)*4, (b.miRow+chunkY<<4)*4, num4x4W*4, num4x4H*4)
					continue
				}
				baseXBlock := b.miCol >> subX * 4
				baseYBlock := b.miRow >> subY * 4
				for y := 0; y < num4x4H; y += stepY {
					for x := 0; x < num4x4W && t.err == nil; x += stepX {
						t.transformBlock(p, baseXBlock, baseYBlock, txSz, x+chunkX<<4>>subX, y+chunkY<<4>>subY)
					}
				}
			}
		}
	}
}

// txSize is get_tx_size() of Section 5.11.37 for the current block.
func (t *tileCoder) txSize(plane int) txSize {
	b := &t.b
	if plane == 0 {
		return b.txSize
	}
	uvTx := maxTxSizeRect[subsampledSize[b.miSize][t.f.subX][t.f.subY]]
	if txWidth[uvTx] == 64 || txHeight[uvTx] == 64 {
		switch {
		case txWidth[uvTx] == 16:
			return tx16x32
		case txHeight[uvTx] == 16:
			return tx32x16
		}
		return tx32x32
	}
	return uvTx
}

// transformBlock codes transform_block(), Section 5.11.35: it predicts
// the transform block of an intra block, with its palette or by intra
// prediction, and, unless the block is skipped, codes its coefficients
// and reconstructs it. An inter block is predicted whole, before its
// transform blocks.
func (t *tileCoder) transformBlock(p, baseX, baseY int, txSz txSize, x, y int) {
	f, b := t.f, &t.b
	startX, startY := baseX+4*x, baseY+4*y
	subX, subY := f.planeSubsampling(p)
	row, col := startY<<subY>>2, startX<<subX>>2
	sbMask := f.sbSize4 - 1
	sbRow, sbCol := (row&sbMask)>>subY, (col&sbMask)>>subX
	stepX, stepY := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	maxX, maxY := f.miCols*4>>subX, f.miRows*4>>subY
	if startX >= maxX || startY >= maxY {
		return
	}
	bd := &t.blockDecoded[p]
	reconstructed := t.reconstructed || b.reconstructed
	if !b.isInter {
		t.predictTransformBlock(p, startX, startY, x, y, txSz, reconstructed)
		if p == 0 {
			t.maxLumaW, t.maxLumaH = startX+stepX*4, startY+stepY*4
		}
	}
	if !b.skip {
		x4, y4 := startX>>2, startY>>2
		switch {
		case t.trial:
			t.trialResidual = nil
			typ := t.choose.quantize(t, p, startX, startY, txSz, t.txTypes(p, txSz, x4, y4), t.want[:])
			n := min(int(txWidth[txSz]), 32) * min(int(txHeight[txSz]), 32)
			for _, v := range t.want[:n] {
				if v != 0 {
					if t.trialResidual != nil {
						t.addResidual(p, startX, startY, txSz, t.trialResidual)
					} else {
						copy(t.quant[:n], t.want[:n])
						t.reconstruct(p, startX, startY, txSz, typ)
					}
					t.trialNonzero = true
					break
				}
			}
		default:
			if t.enc != nil {
				t.wantType = t.choose.quantize(t, p, startX, startY, txSz, t.txTypes(p, txSz, x4, y4), t.want[:])
			}
			if eob := t.coeffs(p, startX, startY, txSz); eob > 0 && !reconstructed {
				t.reconstruct(p, startX, startY, txSz, t.planeTxType)
			}
		}
	}
	if p < 2 && f.lfTxSizes[p] != nil {
		f.setLoopfilterTxSize(p, startX, startY, txSz)
	}
	for i := range stepY {
		for j := range stepX {
			bd[sbRow+i+1][sbCol+j+1] = true
		}
	}
}

// predictTransformBlock predicts the transform block of plane at startX,
// startY of size txSz, at x, y in units of 4 samples from the top left
// of the current block, an intra block, as transform_block() does: with
// its palette, or by the intra prediction process of Section 7.11.2,
// followed by chroma from luma for UV_CFL_PRED. If reconstructed is set,
// CurrFrame already holds the transform block, which is only counted in
// t.uses.
func (t *tileCoder) predictTransformBlock(p, startX, startY, x, y int, txSz txSize, reconstructed bool) {
	f, b := t.f, &t.b
	if p == 0 && b.paletteSizeY > 0 || p > 0 && b.paletteSizeUV > 0 {
		if !reconstructed {
			t.predictPalette(p, startX, startY, x, y, txSz)
		}
		return
	}
	subX, subY := f.planeSubsampling(p)
	row, col := startY<<subY>>2, startX<<subX>>2
	sbMask := f.sbSize4 - 1
	sbRow, sbCol := (row&sbMask)>>subY, (col&sbMask)>>subX
	stepX, stepY := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	maxX, maxY := f.miCols*4>>subX, f.miRows*4>>subY
	bd := &t.blockDecoded[p]
	q := intraParams{
		x: startX, y: startY,
		haveLeft:       x > 0 || p == 0 && b.availL || p > 0 && b.availLChroma,
		haveAbove:      y > 0 || p == 0 && b.availU || p > 0 && b.availUChroma,
		haveAboveRight: bd[sbRow][sbCol+stepX+1],
		haveBelowLeft:  bd[sbRow+stepY+1][sbCol],
		mode:           b.yMode, angleDelta: b.angleDeltaY,
		log2W: int(txWidthLog2[txSz]), log2H: int(txHeightLog2[txSz]),
		maxX: maxX - 1, maxY: maxY - 1, bitDepth: f.bitDepth,
		filterIntra: p == 0 && b.useFilterIntra, filterMode: b.filterIntraMode,
		edgeFilter: f.seq.EnableIntraEdgeFilter,
	}
	isCfl := p > 0 && b.uvMode == uvCflPred
	switch {
	case isCfl:
		q.mode = dcPred
	case p > 0:
		q.mode, q.angleDelta = b.uvMode, b.angleDeltaUV
	}
	if q.edgeFilter && isDirectional(q.mode) && !q.filterIntra {
		q.filterType = t.filterType(p)
		if t.uses != nil {
			t.uses.edgeFilter++
		}
	}
	if reconstructed {
		return
	}
	predictIntra(&f.cur[p], &q)
	if isCfl {
		alpha := b.cflAlphaU
		if p == 2 {
			alpha = b.cflAlphaV
		}
		predictCFL(&f.cur[p], &f.cur[0], startX, startY, txSz, subX, subY, t.maxLumaW, t.maxLumaH, alpha, f.bitDepth)
	}
}

// decodeTiles decodes the tiles of the frame hdr, which must all be
// present, in the order of the tile groups, with the tile syntax of this
// package, and returns the frame. It is the decoding direction of the
// tile syntax, and reads only what the encoder writes; anything else
// returns an UnsupportedError. The caller bounds the frame size, from
// which the frame is allocated. If trace is not nil, it records every
// symbol read.
func decodeTiles(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile, trace *[]int) (*frameState, error) {
	return decodeTilesWith(seq, hdr, tiles, decodeParams{trace: trace})
}

// decodeTilesLevels is decodeTiles, which also records in levels, if
// it is not nil, the levels of every transform block whose coefficients
// are read.
func decodeTilesLevels(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile, trace *[]int, levels *[]int32) (*frameState, error) {
	return decodeTilesWith(seq, hdr, tiles, decodeParams{trace: trace, levels: levels})
}

// intraToolUse counts the blocks that use filter intra, those whose
// chroma uses chroma from luma, the transform blocks predicted with a
// directional mode while the intra edge filter is enabled, the blocks
// with a palette, and those that use intra block copy.
type intraToolUse struct {
	filterIntra, cfl, edgeFilter, palette, intrabc int
	// segment counts the blocks of a segment other than 0, and deltaQ
	// and deltaLF those that code a delta q or a delta lf that is not 0.
	segment, deltaQ, deltaLF int
	// qmatrix counts the transform blocks dequantized with a quantizer
	// matrix.
	qmatrix int
	// txDepth counts the blocks whose tx_depth is not 0, and txfmSplit
	// those that use intra block copy and split a transform block with
	// txfm_split.
	txDepth, txfmSplit int
	// cdef counts the 64 × 64 blocks of luma samples whose cdef_idx is
	// coded, and wiener and sgrproj the loop restoration units coded with
	// RESTORE_WIENER and RESTORE_SGRPROJ.
	cdef            int
	wiener, sgrproj int
	// inter counts the inter blocks of an inter frame, interModes those
	// that predict from one reference frame by YMode from NEARESTMV to
	// NEWMV, and dualFilter those whose two
	// interpolation filters differ; segPredicted counts the blocks whose
	// seg_id_predicted is set. scaled counts the inter blocks that
	// predict from a reference frame that is_scaled(), and temporal
	// those whose motion vector prediction finds a motion vector in
	// MotionFieldMvs.
	inter        int
	interModes   [4]int
	dualFilter   int
	segPredicted int
	scaled       int
	temporal     int
	// compoundModes counts the compound blocks by YMode from
	// NEAREST_NEARESTMV to NEW_NEWMV, distance those of them that
	// predict with COMPOUND_DISTANCE, unidirectional those whose two
	// reference frames are on the same side of the frame by
	// comp_ref_type, and skipMode those that use skip mode. wedge and
	// diffWtd count the compound blocks that predict with
	// COMPOUND_WEDGE and COMPOUND_DIFFWTD, interIntraModes the blocks
	// with inter-intra prediction by interintra_mode, and
	// wedgeInterIntra those of them with wedge_interintra. obmc counts
	// the blocks of motion_mode OBMC, and motionModeOBMC those of them
	// that code it with motion_mode rather than use_obmc, where the
	// frame allows local warped motion. localWarp counts the blocks of
	// motion_mode LOCALWARP, localValid those of them whose LocalValid
	// is 1, which the block warp process predicts, and globalWarp the
	// blocks that it predicts from the global motion of a reference
	// frame.
	compoundModes   [compoundModes]int
	distance        int
	unidirectional  int
	skipMode        int
	wedge, diffWtd  int
	interIntraModes [interIntraModes]int
	wedgeInterIntra int
	obmc            int
	motionModeOBMC  int
	localWarp       int
	localValid      int
	globalWarp      int
}

// add adds the counts of o to u.
func (u *intraToolUse) add(o *intraToolUse) {
	u.filterIntra += o.filterIntra
	u.cfl += o.cfl
	u.edgeFilter += o.edgeFilter
	u.palette += o.palette
	u.intrabc += o.intrabc
	u.segment += o.segment
	u.deltaQ += o.deltaQ
	u.deltaLF += o.deltaLF
	u.qmatrix += o.qmatrix
	u.txDepth += o.txDepth
	u.txfmSplit += o.txfmSplit
	u.cdef += o.cdef
	u.wiener += o.wiener
	u.sgrproj += o.sgrproj
	u.inter += o.inter
	for i := range u.interModes {
		u.interModes[i] += o.interModes[i]
	}
	u.dualFilter += o.dualFilter
	u.segPredicted += o.segPredicted
	u.scaled += o.scaled
	u.temporal += o.temporal
	for i := range u.compoundModes {
		u.compoundModes[i] += o.compoundModes[i]
	}
	u.distance += o.distance
	u.unidirectional += o.unidirectional
	u.skipMode += o.skipMode
	u.wedge += o.wedge
	u.diffWtd += o.diffWtd
	for i := range u.interIntraModes {
		u.interIntraModes[i] += o.interIntraModes[i]
	}
	u.wedgeInterIntra += o.wedgeInterIntra
	u.obmc += o.obmc
	u.motionModeOBMC += o.motionModeOBMC
	u.localWarp += o.localWarp
	u.localValid += o.localValid
	u.globalWarp += o.globalWarp
}

// decodeParams are the parameters of decodeTilesWith that the tests
// and the interop build set.
type decodeParams struct {
	// workers, if not 0, is how many goroutines decode the tiles at
	// most, rather than GOMAXPROCS.
	workers int
	// trace and levels are those of tileCoder, for every tile. With
	// either set, the tiles are decoded in order in the calling
	// goroutine, so that they record in the order of the stream.
	trace  *[]int
	levels *[]int32
	// uses, if not nil, counts what the tiles use of the intra
	// prediction tools.
	uses *intraToolUse
	// in, if not nil, holds what the frame reads of the frames before
	// it; an inter frame needs it.
	in *frameInputs
}

// decodeTilesWith is decodeTiles with the parameters p.
//
// The tiles of a frame do not depend on each other: tile_group_obu()
// and decode_tile() start the symbol decoder, the CDFs and the contexts
// of each afresh (Sections 5.11.1 and 5.11.2), is_inside() of Section
// 5.11.51 keeps every neighbour that the contexts and the prediction
// read inside the tile, and is_mv_valid() of Section 6.10.25 the
// reference block of intra block copy. Each tile writes only the
// samples of CurrFrame and the mode info of the superblocks it covers,
// and reads nothing outside it. The tiles are therefore
// decoded in up to p.workers goroutines, which take them in order, each
// with a tileCoder of its own that it reuses from tile to tile, so that
// what decoding a tile allocates is held once by each goroutine rather
// than once by each tile. What is decoded is the same whatever the
// number of goroutines, and so is the error: that of the first tile, in
// the order of the stream, that is malformed.
func decodeTilesWith(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile, p decodeParams) (*frameState, error) {
	var in frameInputs
	if p.in != nil {
		in = *p.in
	}
	if !hdr.frameIsIntra() {
		for _, r := range in.refPlanes {
			if r == nil {
				return nil, FormatError("reference frame that was not decoded")
			}
		}
		if hdr.UseRefFrameMVs && in.motionField == nil {
			return nil, FormatError("reference frame that was not decoded")
		}
	}
	ti := &hdr.TileInfo
	if len(tiles) != ti.NumTiles() {
		return nil, FormatError("missing tiles")
	}
	// Each tile is decoded into its own part of the frame only if no two
	// are the same; ParseTemporalUnit returns them in order.
	for i, tile := range tiles {
		if tile.Row != i/ti.TileCols || tile.Col != i%ti.TileCols {
			return nil, FormatError("tiles out of order")
		}
	}
	f := newFrameState(seq, hdr)
	f.frameInputs = in
	workers := p.workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if p.trace != nil || p.levels != nil {
		workers = 1
	}
	workers = min(workers, len(tiles))
	decoders := make([]tileDecoder, workers)
	defer func() {
		if p.uses != nil {
			for i := range decoders {
				p.uses.add(&decoders[i].uses)
			}
		}
	}()
	if workers == 1 {
		d := &decoders[0]
		for _, tile := range tiles {
			if err := d.decode(f, tile, p); err != nil {
				return nil, err
			}
		}
		return f, nil
	}

	var (
		next atomic.Int64
		// failed is the index of the first tile, in order, found to be
		// malformed, or len(tiles), and err its error. A goroutine
		// decodes no tile past failed, which could not change the error.
		mu     sync.Mutex
		failed = len(tiles)
		err    error
		wg     sync.WaitGroup
	)
	for k := range decoders {
		d := &decoders[k]
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				mu.Lock()
				stop := i >= failed
				mu.Unlock()
				if stop {
					return
				}
				if e := d.decode(f, tiles[i], p); e != nil {
					mu.Lock()
					if i < failed {
						failed, err = i, e
					}
					mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if err != nil {
		return nil, err
	}
	return f, nil
}

// tileDecoder holds what one goroutine of decodeTilesWith decodes tiles
// with, from one tile to the next.
type tileDecoder struct {
	t    tileCoder
	dec  symbolDecoder
	cdf  cdfs
	uses intraToolUse
}

// decode decodes tile into the frame f, with the parameters p, starting
// with the CDFs of the frame, and saves the CDFs it ends with in f if it
// is the tile of context_update_tile_id and the frame does not disable
// the frame end update.
func (d *tileDecoder) decode(f *frameState, tile Tile, p decodeParams) error {
	if f.cdf != nil {
		d.cdf = *f.cdf
	} else {
		d.cdf.reset(f.hdr.Quantization.BaseQIdx)
	}
	t := &d.t
	t.init(f, tile.Row, tile.Col, &d.cdf)
	t.dec, t.trace, t.levels = &d.dec, p.trace, p.levels
	if p.uses != nil {
		t.uses = &d.uses
	}
	d.dec.init(tile.Data, f.hdr.DisableCDFUpdate)
	t.tile()
	if t.err != nil {
		return t.err
	}
	if err := d.dec.exit(); err != nil {
		return err
	}
	ti := &f.hdr.TileInfo
	if !f.hdr.DisableFrameEndUpdateCDF && tile.Row*ti.TileCols+tile.Col == ti.ContextUpdateTileID {
		saved := new(cdfs)
		*saved = d.cdf
		f.savedCDF = saved
	}
	return nil
}

// savedSegmentIDs returns SegmentIds of the frame f once it is decoded,
// as the reference frame update process of Section 7.20 saves them, or
// nil where they are 0 everywhere: those of its blocks, or with
// segmentation_enabled but not segmentation_update_map, PrevSegmentIds,
// which the decode frame wrapup process of Section 7.4 sets them to.
func (f *frameState) savedSegmentIDs() []uint8 {
	if s := &f.hdr.Segmentation; s.Enabled && !s.UpdateMap {
		return f.prevSegmentIDs
	}
	return f.segmentIDs
}

// frameCDFs returns the CDFs of the frame f once its tiles are decoded,
// which the reference frame update process of Section 7.20 saves with
// it: those that the tile of context_update_tile_id ended with, as
// frame_end_update_cdf() sets them, or with
// disable_frame_end_update_cdf those it started with.
func (f *frameState) frameCDFs() *cdfs {
	switch {
	case !f.hdr.DisableFrameEndUpdateCDF:
		return f.savedCDF
	case f.cdf != nil:
		return f.cdf
	}
	return newDefaultCDFs(f.hdr.Quantization.BaseQIdx)
}

// decodeFrame decodes the frame hdr: it decodes its tiles with
// decodeTilesWith, with the parameters p, and then applies to the frame the
// filters of wrapUp, as the decoding process does once the last tile of
// a frame is decoded (Section 7.4).
func decodeFrame(seq *SequenceHeader, hdr *FrameHeader, tiles []Tile, p decodeParams) (*frameState, error) {
	f, err := decodeTilesWith(seq, hdr, tiles, p)
	if err != nil {
		return nil, err
	}
	f.wrapUp()
	return f, nil
}

// planes returns the samples of the frame f, of width × height luma
// samples, at the bit depth of the frame, as the output process of
// Section 7.18 outputs them once wrapUp has filtered them. They share
// CurrFrame's storage, whose rows may be longer than width.
func (f *frameState) planes(width, height int) *ycbcr.Planes {
	p := &ycbcr.Planes{
		Width: width, Height: height, BitDepth: f.bitDepth,
		Monochrome: f.numPlanes == 1, SubsamplingX: f.subX == 1, SubsamplingY: f.subY == 1,
		Y: f.cur[0].pix, YStride: f.cur[0].stride,
	}
	if f.numPlanes > 1 {
		p.Cb, p.Cr, p.CStride = f.cur[1].pix, f.cur[2].pix, f.cur[1].stride
	}
	return p
}
