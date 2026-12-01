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
	"math/bits"
	"slices"
)

// Prefix codes of the encoder, signalled as RFC 7932, Sections 3.4 and
// 3.5, signals them, which readPrefixCodes reads, and written as
// canonical codes, Section 3.2.

// writePrefixStream writes, to a new writer, what follows the context
// map of a stream coded with prefix codes: the choice of prefix codes,
// the configuration of each cluster, the code of each cluster, built
// from hists, its histogram of tokens, and then tokens.
func writePrefixStream(configs []hybridUint, hists [][]uint32, tokens []streamToken) *bitWriter {
	w := new(bitWriter)
	codes := writePrefixCodes(w, configs, hists)
	writePrefixTokens(w, codes, tokens)
	return w
}

// writePrefixCodes writes the choice of prefix codes, the configuration
// of each cluster and the code of each cluster, built from hists, its
// histogram of tokens, and returns the codes.
func writePrefixCodes(w *bitWriter, configs []hybridUint, hists [][]uint32) []prefixEncoding {
	w.bool(true)
	for _, c := range configs {
		w.hybridUint(c, maxPrefixBits)
	}
	sizes := make([]int, len(hists))
	for i, h := range hists {
		sizes[i] = max(alphabetSize(h), 1)
		w.u16(uint32(sizes[i] - 1))
	}
	codes := make([]prefixEncoding, len(hists))
	for i, h := range hists {
		if sizes[i] > 1 {
			codes[i] = writePrefixCode(w, h[:sizes[i]])
		}
	}
	return codes
}

// writePrefixTokens writes tokens with the codes of their clusters, each
// followed by its raw bits.
func writePrefixTokens(w *bitWriter, codes []prefixEncoding, tokens []streamToken) {
	for _, t := range tokens {
		if c := &codes[t.cluster]; c.lengths != nil {
			w.u(uint(c.lengths[t.token]), uint64(c.codes[t.token]))
		}
		w.u(uint(t.nbits), uint64(t.raw))
	}
}

// prefixEncoding is a prefix code to write symbols with: the length of
// each symbol's code, and its bits in the order they are written. A
// code of no bits has nil lengths.
type prefixEncoding struct {
	lengths []uint8
	codes   []uint32
}

// newPrefixEncoding returns the canonical code of lengths, RFC 7932,
// Section 3.2, as prefixCode.build assigns it: in order of length and
// then of symbol, each code read most significant bit first.
func newPrefixEncoding(lengths []uint8) prefixEncoding {
	var count, next [maxPrefixBits + 2]uint32
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	code := uint32(0)
	for l := 1; l <= maxPrefixBits+1; l++ {
		code = (code + count[l-1]) << 1
		next[l] = code
	}
	e := prefixEncoding{lengths: lengths, codes: make([]uint32, len(lengths))}
	for s, l := range lengths {
		if l != 0 {
			e.codes[s] = bits.Reverse32(next[l]) >> (32 - l)
			next[l]++
		}
	}
	return e
}

// writePrefixCode writes the code of hist, which counts the symbols of an
// alphabet of len(hist) symbols, at least 2, and returns it: a simple
// code for 4 symbols or fewer, and otherwise a complex code of lengths of
// at most 15 bits.
func writePrefixCode(w *bitWriter, hist []uint32) prefixEncoding {
	var used []int
	for s, n := range hist {
		if n != 0 {
			used = append(used, s)
		}
	}
	if len(used) <= 1 {
		// RFC 7932, Section 3.4: a single symbol, of a code of no bits.
		w.u(2, 1)
		w.u(2, 0)
		sym := 0
		if len(used) == 1 {
			sym = used[0]
		}
		w.u(uint(bits.Len(uint(len(hist)-1))), uint64(sym))
		return prefixEncoding{}
	}
	lengths := huffmanLengths(hist, maxPrefixBits)
	if len(used) <= 4 {
		// Section 3.4: the lengths follow from the order of the symbols,
		// shortest first, and for 4 symbols from a bit that selects
		// lengths 1, 2, 3 and 3 over 2 for each.
		slices.SortStableFunc(used, func(a, b int) int { return cmp.Compare(lengths[a], lengths[b]) })
		w.u(2, 1)
		w.u(2, uint64(len(used)-1))
		for _, s := range used {
			w.u(uint(bits.Len(uint(len(hist)-1))), uint64(s))
		}
		if len(used) == 4 {
			w.bool(lengths[used[3]] == 3)
		}
		return newPrefixEncoding(lengths)
	}
	writeComplexPrefixCode(w, lengths)
	return newPrefixEncoding(lengths)
}

// alphabetSize returns the number of tokens up to the last that hist
// counts, 0 if it counts none.
func alphabetSize(hist []uint32) int {
	for n := len(hist); n > 0; n-- {
		if hist[n-1] != 0 {
			return n
		}
	}
	return 0
}

// codeLengthSymbol is a symbol of the code lengths of a complex prefix
// code, RFC 7932, Section 3.5: a length from 0 to 15, or 16 or 17 for a
// repetition of extra bits.
type codeLengthSymbol struct {
	symbol uint8
	extra  uint8
}

