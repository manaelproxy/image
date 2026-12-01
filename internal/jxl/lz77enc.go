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

// LZ77 copies of the encoder (Sneyers et al. 2025, Sections 8.1.4 and
// 8.1.5).

const (
	// lz77MinCopy is the shortest copy the encoder makes, which every
	// stream with LZ77 signals as its minimum length.
	lz77MinCopy = 4

	// lz77MaxCopy bounds the length of a copy, and so the work of
	// comparing one candidate.
	lz77MaxCopy = 1 << 16

	// lz77MaxChain is the most earlier positions compared at each
	// position.
	lz77MaxChain = 32

	// lz77MaxHashBits bounds the hash table, which is sized to the
	// stream below it.
	lz77MaxHashBits = 16
)

// findCopies turns syms into symbols and LZ77 copies, or returns nil if
// it finds no copy. A copy's distance is given as the code that a stream
// with the distance multiplier codes it as.
//
// The search is the single greedy pass of LZ77 coders such as zlib's
// DEFLATE: the positions are kept in hash chains keyed by the next
// lz77MinCopy values; at each position the chain is walked from the
// most recent position back, over at most lz77MaxChain positions within
// the window of the decoder, and the longest match, of at most
// lz77MaxCopy symbols, is taken if it is at least lz77MinCopy symbols
// long, and otherwise the symbol is. The search compares values alone:
// the contexts of the symbols a copy replaces are not coded, and the
// symbols they stand for are the same.
//
// This design is deliberate; see PATENTS.md. The search estimates no
// entropy or bit cost of a copy and builds no statistical model of the
// copies it has chosen, so there is no second pass or iteration that
// revises them (US 8,175,403). Candidates are compared by match length
// alone: no cost function of the distance is applied, and no position,
// such as one a row of the distance multiplier above, is preferred over
// another (US 8,160,372, claims 5 to 7). Among matches of equal length
// the first found is kept, which is the nearest only because the chain
// is walked from the most recent position back. Whether the stream uses
// the copies at all is decided afterwards by its exact size.
func findCopies(syms []entropySymbol, distanceMultiplier uint32) []lz77Item {
	n := len(syms)
	if n < 2*lz77MinCopy {
		return nil
	}
	hashBits := min(lz77MaxHashBits, bits.Len(uint(n))+1)
	hash := func(i int) uint32 {
		h := uint32(0)
		for _, s := range syms[i : i+lz77MinCopy] {
			h = (h ^ s.value) * 0x9e3779b1
		}
		return h >> (32 - hashBits)
	}
	head := make([]int32, 1<<hashBits)
	for i := range head {
		head[i] = -1
	}
	prev := make([]int32, n)
	insert := func(i int) {
		if i+lz77MinCopy <= n {
			h := hash(i)
			prev[i] = head[h]
			head[h] = int32(i)
		}
	}

	special := specialDistanceCodes(distanceMultiplier)
	items := make([]lz77Item, 0, n)
	found := false
	for i := 0; i < n; {
		best, bestDist := 0, 0
		if i+lz77MinCopy <= n {
			limit := min(n-i, lz77MaxCopy)
			cand := head[hash(i)]
			for range lz77MaxChain {
				if cand < 0 || i-int(cand) > lz77WindowSize {
					break
				}
				l := 0
				for l < limit && syms[int(cand)+l].value == syms[i+l].value {
					l++
				}
				if l > best {
					best, bestDist = l, i-int(cand)
				}
				cand = prev[cand]
			}
		}
		if best < lz77MinCopy {
			items = append(items, lz77Item{ctx: syms[i].ctx, value: syms[i].value})
			insert(i)
			i++
			continue
		}
		found = true
		code := uint32(bestDist - 1)
		if distanceMultiplier != 0 {
			code += uint32(len(specialDistances))
			if c, ok := special[uint32(bestDist)]; ok {
				code = c
			}
		}
		items = append(items, lz77Item{ctx: syms[i].ctx, value: code, length: uint32(best)})
		for k := i; k < i+best; k++ {
			insert(k)
		}
		i += best
	}
	if !found {
		return nil
	}
	return items
}

// specialDistanceCodes maps each distance that a special distance code
// stands for with the distance multiplier to the first code that does,
// or returns nil for a stream without special distances.
func specialDistanceCodes(multiplier uint32) map[uint32]uint32 {
	if multiplier == 0 {
		return nil
	}
	m := make(map[uint32]uint32, len(specialDistances))
	for i, o := range specialDistances {
		d := max(int64(o[0])+int64(multiplier)*int64(o[1]), 1)
		if _, ok := m[uint32(d)]; !ok && d <= lz77WindowSize {
			m[uint32(d)] = uint32(i)
		}
	}
	return m
}
