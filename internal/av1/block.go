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

// blockSize is subSize, a block size of Section 6.10.4, in the order of
// its table.
type blockSize uint8

const (
	block4x4 blockSize = iota
	block4x8
	block8x4
	block8x8
	block8x16
	block16x8
	block16x16
	block16x32
	block32x16
	block32x32
	block32x64
	block64x32
	block64x64
	block64x128
	block128x64
	block128x128
	block4x16
	block16x4
	block8x32
	block32x8
	block16x64
	block64x16
	blockSizes // BLOCK_SIZES

	// blockInvalid is BLOCK_INVALID, which some table entries hold for a
	// size that a subsampled plane cannot have.
	blockInvalid blockSize = 0xff
)

// partition is the partition of a square block, Section 6.10.4.
type partition uint8

const (
	partitionNone partition = iota
	partitionHorz
	partitionVert
	partitionSplit
	partitionHorzA
	partitionHorzB
	partitionVertA
	partitionVertB
	partitionHorz4
	partitionVert4
	numPartitions
)

// txSize is TxSize, a transform size of Section 6.10.16, in the order of
// its table.
type txSize uint8

const (
	tx4x4 txSize = iota
	tx8x8
	tx16x16
	tx32x32
	tx64x64
	tx4x8
	tx8x4
	tx8x16
	tx16x8
	tx16x32
	tx32x16
	tx32x64
	tx64x32
	tx4x16
	tx16x4
	tx8x32
	tx32x8
	tx16x64
	tx64x16
	txSizes // TX_SIZES_ALL

	txSizesSqr            = 5  // TX_SIZES
	maxTxDepth            = 2  // MAX_TX_DEPTH
	maxVarTxDepth         = 2  // MAX_VARTX_DEPTH
	txSizeContexts        = 3  // TX_SIZE_CONTEXTS
	txfmPartitionContexts = 21 // TXFM_PARTITION_CONTEXTS
)

// predMode is an intra prediction mode, the value of intra_frame_y_mode
// and uv_mode, Section 6.10.22.
type predMode uint8

const (
	dcPred predMode = iota
	vPred
	hPred
	d45Pred
	d135Pred
	d113Pred
	d157Pred
	d203Pred
	d67Pred
	smoothPred
	smoothVPred
	smoothHPred
	paethPred
	uvCflPred
	intraModes = int(uvCflPred) // INTRA_MODES

	maxAngleDelta = 3 // MAX_ANGLE_DELTA
	angleStep     = 3 // ANGLE_STEP

	intraFilterModes = 5  // INTRA_FILTER_MODES
	cflJointSigns    = 8  // CFL_JOINT_SIGNS
	cflAlphabetSize  = 16 // CFL_ALPHABET_SIZE
	cflAlphaContexts = 6  // CFL_ALPHA_CONTEXTS

	paletteColors            = 8 // PALETTE_COLORS
	paletteSizes             = 7 // PALETTE_SIZES
	paletteNumNeighbors      = 3 // PALETTE_NUM_NEIGHBORS
	paletteColorContexts     = 5 // PALETTE_COLOR_CONTEXTS
	paletteBlockSizeContexts = 7 // PALETTE_BLOCK_SIZE_CONTEXTS
	paletteYModeContexts     = 3 // PALETTE_Y_MODE_CONTEXTS
	paletteUVModeContexts    = 2 // PALETTE_UV_MODE_CONTEXTS

	mvJoints     = 4  // MV_JOINTS
	mvClasses    = 11 // MV_CLASSES
	mvOffsetBits = 10 // MV_OFFSET_BITS
	class0Size   = 2  // CLASS0_SIZE
	mvContexts   = 2  // MV_CONTEXTS
	// mvIntrabcContext is MV_INTRABC_CONTEXT, the MvCtx of a block that
	// uses intra block copy.
	mvIntrabcContext = 1

	blockSizeGroups            = 4  // BLOCK_SIZE_GROUPS
	isInterContexts            = 4  // IS_INTER_CONTEXTS
	compInterContexts          = 5  // COMP_INTER_CONTEXTS
	skipModeContexts           = 3  // SKIP_MODE_CONTEXTS
	refContexts                = 3  // REF_CONTEXTS
	singleRefs                 = 7  // SINGLE_REFS
	newMVContexts              = 6  // NEW_MV_CONTEXTS
	zeroMVContexts             = 2  // ZERO_MV_CONTEXTS
	refMVContexts              = 6  // REF_MV_CONTEXTS
	drlModeContexts            = 3  // DRL_MODE_CONTEXTS
	interpFilterContexts       = 16 // INTERP_FILTER_CONTEXTS
	interpFilters              = 3  // INTERP_FILTERS
	segmentIDPredictedContexts = 3  // SEGMENT_ID_PREDICTED_CONTEXTS
	compRefTypeContexts        = 5  // COMP_REF_TYPE_CONTEXTS
	fwdRefs                    = 4  // FWD_REFS
	bwdRefs                    = 3  // BWD_REFS
	uniDirCompRefs             = 4  // UNIDIR_COMP_REFS
	compoundModes              = 8  // COMPOUND_MODES
	compoundModeContexts       = 8  // COMPOUND_MODE_CONTEXTS
	compNewMVCtxs              = 5  // COMP_NEWMV_CTXS
	compGroupIdxContexts       = 6  // COMP_GROUP_IDX_CONTEXTS
	compoundIdxContexts        = 6  // COMPOUND_IDX_CONTEXTS
)

