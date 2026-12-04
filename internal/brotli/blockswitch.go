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

// category is the state of the blocks of one block category, literals,
// insert-and-copy lengths or distances, in a meta-block, RFC 7932,
// Section 6.
type category struct {
	// n is NBLTYPES, the number of block types.
	n int
	// types and counts are the prefix codes of the block type codes and
	// the block count codes, read only when there are 2 or more types.
	types, counts prefixCode
	// btype is the current block type, prev the one before it, and count
	// the number of elements left in the current block.
	btype, prev int
	count       int
}

// readCount reads NBLTYPES or NTREES, 1 to 256, RFC 7932, Section 9.2: a
// 0 bit for 1, and otherwise 3 bits n, giving 2 for n = 0 and
// (1 << n) + 1 + n more bits otherwise.
func readCount(r *bitReader) int {
	if !r.bool() {
		return 1
	}
	n := uint(r.u(3))
	if n == 0 {
		return 2
	}
	return 1<<n + 1 + int(r.u(n))
}

// read reads NBLTYPES of the category and, when it is 2 or more, its
// prefix codes of block types and block counts and the count of its first
// block, whose type is 0, RFC 7932, Section 9.2. With one block type the
// count is 16777216, more than a meta-block holds, so that the type never
// switches.
func (c *category) read(r *bitReader, lengths []uint8) {
	c.n = readCount(r)
	c.btype, c.prev = 0, 1
	if c.n < 2 {
		c.count = 1 << 24
		return
	}
	c.types.read(r, c.n+2, lengths)
	c.counts.read(r, len(blockCountCodes), lengths)
	c.count = blockCountCodes[c.counts.decode(r)].read(r)
}

// next returns the block type of the next element of the category,
// switching blocks when the current one has no elements left, RFC 7932,
// Section 6. The block type code is 0 for the type before the current
// one, 1 for the type after it, wrapping to 0 after the last, and 2 to
// 257 for the types 0 to 255; the block count follows it.
func (c *category) next(r *bitReader) int {
	if c.count == 0 {
		t := int(c.types.decode(r))
		switch t {
		case 0:
			t = c.prev
		case 1:
			t = (c.btype + 1) % c.n
		default:
			t -= 2
		}
		c.prev, c.btype = c.btype, t
		c.count = blockCountCodes[c.counts.decode(r)].read(r)
	}
	c.count--
	return c.btype
}
