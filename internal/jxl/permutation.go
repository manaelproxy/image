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

import "math/bits"

// permutationContexts is the number of contexts of a permutation
// (kPermutationContexts in libjxl's lib/jxl/coeff_order_fwd.h).
const permutationContexts = 8

// permutationContext is the context of a number of a Lehmer code that
// follows v: 0 for 0, otherwise the number of bits of v, at most 7
// (Sneyers et al. 2025, Section 9.1.3; CoeffOrderContext in
// lib/jxl/coeff_order.cc).
func permutationContext(v uint64) int { return min(bits.Len64(v), permutationContexts-1) }

// readPermutation reads an entropy-coded permutation of n elements as a
// Lehmer code (Sneyers et al. 2025, Section 9.1.3; DecodePermutation and
// ReadPermutation in lib/jxl/coeff_order.cc): the number of its numbers
// given, the others being 0, each in the context of the one before, and
// then each number, which must be less than the elements not yet placed.
// Element i of the result is the position that it comes from. The caller
// bounds n, from which the code and the permutation are allocated.
func readPermutation(r *bitReader, n uint64) []uint32 {
	code := readEntropyCode(r, permutationContexts, false)
	if code == nil {
		return nil
	}
	d := newSymbolDecoder(r, code, 0)
	end := uint64(d.readUint(r, permutationContext(n)))
	if r.err != nil {
		return nil
	}
	if end > n {
		r.invalid("permutation of %d numbers given for %d elements", end, n)
		return nil
	}
	lehmer := make([]uint32, n)
	last := uint64(0)
	for i := range end {
		v := uint64(d.readUint(r, permutationContext(last)))
		if r.err != nil {
			return nil
		}
		if v >= n-i {
			r.invalid("Lehmer code number %d for %d elements left", v, n-i)
			return nil
		}
		lehmer[i], last = uint32(v), v
	}
	d.checkFinalState(r)
	if r.err != nil {
		return nil
	}
	return decodeLehmer(lehmer)
}

// decodeLehmer returns the permutation of a Lehmer code, in which each
// number is the index of the element among those not yet taken. A
// binary indexed tree of the elements left finds each in O(log n).
func decodeLehmer(code []uint32) []uint32 {
	n := len(code)
	tree := make([]uint32, n+1) // tree[i] counts the elements left in (i - i&-i, i]
	for i := 1; i <= n; i++ {
		tree[i]++
		if j := i + i&-i; j <= n {
			tree[j] += tree[i]
		}
	}
	top := 1
	for top*2 <= n {
		top *= 2
	}
	perm := make([]uint32, n)
	for i, c := range code {
		// The element with c elements left before it is at the end of the
		// longest prefix that leaves fewer than c+1.
		k, pos := c+1, 0
		for step := top; step > 0; step >>= 1 {
			if next := pos + step; next <= n && tree[next] < k {
				pos = next
				k -= tree[next]
			}
		}
		perm[i] = uint32(pos)
		for j := pos + 1; j <= n; j += j & -j {
			tree[j]--
		}
	}
	return perm
}