// The modes of an inter block that YMode takes, Section 6.10.22, after
// the intra modes: those of a block that predicts from one reference
// frame, then the compound modes, which compound_mode codes in this
// order from NEAREST_NEARESTMV.
const (
	nearestMV        predMode = 13 // NEARESTMV
	nearMV           predMode = 14 // NEARMV
	globalMV         predMode = 15 // GLOBALMV
	newMV            predMode = 16 // NEWMV
	nearestNearestMV predMode = 17 // NEAREST_NEARESTMV
	nearNearMV       predMode = 18 // NEAR_NEARMV
	nearestNewMV     predMode = 19 // NEAREST_NEWMV
	newNearestMV     predMode = 20 // NEW_NEARESTMV
	nearNewMV        predMode = 21 // NEAR_NEWMV
	newNearMV        predMode = 22 // NEW_NEARMV
	globalGlobalMV   predMode = 23 // GLOBAL_GLOBALMV
	newNewMV         predMode = 24 // NEW_NEWMV
)

// mvCDFs holds the CDFs of the motion vector syntax of read_mv() and
// read_mv_component(), Sections 5.11.31 and 5.11.32, for one MvCtx: those
// of mv_joint, and by comp those of mv_sign, mv_class, mv_class0_bit,
// mv_class0_fr by mv_class0_bit, mv_class0_hp, mv_fr, mv_hp and mv_bit
// by i.
type mvCDFs struct {
	joint     [mvJoints + 1]uint16
	sign      [2][3]uint16
	class     [2][mvClasses + 1]uint16
	class0Bit [2][3]uint16
	class0Fr  [2][class0Size][mvJoints + 1]uint16
	class0Hp  [2][3]uint16
	fr        [2][mvJoints + 1]uint16
	hp        [2][3]uint16
	bit       [2][mvOffsetBits][3]uint16
}

// filterIntraMode is filter_intra_mode, Section 6.10.24.
type filterIntraMode uint8

const (
	filterDCPred filterIntraMode = iota
	filterVPred
	filterHPred
	filterD157Pred
	filterPaethPred
)

// The signs of CflAlphaU and CflAlphaV that cfl_alpha_signs packs,
// Section 6.10.37.
const (
	cflSignZero = 0 // CFL_SIGN_ZERO
	cflSignNeg  = 1 // CFL_SIGN_NEG
	cflSignPos  = 2 // CFL_SIGN_POS
)

// isDirectional is is_directional_mode() of Section 5.11.44.
func isDirectional(m predMode) bool { return m >= vPred && m <= d67Pred }

// blockWidth and blockHeight are Block_Width and Block_Height of Section
// 9.3, in samples.
func blockWidth(b blockSize) int  { return 4 * int(numW4[b]) }
func blockHeight(b blockSize) int { return 4 * int(numH4[b]) }

