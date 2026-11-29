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
	// maxAlphabetSize is the largest alphabet of a prefix code: the green
	// alphabet with the largest color cache, RFC 9649, Section 3.7.2.1.2.
	maxAlphabetSize = 256 + numLengthCodes + 1<<maxCacheBits

	// maxRootBits is the number of bits that the first level of a
	// decoding table resolves. Longer codes continue in a second-level
	// table.
	maxRootBits = 8

	// minPrefixCodeBits is the fewest bits a prefix code takes: a simple
	// code length code (RFC 9649, Section 3.7.2.1.1) of one symbol given
	// in 1 bit, after the bit that selects it, the bit for num_symbols and
	// is_first_8bits.
	minPrefixCodeBits = 4
)

// Fields of a decoding table entry. A leaf holds a symbol and the number
// of bits its code takes at that level; a link, in the first level, holds
// the offset and the number of index bits of a second-level table.
const (
	entryValueMask = 0xffff
	entryBitsShift = 16
	entryLink      = 1 << 31
)

// prefixDecoder decodes the symbols of one canonical prefix code, RFC
// 9649, Section 3.7. Bits are read first bit of the code first, so the
// table is indexed by the next rootBits bits of the stream, which hold the
// first rootBits bits of the code with the first one least significant.
//
// A code of a single symbol has a table of one leaf of 0 bits and a
// rootBits of 0, so that reading it consumes no bits (Section 3.7.2.1).
type prefixDecoder struct {
	table    []uint32
	mask     uint64 // 1<<rootBits - 1
	rootBits uint
}

// readSymbol reads one symbol coded with c.
func (br *bitReader) readSymbol(c *prefixDecoder) uint32 {
	if br.nbits < maxCodeLength {
		br.fill()
	}
	e := c.table[br.val&c.mask]
	if e&entryLink != 0 {
		br.val >>= c.rootBits
		br.nbits -= c.rootBits
		e = c.table[e&entryValueMask+uint32(br.val)&(1<<(e>>entryBitsShift&0xff)-1)]
	}
	n := uint(e >> entryBitsShift & 0xff)
	br.val >>= n
	br.nbits -= n
	return e & entryValueMask
}

// codeReader holds what reading prefix codes needs besides the stream:
// scratch space, and the number of table entries the codes of one image
// may still allocate.
type codeReader struct {
	lengths  [maxAlphabetSize]uint8
	sorted   [maxAlphabetSize]uint16
	clTable  [1 << maxCodeLengthCodeLength]uint32
	clLength [numCodeLengthCodes]uint8
	budget   int
}

// readPrefixCode reads the code lengths of a prefix code over an alphabet
// of alphabetSize symbols, RFC 9649, Section 3.7.2.1, and builds c from
// them. With a nil c the code is only checked, as for a prefix code group
// that no part of the image uses.
func (cr *codeReader) readPrefixCode(br *bitReader, alphabetSize int, c *prefixDecoder) error {
	lengths := cr.lengths[:alphabetSize]
	clear(lengths)
	if br.readBits(1) == 1 {
		// Section 3.7.2.1.1: simple code length code. One or two
		// symbols, each of length 1. Duplicate symbols are allowed and
		// make a single leaf.
		//
		// Only the distance alphabet, of 40 symbols, is smaller than
		// the 256 values of an 8-bit symbol, and the section says
		// nothing of a symbol outside the alphabet. Such a symbol is
		// ignored, as dwebp ignores it, rather than rejected; a code
		// left with no symbol is empty, and build rejects it.
		numSymbols := br.readBits(1) + 1
		isFirst8Bits := br.readBits(1)
		symbols := [2]uint32{br.readBits(1 + 7*uint(isFirst8Bits))}
		if numSymbols == 2 {
			symbols[1] = br.readBits(8)
		}
		for _, s := range symbols[:numSymbols] {
			if int(s) < alphabetSize {
				lengths[s] = 1
			}
		}
		return cr.build(lengths, c)
	}

	// Section 3.7.2.1.2: normal code length code. The code lengths are
	// prefix coded with a code whose own lengths come first.
	numCodeLengths := int(br.readBits(4)) + 4
	clear(cr.clLength[:])
	for _, s := range codeLengthCodeOrder[:numCodeLengths] {
		cr.clLength[s] = uint8(br.readBits(3))
	}
	clCode := prefixDecoder{table: cr.clTable[:]}
	if err := buildDecoder(cr.clLength[:], &clCode, cr.sorted[:], nil); err != nil {
		return err
	}

	maxSymbol := alphabetSize
	if br.readBits(1) == 1 {
		lengthNBits := 2 + 2*uint(br.readBits(3))
		maxSymbol = 2 + int(br.readBits(lengthNBits))
		if maxSymbol > alphabetSize {
			return FormatError("max_symbol is larger than the alphabet")
		}
	}

	// max_symbol counts the code-length symbols read, a repeat code
	// counting as one, and the lengths not reached stay zero.
	prev := uint8(8) // Code 16 before any nonzero length repeats 8.
	for s := 0; s < alphabetSize && maxSymbol > 0; maxSymbol-- {
		sym := br.readSymbol(&clCode)
		if sym < repeatPrevious {
			lengths[s] = uint8(sym)
			s++
			if sym != 0 {
				prev = uint8(sym)
			}
			continue
		}
		var repeat int
		var value uint8
		switch sym {
		case repeatPrevious:
			repeat, value = 3+int(br.readBits(2)), prev
		case repeatZero:
			repeat = 3 + int(br.readBits(3))
		default: // repeatZeroLong
			repeat = 11 + int(br.readBits(7))
		}
		if s+repeat > alphabetSize {
			return FormatError("code lengths run past the end of the alphabet")
		}
		for k := range repeat {
			lengths[s+k] = value
		}
		s += repeat
	}
	if br.overrun() {
		return errUnexpectedEOF
	}
	return cr.build(lengths, c)
}

