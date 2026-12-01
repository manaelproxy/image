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

// Tables of Section 9.3 and of the sections cited with them, copied from
// the specification. The comment on each gives its name there.

// numW4 is Num_4x4_Blocks_Wide, the width of each block size in units of
// 4 samples.
var numW4 = [blockSizes]uint8{1, 1, 2, 2, 2, 4, 4, 4, 8, 8, 8, 16, 16, 16, 32, 32, 1, 4, 2, 8, 4, 16}

// numH4 is Num_4x4_Blocks_High, its height in units of 4 samples.
var numH4 = [blockSizes]uint8{1, 2, 1, 2, 4, 2, 4, 8, 4, 8, 16, 8, 16, 32, 16, 32, 4, 1, 8, 2, 16, 4}

// miWidthLog2 is Mi_Width_Log2, the base 2 logarithm of numW4.
var miWidthLog2 = [blockSizes]uint8{0, 0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 5, 5, 0, 2, 1, 3, 2, 4}

// miHeightLog2 is Mi_Height_Log2, the base 2 logarithm of numH4.
var miHeightLog2 = [blockSizes]uint8{0, 1, 0, 1, 2, 1, 2, 3, 2, 3, 4, 3, 4, 5, 4, 5, 2, 0, 3, 1, 4, 2}

