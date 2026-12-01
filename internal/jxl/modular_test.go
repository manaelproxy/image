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
	"errors"
	"image"
	"io"
	"math"
	"slices"
	"testing"
)

// testNode is a node of an MA tree for the tests: a decision on property
// at split, or with property -1 a leaf with a predictor, an offset and
// the multiplier (mulBits + 1) << mulLog. Trees are given in the order
// they are coded, breadth first.
type testNode struct {
	property         int
	split            int32
	predictor        uint32
	offset           int32
	mulLog, mulBits  uint32
	rawProperty      uint32 // if not 0, coded as the property instead
	rawPredictorCode bool   // code predictor as it is, even if invalid
}

// leaf returns a leaf with predictor p and multiplier 1.
func leaf(p uint32) testNode { return testNode{property: -1, predictor: p} }

// split returns a decision on property p at v.
func split(p int, v int32) testNode { return testNode{property: p, split: v} }

// treeSymbols returns the symbols that code nodes.
func treeSymbols(nodes []testNode) []entropySymbol {
	var syms []entropySymbol
	for _, n := range nodes {
		prop := uint32(n.property + 1)
		if n.rawProperty != 0 {
			prop = n.rawProperty
		}
		syms = append(syms, entropySymbol{treePropertyContext, prop})
		if n.property >= 0 || n.rawProperty != 0 {
			syms = append(syms, entropySymbol{treeSplitValContext, packSigned(n.split)})
			continue
		}
		syms = append(syms,
			entropySymbol{treePredictorContext, n.predictor},
			entropySymbol{treeOffsetContext, packSigned(n.offset)},
			entropySymbol{treeMultiplierLogContext, n.mulLog},
			entropySymbol{treeMultiplierBitsContext, n.mulBits},
		)
	}
	return syms
}

// residual is a residual decoded in the context of a leaf.
type residual struct {
	leaf  uint32
	value int32
}

// writeWPHeader writes h, or the all_default bit for nil.
func (w *bitWriter) wpHeader(h *wpHeader) {
	w.bool(h == nil)
	if h == nil {
		return
	}
	for _, p := range []int64{h.p1C, h.p2C, h.p3Ca, h.p3Cb, h.p3Cc, h.p3Cd, h.p3Ce} {
		w.u(5, uint64(p))
	}
	for _, v := range h.w {
		w.u(4, uint64(v))
	}
}

// modularStream writes a Modular stream with a local tree of nodes and
// the residuals given, with the parameters wp of the self-correcting
// predictor, or the default ones for nil.
func (w *bitWriter) modularStream(t testing.TB, wp *wpHeader, nodes []testNode, res []residual, distanceMultiplier uint32) {
	t.Helper()
	w.transformedStream(t, wp, nil, nodes, res, distanceMultiplier)
}

// transformedStream writes a Modular stream as modularStream does, with
// the transforms ts.
func (w *bitWriter) transformedStream(t testing.TB, wp *wpHeader, ts []transform, nodes []testNode, res []residual, distanceMultiplier uint32) {
	t.Helper()
	w.bool(false) // use_global_tree
	w.wpHeader(wp)
	w.u32(numTransformsDist, uint32(len(ts)))
	for _, tr := range ts {
		w.modularTransform(tr)
	}
	if err := writeEntropyStream(w, numTreeContexts, treeSymbols(nodes), entropyOptions{}); err != nil {
		t.Fatal(err)
	}
	leaves := 0
	for _, n := range nodes {
		if n.property < 0 && n.rawProperty == 0 {
			leaves++
		}
	}
	leaves = max(leaves, 1)
	syms := make([]entropySymbol, len(res))
	for i, r := range res {
		syms[i] = entropySymbol{r.leaf, packSigned(r.value)}
	}
	if err := writeEntropyStream(w, leaves, syms, entropyOptions{lz77: true, distanceMultiplier: distanceMultiplier}); err != nil {
		t.Fatal(err)
	}
}

// decodeStream decodes a stream of channels of the given sizes, with no
// global tree.
func decodeStream(b []byte, sizes ...image.Point) ([]Channel, error) {
	chans := make([]Channel, len(sizes))
	for i, s := range sizes {
		chans[i].Width, chans[i].Height = s.X, s.Y
	}
	r := newBitReader(b)
	m := newModularImage(chans, 8)
	h := decodeModular(r, m, 0, 1024, nil, nil)
	if r.err == nil {
		m.undoAll(r, h.transforms, &h.wp)
	}
	return m.chans, r.err
}

