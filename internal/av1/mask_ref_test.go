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

// refWedgeMasks is WedgeMasks, written as initialise_wedge_mask_table()
// of Section 7.11.3.11 gives it, by block size, wedge_sign, wedge_index,
// row and column, for the block sizes that Wedge_Bits gives wedges.
func refWedgeMasks() map[blockSize][2][wedgeTypes][][]int {
	const maskMasterSize = 64
	var masterMask [6][maskMasterSize][maskMasterSize]int
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	w, h := maskMasterSize, maskMasterSize
	for j := range w {
		shift := maskMasterSize / 4
		for i := 0; i < h; i += 2 {
			masterMask[wedgeOblique63][i][j] = int(wedgeMasterObliqueEven[clip3(0, maskMasterSize-1, j-shift)])
			shift -= 1
			masterMask[wedgeOblique63][i+1][j] = int(wedgeMasterObliqueOdd[clip3(0, maskMasterSize-1, j-shift)])
			masterMask[wedgeVertical][i][j] = int(wedgeMasterVertical[j])
			masterMask[wedgeVertical][i+1][j] = int(wedgeMasterVertical[j])
		}
	}
	for i := range h {
		for j := range w {
			msk := masterMask[wedgeOblique63][i][j]
			masterMask[wedgeOblique27][j][i] = msk
			masterMask[wedgeOblique117][i][w-1-j] = 64 - msk
			masterMask[wedgeOblique153][w-1-j][i] = 64 - msk
			masterMask[wedgeHorizontal][j][i] = masterMask[wedgeVertical][i][j]
		}
	}
	blockShape := func(bsize blockSize) int {
		w4, h4 := int(numW4[bsize]), int(numH4[bsize])
		if h4 > w4 {
			return 0
		} else if h4 < w4 {
			return 1
		}
		return 2
	}
	wedgeMasks := map[blockSize][2][wedgeTypes][][]int{}
	for bsize := block8x8; bsize < blockSizes; bsize++ {
		if wedgeBits[bsize] > 0 {
			w := 4 * int(numW4[bsize])
			h := 4 * int(numH4[bsize])
			var masks [2][wedgeTypes][][]int
			for wedge := range wedgeTypes {
				dir := wedgeCodebook[blockShape(bsize)][wedge][0]
				xoff := maskMasterSize/2 - ((int(wedgeCodebook[blockShape(bsize)][wedge][1]) * w) >> 3)
				yoff := maskMasterSize/2 - ((int(wedgeCodebook[blockShape(bsize)][wedge][2]) * h) >> 3)
				sum := 0
				for i := range w {
					sum += masterMask[dir][yoff][xoff+i]
				}
				for i := 1; i < h; i++ {
					sum += masterMask[dir][yoff+i][xoff]
				}
				avg := (sum + (w+h-1)/2) / (w + h - 1)
				flipSign := 0
				if avg < 32 {
					flipSign = 1
				}
				masks[flipSign][wedge] = make([][]int, h)
				masks[1-flipSign][wedge] = make([][]int, h)
				for i := range h {
					masks[flipSign][wedge][i] = make([]int, w)
					masks[1-flipSign][wedge][i] = make([]int, w)
					for j := range w {
						masks[flipSign][wedge][i][j] = masterMask[dir][yoff+i][xoff+j]
						masks[1-flipSign][wedge][i][j] = 64 - masterMask[dir][yoff+i][xoff+j]
					}
				}
			}
			wedgeMasks[bsize] = masks
		}
	}
	return wedgeMasks
}

// refMask is Mask of the inter prediction process of Section 7.11.3.1,
// in rows, as the processes of Sections 7.11.3.11 to 7.11.3.13 give it
// for compound_type typ: the wedge mask for a block of size bSize, the
// difference weight mask of the luma predictions preds, or the intra
// mode variant mask of a plane of w × h samples.
func refMask(typ compoundType, bSize blockSize, wedgeSign, wedgeIndex, maskType int, mode interIntraMode, preds [2][]int32, w, h, bitDepth, interPostRound int) [][]int {
	mask := make([][]int, h)
	for i := range mask {
		mask[i] = make([]int, w)
	}
	switch typ {
	case compoundWedge:
		return refWedgeMasks()[bSize][wedgeSign][wedgeIndex]
	case compoundDiffWtd:
		// Section 7.11.3.12.
		for i := range h {
			for j := range w {
				diff := int(preds[0][i*w+j] - preds[1][i*w+j])
				if diff < 0 {
					diff = -diff
				}
				diff = int(round2(int32(diff), (bitDepth-8)+interPostRound))
				m := min(max(0, 38+diff/16), 64)
				if maskType == 1 {
					mask[i][j] = 64 - m
				} else {
					mask[i][j] = m
				}
			}
		}
	case compoundIntra:
		// Section 7.11.3.13.
		sizeScale := 128 / max(h, w)
		for i := range h {
			for j := range w {
				switch mode {
				case iiVPred:
					mask[i][j] = int(iiWeights1d[i*sizeScale])
				case iiHPred:
					mask[i][j] = int(iiWeights1d[j*sizeScale])
				case iiSmoothPred:
					mask[i][j] = int(iiWeights1d[min(i, j)*sizeScale])
				default:
					mask[i][j] = 32
				}
			}
		}
	}
	return mask
}

// refMaskBlend is the mask blend process of Section 7.11.3.14 for a
// region of w × h samples of a plane subsampled by subX and subY, with
// Mask mask: it blends the predictions preds, or for interintra the
// prediction preds[ 0 ] with the intra prediction cur, in rows of w, and
// returns the samples, in rows of w.
func refMaskBlend(mask [][]int, preds [2][]int32, cur []uint16, subX, subY, w, h int, interintra, wedgeInterintra bool, bitDepth, interPostRound int) []uint16 {
	clip1 := func(v int32) int32 { return min(max(v, 0), 1<<bitDepth-1) }
	round2 := func(x int32, n int) int32 {
		if n == 0 {
			return x
		}
		return (x + 1<<(n-1)) >> n
	}
	out := make([]uint16, w*h)
	for y := range h {
		for x := range w {
			var m int32
			if (subX == 0 && subY == 0) || (interintra && !wedgeInterintra) {
				m = int32(mask[y][x])
			} else if subX == 1 && subY == 0 {
				m = round2(int32(mask[y][2*x]+mask[y][2*x+1]), 1)
			} else {
				m = round2(int32(mask[2*y][2*x]+mask[2*y][2*x+1]+mask[2*y+1][2*x]+mask[2*y+1][2*x+1]), 2)
			}
			if interintra {
				pred0 := clip1(round2(preds[0][y*w+x], interPostRound))
				pred1 := int32(cur[y*w+x])
				out[y*w+x] = uint16(round2(m*pred1+(64-m)*pred0, 6))
			} else {
				pred0 := preds[0][y*w+x]
				pred1 := preds[1][y*w+x]
				out[y*w+x] = uint16(clip1(round2(m*pred0+(64-m)*pred1, 6+interPostRound)))
			}
		}
	}
	return out
}
