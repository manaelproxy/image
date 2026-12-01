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

package vp8l

import (
	"math"
	"testing"
)

func TestLog2Count(t *testing.T) {
	tab := log2Table()
	for _, x := range []uint32{1, 2, 3, log2TableSize - 1, log2TableSize, log2TableSize + 1, 12345, 1<<20 - 1, 1 << 20, 1<<28 + 12345, math.MaxUint32} {
		got, want := log2Count(tab, x), math.Log2(float64(x))
		if d := want - got; d < 0 || d > 1e-3 {
			t.Errorf("log2Count(%d) = %v, want %v", x, got, want)
		}
	}
}

func TestEntropyBits(t *testing.T) {
	for _, c := range []struct {
		h    []uint32
		want float64
	}{
		{nil, 0},
		{[]uint32{0, 0}, 0},
		{[]uint32{0, 7, 0}, 0},
		{[]uint32{1, 1, 1, 1}, 8},
		{[]uint32{2, 1, 1}, 6},
		{[]uint32{3, 1}, 4*2 - 3*math.Log2(3)},
	} {
		if got := entropyBits(c.h); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("entropyBits(%v) = %v, want %v", c.h, got, c.want)
		}
	}
	// A histogram of one value takes exactly no bits, however large its
	// count, so that a constant channel ties with leaving it alone.
	for _, n := range []uint32{1, 3, log2TableSize + 7, 1<<20 + 3, 1<<28 - 1} {
		h := make([]uint32, 256)
		h[0x7b] = n
		if got := entropyBits(h); got != 0 {
			t.Errorf("entropyBits of %d copies of one value = %v, want 0", n, got)
		}
	}
}

// TestSymbolModel checks that a model counts on from its prior and leaves
// the prior out of its estimate.
func TestSymbolModel(t *testing.T) {
	tab := log2Table()
	m := newSymbolModel(residualPrior())
	if m.counts[0] != 1<<priorBits || m.counts[1] != 1<<(priorBits-1) || m.counts[0xff] != 1<<(priorBits-1) || m.counts[0x80] != 1 {
		t.Fatalf("prior: %v", m.counts)
	}
	for _, v := range []int{5, 5, 5, 9} {
		m.add(tab, v)
	}
	if want := math.Log2(float64(1 + 3)); m.log2[5] != want {
		t.Errorf("log2[5] = %v, want %v", m.log2[5], want)
	}
	if got, want := m.bits(), entropyBits([]uint32{3, 1}); math.Abs(got-want) > 1e-9 {
		t.Errorf("bits() = %v, want %v", got, want)
	}
}
