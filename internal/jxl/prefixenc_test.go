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

// TestPrefixCodeRoundTrip writes prefix codes of histograms of each
// kind and reads them back.
func TestPrefixCodeRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	hists := [][]uint32{
		{0, 5},
		{3, 0, 0, 9},
		{1, 1, 1},
		{1, 2, 3, 100},
		{10, 10, 10, 10},
		{1, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536, 1 << 17, 1 << 18},
	}
	flat := make([]uint32, 256)
	for i := range flat {
		flat[i] = 1
	}
	hists = append(hists, flat)
	sparse := make([]uint32, 1000)
	for range 50 {
		sparse[rng.IntN(1000)] = rng.Uint32N(1000) + 1
	}
	sparse[999] = 1
	hists = append(hists, sparse)
	fib := []uint32{1, 1}
	for len(fib) < 40 {
		fib = append(fib, fib[len(fib)-1]+fib[len(fib)-2])
	}
	hists = append(hists, fib)
	for i, h := range hists {
		var w bitWriter
		w.u16(uint32(len(h) - 1))
		e := writePrefixCode(&w, h)
		var syms []uint32
		for s, n := range h {
			if n != 0 {
				syms = append(syms, uint32(s))
				if e.lengths != nil {
					w.u(uint(e.lengths[s]), uint64(e.codes[s]))
				}
			}
		}
		r := newBitReader(w.b)
		codes := readPrefixCodes(r, 1)
		if r.err != nil {
			t.Fatalf("histogram %d: %v", i, r.err)
		}
		for _, s := range syms {
			if got := codes[0].decode(r); got != s {
				t.Fatalf("histogram %d: symbol %d read as %d", i, s, got)
			}
		}
		if r.err != nil {
			t.Fatalf("histogram %d: %v", i, r.err)
		}
		for s, l := range e.lengths {
			if l > maxPrefixBits {
				t.Errorf("histogram %d: symbol %d of length %d", i, s, l)
			}
		}
	}
}
