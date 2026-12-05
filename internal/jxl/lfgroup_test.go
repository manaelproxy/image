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
	"io"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// varDCTHeaders returns the headers of an 8-bit XYB image of the given
// size, and the default header of its frame, a VarDCT frame.
func varDCTHeaders(width, height uint32) (*Headers, FrameHeader) {
	h := xyb()
	h.Size = Dimensions{width, height}
	h.Metadata.ExtraChannels = nil
	h.Metadata.BitDepth = defaultBitDepth
	return h, defaultFrameHeader(&h.Metadata, h.Size)
}

// dct8Group returns an LF group of w × h blocks of DCT8 varblocks, each
// with quantisation 7, sharpness 3 and no colour correlation, and an LF
// image of zeros.
func dct8Group(w, h int) testLFGroup {
	tiles := (w + 7) / 8 * ((h + 7) / 8)
	g := testLFGroup{
		count:     uint32(w*h - 1),
		types:     make([]int32, w*h),
		quants:    slices.Repeat([]int32{6}, w*h),
		sharpness: slices.Repeat([]int32{3}, w*h),
		ytox:      make([]int32, tiles),
		ytob:      make([]int32, tiles),
	}
	for c := range g.lf {
		g.lf[c] = Channel{Width: w, Height: h, Pix: make([]int32, w*h)}
	}
	return g
}

