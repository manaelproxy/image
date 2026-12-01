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

// The transform size of a block. Without TX_MODE_SELECT every block of a
// frame is coded with the largest transform size it allows, TX_4X4 if it
// is lossless; with it, an intra block codes with tx_depth how many times
// that size is split, and a block that uses intra block copy, the only
// inter block of an intra frame, codes a tree of transform sizes with
// txfm_split. The processes here are those of Sections 5.11.15 to
// 5.11.17 and 5.11.36, and the CDF selection of Section 8.3.2 for
// tx_depth and txfm_split, with is_inter equal to use_intrabc.

// blockTxSize codes read_block_tx_size(), Section 5.11.16, for the
// current block, whose mode info is coded, and sets TxSize, and in a
// frame with TX_MODE_SELECT, whose contexts read them, InterTxSizes over
// the block. When writing, TxSize is b.txSize, which the chooser sets, or
// for a block that codes a transform size tree, the transform sizes are
// those the chooser set in InterTxSizes over the block.
func (t *tileCoder) blockTxSize() {
	f, b := t.f, &t.b
	if f.interTxSizes == nil {
		t.txSizeSyntax(true)
		return
	}
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	if b.miSize > block4x4 && b.useIntrabc && !b.skip && !b.lossless {
		maxTxSz := maxTxSizeRect[b.miSize]
		txW4, txH4 := int(txWidth[maxTxSz])>>2, int(txHeight[maxTxSz])>>2
		split := false
		for row := b.miRow; row < b.miRow+bh4; row += txH4 {
			for col := b.miCol; col < b.miCol+bw4; col += txW4 {
				split = t.varTxSize(row, col, maxTxSz, 0) || split
			}
		}
		if t.uses != nil {
			t.uses.txfmSplit += b2i(split)
		}
		return
	}
	t.txSizeSyntax(!b.skip || !b.useIntrabc)
	t.setInterTxSizes(b.miRow, b.miCol, bw4, bh4, b.txSize)
}

// txSizeSyntax codes read_tx_size( allowSelect ), Section 5.11.15, and
// sets TxSize: when writing, to b.txSize, which must be one that
// tx_depth codes, or where the syntax codes none, the largest transform
// size the block allows, TX_4X4 if it is lossless.
func (t *tileCoder) txSizeSyntax(allowSelect bool) {
	b := &t.b
	txSz := tx4x4
	if !b.lossless {
		maxRect := maxTxSizeRect[b.miSize]
		txSz = maxRect
		if b.miSize > block4x4 && allowSelect && t.f.hdr.TxMode == TxModeSelect {
			depth := 0
			if t.enc != nil {
				maxDepth := min(int(maxTxDepthOf[b.miSize]), maxTxDepth)
				for s := maxRect; s != b.txSize && depth < maxDepth; depth++ {
					s = splitTxSize[s]
				}
			}
			depth = t.symbol(t.txDepthCDF(maxRect), depth)
			for range depth {
				txSz = splitTxSize[txSz]
			}
			if t.uses != nil {
				t.uses.txDepth += b2i(depth > 0)
			}
		}
	}
	if t.enc != nil && txSz != b.txSize {
		panic("av1: encoder chose a transform size the syntax cannot code")
	}
	b.txSize = txSz
}

// txDepthCDF returns the CDF of tx_depth for the current block, whose
// largest transform size is maxRect, with the context of Section 8.3.2.
// Max_Tx_Depth of the block chooses among the CDFs: TX_8X8's codes a
// depth of at most 1, the others of at most MAX_TX_DEPTH.
func (t *tileCoder) txDepthCDF(maxRect txSize) []uint16 {
	f, b := t.f, &t.b
	aboveW, leftH := 0, 0
	switch {
	case b.availU && t.isInter(b.miRow-1, b.miCol):
		aboveW = blockWidth(f.miSizes[t.mi(b.miRow-1, b.miCol)])
	case b.availU:
		aboveW = t.aboveTxWidth(b.miRow, b.miCol)
	}
	switch {
	case b.availL && t.isInter(b.miRow, b.miCol-1):
		leftH = blockHeight(f.miSizes[t.mi(b.miRow, b.miCol-1)])
	case b.availL:
		leftH = t.leftTxHeight(b.miRow, b.miCol)
	}
	ctx := b2i(aboveW >= int(txWidth[maxRect])) + b2i(leftH >= int(txHeight[maxRect]))
	switch maxTxDepthOf[b.miSize] {
	case 4:
		return t.cdf.tx64x64[ctx][:]
	case 3:
		return t.cdf.tx32x32[ctx][:]
	case 2:
		return t.cdf.tx16x16[ctx][:]
	}
	return t.cdf.tx8x8[ctx][:]
}

// varTxSize codes read_var_tx_size( row, col, txSz, depth ), Section
// 5.11.17, and reports whether it split txSz. When writing, it splits
// txSz while InterTxSizes at row, col, where the chooser set the
// transform sizes of the block, holds a smaller size.
func (t *tileCoder) varTxSize(row, col int, txSz txSize, depth int) bool {
	f := t.f
	if row >= f.miRows || col >= f.miCols {
		return false
	}
	want := f.interTxSizes[t.mi(row, col)]
	split := false
	if txSz != tx4x4 && depth != maxVarTxDepth {
		split = t.symbol(t.txfmSplitCDF(row, col, txSz), b2i(t.enc != nil && want != txSz)) == 1
	}
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	if split {
		sub := splitTxSize[txSz]
		stepW, stepH := int(txWidth[sub])>>2, int(txHeight[sub])>>2
		for i := 0; i < h4; i += stepH {
			for j := 0; j < w4; j += stepW {
				t.varTxSize(row+i, col+j, sub, depth+1)
			}
		}
		return true
	}
	if t.enc != nil && want != txSz {
		panic("av1: encoder chose a transform size tree the syntax cannot code")
	}
	t.setInterTxSizes(row, col, w4, h4, txSz)
	t.b.txSize = txSz
	return false
}

