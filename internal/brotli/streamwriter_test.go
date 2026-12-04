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

import "math/bits"

// streamWriter writes Brotli streams for testing the decoder, packing
// bits as RFC 7932, Section 1.5.1, does: integers from their least
// significant bit, prefix codes from their most significant bit.
type streamWriter struct {
	buf   []byte
	nbits uint // bits used in the last byte of buf, 0 meaning 8
}

// bits writes v as an integer of n bits.
func (w *streamWriter) bits(v uint64, n uint) {
	for i := range n {
		if w.nbits == 0 {
			w.buf = append(w.buf, 0)
		}
		w.buf[len(w.buf)-1] |= byte(v>>i&1) << w.nbits
		w.nbits = (w.nbits + 1) & 7
	}
}

// bool writes one bit.
func (w *streamWriter) bool(b bool) {
	v := uint64(0)
	if b {
		v = 1
	}
	w.bits(v, 1)
}

// align writes zero bits up to the next byte boundary.
func (w *streamWriter) align() { w.nbits = 0 }

// raw writes whole bytes after aligning.
func (w *streamWriter) raw(b []byte) {
	w.align()
	w.buf = append(w.buf, b...)
}

// bytes returns what has been written.
func (w *streamWriter) bytes() []byte { return w.buf }

// testCode is a canonical prefix code, RFC 7932, Section 3.2, of the
// given lengths; a code with one symbol of length 0 takes no bits.
type testCode struct {
	lengths []uint8
	codes   []uint32
}

// canonical returns the canonical code of lengths.
func canonical(lengths []uint8) testCode {
	c := testCode{lengths: lengths, codes: make([]uint32, len(lengths))}
	var count [16]uint32
	for _, l := range lengths {
		count[l]++
	}
	count[0] = 0
	var next [16]uint32
	code := uint32(0)
	for l := 1; l < 16; l++ {
		code = (code + count[l-1]) << 1
		next[l] = code
	}
	for s, l := range lengths {
		if l != 0 {
			c.codes[s] = next[l]
			next[l]++
		}
	}
	return c
}

// single returns the code of the one symbol s of an alphabet of size
// symbols, which takes no bits.
func single(size, s int) testCode {
	return testCode{lengths: make([]uint8, size), codes: make([]uint32, size)}
}

// symbol writes the code of s, its most significant bit first.
func (w *streamWriter) symbol(c testCode, s int) {
	l := uint(c.lengths[s])
	w.bits(uint64(bits.Reverse32(c.codes[s])>>(32-l)), l)
}

// fullLengths returns the lengths of a complete code of size symbols, 2
// or more, of two lengths k - 1 and k.
func fullLengths(size int) []uint8 {
	k := uint8(bits.Len(uint(size - 1)))
	a := 1<<k - size // symbols of length k - 1
	lengths := make([]uint8, size)
	for i := range lengths {
		lengths[i] = k
		if i < a {
			lengths[i] = k - 1
		}
	}
	return lengths
}

// simpleCode writes a simple prefix code, RFC 7932, Section 3.4, of the
// symbols syms of an alphabet of size symbols, and returns it.
func (w *streamWriter) simpleCode(size int, syms []int, treeSelect bool) testCode {
	w.bits(1, 2)
	w.bits(uint64(len(syms)-1), 2)
	width := uint(bits.Len(uint(size - 1)))
	for _, s := range syms {
		w.bits(uint64(s), width)
	}
	lengths := make([]uint8, size)
	switch len(syms) {
	case 1:
		return single(size, syms[0])
	case 2:
		lengths[syms[0]], lengths[syms[1]] = 1, 1
	case 3:
		lengths[syms[0]], lengths[syms[1]], lengths[syms[2]] = 1, 2, 2
	case 4:
		w.bool(treeSelect)
		ls := []uint8{2, 2, 2, 2}
		if treeSelect {
			ls = []uint8{1, 2, 3, 3}
		}
		for i, s := range syms {
			lengths[s] = ls[i]
		}
	}
	return canonical(lengths)
}