// residuals returns the residuals vs, all in the context of leaf.
func residuals(leaf uint32, vs ...int32) []residual {
	res := make([]residual, len(vs))
	for i, v := range vs {
		res[i] = residual{leaf, v}
	}
	return res
}

func TestDecodeModularStream(t *testing.T) {
	// A tree that splits on the channel: channel 0 takes the leaf on the
	// right, with predictor 0, offset 1 and multiplier 2; channel 1 the
	// leaf on the left, which predicts W.
	nodes := []testNode{
		split(0, 0),
		leaf(predictorW),
		{property: -1, predictor: predictorZero, offset: 1, mulLog: 1},
	}
	res := append(residuals(1, 0, 1, -1, 2, -2, 3), residuals(0, 5, 1, 1, -2, 0, 0)...)
	var w bitWriter
	w.modularStream(t, nil, nodes, res, 0)
	chans, err := decodeStream(w.b, image.Pt(3, 2), image.Pt(3, 2))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]int32{
		{1, 3, -1, 5, -3, 7},
		// W is 0 at the origin and N on the first column.
		{5, 6, 7, 3, 3, 3},
	}
	for i, c := range chans {
		if !slices.Equal(c.Pix, want[i]) {
			t.Errorf("channel %d: %v, want %v", i, c.Pix, want[i])
		}
	}
}

func TestDecodeModularProperties(t *testing.T) {
	// The columns x > 1 take the leaf that predicts NW + 100, the others
	// the leaf that predicts N; on the first row, N is W.
	nodes := []testNode{
		split(3, 1),
		{property: -1, predictor: predictorNW, offset: 100},
		leaf(predictorN),
	}
	var res []residual
	for range 2 {
		res = append(res, residuals(1, 3, 1)...)
		res = append(res, residuals(0, 2, 4)...)
	}
	var w bitWriter
	w.modularStream(t, nil, nodes, res, 0)
	chans, err := decodeStream(w.b, image.Pt(4, 2))
	if err != nil {
		t.Fatal(err)
	}
	// Row 0: 3, then 3 + 1, then NW = W = 4 for x = 2, plus 100 and 2,
	// then 106 + 100 + 4. Row 1: N + 3, N + 1, NW + 102, NW + 104.
	want := []int32{3, 4, 106, 210, 6, 5, 106, 210}
	if !slices.Equal(chans[0].Pix, want) {
		t.Errorf("samples %v, want %v", chans[0].Pix, want)
	}
}

func TestDecodeModularEmptyChannels(t *testing.T) {
	// Empty channels are skipped, and a stream of no samples ends after
	// its header, without a tree.
	var w bitWriter
	w.bool(false)
	w.wpHeader(nil)
	w.u32(numTransformsDist, 0)
	chans, err := decodeStream(w.b, image.Pt(0, 3), image.Pt(2, 0))
	if err != nil || chans[0].Pix != nil || chans[1].Pix != nil {
		t.Fatalf("decoded %v, %v", chans, err)
	}

	var w2 bitWriter
	w2.modularStream(t, nil, []testNode{leaf(predictorN)}, residuals(0, 7, -2), 0)
	chans, err = decodeStream(w2.b, image.Pt(0, 0), image.Pt(1, 2))
	if err != nil || !slices.Equal(chans[1].Pix, []int32{7, 5}) {
		t.Fatalf("decoded %v, %v", chans, err)
	}
}

func TestDecodeModularReferences(t *testing.T) {
	// Channels 0 and 1 test property 17, the value of the nearest
	// earlier channel of their size at their position, and channel 2
	// property 21, which channel 0 gives to channel 1 but nothing gives
	// to channel 2, of another size; the properties of a missing channel
	// are 0.
	var w bitWriter
	w.modularStream(t, nil, []testNode{
		split(0, 1),
		split(21, 0), split(17, 10),
		{property: -1, predictor: predictorZero, offset: 2000}, leaf(predictorZero),
		{property: -1, predictor: predictorZero, offset: 1000}, leaf(predictorZero),
	}, []residual{
		// Channel 0, 2 × 2: no channel before it, so the last leaf.
		{3, 5}, {3, 20}, {3, 7}, {3, 30},
		// Channel 1, 2 × 2: channel 0 is above 10 at 1 and 3.
		{3, 1}, {2, 1}, {3, 1}, {2, 1},
		// Channel 2, 1 × 1.
		{1, 9},
	}, 0)
	chans, err := decodeStream(w.b, image.Pt(2, 2), image.Pt(2, 2), image.Pt(1, 1))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]int32{{5, 20, 7, 30}, {1, 1001, 1, 1001}, {9}}
	for i, c := range chans {
		if !slices.Equal(c.Pix, want[i]) {
			t.Errorf("channel %d: %v, want %v", i, c.Pix, want[i])
		}
	}
}

