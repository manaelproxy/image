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

package av1

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestProbCost checks the cost of a probability against −log2 at every
// probability a CDF can give, and that it never grows with the
// probability.
func TestProbCost(t *testing.T) {
	for _, tc := range []struct{ p, cost uint32 }{{32768, 0}, {16384, costScale}, {8192, 2 * costScale}, {1, 15 * costScale}} {
		if got := probCost(tc.p); got != tc.cost {
			t.Errorf("probCost(%d) = %d, want %d", tc.p, got, tc.cost)
		}
	}
	prev := uint32(math.MaxUint32)
	for p := uint32(1); p <= 32768; p++ {
		got := probCost(p)
		want := -math.Log2(float64(p)/32768) * costScale
		// The leading 8 bits leave out up to log2(1 + 1/128) of a bit.
		if d := float64(got) - want; d < -0.5 || d > math.Log2(1+1.0/128)*costScale+0.5 {
			t.Fatalf("probCost(%d) = %d, want about %.2f", p, got, want)
		}
		if got > prev {
			t.Fatalf("probCost(%d) = %d, more than %d for %d", p, got, prev, p-1)
		}
		prev = got
	}
}

// TestSymbolCostEncoder checks that the costs of a run of symbols add up
// to about the length the symbol encoder codes them in, for CDFs that do
// not adapt.
func TestSymbolCostEncoder(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	cdfs := [][]uint16{
		defaultCDFs.skip[0][:],
		defaultCDFs.intraFrameYMode[0][0][:],
		defaultCDFs.angleDelta[3][:],
		defaultCDFs.partitionW64[1][:],
		defaultCoeffCDFs[2].coeffBase[1][0][5][:],
	}
	for _, cdf := range cdfs {
		var e symbolEncoder
		e.init(true)
		var cost uint64
		n := len(cdf) - 1
		for range 20000 {
			// Draw symbols with the distribution of the CDF, so that the
			// cost is the entropy the coder approaches.
			u := uint16(r.IntN(32768))
			v := 0
			for v < n-1 && cdf[v] <= u {
				v++
			}
			cost += uint64(symbolCost(cdf, v))
			e.writeSymbol(v, cdf)
		}
		got := float64(8 * len(e.finish()))
		want := float64(cost) / costScale
		if math.Abs(got-want) > 0.01*want+32 {
			t.Errorf("CDF %v: %.0f bits coded, %.0f estimated", cdf, got, want)
		}
	}
}
