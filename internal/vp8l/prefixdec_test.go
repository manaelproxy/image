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
	"errors"
	"fmt"
	"testing"
)

// TestPrefixDecoder checks the two-level decoding tables against the
// canonical codes that the encoder writes, for codes up to the longest
// length and the largest alphabet.
func TestPrefixDecoder(t *testing.T) {
	for _, n := range []int{2, 3, 19, 40, 256, maxAlphabetSize} {
		for _, skew := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("symbols%d-skew%d", n, skew), func(t *testing.T) {
				// Counts that fall off geometrically give long codes.
				counts := make([]uint32, n)
				for i := range counts {
					counts[i] = 1 + uint32(1<<30>>min(30, i*skew))
				}
				c := buildPrefixCode(counts, maxCodeLength)
				w := &bitWriter{}
				for s := range n {
					c.writeSymbol(w, s)
				}
				for s := n - 1; s >= 0; s-- {
					c.writeSymbol(w, s)
				}
				var dec prefixDecoder
				sorted := make([]uint16, n)
				budget := 1 << 20
				if err := buildDecoder(c.lengths, &dec, sorted, &budget); err != nil {
					t.Fatal(err)
				}
				br := &bitReader{data: w.bytes()}
				for k := range 2 * n {
					want := k
					if k >= n {
						want = 2*n - 1 - k
					}
					if got := br.readSymbol(&dec); int(got) != want {
						t.Fatalf("symbol %d decoded as %d", want, got)
					}
				}
				if br.overrun() {
					t.Error("read past the end")
				}
			})
		}
	}
}

// TestPrefixDecoderBudget checks that a table larger than the remaining
// budget is refused with an UnsupportedError, and that the budget is
// charged.
func TestPrefixDecoderBudget(t *testing.T) {
	lengths := make([]uint8, 256)
	for i := range lengths {
		lengths[i] = 8
	}
	sorted := make([]uint16, 256)
	budget := 255
	var c prefixDecoder
	var ue UnsupportedError
	if err := buildDecoder(lengths, &c, sorted, &budget); !errors.As(err, &ue) {
		t.Errorf("buildDecoder within a budget of 255: %v, want an UnsupportedError", err)
	}
	budget = 300
	if err := buildDecoder(lengths, &c, sorted, &budget); err != nil || budget != 300-256 {
		t.Errorf("buildDecoder within a budget of 300: %v, budget left %d", err, budget)
	}
}
