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
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"testing"
)

// modularTransform writes t as readTransform reads it.
func (w *bitWriter) modularTransform(t transform) {
	w.u32([4]dist{val(transformRCT), val(transformPalette), val(transformSqueeze), val(transformInvalid)}, t.id)
	switch t.id {
	case transformRCT:
		w.u32(beginCDist, t.beginC)
		w.u32([4]dist{val(6), bitsOffset(2, 0), bitsOffset(4, 2), bitsOffset(6, 10)}, t.rctType)
	case transformPalette:
		w.u32(beginCDist, t.beginC)
		w.u32([4]dist{val(1), val(3), val(4), bitsOffset(13, 1)}, t.numC)
		w.u32([4]dist{bitsOffset(8, 0), bitsOffset(10, 256), bitsOffset(12, 1280), bitsOffset(16, 5376)}, t.nbColors)
		w.u32([4]dist{val(0), bitsOffset(8, 1), bitsOffset(10, 257), bitsOffset(16, 1281)}, t.nbDeltas)
		w.u(4, uint64(t.predictor))
	case transformSqueeze:
		w.u32([4]dist{val(0), bitsOffset(4, 1), bitsOffset(6, 9), bitsOffset(8, 41)}, uint32(len(t.squeezes)))
		for _, s := range t.squeezes {
			w.bool(s.horizontal)
			w.bool(s.inPlace)
			w.u32(beginCDist, s.beginC)
			w.u32([4]dist{val(1), val(2), val(3), bitsOffset(4, 4)}, s.numC)
		}
	}
}

// codedStream writes a Modular stream with the transforms ts whose
// channels, after the transforms, are coded: a tree of one leaf that
// predicts 0, so that the residuals are the samples.
func codedStream(t testing.TB, ts []transform, coded []Channel) []byte {
	t.Helper()
	var res []residual
	widest := 0
	for _, c := range coded {
		if c.Width != 0 && c.Height != 0 {
			res = append(res, residuals(0, c.Pix...)...)
			widest = max(widest, c.Width)
		}
	}
	var w bitWriter
	w.transformedStream(t, nil, ts, []testNode{leaf(predictorZero)}, res, uint32(widest))
	return w.b
}

// decodeTransformed decodes stream b of channels of the sizes of chans at
// bitDepth, with groups of groupDim, and undoes its transforms.
func decodeTransformed(b []byte, chans []Channel, bitDepth, groupDim int) ([]Channel, error) {
	in := make([]Channel, len(chans))
	for i, c := range chans {
		in[i] = Channel{Width: c.Width, Height: c.Height, HShift: c.HShift, VShift: c.VShift}
	}
	r := newBitReader(b)
	m := newModularImage(in, bitDepth)
	h := decodeModular(r, m, 0, groupDim, nil, nil)
	if r.err == nil {
		m.undoAll(r, h.transforms, &h.wp)
	}
	return m.chans, r.err
}

// randomChannels returns n channels of w × h samples in [lo, hi).
func randomChannels(rng *rand.Rand, n, w, h int, lo, hi int32) []Channel {
	chans := make([]Channel, n)
	for i := range chans {
		chans[i] = Channel{Width: w, Height: h, Pix: make([]int32, w*h)}
		for j := range chans[i].Pix {
			chans[i].Pix[j] = lo + rng.Int32N(hi-lo)
		}
	}
	return chans
}

// checkChannels compares the channels got with want, their samples and
// sizes.
func checkChannels(t *testing.T, got, want []Channel) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d channels, want %d", len(got), len(want))
	}
	for i := range got {
		g, w := got[i], want[i]
		if g.Width != w.Width || g.Height != w.Height || g.HShift != w.HShift || g.VShift != w.VShift {
			t.Fatalf("channel %d of %d×%d shifted by %d, %d; want %d×%d shifted by %d, %d",
				i, g.Width, g.Height, g.HShift, g.VShift, w.Width, w.Height, w.HShift, w.VShift)
		}
		if !slices.Equal(g.Pix, w.Pix) && (len(g.Pix) != 0 || len(w.Pix) != 0) {
			t.Fatalf("channel %d: %v, want %v", i, g.Pix, w.Pix)
		}
	}
}