func TestDecodeModularLZ77(t *testing.T) {
	// A long run of equal residuals, which the encoder codes with LZ77
	// copies at the special distances of a row of the widest channel.
	res := residuals(0, slices.Repeat([]int32{3, 3, 3, -1}, 200)...)
	var w bitWriter
	w.modularStream(t, nil, []testNode{leaf(predictorZero)}, res, 40)
	chans, err := decodeStream(w.b, image.Pt(40, 20))
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range chans[0].Pix {
		if v != res[i].value {
			t.Fatalf("sample %d is %d, want %d", i, v, res[i].value)
		}
	}
}

func TestDecodeModularMalformed(t *testing.T) {
	deep := make([]testNode, 0, 2*maxTreeHeight+1)
	for i := range maxTreeHeight {
		deep = append(deep, split(3, int32(i)), leaf(predictorZero))
	}
	deep = append(deep, leaf(predictorZero))
	// The children of node i are 2i + 1 and 2i + 2: deep is a chain down
	// the left, each decision followed by its leaf on the right.
	for i := range deep {
		if i%2 == 0 && i < len(deep)-1 {
			deep[i].split = int32(i / 2)
		}
	}
	tests := []struct {
		name  string
		nodes []testNode
		want  string
	}{
		{"property 256", []testNode{{property: -1, rawProperty: 257}}, "format"},
		{"predictor 14", []testNode{leaf(numPredictors)}, "format"},
		{"multiplier shift 31", []testNode{{property: -1, mulLog: 31}}, "format"},
		{"multiplier of 2^31", []testNode{{property: -1, mulLog: 1, mulBits: 1<<30 - 1}}, "format"},
		{"unreachable split", []testNode{split(3, 5), split(3, 4), leaf(0), leaf(0), leaf(0)}, "format"},
		{"split at the largest value", []testNode{split(3, math.MaxInt32), leaf(0), leaf(0)}, "format"},
		{"tree too deep", deep, "format"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w bitWriter
			w.modularStream(t, nil, tt.nodes, residuals(0, 0), 0)
			_, err := decodeStream(w.b, image.Pt(1, 1))
			if k := errorKind(err); k != tt.want {
				t.Fatalf("returned %v, want a %s error", err, tt.want)
			}
		})
	}

	t.Run("split within range", func(t *testing.T) {
		// The same property tested again, on a value it can still take.
		var w bitWriter
		w.modularStream(t, nil, []testNode{split(3, 5), split(3, 6), leaf(0), leaf(0), leaf(0)}, residuals(1, 4), 0)
		if _, err := decodeStream(w.b, image.Pt(1, 1)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("tree larger than the stream allows", func(t *testing.T) {
		// A local tree of a stream of 1 sample has at most 1025 nodes.
		var nodes []testNode
		for range 513 {
			nodes = append(nodes, split(4, 0))
		}
		for i := range nodes {
			nodes[i].split = int32(i)
		}
		for range 514 {
			nodes = append(nodes, leaf(0))
		}
		var w bitWriter
		w.modularStream(t, nil, nodes, residuals(0, 0), 0)
		if _, err := decodeStream(w.b, image.Pt(1, 1)); errorKind(err) != "format" {
			t.Fatalf("returned %v", err)
		}
	})

	t.Run("global tree missing", func(t *testing.T) {
		var w bitWriter
		w.bool(true)
		w.wpHeader(nil)
		w.u32(numTransformsDist, 0)
		if _, err := decodeStream(w.b, image.Pt(1, 1)); errorKind(err) != "format" {
			t.Fatalf("returned %v", err)
		}
	})

	t.Run("truncated", func(t *testing.T) {
		var w bitWriter
		w.modularStream(t, nil, []testNode{split(3, 2), leaf(predictorGradient), leaf(predictorWeighted)},
			residuals(1, slices.Repeat([]int32{1, -7, 30, 2, 9}, 30)...), 0)
		for n := range len(w.b) {
			if _, err := decodeStream(w.b[:n], image.Pt(10, 15)); !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("%d of %d bytes: returned %v", n, len(w.b), err)
			}
		}
	})
}

func TestPredictors(t *testing.T) {
	nb := neighbourhood{w: 10, n: 20, nw: 15, ne: 30, ww: 4, nn: 25, nee: 41}
	want := [numPredictors]int64{
		predictorZero:     0,
		predictorW:        10,
		predictorN:        20,
		predictorAvgWN:    15,
		predictorSelect:   20, // |N - NW| = |W - NW|
		predictorGradient: 15,
		predictorWeighted: -77,
		predictorNE:       30,
		predictorNW:       15,
		predictorWW:       4,
		predictorAvgWNW:   12,
		predictorAvgNNW:   17,
		predictorAvgNNE:   25,
		predictorAvgAll:   17, // 283 / 16
	}
	for p, v := range want {
		if got := nb.predict(uint8(p), -77); got != v {
			t.Errorf("predictor %d: %d, want %d", p, got, v)
		}
	}

	// Averages round toward zero.
	neg := neighbourhood{w: -3, n: 0, nw: -6, ne: -4, ww: -1, nn: 0, nee: -1}
	for p, v := range map[uint8]int64{
		predictorAvgWN:  -1,
		predictorAvgWNW: -4,
		predictorAvgNNE: -2,
		// (0 - 0 - 21 - 1 - 1 - 12 + 8) / 16 = -27 / 16.
		predictorAvgAll: -1,
	} {
		if got := neg.predict(p, 0); got != v {
			t.Errorf("predictor %d of %+v: %d, want %d", p, neg, got, v)
		}
	}

	// Select takes W when N is nearer NW than W is.
	if got := (&neighbourhood{w: 10, n: 20, nw: 19}).predict(predictorSelect, 0); got != 10 {
		t.Errorf("Select: %d, want 10", got)
	}
	for _, tt := range []struct{ w, n, nw, want int32 }{
		{10, 20, 15, 15},
		{10, 20, 5, 20},
		{10, 20, 25, 10},
		{20, 10, 25, 10},
		{math.MaxInt32, math.MaxInt32, math.MaxInt32, math.MaxInt32},
		{math.MinInt32, math.MaxInt32, 0, -1},
	} {
		if got := clampedGradient(tt.w, tt.n, tt.nw); got != tt.want {
			t.Errorf("clampedGradient(%d, %d, %d) = %d, want %d", tt.w, tt.n, tt.nw, got, tt.want)
		}
	}
}

func TestNeighbours(t *testing.T) {
	// A channel of 3 × 3 whose samples are 1 to 9.
	pix := []int32{1, 2, 3, 4, 5, 6, 7, 8, 9}
	rows := func(y int) (row, above, above2 []int32) {
		row = pix[3*y : 3*y+3]
		if y > 0 {
			above = pix[3*y-3 : 3*y]
		}
		if y > 1 {
			above2 = pix[3*y-6 : 3*y-3]
		}
		return
	}
	for _, tt := range []struct {
		x, y int
		want neighbourhood
	}{
		{0, 0, neighbourhood{}},
		{1, 0, neighbourhood{w: 1, n: 1, nw: 1, ne: 1, ww: 1, nn: 1, nee: 1}},
		{2, 0, neighbourhood{w: 2, n: 2, nw: 2, ne: 2, ww: 1, nn: 2, nee: 2}},
		{0, 1, neighbourhood{w: 1, n: 1, nw: 1, ne: 2, ww: 1, nn: 1, nee: 3}},
		{1, 1, neighbourhood{w: 4, n: 2, nw: 1, ne: 3, ww: 4, nn: 2, nee: 3}},
		{2, 2, neighbourhood{w: 8, n: 6, nw: 5, ne: 6, ww: 7, nn: 3, nee: 6}},
	} {
		row, above, above2 := rows(tt.y)
		if got := neighbours(row, above, above2, tt.x, tt.y, 3); got != tt.want {
			t.Errorf("(%d, %d): %+v, want %+v", tt.x, tt.y, got, tt.want)
		}
	}
}