// build builds c from lengths within the budget, or only checks lengths
// if c is nil.
func (cr *codeReader) build(lengths []uint8, c *prefixDecoder) error {
	if c == nil {
		return buildDecoder(lengths, nil, cr.sorted[:], nil)
	}
	return buildDecoder(lengths, c, cr.sorted[:], &cr.budget)
}

// buildDecoder builds the decoding table of the canonical prefix code with
// the given code lengths, 0 for an unused symbol, into c, RFC 9649,
// Section 3.7. With a nil c, lengths are only checked. sorted is scratch
// space of at least len(lengths) entries.
//
// The tree that the lengths describe must be complete: Section 3.7.2.1
// allows no other, except for a single leaf, whose code takes no bits
// whatever its length. A table that a non-nil c provides is reused if it
// is large enough; otherwise one is allocated, and its size, which the
// code lengths bound, is taken from *budget, if budget is non-nil.
//
// Codes are assigned in the canonical order of DEFLATE (RFC 1951, Section
// 3.2.2), which the Huffman coding reference of Section 3.7.1 describes:
// shorter codes first, and codes of equal length in increasing symbol
// order.
func buildDecoder(lengths []uint8, c *prefixDecoder, sorted []uint16, budget *int) error {
	var count [maxCodeLength + 1]int
	numSymbols, last := 0, 0
	for s, l := range lengths {
		if l != 0 {
			count[l]++
			numSymbols++
			last = s
		}
	}
	switch numSymbols {
	case 0:
		return FormatError("empty prefix code")
	case 1:
		if c != nil {
			if err := allocTable(c, 1, budget); err != nil {
				return err
			}
			c.table[0] = uint32(last)
			c.mask, c.rootBits = 0, 0
		}
		return nil
	}
	left := 1
	maxLen := 0
	for l := 1; l <= maxCodeLength; l++ {
		left = left<<1 - count[l]
		if left < 0 {
			return FormatError("over-subscribed prefix code")
		}
		if count[l] != 0 {
			maxLen = l
		}
	}
	if left != 0 {
		return FormatError("incomplete prefix code")
	}
	if c == nil {
		return nil
	}

	// Symbols in canonical order: by length, then by value.
	var offset [maxCodeLength + 2]int
	for l := 1; l <= maxCodeLength; l++ {
		offset[l+1] = offset[l] + count[l]
	}
	for s, l := range lengths {
		if l != 0 {
			sorted[offset[l]] = uint16(s)
			offset[l]++
		}
	}
	sorted = sorted[:numSymbols]

	root := uint(min(maxLen, maxRootBits))
	rootSize := 1 << root
	// A code longer than root bits continues in a second-level table
	// for its first root bits, as long as the longest code with that
	// prefix requires.
	var subBits [1 << maxRootBits]uint8
	forEachCode(lengths, sorted, func(s uint16, l uint, rev uint32) {
		if l > root {
			p := rev & uint32(rootSize-1)
			subBits[p] = max(subBits[p], uint8(l-root))
		}
	})
	size := rootSize
	var subOffset [1 << maxRootBits]int
	for p := range rootSize {
		if subBits[p] != 0 {
			subOffset[p] = size
			size += 1 << subBits[p]
		}
	}
	if err := allocTable(c, size, budget); err != nil {
		return err
	}
	for p := range rootSize {
		if subBits[p] != 0 {
			c.table[p] = entryLink | uint32(subBits[p])<<entryBitsShift | uint32(subOffset[p])
		}
	}
	forEachCode(lengths, sorted, func(s uint16, l uint, rev uint32) {
		if l <= root {
			for k := int(rev); k < rootSize; k += 1 << l {
				c.table[k] = uint32(l)<<entryBitsShift | uint32(s)
			}
			return
		}
		p := rev & uint32(rootSize-1)
		sub := c.table[subOffset[p]:][:1<<subBits[p]]
		n := l - root
		for k := int(rev >> root); k < len(sub); k += 1 << n {
			sub[k] = uint32(n)<<entryBitsShift | uint32(s)
		}
	})
	c.mask, c.rootBits = uint64(rootSize-1), root
	return nil
}

// allocTable gives c a table of size entries, reusing its table if it is
// large enough, and otherwise allocating one and charging it to *budget,
// if budget is non-nil.
func allocTable(c *prefixDecoder, size int, budget *int) error {
	if cap(c.table) >= size {
		c.table = c.table[:size]
		return nil
	}
	if budget != nil {
		if *budget < size {
			return UnsupportedError("prefix codes exceed the decoder's memory limit")
		}
		*budget -= size
	}
	c.table = make([]uint32, size)
	return nil
}

// forEachCode calls f for each symbol s in sorted, which lists the symbols
// with a nonzero length in canonical order, with its code length l and its
// canonical code bit-reversed, so that its first bit is the least
// significant.
func forEachCode(lengths []uint8, sorted []uint16, f func(s uint16, l uint, rev uint32)) {
	code := uint32(0)
	prevLen := uint(0)
	for _, s := range sorted {
		l := uint(lengths[s])
		code <<= l - prevLen
		prevLen = l
		f(s, l, uint32(bits.Reverse16(uint16(code)))>>(16-l))
		code++
	}
}