// TestDecodeLF decodes a frame of two LF groups, the second partial, in
// separate sections, with LF dequantisation factors, a quantiser and a
// colour correlation of its own, and checks the LF image, the varblocks
// with their quantisation clamped, the sharpness and the factors of the
// colour correlation clamped to a byte, against values computed here.
func TestDecodeLF(t *testing.T) {
	h, f := varDCTHeaders(2100, 20)
	v := &testVarDCT{
		h: h, f: f,
		lfFactors: &[3]float32{1.0 / 1024, 1.0 / 256, 1.0 / 128},
		quant:     quantizer{globalScale: 5000, quantLF: 20},
		cfl:       &colorCorrelation{colorFactor: 100, baseX: 0.5, baseB: -0.25, yToXLF: 10, yToBLF: -20},
	}
	rng := rand.New(rand.NewPCG(1, 2))

	// LF group 0, of 256 × 3 blocks: a DCT16 at the top left, a DCT8x32
	// of 4 blocks across in the last row, and DCT8 elsewhere.
	g0 := dct8Group(256, 3)
	var want0 []Varblock
	add := func(g *testLFGroup, want *[]Varblock, x, y int, t TransformType, q int32) {
		n := len(*want)
		g.types[n], g.quants[n] = int32(t), q
		*want = append(*want, Varblock{X: x, Y: y, Type: t, Quant: 1 + min(max(q, 0), 255)})
	}
	quants := []int32{-5, 0, 7, 255, 300}
	for y := range 3 {
		for x := 0; x < 256; x++ {
			q := quants[(x+y)%len(quants)]
			switch {
			case x == 0 && y == 0:
				add(&g0, &want0, x, y, DCT16, q)
			case x < 2 && y < 2:
				// Covered by the DCT16.
			case x == 4 && y == 2:
				add(&g0, &want0, x, y, DCT8x32, q)
				x += 3
			default:
				add(&g0, &want0, x, y, DCT8, q)
			}
		}
	}
	g0.count = uint32(len(want0) - 1)
	g0.extra = 2
	g0.ytox[0], g0.ytox[1], g0.ytob[2] = 200, -300, -7
	for i := range g0.sharpness {
		g0.sharpness[i] = int32(i % 8)
	}

	// LF group 1, of 7 × 3 blocks, of single blocks of each type.
	g1 := dct8Group(7, 3)
	var want1 []Varblock
	singles := []TransformType{DCT8, Identity, DCT2, DCT4, DCT4x8, DCT8x4, AFV0, AFV1, AFV2, AFV3}
	for y := range 3 {
		for x := range 7 {
			add(&g1, &want1, 256+x, y, singles[(x+3*y)%len(singles)], int32(x))
		}
	}
	for _, g := range []*testLFGroup{&g0, &g1} {
		for c := range g.lf {
			for i := range g.lf[c].Pix {
				g.lf[c].Pix[i] = rng.Int32N(2001) - 1000
			}
		}
	}
	v.groups = []testLFGroup{g0, g1}

	cs, parsed, fr := v.encode(t)
	if len(fr.Sections) == 1 {
		t.Fatal("frame of one section")
	}
	lf, err := DecodeLF(cs, parsed, fr)
	if err != nil {
		t.Fatal(err)
	}
	if len(lf.Groups) != 2 {
		t.Fatalf("%d LF groups", len(lf.Groups))
	}
	xRatio, bRatio := 0.5+10.0/100, -0.25-20.0/100
	for i, want := range [][]Varblock{want0, want1} {
		g, tg := &lf.Groups[i], &v.groups[i]
		if wx := 256 * i; g.X0 != wx || g.Y0 != 0 || g.Width != tg.lf[1].Width || g.Height != 3 {
			t.Errorf("LF group %d at %d, %d of %d × %d", i, g.X0, g.Y0, g.Width, g.Height)
		}
		for j := range max(len(g.Varblocks), len(want)) {
			if j >= len(g.Varblocks) || j >= len(want) || g.Varblocks[j] != want[j] {
				t.Errorf("LF group %d: %d varblocks, want %d, differing from varblock %d", i, len(g.Varblocks), len(want), j)
				break
			}
		}
		for j, s := range g.Sharpness {
			if int32(s) != tg.sharpness[j] {
				t.Fatalf("LF group %d: sharpness %d of block %d, want %d", i, s, j, tg.sharpness[j])
			}
		}
		clamp := func(vs []int32) []int8 {
			out := make([]int8, len(vs))
			for j, v := range vs {
				out[j] = int8(min(max(v, -128), 127))
			}
			return out
		}
		if !slices.Equal(g.YToX, clamp(tg.ytox)) || !slices.Equal(g.YToB, clamp(tg.ytob)) {
			t.Errorf("LF group %d: colour correlation %v, %v", i, g.YToX, g.YToB)
		}
		factors := [3]float64{1.0 / 1024, 1.0 / 256, 1.0 / 128}
		for j := range tg.lf[1].Pix {
			var q [3]float64
			for c := range 3 {
				q[c] = float64(tg.lf[c].Pix[j]) * 65536 / 5000 / 20 * factors[c] / float64(int(1)<<tg.extra)
			}
			wantLF := [3]float64{q[0] + xRatio*q[1], q[1], q[2] + bRatio*q[1]}
			for c := range 3 {
				if got := float64(g.LF[c].Pix[j]); math.Abs(got-wantLF[c]) > 1e-5*max(1, math.Abs(wantLF[c])) {
					t.Fatalf("LF group %d: LF sample %d of channel %d is %g, want %g", i, j, c, got, wantLF[c])
				}
			}
		}
	}
}

