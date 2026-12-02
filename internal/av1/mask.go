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

import "sync"

// The masks that blend the two predictions of a block with masked
// compound prediction, COMPOUND_WEDGE or COMPOUND_DIFFWTD, and the inter
// and intra predictions of a block with inter-intra prediction: the
// wedge mask process of Section 7.11.3.11, the difference weight mask
// process of Section 7.11.3.12, the intra mode variant mask process of
// Section 7.11.3.13 and the mask blend process of Section 7.11.3.14.

// Constants of Section 3 for the masks.
const (
	maskMasterSize = 64  // MASK_MASTER_SIZE
	wedgeTypes     = 16  // WEDGE_TYPES
	maxSBSize      = 128 // MAX_SB_SIZE
)

// compoundType is compound_type, Section 6.10.26, in the order of its
// values: the first two are those that the syntax element codes, and
// the others those that read_compound_type() infers.
type compoundType uint8

const (
	compoundWedge    compoundType = iota // COMPOUND_WEDGE
	compoundDiffWtd                      // COMPOUND_DIFFWTD
	compoundAverage                      // COMPOUND_AVERAGE
	compoundIntra                        // COMPOUND_INTRA
	compoundDistance                     // COMPOUND_DISTANCE

	compoundTypes = 2 // COMPOUND_TYPES
)

// interIntraMode is interintra_mode, Section 6.10.25.
type interIntraMode uint8

const (
	iiDCPred     interIntraMode = iota // II_DC_PRED
	iiVPred                            // II_V_PRED
	iiHPred                            // II_H_PRED
	iiSmoothPred                       // II_SMOOTH_PRED

	interIntraModes = 4 // INTERINTRA_MODES
)

// interIntraIntraModes are the intra modes that compute_prediction()
// (Section 5.11.33) predicts a block of inter-intra prediction with, by
// interintra_mode.
var interIntraIntraModes = [interIntraModes]predMode{dcPred, vPred, hPred, smoothPred}

// wedgeBits is Wedge_Bits of Section 9.3, by block size: 4 for the sizes
// that COMPOUND_WEDGE and wedge_interintra can blend, from 8 × 8 to
// 32 × 32 with 8 × 32 and 32 × 8, and 0 for the others.
var wedgeBits = [blockSizes]uint8{0, 0, 0, 4, 4, 4, 4, 4, 4, 4, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 0, 0}

// The wedge directions of Section 7.11.3.11.
const (
	wedgeHorizontal = iota // WEDGE_HORIZONTAL
	wedgeVertical          // WEDGE_VERTICAL
	wedgeOblique27         // WEDGE_OBLIQUE27
	wedgeOblique63         // WEDGE_OBLIQUE63
	wedgeOblique117        // WEDGE_OBLIQUE117
	wedgeOblique153        // WEDGE_OBLIQUE153
	wedgeDirections
)

// Wedge_Master_Oblique_Odd, Wedge_Master_Oblique_Even and
// Wedge_Master_Vertical of Section 7.11.3.11.
var (
	wedgeMasterObliqueOdd = [maskMasterSize]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2, 6, 18,
		37, 53, 60, 63, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
		64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
	}
	wedgeMasterObliqueEven = [maskMasterSize]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 4, 11, 27,
		46, 58, 62, 63, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
		64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
	}
	wedgeMasterVertical = [maskMasterSize]uint8{
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 7, 21,
		43, 57, 62, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
		64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64, 64,
	}
)

// wedgeCodebook is Wedge_Codebook of Section 7.11.3.11, by
// block_shape(): the direction, and the offsets in eighths of the block
// across and down, of each wedge.
var wedgeCodebook = [3][wedgeTypes][3]uint8{
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 4}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeVertical, 2, 4}, {wedgeVertical, 4, 4}, {wedgeVertical, 6, 4}, {wedgeHorizontal, 4, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
	{
		{wedgeOblique27, 4, 4}, {wedgeOblique63, 4, 4}, {wedgeOblique117, 4, 4}, {wedgeOblique153, 4, 4},
		{wedgeHorizontal, 4, 2}, {wedgeHorizontal, 4, 6}, {wedgeVertical, 2, 4}, {wedgeVertical, 6, 4},
		{wedgeOblique27, 4, 2}, {wedgeOblique27, 4, 6}, {wedgeOblique153, 4, 2}, {wedgeOblique153, 4, 6},
		{wedgeOblique63, 2, 4}, {wedgeOblique63, 6, 4}, {wedgeOblique117, 2, 4}, {wedgeOblique117, 6, 4},
	},
}

// blockShape is block_shape() of Section 7.11.3.11: 0 for a block
// taller than it is wide, 1 for one wider than it is tall, and 2 for a
// square one.
func blockShape(bSize blockSize) int {
	w4, h4 := numW4[bSize], numH4[bSize]
	switch {
	case h4 > w4:
		return 0
	case h4 < w4:
		return 1
	}
	return 2
}

