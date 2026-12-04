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

package brotli

import (
	"math/bits"
	"slices"
)

// maxCodeLength is the longest code of a prefix code, RFC 7932, Section
// 3.5: code lengths are 0 to 15.
const maxCodeLength = 15

// rootBits is the number of bits that the table of a prefix code decodes
// at once; longer codes are decoded bit by bit after them.
const rootBits = 8

// prefixCode is a canonical prefix code, RFC 7932, Section 3.2. A code of
// a single symbol has no bits.
type prefixCode struct {
	// root has an entry for each value of the next bits bits: the symbol
	// and length of the code that they start with, or a length of 0 when
	// the code is longer than bits.
	root []prefixEntry
	bits uint
	// count is the number of codes of each length, and long the symbols
	// of the codes longer than bits, in the order of their codes.
	count [maxCodeLength + 1]uint16
	long  []uint16
	// short is the number of codes of bits or fewer bits.
	short int
}

type prefixEntry struct {
	symbol uint16
	length uint8
}

// readPrefixCode reads a prefix code over an alphabet of size symbols,
// RFC 7932, Section 3: its first 2 bits are 1 for a simple code, Section
// 3.4, and otherwise HSKIP of a complex code, Section 3.5. lengths is a
// buffer of at least size bytes that the complex code uses.
func (p *prefixCode) read(r *bitReader, size int, lengths []uint8) {
	hskip := r.u(2)
	if hskip == 1 {
		p.readSimple(r, size)
		return
	}
	p.readComplex(r, hskip, lengths[:size])
}

// readSimple reads a simple prefix code, RFC 7932, Section 3.4: NSYM - 1
// in 2 bits, NSYM distinct symbols of ALPHABET_BITS bits, the fewest that
// represent every symbol of the alphabet, and for NSYM = 4 a tree-select
// bit. The lengths are fixed by the order of the symbols: none for one
// symbol, 1 and 1 for two, 1, 2 and 2 for three, and 2, 2, 2 and 2, or
// with tree-select 1, 2, 3 and 3, for four.
func (p *prefixCode) readSimple(r *bitReader, size int) {
	n := int(r.u(2)) + 1
	width := uint(bits.Len(uint(size - 1)))
	var symbols [4]uint16
	for i := range n {
		s := r.u(width)
		if r.err != nil {
			return
		}
		if s >= uint32(size) {
			r.invalid("prefix code symbol %d of an alphabet of %d", s, size)
			return
		}
		if slices.Contains(symbols[:i], uint16(s)) {
			r.invalid("prefix code symbol %d given twice", s)
			return
		}
		symbols[i] = uint16(s)
	}
	var lengths []uint8
	switch n {
	case 1:
		p.single(symbols[0])
		return
	case 2:
		lengths = []uint8{1, 1}
	case 3:
		lengths = []uint8{1, 2, 2}
	case 4:
		lengths = []uint8{2, 2, 2, 2}
		if r.bool() {
			lengths = []uint8{1, 2, 3, 3}
		}
	}
	if r.err != nil {
		return
	}
	// Codes of one length are assigned in the order of their symbols
	// (Section 3.4), which build takes sorted.
	syms := symbols[:n]
	order := []int{0, 1, 2, 3}[:n]
	slices.SortFunc(order, func(a, b int) int { return int(syms[a]) - int(syms[b]) })
	var ss [4]uint16
	var ls [4]uint8
	for i, j := range order {
		ss[i], ls[i] = syms[j], lengths[j]
	}
	p.build(ss[:n], ls[:n])
}

