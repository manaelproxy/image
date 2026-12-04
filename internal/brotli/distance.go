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

// distanceCode returns the distance of the distance code code, reading
// its extra bits, and whether the distance is pushed to the ring buffer
// of the last distances unless it refers to the static dictionary, RFC
// 7932, Section 4. Codes 0 to 15 are the last distances with a delta,
// the NDIRECT codes after them the distances 1 to NDIRECT, and the others
// have extra bits. It returns 0, which the caller rejects, for a last
// distance with a delta that is not positive.
func (d *decoder) distanceCode(code uint32, npostfix uint, ndirect uint32) (distance int, push bool) {
	if code < 16 {
		last := shortDistanceCodes[code]
		distance = d.dist[last.index] + int(last.delta)
		if distance <= 0 {
			return 0, false
		}
		return distance, code != 0
	}
	if code < 16+ndirect {
		return int(code) - 15, true
	}
	c := code - ndirect - 16
	ndistbits := 1 + uint(c>>(npostfix+1))
	hcode := c >> npostfix
	lcode := c & (1<<npostfix - 1)
	offset := (2+int(hcode&1))<<ndistbits - 4
	extra := int(d.r.u(ndistbits))
	return (offset+extra)<<npostfix + int(lcode) + int(ndirect) + 1, true
}

// shortDistanceCodes are the distance codes 0 to 15 of RFC 7932, Section
// 4: the index in the ring buffer of the last distance that each refers
// to, 0 for the last, and the delta added to it.
var shortDistanceCodes = [16]struct {
	index uint8
	delta int8
}{
	{0, 0}, {1, 0}, {2, 0}, {3, 0},
	{0, -1}, {0, 1}, {0, -2}, {0, 2}, {0, -3}, {0, 3},
	{1, -1}, {1, 1}, {1, -2}, {1, 2}, {1, -3}, {1, 3},
}

// pushDistance puts distance at the front of the ring buffer of the last
// distances.
func (d *decoder) pushDistance(distance int) {
	copy(d.dist[1:], d.dist[:3])
	d.dist[0] = distance
}
