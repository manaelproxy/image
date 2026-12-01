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
	"slices"
	"testing"
)

// TestLehmer decodes Lehmer codes against the definition: each number is
// the index of the next element among those left.
func TestLehmer(t *testing.T) {
	if got := decodeLehmer([]uint32{2, 0, 1, 0}); !slices.Equal(got, []uint32{2, 0, 3, 1}) {
		t.Errorf("got %v", got)
	}
	rng := rand.New(rand.NewPCG(7, 8))
	for range 100 {
		n := 1 + rng.IntN(300)
		code := make([]uint32, n)
		left := make([]uint32, n)
		for i := range left {
			left[i] = uint32(i)
		}
		want := make([]uint32, n)
		for i := range code {
			code[i] = uint32(rng.IntN(n - i))
			want[i] = left[code[i]]
			left = slices.Delete(left, int(code[i]), int(code[i])+1)
		}
		if got := decodeLehmer(code); !slices.Equal(got, want) {
			t.Fatalf("%v: got %v, want %v", code, got, want)
		}
	}
}

// TestReadPermutation reads permutations, with numbers left out as zeros,
// and rejects one whose numbers exceed the elements left.
func TestReadPermutation(t *testing.T) {
	read := func(n uint64, values ...uint32) ([]uint32, error) {
		var w bitWriter
		w.flatStream(permutationContexts, values...)
		r := newBitReader(w.b)
		return readPermutation(r, n), r.err
	}
	if got, err := read(5, 2, 3, 1); err != nil || !slices.Equal(got, []uint32{3, 1, 0, 2, 4}) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := read(3, 0); err != nil || !slices.Equal(got, []uint32{0, 1, 2}) {
		t.Errorf("identity: %v, %v", got, err)
	}
	for _, c := range [][]uint32{{4}, {2, 0, 2}, {3, 0, 0, 1}} {
		if _, err := read(3, c...); !isFormatError(err) {
			t.Errorf("%v: %v", c, err)
		}
	}
}