// codeLengthOrder is the order in which the code lengths of the code
// length code are given, RFC 7932, Section 3.5.
var codeLengthOrder = [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// readCodeLengthCodeLength reads a code length of the code length code,
// which RFC 7932, Section 3.5, codes with a fixed prefix code: in the
// order the bits are read, 0 0 for 0, 1 0 for 4, 0 1 for 3, 1 1 0 for 2,
// 1 1 1 0 for 1 and 1 1 1 1 for 5.
func readCodeLengthCodeLength(r *bitReader) uint8 {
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

// readComplex reads a complex prefix code, RFC 7932, Section 3.5, whose
// first hskip code lengths of the code length code are zero, into
// lengths, one for each symbol of the alphabet.
func (p *prefixCode) readComplex(r *bitReader, hskip uint32, lengths []uint8) {
	// The code length code: lengths of 0 to 5 bits for the 18 code
	// length symbols, in codeLengthOrder, until the sum of 32 >> length
	// reaches 32, which it must reach exactly unless one length only is
	// non-zero, a code of a single symbol of no bits.
	var clSyms [18]uint16
	var clLens [18]uint8
	var clLengths [18]uint8
	space, nonZero := 32, 0
	for i := hskip; i < 18 && space > 0; i++ {
		l := readCodeLengthCodeLength(r)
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
		r.invalid("code length code that does not fill its code space")
		return
	}
	var cl prefixCode
	n := 0
	for s, l := range clLengths {
		if l != 0 {
			clSyms[n], clLens[n] = uint16(s), l
			n++
		}
	}
	if n == 1 {
		cl.single(clSyms[0])
	} else {
		cl.build(clSyms[:n], clLens[:n])
	}

	// The code lengths: 0 to 15 are lengths, 16 repeats the previous
	// non-zero length, 8 before any, 3 to 6 times by 2 more bits, and 17
	// repeats 0 3 to 10 times by 3 more bits. A 16 after a 16, or a 17
	// after a 17, changes the count of the one before to
	// 4 × (count - 2) + 3..6, or 8 × (count - 2) + 3..10, adding the
	// difference. They end when the sum of 32768 >> length reaches 32768,
	// which it must exactly, and may not run past the alphabet.
	const full = 1 << maxCodeLength
	clear(lengths)
	space = full
	prev := uint8(8)
	repeat, repeatCode := 0, uint32(0)
	nonZero = 0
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
				nonZero++
			}
			continue
		}
		extra := uint(sym - 14) // 2 bits for 16, 3 for 17
		if repeatCode != sym {
			repeat, repeatCode = 0, sym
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
		if sym == 17 {
			i += delta
			continue
		}
		for range delta {
			lengths[i] = prev
			i++
		}
		space -= delta << (maxCodeLength - prev)
		nonZero += delta
	}
	if r.err != nil {
		return
	}
	if space != 0 {
		r.invalid("prefix code that does not fill its code space")
		return
	}
	syms := make([]uint16, 0, nonZero)
	lens := make([]uint8, 0, nonZero)
	for s, l := range lengths {
		if l != 0 {
			syms = append(syms, uint16(s))
			lens = append(lens, l)
		}
	}
	p.build(syms, lens)
}

// single makes the code of one symbol, which takes no bits.
func (p *prefixCode) single(s uint16) {
	*p = prefixCode{root: []prefixEntry{{symbol: s}}}
}

// build makes the canonical code, RFC 7932, Section 3.2, of the symbols
// syms, in increasing order, with the lengths lens, of 1 to 15, which the
// readers check to fill the code space exactly.
func (p *prefixCode) build(syms []uint16, lens []uint8) {
	*p = prefixCode{}
	maxLength := uint8(0)
	for _, l := range lens {
		p.count[l]++
		maxLength = max(maxLength, l)
	}
	p.bits = uint(min(maxLength, rootBits))
	p.root = make([]prefixEntry, 1<<p.bits)

	// next is the next code of each length, Section 3.2, step 2. A code
	// no longer than bits fills each root entry whose low bits are its
	// bits in the order they are read, the most significant first; the
	// longer codes are kept in order of their codes, from the position of
	// the first of their length.
	var next, at [maxCodeLength + 1]uint32
	code, long := uint32(0), uint32(0)
	for l := 1; l <= maxCodeLength; l++ {
		code = (code + uint32(p.count[l-1])) << 1
		next[l] = code
		if uint(l) > p.bits {
			at[l] = long
			long += uint32(p.count[l])
		}
	}
	p.long = make([]uint16, long)
	for i, s := range syms {
		l := lens[i]
		if uint(l) > p.bits {
			p.long[at[l]] = s
			at[l]++
			continue
		}
		rev := bits.Reverse32(next[l]) >> (32 - l)
		next[l]++
		for j := rev; j < uint32(len(p.root)); j += 1 << l {
			p.root[j] = prefixEntry{symbol: s, length: l}
		}
	}
	for l := range p.bits + 1 {
		p.short += int(p.count[l])
	}
}

// decode reads the next symbol of the code. After an error, when the
// code may not have been built, it reads nothing and returns 0.
func (p *prefixCode) decode(r *bitReader) uint32 {
	if r.err != nil {
		return 0
	}
	if p.bits == 0 {
		return uint32(p.root[0].symbol)
	}
	e := p.root[r.peek(p.bits)]
	if e.length != 0 {
		r.skip(uint(e.length))
		return uint32(e.symbol)
	}
	// A code longer than bits, decoded a bit at a time as the canonical
	// code it is: first is the first code of length l, and index the
	// number of codes shorter than l, of which the first short are in
	// the root table and not in long.
	code, first, index := 0, 0, 0
	for l := 1; l <= maxCodeLength; l++ {
		code |= int(r.u(1))
		count := int(p.count[l])
		if code < first+count {
			if i := index + code - first - p.short; i >= 0 && i < len(p.long) {
				return uint32(p.long[i])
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