// partitionSubsize is Partition_Subsize, the size of the largest sub-
// block of each partition of a square block.
var partitionSubsize = [numPartitions][blockSizes]blockSize{
	{block4x4, blockInvalid, blockInvalid, block8x8, blockInvalid, blockInvalid, block16x16, blockInvalid, blockInvalid, block32x32, blockInvalid, blockInvalid, block64x64, blockInvalid, blockInvalid, block128x128, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block8x4, blockInvalid, blockInvalid, block16x8, blockInvalid, blockInvalid, block32x16, blockInvalid, blockInvalid, block64x32, blockInvalid, blockInvalid, block128x64, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block4x8, blockInvalid, blockInvalid, block8x16, blockInvalid, blockInvalid, block16x32, blockInvalid, blockInvalid, block32x64, blockInvalid, blockInvalid, block64x128, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block4x4, blockInvalid, blockInvalid, block8x8, blockInvalid, blockInvalid, block16x16, blockInvalid, blockInvalid, block32x32, blockInvalid, blockInvalid, block64x64, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block8x4, blockInvalid, blockInvalid, block16x8, blockInvalid, blockInvalid, block32x16, blockInvalid, blockInvalid, block64x32, blockInvalid, blockInvalid, block128x64, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block8x4, blockInvalid, blockInvalid, block16x8, blockInvalid, blockInvalid, block32x16, blockInvalid, blockInvalid, block64x32, blockInvalid, blockInvalid, block128x64, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block4x8, blockInvalid, blockInvalid, block8x16, blockInvalid, blockInvalid, block16x32, blockInvalid, blockInvalid, block32x64, blockInvalid, blockInvalid, block64x128, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, block4x8, blockInvalid, blockInvalid, block8x16, blockInvalid, blockInvalid, block16x32, blockInvalid, blockInvalid, block32x64, blockInvalid, blockInvalid, block64x128, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, block16x4, blockInvalid, blockInvalid, block32x8, blockInvalid, blockInvalid, block64x16, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
	{blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, block4x16, blockInvalid, blockInvalid, block8x32, blockInvalid, blockInvalid, block16x64, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid, blockInvalid},
}

// subsampledSize is Subsampled_Size of Section 5.11.38, the size of a
// block in a plane subsampled by [subsampling_x][subsampling_y].
var subsampledSize = [blockSizes][2][2]blockSize{
	{
		{block4x4, block4x4},
		{block4x4, block4x4},
	},
	{
		{block4x8, block4x4},
		{blockInvalid, block4x4},
	},
	{
		{block8x4, blockInvalid},
		{block4x4, block4x4},
	},
	{
		{block8x8, block8x4},
		{block4x8, block4x4},
	},
	{
		{block8x16, block8x8},
		{blockInvalid, block4x8},
	},
	{
		{block16x8, blockInvalid},
		{block8x8, block8x4},
	},
	{
		{block16x16, block16x8},
		{block8x16, block8x8},
	},
	{
		{block16x32, block16x16},
		{blockInvalid, block8x16},
	},
	{
		{block32x16, blockInvalid},
		{block16x16, block16x8},
	},
	{
		{block32x32, block32x16},
		{block16x32, block16x16},
	},
	{
		{block32x64, block32x32},
		{blockInvalid, block16x32},
	},
	{
		{block64x32, blockInvalid},
		{block32x32, block32x16},
	},
	{
		{block64x64, block64x32},
		{block32x64, block32x32},
	},
	{
		{block64x128, block64x64},
		{blockInvalid, block32x64},
	},
	{
		{block128x64, blockInvalid},
		{block64x64, block64x32},
	},
	{
		{block128x128, block128x64},
		{block64x128, block64x64},
	},
	{
		{block4x16, block4x8},
		{blockInvalid, block4x8},
	},
	{
		{block16x4, blockInvalid},
		{block8x4, block8x4},
	},
	{
		{block8x32, block8x16},
		{blockInvalid, block4x16},
	},
	{
		{block32x8, blockInvalid},
		{block16x8, block16x4},
	},
	{
		{block16x64, block16x32},
		{blockInvalid, block8x32},
	},
	{
		{block64x16, blockInvalid},
		{block32x16, block32x8},
	},
}

// maxTxSizeRect is Max_Tx_Size_Rect, the largest transform size of each
// block size.
var maxTxSizeRect = [blockSizes]txSize{tx4x4, tx4x8, tx8x4, tx8x8, tx8x16, tx16x8, tx16x16, tx16x32, tx32x16, tx32x32, tx32x64, tx64x32, tx64x64, tx64x64, tx64x64, tx64x64, tx4x16, tx16x4, tx8x32, tx32x8, tx16x64, tx64x16}

// maxTxDepthOf is Max_Tx_Depth, the number of times the largest
// transform size of each block size splits down to TX_4X4, of which
// tx_depth codes at most MAX_TX_DEPTH.
var maxTxDepthOf = [blockSizes]uint8{0, 1, 1, 1, 2, 2, 2, 3, 3, 3, 4, 4, 4, 4, 4, 4, 2, 2, 3, 3, 4, 4}

// splitTxSize is Split_Tx_Size, the transform size that each splits
// into.
var splitTxSize = [txSizes]txSize{
	tx4x4, tx4x4, tx8x8, tx16x16, tx32x32, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16, tx16x16, tx32x32, tx32x32,
	tx4x8, tx8x4, tx8x16, tx16x8, tx16x32, tx32x16,
}

// txWidth is Tx_Width, the width of each transform size in samples.
var txWidth = [txSizes]uint8{4, 8, 16, 32, 64, 4, 8, 8, 16, 16, 32, 32, 64, 4, 16, 8, 32, 16, 64}

// txHeight is Tx_Height, its height in samples.
var txHeight = [txSizes]uint8{4, 8, 16, 32, 64, 8, 4, 16, 8, 32, 16, 64, 32, 16, 4, 32, 8, 64, 16}

// txWidthLog2 is Tx_Width_Log2.
var txWidthLog2 = [txSizes]uint8{2, 3, 4, 5, 6, 2, 3, 3, 4, 4, 5, 5, 6, 2, 4, 3, 5, 4, 6}

// txHeightLog2 is Tx_Height_Log2.
var txHeightLog2 = [txSizes]uint8{2, 3, 4, 5, 6, 3, 2, 4, 3, 5, 4, 6, 5, 4, 2, 5, 3, 6, 4}

// modeToAngle is Mode_To_Angle of Section 7.11.2.4, the nominal angle in
// degrees of each directional mode.
var modeToAngle = [intraModes]int16{0, 90, 180, 45, 135, 113, 157, 203, 67, 0, 0, 0, 0}

// drIntraDerivative is Dr_Intra_Derivative of Section 7.11.2.4, the step
// of a directional prediction per row or column, in 1/64 samples, by
// angle.
var drIntraDerivative = [90]int32{0, 0, 0, 1023, 0, 0, 547, 0, 0, 372, 0, 0, 0, 0, 273, 0, 0, 215, 0, 0, 178, 0, 0, 151, 0, 0, 132, 0, 0, 116, 0, 0, 102, 0, 0, 0, 90, 0, 0, 80, 0, 0, 71, 0, 0, 64, 0, 0, 57, 0, 0, 51, 0, 0, 45, 0, 0, 0, 40, 0, 0, 35, 0, 0, 31, 0, 0, 27, 0, 0, 23, 0, 0, 19, 0, 0, 15, 0, 0, 0, 0, 11, 0, 0, 7, 0, 0, 3, 0, 0}

// intraModeContext is Intra_Mode_Context of Section 8.3.2, which groups
// the modes of the neighbouring blocks for the context of
// intra_frame_y_mode.
var intraModeContext = [intraModes]uint8{0, 1, 2, 3, 4, 4, 4, 4, 3, 0, 1, 2, 0}

// smWeights holds Sm_Weights_Tx_4x4 to Sm_Weights_Tx_64x64 of Section
// 7.11.2.6, indexed by the base 2 logarithm of the width or height
// that they weight.
var smWeights = [7][]uint8{
	// Sm_Weights_Tx_4x4
	2: {255, 149, 85, 64},
	// Sm_Weights_Tx_8x8
	3: {255, 197, 146, 105, 73, 50, 37, 32},
	// Sm_Weights_Tx_16x16
	4: {255, 225, 196, 170, 145, 123, 102, 84, 68, 54, 43, 33, 26, 20, 17, 16},
	// Sm_Weights_Tx_32x32
	5: {255, 240, 225, 210, 196, 182, 169, 157, 145, 133, 122, 111, 101, 92, 83, 74, 66, 59, 52, 45, 39, 34, 29, 25, 21, 17, 14, 12, 10, 9, 8, 8},
	// Sm_Weights_Tx_64x64
	6: {255, 248, 240, 233, 225, 218, 210, 203, 196, 189, 182, 176, 169, 163, 156, 150, 144, 138, 133, 127, 121, 116, 111, 106, 101, 96, 91, 86, 82, 77, 73, 69, 65, 61, 57, 54, 50, 47, 44, 41, 38, 35, 32, 29, 27, 25, 22, 20, 18, 16, 15, 13, 12, 10, 9, 8, 7, 6, 6, 5, 5, 4, 4, 4},
}

// intraFilterTaps is Intra_Filter_Taps of Section 7.11.2.3: for each
// filter_intra_mode and each sample of a 4 × 2 block, the weights of
// the 7 neighbouring samples p.
var intraFilterTaps = [intraFilterModes][8][7]int8{
	{
		{-6, 10, 0, 0, 0, 12, 0},
		{-5, 2, 10, 0, 0, 9, 0},
		{-3, 1, 1, 10, 0, 7, 0},
		{-3, 1, 1, 2, 10, 5, 0},
		{-4, 6, 0, 0, 0, 2, 12},
		{-3, 2, 6, 0, 0, 2, 9},
		{-3, 2, 2, 6, 0, 2, 7},
		{-3, 1, 2, 2, 6, 3, 5},
	},
	{
		{-10, 16, 0, 0, 0, 10, 0},
		{-6, 0, 16, 0, 0, 6, 0},
		{-4, 0, 0, 16, 0, 4, 0},
		{-2, 0, 0, 0, 16, 2, 0},
		{-10, 16, 0, 0, 0, 0, 10},
		{-6, 0, 16, 0, 0, 0, 6},
		{-4, 0, 0, 16, 0, 0, 4},
		{-2, 0, 0, 0, 16, 0, 2},
	},
	{
		{-8, 8, 0, 0, 0, 16, 0},
		{-8, 0, 8, 0, 0, 16, 0},
		{-8, 0, 0, 8, 0, 16, 0},
		{-8, 0, 0, 0, 8, 16, 0},
		{-4, 4, 0, 0, 0, 0, 16},
		{-4, 0, 4, 0, 0, 0, 16},
		{-4, 0, 0, 4, 0, 0, 16},
		{-4, 0, 0, 0, 4, 0, 16},
	},
	{
		{-2, 8, 0, 0, 0, 10, 0},
		{-1, 3, 8, 0, 0, 6, 0},
		{-1, 2, 3, 8, 0, 4, 0},
		{0, 1, 2, 3, 8, 2, 0},
		{-1, 4, 0, 0, 0, 3, 10},
		{-1, 3, 4, 0, 0, 4, 6},
		{-1, 2, 3, 4, 0, 4, 4},
		{-1, 2, 2, 3, 4, 3, 3},
	},
	{
		{-12, 14, 0, 0, 0, 14, 0},
		{-10, 0, 14, 0, 0, 12, 0},
		{-9, 0, 0, 14, 0, 11, 0},
		{-8, 0, 0, 0, 14, 10, 0},
		{-10, 12, 0, 0, 0, 0, 14},
		{-9, 1, 12, 0, 0, 0, 12},
		{-8, 0, 0, 12, 0, 1, 11},
		{-7, 0, 0, 1, 12, 1, 9},
	},
}

// filterIntraModeToIntraDir is Filter_Intra_Mode_To_Intra_Dir of
// Section 8.3.2, the mode whose CDFs code the transform type of a block
// that uses filter intra.
var filterIntraModeToIntraDir = [intraFilterModes]predMode{dcPred, vPred, hPred, d157Pred, dcPred}

// intraEdgeKernel is Intra_Edge_Kernel of Section 7.11.2.12, the taps of
// the intra edge filter by strength minus one.
var intraEdgeKernel = [3][5]int32{
	{0, 4, 8, 4, 0},
	{0, 5, 6, 5, 0},
	{2, 4, 4, 4, 2},
}
