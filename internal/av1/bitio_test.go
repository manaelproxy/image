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

import (
	"errors"
	"io"
	"testing"
)

// bits returns the bytes of a string of '0' and '1', padded with zeros.
func bits(s string) []byte {
	var w bitWriter
	for _, c := range s {
		w.flag(c == '1')
	}
	return w.buf
}

func TestBitReaderF(t *testing.T) {
	r := &bitReader{data: []byte{0b1011_0010, 0xff, 0x01}}
	for _, c := range []struct {
		n    int
		want uint32
	}{{1, 1}, {3, 0b011}, {0, 0}, {4, 0b0010}, {12, 0xff0}, {4, 1}} {
		if got := r.f(c.n); got != c.want {
			t.Fatalf("f(%d) = %#x, want %#x", c.n, got, c.want)
		}
	}
	if r.overrun || r.pos != 24 {
		t.Fatalf("overrun %v at %d before the end", r.overrun, r.pos)
	}
	if got := r.f(2); got != 0 || !r.overrun {
		t.Fatalf("f(2) past the end = %d, overrun %v", got, r.overrun)
	}

	r = &bitReader{data: []byte{0xde, 0xad, 0xbe, 0xef, 0xff}}
	r.f(4)
	if got := r.f(32); got != 0xeadbeeff {
		t.Fatalf("unaligned f(32) = %#x", got)
	}
	r = &bitReader{data: []byte{0xab}}
	if got := r.f(12); got != 0xab0 || !r.overrun {
		t.Fatalf("f(12) over a byte = %#x, overrun %v; want the missing bits as zeros", got, r.overrun)
	}
}

// TestUVLC checks uvlc() of Section 4.10.3.
func TestUVLC(t *testing.T) {
	for _, c := range []struct {
		code string
		want uint32
	}{
		{"1", 0},
		{"010", 1},
		{"011", 2},
		{"00100", 3},
		{"0001111", 14},
		{"0000000000000000000000000000000" + "1" + "1111111111111111111111111111111", 1<<32 - 2},
		// From 32 leading zeros on, the value is 2^32 - 1 and no value
		// bits are read.
		{"00000000000000000000000000000000" + "1", 1<<32 - 1},
		{"0000000000000000000000000000000000000001", 1<<32 - 1},
	} {
		r := &bitReader{data: bits(c.code)}
		if got := r.uvlc(); got != c.want || r.overrun || r.pos != len(c.code) {
			t.Errorf("uvlc(%s) = %d at %d, overrun %v; want %d at %d", c.code, got, r.pos, r.overrun, c.want, len(c.code))
		}
		if c.want == 1<<32-1 && len(c.code) != 33 {
			continue
		}
		var w bitWriter
		w.uvlc(c.want)
		if r := (&bitReader{data: w.buf}); w.nbits != len(c.code) || r.uvlc() != c.want {
			t.Errorf("uvlc writes %d in %d bits, want %d", c.want, w.nbits, len(c.code))
		}
	}
	// Zeros to the end of the data must not loop.
	r := &bitReader{data: make([]byte, 16)}
	if r.uvlc(); !r.overrun {
		t.Error("uvlc of zeros to the end of the data did not overrun")
	}
}

func TestSU(t *testing.T) {
	for _, c := range []struct {
		n    int
		code uint32
		want int32
	}{{7, 0x7f, -1}, {7, 0x40, -64}, {7, 0x3f, 63}, {7, 0, 0}, {1, 1, -1}, {9, 0x100, -256}} {
		var w bitWriter
		w.f(c.n, c.code)
		r := &bitReader{data: w.buf}
		if got := r.su(c.n); got != c.want {
			t.Errorf("su(%d) of %#x = %d, want %d", c.n, c.code, got, c.want)
		}
		w = bitWriter{}
		w.su(c.n, c.want)
		if got := (&bitReader{data: w.buf}).f(c.n); got != c.code {
			t.Errorf("su(%d) writes %d as %#x, want %#x", c.n, c.want, got, c.code)
		}
	}
}

