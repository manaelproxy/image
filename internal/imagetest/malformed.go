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

package imagetest

// Truncations returns proper prefixes of b: every length up to 64 bytes,
// where headers are, and then a quarter, half and three quarters of b and
// all of it but the last byte. For a format whose header records the total
// size, as RIFF does, each prefix is a truncated stream. The prefixes share
// b's memory but have their capacity cut, so appending to one does not
// overwrite b.
func Truncations(b []byte) [][]byte {
	var lengths []int
	for n := 0; n < len(b) && n <= 64; n++ {
		lengths = append(lengths, n)
	}
	for _, n := range []int{len(b) / 4, len(b) / 2, len(b) * 3 / 4, len(b) - 1} {
		if n > 64 && n > lengths[len(lengths)-1] {
			lengths = append(lengths, n)
		}
	}
	ps := make([][]byte, len(lengths))
	for i, n := range lengths {
		ps[i] = b[:n:n]
	}
	return ps
}

// Mutations returns n copies of b, each with one corruption at a position
// drawn from seed: a flipped bit, or a byte set to 0x00 or 0xff. Half of
// the positions are within the first 64 bytes, where headers and sizes are,
// and the rest anywhere in b. The result depends only on b, seed and n.
func Mutations(b []byte, seed uint64, n int) [][]byte {
	if len(b) == 0 {
		return nil
	}
	r := newRNG(seed)
	ms := make([][]byte, n)
	for i := range ms {
		m := append([]byte(nil), b...)
		span := len(b)
		if i%2 == 0 {
			span = min(span, 64)
		}
		pos := r.intn(span)
		switch r.intn(3) {
		case 0:
			m[pos] ^= 1 << r.intn(8)
		case 1:
			m[pos] = 0x00
		default:
			m[pos] = 0xff
		}
		if m[pos] == b[pos] {
			// The byte already had that value.
			m[pos] ^= 0x80
		}
		ms[i] = m
	}
	return ms
}
