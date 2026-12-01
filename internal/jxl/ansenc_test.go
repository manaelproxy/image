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

// TestANSDistributionRoundTrip writes the distributions of histograms
// in each form and at each shift, and reads them back.
func TestANSDistributionRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	var hists [][]uint32
	for range 200 {
		h := make([]uint32, rng.IntN(256)+1)
		for range rng.IntN(len(h)) + 1 {
			h[rng.IntN(len(h))] = uint32(rng.ExpFloat64() * float64(rng.IntN(1000)+1))
		}
		hists = append(hists, h)
	}
	hists = append(hists, []uint32{0, 0, 9}, []uint32{5, 0, 5}, []uint32{1, 1, 1, 1, 1, 1, 1, 1}, make([]uint32, 4))
	check := func(t *testing.T, counts []int32, w *bitWriter) {
		t.Helper()
		r := newBitReader(w.b)
		got := readANSDistribution(r)
		if r.err != nil {
			t.Fatal(r.err)
		}
		trim := func(c []int32) []int32 {
			for len(c) > 0 && c[len(c)-1] == 0 {
				c = c[:len(c)-1]
			}
			return c
		}
		if !slices.Equal(trim(got), trim(counts)) {
			t.Fatalf("read %v, want %v", got, counts)
		}
	}
	for i, h := range hists {
		counts, w := chooseANSDistribution(h)
		check(t, counts, w)
		for t2, n := range h {
			if n != 0 && counts[t2] <= 0 {
				t.Fatalf("histogram %d: token %d without a count", i, t2)
			}
		}
		used := 0
		for _, n := range h {
			if n != 0 {
				used++
			}
		}
		if used < 2 {
			// A single token has only the form of one token.
			continue
		}
		for shift := 0; shift <= ansLogTabSize+1; shift++ {
			c := quantizeANS(h[:alphabetSize(h)], shift)
			if w := writeGeneralANS(c, shift); w != nil {
				check(t, c, w)
			}
		}
		exact := exactANSCounts(h[:alphabetSize(h)])
		w = writeGeneralANS(exact, ansLogTabSize+1)
		if w == nil {
			t.Fatalf("histogram %d: exact counts %v not written", i, exact)
		}
		check(t, exact, w)
	}
}
