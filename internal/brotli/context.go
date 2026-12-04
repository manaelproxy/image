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

// The context modes of literals, RFC 7932, Section 7.1, as the 2 bits of
// each literal block type give them.
const (
	modeLSB6 = iota
	modeMSB6
	modeUTF8
	modeSigned
)

// lut0, lut1 and lut2 are the tables Lut0, Lut1 and Lut2 of RFC 7932,
// Section 7.1, from which the UTF8 and Signed context modes compute the
// context ID of a literal.
var lut0 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 4, 4, 0, 0, 4, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	8, 12, 16, 12, 12, 20, 12, 16, 24, 28, 12, 12, 32, 12, 36, 12,
	44, 44, 44, 44, 44, 44, 44, 44, 44, 44, 32, 32, 24, 40, 28, 12,
	12, 48, 52, 52, 52, 48, 52, 52, 52, 48, 52, 52, 52, 52, 52, 48,
	52, 52, 52, 52, 52, 48, 52, 52, 52, 52, 52, 24, 12, 28, 12, 12,
	12, 56, 60, 60, 60, 56, 60, 60, 60, 56, 60, 60, 60, 60, 60, 56,
	60, 60, 60, 60, 60, 56, 60, 60, 60, 60, 60, 24, 12, 28, 12, 0,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1, 0, 1,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
	2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3, 2, 3,
}

var lut1 = [256]uint8{
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1, 1,
	1, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 1, 1, 1, 1, 1,
	1, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 1, 1, 1, 1, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
}

var lut2 = [256]uint8{
	0, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5, 5,
	6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 6, 7,
}

// literalContext returns the context ID of a literal, 0 to 63, in the
// context mode mode, from the last byte p1 and the byte before it, p2,
// RFC 7932, Section 7.1.
func literalContext(mode uint8, p1, p2 byte) uint8 {
	switch mode {
	case modeLSB6:
		return p1 & 0x3f
	case modeMSB6:
		return p1 >> 2
	case modeUTF8:
		return lut0[p1] | lut1[p2]
	}
	return lut2[p1]<<3 | lut2[p2]
}

// distanceContext returns the context ID of a distance, RFC 7932, Section
// 7.2: 0, 1 and 2 for copy lengths of 2, 3 and 4, and 3 for longer ones.
func distanceContext(copyLength int) int { return min(copyLength, 5) - 2 }

// readContextMap reads a context map of size entries, whose values are
// the indices of ntrees prefix codes, RFC 7932, Section 7.3, into m, of
// which it reuses the backing array when it is large enough. It is
// called only for ntrees of 2 or more; for one tree the map is all zeros.
//
// RLEMAX is 0, coded as one 0 bit, or 1 to 16, coded as a 1 bit and 4
// bits of RLEMAX - 1. The prefix code that follows, over NTREES + RLEMAX
// symbols, codes 0 as symbol 0, a run of (1 << k) + k extra bits zeros
// as symbol k of 1 to RLEMAX, and a value v of 1 or more as RLEMAX + v.
// A final bit tells whether the values are the indices of an inverse
// move-to-front transform.
func readContextMap(r *bitReader, size, ntrees int, m []uint8, lengths []uint8) []uint8 {
	if cap(m) < size {
		m = make([]uint8, size)
	}
	m = m[:size]
	rlemax := 0
	if r.bool() {
		rlemax = int(r.u(4)) + 1
	}
	var code prefixCode
	code.read(r, ntrees+rlemax, lengths)
	for i := 0; i < size; {
		if r.err != nil {
			return m
		}
		sym := int(code.decode(r))
		switch {
		case sym == 0:
			m[i] = 0
			i++
		case sym <= rlemax:
			run := 1<<sym + int(r.u(uint(sym)))
			if run > size-i {
				r.invalid("context map run past the end of the map")
				return m
			}
			clear(m[i : i+run])
			i += run
		default:
			m[i] = uint8(sym - rlemax)
			i++
		}
	}
	if r.bool() {
		inverseMoveToFront(m)
	}
	return m
}

// inverseMoveToFront replaces each value of v with the entry it indexes
// in a list of the values 0 to 255, which it then moves to the front of
// the list, RFC 7932, Section 7.3. The values stay below the number of
// prefix codes, as the indices are.
func inverseMoveToFront(v []uint8) {
	var mtf [256]uint8
	for i := range mtf {
		mtf[i] = uint8(i)
	}
	for i, index := range v {
		value := mtf[index]
		v[i] = value
		copy(mtf[1:int(index)+1], mtf[:index])
		mtf[0] = value
	}
}
