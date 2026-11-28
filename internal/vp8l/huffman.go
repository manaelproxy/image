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

import (
	"math/bits"
	"slices"
)

const (
	// maxCodeLength is the longest code length that a normal code length
	// code can express: the code-length symbols 1 to 15, RFC 9649, Section
	// 3.7.2.1.2.
	maxCodeLength = 15

	// maxCodeLengthCodeLength is the longest length of the code-length
	// code itself, whose lengths are read with ReadBits(3).
	maxCodeLengthCodeLength = 7

	numCodeLengthCodes = 19
)

// codeLengthCodeOrder is kCodeLengthCodeOrder, RFC 9649, Section 3.7.2.1.2.
var codeLengthCodeOrder = [numCodeLengthCodes]int{17, 18, 0, 1, 2, 3, 4, 5, 16, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// Code-length symbols with a meaning other than a literal length, RFC 9649,
// Section 3.7.2.1.2.
const (
	repeatPrevious = 16 // Previous nonzero length, 3 + ReadBits(2) times.
	repeatZero     = 17 // Zero, 3 + ReadBits(3) times.
	repeatZeroLong = 18 // Zero, 11 + ReadBits(7) times.
)

// prefixCode is a canonical prefix code over one alphabet of a prefix code
// group, RFC 9649, Section 3.7.
type prefixCode struct {
	// lengths are the code lengths as transmitted; 0 marks an unused
	// symbol.
	lengths []uint8
	// codes hold each symbol's code with its bits reversed, so that
	// writing it least significant bit first sends the first bit of the
	// code first.
	codes []uint16
	// nbits is the number of bits written for each symbol. It equals
	// lengths except for a code with a single symbol, which is written
	// with no bits at all (Section 3.7.2.1).
	nbits []uint8
	// simple lists the symbols of a code sent as a simple code length
	// code (Section 3.7.2.1.1), in increasing order; it is nil for a
	// normal code length code.
	simple []int
}

// newPrefixCode builds a prefix code for symbols occurring counts[s] times
// in an alphabet of len(counts) symbols.
func newPrefixCode(counts []uint32) *prefixCode {
	return buildPrefixCode(counts, maxCodeLength)
}

// buildPrefixCode builds a prefix code whose lengths are at most
// maxLength.
func buildPrefixCode(counts []uint32, maxLength int) *prefixCode {
	lengths := huffmanLengths(counts, maxLength)
	c := &prefixCode{
		lengths: lengths,
		codes:   canonicalCodes(lengths),
		nbits:   slices.Clone(lengths),
	}
	var used []int
	for s, l := range lengths {
		if l != 0 {
			used = append(used, s)
		}
	}
	if len(used) <= 1 {
		// Section 3.7.2.1: a single leaf node is a complete tree whose
		// symbol consumes no bits. An empty code, which happens when a
		// prefix code is never used, is sent as the single symbol 0.
		clear(c.nbits)
		if len(used) == 0 {
			used = []int{0}
		}
	}
	// Section 3.7.2.1.1: up to two symbols below 256, each of length 1 (a
	// single symbol is coded as if it were). used is in increasing order,
	// which is also the canonical order in which the two symbols receive
	// the codes 0 and 1.
	if len(used) <= 2 && used[len(used)-1] < 256 {
		c.simple = used
	}
	return c
}

// writeSymbol writes symbol s.
func (c *prefixCode) writeSymbol(w *bitWriter, s int) {
	w.writeBits(uint32(c.codes[s]), uint(c.nbits[s]))
}

// cost returns the number of bits that writing each symbol counts[s] times
// takes, not counting extra bits.
func (c *prefixCode) cost(counts []uint32) int {
	n := 0
	for s, k := range counts {
		n += int(k) * int(c.nbits[s])
	}
	return n
}

// writeHeader writes the code lengths of c, RFC 9649, Section 3.7.2.1.
func (c *prefixCode) writeHeader(w *bitWriter) {
	if c.simple != nil {
		// Section 3.7.2.1.1: simple code length code.
		w.writeBits(1, 1)
		w.writeBits(uint32(len(c.simple)-1), 1)
		if s := c.simple[0]; s <= 1 {
			w.writeBits(0, 1) // is_first_8bits
			w.writeBits(uint32(s), 1)
		} else {
			w.writeBits(1, 1)
			w.writeBits(uint32(s), 8)
		}
		if len(c.simple) == 2 {
			w.writeBits(uint32(c.simple[1]), 8)
		}
		return
	}

	// Section 3.7.2.1.2: normal code length code. The code lengths are
	// run-length coded with the code-length symbols, which are themselves
	// prefix coded with lengths of at most 7.
	tokens := codeLengthTokens(c.lengths)
	var counts [numCodeLengthCodes]uint32
	for _, t := range tokens {
		counts[t.symbol]++
	}
	clc := buildPrefixCode(counts[:], maxCodeLengthCodeLength)
	n := numCodeLengthCodes
	for n > 4 && clc.lengths[codeLengthCodeOrder[n-1]] == 0 {
		n--
	}
	w.writeBits(0, 1)
	w.writeBits(uint32(n-4), 4)
	for _, s := range codeLengthCodeOrder[:n] {
		w.writeBits(uint32(clc.lengths[s]), 3)
	}
	// A 0 bit sets max_symbol to the alphabet size, so the code lengths
	// run to the end of the alphabet.
	w.writeBits(0, 1)
	for _, t := range tokens {
		clc.writeSymbol(w, int(t.symbol))
		switch t.symbol {
		case repeatPrevious:
			w.writeBits(uint32(t.extra), 2)
		case repeatZero:
			w.writeBits(uint32(t.extra), 3)
		case repeatZeroLong:
			w.writeBits(uint32(t.extra), 7)
		}
	}
}

// codeLengthToken is a code-length symbol and the value of its extra bits.
type codeLengthToken struct {
	symbol, extra uint8
}

// codeLengthTokens run-length codes lengths with the code-length symbols of
// RFC 9649, Section 3.7.2.1.2.
func codeLengthTokens(lengths []uint8) []codeLengthToken {
	var tokens []codeLengthToken
	// Symbol 16 repeats the previous nonzero length, which is 8 before any
	// has been sent.
	prev := uint8(8)
	for i := 0; i < len(lengths); {
		v := lengths[i]
		r := 1
		for i+r < len(lengths) && lengths[i+r] == v {
			r++
		}
		i += r
		if v == 0 {
			for r >= 11 {
				k := min(r, 138)
				tokens = append(tokens, codeLengthToken{repeatZeroLong, uint8(k - 11)})
				r -= k
			}
			if r >= 3 {
				tokens = append(tokens, codeLengthToken{repeatZero, uint8(r - 3)})
				r = 0
			}
		} else {
			if v != prev {
				tokens = append(tokens, codeLengthToken{v, 0})
				prev = v
				r--
			}
			for r >= 3 {
				k := min(r, 6)
				tokens = append(tokens, codeLengthToken{repeatPrevious, uint8(k - 3)})
				r -= k
			}
		}
		for ; r > 0; r-- {
			tokens = append(tokens, codeLengthToken{v, 0})
		}
	}
	return tokens
}

// huffmanLengths returns the code lengths of a Huffman code for symbols
// occurring counts[s] times, none longer than maxLength. Unused symbols
// get length 0, and a single used symbol gets length 1. With two or more
// used symbols the code is complete, as RFC 9649, Section 3.7.2.1
// requires.
//
// When the optimal code is too deep, the counts are halved, keeping every
// used symbol at least 1, and the code is built again. That converges:
// once all counts are equal the tree is balanced, and its depth,
// ceil(log2(n)) for n symbols, is within maxLength for every alphabet of
// the format.
func huffmanLengths(counts []uint32, maxLength int) []uint8 {
	lengths := make([]uint8, len(counts))
	var syms []int
	var weights []uint64
	for s, c := range counts {
		if c != 0 {
			syms = append(syms, s)
			weights = append(weights, uint64(c))
		}
	}
	switch len(syms) {
	case 0:
		return lengths
	case 1:
		lengths[syms[0]] = 1
		return lengths
	}
	for !huffmanDepths(syms, weights, lengths, maxLength) {
		for i, w := range weights {
			weights[i] = max(w/2, 1)
		}
	}
	return lengths
}

// huffmanDepths builds a Huffman tree over the symbols syms with the given
// weights and stores the depth of each leaf in lengths. It reports false,
// leaving lengths in an unspecified state, if a leaf is deeper than
// maxLength.
//
// It uses the two-queue construction: the leaves sorted by weight, and
// the internal nodes, which are created in order of nondecreasing weight.
// Ties go to the leaf and then to the lower symbol, so the result does not
// depend on the sort's stability.
func huffmanDepths(syms []int, weights []uint64, lengths []uint8, maxLength int) bool {
	n := len(syms)
	leaves := make([]int, n) // Indices into syms, by weight.
	for i := range leaves {
		leaves[i] = i
	}
	slices.SortFunc(leaves, func(a, b int) int {
		if weights[a] != weights[b] {
			if weights[a] < weights[b] {
				return -1
			}
			return 1
		}
		return syms[a] - syms[b]
	})

	// Node i < n is leaf leaves[i]; node n+j is internal node j.
	weight := make([]uint64, 2*n-1)
	for i, l := range leaves {
		weight[i] = weights[l]
	}
	parent := make([]int, 2*n-1)
	nextLeaf, nextInternal := 0, n
	pick := func(end int) int {
		if nextLeaf < n && (nextInternal >= end || weight[nextLeaf] <= weight[nextInternal]) {
			nextLeaf++
			return nextLeaf - 1
		}
		nextInternal++
		return nextInternal - 1
	}
	for end := n; end < 2*n-1; end++ {
		a := pick(end)
		b := pick(end)
		weight[end] = weight[a] + weight[b]
		parent[a], parent[b] = end, end
	}

	depth := make([]int, 2*n-1)
	for i := 2*n - 3; i >= 0; i-- { // The root, 2n-2, has depth 0.
		depth[i] = depth[parent[i]] + 1
	}
	for i, l := range leaves {
		if depth[i] > maxLength {
			return false
		}
		lengths[syms[l]] = uint8(depth[i])
	}
	return true
}

// canonicalCodes assigns the canonical prefix code for lengths, as DEFLATE
// does (RFC 1951, Section 3.2.2): shorter codes first, and codes of equal
// length in increasing symbol order. The codes are returned bit-reversed
// for writing least significant bit first.
func canonicalCodes(lengths []uint8) []uint16 {
	var count [maxCodeLength + 1]int
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	var next [maxCodeLength + 1]uint32
	code := uint32(0)
	for l := 1; l <= maxCodeLength; l++ {
		code = (code + uint32(count[l-1])) << 1
		next[l] = code
	}
	codes := make([]uint16, len(lengths))
	for s, l := range lengths {
		if l != 0 {
			codes[s] = bits.Reverse16(uint16(next[l])) >> (16 - l)
			next[l]++
		}
	}
	return codes
}
