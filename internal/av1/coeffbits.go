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

// maxBrLevel is the largest level that coeff_base and coeff_br code,
// NUM_BASE_LEVELS + COEFF_BASE_RANGE + 1; a larger one adds the
// Exp-Golomb code of Section 5.11.39 to it.
const maxBrLevel = numBaseLevels + coeffBaseRange + 1

// coeffCosts holds the bits, in 1/costScale bit, that each value of the
// symbols of coeffs(), Section 5.11.39, takes with one set of default
// CDFs of Section 9.4, as symbolCost counts them. The encoder's search
// costs every symbol with the default CDFs, which do not adapt, so each
// value has a fixed cost, computed once rather than for every set of
// levels counted.
type coeffCosts struct {
	txbSkip [5][13][2]uint32
	// intraTxTypeSet1 and intraTxTypeSet2 are by the value of
	// intra_tx_type.
	intraTxTypeSet1 [2][intraModes][7]uint32
	intraTxTypeSet2 [3][intraModes][5]uint32
	// interTxTypeSet1 to interTxTypeSet3 are by the value of
	// inter_tx_type, for a block that uses intra block copy.
	interTxTypeSet1 [2][16]uint32
	interTxTypeSet2 [12]uint32
	interTxTypeSet3 [4][2]uint32
	// eobPt is the cost of eobPt − 1, the value of eob_pt_16 to
	// eob_pt_1024, by eobMultisize, ptype and the context, which
	// eob_pt_512 and eob_pt_1024 do not have and so take for both.
	eobPt        [7][2][2][11]uint32
	eobExtra     [5][2][9][2]uint32
	dcSign       [2][3][2]uint32
	coeffBaseEob [5][2][4][3]uint32
	coeffBase    [5][2][42][4]uint32
	// coeffBr is the cost of all the coeff_br symbols that code a level
	// of NUM_BASE_LEVELS + 1 + k, by k up to COEFF_BASE_RANGE, by the
	// size context, capped at TX_32X32, ptype and the context.
	coeffBr [4][2][21][coeffBaseRange + 1]uint32
}

// newCoeffCosts returns the costs of the symbols of coeffs() with the
// CDFs d.
func newCoeffCosts(d *cdfs) *coeffCosts {
	k := new(coeffCosts)
	fill := func(dst []uint32, cdf []uint16) {
		for v := range dst {
			dst[v] = symbolCost(cdf, v)
		}
	}
	cd := &d.coeff
	for txSzCtx := range 5 {
		for ctx := range 13 {
			fill(k.txbSkip[txSzCtx][ctx][:], cd.txbSkip[txSzCtx][ctx][:])
		}
		for ptype := range 2 {
			for i := range 9 {
				fill(k.eobExtra[txSzCtx][ptype][i][:], cd.eobExtra[txSzCtx][ptype][i][:])
			}
			for ctx := range 4 {
				fill(k.coeffBaseEob[txSzCtx][ptype][ctx][:], cd.coeffBaseEob[txSzCtx][ptype][ctx][:])
			}
			for ctx := range 42 {
				fill(k.coeffBase[txSzCtx][ptype][ctx][:], cd.coeffBase[txSzCtx][ptype][ctx][:])
			}
		}
	}
	for sqr := range 3 {
		for m := range intraModes {
			if sqr < 2 {
				fill(k.intraTxTypeSet1[sqr][m][:], d.intraTxTypeSet1[sqr][m][:])
			}
			fill(k.intraTxTypeSet2[sqr][m][:], d.intraTxTypeSet2[sqr][m][:])
		}
	}
	for sqr := range 4 {
		if sqr < 2 {
			fill(k.interTxTypeSet1[sqr][:], d.interTxTypeSet1[sqr][:])
		}
		fill(k.interTxTypeSet3[sqr][:], d.interTxTypeSet3[sqr][:])
	}
	fill(k.interTxTypeSet2[:], d.interTxTypeSet2[:])
	for ptype := range 2 {
		for ctx := range 2 {
			// The values of eob_pt_16 to eob_pt_1024 are one fewer
			// than their CDFs' entries, the last being the counter.
			eobCDFs := [7][]uint16{
				cd.eobPt16[ptype][ctx][:], cd.eobPt32[ptype][ctx][:], cd.eobPt64[ptype][ctx][:],
				cd.eobPt128[ptype][ctx][:], cd.eobPt256[ptype][ctx][:],
				cd.eobPt512[ptype][:], cd.eobPt1024[ptype][:],
			}
			for m, cdf := range eobCDFs {
				fill(k.eobPt[m][ptype][ctx][:len(cdf)-1], cdf)
			}
		}
		for ctx := range 3 {
			fill(k.dcSign[ptype][ctx][:], cd.dcSign[ptype][ctx][:])
		}
		for txSzCtx := range 4 {
			for ctx := range 21 {
				cdf := cd.coeffBr[txSzCtx][ptype][ctx][:]
				// The loop of coeffs() over coeff_br, for each level.
				for rest := range coeffBaseRange + 1 {
					var cost uint32
					left := rest
					for range coeffBaseRange / (brCDFSize - 1) {
						br := min(left, brCDFSize-1)
						cost += symbolCost(cdf, br)
						left -= br
						if br < brCDFSize-1 {
							break
						}
					}
					k.coeffBr[txSzCtx][ptype][ctx][rest] = cost
				}
			}
		}
	}
	return k
}

