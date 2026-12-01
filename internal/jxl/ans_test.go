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

package jxl

import (
	"math/rand/v2"
	"testing"
)

// TestAliasTable checks that the alias table of a distribution gives
// each token as many slots as its count, with offsets 0 to its count -
// 1, and that a token of every slot leaves the ANS state as it is.
func TestAliasTable(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 300 {
		logAlpha := uint32(5 + rng.IntN(4))
		counts := randomCounts(rng, 1+rng.IntN(1<<logAlpha))
		tab := newAliasTable(counts, logAlpha)
		seen := make([]map[uint32]bool, len(counts))
		for x := range uint32(ansTabSize) {
			tok, off, f := tab.lookup(x)
			if int(tok) >= len(counts) || int32(f) != counts[tok] || off >= f {
				t.Fatalf("%v: slot %d gives token %d, offset %d, count %d", counts, x, tok, off, f)
			}
			if seen[tok] == nil {
				seen[tok] = map[uint32]bool{}
			}
			if seen[tok][off] {
				t.Fatalf("%v: offset %d of token %d twice", counts, off, tok)
			}
			seen[tok][off] = true
		}
	}
	tab := newAliasTable([]int32{0, 0, ansTabSize}, 5)
	for x := range uint32(ansTabSize) {
		if tok, off, f := tab.lookup(x); tok != 2 || f != ansTabSize || off != x {
			t.Fatalf("slot %d: token %d, offset %d, count %d", x, tok, off, f)
		}
	}
}
