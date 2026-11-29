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

package vp8

import "math/bits"

// tokenProbTable is a full set of token probabilities, indexed as in RFC
// 6386, Section 13.3.
type tokenProbTable = [numBlockTypes][numBands][numContexts][numTokenProbs]uint8

// tokenCounts counts, for every token probability, how often its branch
// was taken as 0 and as 1.
type tokenCounts = [numBlockTypes][numBands][numContexts][numTokenProbs][2]uint32

// tokenWriter receives the tree-coded decisions of the token partition.
// With enc set it writes them with probs; with counts set it counts them,
// for choosing the probabilities they are written with; and with neither
// it adds what writing them with probs would cost to cost.
type tokenWriter struct {
	enc    *boolEncoder
	probs  *tokenProbTable
	counts *tokenCounts
	// cost is in 1/256 bit, as bitCost returns it.
	cost uint32
}

// put codes branch node of the token tree, the probability
// probs[t][band][ctx][node].
func (w *tokenWriter) put(b bool, t, band, ctx, node int) {
	switch {
	case w.enc != nil:
		w.enc.putBool(b, w.probs[t][band][ctx][node])
	case w.counts != nil:
		w.counts[t][band][ctx][node][btoi(b)]++
	default:
		w.cost += bitCost(b, w.probs[t][band][ctx][node])
	}
}

// putFixed codes a decision with a fixed probability: the extra bits and
// signs of the coefficients, which have no adaptive probability.
func (w *tokenWriter) putFixed(b bool, prob uint8) {
	switch {
	case w.enc != nil:
		w.enc.putBool(b, prob)
	case w.counts == nil:
		w.cost += bitCost(b, prob)
	}
}

// putExtra writes the extra bits of a dct_cat token, v being the offset
// from the base of its range, RFC 6386, Section 13.2.
func (w *tokenWriter) putExtra(v int, probs []uint8) {
	for i, p := range probs {
		w.putFixed(v>>(len(probs)-1-i)&1 != 0, p)
	}
}

// putBlock writes the coefficients of one block, coeffs being in token
// order, from position first, RFC 6386, Section 13. ctx is the number of
// neighbouring blocks above and to the left that have non-zero
// coefficients. It reports whether the block has any non-zero
// coefficient, which is the context of the blocks below and to the right.
//
// The tokens follow coeff_tree of Section 13.2: after the last non-zero
// coefficient comes dct_eob, unless the block is full; and since dct_eob
// cannot follow DCT_0, the first branch is not coded after a zero.
func (w *tokenWriter) putBlock(coeffs *[16]int16, t, first, ctx int) bool {
	last := -1
	for i := 15; i >= first; i-- {
		if coeffs[i] != 0 {
			last = i
			break
		}
	}
	afterZero := false
	for i := first; i < 16; i++ {
		band := int(coeffBands[i])
		if !afterZero {
			w.put(i <= last, t, band, ctx, 0) // dct_eob is "0".
		}
		if i > last {
			break
		}
		v := int(coeffs[i])
		a := v
		if a < 0 {
			a = -a
		}
		w.put(a != 0, t, band, ctx, 1) // DCT_0 is "10".
		if a == 0 {
			afterZero, ctx = true, 0
			continue
		}
		afterZero = false
		w.put(a > 1, t, band, ctx, 2) // DCT_1 is "110".
		if a > 1 {
			w.put(a > 4, t, band, ctx, 3)
			switch {
			case a <= 4:
				w.put(a > 2, t, band, ctx, 4)
				if a > 2 {
					w.put(a > 3, t, band, ctx, 5)
				}
			case a <= 10:
				w.put(false, t, band, ctx, 6)
				w.put(a > 6, t, band, ctx, 7)
				if a <= 6 {
					w.putExtra(a-5, pCat1)
				} else {
					w.putExtra(a-7, pCat2)
				}
			default:
				w.put(true, t, band, ctx, 6)
				w.put(a > 34, t, band, ctx, 8)
				switch {
				case a <= 18:
					w.put(false, t, band, ctx, 9)
					w.putExtra(a-11, pCat3)
				case a <= 34:
					w.put(true, t, band, ctx, 9)
					w.putExtra(a-19, pCat4)
				case a <= 66:
					w.put(false, t, band, ctx, 10)
					w.putExtra(a-35, pCat5)
				default:
					w.put(true, t, band, ctx, 10)
					w.putExtra(a-67, pCat6)
				}
			}
		}
		w.putFixed(v < 0, 128)
		if a == 1 {
			ctx = 1
		} else {
			ctx = 2
		}
	}
	return last >= 0
}

