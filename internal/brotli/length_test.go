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

import "testing"

// TestLengthCodes checks that each code of the insert length, copy length
// and block count tables of RFC 7932, Sections 5 and 6, starts where the
// one before it ends, and that the last ends where the tables say.
func TestLengthCodes(t *testing.T) {
	for _, c := range []struct {
		name  string
		table []lengthCode
		first uint32
		last  uint32
	}{
		{"insert", insertLengthCodes[:], 0, 16799809},
		{"copy", copyLengthCodes[:], 2, 16779333},
		{"block count", blockCountCodes[:], 1, 16793840},
	} {
		next := c.first
		for i, lc := range c.table {
			if lc.base != next {
				t.Errorf("%s code %d starts at %d, want %d", c.name, i, lc.base, next)
			}
			next = lc.base + 1<<lc.extra
		}
		if next-1 != c.last {
			t.Errorf("%s codes end at %d, want %d", c.name, next-1, c.last)
		}
	}
}

// TestInsertAndCopy checks the cells of the table of RFC 7932, Section 5.
func TestInsertAndCopy(t *testing.T) {
	for _, c := range []struct {
		code         uint32
		insert, copy uint32
	}{
		{0, 0, 0}, {63, 7, 7}, {64, 0, 8}, {127, 7, 15},
		{128, 0, 0}, {192, 0, 8}, {256, 8, 0}, {320, 8, 8},
		{384, 0, 16}, {448, 16, 0}, {512, 8, 16}, {576, 16, 8},
		{640, 16, 16}, {703, 23, 23}, {0b101_011_010, 8 + 3, 8 + 2},
	} {
		if i, cp := insertAndCopy(c.code); i != c.insert || cp != c.copy {
			t.Errorf("code %d: insert %d, copy %d; want %d, %d", c.code, i, cp, c.insert, c.copy)
		}
	}
}