// clSym is a symbol of the code length alphabet, RFC 7932, Section 3.5,
// with the value of its extra bits for 16 and 17.
type clSym struct {
	sym   int
	extra uint64
}

// codeLengthCodeLengths are the lengths of the code length code that
// complexCode writes: 4 for the lengths 0 to 13 and 5 for 14, 15 and the
// repetition codes 16 and 17, a complete code.
var codeLengthCodeLengths = func() []uint8 {
	l := make([]uint8, 18)
	for i := range l {
		l[i] = 4
		if i >= 14 {
			l[i] = 5
		}
	}
	return l
}()

// codeLengthCodeLengthBits are the bits of the fixed code of the lengths
// of the code length code, RFC 7932, Section 3.5, as integers of the
// given width whose low bit is read first.
var codeLengthCodeLengthBits = [6]struct {
	v uint64
	n uint
}{{0b00, 2}, {0b0111, 4}, {0b011, 3}, {0b10, 2}, {0b01, 2}, {0b1111, 4}}

// complexCodeSeq writes a complex prefix code, RFC 7932, Section 3.5,
// with HSKIP 0, the code length code of clLengths, and the code length
// symbols seq.
func (w *streamWriter) complexCodeSeq(clLengths []uint8, seq []clSym) {
	w.bits(0, 2)
	space, nonZero := 32, 0
	for _, s := range codeLengthOrder {
		if space <= 0 {
			break
		}
		l := clLengths[s]
		w.bits(codeLengthCodeLengthBits[l].v, codeLengthCodeLengthBits[l].n)
		if l != 0 {
			space -= 32 >> l
			nonZero++
		}
	}
	cl := canonical(clLengths)
	if nonZero == 1 {
		cl = single(18, 0)
	}
	for _, s := range seq {
		w.symbol(cl, s.sym)
		switch s.sym {
		case 16:
			w.bits(s.extra, 2)
		case 17:
			w.bits(s.extra, 3)
		}
	}
}

// complexCode writes lengths as a complex prefix code, with runs of zeros
// and of a repeated length coded by 17 and 16 when rle is set, and
// returns the code.
func (w *streamWriter) complexCode(lengths []uint8, rle bool) testCode {
	last := len(lengths) - 1
	for last >= 0 && lengths[last] == 0 {
		last--
	}
	var seq []clSym
	for i := 0; i <= last; {
		l := lengths[i]
		run := 1
		for i+run <= last && lengths[i+run] == l {
			run++
		}
		i += run
		for run > 0 {
			switch {
			case rle && l == 0 && run >= 3:
				c := min(run, 10)
				seq = append(seq, clSym{17, uint64(c - 3)})
				run -= c
			case rle && l != 0 && run >= 4:
				// The length itself, then 16 for the rest, so that
				// the previous length is l.
				seq = append(seq, clSym{sym: int(l)})
				c := min(run-1, 6)
				seq = append(seq, clSym{16, uint64(c - 3)})
				run -= 1 + c
			default:
				seq = append(seq, clSym{sym: int(l)})
				run--
				continue
			}
			if run > 0 {
				// A literal length keeps the next repetition code
				// from extending this one.
				seq = append(seq, clSym{sym: int(l)})
				run--
			}
		}
	}
	w.complexCodeSeq(codeLengthCodeLengths, seq)
	return canonical(lengths)
}

// fullCode writes a complete complex code of every symbol of an alphabet
// of size symbols, and returns it.
func (w *streamWriter) fullCode(size int) testCode {
	return w.complexCode(fullLengths(size), true)
}

// windowBits writes WBITS, RFC 7932, Section 9.1.
func (w *streamWriter) windowBits(wbits int) {
	switch {
	case wbits == 16:
		w.bits(0, 1)
	case wbits >= 18:
		w.bits(1, 1)
		w.bits(uint64(wbits-17), 3)
	case wbits == 17:
		w.bits(1, 1)
		w.bits(0, 6)
	default:
		w.bits(1, 1)
		w.bits(0, 3)
		w.bits(uint64(wbits-8), 3)
	}
}