// TestDecodeLFContexts checks the context of each block that the ranges
// of a block context map give its quantised LF samples.
func TestDecodeLFContexts(t *testing.T) {
	h, f := varDCTHeaders(64, 16)
	g := dct8Group(8, 2)
	g.lf[0].Pix = []int32{-1, 0, 1, 2, -5, 5, 0, 0, 1, 1, 1, 1, 1, 1, 1, 1}
	g.lf[1].Pix = []int32{-20, -10, -9, 9, 10, 11, 0, 100, 0, 0, 0, 0, 0, 0, 0, 0}
	g.lf[2].Pix = []int32{7, 7, 7, 7, 7, 7, 7, 7, -7, -7, -7, -7, -7, -7, -7, -7}
	v := &testVarDCT{
		h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16},
		blockCtx: func(w *bitWriter) {
			// Thresholds of 0 for X, -10 and 10 for Y and none for B, and 3
			// for the quantisation: 2 × 3 × 2 contexts, mapped by simple
			// clustering to 8 clusters.
			w.u(4, 1)
			w.u32(lfThresholdDist, packSigned(0))
			w.u(4, 2)
			w.u32(lfThresholdDist, packSigned(-10))
			w.u32(lfThresholdDist, packSigned(10))
			w.u(4, 0)
			w.u(4, 1)
			w.u32(qfThresholdDist, 2)
			w.bool(true)
			w.u(2, 3)
			for i := range 3 * numOrders * 12 {
				w.u(3, uint64(i%8))
			}
		},
		groups: []testLFGroup{g},
	}
	cs, parsed, fr := v.encode(t)
	lf, err := DecodeLF(cs, parsed, fr)
	if err != nil {
		t.Fatal(err)
	}
	bc := &lf.blockCtx
	if bc.numLFContexts != 6 || bc.numContexts != 8 || !slices.Equal(bc.qfThresholds, []uint32{3}) {
		t.Errorf("block context map %+v", bc)
	}
	for j, got := range lf.Groups[0].lfContexts {
		bx, by := 0, 0
		if g.lf[0].Pix[j] > 0 {
			bx = 1
		}
		for _, th := range []int32{-10, 10} {
			if g.lf[1].Pix[j] > th {
				by++
			}
		}
		if want := uint8(bx*3 + by); got != want {
			t.Errorf("block %d: context %d, want %d", j, got, want)
		}
	}
}

// TestDecodeLFOneSection decodes a frame of one section, which codes
// LfGlobal and the LF group one after another, and checks the default
// fields of LfGlobal.
func TestDecodeLFOneSection(t *testing.T) {
	h, f := varDCTHeaders(17, 13)
	g := dct8Group(3, 2)
	g.lf[1].Pix = []int32{1, 2, 3, 4, 5, 6}
	v := &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1, quantLF: 1}, groups: []testLFGroup{g}}
	cs, parsed, fr := v.encode(t)
	if len(fr.Sections) != 1 {
		t.Fatalf("%d sections", len(fr.Sections))
	}
	lf, err := DecodeLF(cs, parsed, fr)
	if err != nil {
		t.Fatal(err)
	}
	if lf.lfFactors != defaultLFFactors || lf.blockCtx.numContexts != 15 || len(lf.blockCtx.contextMap) != 3*numOrders {
		t.Errorf("LfGlobal %+v", lf.lfGlobal)
	}
	if want := (colorCorrelation{colorFactor: 84, baseB: 1, allDefault: true}); lf.cfl != want {
		t.Errorf("colour correlation %+v, want %+v", lf.cfl, want)
	}
	// Y is 65536 / 512 times its quantised value, and B as much again.
	for j, want := range g.lf[1].Pix {
		y := float32(want) * 128
		if got := lf.Groups[0].LF; got[1].Pix[j] != y || got[2].Pix[j] != y || got[0].Pix[j] != 0 {
			t.Errorf("LF samples of block %d: %g, %g, %g", j, got[0].Pix[j], got[1].Pix[j], got[2].Pix[j])
		}
	}
}