// writeComplexPrefixCode writes the code of lengths, which fill the code
// space of 15 bits exactly, as a complex prefix code, RFC 7932, Section
// 3.5: the lengths up to the last that is not 0, with runs of 3 or more
// zeros as repetitions of 17 and runs of 3 or more of the last length
// written as repetitions of 16, then the code length code that codes
// them, whose own lengths come first.
func writeComplexPrefixCode(w *bitWriter, lengths []uint8) {
	last := len(lengths) - 1
	for lengths[last] == 0 {
		last--
	}
	var syms []codeLengthSymbol
	prev := uint8(8)
	for i := 0; i <= last; {
		l := lengths[i]
		run := 1
		for i+run <= last && lengths[i+run] == l {
			run++
		}
		i += run
		if l != 0 && l != prev {
			syms = append(syms, codeLengthSymbol{symbol: l})
			prev = l
			run--
		}
		if run < 3 {
			for range run {
				syms = append(syms, codeLengthSymbol{symbol: l})
			}
			continue
		}
		symbol, extraBits := uint8(16), 2
		if l == 0 {
			symbol, extraBits = 17, 3
		}
		for _, e := range repeatExtras(run, extraBits) {
			syms = append(syms, codeLengthSymbol{symbol: symbol, extra: uint8(e)})
		}
	}

	// The code length code, of lengths of at most 5 bits. A code of a
	// single symbol has no bits, and is signalled by a single length that
	// is not 0, after which the code space is never filled, so that every
	// length is given.
	var clHist [18]uint32
	for _, s := range syms {
		clHist[s.symbol]++
	}
	clLengths := huffmanLengths(clHist[:], 5)
	single := 0
	for _, n := range clHist {
		if n != 0 {
			single++
		}
	}
	if single == 1 {
		for s, n := range clHist {
			if n != 0 {
				clLengths[s] = 1
			}
		}
	}
	end := len(codeLengthOrder)
	if single > 1 {
		for clLengths[codeLengthOrder[end-1]] == 0 {
			end--
		}
	}
	hskip := 0
	if clLengths[codeLengthOrder[0]] == 0 && clLengths[codeLengthOrder[1]] == 0 {
		hskip = 2
		if clLengths[codeLengthOrder[2]] == 0 {
			hskip = 3
		}
	}
	w.u(2, uint64(hskip))
	for _, s := range codeLengthOrder[hskip:end] {
		writeCodeLengthCodeLength(w, clLengths[s])
	}
	cl := prefixEncoding{}
	if single > 1 {
		cl = newPrefixEncoding(clLengths)
	}
	for _, s := range syms {
		if cl.lengths != nil {
			w.u(uint(cl.lengths[s.symbol]), uint64(cl.codes[s.symbol]))
		}
		switch s.symbol {
		case 16:
			w.u(2, uint64(s.extra))
		case 17:
			w.u(3, uint64(s.extra))
		}
	}
}

// repeatExtras returns the extra bits of the repetitions that repeat a
// length run times, at least 3, with extraBits bits each: a repetition
// right after one of its kind multiplies what is repeated, less 2, by
// 2^extraBits and adds 3 and its extra bits, as readComplexPrefixCode
// reads it, so the last extra bits are the low bits of run - 3 and the
// ones before repeat the rest.
func repeatExtras(run, extraBits int) []int {
	if run <= 1<<extraBits+2 {
		return []int{run - 3}
	}
	return append(repeatExtras((run-3)>>extraBits+2, extraBits), (run-3)&(1<<extraBits-1))
}

// writeCodeLengthCodeLength writes l, a length of the code length code,
// in the fixed code that codeLengthCodeLength reads.
func writeCodeLengthCodeLength(w *bitWriter, l uint8) {
	switch l {
	case 0:
		w.u(2, 0b00)
	case 4:
		w.u(2, 0b01)
	case 3:
		w.u(2, 0b10)
	case 2:
		w.u(3, 0b011)
	case 1:
		w.u(4, 0b0111)
	case 5:
		w.u(4, 0b1111)
	}
}

// huffmanLengths returns the lengths of a Huffman code of hist, at most
// limit bits each, 0 for a symbol that hist does not count. The counts
// are raised to a floor, doubled each time, until the lengths fit:
// counts that are all equal give lengths of at most ⌈log2 n⌉, so the
// limit is met once n symbols fit in it.
func huffmanLengths(hist []uint32, limit int) []uint8 {
	lengths := make([]uint8, len(hist))
	for floor := uint64(1); ; floor *= 2 {
		if huffman(hist, floor, lengths) <= limit {
			return lengths
		}
	}
}

// huffman sets lengths to the lengths of the Huffman code of the counts
// of hist raised to floor, and returns the longest. A single symbol
// takes length 1.
func huffman(hist []uint32, floor uint64, lengths []uint8) int {
	type node struct {
		count         uint64
		left, right   int // children, or -1 for a leaf
		symbol, depth int
	}
	var nodes []node
	for s, n := range hist {
		if n != 0 {
			nodes = append(nodes, node{count: max(uint64(n), floor), left: -1, right: -1, symbol: s})
		}
	}
	clear(lengths)
	if len(nodes) == 0 {
		return 0
	}
	if len(nodes) == 1 {
		lengths[nodes[0].symbol] = 1
		return 1
	}
	// The two-queue construction: the leaves in order of count, and the
	// merged nodes, which are made in order of count.
	slices.SortStableFunc(nodes, func(a, b node) int { return cmp.Compare(a.count, b.count) })
	leaves := len(nodes)
	nextLeaf, nextMerged := 0, leaves
	take := func() int {
		if nextLeaf < leaves && (nextMerged >= len(nodes) || nodes[nextLeaf].count <= nodes[nextMerged].count) {
			nextLeaf++
			return nextLeaf - 1
		}
		nextMerged++
		return nextMerged - 1
	}
	for range leaves - 1 {
		a := take()
		b := take()
		nodes = append(nodes, node{count: nodes[a].count + nodes[b].count, left: a, right: b})
	}
	longest := 0
	for i := len(nodes) - 1; i >= 0; i-- {
		n := &nodes[i]
		if n.left < 0 {
			lengths[n.symbol] = uint8(n.depth)
			longest = max(longest, n.depth)
			continue
		}
		nodes[n.left].depth = n.depth + 1
		nodes[n.right].depth = n.depth + 1
	}
	return longest
}
