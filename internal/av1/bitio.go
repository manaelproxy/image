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

package av1

import "io"

// bitReader reads the descriptors of the AV1 specification, Section
// 4.10, that appear directly in the bitstream, most significant bit
// first (Section 8.1).
//
// Reading past the end of data sets overrun and reads zeros, so that a
// syntax structure can be parsed to its end without a check after every
// element; the caller checks overrun once it is done. Every loop that
// reads until a bit is set also stops on overrun, so that a truncated
// stream cannot make the parser loop.
type bitReader struct {
	data    []byte
	pos     int // In bits from the start of data.
	overrun bool
}

// f reads f(n), an unsigned n-bit number, for 0 <= n <= 32.
func (r *bitReader) f(n int) uint32 {
	var x uint64
	for n > 0 {
		i := r.pos >> 3
		if i >= len(r.data) {
			r.overrun = true
			r.pos += n
			return uint32(x << n)
		}
		avail := 8 - r.pos&7
		take := min(avail, n)
		x = x<<take | uint64(r.data[i]>>(avail-take))&(1<<take-1)
		n -= take
		r.pos += take
	}
	return uint32(x)
}

// flag reads f(1) as a boolean.
func (r *bitReader) flag() bool { return r.f(1) != 0 }

// uvlc reads uvlc() of Section 4.10.3.
func (r *bitReader) uvlc() uint32 {
	leadingZeros := 0
	for !r.flag() {
		if r.overrun {
			return 0
		}
		leadingZeros++
	}
	if leadingZeros >= 32 {
		return 1<<32 - 1
	}
	return r.f(leadingZeros) + (1<<leadingZeros - 1)
}

// su reads su(n) of Section 4.10.6, for 1 <= n <= 32.
func (r *bitReader) su(n int) int32 {
	v := int64(r.f(n))
	if signMask := int64(1) << (n - 1); v&signMask != 0 {
		v -= 2 * signMask
	}
	return int32(v)
}

// ns reads ns(n) of Section 4.10.7, for n >= 1.
func (r *bitReader) ns(n uint32) uint32 {
	w := floorLog2(n) + 1
	m := uint32(1)<<w - n
	v := r.f(w - 1)
	if v < m {
		return v
	}
	return v<<1 - m + r.f(1)
}

// le reads le(n) of Section 4.10.4, for 1 <= n <= 4.
func (r *bitReader) le(n int) uint32 {
	var t uint32
	for i := range n {
		t |= r.f(8) << (8 * i)
	}
	return t
}

// byteAlignment reads byte_alignment() of Section 5.3.5 and reports
// whether every zero_bit is zero.
func (r *bitReader) byteAlignment() bool {
	ok := true
	for r.pos&7 != 0 {
		if r.flag() {
			ok = false
		}
	}
	return ok
}

// trailingBits checks trailing_bits( nbBits ) of Section 5.3.4 from the
// current position to the end of data: a one bit, then zero bits. It
// reports false if no bit is left for trailing_one_bit, as Section
// 6.2.4 requires one.
func (r *bitReader) trailingBits() bool {
	nbBits := len(r.data)*8 - r.pos
	if r.overrun || nbBits <= 0 || !r.flag() {
		return false
	}
	nbBits--
	// The rest must be zero; check whole bytes at once once aligned.
	for nbBits > 0 && r.pos&7 != 0 {
		if r.flag() {
			return false
		}
		nbBits--
	}
	for _, b := range r.data[r.pos>>3:] {
		if b != 0 {
			return false
		}
	}
	r.pos = len(r.data) * 8
	return true
}

// bitWriter writes what bitReader reads, most significant bit first.
type bitWriter struct {
	buf   []byte
	nbits int // Bits written, including those in the last byte of buf.
}

// f writes the low n bits of x as f(n), for 0 <= n <= 32.
func (w *bitWriter) f(n int, x uint32) {
	for i := n - 1; i >= 0; i-- {
		if w.nbits&7 == 0 {
			w.buf = append(w.buf, 0)
		}
		if x>>i&1 != 0 {
			w.buf[len(w.buf)-1] |= 0x80 >> (w.nbits & 7)
		}
		w.nbits++
	}
}

func (w *bitWriter) flag(b bool) {
	if b {
		w.f(1, 1)
	} else {
		w.f(1, 0)
	}
}

// uvlc writes x as uvlc() with the fewest leading zeros. 1<<32 - 1 is
// written as 32 leading zeros, from which uvlc() returns it.
func (w *bitWriter) uvlc(x uint32) {
	if x == 1<<32-1 {
		w.f(32, 0)
		w.f(1, 1)
		return
	}
	v := x + 1
	leadingZeros := floorLog2(v)
	w.f(leadingZeros, 0)
	w.f(1, 1)
	w.f(leadingZeros, v-1<<leadingZeros)
}

// su writes x as su(n).
func (w *bitWriter) su(n int, x int32) { w.f(n, uint32(x)&(1<<n-1)) }

// ns writes v as ns(n), for v < n.
func (w *bitWriter) ns(n, v uint32) {
	wb := floorLog2(n) + 1
	m := uint32(1)<<wb - n
	if v < m {
		w.f(wb-1, v)
		return
	}
	v += m
	w.f(wb-1, v>>1)
	w.f(1, v&1)
}

// le writes x as le(n).
func (w *bitWriter) le(n int, x uint32) {
	for i := range n {
		w.f(8, x>>(8*i))
	}
}

// byteAlignment writes the zero bits of byte_alignment().
func (w *bitWriter) byteAlignment() { w.nbits = len(w.buf) * 8 }

// trailingBits writes trailing_bits() that end the payload on a byte
// boundary, without padding bytes.
func (w *bitWriter) trailingBits() {
	w.f(1, 1)
	w.byteAlignment()
}

// readLEB128 reads leb128() of Section 4.10.5 from the start of data and
// returns the value and the number of bytes it takes. A value larger
// than 1<<32 - 1, or a last byte that is not the eighth with its most
// significant bit set, is malformed; data that ends first is truncated.
func readLEB128(data []byte) (value uint64, n int, err error) {
	for i := range 8 {
		if i >= len(data) {
			return 0, 0, io.ErrUnexpectedEOF
		}
		b := data[i]
		value |= uint64(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			if value > 1<<32-1 {
				return 0, 0, FormatError("leb128 value larger than 2^32 - 1")
			}
			return value, i + 1, nil
		}
	}
	return 0, 0, FormatError("leb128 longer than 8 bytes")
}

// appendLEB128 appends x in the fewest bytes leb128() can take.
func appendLEB128(dst []byte, x uint32) []byte {
	for x >= 0x80 {
		dst = append(dst, byte(x)|0x80)
		x >>= 7
	}
	return append(dst, byte(x))
}
