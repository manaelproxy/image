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
	last := lastNonZero(coeffs, first)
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
		w.putToken(a, t, band, ctx)
		if a == 0 {
			afterZero, ctx = true, 0
			continue
		}
		afterZero = false
		w.putExtra(a)
		w.putFixed(v < 0, 128)
		ctx = nextContext(a)
	}
	return last >= 0
}

// lastNonZero returns the position of the last non-zero coefficient of
// coeffs from position first, or -1 if there is none.
func lastNonZero(coeffs *[16]int16, first int) int {
	for i := 15; i >= first; i-- {
		if coeffs[i] != 0 {
			return i
		}
	}
	return -1
}

// nextContext returns the context of the token after a coefficient of
// magnitude a > 0, RFC 6386, Section 13.3.
func nextContext(a int) int {
	if a == 1 {
		return 1
	}
	return 2
}

// putToken writes the branches of coeff_tree below dct_eob, RFC 6386,
// Section 13.2, for a coefficient of magnitude a: the token DCT_0 to
// dct_cat6, without the extra bits of a dct_cat token or the sign.
func (w *tokenWriter) putToken(a, t, band, ctx int) {
	w.put(a != 0, t, band, ctx, 1) // DCT_0 is "10".
	if a == 0 {
		return
	}
	w.put(a > 1, t, band, ctx, 2) // DCT_1 is "110".
	if a == 1 {
		return
	}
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
	default:
		w.put(true, t, band, ctx, 6)
		w.put(a > 34, t, band, ctx, 8)
		switch {
		case a <= 18:
			w.put(false, t, band, ctx, 9)
		case a <= 34:
			w.put(true, t, band, ctx, 9)
		case a <= 66:
			w.put(false, t, band, ctx, 10)
		default:
			w.put(true, t, band, ctx, 10)
		}
	}
}

// putExtra writes the extra bits of the dct_cat token of a coefficient of
// magnitude a, the offset from the base of its range, RFC 6386, Section
// 13.2. The tokens below dct_cat1 have none.
func (w *tokenWriter) putExtra(a int) {
	var base int
	var probs []uint8
	switch {
	case a <= 4:
		return
	case a <= 6:
		base, probs = 5, pCat1
	case a <= 10:
		base, probs = 7, pCat2
	case a <= 18:
		base, probs = 11, pCat3
	case a <= 34:
		base, probs = 19, pCat4
	case a <= 66:
		base, probs = 35, pCat5
	default:
		base, probs = 67, pCat6
	}
	v := a - base
	for i, p := range probs {
		w.putFixed(v>>(len(probs)-1-i)&1 != 0, p)
	}
}

// Token classes, the magnitudes that share a path through coeff_tree:
// DCT_0 to DCT_4, and dct_cat1 to dct_cat6, RFC 6386, Section 13.2.
// classBase holds the smallest magnitude of each.
var classBase = [11]int{0, 1, 2, 3, 4, 5, 7, 11, 19, 35, 67}

// maxLevel is the largest magnitude a coefficient can be coded with: the
// base of dct_cat6 plus its 11 extra bits.
const maxLevel = 67 + 1<<11 - 1

// tokenClass returns the token class of magnitude a.
func tokenClass(a int) int {
	switch {
	case a <= 4:
		return a
	case a <= 6:
		return 5
	case a <= 10:
		return 6
	case a <= 18:
		return 7
	case a <= 34:
		return 8
	case a <= 66:
		return 9
	default:
		return 10
	}
}

// blockCosts holds the cost in 1/256 bit of coding a block's tokens with
// the default token probabilities of RFC 6386, Section 13.5, by which the
// encoder estimates the rate of a block before the probabilities of the
// frame are known. It is what a tokenWriter without enc or counts adds up,
// in tables.
type blockCosts struct {
	// eob and more are the costs of the dct_eob branch, taken and not.
	eob, more [numBlockTypes][numBands][numContexts]uint32
	// token is the cost of the branches below it for each token class.
	token [numBlockTypes][numBands][numContexts][len(classBase)]uint32
	// extra is the cost of the extra bits and the sign of each non-zero
	// magnitude.
	extra [maxLevel + 1]uint32
}

var defaultBlockCosts = func() *blockCosts {
	bc := new(blockCosts)
	w := tokenWriter{probs: &defaultCoeffProbs}
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				p := defaultCoeffProbs[t][b][c][0]
				bc.eob[t][b][c], bc.more[t][b][c] = bitCost(false, p), bitCost(true, p)
				for k, a := range classBase {
					w.cost = 0
					w.putToken(a, t, b, c)
					bc.token[t][b][c][k] = w.cost
				}
			}
		}
	}
	for a := 1; a <= maxLevel; a++ {
		w.cost = 0
		w.putExtra(a)
		w.putFixed(false, 128)
		bc.extra[a] = w.cost
	}
	return bc
}()

// cost returns what putBlock(coeffs, t, first, ctx) would add up with the
// default token probabilities, and what it would report.
func (bc *blockCosts) cost(coeffs *[16]int16, t, first, ctx int) (uint32, bool) {
	last := lastNonZero(coeffs, first)
	if last < 0 {
		return bc.eob[t][coeffBands[first]][ctx], false
	}
	cost := uint32(0)
	afterZero := false
	for i := first; i <= last; i++ {
		band := coeffBands[i]
		if !afterZero {
			cost += bc.more[t][band][ctx]
		}
		a := int(coeffs[i])
		if a < 0 {
			a = -a
		}
		cost += bc.token[t][band][ctx][tokenClass(a)]
		if a == 0 {
			afterZero, ctx = true, 0
			continue
		}
		afterZero = false
		cost += bc.extra[a]
		ctx = nextContext(a)
	}
	if last < 15 {
		cost += bc.eob[t][coeffBands[last+1]][ctx]
	}
	return cost, true
}

// term returns the cost of the token at position i of a block of type t
// whose tokens start at position first in context ctx, for a coefficient
// of magnitude a after one of magnitude prev, which is not used at first:
// the dct_eob branch unless prev is zero, the branches below it, and the
// extra bits and sign. The cost of a block is the sum of the terms up to
// its last non-zero coefficient and eobAfter.
func (bc *blockCosts) term(t, first, ctx, i int, prev, a int16) uint32 {
	band := coeffBands[i]
	more := true
	if i > first {
		more = prev != 0
		ctx = 0
		if more {
			ctx = nextContext(int(prev))
		}
	}
	cost := bc.token[t][band][ctx][tokenClass(int(a))]
	if more {
		cost += bc.more[t][band][ctx]
	}
	if a != 0 {
		cost += bc.extra[a]
	}
	return cost
}

// eobAfter returns the cost of the dct_eob that ends a block of type t
// whose last non-zero coefficient, of magnitude a, is at position last:
// nothing when last is 15, since a full block has none.
func (bc *blockCosts) eobAfter(t, last int, a int16) uint32 {
	if last == 15 {
		return 0
	}
	return bc.eob[t][coeffBands[last+1]][nextContext(int(a))]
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