// txfmSplitCDF returns the CDF of txfm_split for the transform block of
// size txSz at mode info position row, col of the current block, with
// the context of Section 8.3.2. The block is larger than BLOCK_4X4 and
// txSz is not TX_4X4, so that the context is less than
// TXFM_PARTITION_CONTEXTS.
func (t *tileCoder) txfmSplitCDF(row, col int, txSz txSize) []uint16 {
	b := &t.b
	above := t.aboveTxWidth(row, col) < int(txWidth[txSz])
	left := t.leftTxHeight(row, col) < int(txHeight[txSz])
	// maxTxSz is find_tx_size( size, size ), the square transform size
	// of size samples, of which there is one for each power of two from
	// 4 to 64.
	size := min(64, max(blockWidth(b.miSize), blockHeight(b.miSize)))
	maxTxSz := txSize(floorLog2(uint32(size)) - 2)
	ctx := b2i(txSizeSqrUp[txSz] != maxTxSz)*3 + (txSizesSqr-1-int(maxTxSz))*6 + b2i(above) + b2i(left)
	return t.cdf.txfmSplit[ctx][:]
}

// aboveTxWidth is get_above_tx_width( row, col ) of Section 8.3.2, for a
// position in the current block.
func (t *tileCoder) aboveTxWidth(row, col int) int {
	f, b := t.f, &t.b
	if row == b.miRow {
		switch i := t.mi(row-1, col); {
		case !b.availU:
			return 64
		case f.skips[i] && t.isInter(row-1, col):
			return blockWidth(f.miSizes[i])
		}
	}
	return int(txWidth[f.interTxSizes[t.mi(row-1, col)]])
}

// leftTxHeight is get_left_tx_height( row, col ) of Section 8.3.2, for a
// position in the current block.
func (t *tileCoder) leftTxHeight(row, col int) int {
	f, b := t.f, &t.b
	if col == b.miCol {
		switch i := t.mi(row, col-1); {
		case !b.availL:
			return 64
		case f.skips[i] && t.isInter(row, col-1):
			return blockHeight(f.miSizes[i])
		}
	}
	return int(txHeight[f.interTxSizes[t.mi(row, col-1)]])
}

// isInter returns IsInters at mode info position r, c, which in an intra
// frame is set only for a block that uses intra block copy.
func (t *tileCoder) isInter(r, c int) bool {
	return t.f.refs != nil && t.f.refs[t.mi(r, c)].isInter
}

// setInterTxSizes sets InterTxSizes to txSz over the w4 × h4 mode info
// units at row, col, inside the frame.
func (t *tileCoder) setInterTxSizes(row, col, w4, h4 int, txSz txSize) {
	f := t.f
	for r := row; r < min(row+h4, f.miRows); r++ {
		for c := col; c < min(col+w4, f.miCols); c++ {
			f.interTxSizes[t.mi(r, c)] = txSz
		}
	}
}

// transformTree codes transform_tree( startX, startY, w, h ), Section
// 5.11.36, which codes the luma transform blocks of a block that uses
// intra block copy and is not lossless, with the transform sizes of
// InterTxSizes. Without TX_MODE_SELECT, InterTxSizes holds TxSize over
// the block, which it is read from.
func (t *tileCoder) transformTree(startX, startY, w, h int) {
	f := t.f
	if startX >= f.miCols*4 || startY >= f.miRows*4 || t.err != nil {
		return
	}
	lumaTxSz := t.b.txSize
	if f.interTxSizes != nil {
		lumaTxSz = f.interTxSizes[t.mi(startY>>2, startX>>2)]
	}
	switch {
	case w <= int(txWidth[lumaTxSz]) && h <= int(txHeight[lumaTxSz]):
		t.transformBlock(0, startX, startY, findTxSize(w, h), 0, 0)
	case w > h:
		t.transformTree(startX, startY, w/2, h)
		t.transformTree(startX+w/2, startY, w/2, h)
	case w < h:
		t.transformTree(startX, startY, w, h/2)
		t.transformTree(startX, startY+h/2, w, h/2)
	default:
		t.transformTree(startX, startY, w/2, h/2)
		t.transformTree(startX+w/2, startY, w/2, h/2)
		t.transformTree(startX, startY+h/2, w/2, h/2)
		t.transformTree(startX+w/2, startY+h/2, w/2, h/2)
	}
}

// findTxSize is find_tx_size( w, h ) of Section 5.11.36, the transform
// size of w × h samples. transform_tree() asks only for the size of a
// block, at most 64 × 64, or of a half or a quarter of one no smaller
// than a transform size, which all have one.
func findTxSize(w, h int) txSize {
	for s := range txSizes {
		if int(txWidth[s]) == w && int(txHeight[s]) == h {
			return s
		}
	}
	panic("av1: no transform size of the dimensions transform_tree() asks for")
}
