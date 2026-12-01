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

// Prefix codes are signalled as Brotli signals them, RFC 7932, Sections
// 3.4 and 3.5 (Sneyers et al. 2025, Section 8.2.2), and decoded as
// canonical codes, RFC 7932, Section 3.2: codes are assigned in order of
// length, and of symbol within a length, and their bits are read most
// significant first. libjxl reads them in HuffmanDecodingData in
// lib/jxl/dec_huffman.cc.

// prefixRootBits is the number of bits that the table of a prefix code
// decodes at once; longer codes are decoded bit by bit after them.
const prefixRootBits = 8

// prefixCode is a canonical prefix code. A code of a single symbol has
// no bits.
type prefixCode struct {
	// root has an entry for each value of the next rootBits bits: the
	// symbol and length of the code that they start with, or a length of
	// 0 when it is longer than rootBits.
	root     []prefixEntry
	rootBits uint
	// count is the number of codes of each length, and symbols the
	// symbols in order of their codes, for the codes longer than
	// rootBits.
	count   [maxPrefixBits + 1]uint16
	symbols []uint16
	// short is the number of codes of rootBits or fewer bits.
	short int
}

type prefixEntry struct {
	symbol uint16
	length uint8
}

// readPrefixCodes reads the prefix codes of n clusters: the sizes of
// their alphabets, and then each code (DecodeANSCodes in
// lib/jxl/dec_ans.cc). The size of an alphabet is 1 plus the 16-bit
// counterpart of U8(), at most 2^15, and the code of an alphabet of one
// symbol takes no bits.
func readPrefixCodes(r *bitReader, n int) []prefixCode {
	sizes := make([]uint32, n)
	for i := range sizes {
		sizes[i] = r.u16() + 1
		if r.err == nil && sizes[i] > 1<<maxPrefixBits {
			r.invalid("prefix code alphabet of %d symbols", sizes[i])
			return nil
		}
	}
	codes := make([]prefixCode, n)
	var lengths []uint8
	for i, size := range sizes {
		if r.err != nil {
			return nil
		}
		if size == 1 {
			codes[i].build([]uint8{0})
			continue
		}
		lengths = readPrefixLengths(r, size, lengths)
		if r.err != nil {
			return nil
		}
		codes[i].build(lengths)
	}
	return codes
}

// readPrefixLengths reads the code lengths of a prefix code of an
// alphabet of size symbols into buf, which it reuses if large enough. A
// code is either simple, RFC 7932, Section 3.4, or complex, Section 3.5.
func readPrefixLengths(r *bitReader, size uint32, buf []uint8) []uint8 {
	if uint32(cap(buf)) < size {
		buf = make([]uint8, size)
	}
	lengths := buf[:size]
	clear(lengths)
	hskip := r.u(2)
	if hskip == 1 {
		readSimplePrefixCode(r, lengths)
	} else {
		readComplexPrefixCode(r, lengths, hskip)
	}
	return lengths
}

// readSimplePrefixCode reads a simple prefix code, RFC 7932, Section 3.4:
// 1 to 4 distinct symbols of the alphabet, in as many bits as the largest
// symbol takes, and for 4 symbols a bit that selects their lengths.
// Their lengths are fixed by their order, which ReadSimpleCode in
// lib/jxl/dec_huffman.cc also gives; a single symbol has a code of no
// bits.
func readSimplePrefixCode(r *bitReader, lengths []uint8) {
	n := r.u(2) + 1
	width := uint(bits.Len32(uint32(len(lengths) - 1)))
	var symbols [4]uint32
	for i := range n {
		symbols[i] = r.u(width)
		if r.err != nil {
			return
		}
		if symbols[i] >= uint32(len(lengths)) {
			r.invalid("prefix code symbol %d of an alphabet of %d", symbols[i], len(lengths))
			return
		}
		for _, s := range symbols[:i] {
			if s == symbols[i] {
				r.invalid("prefix code symbol %d given twice", s)
				return
			}
		}
	}
	var codeLengths []uint8
	switch n {
	case 1:
		// A single symbol is marked with a length of 16, which build
		// treats as a code of no bits.
		codeLengths = []uint8{16}
	case 2:
		codeLengths = []uint8{1, 1}
	case 3:
		codeLengths = []uint8{1, 2, 2}
	case 4:
		codeLengths = []uint8{2, 2, 2, 2}
		if r.bool() {
			codeLengths = []uint8{1, 2, 3, 3}
		}
	}
	for i, l := range codeLengths {
		lengths[symbols[i]] = l
	}
}

// codeLengthOrder is the order in which the lengths of the code length
// code are given, RFC 7932, Section 3.5.
var codeLengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// codeLengthCodeLength decodes a length of the code length code, which
// RFC 7932, Section 3.5, codes with a fixed prefix code: in the order the
// bits are read, 0 0 for 0, 1 0 for 4, 0 1 for 3, 1 1 0 for 2, 1 1 1 0
// for 1 and 1 1 1 1 for 5 (the static table of
// HuffmanDecodingData::ReadFromBitStream in lib/jxl/dec_huffman.cc).
func codeLengthCodeLength(r *bitReader) uint8 {
	switch r.u(2) { // the first bit read is the low bit
	case 0b00:
		return 0
	case 0b01:
		return 4
	case 0b10:
		return 3
	}
	if !r.bool() {
		return 2
	}
	if !r.bool() {
		return 1
	}
	return 5
}

