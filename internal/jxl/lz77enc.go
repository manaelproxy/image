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
	// The values alone, which the search compares.
	vals := uint32Bufs.get(n)
	for _, s := range syms {
		vals = append(vals, s.value)
	}
	defer uint32Bufs.put(vals)
	hashBits := min(lz77MaxHashBits, bits.Len(uint(n))+1)
	hash := func(i int) uint32 {
		h := uint32(0)
		for _, v := range vals[i : i+lz77MinCopy] {
			h = (h ^ v) * 0x9e3779b1
		}
		return h >> (32 - hashBits)
	}
	head := int32Bufs.get(1 << hashBits)[:1<<hashBits]
	for i := range head {
		head[i] = -1
	}
	defer int32Bufs.put(head)
	prev := int32Bufs.get(n)[:n]
	defer int32Bufs.put(prev)
	insert := func(i int, h uint32) {
		prev[i] = head[h]
		head[h] = int32(i)
	}

	special := specialDistanceCodes(distanceMultiplier)
	items := itemBufs.get(n)
	found := false
	for i := 0; i < n; {
		best, bestDist := 0, 0
		h := uint32(0)
		if i+lz77MinCopy <= n {
			h = hash(i)
			limit := min(n-i, lz77MaxCopy)
			cand := head[h]
			for range lz77MaxChain {
				if cand < 0 || i-int(cand) > lz77WindowSize {
					break
				}
				// A candidate that differs from position i at the
				// length of the longest match so far is no longer,
				// and would have to be longer to replace it, so the
				// rest of it is not compared.
				if c := int(cand); best < limit && vals[c+best] == vals[i+best] {
					l := 0
					for l < limit && vals[c+l] == vals[i+l] {
						l++
					}
					if l > best {
						best, bestDist = l, i-c
					}
				}
				if best == limit {
					// No candidate can be longer.
					break
				}
				cand = prev[cand]
			}
		}
		if best < lz77MinCopy {
			items = append(items, lz77Item{ctx: syms[i].ctx, value: syms[i].value})
			if i+lz77MinCopy <= n {
				insert(i, h)
			}
			i++
			continue
		}
		found = true
		code := uint32(bestDist - 1)
		if distanceMultiplier != 0 {
			code += uint32(len(specialDistances))
			if bestDist < len(special) && special[bestDist] != 0 {
				code = uint32(special[bestDist] - 1)
			}
		}
		items = append(items, lz77Item{ctx: syms[i].ctx, value: code, length: uint32(best)})
		for k := i; k < i+best && k+lz77MinCopy <= n; k++ {
			insert(k, hash(k))
		}
		i += best
	}
	if !found {
		itemBufs.put(items)
		return nil
	}
	return items
}

// specialDistanceCodes returns, for each distance up to the largest that
// a special distance code stands for with the distance multiplier, 1
// more than the first code that does, or 0 if none does, or nil for a
// stream without special distances. The table is at most about 8 times
// the multiplier long, and never more than the window of the decoder.
func specialDistanceCodes(multiplier uint32) []uint8 {
	if multiplier == 0 {
		return nil
	}
	dist := func(o [2]int8) int64 {
		return max(int64(o[0])+int64(multiplier)*int64(o[1]), 1)
	}
	longest := int64(0)
	for _, o := range specialDistances {
		if d := dist(o); d <= lz77WindowSize {
			longest = max(longest, d)
		}
	}
	t := make([]uint8, longest+1)
	for i, o := range specialDistances {
		if d := dist(o); d <= lz77WindowSize && t[d] == 0 {
			t[d] = uint8(i + 1)
		}
	}
	return t
}
