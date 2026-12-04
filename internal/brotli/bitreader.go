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
	"fmt"
	"io"
)

// bitReader reads a Brotli stream as RFC 7932, Section 1.5.1, packs it:
// bits are taken from the least significant bit of each byte on, and an
// integer of n bits has its least significant bit first.
//
// It never reads past data. A read that would returns zero and records
// io.ErrUnexpectedEOF, and every later read returns zero, so that a
// header can be read whole and err checked once. The first error
// recorded is the one returned.
type bitReader struct {
	data []byte
	off  int    // the next byte of data to load into acc
	acc  uint64 // the bits loaded and not read, the next in the low bit
	n    uint   // the number of bits in acc
	err  error
}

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

// fill loads whole bytes into acc while it has room for one.
func (r *bitReader) fill() {
	for r.n <= 56 && r.off < len(r.data) {
		r.acc |= uint64(r.data[r.off]) << r.n
		r.off++
		r.n += 8
	}
}

// eof records io.ErrUnexpectedEOF and drops the bits left.
func (r *bitReader) eof() {
	r.acc, r.n, r.off = 0, 0, len(r.data)
	r.fail(io.ErrUnexpectedEOF)
}

// u reads an integer of n bits, n at most 32.
func (r *bitReader) u(n uint) uint32 {
	if r.err != nil {
		return 0
	}
	if r.n < n {
		r.fill()
		if r.n < n {
			r.eof()
			return 0
		}
	}
	v := uint32(r.acc & (1<<n - 1))
	r.acc >>= n
	r.n -= n
	return v
}

// bool reads one bit.
func (r *bitReader) bool() bool { return r.u(1) == 1 }

// peek returns the next n bits, n at most 32, without reading them; the
// bits past the end of data are zeros, and no error is recorded. A prefix
// code is decoded from the bits it peeks, and then skips as many as its
// code takes.
func (r *bitReader) peek(n uint) uint32 {
	if r.n < n {
		r.fill()
	}
	return uint32(r.acc & (1<<n - 1))
}

// skip advances n bits, n at most 32, or records io.ErrUnexpectedEOF when
// fewer are left.
func (r *bitReader) skip(n uint) {
	if r.err != nil {
		return
	}
	if r.n < n {
		r.fill()
		if r.n < n {
			r.eof()
			return
		}
	}
	r.acc >>= n
	r.n -= n
}

// alignToByte reads the bits up to the next byte boundary, which RFC 7932
// requires to be zero wherever it skips to one (Sections 9.2 and 10).
func (r *bitReader) alignToByte() {
	// Whole bytes are loaded into acc, so the bits of the byte read last
	// are the bits left in acc beyond whole bytes.
	if n := r.n & 7; n != 0 && r.u(n) != 0 {
		r.invalid("non-zero bits before a byte boundary")
	}
}

// bytes reads n whole bytes, from a byte boundary, and returns them; the
// result shares data unless the bytes were already loaded into acc.
func (r *bitReader) bytes(n int) []byte {
	if r.err != nil {
		return nil
	}
	loaded := int(r.n / 8)
	if n > loaded+len(r.data)-r.off {
		r.eof()
		return nil
	}
	if loaded == 0 {
		b := r.data[r.off : r.off+n]
		r.off += n
		return b
	}
	b := make([]byte, 0, min(n, loaded))
	for ; n > 0 && r.n > 0; n-- {
		b = append(b, byte(r.acc))
		r.acc >>= 8
		r.n -= 8
	}
	b = append(b, r.data[r.off:r.off+n]...)
	r.off += n
	return b
}

// skipBytes skips n whole bytes from a byte boundary.
func (r *bitReader) skipBytes(n int) {
	if r.err != nil {
		return
	}
	loaded := int(r.n / 8)
	if n > loaded+len(r.data)-r.off {
		r.eof()
		return
	}
	k := min(n, loaded)
	r.acc >>= 8 * uint(k) // a shift by 64 leaves 0
	r.n -= 8 * uint(k)
	r.off += n - k
}

// unread returns the number of bytes of data not read, counting the
// partly read byte as read.
func (r *bitReader) unread() int { return int(r.n/8) + len(r.data) - r.off }