// tokenize writes the residual of every macroblock to w, tracking the
// non-zero contexts of RFC 6386, Section 13.3: one per 4x4 column and row
// of each plane, and one for Y2, cleared outside the frame. A B_PRED
// macroblock has no Y2 block, so its Y blocks begin at the DC coefficient
// and it leaves the Y2 contexts as they are, Section 13. A skipped
// macroblock has no residual, and clears the contexts of the blocks it
// has.
func (e *encoder) tokenize(w *tokenWriter, skipEnabled bool) {
	aboveY := make([]bool, 4*e.mbw)
	aboveU := make([]bool, 2*e.mbw)
	aboveV := make([]bool, 2*e.mbw)
	aboveY2 := make([]bool, e.mbw)
	for mby := range e.mbh {
		var leftY [4]bool
		var leftU, leftV [2]bool
		var leftY2 bool
		for mbx := range e.mbw {
			mb := &e.mbs[mby*e.mbw+mbx]
			hasY2 := mb.yMode != predB
			if skipEnabled && mb.skip {
				clear(aboveY[4*mbx : 4*mbx+4])
				clear(aboveU[2*mbx : 2*mbx+2])
				clear(aboveV[2*mbx : 2*mbx+2])
				leftY, leftU, leftV = [4]bool{}, [2]bool{}, [2]bool{}
				if hasY2 {
					aboveY2[mbx], leftY2 = false, false
				}
				continue
			}
			yType, first := blockTypeYWithDC, 0
			if hasY2 {
				nz := w.putBlock(&mb.coeffs[blockY2], blockTypeY2, 0, btoi(aboveY2[mbx])+btoi(leftY2))
				aboveY2[mbx], leftY2 = nz, nz
				yType, first = blockTypeYAfterY2, 1
			}
			for b := range 16 {
				c, r := b%4, b/4
				a, l := &aboveY[4*mbx+c], &leftY[r]
				nz := w.putBlock(&mb.coeffs[blockY+b], yType, first, btoi(*a)+btoi(*l))
				*a, *l = nz, nz
			}
			for p, planes := range [2]struct {
				above []bool
				left  *[2]bool
			}{{aboveU, &leftU}, {aboveV, &leftV}} {
				for b := range 4 {
					c, r := b%2, b/2
					a, l := &planes.above[2*mbx+c], &planes.left[r]
					nz := w.putBlock(&mb.coeffs[blockU+4*p+b], blockTypeUV, 0, btoi(*a)+btoi(*l))
					*a, *l = nz, nz
				}
			}
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// tokenProbs counts the token decisions of the frame and returns the
// probabilities to code them with, and which of them differ from the
// defaults of RFC 6386, Section 13.5, and are sent as updates, Section
// 13.4. A probability is updated when the bits it saves exceed the cost of
// sending it: the 8-bit value and the update flag.
func (e *encoder) tokenProbs() (probs tokenProbTable, updated [numBlockTypes][numBands][numContexts][numTokenProbs]bool) {
	var counts tokenCounts
	skipEnabled := e.countSkipped() > 0
	e.tokenize(&tokenWriter{counts: &counts}, skipEnabled)
	probs = defaultCoeffProbs
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				for n := range numTokenProbs {
					n0, n1 := counts[t][b][c][n][0], counts[t][b][c][n][1]
					if n0+n1 == 0 {
						continue
					}
					old := defaultCoeffProbs[t][b][c][n]
					p := probFromCounts(n0, n1)
					u := coeffUpdateProbs[t][b][c][n]
					oldCost := branchCost(n0, n1, old) + uint64(bitCost(false, u))
					newCost := branchCost(n0, n1, p) + uint64(bitCost(true, u)) + 8*256
					if newCost < oldCost {
						probs[t][b][c][n] = p
						updated[t][b][c][n] = true
					}
				}
			}
		}
	}
	return probs, updated
}

// writeTokenProbUpdates writes token_prob_update(), RFC 6386, Section
// 13.4: an update flag for every probability, with the new value after a
// set flag.
func (e *encoder) writeTokenProbUpdates(fp *boolEncoder, probs *tokenProbTable, updated *[numBlockTypes][numBands][numContexts][numTokenProbs]bool) {
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				for n := range numTokenProbs {
					u := updated[t][b][c][n]
					fp.putBool(u, coeffUpdateProbs[t][b][c][n])
					if u {
						fp.putLiteral(uint32(probs[t][b][c][n]), 8)
					}
				}
			}
		}
	}
}

// probFromCounts returns the probability of a 0, in 1/256, that best codes
// n0 zeros and n1 ones, within the 1 to 255 that a probability can take.
func probFromCounts(n0, n1 uint32) uint8 {
	total := uint64(n0) + uint64(n1)
	p := (uint64(n0)*256 + total/2) / total
	return uint8(min(max(p, 1), 255))
}

// branchCost returns the cost, in 1/256 bit, of coding n0 zeros and n1
// ones with probability p of a zero.
func branchCost(n0, n1 uint32, p uint8) uint64 {
	return uint64(n0)*uint64(bitCost(false, p)) + uint64(n1)*uint64(bitCost(true, p))
}

// bitCost returns the cost, in 1/256 bit, of coding b with probability p
// of a zero: -log2 of the probability of b.
func bitCost(b bool, p uint8) uint32 {
	q := uint32(p)
	if b {
		q = 256 - q
	}
	return costTable[q]
}

// costTable[q] is -log2(q/256) in 1/256 bit, for q from 1 to 255.
var costTable = func() (t [256]uint32) {
	for q := 1; q < 256; q++ {
		t[q] = uint32((8<<16 - log2Fixed(uint32(q)) + 1<<7) >> 8)
	}
	return t
}()

// log2Fixed returns log2(x) for x >= 1 in 16.16 fixed point, rounded down,
// computed with integers so that the encoder's choices do not depend on
// the platform's floating point.
func log2Fixed(x uint32) int {
	n := bits.Len32(x) - 1
	result := n << 16
	// y is x / 2^n, in [1, 2), with 30 fractional bits. Squaring it and
	// renormalizing yields the fractional bits of the logarithm one at a
	// time.
	y := uint64(x) << (30 - n)
	for i := 15; i >= 0; i-- {
		y = y * y >> 30
		if y >= 2<<30 {
			y >>= 1
			result += 1 << i
		}
	}
	return result
}
