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

import "encoding/binary"

// bitReader reads values least significant bit first, as ReadBits does,
// RFC 9649, Section 3.2. Bits are loaded into a 64-bit buffer up to eight
// bytes at a time.
//
// Past the end of data the reader supplies zero bits, so that a symbol can
// be looked up without a check on every read, and counts them: overrun
// reports whether more bits were consumed than data holds. The decoder
// checks it at least once per row and before it allocates or loops on
// anything it has read, so a truncated stream is reported promptly.
type bitReader struct {
	data []byte
	// pos is the number of bytes loaded into val, including the zero
	// bytes supplied past the end of data.
	pos   int
	val   uint64
	nbits uint // Valid bits in val.
}

// fill loads bytes until val holds at least 56 bits.
func (br *bitReader) fill() {
	if br.pos+8 <= len(br.data) {
		// Load eight bytes and keep the whole ones that fit; the bits of
		// a partial byte above them are loaded again, unchanged, by the
		// next fill.
		br.val |= binary.LittleEndian.Uint64(br.data[br.pos:]) << br.nbits
		br.pos += int(63-br.nbits) >> 3
		br.nbits |= 56
		return
	}
	for br.nbits <= 56 {
		if br.pos < len(br.data) {
			br.val |= uint64(br.data[br.pos]) << br.nbits
		}
		br.pos++
		br.nbits += 8
	}
}

// readBits is ReadBits(n), RFC 9649, Section 3.2, for n at most 32.
func (br *bitReader) readBits(n uint) uint32 {
	if br.nbits < n {
		br.fill()
	}
	v := uint32(br.val & (1<<n - 1))
	br.val >>= n
	br.nbits -= n
	return v
}

// remaining returns the number of bits of data not yet read, negative
// once the reader has supplied bits past its end.
func (br *bitReader) remaining() int64 { return bitsLeft(len(br.data), br.pos, br.nbits) }

// bitsLeft returns the number of bits of a stream of n bytes not yet read
// by a reader that has loaded pos bytes and holds nbits of them unread.
// It counts in 64 bits: eight times the length of a slice of 256 MiB or
// more overflows an int on a 32-bit platform.
func bitsLeft(n, pos int, nbits uint) int64 {
	return 8*(int64(n)-int64(pos)) + int64(nbits)
}

// overrun reports whether more bits have been read than data holds.
func (br *bitReader) overrun() bool { return br.remaining() < 0 }
