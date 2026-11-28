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

// boolEncoder is the boolean entropy encoder of RFC 6386, Section 7, in
// the byte-oriented form of Section 7.3. Every partition of a frame is
// written by its own boolEncoder.
type boolEncoder struct {
	buf      []byte
	rng      uint32 // 128 <= rng <= 255 between calls.
	bottom   uint32 // The low end of the interval, with buffered bits.
	bitCount int    // Shifts left before a byte of bottom is complete.
}

func newBoolEncoder() *boolEncoder {
	return &boolEncoder{rng: 255, bitCount: 24}
}

// addOneToOutput propagates a carry into the bytes already written. The
// encoded value is always below one, so the carry never runs past the
// first byte.
func (e *boolEncoder) addOneToOutput() {
	i := len(e.buf) - 1
	for ; e.buf[i] == 0xff; i-- {
		e.buf[i] = 0
	}
	e.buf[i]++
}

// putBool writes b, whose probability of being false is prob/256.
func (e *boolEncoder) putBool(b bool, prob uint8) {
	// split is strictly between 0 and rng, Section 7.3.
	split := 1 + (e.rng-1)*uint32(prob)>>8
	if b {
		e.bottom += split
		e.rng -= split
	} else {
		e.rng = split
	}
	for e.rng < 128 {
		e.rng <<= 1
		if e.bottom&(1<<31) != 0 {
			e.addOneToOutput()
		}
		e.bottom <<= 1
		e.bitCount--
		if e.bitCount == 0 {
			e.buf = append(e.buf, byte(e.bottom>>24))
			e.bottom &= 1<<24 - 1
			e.bitCount = 8
		}
	}
}

// putLiteral writes the n low bits of v, most significant first, each
// with probability 128: the L(n) type of RFC 6386, Section 19.
func (e *boolEncoder) putLiteral(v uint32, n uint) {
	for i := int(n) - 1; i >= 0; i-- {
		e.putBool(v>>uint(i)&1 != 0, 128)
	}
}

// putSigned writes the magnitude of v in n bits followed by its sign, the
// form of the optional deltas and updates of the frame header, RFC 6386,
// Section 9.
func (e *boolEncoder) putSigned(v int, n uint) {
	m := v
	if m < 0 {
		m = -m
	}
	e.putLiteral(uint32(m), n)
	e.putBool(v < 0, 128)
}

// finish flushes the buffered bits and returns the partition. The
// encoder must not be used afterwards.
func (e *boolEncoder) finish() []byte {
	c := e.bitCount
	v := e.bottom
	if v&(1<<(32-c)) != 0 {
		e.addOneToOutput()
	}
	v <<= c & 7
	for c >>= 3; c > 0; c-- {
		v <<= 8
	}
	for range 4 {
		e.buf = append(e.buf, byte(v>>24))
		v <<= 8
	}
	return e.buf
}
