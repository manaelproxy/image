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

import mathbits "math/bits"

// costScale is the unit in which the encoder counts bits: a cost of
// costScale is one bit.
const costScale = 256

// symbolCost returns the bits, in 1/costScale bit, that coding v with
// the CDF cdf takes: −log2 of the probability that cdf gives v, as
// Section 8.2.6 lays a CDF out, and at least 1/32768. It leaves out the
// small probability that the symbol coder adds to every value.
func symbolCost(cdf []uint16, v int) uint32 {
	p := uint32(cdf[v])
	if v > 0 {
		p -= uint32(cdf[v-1])
	}
	return probCost(max(p, 1))
}

// probCost returns −log2(p / 32768) in 1/costScale bit, for p from 1 to
// 32768, from the logarithm of its leading 8 bits.
func probCost(p uint32) uint32 {
	n := mathbits.Len32(p) - 1
	m := p << 7 >> n // the leading 8 bits, from 128 to 255
	return uint32(15-n)*costScale - uint32(log2Frac[m-128])
}

// log2Frac[m − 128] is log2(m / 128) in 1/costScale, rounded, for m from
// 128 to 255. It is computed with integers, so that the encoder's
// choices do not depend on the platform's floating point.
var log2Frac = func() (t [128]uint16) {
	for m := range t {
		// The 16 fractional bits of the logarithm of y = (128 + m) / 128,
		// from 1 to 2, by squaring: each square that reaches 2 is a bit.
		y := uint64(128+m) << 23
		r := 0
		for i := 15; i >= 0; i-- {
			y = y * y >> 30
			if y >= 2<<30 {
				y >>= 1
				r += 1 << i
			}
		}
		t[m] = uint16((r + 1<<7) >> 8)
	}
	return t
}()
