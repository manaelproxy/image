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
)

// sigRefDiffOffset is Sig_Ref_Diff_Offset of Section 9.3, the offsets,
// as row and column, of the coefficients whose levels form the context
// of coeff_base, by transform class.
var sigRefDiffOffset = [3][5][2]int8{
	{{0, 1}, {1, 0}, {1, 1}, {0, 2}, {2, 0}},
	{{0, 1}, {1, 0}, {0, 2}, {0, 3}, {0, 4}},
	{{0, 1}, {1, 0}, {2, 0}, {3, 0}, {4, 0}},
}

// magRefOffsetWithTxClass is Mag_Ref_Offset_With_Tx_Class of Section
// 8.3.2, the offsets, as row and column, of the coefficients whose levels
// form the context of coeff_br, by transform class.
var magRefOffsetWithTxClass = [3][3][2]int8{
	{{0, 1}, {1, 0}, {1, 1}},
	{{0, 1}, {1, 0}, {0, 2}},
	{{0, 1}, {1, 0}, {2, 0}},
}

// refCoeffBaseCtx is coeffBaseCtx in the form that Section 8.3.2 gives
// it, for the coefficient at pos of a transform block of size txSz and
// class class, whose levels quant holds in height rows of 1 << bwl: it
// sums the levels at the offsets of sigRefDiffOffset that lie inside the
// block.
func refCoeffBaseCtx(quant []int32, txSz txSize, class txClass, bwl, height, pos int) int {
	row := pos >> bwl
	col := pos - row<<bwl
	width := 1 << bwl
	mag := 0
	for _, o := range sigRefDiffOffset[class] {
		refRow, refCol := row+int(o[0]), col+int(o[1])
		if refRow >= 0 && refCol >= 0 && refRow < height && refCol < width {
			mag += min(abs32i(quant[refRow<<bwl+refCol]), 3)
		}
	}
	ctx := min((mag+1)>>1, 4)
	if class == txClass2D {
		if row == 0 && col == 0 {
			return 0
		}
		return ctx + int(coeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)])
	}
	idx := col
	if class == txClassVert {
		idx = row
	}
	return ctx + int(coeffBasePosCtxOffset[min(idx, 2)])
}

// refCoeffBrCtx is coeffBrCtx in the form that Section 8.3.2 gives it,
// for the coefficient at pos of a transform block of class class, whose
// levels quant holds in txh rows of 1 << bwl: it sums the levels at the
// offsets of magRefOffsetWithTxClass that lie inside the block.
func refCoeffBrCtx(quant []int32, class txClass, bwl, txh, pos int) int {
	row := pos >> bwl
	col := pos - row<<bwl
	txw := 1 << bwl
	mag := 0
	for _, o := range magRefOffsetWithTxClass[class] {
		refRow, refCol := row+int(o[0]), col+int(o[1])
		if refRow >= 0 && refCol >= 0 && refRow < txh && refCol < txw {
			mag += min(int(quant[refRow*txw+refCol]), coeffBaseRange+numBaseLevels+1)
		}
	}
	mag = min((mag+1)>>1, 6)
	switch {
	case pos == 0:
		return mag
	case class == txClass2D && row < 2 && col < 2,
		class == txClassHoriz && col == 0,
		class == txClassVert && row == 0:
		return mag + 7
	}
	return mag + 14
}

// TestCoeffContextsReference checks coeffBaseCtx and coeffBrCtx, which
// read the levels from the padded layout of tileCoder.ctxLevels, against
// refCoeffBaseCtx and refCoeffBrCtx, which check every neighbour against
// the bounds of the block, at every position of every transform size and
// class, for levels that are all zero, all at the largest level that
// coeff_br leaves, and random, dense and sparse.
func TestCoeffContextsReference(t *testing.T) {
	const maxCtxLevel = numBaseLevels + coeffBaseRange + 1
	r := rand.New(rand.NewPCG(1, 2))
	fills := []struct {
		name  string
		level func() int32
	}{
		{"zero", func() int32 { return 0 }},
		{"max", func() int32 { return maxCtxLevel }},
		{"random", func() int32 { return r.Int32N(maxCtxLevel + 1) }},
		{"sparse", func() int32 {
			if r.IntN(4) == 0 {
				return r.Int32N(maxCtxLevel + 1)
			}
			return 0
		}},
	}
	var quant [1024]int32
	var levels [(32 + ctxPad) * ctxStride]uint8
	for txSz := range txSize(txSizes) {
		adj := adjustedTxSize[txSz]
		bwl, height := int(txWidthLog2[adj]), int(txHeight[adj])
		width := 1 << bwl
		for class := txClass2D; class <= txClassVert; class++ {
			for _, fill := range fills {
				for range 4 {
					clear(quant[:])
					clear(levels[:])
					for pos := range width * height {
						v := fill.level()
						quant[pos] = v
						levels[pos>>bwl*ctxStride+pos&(width-1)] = uint8(v)
					}
					for pos := range width * height {
						row, col := pos>>bwl, pos&(width-1)
						n := (*ctxNeighbours)(levels[row*ctxStride+col:])
						if got, want := coeffBaseCtx(n, txSz, class, row, col), refCoeffBaseCtx(quant[:], txSz, class, bwl, height, pos); got != want {
							t.Fatalf("%s: size %d, class %d, pos %d: coeff_base context %d, want %d", fill.name, txSz, class, pos, got, want)
						}
						if got, want := coeffBrCtx(n, class, row, col), refCoeffBrCtx(quant[:], class, bwl, height, pos); got != want {
							t.Fatalf("%s: size %d, class %d, pos %d: coeff_br context %d, want %d", fill.name, txSz, class, pos, got, want)
						}
					}
				}
			}
		}
	}
}
