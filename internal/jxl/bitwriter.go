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

// bitWriter writes fields as the bitReader reads them: u(n) is n bits,
// least significant first, from the first bit of the first byte
// (Sneyers et al. 2025, Section 3.1; libjxl's BitWriter in
// lib/jxl/enc_bit_writer.h writes the same order). The writers that use
// it check their arguments, so a value that does not fit its field is a
// mistake in this package, and panics.
type bitWriter struct {
	b []byte
	n uint64 // bits written
	// countOnly counts the bits written without keeping them, for a
	// writer that only measures what it would write.
	countOnly bool
}

// u writes v in n bits, n at most 64.
func (w *bitWriter) u(n uint, v uint64) {
	if n < 64 && v>>n != 0 {
		panic("jxl: value too large for its bits")
	}
	if w.countOnly {
		w.n += uint64(n)
		return
	}
	for n > 0 {
		at := uint(w.n % 8)
		if at == 0 {
			w.b = append(w.b, 0)
		}
		k := min(8-at, n)
		w.b[len(w.b)-1] |= byte(v&(1<<k-1)) << at
		v >>= k
		n -= k
		w.n += uint64(k)
	}
}

func (w *bitWriter) bool(b bool) {
	if b {
		w.u(1, 1)
	} else {
		w.u(1, 0)
	}
}

// u32 writes v with the first distribution of d that can code it.
func (w *bitWriter) u32(d [4]dist, v uint32) {
	for k, x := range d {
		if x.bits == 0 {
			if v == x.offset {
				w.u(2, uint64(k))
				return
			}
			continue
		}
		if v >= x.offset && uint64(v-x.offset) < 1<<x.bits {
			w.u(2, uint64(k))
			w.u(uint(x.bits), uint64(v-x.offset))
			return
		}
	}
	panic("jxl: no distribution codes the value")
}

// u64 writes v in the shortest form of U64().
func (w *bitWriter) u64(v uint64) {
	switch {
	case v == 0:
		w.u(2, 0)
	case v <= 16:
		w.u(2, 1)
		w.u(4, v-1)
	case v <= 272:
		w.u(2, 2)
		w.u(8, v-17)
	default:
		w.u(2, 3)
		w.u(12, v&0xfff)
		v >>= 12
		for shift := 12; ; shift += 8 {
			if v == 0 {
				w.bool(false)
				return
			}
			w.bool(true)
			if shift == 60 {
				w.u(4, v)
				return
			}
			w.u(8, v&0xff)
			v >>= 8
		}
	}
}

// u8 writes v, at most 255, as U8() codes it.
func (w *bitWriter) u8(v uint32) {
	if v == 0 {
		w.bool(false)
		return
	}
	n := uint(bits.Len32(v) - 1)
	w.bool(true)
	w.u(3, uint64(n))
	w.u(n, uint64(v-1<<n))
}

// u16 writes v, below 2^16, as the 16-bit counterpart of U8().
func (w *bitWriter) u16(v uint32) {
	if v == 0 {
		w.bool(false)
		return
	}
	n := uint(bits.Len32(v) - 1)
	w.bool(true)
	w.u(4, uint64(n))
	w.u(n, uint64(v-1<<n))
}

// pad writes zero bits up to a byte boundary.
func (w *bitWriter) pad() {
	if r := w.n % 8; r != 0 {
		w.u(uint(8-r), 0)
	}
}

// append writes what src wrote.
func (w *bitWriter) append(src *bitWriter) { w.appendBits(src.b, src.n) }

// appendBits writes the first n bits of b, in the order a bitReader reads
// them.
func (w *bitWriter) appendBits(b []byte, n uint64) {
	if w.countOnly {
		w.n += n
		return
	}
	if w.n%8 == 0 {
		w.b = append(w.b, b[:(n+7)/8]...)
		w.n += n
		if r := n % 8; r != 0 {
			w.b[len(w.b)-1] &= 1<<r - 1
		}
		return
	}
	for _, c := range b[:n/8] {
		w.u(8, uint64(c))
	}
	if r := uint(n % 8); r != 0 {
		w.u(r, uint64(b[n/8])&(1<<r-1))
	}
}
