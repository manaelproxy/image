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
	"bytes"
	"errors"
	"io"
	"testing"
)

// TestBitReaderPacking reads the example of RFC 7932, Section 1.5.1: the
// integers 6 in 3 bits and 2 in 4 bits, the prefix codes 110 and 10, and
// the integer 3628 in 12 bits, packed into the bytes 0x96, 0xc5, 0xe2.
func TestBitReaderPacking(t *testing.T) {
	r := &bitReader{data: []byte{0x96, 0xc5, 0xe2}}
	if v := r.u(3); v != 6 {
		t.Errorf("3-bit integer %d, want 6", v)
	}
	if v := r.u(4); v != 2 {
		t.Errorf("4-bit integer %d, want 2", v)
	}
	// Prefix codes are read a bit at a time, the first bit being the
	// most significant of the code.
	code := func(n int) (c uint32) {
		for range n {
			c = c<<1 | r.u(1)
		}
		return c
	}
	if c := code(3); c != 0b110 {
		t.Errorf("first prefix code %03b, want 110", c)
	}
	if c := code(2); c != 0b10 {
		t.Errorf("second prefix code %02b, want 10", c)
	}
	if v := r.u(12); v != 3628 {
		t.Errorf("12-bit integer %d, want 3628", v)
	}
	if r.err != nil || r.unread() != 0 {
		t.Errorf("err %v and %d bytes unread after the example", r.err, r.unread())
	}
}

func TestBitReaderEOF(t *testing.T) {
	r := &bitReader{data: []byte{0xff}}
	if v := r.peek(16); v != 0xff {
		t.Errorf("peek past the end %#x, want 0xff", v)
	}
	if r.err != nil {
		t.Fatalf("peek recorded %v", r.err)
	}
	if v := r.u(9); v != 0 || !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("u(9) of 8 bits = %d, err %v, want 0 and io.ErrUnexpectedEOF", v, r.err)
	}
	if v := r.u(1); v != 0 {
		t.Errorf("u(1) after an error = %d, want 0", v)
	}
	r = &bitReader{data: []byte{0x01}}
	r.skip(9)
	if !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("skip(9) of 8 bits: err %v, want io.ErrUnexpectedEOF", r.err)
	}
}

func TestBitReaderAlign(t *testing.T) {
	r := &bitReader{data: []byte{0x01, 0x02}}
	r.u(1)
	r.alignToByte()
	if r.err != nil || r.u(8) != 2 {
		t.Errorf("after aligning past zero bits: err %v", r.err)
	}
	r = &bitReader{data: []byte{0x03, 0x02}}
	r.u(1)
	r.alignToByte()
	var fe FormatError
	if !errors.As(r.err, &fe) {
		t.Errorf("aligning past a non-zero bit: err %v, want a FormatError", r.err)
	}
	// At a byte boundary, nothing is read.
	r = &bitReader{data: []byte{0xff}}
	r.alignToByte()
	if r.err != nil || r.u(8) != 0xff {
		t.Errorf("aligning at a boundary: err %v", r.err)
	}
}

// TestBitReaderBytes reads whole bytes after bits that loaded some of them
// into the accumulator, and from data directly.
func TestBitReaderBytes(t *testing.T) {
	data := make([]byte, 20)
	for i := range data {
		data[i] = byte(i + 1)
	}
	for _, skip := range []int{0, 1, 3, 9, 19} {
		r := &bitReader{data: data}
		r.u(8) // loads the accumulator
		r.skipBytes(skip)
		n := len(data) - 1 - skip
		if got := r.bytes(n); r.err != nil || !bytes.Equal(got, data[1+skip:]) {
			t.Errorf("skip %d: bytes(%d) = %v, err %v", skip, n, got, r.err)
		}
		if r.unread() != 0 {
			t.Errorf("skip %d: %d bytes unread", skip, r.unread())
		}
	}
	r := &bitReader{data: data}
	if got := r.bytes(len(data) + 1); got != nil || !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("bytes past the end: %v, err %v", got, r.err)
	}
	r = &bitReader{data: data}
	r.u(8)
	if r.skipBytes(len(data)); !errors.Is(r.err, io.ErrUnexpectedEOF) {
		t.Errorf("skipBytes past the end: err %v", r.err)
	}
}
