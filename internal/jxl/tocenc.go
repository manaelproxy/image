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
	"errors"
	"fmt"
)

// The writers of a permutation and a table of contents, which
// readPermutation and ParseFrame read (Sneyers et al. 2025, Sections
// 9.1.2 and 9.1.3).

// maxSectionSize is the largest size of a section that tocDist codes.
const maxSectionSize = 4211712 + 1<<30 - 1

// errNotPermutation is returned for a permutation that is not one of its
// indices.
var errNotPermutation = errors.New("jxl: not a permutation of its indices")

// writePermutation writes perm, a permutation of 0 to len(perm)-1, as
// readPermutation reads it: as a Lehmer code, whose numbers are each the
// number of elements not yet placed that come before the one placed,
// coded up to the last that is not 0, each in the context of the one
// before, after the number of them coded.
func writePermutation(w *bitWriter, perm []uint32) error {
	n := len(perm)
	seen := make([]bool, n)
	for _, p := range perm {
		if uint64(p) >= uint64(n) || seen[p] {
			return errNotPermutation
		}
		seen[p] = true
	}
	syms := lehmerSymbols(nil, perm, 0)
	// The contexts are those of a permutation: this cannot fail.
	_ = writeEntropyStream(w, permutationContexts, syms, entropyOptions{lz77: true})
	return nil
}

// lehmerSymbols appends to syms the symbols of perm, a permutation of
// its indices whose first skip elements stay in place, as readLehmer
// reads them: the number of the numbers of its Lehmer code that are
// coded, after the first skip, which are 0, up to the last that is not
// 0, in the context of the number of elements, and then each of them in
// the context of the one before.
func lehmerSymbols(syms []entropySymbol, perm []uint32, skip int) []entropySymbol {
	code := encodeLehmer(perm)
	end := len(code)
	for end > skip && code[end-1] == 0 {
		end--
	}
	syms = append(syms, entropySymbol{ctx: uint32(permutationContext(uint64(len(perm)))), value: uint32(end - skip)})
	last := uint32(0)
	for _, v := range code[skip:end] {
		syms = append(syms, entropySymbol{ctx: uint32(permutationContext(uint64(last))), value: v})
		last = v
	}
	return syms
}

// encodeLehmer returns the Lehmer code of perm, the inverse of
// decodeLehmer: each number is the count of the elements not yet taken
// that are less than the one taken. A binary indexed tree of the
// elements taken finds each in O(log n).
func encodeLehmer(perm []uint32) []uint32 {
	n := len(perm)
	tree := make([]uint32, n+1) // tree[i] counts the elements taken in (i - i&-i, i]
	code := make([]uint32, n)
	for i, p := range perm {
		taken := uint32(0)
		for j := int(p); j > 0; j -= j & -j {
			taken += tree[j]
		}
		code[i] = p - taken
		for j := int(p) + 1; j <= n; j += j & -j {
			tree[j]++
		}
	}
	return code
}

// writeTOC writes the table of contents of sections of the given sizes,
// in the order of Frame.Sections, with its padding. With perm, section i
// is stored at position perm[i], and the permutation is written; without
// it, the sections are stored in order.
func writeTOC(w *bitWriter, sizes []uint32, perm []uint32) error {
	for _, s := range sizes {
		if s > maxSectionSize {
			return fmt.Errorf("jxl: section of %d bytes", s)
		}
	}
	stored := sizes
	if perm != nil {
		if len(perm) != len(sizes) {
			return fmt.Errorf("jxl: permutation of %d elements for %d sections", len(perm), len(sizes))
		}
		var p bitWriter
		p.bool(true)
		if err := writePermutation(&p, perm); err != nil {
			return err
		}
		stored = make([]uint32, len(sizes))
		for i, s := range sizes {
			stored[perm[i]] = s
		}
		w.append(&p)
	} else {
		w.bool(false)
	}
	w.pad()
	for _, s := range stored {
		w.u32(tocDist, s)
	}
	w.pad()
	return nil
}