// forwardRCT applies RCT rctType to the three channels from b, as
// Section 5.1.1 defines it: the permutation rctType / 7 of R, G and B,
// RGB, GBR, BRG, RBG, GRB or BGR, gives A, B and C, which are then
// transformed by rctType % 7.
func forwardRCT(chans []Channel, b, rctType int) []Channel {
	perms := [6][3]int{{0, 1, 2}, {1, 2, 0}, {2, 0, 1}, {0, 2, 1}, {1, 0, 2}, {2, 1, 0}}
	p := perms[rctType/7]
	out := slices.Clone(chans)
	for k := range 3 {
		out[b+k].Pix = make([]int32, len(chans[b].Pix))
	}
	for i := range chans[b].Pix {
		a, bb, c := chans[b+p[0]].Pix[i], chans[b+p[1]].Pix[i], chans[b+p[2]].Pix[i]
		switch rctType % 7 {
		case 1:
			c -= a
		case 2:
			bb -= a
		case 3:
			bb, c = bb-a, c-a
		case 4:
			bb -= (a + c) >> 1
		case 5:
			bb, c = bb-(a+c)>>1, c-a
		case 6:
			t := c + (a-c)>>1
			a, bb, c = t+(bb-t)>>1, a-c, bb-t
		}
		out[b].Pix[i], out[b+1].Pix[i], out[b+2].Pix[i] = a, bb, c
	}
	return out
}

func TestDecodeModularRCT(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for rctType := range numRCTTypes {
		for _, b := range []int{0, 1} {
			t.Run(fmt.Sprintf("type %d from channel %d", rctType, b), func(t *testing.T) {
				chans := randomChannels(rng, 4, 5, 3, -300, 300)
				ts := []transform{{id: transformRCT, beginC: uint32(b), rctType: uint32(rctType)}}
				got, err := decodeTransformed(codedStream(t, ts, forwardRCT(chans, b, rctType)), chans, 8, 1024)
				if err != nil {
					t.Fatal(err)
				}
				checkChannels(t, got, chans)
			})
		}
	}
}

// forwardPalette returns the channels after a palette of the channels
// from b: the meta-channel pal of len(pal) / n columns and n rows first,
// and the indices idx in place of the n channels.
func forwardPalette(chans []Channel, b, n int, pal, idx []int32) []Channel {
	out := []Channel{{Width: len(pal) / n, Height: n, HShift: -1, VShift: -1, Pix: pal}}
	out = append(out, chans[:b]...)
	ic := chans[b]
	ic.Pix = idx
	out = append(out, ic)
	return append(out, chans[b+n:]...)
}

