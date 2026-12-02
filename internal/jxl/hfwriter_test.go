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
	"math/bits"
	"testing"
)

// testHF is what the HfGlobal section and the groups of a testVarDCT
// code. The groups code the values of their symbols as they are given,
// so that a test gives the number of non-zero coefficients of each
// channel of each varblock and the coefficients that follow, packed
// with packSigned, in the order that the decoder reads them.
type testHF struct {
	// quantTables writes the quantisation tables after the all_default
	// bit, which is set for nil.
	quantTables func(w *bitWriter)
	// numHistograms is the number of sets of histograms, at least 1, and
	// numContexts the contexts of the block context map, 15 by default.
	numHistograms int
	numContexts   int
	passes        []testHFPass
}

// testHFPass is what HfGlobal and the groups code of a pass.
type testHFPass struct {
	// orders writes the coefficient orders, or the empty set for nil.
	orders func(w *bitWriter)
	// code is the entropy code of the coefficients, or for nil hfCode.
	code   *testCode
	groups []testHFGroup
}

// testHFGroup is what a group codes in a pass: the set of histograms it
// selects and its symbols. A symbol of syms is coded in the cluster it
// gives; values are coded in cluster 0, after syms.
type testHFGroup struct {
	set    uint32
	syms   []testSymbol
	values []uint32
}

// hfCode returns an entropy code of prefix codes of one cluster for
// numContexts contexts, in which every value can be coded: a value below
// 16 is its own token, and a larger one has a token of its number of
// bits.
func hfCode(numContexts int) *testCode {
	return &testCode{
		contextMap: make([]uint8, numContexts),
		prefix:     true,
		configs:    []hybridUint{{splitExponent: 4}},
	}
}

// sections returns the HfGlobal section of hf and the section of each
// group of each pass, for a frame of dimensions d and the given number
// of passes.
func (hf *testHF) sections(t testing.TB, d *FrameDimensions, passes uint32) []*bitWriter {
	t.Helper()
	if len(hf.passes) != int(passes) {
		t.Fatalf("%d passes for a frame of %d", len(hf.passes), passes)
	}
	numContexts := hf.numContexts
	if numContexts == 0 {
		numContexts = 15
	}
	contexts := hf.numHistograms * numContexts * (numNonZeroContexts + numCoeffContexts)
	var g bitWriter
	g.bool(hf.quantTables == nil)
	if hf.quantTables != nil {
		hf.quantTables(&g)
	}
	g.u(uint(bits.Len64(d.NumGroups()-1)), uint64(hf.numHistograms-1))
	codes := make([]*testCode, len(hf.passes))
	for p, pass := range hf.passes {
		if pass.orders != nil {
			pass.orders(&g)
		} else {
			g.u32(orderDist, 0)
		}
		codes[p] = pass.code
		if codes[p] == nil {
			codes[p] = hfCode(contexts)
		}
		g.entropyCode(codes[p])
	}
	out := []*bitWriter{&g}
	for p, pass := range hf.passes {
		if len(pass.groups) != int(d.NumGroups()) {
			t.Fatalf("pass %d of %d groups for a frame of %d", p, len(pass.groups), d.NumGroups())
		}
		for _, grp := range pass.groups {
			var w bitWriter
			if n := bits.Len(uint(hf.numHistograms - 1)); n > 0 {
				w.u(uint(n), uint64(grp.set))
			}
			syms := append([]testSymbol(nil), grp.syms...)
			for _, v := range grp.values {
				syms = append(syms, testSymbol{value: v})
			}
			w.symbols(codes[p], syms)
			out = append(out, &w)
		}
	}
	return out
}

// lehmerOrders returns a writer of the coefficient orders of a pass that
// permutes the orders of the set used, each channel of each by the
// Lehmer code that codes gives it, the number of its numbers given after
// the lowest frequencies and then the numbers, all in one stream of
// hfCode.
func lehmerOrders(used uint32, codes ...[]uint32) func(w *bitWriter) {
	return func(w *bitWriter) {
		w.u32(orderDist, used)
		c := hfCode(permutationContexts)
		w.entropyCode(c)
		var syms []testSymbol
		for _, code := range codes {
			for _, v := range code {
				syms = append(syms, testSymbol{value: v})
			}
		}
		w.symbols(c, syms)
	}
}