// count writes NBLTYPES or NTREES, RFC 7932, Section 9.2.
func (w *streamWriter) count(n int) {
	if n == 1 {
		w.bits(0, 1)
		return
	}
	w.bits(1, 1)
	if n == 2 {
		w.bits(0, 3)
		return
	}
	k := uint(bits.Len(uint(n-1))) - 1
	w.bits(uint64(k), 3)
	w.bits(uint64(n-1-1<<k), k)
}

// header writes ISLAST and, for a meta-block that is not empty and last,
// MNIBBLES and MLEN - 1 in the fewest nibbles, and ISUNCOMPRESSED when
// the meta-block is not the last, RFC 7932, Section 9.2.
func (w *streamWriter) header(last bool, mlen int, uncompressed bool) {
	w.bool(last)
	if last {
		w.bool(false) // ISLASTEMPTY
	}
	nibbles := max(4, (bits.Len(uint(mlen-1))+3)/4)
	w.bits(uint64(nibbles-4), 2)
	w.bits(uint64(mlen-1), uint(4*nibbles))
	if !last {
		w.bool(uncompressed)
	}
}

// lastEmpty writes an empty last meta-block.
func (w *streamWriter) lastEmpty() {
	w.bool(true)
	w.bool(true)
}

// lengthCodeOf returns the code of table that codes v, and its extra
// bits.
func lengthCodeOf(table []lengthCode, v int) (code int, extra uint64, n uint) {
	for i := len(table) - 1; i >= 0; i-- {
		if int(table[i].base) <= v {
			return i, uint64(v - int(table[i].base)), uint(table[i].extra)
		}
	}
	panic("length below the table")
}

// blockCount writes a block count with the block count code c.
func (w *streamWriter) blockCount(c testCode, count int) {
	code, extra, n := lengthCodeOf(blockCountCodes[:], count)
	w.symbol(c, code)
	w.bits(extra, n)
}

// insertAndCopyCode returns the insert-and-copy length code of the
// insert length code ic and the copy length code cc, with the implicit
// distance 0 when implicit is set.
func insertAndCopyCode(ic, cc int, implicit bool) int {
	for cell, c := range insertAndCopyCells {
		if (cell < 2) != implicit {
			continue
		}
		if ic >= int(c[0]) && ic < int(c[0])+8 && cc >= int(c[1]) && cc < int(c[1])+8 {
			return cell<<6 | (ic-int(c[0]))<<3 | (cc - int(c[1]))
		}
	}
	panic("no insert-and-copy length code")
}

// insertAndCopy writes the insert-and-copy length of a command with the
// code c, and its extra bits.
func (w *streamWriter) insertAndCopy(c testCode, insert, copy int, implicit bool) {
	ic, ie, in := lengthCodeOf(insertLengthCodes[:], insert)
	cc, ce, cn := lengthCodeOf(copyLengthCodes[:], copy)
	w.symbol(c, insertAndCopyCode(ic, cc, implicit))
	w.bits(ie, in)
	w.bits(ce, cn)
}

// literals writes each byte of s with the code c.
func (w *streamWriter) literals(c testCode, s string) {
	for i := range len(s) {
		w.symbol(c, int(s[i]))
	}
}

// distanceCodeOf returns the distance code of a distance of more than
// NDIRECT with NPOSTFIX and NDIRECT, and its extra bits, RFC 7932,
// Section 4.
func distanceCodeOf(distance, npostfix, ndirect int) (code int, extra uint64, n uint) {
	d := distance - ndirect - 1 + 4<<npostfix
	// d = ((2 + hcode&1) << ndistbits + dextra) << npostfix + lcode,
	// with hcode >> 1 = ndistbits - 1.
	lcode := d & (1<<npostfix - 1)
	d >>= npostfix
	ndistbits := uint(bits.Len(uint(d))) - 2
	prefix := d >> ndistbits & 1
	hcode := int(ndistbits-1)<<1 | prefix
	return 16 + ndirect + hcode<<npostfix + lcode, uint64(d & (1<<ndistbits - 1)), ndistbits
}
