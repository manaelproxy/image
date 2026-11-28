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

package vp8l

import "math/bits"

const (
	// maxCopyLength is the longest backward reference, RFC 9649, Section
	// 3.6.2.2.
	maxCopyLength = 4096

	// numLengthCodes is the number of length prefix codes in the green
	// alphabet, and numDistanceCodes the size of the distance alphabet,
	// Sections 3.6.2.2 and 3.7.2.1.2.
	numLengthCodes   = 24
	numDistanceCodes = 40

	// numNeighbourCodes is the number of distance codes reserved for the
	// close neighbourhood of a pixel, Section 3.6.2.2.1. A distance in
	// pixels is otherwise sent as the distance code dist + 120.
	numNeighbourCodes = 120

	// maxDistance is the longest distance in pixels a distance code can
	// express: the largest value of prefix code 39 is 1048576 (Section
	// 3.6.2.2, Table 4), less the 120 neighbourhood codes.
	maxDistance = 1<<20 - numNeighbourCodes
)

// prefixEncode splits v, at least 1, into the prefix code and extra bits
// of LZ77 prefix coding, RFC 9649, Section 3.6.2.2. It inverts the
// pseudocode there: values 1 to 4 are the prefix codes 0 to 3, and for a
// larger v, v-1 has its top bit at position b and the bit below it equal
// to s, giving the prefix code 2b+s with b-1 extra bits.
func prefixEncode(v uint32) (code, nExtra, extra uint32) {
	if v <= 4 {
		return v - 1, 0, 0
	}
	v--
	b := uint32(bits.Len32(v)) - 1
	s := v >> (b - 1) & 1
	nExtra = b - 1
	return 2*b + s, nExtra, v & (1<<nExtra - 1)
}

// neighbourOffsets is the distance map of RFC 9649, Section 3.6.2.2.1,
// Figure 20: distance code c+1 refers to the pixel xi columns to the left
// and yi rows above the current one.
var neighbourOffsets = [numNeighbourCodes][2]int8{
	{0, 1}, {1, 0}, {1, 1}, {-1, 1}, {0, 2}, {2, 0}, {1, 2},
	{-1, 2}, {2, 1}, {-2, 1}, {2, 2}, {-2, 2}, {0, 3}, {3, 0},
	{1, 3}, {-1, 3}, {3, 1}, {-3, 1}, {2, 3}, {-2, 3}, {3, 2},
	{-3, 2}, {0, 4}, {4, 0}, {1, 4}, {-1, 4}, {4, 1}, {-4, 1},
	{3, 3}, {-3, 3}, {2, 4}, {-2, 4}, {4, 2}, {-4, 2}, {0, 5},
	{3, 4}, {-3, 4}, {4, 3}, {-4, 3}, {5, 0}, {1, 5}, {-1, 5},
	{5, 1}, {-5, 1}, {2, 5}, {-2, 5}, {5, 2}, {-5, 2}, {4, 4},
	{-4, 4}, {3, 5}, {-3, 5}, {5, 3}, {-5, 3}, {0, 6}, {6, 0},
	{1, 6}, {-1, 6}, {6, 1}, {-6, 1}, {2, 6}, {-2, 6}, {6, 2},
	{-6, 2}, {4, 5}, {-4, 5}, {5, 4}, {-5, 4}, {3, 6}, {-3, 6},
	{6, 3}, {-6, 3}, {0, 7}, {7, 0}, {1, 7}, {-1, 7}, {5, 5},
	{-5, 5}, {7, 1}, {-7, 1}, {4, 6}, {-4, 6}, {6, 4}, {-6, 4},
	{2, 7}, {-2, 7}, {7, 2}, {-7, 2}, {3, 7}, {-3, 7}, {7, 3},
	{-7, 3}, {5, 6}, {-5, 6}, {6, 5}, {-6, 5}, {8, 0}, {4, 7},
	{-4, 7}, {7, 4}, {-7, 4}, {8, 1}, {8, 2}, {6, 6}, {-6, 6},
	{8, 3}, {5, 7}, {-5, 7}, {7, 5}, {-7, 5}, {8, 4}, {6, 7},
	{-6, 7}, {7, 6}, {-7, 6}, {8, 5}, {7, 7}, {-7, 7}, {8, 6},
	{8, 7},
}

// neighbourCodes inverts neighbourOffsets: neighbourCodes[yi][xi+7] is the
// distance code for the offset (xi, yi), or 0 if there is none.
var neighbourCodes = func() (t [8][16]uint8) {
	for c, o := range neighbourOffsets {
		t[o[1]][o[0]+7] = uint8(c + 1)
	}
	return t
}()

