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

// lengthCode is a code of the insert length, copy length or block count
// alphabets: the code stands for base plus an integer of extra bits.
type lengthCode struct {
	base  uint32
	extra uint8
}

// insertLengthCodes are the insert length codes of RFC 7932, Section 5.
var insertLengthCodes = [24]lengthCode{
	{0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}, {5, 0}, {6, 1}, {8, 1},
	{10, 2}, {14, 2}, {18, 3}, {26, 3}, {34, 4}, {50, 4}, {66, 5}, {98, 5},
	{130, 6}, {194, 7}, {322, 8}, {578, 9}, {1090, 10}, {2114, 12}, {6210, 14}, {22594, 24},
}

// copyLengthCodes are the copy length codes of RFC 7932, Section 5.
var copyLengthCodes = [24]lengthCode{
	{2, 0}, {3, 0}, {4, 0}, {5, 0}, {6, 0}, {7, 0}, {8, 0}, {9, 0},
	{10, 1}, {12, 1}, {14, 2}, {18, 2}, {22, 3}, {30, 3}, {38, 4}, {54, 4},
	{70, 5}, {102, 5}, {134, 6}, {198, 7}, {326, 8}, {582, 9}, {1094, 10}, {2118, 24},
}

// blockCountCodes are the block count codes of RFC 7932, Section 6.
var blockCountCodes = [26]lengthCode{
	{1, 2}, {5, 2}, {9, 2}, {13, 2}, {17, 3}, {25, 3}, {33, 3}, {41, 3},
	{49, 4}, {65, 4}, {81, 4}, {97, 4}, {113, 5}, {145, 5}, {177, 5}, {209, 5},
	{241, 6}, {305, 6}, {369, 7}, {497, 8}, {753, 9}, {1265, 10}, {2289, 11}, {4337, 12},
	{8433, 13}, {16625, 24},
}

// read reads the extra bits of c and returns the length it codes.
func (c lengthCode) read(r *bitReader) int {
	return int(c.base) + int(r.u(uint(c.extra)))
}

// insertAndCopyCells gives, for each range of 64 insert-and-copy length
// codes, the first insert length code and the first copy length code of
// its cell, RFC 7932, Section 5; the codes below 128 also mean that the
// distance is the last distance.
var insertAndCopyCells = [11][2]uint8{
	{0, 0}, {0, 8}, {0, 0}, {0, 8}, {8, 0}, {8, 8}, {0, 16}, {16, 0}, {8, 16}, {16, 8}, {16, 16},
}

// insertAndCopy splits an insert-and-copy length code, 0 to 703, into its
// insert length code and copy length code, RFC 7932, Section 5: bits 3 to
// 5 of the code are the insert length code within the range of its cell,
// and bits 0 to 2 the copy length code within its range.
func insertAndCopy(code uint32) (insert, copy uint32) {
	cell := insertAndCopyCells[code>>6]
	return uint32(cell[0]) + code>>3&7, uint32(cell[1]) + code&7
}
