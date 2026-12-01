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
	"fmt"
	"io"
	"math"
)

// bitReader reads the fields that headers are built from, as Sneyers et
// al. 2025, Section 3.1, defines them: u(n) is n bits in little-endian
// order, the first bit of the stream being the least significant bit of
// its first byte. libjxl's BitReader in lib/jxl/dec_bit_reader.h reads
// the same order.
//
// It never reads past data. A read that would returns zero and records
// io.ErrUnexpectedEOF, and every later read returns zero, so that a
// header parser can read a whole bundle and check err once. The first
// error recorded is the one returned: a FormatError found after the data
// ran out is a consequence of the zeros, and is not reported.
type bitReader struct {
	data []byte
	pos  uint64 // in bits from the start of data
	err  error
}

func newBitReader(data []byte) *bitReader { return &bitReader{data: data} }

// fail records err unless an error is already recorded.
func (r *bitReader) fail(err error) {
	if r.err == nil {
		r.err = err
	}
}

// invalid records a FormatError.
func (r *bitReader) invalid(format string, args ...any) {
	r.fail(FormatError(fmt.Sprintf(format, args...)))
}

// remaining returns the number of bits left in data.
func (r *bitReader) remaining() uint64 { return uint64(len(r.data))*8 - r.pos }

// u reads u(n), for n of at most 32.
func (r *bitReader) u(n uint) uint32 {
	if r.err != nil {
		return 0
	}
	if uint64(n) > r.remaining() {
		r.pos = uint64(len(r.data)) * 8
		r.fail(io.ErrUnexpectedEOF)
		return 0
	}
	var v uint64
	for got := uint(0); got < n; {
		off := uint(r.pos & 7)
		take := min(8-off, n-got)
		b := uint64(r.data[r.pos>>3]>>off) & (1<<take - 1)
		v |= b << got
		got += take
		r.pos += uint64(take)
	}
	return uint32(v)
}

// peek returns the next n bits, for n of at most 32, as u(n) would read
// them, without reading them: the bits past the end of data are zeros,
// and no error is recorded. A prefix code is decoded from the bits it
// peeks, and then skips as many as its code takes.
func (r *bitReader) peek(n uint) uint32 {
	if r.err != nil {
		return 0
	}
	var v uint64
	pos, end := r.pos, uint64(len(r.data))*8
	for got := uint(0); got < n && pos < end; {
		off := uint(pos & 7)
		take := min(8-off, n-got)
		v |= uint64(r.data[pos>>3]>>off) & (1<<take - 1) << got
		got += take
		pos += uint64(take)
	}
	return uint32(v)
}

// bool reads Bool(), a synonym for u(1).
func (r *bitReader) bool() bool { return r.u(1) == 1 }

// skip advances n bits, or records io.ErrUnexpectedEOF when fewer are
// left.
func (r *bitReader) skip(n uint64) {
	if r.err != nil {
		return
	}
	if n > r.remaining() {
		r.pos = uint64(len(r.data)) * 8
		r.fail(io.ErrUnexpectedEOF)
		return
	}
	r.pos += n
}

// zeroPadToByte reads the bits up to the next byte boundary, which must
// be zero. libjxl's BitReader::JumpToByteBoundary in
// lib/jxl/dec_bit_reader.h rejects padding that is not.
func (r *bitReader) zeroPadToByte() {
	if n := uint((8 - r.pos&7) & 7); n != 0 && r.u(n) != 0 {
		r.invalid("non-zero padding bits")
	}
}

// dist is one of the four distributions of a U32 field: a constant when
// bits is 0, otherwise offset + u(bits). These are the U32Distr of
// libjxl's lib/jxl/field_encodings.h, made with its Val, Bits and
// BitsOffset.
type dist struct {
	bits   uint8
	offset uint32
}

func val(v uint32) dist                   { return dist{offset: v} }
func bitsOffset(n uint8, off uint32) dist { return dist{bits: n, offset: off} }

// u32 reads U32(d0, d1, d2, d3): a selector k = u(2) and then the value
// of dk (Sneyers et al. 2025, Section 3.1; libjxl's U32Coder::Read in
// lib/jxl/fields.cc). No distribution used by the headers can overflow.
func (r *bitReader) u32(d [4]dist) uint32 {
	k := r.u(2)
	if d[k].bits == 0 {
		return d[k].offset
	}
	return d[k].offset + r.u(uint(d[k].bits))
}

// enumDist is the U32 that Enum() stands for: U32(0, 1, 2 + u(4),
// 18 + u(6)) (Sneyers et al. 2025, Section 3.1; libjxl's Visitor::Enum in
// lib/jxl/fields.h).
var enumDist = [4]dist{val(0), val(1), bitsOffset(4, 2), bitsOffset(6, 18)}

// enum reads Enum() and checks that its value is in valid, a set of
// values with bit v set for value v, as libjxl's EnumValid in
// lib/jxl/field_encodings.h checks it against EnumBits.
func (r *bitReader) enum(name string, valid uint64) uint32 {
	v := r.u32(enumDist)
	if r.err == nil && (v >= 64 || valid&(1<<v) == 0) {
		r.invalid("%s %d is not defined", name, v)
	}
	return v
}

// u64 reads U64(): U32(0, 1 + u(4), 17 + u(8), longU64()), where the
// long form is a group of 12 bits and then groups of 8 bits, each after
// a continuation bit, up to a last group of 4 bits that makes 64 (Sneyers
// et al. 2025, Section 3.1; libjxl's U64Coder::Read in lib/jxl/fields.cc).
func (r *bitReader) u64() uint64 {
	switch r.u(2) {
	case 0:
		return 0
	case 1:
		return 1 + uint64(r.u(4))
	case 2:
		return 17 + uint64(r.u(8))
	}
	v := uint64(r.u(12))
	for shift := uint(12); r.bool(); shift += 8 {
		if shift == 60 {
			v |= uint64(r.u(4)) << shift
			break
		}
		v |= uint64(r.u(8)) << shift
	}
	return v
}

// f16 reads F16(), 16 bits that are an IEEE 754 binary16 (Sneyers et al.
// 2025, Section 3.1), and returns it as a float32, which holds every
// binary16 exactly. Infinities and NaNs are invalid, as libjxl's
// F16Coder::Read in lib/jxl/fields.cc rejects them.
func (r *bitReader) f16() float32 {
	h := r.u(16)
	sign := h >> 15 << 31
	exp := h >> 10 & 0x1f
	mant := h & 0x3ff
	switch exp {
	case 0x1f:
		r.invalid("F16 infinity or NaN")
		return 0
	case 0:
		// Zero or subnormal: mant × 2^-24.
		f := float32(mant) / (1 << 24)
		if sign != 0 {
			f = -f
		}
		return f
	}
	return math.Float32frombits(sign | (exp+127-15)<<23 | mant<<13)
}