// TestDecodeLFYCbCrDefaultCorrelation decodes a frame of YCbCr without
// XYB whose colour correlation is the default, which predicts B from Y
// as in an XYB frame, as libjxl's decoder does.
func TestDecodeLFYCbCrDefaultCorrelation(t *testing.T) {
	h, _ := varDCTHeaders(17, 13)
	h.Metadata.XYBEncoded = false
	f := defaultFrameHeader(&h.Metadata, h.Size)
	f.ColorTransform = ColorTransformYCbCr
	g := dct8Group(3, 2)
	g.lf[1].Pix = []int32{1, 2, 3, 4, 5, 6}
	g.lf[2].Pix = []int32{-3, 0, 1, 7, -2, 4}
	v := &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1, quantLF: 1}, groups: []testLFGroup{g}}
	cs, parsed, fr := v.encode(t)
	if fr.Header.ColorTransform != ColorTransformYCbCr {
		t.Fatalf("frame of colour transform %v", fr.Header.ColorTransform)
	}
	lf, err := DecodeLF(cs, parsed, fr)
	if err != nil {
		t.Fatal(err)
	}
	if want := (colorCorrelation{colorFactor: 84, baseB: 1, allDefault: true}); lf.cfl != want {
		t.Errorf("colour correlation %+v, want %+v", lf.cfl, want)
	}
	// Y is 65536 / 512 times its quantised value and B 65536 / 256 times
	// its own, with Y added to it.
	for j := range g.lf[1].Pix {
		y, b := float32(g.lf[1].Pix[j])*128, float32(g.lf[2].Pix[j])*256
		if got := lf.Groups[0].LF; got[1].Pix[j] != y || got[2].Pix[j] != b+y || got[0].Pix[j] != 0 {
			t.Errorf("LF samples of block %d: %g, %g, %g, want 0, %g, %g", j, got[0].Pix[j], got[1].Pix[j], got[2].Pix[j], y, b+y)
		}
	}
}