// cdfs holds the CDFs that the tile syntax of this package adapts, for
// one tile, each with the count that Section 8.2.6 keeps after its N
// values. They start as defaultCDFs (Section 9.4), with coeff from
// defaultCoeffCDFs, which init_symbol() copies for each tile when the
// frame has no primary reference frame (Section 8.2.2).
type cdfs struct {
	intraFrameYMode     [5][5][intraModes + 1]uint16
	uvModeCflNotAllowed [intraModes][intraModes + 1]uint16
	uvModeCflAllowed    [intraModes][intraModes + 2]uint16
	angleDelta          [8][2*maxAngleDelta + 2]uint16
	partitionW8         [4][5]uint16
	partitionW16        [4][11]uint16
	partitionW32        [4][11]uint16
	partitionW64        [4][11]uint16
	partitionW128       [4][9]uint16
	skip                [3][3]uint16
	intraTxTypeSet1     [2][intraModes][8]uint16
	intraTxTypeSet2     [3][intraModes][6]uint16
	filterIntra         [blockSizes][3]uint16
	filterIntraMode     [intraFilterModes + 1]uint16
	cflSign             [cflJointSigns + 1]uint16
	cflAlpha            [cflAlphaContexts][cflAlphabetSize + 1]uint16
	// The CDFs of use_intrabc and of inter_tx_type by transform set.
	intrabc         [3]uint16
	interTxTypeSet1 [2][17]uint16
	interTxTypeSet2 [13]uint16
	interTxTypeSet3 [4][3]uint16
	// mv holds the CDFs of the motion vector syntax, by MvCtx: 0 for
	// an inter block and MV_INTRABC_CONTEXT for intra block copy.
	mv [mvContexts]mvCDFs
	// The CDFs of the syntax of the mode info of an inter frame: y_mode
	// by Size_Group, is_inter, comp_mode, skip_mode, single_ref_p1 to
	// single_ref_p6 by the context and then the element, comp_ref_type,
	// uni_comp_ref to uni_comp_ref_p2, comp_ref to comp_ref_p2 and
	// comp_bwdref and comp_bwdref_p1, each by the context and then the
	// element, compound_mode, comp_group_idx, compound_idx, new_mv,
	// compound_type, wedge_index, zero_mv, ref_mv, drl_mode,
	// interp_filter, motion_mode, use_obmc, interintra, interintra_mode,
	// wedge_interintra and seg_id_predicted.
	yMode              [blockSizeGroups][intraModes + 1]uint16
	isInter            [isInterContexts][3]uint16
	compMode           [compInterContexts][3]uint16
	skipMode           [skipModeContexts][3]uint16
	singleRef          [refContexts][singleRefs - 1][3]uint16
	compRefType        [compRefTypeContexts][3]uint16
	uniCompRef         [refContexts][uniDirCompRefs - 1][3]uint16
	compRef            [refContexts][fwdRefs - 1][3]uint16
	compBwdRef         [refContexts][bwdRefs - 1][3]uint16
	compoundMode       [compoundModeContexts][compoundModes + 1]uint16
	compGroupIdx       [compGroupIdxContexts][3]uint16
	compoundIdx        [compoundIdxContexts][3]uint16
	compoundType       [blockSizes][compoundTypes + 1]uint16
	wedgeIndex         [blockSizes][wedgeTypes + 1]uint16
	newMV              [newMVContexts][3]uint16
	zeroMV             [zeroMVContexts][3]uint16
	refMV              [refMVContexts][3]uint16
	drlMode            [drlModeContexts][3]uint16
	interpFilter       [interpFilterContexts][interpFilters + 1]uint16
	motionMode         [blockSizes][motionModes + 1]uint16
	useOBMC            [blockSizes][3]uint16
	interIntra         [blockSizeGroups - 1][3]uint16
	interIntraMode     [blockSizeGroups - 1][interIntraModes + 1]uint16
	wedgeInterIntra    [blockSizes][3]uint16
	segmentIDPredicted [segmentIDPredictedContexts][3]uint16
	paletteYMode       [paletteBlockSizeContexts][paletteYModeContexts][3]uint16
	paletteUVMode      [paletteUVModeContexts][3]uint16
	paletteYSize       [paletteBlockSizeContexts][paletteSizes + 1]uint16
	paletteUVSize      [paletteBlockSizeContexts][paletteSizes + 1]uint16
	paletteSize2Y      [paletteColorContexts][3]uint16
	paletteSize3Y      [paletteColorContexts][4]uint16
	paletteSize4Y      [paletteColorContexts][5]uint16
	paletteSize5Y      [paletteColorContexts][6]uint16
	paletteSize6Y      [paletteColorContexts][7]uint16
	paletteSize7Y      [paletteColorContexts][8]uint16
	paletteSize8Y      [paletteColorContexts][9]uint16
	paletteSize2UV     [paletteColorContexts][3]uint16
	paletteSize3UV     [paletteColorContexts][4]uint16
	paletteSize4UV     [paletteColorContexts][5]uint16
	paletteSize5UV     [paletteColorContexts][6]uint16
	paletteSize6UV     [paletteColorContexts][7]uint16
	paletteSize7UV     [paletteColorContexts][8]uint16
	paletteSize8UV     [paletteColorContexts][9]uint16
	// The CDFs of segment_id, delta_q_abs and delta_lf_abs, without and
	// with delta_lf_multi.
	segmentID    [segmentIDContexts][maxSegments + 1]uint16
	deltaQ       [deltaQSmall + 2]uint16
	deltaLF      [deltaLFSmall + 2]uint16
	deltaLFMulti [frameLFCount][deltaLFSmall + 2]uint16
	// The CDFs of tx_depth, by Max_Tx_Depth, and of txfm_split.
	tx8x8     [txSizeContexts][maxTxDepth + 1]uint16
	tx16x16   [txSizeContexts][maxTxDepth + 2]uint16
	tx32x32   [txSizeContexts][maxTxDepth + 2]uint16
	tx64x64   [txSizeContexts][maxTxDepth + 2]uint16
	txfmSplit [txfmPartitionContexts][3]uint16
	// The CDFs of use_wiener, use_sgrproj and restoration_type.
	useWiener       [3]uint16
	useSgrproj      [3]uint16
	restorationType [RestoreSwitchable + 1]uint16
	// coeff holds the CDFs of the coefficients, whose defaults depend
	// on base_q_idx.
	coeff coeffCDFs
}

