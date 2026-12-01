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
	"errors"
	"io"
	"math"
	"testing"
)

func TestBitReaderOrder(t *testing.T) {
	// Bits are read from the least significant bit of each byte, and a
	// field's first bit is its least significant.
	r := newBitReader([]byte{0b1011_0001, 0xff, 0x34, 0x12, 0x78, 0x56})
	for _, c := range []struct {
		n    uint
		want uint32
	}{
		{1, 1}, {3, 0}, {4, 0b1011}, {8, 0xff}, {32, 0x56781234},
	} {
		if got := r.u(c.n); got != c.want {
			t.Errorf("u(%d) = %#x, want %#x", c.n, got, c.want)
		}
	}
	if r.err != nil || r.remaining() != 0 {
		t.Errorf("err = %v, remaining = %d", r.err, r.remaining())
	}
}

func TestBitReaderEOF(t *testing.T) {
	r := newBitReader([]byte{0xff})
	r.u(5)
	if got := r.u(4); got != 0 || !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Fatalf("u(4) past the end = %d, err %v", got, r.err)
	}
	if r.remaining() != 0 {
		t.Errorf("remaining = %d after EOF", r.remaining())
	}
	// Later reads return zero and do not replace the error.
	r.invalid("later")
	if got := r.u(1); got != 0 || !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("after EOF: u(1) = %d, err %v", got, r.err)
	}

	r = newBitReader([]byte{1})
	r.skip(9)
	if !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("skip past the end: err %v", r.err)
	}
	r = newBitReader(nil)
	r.skip(0)
	if r.err != nil {
		t.Errorf("skip(0) of nothing: err %v", r.err)
	}
}

func TestBitReaderFirstErrorWins(t *testing.T) {
	r := newBitReader(nil)
	r.invalid("first")
	r.u(8)
	var fe FormatError
	if !errors.As(r.err, &fe) || fe != "first" {
		t.Errorf("err = %v, want the first FormatError", r.err)
	}
}

func TestU32(t *testing.T) {
	d := [4]dist{val(7), bitsOffset(2, 0), bitsOffset(3, 4), bitsOffset(32, 0)}
	for _, c := range []struct {
		name string
		in   []byte
		want uint32
	}{
		{"selector 0 is the constant", []byte{0b00}, 7},
		{"selector 1 reads 2 bits", []byte{0b1101}, 3},
		{"selector 2 adds the offset", []byte{0b10110}, 4 + 5},
		{"selector 3 reads 32 bits", []byte{0b11 | 0xfc, 0xff, 0xff, 0xff, 0b11}, math.MaxUint32},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBitReader(c.in)
			if got := r.u32(d); got != c.want || r.err != nil {
				t.Errorf("u32 = %d, err %v; want %d", got, r.err, c.want)
			}
		})
	}
}

func TestEnum(t *testing.T) {
	// Enum() is U32(0, 1, 2 + u(4), 18 + u(6)).
	for _, c := range []struct {
		name  string
		in    []byte
		want  uint32
		valid bool
	}{
		{"zero", []byte{0b00}, 0, true},
		{"one", []byte{0b01}, 1, true},
		{"2 + u(4)", []byte{0b10_1110}, 13, true},
		{"18 + u(6)", []byte{0b1111_1111}, 81, false},
		{"value not in the set", []byte{0b0001_10}, 3, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newBitReader(c.in)
			got := r.enum("test", 1<<0|1<<1|1<<13)
			if got != c.want {
				t.Errorf("enum = %d, want %d", got, c.want)
			}
			var fe FormatError
			if c.valid != (r.err == nil) || !c.valid && !errors.As(r.err, &fe) {
				t.Errorf("err = %v, valid %v", r.err, c.valid)
			}
		})
	}
}

func TestU64(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
		want uint64
	}{
		{"zero", []byte{0b00}, 0},
		{"1 + u(4)", []byte{0b1111_01}, 16},
		{"17 + u(8)", []byte{0b1111_1110, 0b11}, 272},
		// 12 bits, then a 0 continuation bit.
		{"12 bits", []byte{0b0101_0111, 0b0001_0101}, 0x555},
		// 12 bits of 0, a continuation bit, the group 1 and a stop bit.
		{"one more group", []byte{0b11, 0b1100_0000, 0}, 1 << 12},
		{"all 64 bits", nil, math.MaxUint64},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := c.in
			if in == nil {
				var w bitWriter
				w.u64(c.want)
				in = w.b
			}
			r := newBitReader(in)
			if got := r.u64(); got != c.want || r.err != nil {
				t.Errorf("u64 = %#x, err %v; want %#x", got, r.err, c.want)
			}
		})
	}
	// The longest form takes 2 + 12 + 6 × 9 + 5 = 73 bits.
	var w bitWriter
	w.u64(math.MaxUint64)
	if w.n != 73 {
		t.Errorf("longest U64 is %d bits, want 73", w.n)
	}
}

func TestF16(t *testing.T) {
	for _, c := range []struct {
		bits uint16
		want float32
	}{
		{0x0000, 0},
		{0x3c00, 1},
		{0xc000, -2},
		{0x3555, 0.333251953125},
		{0x7bff, 65504},
		{0x0001, 1.0 / (1 << 24)},
		{0x83ff, -1023.0 / (1 << 24)},
		{0x0400, 1.0 / (1 << 14)},
	} {
		r := newBitReader([]byte{byte(c.bits), byte(c.bits >> 8)})
		if got := r.f16(); got != c.want || r.err != nil {
			t.Errorf("f16(%#04x) = %g, err %v; want %g", c.bits, got, r.err, c.want)
		}
		if c.want != 0 && f16Bits(c.want) != c.bits {
			t.Errorf("f16Bits(%g) = %#04x, want %#04x", c.want, f16Bits(c.want), c.bits)
		}
	}
	for _, bits := range []uint16{0x7c00, 0xfc00, 0x7e00, 0x7fff} {
		r := newBitReader([]byte{byte(bits), byte(bits >> 8)})
		r.f16()
		var fe FormatError
		if !errors.As(r.err, &fe) {
			t.Errorf("f16(%#04x): err %v, want a FormatError", bits, r.err)
		}
	}
	// -0 keeps its sign.
	r := newBitReader([]byte{0, 0x80})
	if got := r.f16(); !math.Signbit(float64(got)) || got != 0 {
		t.Errorf("f16(0x8000) = %g", got)
	}
}

func TestZeroPadToByte(t *testing.T) {
	r := newBitReader([]byte{0b0000_0001, 0xff})
	r.u(1)
	r.zeroPadToByte()
	if r.err != nil || r.pos != 8 {
		t.Errorf("zero padding: err %v, pos %d", r.err, r.pos)
	}
	r.zeroPadToByte()
	if r.err != nil || r.pos != 8 {
		t.Errorf("at a boundary: err %v, pos %d", r.err, r.pos)
	}
	r.u(1)
	r.zeroPadToByte()
	var fe FormatError
	if !errors.As(r.err, &fe) {
		t.Errorf("non-zero padding: err %v", r.err)
	}
}

func TestUnpackSigned(t *testing.T) {
	for in, want := range map[uint32]int32{0: 0, 1: -1, 2: 1, 3: -2, 4194303: -2097152, 4194302: 2097151} {
		if got := unpackSigned(in); got != want {
			t.Errorf("unpackSigned(%d) = %d, want %d", in, got, want)
		}
	}
}
