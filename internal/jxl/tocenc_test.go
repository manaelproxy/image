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

func TestWritePermutation(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	identity := func(n int) []uint32 {
		p := make([]uint32, n)
		for i := range p {
			p[i] = uint32(i)
		}
		return p
	}
	reversed := identity(300)
	slices.Reverse(reversed)
	perms := [][]uint32{{}, {0}, {1, 0}, identity(100), reversed}
	for _, n := range []int{2, 10, 1000, 5000} {
		p := identity(n)
		rng.Shuffle(n, func(i, j int) { p[i], p[j] = p[j], p[i] })
		perms = append(perms, p)
	}
	// Centre-first, as libjxl orders groups.
	centre := identity(64)
	slices.SortStableFunc(centre, func(a, b uint32) int {
		d := func(v uint32) int { return max(int(v%8)-4, 3-int(v%8)) + max(int(v/8)-4, 3-int(v/8)) }
		return d(a) - d(b)
	})
	perms = append(perms, centre)
	for _, p := range perms {
		var w bitWriter
		if err := writePermutation(&w, p); err != nil {
			t.Fatal(err)
		}
		r := newBitReader(w.b)
		got := readPermutation(r, uint64(len(p)))
		if r.err != nil {
			t.Fatalf("permutation of %d: %v", len(p), r.err)
		}
		if !slices.Equal(got, p) {
			t.Fatalf("permutation of %d read back as %v", len(p), got)
		}
	}
	for _, p := range [][]uint32{{0, 0}, {1}, {0, 2}, {2, 0, 1, 1}} {
		var w bitWriter
		if err := writePermutation(&w, p); err == nil || w.n != 0 {
			t.Errorf("%v: error %v, %d bits written", p, err, w.n)
		}
	}
}

func TestWriteTOCErrors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		sizes []uint32
		perm  []uint32
	}{
		{"section too large", []uint32{1, maxSectionSize + 1}, nil},
		{"permutation of another length", []uint32{1, 2, 3}, []uint32{1, 0}},
		{"not a permutation", []uint32{1, 2}, []uint32{1, 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var w bitWriter
			if err := writeTOC(&w, tt.sizes, tt.perm); err == nil || w.n != 0 {
				t.Errorf("error %v, %d bits written", err, w.n)
			}
		})
	}
}