// readComplexPrefixCode reads a complex prefix code, RFC 7932, Section
// 3.5, whose first hskip lengths of the code length code are zero.
func readComplexPrefixCode(r *bitReader, lengths []uint8, hskip uint32) {
	// The code length code: lengths of up to 5 bits for the 18 code
	// length symbols, in codeLengthOrder, until they fill the code. A
	// single length of any value is a code of no bits.
	var clLengths [18]uint8
	space, nonZero := 32, 0
	for i := hskip; i < 18 && space > 0; i++ {
		l := codeLengthCodeLength(r)
		clLengths[codeLengthOrder[i]] = l
		if l != 0 {
			space -= 32 >> l
			nonZero++
		}
	}
	if r.err != nil {
		return
	}
	if nonZero != 1 && space != 0 {
		r.invalid("incomplete code length code")
		return
	}
	if nonZero == 1 {
		for i, l := range clLengths {
			if l != 0 {
				clLengths[i] = 16
			}
		}
	}
	var cl prefixCode
	cl.build(clLengths[:])

	// The code lengths: 0 to 15 are lengths, 16 repeats the last
	// non-zero length, initially 8, 3 to 6 times by 2 bits, and 17
	// repeats zero 3 to 10 times by 3 bits; a repetition code after one
	// of its kind extends it, multiplying what it repeats by 4 or 8
	// minus the first 2. They end when the code is full, at 2^15 for
	// lengths of up to 15 bits, which it must be exactly
	// (ReadHuffmanCodeLengths in lib/jxl/dec_huffman.cc).
	const full = 1 << maxPrefixBits
	space = full
	prev := uint8(8)
	repeat, repeatLength := 0, uint8(0)
	for i := 0; i < len(lengths) && space > 0; {
		sym := cl.decode(r)
		if r.err != nil {
			return
		}
		if sym < 16 {
			repeat = 0
			lengths[i] = uint8(sym)
			i++
			if sym != 0 {
				prev = uint8(sym)
				space -= full >> sym
			}
			continue
		}
		extra := uint(sym - 14) // 2 bits for 16, 3 for 17
		length := uint8(0)
		if sym == 16 {
			length = prev
		}
		if repeatLength != length {
			repeat, repeatLength = 0, length
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(r.u(extra)) + 3
		delta := repeat - old
		if delta > len(lengths)-i {
			r.invalid("code length repetition past the end of the alphabet")
			return
		}
		for range delta {
			lengths[i] = length
			i++
		}
		if length != 0 {
			space -= delta << (maxPrefixBits - length)
		}
	}
	if r.err == nil && space != 0 {
		r.invalid("prefix code that does not fill its code space")
	}
}

// build makes the code of the given lengths, which the readers check to
// fill the code space exactly. A length of 16 marks the single symbol of
// a code of no bits.
func (p *prefixCode) build(lengths []uint8) {
	*p = prefixCode{}
	for s, l := range lengths {
		if l == 16 || len(lengths) == 1 {
			p.root = []prefixEntry{{symbol: uint16(s)}}
			return
		}
	}
	maxLength := 0
	for _, l := range lengths {
		p.count[l]++
		maxLength = max(maxLength, int(l))
	}
	p.count[0] = 0
	p.rootBits = uint(min(maxLength, prefixRootBits))
	p.root = make([]prefixEntry, 1<<p.rootBits)

	// The canonical codes, in order of length and then of symbol, RFC
	// 7932, Section 3.2: next is the next code of each length, and the
	// symbols are visited in order. A code no longer than rootBits fills
	// each root entry whose low bits are its bits in the order they are
	// read; the longer codes are kept in order of their codes, from the
	// position of the first of their length.
	var next, at [maxPrefixBits + 1]uint32
	code, long := uint32(0), uint32(0)
	for l := 1; l <= maxPrefixBits; l++ {
		code = (code + uint32(p.count[l-1])) << 1
		next[l] = code
		if uint(l) > p.rootBits {
			at[l] = long
			long += uint32(p.count[l])
		}
	}
	p.symbols = make([]uint16, long)
	for s, l := range lengths {
		if l == 0 {
			continue
		}
		if uint(l) > p.rootBits {
			p.symbols[at[l]] = uint16(s)
			at[l]++
			continue
		}
		rev := bits.Reverse32(next[l]) >> (32 - l)
		next[l]++
		for i := rev; i < uint32(len(p.root)); i += 1 << l {
			p.root[i] = prefixEntry{symbol: uint16(s), length: l}
		}
	}
	for l := range p.rootBits + 1 {
		p.short += int(p.count[l])
	}
}

// decode reads the next symbol of the code.
func (p *prefixCode) decode(r *bitReader) uint32 {
	if p.rootBits == 0 {
		return uint32(p.root[0].symbol)
	}
	e := p.root[r.peek(p.rootBits)]
	if e.length != 0 {
		r.skip(uint64(e.length))
		return uint32(e.symbol)
	}
	// A code longer than rootBits, decoded a bit at a time as the
	// canonical code it is, RFC 7932, Section 3.2: first is the first
	// code of length l, and index the number of codes shorter than l.
	// The codes of rootBits or fewer bits come before p.symbols.
	code, first, index := 0, 0, 0
	for l := 1; l <= maxPrefixBits; l++ {
		code |= int(r.u(1))
		count := int(p.count[l])
		if code < first+count {
			if i := index + code - first - p.short; i >= 0 {
				return uint32(p.symbols[i])
			}
			break
		}
		index += count
		first = (first + count) << 1
		code <<= 1
	}
	r.invalid("prefix code not in the code")
	return 0
}
