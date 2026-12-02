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
// Lehmer code (Sneyers et al. 2025, Section 9.1.3; DecodePermutation in
// lib/jxl/coeff_order.cc): an entropy code of its own, the code of
// readLehmer, and the final ANS state. Element i of the result is the
// position that it comes from. The caller bounds n, from which the code
// and the permutation are allocated.
func readPermutation(r *bitReader, n uint64) []uint32 {
	code := readEntropyCode(r, permutationContexts, false)
	if code == nil {
		return nil
	}
	d := newSymbolDecoder(r, code, 0)
	lehmer := readLehmer(r, d, 0, n, true)
	d.checkFinalState(r)
	if r.err != nil {
		return nil
	}
	return decodeLehmer(lehmer)
}

// readLehmer reads the Lehmer code of a permutation of n elements whose
// first skip elements stay in place, with d (ReadPermutation in
// lib/jxl/coeff_order.cc): the number of its numbers given after the
// first skip, the others being 0, in the context of n, and then each
// number in the context of the one before, which must be less than the
// elements not yet placed. It returns the code, of n numbers, if keep is
// set, and otherwise only checks it and allocates nothing. The caller
// bounds n.
func readLehmer(r *bitReader, d *symbolDecoder, skip, n uint64, keep bool) []uint32 {
	// libjxl's decoder adds skip to the number given in 32 bits, where a
	// number within skip of 2^32 wraps to a short code; it is too many
	// numbers here.
	end := uint64(d.readUint(r, permutationContext(n))) + skip
	if r.err != nil {
		return nil
	}
	if end > n {
		r.invalid("permutation of %d numbers given for %d elements", end-skip, n-skip)
		return nil
	}
	var lehmer []uint32
	if keep {
		lehmer = make([]uint32, n)
	}
	last := uint64(0)
	for i := skip; i < end; i++ {
		v := uint64(d.readUint(r, permutationContext(last)))
		if r.err != nil {
			return nil
		}
		if v >= n-i {
			r.invalid("Lehmer code number %d for %d elements left", v, n-i)
			return nil
		}
		if keep {
			lehmer[i] = uint32(v)
		}
		last = v
	}
	return lehmer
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