// coeffBits returns the bits, in 1/costScale bit, that coeffs(), Section
// 5.11.39, takes to code levels, laid out as Quant, with the transform
// type typ for the transform block of plane at x, y in samples of size
// txSz, in the contexts the blocks coded before it leave, with the CDFs
// whose costs k holds. It is the count that coeffs makes while t.est is
// set with those CDFs, but it reads the contexts without coding the
// levels, so that neither Quant, the contexts nor TxTypes change.
// ctxLevels is the scratch space of the levels coded so far.
func (k *coeffCosts) coeffBits(t *tileCoder, ctxLevels *[(32 + ctxPad) * ctxStride]uint8, plane, x, y int, txSz txSize, typ txType, levels []int32) uint64 {
	x4, y4 := x>>2, y>>2
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	txSzCtx := (int(txSizeSqr[txSz]) + int(txSizeSqrUp[txSz]) + 1) >> 1
	ptype := b2i(plane > 0)
	scan := getScan(txSz, typ)
	eob := 0
	for c := len(scan) - 1; c >= 0; c-- {
		if levels[scan[c]] != 0 {
			eob = c + 1
			break
		}
	}

	// all_zero.
	skip := &k.txbSkip[txSzCtx][t.allZeroCtx(plane, txSz, x4, y4, w4, h4)]
	if eob == 0 {
		return uint64(skip[1])
	}
	bits := uint64(skip[0])

	// transform_type(), Section 5.11.47, as transformType codes it.
	if plane == 0 {
		if inv, _ := t.txTypeCoding(&defaultCDFs, txSz); inv != nil {
			v := 0
			for inv[v] != typ {
				v++
			}
			sqr := txSizeSqr[txSz]
			switch set := getTxSet(txSz, t.f.hdr.ReducedTxSet, t.b.useIntrabc); {
			case !t.b.useIntrabc && set == txSetIntra1:
				bits += uint64(k.intraTxTypeSet1[sqr][t.b.intraDir()][v])
			case !t.b.useIntrabc:
				bits += uint64(k.intraTxTypeSet2[sqr][t.b.intraDir()][v])
			case set == txSetInter1:
				bits += uint64(k.interTxTypeSet1[sqr][v])
			case set == txSetInter2:
				bits += uint64(k.interTxTypeSet2[v])
			default:
				bits += uint64(k.interTxTypeSet3[sqr][v])
			}
		}
	}

	// eob_pt_16 to eob_pt_1024, eob_extra and eob_extra_bit.
	class := getTxClass(typ)
	eobMultisize := min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4
	eobPt := eobPtOf(eob)
	bits += uint64(k.eobPt[eobMultisize][ptype][b2i(class != txClass2D)][eobPt-1])
	if eobShift := eobPt - 3; eobShift >= 0 {
		extra := eob - (1<<(eobPt-2) + 1)
		bits += uint64(k.eobExtra[txSzCtx][ptype][eobPt-3][extra>>eobShift&1])
		bits += uint64(eobPt-3) * costScale
	}

	// coeff_base_eob, coeff_base and coeff_br, from the last coefficient
	// back, with the contexts of coeffs(), and the signs and the
	// Exp-Golomb codes of the same coefficients, which coeffs() codes
	// afterwards in scan order.
	adj := adjustedTxSize[txSz]
	bwl, height := int(txWidthLog2[adj]), int(txHeight[adj])
	lv := ctxLevels[:(height+ctxPad)*ctxStride]
	clear(lv)
	base := &k.coeffBase[txSzCtx][ptype]
	brs := &k.coeffBr[min(txSzCtx, int(tx32x32))][ptype]
	for c := eob - 1; c >= 0; c-- {
		pos := int(scan[c])
		row, col := pos>>bwl, pos&(1<<bwl-1)
		i := row*ctxStride + col
		v := abs32i(levels[pos])
		n := (*ctxNeighbours)(lv[i:])
		if c == eob-1 {
			bits += uint64(k.coeffBaseEob[txSzCtx][ptype][coeffBaseEobCtx(c, bwl, height)][min(v, 3)-1])
		} else {
			bits += uint64(base[coeffBaseCtx(n, txSz, class, row, col)][min(v, 3)])
		}
		if v == 0 {
			continue
		}
		if v > numBaseLevels {
			bits += uint64(brs[coeffBrCtx(n, class, row, col)][min(v, maxBrLevel)-numBaseLevels-1])
		}
		lv[i] = uint8(min(v, maxBrLevel))
		if c == 0 {
			bits += uint64(k.dcSign[ptype][t.dcSignCtx(plane, x4, y4, w4, h4)][b2i(levels[pos] < 0)])
		} else {
			bits += costScale
		}
		if v >= maxBrLevel {
			// golomb_length_bit up to the length of x, then the bits of
			// x below its leading one.
			bits += uint64(2*bitLen(v-maxBrLevel+1)-1) * costScale
		}
	}
	return bits
}