// TestNS checks ns(n) against the example of Section 4.10.7, and the
// writer against the reader for other n.
func TestNS(t *testing.T) {
	for v, code := range []string{"00", "01", "10", "110", "111"} {
		r := &bitReader{data: bits(code)}
		if got := r.ns(5); got != uint32(v) || r.pos != len(code) {
			t.Errorf("ns(5) of %s = %d in %d bits, want %d", code, got, r.pos, v)
		}
		var w bitWriter
		w.ns(5, uint32(v))
		if w.nbits != len(code) || string(w.buf) != string(bits(code)) {
			t.Errorf("ns(5) writes %d as %08b in %d bits, want %s", v, w.buf, w.nbits, code)
		}
	}
	for _, n := range []uint32{1, 2, 3, 7, 8, 9, 64, 100, 1023, 1024} {
		for v := range n {
			var w bitWriter
			w.ns(n, v)
			r := &bitReader{data: w.buf}
			if got := r.ns(n); got != v || r.pos != w.nbits {
				t.Fatalf("ns(%d) of %d reads back %d", n, v, got)
			}
		}
	}
}

func TestLE(t *testing.T) {
	r := &bitReader{data: []byte{0x01, 0x02, 0x03, 0x04, 0x05}}
	if got := r.le(1); got != 1 {
		t.Errorf("le(1) = %#x", got)
	}
	if got := r.le(4); got != 0x05040302 {
		t.Errorf("le(4) = %#x", got)
	}
	var w bitWriter
	w.le(3, 0x030201)
	if string(w.buf) != "\x01\x02\x03" {
		t.Errorf("le(3) writes % x", w.buf)
	}
}

// TestLEB128 checks leb128() of Section 4.10.5 and its requirements of
// conformance.
func TestLEB128(t *testing.T) {
	for _, c := range []struct {
		name string
		data []byte
		want uint64
		n    int
		err  error
	}{
		{"zero", []byte{0x00}, 0, 1, nil},
		{"one byte", []byte{0x7f, 0xff}, 127, 1, nil},
		{"two bytes", []byte{0x80, 0x01}, 128, 2, nil},
		{"not the fewest bytes", []byte{0x80, 0x80, 0x80, 0x00}, 0, 4, nil},
		{"largest value", []byte{0xff, 0xff, 0xff, 0xff, 0x0f}, 1<<32 - 1, 5, nil},
		{"eight bytes", []byte{0x81, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00}, 1, 8, nil},
		{"larger than 2^32 - 1", []byte{0x80, 0x80, 0x80, 0x80, 0x10}, 0, 0, FormatError("")},
		{"ninth byte", []byte{0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00}, 0, 0, FormatError("")},
		{"empty", nil, 0, 0, io.ErrUnexpectedEOF},
		{"truncated", []byte{0x80, 0x80}, 0, 0, io.ErrUnexpectedEOF},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, n, err := readLEB128(c.data)
			if !sameError(err, c.err) || v != c.want || n != c.n {
				t.Fatalf("readLEB128(% x) = %d, %d, %v; want %d, %d, %v", c.data, v, n, err, c.want, c.n, c.err)
			}
		})
	}
	for _, x := range []uint32{0, 1, 127, 128, 16383, 16384, 1<<32 - 1} {
		data := appendLEB128(nil, x)
		if v, n, err := readLEB128(data); err != nil || v != uint64(x) || n != len(data) {
			t.Errorf("leb128 of %d reads back %d, %d, %v", x, v, n, err)
		}
	}
}

// TestTrailingBits checks trailing_bits() and byte_alignment(), Sections
// 5.3.4 and 5.3.5.
func TestTrailingBits(t *testing.T) {
	for _, c := range []struct {
		code string
		pos  int
		ok   bool
	}{
		{"10000000", 0, true},
		{"01100000", 2, true},
		{"0000000110000000" + "00000000", 8, true},
		{"00000001", 7, true},
		{"01000000", 1, true},
		{"0110000000000001", 2, false},
		{"00000000", 3, false},
		{"00000000", 8, false},
	} {
		r := &bitReader{data: bits(c.code), pos: c.pos}
		if got := r.trailingBits(); got != c.ok {
			t.Errorf("trailingBits(%s) from %d = %v, want %v", c.code, c.pos, got, c.ok)
		}
	}
	r := &bitReader{data: []byte{0b1011_0000}, pos: 3}
	if r.byteAlignment() {
		t.Error("byte_alignment over a set bit reported zeros")
	}
	r = &bitReader{data: []byte{0b1110_0000}, pos: 3}
	if !r.byteAlignment() || r.pos != 8 {
		t.Errorf("byte_alignment ended at %d", r.pos)
	}
}

// sameError reports whether err is want, or for a FormatError or an
// UnsupportedError, of the same type.
func sameError(err, want error) bool {
	switch want.(type) {
	case FormatError:
		var e FormatError
		return errors.As(err, &e)
	case UnsupportedError:
		var e UnsupportedError
		return errors.As(err, &e)
	}
	return err == want
}
