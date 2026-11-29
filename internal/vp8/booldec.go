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

package vp8

import (
	"encoding/binary"
	"math/bits"
)

// boolDecoder is the boolean entropy decoder of RFC 6386, Section 7.3.
// Every partition of a frame is read by its own boolDecoder.
//
// value holds the nbits bits of the partition that have been loaded but
// not yet shifted out, the window that a decision compares against split
// being its top 8 bits. The decoder of Section 7.3 compares two bytes,
// but the low byte of bigsplit is zero, so only the top 8 bits of its
// value ever decide; they are all a decision needs.
//
// A decision whose window reaches past the end of the partition sets
// eof and reads the missing bits as zeros, so that decoding goes on to a
// point where the caller checks eof, without looping or reading out of
// bounds. It is the condition for io.ErrUnexpectedEOF: a partition that
// an encoder flushed as Section 7.3 does, with the bits that the
// decoder's window needs, never sets it.
type boolDecoder struct {
	data  []byte
	value uint64
	nbits int    // Valid bits in value, at least 8 during a decision.
	rng   uint32 // 128 <= rng <= 255 between decisions.
	eof   bool
}

func newBoolDecoder(data []byte) *boolDecoder {
	d := &boolDecoder{}
	d.init(data)
	return d
}

func (d *boolDecoder) init(data []byte) {
	*d = boolDecoder{data: data, rng: 255}
}

// fill loads whole bytes into value until it holds at least 8 bits, as
// many as fit at once.
func (d *boolDecoder) fill() {
	if len(d.data) >= 8 {
		// nbits < 8, so 7 more bytes fit in value.
		d.value = d.value<<56 | binary.BigEndian.Uint64(d.data)>>8
		d.data = d.data[7:]
		d.nbits += 56
		return
	}
	for d.nbits <= 56 && len(d.data) > 0 {
		d.value = d.value<<8 | uint64(d.data[0])
		d.data = d.data[1:]
		d.nbits += 8
	}
	if d.nbits < 8 {
		d.eof = true
		d.value <<= 8
		d.nbits += 8
	}
}

// readBool returns the next decision, whose probability of being false is
// prob/256, RFC 6386, Section 7.3.
func (d *boolDecoder) readBool(prob uint8) bool {
	if d.nbits < 8 {
		d.fill()
	}
	split := 1 + (d.rng-1)*uint32(prob)>>8
	shift := uint(d.nbits - 8)
	bigSplit := uint64(split) << shift
	b := d.value >= bigSplit
	if b {
		d.rng -= split
		d.value -= bigSplit
	} else {
		d.rng = split
	}
	// Shift until rng is at least 128 again. value stays below rng <<
	// (nbits - 8), so it never needs masking.
	n := bits.LeadingZeros8(uint8(d.rng))
	d.rng <<= uint(n)
	d.nbits -= n
	return b
}

// readLiteral returns the n-bit unsigned value L(n) of RFC 6386, Section
// 19, most significant bit first, each with probability 128.
func (d *boolDecoder) readLiteral(n int) int {
	v := 0
	for range n {
		v <<= 1
		if d.readBool(128) {
			v |= 1
		}
	}
	return v
}

// readSigned returns an n-bit magnitude followed by its sign bit, the form
// of the deltas of the frame header, RFC 6386, Section 9.
func (d *boolDecoder) readSigned(n int) int {
	v := d.readLiteral(n)
	if d.readBool(128) {
		return -v
	}
	return v
}

// readOptionalSigned returns readSigned(n) after a set flag, and 0 after
// a clear one: the delta values of Sections 9.3, 9.4 and 9.6.
func (d *boolDecoder) readOptionalSigned(n int) int {
	if !d.readBool(128) {
		return 0
	}
	return d.readSigned(n)
}