// distanceCode returns the distance code for a backward reference dist
// pixels back in an image width pixels wide, RFC 9649, Section 3.6.2.2.1.
// The decoder turns a neighbourhood code (xi, yi) into the distance
// xi + yi*width, so for each yi from 0 to 7 the pixel dist back is the
// offset (dist - yi*width, yi), which has a code if that xi is between -7
// and 8. In an image narrower than 16 pixels more than one row can give a
// code; any code that maps to dist decodes the same, and the smallest is
// used.
func distanceCode(dist, width int) uint32 {
	code := uint32(dist + numNeighbourCodes)
	for yi := range 8 {
		xi := dist - yi*width
		if xi < -7 {
			break
		}
		if xi <= 8 {
			if c := neighbourCodes[yi][xi+7]; c != 0 {
				code = min(code, uint32(c))
			}
		}
	}
	return code
}

// Kinds of token.
const (
	tokenLiteral = iota
	tokenCacheIndex
	tokenCopy
)

// token is one element of the LZ77-coded image, RFC 9649, Section
// 3.6.2: a literal pixel, a color cache index, or a backward reference.
type token struct {
	kind uint8
	// length is the length of a copy.
	length uint16
	// value is the ARGB value of a literal, the index of a color cache
	// code, or the distance code of a copy.
	value uint32
}

const (
	// minCopyLength is the shortest backward reference that is used, a
	// fixed length that applies at every distance. Shorter copies seldom
	// take fewer bits than the literals and color cache codes they
	// replace: on the test corpus, 4 gave smaller files in total than 2
	// or 3, and 5 to 8 gave about the same.
	minCopyLength = 4

	// maxHashBits sizes the table of chain heads; a small image gets a
	// table about twice its size instead.
	maxHashBits = 18

	// maxChain bounds the number of candidates examined at each pixel.
	maxChain = 64

	// windowBits sizes the ring of chain links. The window, 1 << 20
	// pixels, is longer than maxDistance, so a link is not overwritten
	// while it can still be followed.
	windowBits = 20
)

// backwardReferences turns argb, an image width pixels wide, into literals
// and backward references, RFC 9649, Section 3.6.2.2.
//
// The search is the single-pass greedy match of LZ77 coders such as zlib's
// DEFLATE: positions are kept in hash chains keyed by the next two pixels;
// at each position the chain is walked from the most recent entry, and
// the longest match found within maxChain candidates is taken if it is at
// least minCopyLength pixels long, and otherwise a literal is emitted.
//
// This design is deliberate; see PATENTS.md. It never estimates the
// entropy or bit cost of a reference and builds no statistical model of
// the references it has chosen, so there is no second pass or iteration
// that revises earlier choices (US 8,175,403). Candidates are compared by
// match length alone: no cost function of the distance is applied, and no
// position, such as the pixel one row above, is preferred over another
// (US 8,160,372, claims 5 to 7). Among matches of equal length the first
// one found is kept, which is the nearest only because the chain is walked
// from the most recently inserted position back.
func backwardReferences(argb []uint32, width int) []token {
	n := len(argb)
	tokens := make([]token, 0, n/2)
	if n < 2 {
		for _, p := range argb {
			tokens = append(tokens, token{kind: tokenLiteral, value: p})
		}
		return tokens
	}

	hashBits := min(maxHashBits, bits.Len(uint(n))+1)
	head := make([]int32, 1<<hashBits)
	for i := range head {
		head[i] = -1
	}
	window := 1 << windowBits
	if n < window {
		window = 1 << bits.Len(uint(n))
	}
	mask := window - 1
	prev := make([]int32, window)
	hash := func(i int) uint32 {
		k := uint64(argb[i])<<32 | uint64(argb[i+1])
		return uint32(k * 0x9e3779b97f4a7c15 >> (64 - hashBits))
	}
	insert := func(i int) {
		if i+1 < n {
			h := hash(i)
			prev[i&mask] = head[h]
			head[h] = int32(i)
		}
	}

	for i := 0; i < n; {
		bestLen, bestPos := 0, 0
		if i+1 < n {
			limit := min(maxCopyLength, n-i)
			p := int(head[hash(i)])
			for chain := maxChain; p >= 0 && chain > 0 && i-p <= maxDistance; chain-- {
				if argb[p+bestLen] == argb[i+bestLen] {
					l := 0
					for l < limit && argb[p+l] == argb[i+l] {
						l++
					}
					if l > bestLen {
						bestLen, bestPos = l, p
						if l == limit {
							break
						}
					}
				}
				p = int(prev[p&mask])
			}
		}
		if bestLen >= minCopyLength {
			tokens = append(tokens, token{
				kind:   tokenCopy,
				length: uint16(bestLen),
				value:  distanceCode(i-bestPos, width),
			})
			for j := i; j < i+bestLen; j++ {
				insert(j)
			}
			i += bestLen
			continue
		}
		tokens = append(tokens, token{kind: tokenLiteral, value: argb[i]})
		insert(i)
		i++
	}
	return tokens
}
