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
	"math"
	"testing"
)

// A testSpline is a curve that splineStream writes: its control points,
// the first the starting point, and the quantised DCT-32 coefficients of
// its colour and of its thickness.
type testSpline struct {
	points [][2]int32
	color  [3][32]int32
	sigma  [32]int32
}

// splineStream writes ss as the splines of a frame, with the quantisation
// adjustment adjust, as readSplines reads them.
func splineStream(tb testing.TB, adjust int32, ss []testSpline) *bitWriter {
	tb.Helper()
	if len(ss) == 0 {
		tb.Fatal("no splines")
	}
	var syms []entropySymbol
	add := func(ctx int, v uint32) {
		syms = append(syms, entropySymbol{ctx: uint32(ctx), value: v})
	}
	add(splineCountContext, uint32(len(ss)-1))
	var lastX, lastY int32
	for i, s := range ss {
		if len(s.points) == 0 {
			tb.Fatal("spline with no control point")
		}
		x, y := s.points[0][0], s.points[0][1]
		if i == 0 {
			if x < 0 || y < 0 {
				tb.Fatal("negative starting point of the first spline")
			}
			add(splineStartContext, uint32(x))
			add(splineStartContext, uint32(y))
		} else {
			add(splineStartContext, packSigned(x-lastX))
			add(splineStartContext, packSigned(y-lastY))
		}
		lastX, lastY = x, y
	}
	add(splineQuantContext, packSigned(adjust))
	for _, s := range ss {
		add(splinePointsContext, uint32(len(s.points)-1))
		px, py := s.points[0][0], s.points[0][1]
		var pdx, pdy int32
		for _, p := range s.points[1:] {
			ndx, ndy := p[0]-px, p[1]-py
			add(splineDeltaContext, packSigned(ndx-pdx))
			add(splineDeltaContext, packSigned(ndy-pdy))
			pdx, pdy = ndx, ndy
			px, py = p[0], p[1]
		}
		for c := range s.color {
			for i := range s.color[c] {
				add(splineDCTContext, packSigned(s.color[c][i]))
			}
		}
		for i := range s.sigma {
			add(splineDCTContext, packSigned(s.sigma[i]))
		}
	}
	var w bitWriter
	if err := writeEntropyStream(&w, numSplineContexts, syms, entropyOptions{}); err != nil {
		tb.Fatal(err)
	}
	return &w
}

// splineLayers returns a codestream of the headers h and the frames of
// ls, each of a single section, with the spline stream of frame i, when
// curves[i] is not nil, at the start of its LfGlobal, and the headers
// that ParseHeaders reads of it.
func splineLayers(tb testing.TB, h *Headers, curves []*bitWriter, ls ...testLayer) ([]byte, *Headers) {
	tb.Helper()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, 5)
	if err != nil {
		tb.Fatal(err)
	}
	for i, l := range ls {
		var res []residual
		for _, c := range l.chans {
			res = append(res, residuals(0, c...)...)
		}
		var sec bitWriter
		if i < len(curves) && curves[i] != nil {
			sec.append(curves[i])
		}
		sec.bool(true)
		sec.bool(false)
		sec.modularStream(tb, nil, []testNode{leaf(predictorZero)}, res, l.f.Width)
		sec.pad()
		var w bitWriter
		w.frameHeader(&l.f, &parsed.Metadata, parsed.Size)
		w.toc(uint32(len(sec.b)))
		in = append(append(in, w.b...), sec.b...)
	}
	return in, parsed
}

// splineSeeds returns codestreams of frames with splines that FuzzDecode
// starts from: a still image of 16 × 12 RGB whose curve has three control
// points, one with alpha and two curves, one whose quantisation
// adjustment is not zero, a greyscale image, and a truncated and a
// corrupted copy of the first.
func splineSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	curve := testSpline{
		points: [][2]int32{{1, 2}, {8, 9}, {14, 3}},
		color:  [3][32]int32{1: {400}},
		sigma:  [32]int32{20},
	}
	flat := func(n int) [][]int32 {
		c := make([][]int32, n)
		for i := range c {
			c[i] = make([]int32, 16*12)
			for j := range c[i] {
				c[i][j] = int32((i*17 + j*3) % 64)
			}
		}
		return c
	}
	h := rgba(Dimensions{16, 12})
	h.Metadata.ExtraChannels = nil
	one := splineStream(tb, 0, []testSpline{curve})
	cs, _ := splineLayers(tb, h, []*bitWriter{one}, testLayer{
		layer(h, func(f *FrameHeader) { f.Flags = FlagSplines }), flat(3),
	})
	alpha := rgba(Dimensions{16, 12}, defaultExtraChannelInfo)
	two := splineStream(tb, 0, []testSpline{curve, {
		points: [][2]int32{{4, 4}, {10, 2}},
		color:  [3][32]int32{{200}},
		sigma:  [32]int32{12},
	}})
	withAlpha, _ := splineLayers(tb, alpha, []*bitWriter{two}, testLayer{
		layer(alpha, func(f *FrameHeader) { f.Flags = FlagSplines }), flat(4),
	})
	adjusted := splineStream(tb, 2, []testSpline{curve})
	withAdjust, _ := splineLayers(tb, h, []*bitWriter{adjusted}, testLayer{
		layer(h, func(f *FrameHeader) { f.Flags = FlagSplines }), flat(3),
	})
	g := gray()
	g.Size = Dimensions{16, 12}
	grayCurve := splineStream(tb, 0, []testSpline{{
		points: curve.points,
		color:  [3][32]int32{{800}},
		sigma:  curve.sigma,
	}})
	grayCS, _ := splineLayers(tb, g, []*bitWriter{grayCurve}, testLayer{
		layer(g, func(f *FrameHeader) { f.Flags = FlagSplines }), flat(1),
	})
	cut := append([]byte(nil), cs...)
	if len(cut) > 8 {
		cut = cut[:len(cut)-8]
	}
	bad := append([]byte(nil), cs...)
	if len(bad) > 20 {
		bad[len(bad)/2] ^= 0xff
	}
	return [][]byte{cs, withAlpha, withAdjust, grayCS, cut, bad}
}

// dcSpline returns a curve through points whose colour and thickness are
// the constant quantised values color and sigma.
func dcSpline(points [][2]int32, color, sigma int32) testSpline {
	var s testSpline
	s.points = points
	s.sigma[0] = sigma
	for c := range s.color {
		s.color[c][0] = color
	}
	return s
}

func TestSplineCosine(t *testing.T) {
	if got := fastCos(0); math.Abs(float64(got-1)) > 1e-3 {
		t.Errorf("fastCos(0) = %g", got)
	}
	if erf := fastErf(0); !math.Signbit(float64(erf)) || erf != 0 {
		t.Errorf("fastErf(0) = %g", erf)
	}
	var dct [32]float32
	dct[0] = 4 * splineSqrtHalf
	got := continuousIDCT(&dct, 0)
	if math.Abs(float64(got-4)) > 1e-2 {
		t.Errorf("continuousIDCT of a constant 4 = %g", got)
	}
}
