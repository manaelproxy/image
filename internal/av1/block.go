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
)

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
