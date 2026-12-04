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

package jxl

import (
	"cmp"
	"slices"
)

// orderPermutations holds, for each channel, X, Y and B, of each of the
// 13 coefficient orders, the permutation of its natural order in which
// the encoder codes the HF coefficients of a frame, or nil to keep the
// natural order: element k is the index in the natural order of the
// coefficient coded k-th.
type orderPermutations [numOrders][3][]uint32

// permutationMargin is how many times an estimate of the bits of the
// Lehmer code of a permutation the bits of the zero coefficients that it
// saves must be for permuteOrders to code it. Both estimates are rough,
// the second especially, and a permutation also changes the contexts of
// the coefficients, so a margin keeps it to those that clearly pay. It
// is one constant, chosen on the benchmark corpus with BenchmarkJXLSize.
const permutationMargin = 2

// permuteOrders returns the permutation of the natural order of each
// channel of each coefficient order that the varblocks of groups use
// (Sneyers et al. 2025, Section 6.4.2): the lowest frequencies, which
// the LF image gives, in place, and then the other positions by the
// number of varblocks of the order in which the coefficient of the
// channel at that position is not 0, most often first, those of the same
// count in the natural order. The last non-zero coefficient of a
// varblock then tends to come earlier, so that fewer zero coefficients
// are coded before it.
//
// Sorting by the counts does not always do so, since it ignores which
// coefficients are non-zero together, and its Lehmer code costs bits of
// its own, more than it saves in a small frame. So a channel of an order
// keeps its natural order unless the zero coefficients that the
// permutation saves over the varblocks of the frame, at the
// zeroCoefficientBits that hfTokenBits counts for each, come to more
// than permutationMargin times lehmerBits of the permutation. A
// permutation that would leave the order unchanged is not coded either.
//
// The orders depend only on the quantised coefficients of the whole
// frame: they are counted once, after every varblock is chosen and
// quantised, and no order is tried in coding. A channel that the chroma
// subsampling cs subsamples counts only the varblocks that code it. It
// allocates a count, a permutation and its inverse for each channel of
// each order used, of 4 bytes for each coefficient of a varblock of the
// order.
func permuteOrders(groups []HFGroup, cs ChromaSubsampling) *orderPermutations {
	var counts [numOrders][3][]uint32
	eachVarblock(groups, cs, func(ord int, natural []uint32, covered int, coeffs [3][]int32) {
		for c := range counts[ord] {
			if coeffs[c] == nil {
				continue
			}
			n := counts[ord][c]
			if n == nil {
				n = make([]uint32, len(natural))
				counts[ord][c] = n
			}
			for k := covered; k < len(natural); k++ {
				if coeffs[c][natural[k]] != 0 {
					n[k]++
				}
			}
		}
	})

	p := new(orderPermutations)
	var inverse [numOrders][3][]uint32
	for ord, t := range orderTransform {
		bw, bh := t.Blocks()
		covered := bw * bh
		for c, n := range counts[ord] {
			if n == nil {
				continue
			}
			perm := make([]uint32, len(n))
			for k := range perm {
				perm[k] = uint32(k)
			}
			slices.SortStableFunc(perm[covered:], func(a, b uint32) int { return cmp.Compare(n[b], n[a]) })
			if isIdentity(perm) {
				continue
			}
			inv := make([]uint32, len(perm))
			for k, i := range perm {
				inv[i] = uint32(k)
			}
			p[ord][c], inverse[ord][c] = perm, inv
		}
	}

	// The zero coefficients that each permutation saves, the sum over the
	// varblocks of the index of the last non-zero coefficient in the
	// natural order less that in the permuted one.
	var saved [numOrders][3]int
	eachVarblock(groups, cs, func(ord int, natural []uint32, covered int, coeffs [3][]int32) {
		for c, inv := range inverse[ord] {
			if inv == nil || coeffs[c] == nil {
				continue
			}
			last, lastPermuted := covered-1, covered-1
			for k := covered; k < len(natural); k++ {
				if coeffs[c][natural[k]] != 0 {
					last = k
					lastPermuted = max(lastPermuted, int(inv[k]))
				}
			}
			saved[ord][c] += last - lastPermuted
		}
	})
	for ord, t := range orderTransform {
		bw, bh := t.Blocks()
		for c, perm := range p[ord] {
			if perm != nil && float64(saved[ord][c])*zeroCoefficientBits <= permutationMargin*lehmerBits(perm, bw*bh) {
				p[ord][c] = nil
			}
		}
	}
	return p
}