// partitionCDF returns the CDF of partition for a block of size bSize,
// whose width is 1 << bsl mode info units, with the context ctx, as the
// CDF selection process of Section 8.3.2 selects it.
func (c *cdfs) partitionCDF(bsl, ctx int) []uint16 {
	switch bsl {
	case 1:
		return c.partitionW8[ctx][:]
	case 2:
		return c.partitionW16[ctx][:]
	case 3:
		return c.partitionW32[ctx][:]
	case 4:
		return c.partitionW64[ctx][:]
	}
	return c.partitionW128[ctx][:]
}

// splitOrCDF returns the CDF of split_or_horz, with horz, or of
// split_or_vert, without, from the CDF of partition for a block of size
// bSize, as Section 8.3.2 constructs them: the probability of the
// partitions that split the block in the direction that does not fit is
// given to PARTITION_SPLIT.
func splitOrCDF(partitionCDF []uint16, bSize blockSize, horz bool) [3]uint16 {
	p := func(t partition) int { return int(partitionCDF[t]) - int(partitionCDF[t-1]) }
	var psum int
	if horz {
		psum = p(partitionVert) + p(partitionSplit) + p(partitionHorzA) + p(partitionVertA) + p(partitionVertB)
		if bSize != block128x128 {
			psum += p(partitionVert4)
		}
	} else {
		psum = p(partitionHorz) + p(partitionSplit) + p(partitionHorzA) + p(partitionHorzB) + p(partitionVertA)
		if bSize != block128x128 {
			psum += p(partitionHorz4)
		}
	}
	return [3]uint16{uint16(1<<15 - psum), 1 << 15, 0}
}
