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

// bitWriter packs values least significant bit first, the order in which
// ReadBits consumes them, RFC 9649, Section 3.3. Bits are gathered in a
// 64-bit accumulator and moved to b a byte at a time.
type bitWriter struct {
	b     []byte
	acc   uint64
	nbits uint // Bits held in acc, fewer than 8 between calls.
}

// writeBits writes the n least significant bits of v, n at most 32.
func (w *bitWriter) writeBits(v uint32, n uint) {
	w.acc |= uint64(v) & (1<<n - 1) << w.nbits
	w.nbits += n
	for w.nbits >= 8 {
		w.b = append(w.b, byte(w.acc))
		w.acc >>= 8
		w.nbits -= 8
	}
}

// append writes the bits written to v so far.
func (w *bitWriter) append(v *bitWriter) {
	if w.nbits == 0 {
		w.b = append(w.b, v.b...)
	} else {
		for _, b := range v.b {
			w.writeBits(uint32(b), 8)
		}
	}
	w.writeBits(uint32(v.acc), v.nbits)
}

// bitLen returns the number of bits written so far.
func (w *bitWriter) bitLen() int { return 8*len(w.b) + int(w.nbits) }

// bytes returns what has been written, with the last byte padded with zero
// bits. Nothing may be written after it.
func (w *bitWriter) bytes() []byte {
	if w.nbits > 0 {
		w.b = append(w.b, byte(w.acc))
		w.acc = 0
		w.nbits = 0
	}
	return w.b
}