// wedgeMaskTable is WedgeMasks of Section 7.11.3.11, by block size,
// wedge_sign and wedge_index: the mask of each wedge, of the size of the
// block, in rows, for the block sizes that Wedge_Bits gives wedges. It
// is built by initialise_wedge_mask_table() the first time a block
// blends with a wedge.
var wedgeMaskTable = sync.OnceValue(func() *[blockSizes][2][wedgeTypes][]uint8 {
	// MasterMask, by direction, row and column.
	var master [wedgeDirections][maskMasterSize][maskMasterSize]uint8
	const n = maskMasterSize
	clip := func(v int) int { return min(max(v, 0), n-1) }
	for j := range n {
		shift := n / 4
		for i := 0; i < n; i += 2 {
			master[wedgeOblique63][i][j] = wedgeMasterObliqueEven[clip(j-shift)]
			shift--
			master[wedgeOblique63][i+1][j] = wedgeMasterObliqueOdd[clip(j-shift)]
			master[wedgeVertical][i][j] = wedgeMasterVertical[j]
			master[wedgeVertical][i+1][j] = wedgeMasterVertical[j]
		}
	}
	for i := range n {
		for j := range n {
			msk := master[wedgeOblique63][i][j]
			master[wedgeOblique27][j][i] = msk
			master[wedgeOblique117][i][n-1-j] = 64 - msk
			master[wedgeOblique153][n-1-j][i] = 64 - msk
			master[wedgeHorizontal][j][i] = master[wedgeVertical][i][j]
		}
	}
	masks := new([blockSizes][2][wedgeTypes][]uint8)
	for bSize := block8x8; bSize < blockSizes; bSize++ {
		if wedgeBits[bSize] == 0 {
			continue
		}
		w, h := blockWidth(bSize), blockHeight(bSize)
		for wedge := range wedgeTypes {
			code := &wedgeCodebook[blockShape(bSize)][wedge]
			dir := code[0]
			xoff := n/2 - int(code[1])*w>>3
			yoff := n/2 - int(code[2])*h>>3
			sum := 0
			for i := range w {
				sum += int(master[dir][yoff][xoff+i])
			}
			for i := 1; i < h; i++ {
				sum += int(master[dir][yoff+i][xoff])
			}
			avg := (sum + (w+h-1)/2) / (w + h - 1)
			flipSign := b2i(avg < 32)
			m, flipped := make([]uint8, w*h), make([]uint8, w*h)
			for i := range h {
				for j := range w {
					v := master[dir][yoff+i][xoff+j]
					m[i*w+j], flipped[i*w+j] = v, 64-v
				}
			}
			masks[bSize][flipSign][wedge], masks[bSize][1-flipSign][wedge] = m, flipped
		}
	}
	return masks
})

// wedgeMask is the wedge mask process of Section 7.11.3.11: the mask of
// the wedge wedgeIndex of sign wedgeSign for a block of size bSize, in
// rows of Block_Width[ bSize ].
func wedgeMask(bSize blockSize, wedgeSign, wedgeIndex int) []uint8 {
	return wedgeMaskTable()[bSize][wedgeSign][wedgeIndex]
}

// diffWtdMask is the difference weight mask process of Section
// 7.11.3.12: it sets mask, in rows of w, from the two predictions preds
// of the luma of a block of w × h samples at bitDepth, with
// InterPostRound postRound, by how much they differ at each sample, the
// weight of the first growing with the difference, or that of the
// second if maskType, mask_type, is 1.
func diffWtdMask(mask []uint8, preds [2][]int32, w, h, bitDepth, postRound, maskType int) {
	shift := bitDepth - 8 + postRound
	for i, p0 := range preds[0][:w*h] {
		diff := p0 - preds[1][i]
		m := uint8(min(38+round2(max(diff, -diff), shift)/16, 64))
		if maskType == 1 {
			m = 64 - m
		}
		mask[i] = m
	}
}

// iiWeights1d is Ii_Weights_1d of Section 7.11.3.13.
var iiWeights1d = [maxSBSize]uint8{
	60, 58, 56, 54, 52, 50, 48, 47, 45, 44, 42, 41, 39, 38, 37, 35, 34, 33, 32,
	31, 30, 29, 28, 27, 26, 25, 24, 23, 22, 22, 21, 20, 19, 19, 18, 18, 17, 16,
	16, 15, 15, 14, 14, 13, 13, 12, 12, 12, 11, 11, 10, 10, 10, 9, 9, 9, 8,
	8, 8, 8, 7, 7, 7, 7, 6, 6, 6, 6, 6, 5, 5, 5, 5, 5, 4, 4,
	4, 4, 4, 4, 4, 4, 3, 3, 3, 3, 3, 3, 3, 3, 3, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
}

// intraVariantMask is the intra mode variant mask process of Section
// 7.11.3.13: it sets mask, in rows of w, to the weights of the intra
// prediction of a block of w × h samples of a plane with inter-intra
// prediction of interintra_mode mode, which fall away from the edges
// that the mode predicts from.
func intraVariantMask(mask []uint8, mode interIntraMode, w, h int) {
	sizeScale := maxSBSize / max(h, w)
	for i := range h {
		row := mask[i*w:][:w]
		switch mode {
		case iiVPred:
			fill(row, iiWeights1d[i*sizeScale])
		case iiHPred:
			for j := range row {
				row[j] = iiWeights1d[j*sizeScale]
			}
		case iiSmoothPred:
			for j := range row {
				row[j] = iiWeights1d[min(i, j)*sizeScale]
			}
		default:
			fill(row, 32)
		}
	}
}

// maskWeight is the weight m of the mask blend process of Section
// 7.11.3.14 at the sample x, y of a plane subsampled by subX and subY,
// from mask, in rows of stride, of the luma of the block, or of the
// plane itself if the plane is not subsampled.
func maskWeight(mask []uint8, stride, x, y, subX, subY int) int32 {
	switch {
	case subX == 0 && subY == 0:
		return int32(mask[y*stride+x])
	case subY == 0:
		row := mask[y*stride+2*x:]
		return round2(int32(row[0])+int32(row[1]), 1)
	}
	row0, row1 := mask[2*y*stride+2*x:], mask[(2*y+1)*stride+2*x:]
	return round2(int32(row0[0])+int32(row0[1])+int32(row1[0])+int32(row1[1]), 2)
}