func TestDecodeModularPalette(t *testing.T) {
	// Three channels of 4 × 3 and a fourth, from explicit colours, the
	// implicit cubes and the implicit delta entries, which are absolute
	// values without a predictor.
	pal := []int32{
		10, 20, 30, // channel 0 of the colours 0 to 2
		11, 21, 31,
		12, 22, 32,
		13, 23, 33,
	}
	small := func(r, g, b int32) int32 { return 3 + r + 4*g + 16*b }
	large := func(r, g, b int32) int32 { return 3 + 64 + r + 5*g + 25*b }
	idx := []int32{0, 1, 2, small(0, 1, 2), small(3, 0, 1), large(0, 1, 2), large(4, 3, 0), -1, -2, -3, -4, -5}
	want := [][]int32{
		{10, 20, 30, 32, 223, 0, 255, 0, 4, -4, 11, -11},
		{11, 21, 31, 95, 32, 63, 191, 0, 4, -4, 0, 0},
		{12, 22, 32, 159, 95, 127, 0, 0, 4, -4, 0, 0},
		{13, 23, 33, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	}
	chans := make([]Channel, 5)
	for i := range chans {
		chans[i] = Channel{Width: 4, Height: 3, Pix: make([]int32, 12)}
	}
	chans[0].Pix = slices.Repeat([]int32{7}, 12)
	for i := range want {
		chans[1+i].Pix = want[i]
	}
	ts := []transform{{id: transformPalette, beginC: 1, numC: 4, nbColors: 3}}
	got, err := decodeTransformed(codedStream(t, ts, forwardPalette(chans, 1, 4, pal, idx)), chans, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)

	// At 10 bits, the implicit colours are scaled to 1023, and the delta
	// entries by 4.
	want10 := [][]int32{
		{10, 20, 30, 128, 895, 0, 1023, 0, 16, -16, 44, -44},
		{11, 21, 31, 383, 128, 255, 767, 0, 16, -16, 0, 0},
		{12, 22, 32, 639, 383, 511, 0, 0, 16, -16, 0, 0},
		{13, 23, 33, 0, 0, 0, 0, 0, 0, 0, 0, 0},
	}
	for i := range want10 {
		chans[1+i].Pix = want10[i]
	}
	got, err = decodeTransformed(codedStream(t, ts, forwardPalette(chans, 1, 4, pal, idx)), chans, 10, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)
}

func TestDecodeModularChannelPalette(t *testing.T) {
	// The indices of a palette of one channel are clamped to its colours.
	chans := []Channel{{Width: 4, Height: 1, Pix: []int32{10, 10, 20, 20}}}
	ts := []transform{{id: transformPalette, numC: 1, nbColors: 2}}
	got, err := decodeTransformed(codedStream(t, ts, forwardPalette(chans, 0, 1, []int32{10, 20}, []int32{-3, 0, 1, 5})), chans, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)

	// With no colours, a negative index is clamped to 0, the first colour
	// of the implicit palette, and any other to -1, the first implicit
	// delta entry, which is 0.
	chans = []Channel{{Width: 3, Height: 1, Pix: []int32{32, 0, 0}}}
	ts = []transform{{id: transformPalette, numC: 1}}
	got, err = decodeTransformed(codedStream(t, ts, forwardPalette(chans, 0, 1, nil, []int32{-7, 0, 9})), chans, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)
}

func TestDecodeModularDeltaPalette(t *testing.T) {
	// A palette of one delta entry, 5, and one colour, 100, whose delta
	// entries are added to W. The implicit delta entry -2 adds 4.
	chans := []Channel{{Width: 4, Height: 2, Pix: []int32{100, 105, 110, 114, 105, 109, 100, 105}}}
	ts := []transform{{id: transformPalette, numC: 1, nbColors: 1, nbDeltas: 1, predictor: predictorW}}
	idx := []int32{1, 0, 0, -2, 0, -2, 1, 0}
	got, err := decodeTransformed(codedStream(t, ts, forwardPalette(chans, 0, 1, []int32{5, 100}, idx)), chans, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)

	// With the self-correcting predictor, a channel of delta entries
	// decodes as a channel whose tree predicts with it, from residuals
	// that are the entries; the predictor follows the colours too.
	rng := rand.New(rand.NewPCG(3, 4))
	const w, h = 9, 7
	deltas := []int32{-9, -2, 0, 3, 11}
	var pix, res []int32
	for range w * h {
		if rng.IntN(4) == 0 {
			pix = append(pix, int32(len(deltas))+rng.Int32N(3))
			continue
		}
		pix = append(pix, rng.Int32N(int32(len(deltas))))
	}
	wp := &wpHeader{p1C: 9, p2C: 21, p3Ca: 3, p3Cb: 14, p3Cc: 2, p3Cd: 6, p3Ce: 1, w: [4]uint32{7, 15, 3, 11}}
	colours := []int32{500, -40, 77}
	palette := append(slices.Clone(deltas), colours...)
	ts = []transform{{id: transformPalette, numC: 1, nbColors: uint32(len(colours)), nbDeltas: uint32(len(deltas)), predictor: predictorWeighted}}
	var sw bitWriter
	var coded []residual
	coded = append(coded, residuals(0, palette...)...)
	coded = append(coded, residuals(0, pix...)...)
	sw.transformedStream(t, wp, ts, []testNode{leaf(predictorZero)}, coded, w)
	got, err = decodeTransformed(sw.b, []Channel{{Width: w, Height: h}}, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	// The samples that a tree predicting with the self-correcting
	// predictor decodes from the differences to its prediction, which
	// are the delta entries and, where a colour is, the colour minus the
	// prediction.
	want := make([]int32, w*h)
	s := newWPState(wp, w)
	for y := range h {
		row := want[y*w : (y+1)*w]
		var above, above2 []int32
		if y > 0 {
			above = want[(y-1)*w : y*w]
		}
		if y > 1 {
			above2 = want[(y-2)*w : (y-1)*w]
		}
		for x := range w {
			n := neighbours(row, above, above2, x, y, w)
			p, _ := s.predict(x, y, n.n, n.w, n.ne, n.nw, n.nn)
			i := pix[y*w+x]
			if int(i) < len(deltas) {
				row[x] = int32(p) + deltas[i]
			} else {
				row[x] = colours[int(i)-len(deltas)]
			}
			res = append(res, row[x]-int32(p))
			s.update(row[x], x, y)
		}
	}
	if !slices.Equal(got[0].Pix, want) {
		t.Fatalf("decoded %v, want %v", got[0].Pix, want)
	}
	var tw bitWriter
	tw.transformedStream(t, wp, nil, []testNode{leaf(predictorWeighted)}, residuals(0, res...), w)
	tree, err := decodeTransformed(tw.b, []Channel{{Width: w, Height: h}}, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tree[0].Pix, want) {
		t.Fatalf("decoded by a tree %v, by a palette %v", tree[0].Pix, want)
	}
}

// forwardSqueezeStep halves c horizontally or vertically, as Section
// 5.1.3 describes: each pair of samples A and B becomes their average,
// rounded up if A > B and down otherwise, and the residual A - B minus
// the tendency term of the sample before the pair, A of this pair's
// average and the next pair's; an unpaired last sample is kept.
func forwardSqueezeStep(c Channel, horizontal bool) (avg, res Channel) {
	avg, res = c, c
	// at returns the sample i of line j along the direction of the step.
	w, h := c.Width, c.Height
	if !horizontal {
		w, h = h, w
	}
	aw, rw := (w+1)/2, w/2
	idx := func(width, i, j int) int {
		if horizontal {
			return j*width + i
		}
		return i*c.Width + j
	}
	if horizontal {
		avg.Width, res.Width = aw, rw
		if c.HShift >= 0 {
			avg.HShift++
		}
	} else {
		avg.Height, res.Height = aw, rw
		if c.VShift >= 0 {
			avg.VShift++
		}
	}
	res.HShift, res.VShift = avg.HShift, avg.VShift
	avg.Pix, res.Pix = make([]int32, aw*h), make([]int32, rw*h)
	for j := range h {
		for i := range aw {
			a := c.Pix[idx(c.Width, 2*i, j)]
			if 2*i+1 == w {
				avg.Pix[idx(aw, i, j)] = a
				continue
			}
			b := c.Pix[idx(c.Width, 2*i+1, j)]
			s := a + b
			if a > b {
				s++
			}
			avg.Pix[idx(aw, i, j)] = s >> 1
		}
		for i := range rw {
			a, b := int64(c.Pix[idx(c.Width, 2*i, j)]), int64(c.Pix[idx(c.Width, 2*i+1, j)])
			mid := int64(avg.Pix[idx(aw, i, j)])
			next, before := mid, mid
			if i+1 < aw {
				next = int64(avg.Pix[idx(aw, i+1, j)])
			}
			if i > 0 {
				before = int64(c.Pix[idx(c.Width, 2*i-1, j)])
			}
			res.Pix[idx(rw, i, j)] = int32(a - b - smoothTendency(before, mid, next))
		}
	}
	return avg, res
}

// forwardSqueeze applies the steps ps to chans, of which the first nbMeta
// are meta-channels: each halves its channels and inserts their
// residuals after them, or after every channel.
func forwardSqueeze(chans []Channel, ps []squeezeParams) []Channel {
	out := slices.Clone(chans)
	for _, p := range ps {
		b, e := int(p.beginC), int(p.beginC+p.numC-1)
		offset := len(out)
		if p.inPlace {
			offset = e + 1
		}
		for c := b; c <= e; c++ {
			avg, res := forwardSqueezeStep(out[c], p.horizontal)
			out[c] = avg
			out = slices.Insert(out, offset+c-b, res)
		}
	}
	return out
}

func TestDecodeModularSqueeze(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	tests := []struct {
		name   string
		w, h   int
		n      int
		params []squeezeParams
	}{
		{"default wide", 20, 11, 3, nil},
		{"default tall", 11, 20, 3, nil},
		{"default one channel", 9, 9, 1, nil},
		{"default chroma of another size", 6, 30, 2, nil},
		{"horizontal odd", 7, 3, 1, []squeezeParams{{horizontal: true, inPlace: true, numC: 1}}},
		{"vertical odd", 3, 7, 1, []squeezeParams{{inPlace: true, numC: 1}}},
		{"width 1", 1, 5, 1, []squeezeParams{{horizontal: true, inPlace: true, numC: 1}, {horizontal: true, inPlace: true, numC: 1}}},
		{"residuals at the end", 9, 6, 3, []squeezeParams{
			{horizontal: true, beginC: 1, numC: 2}, {beginC: 0, numC: 3}, {horizontal: true, inPlace: true, beginC: 5, numC: 1},
		}},
		{"residuals squeezed", 16, 16, 1, []squeezeParams{
			{horizontal: true, inPlace: true, numC: 1}, {inPlace: true, beginC: 1, numC: 1}, {inPlace: true, numC: 3},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chans := randomChannels(rng, tt.n, tt.w, tt.h, -500, 500)
			// Smooth areas, where the tendency term is not 0.
			for i := range chans[0].Pix {
				if i%3 != 0 {
					chans[0].Pix[i] = int32(i%tt.w*7 + i/tt.w*3)
				}
			}
			ts := []transform{{id: transformSqueeze, squeezes: tt.params}}
			params := tt.params
			if params == nil {
				m := newModularImage(slices.Clone(chans), 8)
				params = m.defaultSqueezes()
			}
			got, err := decodeTransformed(codedStream(t, ts, forwardSqueeze(chans, params)), chans, 8, 1024)
			if err != nil {
				t.Fatal(err)
			}
			checkChannels(t, got, chans)
		})
	}
}

func TestDefaultSqueezes(t *testing.T) {
	h := func(b, n uint32, inPlace bool) squeezeParams {
		return squeezeParams{horizontal: true, inPlace: inPlace, beginC: b, numC: n}
	}
	v := func(b, n uint32, inPlace bool) squeezeParams {
		return squeezeParams{inPlace: inPlace, beginC: b, numC: n}
	}
	tests := []struct {
		sizes  []image.Point
		nbMeta int
		want   []squeezeParams
	}{
		// Wide: horizontally first.
		{[]image.Point{{20, 11}, {20, 11}, {20, 11}}, 0, []squeezeParams{h(1, 2, false), v(1, 2, false), h(0, 3, true), v(0, 3, true), h(0, 3, true)}},
		// Tall, or square: vertically first.
		{[]image.Point{{11, 20}, {11, 20}, {11, 20}}, 0, []squeezeParams{h(1, 2, false), v(1, 2, false), v(0, 3, true), h(0, 3, true), v(0, 3, true)}},
		{[]image.Point{{9, 9}}, 0, []squeezeParams{v(0, 1, true), h(0, 1, true)}},
		// Chroma of another size is not squeezed first, and the
		// meta-channels are left alone.
		{[]image.Point{{4, 3}, {9, 4}, {5, 4}, {9, 4}}, 1, []squeezeParams{h(1, 3, true)}},
		{[]image.Point{{8, 8}, {8, 8}}, 0, nil},
	}
	for _, tt := range tests {
		chans := make([]Channel, len(tt.sizes))
		for i, s := range tt.sizes {
			chans[i] = Channel{Width: s.X, Height: s.Y}
		}
		m := newModularImage(chans, 8)
		m.nbMeta = tt.nbMeta
		if got := m.defaultSqueezes(); !slices.Equal(got, tt.want) {
			t.Errorf("%v with %d meta-channels: %v, want %v", tt.sizes, tt.nbMeta, got, tt.want)
		}
	}
}

func TestSmoothTendency(t *testing.T) {
	for _, tt := range []struct{ b, a, n, want int64 }{
		// Increasing: (4b - 3n - a) / 12, rounded to the nearest.
		{0, 10, 20, -6},
		// Decreasing, the same negated.
		{20, 10, 0, 6},
		// Limited so that the samples stay between b and n.
		{10, 10, 40, -1},
		{0, 2, 40, -5},
		{40, 38, 0, 5},
		{0, 30, 31, -2},
		{0, 10, 11, -2},
		// A local extremum, or a step, has no tendency.
		{0, 10, 5, 0},
		{10, 0, 5, 0},
		{-5, -5, -5, 0},
	} {
		if got := smoothTendency(tt.b, tt.a, tt.n); got != tt.want {
			t.Errorf("smoothTendency(%d, %d, %d) = %d, want %d", tt.b, tt.a, tt.n, got, tt.want)
		}
	}
}

func TestDecodeModularMetaChannels(t *testing.T) {
	// A palette of two channels whose meta-channel is squeezed in place,
	// among the meta-channels, and then permuted with its residuals and
	// a palette of its own by an RCT of no transform.
	rng := rand.New(rand.NewPCG(7, 8))
	chans := randomChannels(rng, 2, 6, 5, 0, 4)
	pal := []int32{0, 1, 2, 3, 100, 101, 102, 103}
	idx := make([]int32, 30)
	for i := range idx {
		idx[i] = rng.Int32N(4)
		chans[0].Pix[i], chans[1].Pix[i] = pal[idx[i]], pal[4+idx[i]]
	}
	coded := forwardPalette(chans, 0, 2, pal, idx)
	sq := []squeezeParams{{horizontal: true, inPlace: true, numC: 1}}
	coded = forwardSqueeze(coded, sq)
	// The two meta-channels of 2 × 2, and a palette of one channel of
	// the first, so that three meta-channels of the same size follow.
	inner := []int32{coded[0].Pix[0], coded[0].Pix[1], coded[0].Pix[2], coded[0].Pix[3]}
	coded = forwardPalette(coded, 0, 1, []int32{inner[0], inner[1], inner[2], inner[3]}, []int32{0, 1, 2, 3})
	ts := []transform{
		{id: transformPalette, numC: 2, nbColors: 4},
		{id: transformSqueeze, squeezes: sq},
		{id: transformPalette, beginC: 0, numC: 1, nbColors: 4},
	}
	got, err := decodeTransformed(codedStream(t, ts, coded), chans, 8, 1024)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)
}

func TestDecodeModularTransformsMalformed(t *testing.T) {
	ch := func(w, h int) Channel { return Channel{Width: w, Height: h} }
	rgb := []Channel{ch(4, 3), ch(4, 3), ch(4, 3)}
	pal := transform{id: transformPalette, numC: 3, nbColors: 2}
	tests := []struct {
		name  string
		chans []Channel
		ts    []transform
	}{
		{"transform ID 3", rgb, []transform{{id: transformInvalid}}},
		{"RCT type 42", rgb, []transform{{id: transformRCT, rctType: 42}}},
		{"RCT past the channels", rgb, []transform{{id: transformRCT, beginC: 1}}},
		{"RCT of channels of different sizes", []Channel{ch(4, 3), ch(4, 3), ch(4, 2)}, []transform{{id: transformRCT}}},
		{"RCT of channels of different shifts", []Channel{ch(4, 3), {Width: 4, Height: 3, HShift: 1}, ch(4, 3)}, []transform{{id: transformRCT}}},
		{"RCT of meta-channels and channels", rgb, []transform{
			{id: transformPalette, numC: 1, nbColors: 4}, {id: transformRCT},
		}},
		{"palette predictor 14", rgb, []transform{{id: transformPalette, numC: 1, predictor: 14}}},
		{"palette past the channels", rgb, []transform{{id: transformPalette, beginC: 1, numC: 3}}},
		{"palette of channels of different sizes", []Channel{ch(4, 3), ch(3, 4)}, []transform{{id: transformPalette, numC: 2}}},
		{"palette of meta-channels and channels", rgb, []transform{pal, {id: transformPalette, numC: 2}}},
		{"palettes beyond the limit", []Channel{ch(1, 1)}, []transform{
			{id: transformPalette, numC: 1, nbColors: maxPaletteColors},
			{id: transformPalette, beginC: 1, numC: 1, nbColors: maxPaletteColors},
		}},
		{"squeeze past the channels", rgb, []transform{{id: transformSqueeze, squeezes: []squeezeParams{{beginC: 2, numC: 2}}}}},
		{"squeeze of meta-channels and channels", rgb, []transform{pal, {id: transformSqueeze, squeezes: []squeezeParams{{inPlace: true, numC: 2}}}}},
		{"squeeze of meta-channels not in place", rgb, []transform{pal, {id: transformSqueeze, squeezes: []squeezeParams{{numC: 1}}}}},
		{"squeeze of an empty channel", []Channel{ch(1, 2)}, []transform{{id: transformSqueeze, squeezes: []squeezeParams{
			{horizontal: true, inPlace: true, numC: 1}, {inPlace: true, beginC: 1, numC: 1},
		}}}},
		{"squeeze shifted by more than 30", []Channel{ch(1, 1)}, []transform{{id: transformSqueeze, squeezes: slices.Repeat(
			[]squeezeParams{{horizontal: true, inPlace: true, numC: 1}}, 32)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var w bitWriter
			w.transformedStream(t, nil, tt.ts, []testNode{leaf(predictorZero)}, residuals(0, 0), 0)
			if _, err := decodeTransformed(w.b, tt.chans, 8, 1024); errorKind(err) != "format" {
				t.Fatalf("returned %v, want a FormatError", err)
			}
		})
	}

	t.Run("palette at the limit", func(t *testing.T) {
		m := newModularImage([]Channel{ch(1, 1)}, 8)
		r := newBitReader(nil)
		tr := transform{id: transformPalette, numC: 1, nbColors: maxPaletteColors, nbDeltas: maxPaletteDeltas}
		if !m.metaApply(r, &tr) || m.chans[0].Width != maxPaletteColors+maxPaletteDeltas {
			t.Fatalf("returned %v for the largest palette of one channel", r.err)
		}
	})

	t.Run("too many channels", func(t *testing.T) {
		// The meta-channel of a palette is never shifted, so that it can
		// be squeezed again and again, each time with an empty residual.
		sq := slices.Repeat([]squeezeParams{{horizontal: true, inPlace: true, numC: 1}}, 296)
		ts := []transform{
			{id: transformPalette, numC: 1, nbColors: 2},
			{id: transformSqueeze, squeezes: sq},
			{id: transformSqueeze, squeezes: sq},
		}
		m := newModularImage([]Channel{ch(4, 4)}, 8)
		r := newBitReader(nil)
		for i := range ts {
			if !m.metaApply(r, &ts[i]) {
				break
			}
		}
		if errorKind(r.err) != "format" || len(m.chans) > channelsPerChannel+maxTransforms {
			t.Fatalf("returned %v with %d channels", r.err, len(m.chans))
		}
	})

	t.Run("squeeze too far for a group", func(t *testing.T) {
		// A channel of 64 × 64 squeezed horizontally four times, with its
		// residuals after every channel, is shifted by 4 and is larger
		// than a group of 8: 8 >> 4 covers no column of it.
		sq := slices.Repeat([]squeezeParams{{horizontal: true, numC: 1}}, 4)
		var w bitWriter
		w.transformedStream(t, nil, []transform{{id: transformSqueeze, squeezes: sq}}, []testNode{leaf(predictorZero)}, residuals(0, 0), 0)
		if _, err := decodeTransformed(w.b, []Channel{ch(64, 64)}, 8, 8); errorKind(err) != "format" {
			t.Fatalf("returned %v, want a FormatError", err)
		}
		// Three times leave a shift of 3, which a group of 8 covers.
		m := newModularImage([]Channel{ch(64, 64)}, 8)
		r := newBitReader(nil)
		tr := transform{id: transformSqueeze, squeezes: sq[:3]}
		if !m.metaApply(r, &tr) || !m.checkGroupDimensions(r, 8) {
			t.Fatalf("returned %v for a shift of 3", r.err)
		}
	})

	t.Run("residuals that do not fit", func(t *testing.T) {
		for _, c := range []struct {
			in, res    Channel
			horizontal bool
		}{
			{Channel{Width: 2, Height: 2, HShift: 1}, ch(3, 2), true},
			{Channel{Width: 2, Height: 2, HShift: 1}, ch(1, 1), true},
			{Channel{Width: 2, Height: 2}, ch(2, 2), true},
			{Channel{Width: 2, Height: 2, VShift: 1}, ch(2, 3), false},
			{Channel{Width: 2, Height: 2, VShift: 1}, ch(1, 2), false},
		} {
			m := newModularImage([]Channel{c.in, c.res}, 8)
			r := newBitReader(nil)
			if m.unsqueeze(r, 0, 1, c.horizontal) || errorKind(r.err) != "format" {
				t.Errorf("%+v with residuals %+v: returned %v", c.in, c.res, r.err)
			}
		}
	})

	t.Run("transforms that do not undo", func(t *testing.T) {
		// A palette of three channels of 2 × 2, and one of the channel of
		// 3 × 3 after them, whose meta-channels an RCT that only permutes
		// them swaps: the palette of one row then restores the channel of
		// 2 × 2 alone, and the other restores three of 3 × 3.
		ch := func(w, h int) Channel { return Channel{Width: w, Height: h} }
		chans := []Channel{ch(2, 2), ch(2, 2), ch(2, 2), ch(3, 3)}
		m := newModularImage(slices.Clone(chans), 8)
		r := newBitReader(nil)
		ts := []transform{
			{id: transformPalette, numC: 3, nbColors: 1},
			{id: transformPalette, beginC: 2, numC: 1, nbColors: 1},
		}
		for i := range ts {
			if !m.metaApply(r, &ts[i]) {
				t.Fatal(r.err)
			}
		}
		for i := range m.chans {
			m.chans[i].Pix = make([]int32, m.chans[i].Width*m.chans[i].Height)
		}
		m.chans[0], m.chans[1] = m.chans[1], m.chans[0]
		m.undoAll(r, ts, &defaultWPHeader)
		if r.err != nil {
			t.Fatal(r.err)
		}
		if err := m.checkUndone(chans); errorKind(err) != "format" {
			t.Fatalf("returned %v for channels of %v", err, m.chans)
		}
	})
}

// TestTransformSeeds checks that the seeds of FuzzDecodeModularStream
// with transforms decode, so that the fuzzer starts from streams that
// reach the inverse transforms.
func TestTransformSeeds(t *testing.T) {
	seeds, n := transformSeeds(t)
	for i, s := range seeds {
		chans := []Channel{{Width: 9, Height: 7}}
		if n[i] != 0 {
			chans = []Channel{{Width: 8, Height: 6}, {Width: 4, Height: 6}, {Width: 8, Height: 6}}
		}
		if _, err := decodeTransformed(s, chans, 8, 128); err != nil {
			t.Errorf("seed %d: %v", i, err)
		}
	}
}