// eachVarblock calls f with each varblock of groups: the index of its
// coefficient order, the natural order of its type, the number of its
// lowest frequencies, and its coefficients of X, Y and B, nil for a
// channel that the chroma subsampling cs does not code it in.
func eachVarblock(groups []HFGroup, cs ChromaSubsampling, f func(ord int, natural []uint32, covered int, coeffs [3][]int32)) {
	for i := range groups {
		g := &groups[i]
		var offsets [3]int
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			size := 64 * bw * bh
			var coeffs [3][]int32
			for c := range coeffs {
				if codes(cs, c, v) {
					coeffs[c] = g.Coeffs[c][offsets[c] : offsets[c]+size]
					offsets[c] += size
				}
			}
			f(int(transformOrder[v.Type]), encoderOrder(v.Type), bw*bh, coeffs)
		}
	}
}

// lehmerBits estimates the bits of the Lehmer code of perm, whose first
// skip elements stay in place, as lehmerSymbols gives it: log2(v + 1) + 1
// for each number v up to the last that is not 0.
func lehmerBits(perm []uint32, skip int) float64 {
	code := encodeLehmer(perm)
	end := len(code)
	for end > skip && code[end-1] == 0 {
		end--
	}
	var b float64
	for _, v := range code[skip:end] {
		b += log2(v+1) + 1
	}
	return b
}

// isIdentity reports whether perm leaves every element in place.
func isIdentity(perm []uint32) bool {
	for k, v := range perm {
		if v != uint32(k) {
			return false
		}
	}
	return true
}

// orders returns the coefficient order of each channel of each order
// that p permutes, the positions of the coefficients in the order in
// which they are coded, and the natural order of the others of the types
// that the encoder writes, as readCoeffOrders reads them.
func (p *orderPermutations) orders() *coeffOrders {
	o := new(coeffOrders)
	for ord, natural := range encoderOrders {
		for c, perm := range p[ord] {
			if perm == nil {
				o[ord][c] = natural
				continue
			}
			order := make([]uint32, len(perm))
			for k, i := range perm {
				order[k] = natural[i]
			}
			o[ord][c] = order
		}
	}
	return o
}

// writeCoeffOrders writes the coefficient orders of a pass as
// readCoeffOrders reads them (Sneyers et al. 2025, Section 6.4.2): the
// set of the orders of which p permutes a channel, and, if it is not
// empty, one entropy-coded stream of the permutation of each channel of
// each order in the set, in the order of their indices, as a Lehmer code
// after the lowest frequencies, which stay in place. A channel that p
// does not permute, of an order in the set, codes the identity, a code
// of no numbers.
func writeCoeffOrders(w *bitWriter, p *orderPermutations) {
	var set uint32
	for ord := range p {
		for _, perm := range p[ord] {
			if perm != nil {
				set |= 1 << ord
			}
		}
	}
	w.u32(orderDist, set)
	if set == 0 {
		return
	}
	var syms []entropySymbol
	for ord, t := range orderTransform {
		if set&(1<<ord) == 0 {
			continue
		}
		bw, bh := t.Blocks()
		covered := bw * bh
		for _, perm := range p[ord] {
			if perm == nil {
				syms = append(syms, entropySymbol{ctx: uint32(permutationContext(uint64(64 * covered))), value: 0})
				continue
			}
			syms = lehmerSymbols(syms, perm, covered)
		}
	}
	// The contexts are those of a permutation: this cannot fail.
	_ = writeEntropyStream(w, permutationContexts, syms, entropyOptions{lz77: true})
}