// TestDecodeLFMalformed checks the errors that DecodeLF returns for
// malformed and unsupported frames, each a change to a valid frame of
// 8 × 8 blocks, or of 40 × 1 blocks for the edges of groups.
func TestDecodeLFMalformed(t *testing.T) {
	tests := []struct {
		name string
		kind string
		edit func(v *testVarDCT, g *testLFGroup)
	}{
		{"valid", "nil", func(v *testVarDCT, g *testLFGroup) {}},
		{"transform type 27", "format", func(v *testVarDCT, g *testLFGroup) { g.types[5] = 27 }},
		{"transform type -1", "format", func(v *testVarDCT, g *testLFGroup) { g.types[5] = -1 }},
		{"too few varblocks", "format", func(v *testVarDCT, g *testLFGroup) { g.count-- }},
		{"sharpness 8", "format", func(v *testVarDCT, g *testLFGroup) { g.sharpness[9] = 8 }},
		{"sharpness -1", "format", func(v *testVarDCT, g *testLFGroup) { g.sharpness[9] = -1 }},
		{"across the right edge", "format", func(v *testVarDCT, g *testLFGroup) { g.types[7] = int32(DCT8x16) }},
		{"across the bottom edge", "format", func(v *testVarDCT, g *testLFGroup) { g.types[56] = int32(DCT16x8) }},
		{"overlap", "format", func(v *testVarDCT, g *testLFGroup) {
			// A DCT16 at block 1 of the first row covers blocks 1 and 2 of
			// the second, which a DCT8x16 at its first block overlaps.
			g.types[1] = int32(DCT16)
			g.types[7] = int32(DCT8x16)
		}},
		{"too many LF contexts", "format", func(v *testVarDCT, g *testLFGroup) {
			v.blockCtx = func(w *bitWriter) {
				for range 3 {
					w.u(4, 3)
					for range 3 {
						w.u32(lfThresholdDist, 0)
					}
				}
				w.u(4, 0)
			}
		}},
		{"too many clusters", "format", func(v *testVarDCT, g *testLFGroup) {
			v.blockCtx = func(w *bitWriter) {
				w.u(4, 0)
				w.u(4, 0)
				w.u(4, 0)
				w.u(4, 0)
				w.bool(false)
				w.bool(false)
				values := make([]uint32, 3*numOrders)
				for i := range values {
					values[i] = uint32(i % 17)
				}
				w.flatStream(1, values...)
			}
		}},
		{"base correlation of X 5", "format", func(v *testVarDCT, g *testLFGroup) {
			v.cfl = &colorCorrelation{colorFactor: 84, baseX: 5}
		}},
		{"base correlation of B -4.5", "format", func(v *testVarDCT, g *testLFGroup) {
			v.cfl = &colorCorrelation{colorFactor: 84, baseB: -4.5}
		}},
		{"LF dequantisation factor 0", "format", func(v *testVarDCT, g *testLFGroup) {
			v.lfFactors = &[3]float32{1, 0, 1}
		}},
		{"patches", "unsupported", func(v *testVarDCT, g *testLFGroup) { v.f.Flags |= FlagPatches }},
		{"LF frame", "unsupported", func(v *testVarDCT, g *testLFGroup) { v.f.Flags |= FlagUseLFFrame }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, f := varDCTHeaders(64, 64)
			g := dct8Group(8, 8)
			v := &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}}
			tt.edit(v, &g)
			v.groups = []testLFGroup{g}
			cs, parsed, fr := v.encode(t)
			if _, err := DecodeLF(cs, parsed, fr); errorKind(err) != tt.kind {
				t.Errorf("returned %v, want %s", err, tt.kind)
			}
		})
	}

	// A varblock that crosses the edge of a group of 256 × 256 pixels, 32
	// blocks, within an LF group.
	h, f := varDCTHeaders(320, 8)
	g := dct8Group(40, 1)
	g.types[31] = int32(DCT8x16)
	g.count--
	v := &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{g}}
	cs, parsed, fr := v.encode(t)
	if _, err := DecodeLF(cs, parsed, fr); errorKind(err) != "format" {
		t.Errorf("returned %v for a varblock across the edge of a group", err)
	}
	g.types[31], g.types[32] = int32(DCT8), int32(DCT8x16)
	v.groups = []testLFGroup{g}
	cs, parsed, fr = v.encode(t)
	if _, err := DecodeLF(cs, parsed, fr); err != nil {
		t.Errorf("returned %v for a varblock at the start of a group", err)
	}

	// A varblock of several blocks in a frame that subsamples chroma.
	h, _ = varDCTHeaders(64, 64)
	h.Metadata.XYBEncoded = false
	h.Metadata.Color = ColorEncoding{ColorSpace: RGB, WhitePoint: D65, Primaries: SRGBPrimaries, TransferFunction: SRGB, RenderingIntent: Relative}
	f = defaultFrameHeader(&h.Metadata, h.Size)
	f.ColorTransform = ColorTransformYCbCr
	f.ChromaSubsampling = ChromaSubsampling{1, 0, 1}
	f.Flags |= FlagSkipAdaptiveLFSmoothing
	for _, typ := range []TransformType{DCT8, DCT16} {
		g = dct8Group(8, 8)
		g.lf[1] = Channel{Width: 8, Height: 8, Pix: make([]int32, 64)}
		g.lf[0] = Channel{Width: 4, Height: 4, Pix: make([]int32, 16)}
		g.lf[2] = g.lf[0]
		g.types[0] = int32(typ)
		v = &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{g}}
		cs, parsed, fr = v.encode(t)
		_, err := DecodeLF(cs, parsed, fr)
		if want := map[TransformType]string{DCT8: "nil", DCT16: "format"}[typ]; errorKind(err) != want {
			t.Errorf("returned %v for type %d in a subsampled frame, want %s", err, typ, want)
		}
	}

	// A section cut short at every byte.
	h, f = varDCTHeaders(64, 64)
	v = &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{dct8Group(8, 8)}}
	cs, parsed, fr = v.encode(t)
	sec := fr.Sections[0]
	for end := sec.Start; end < sec.End; end++ {
		cut := *fr
		cut.Sections = []Section{{sec.Start, end}}
		if _, err := DecodeLF(cs, parsed, &cut); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("section of %d of %d bytes: returned %v", end-sec.Start, sec.End-sec.Start, err)
		}
	}
}
