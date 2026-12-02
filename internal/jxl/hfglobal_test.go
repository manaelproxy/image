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
	"fmt"
	"io"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// checkHF checks that the groups of hf tile frame fr, that each holds
// room for the coefficients of the varblocks that each channel codes,
// of which the lowest frequencies are 0, and that hf has the extra
// channels of the image of headers h, as DecodeHF must leave them.
func checkHF(hf *HF, h *Headers, fr *Frame) error {
	d := &fr.Dimensions
	if uint64(len(hf.Groups)) != d.NumGroups() {
		return fmt.Errorf("%d groups, want %d", len(hf.Groups), d.NumGroups())
	}
	if len(hf.Channels) != len(h.Metadata.ExtraChannels) {
		return fmt.Errorf("%d Modular channels, want %d", len(hf.Channels), len(h.Metadata.ExtraChannels))
	}
	cs := fr.Header.ChromaSubsampling
	blocks := 0
	for i := range hf.Groups {
		g := &hf.Groups[i]
		var n [3]int
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			blocks += bw * bh
			if v.X < g.X0 || v.Y < g.Y0 || v.X+bw > g.X0+g.Width || v.Y+bh > g.Y0+g.Height {
				return fmt.Errorf("group %d: varblock %+v outside it", i, v)
			}
			cx, cy := max(bw, bh), min(bw, bh)
			for c := range 3 {
				if !codes(cs, c, v) {
					continue
				}
				if n[c]+64*bw*bh > len(g.Coeffs[c]) {
					return fmt.Errorf("group %d: %d coefficients of channel %d", i, len(g.Coeffs[c]), c)
				}
				for y := range cy {
					for x := range cx {
						if k := g.Coeffs[c][n[c]+y*8*cx+x]; k != 0 {
							return fmt.Errorf("group %d: lowest frequency of varblock %+v of channel %d is %d", i, v, c, k)
						}
					}
				}
				n[c] += 64 * bw * bh
			}
		}
		for c := range 3 {
			if n[c] != len(g.Coeffs[c]) {
				return fmt.Errorf("group %d: %d coefficients of channel %d, want %d", i, len(g.Coeffs[c]), c, n[c])
			}
		}
	}
	if blocks != int(d.BlocksX)*int(d.BlocksY) {
		return fmt.Errorf("varblocks of %d blocks, want %d", blocks, d.BlocksX*d.BlocksY)
	}
	return nil
}

// decodeVarDCT decodes the LF and the HF of frame fr of cs.
func decodeVarDCT(cs []byte, h *Headers, fr *Frame) (*HF, error) {
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		return nil, err
	}
	return DecodeHF(cs, h, fr, lf)
}

// p is packSigned, for the values of the coefficients of the tests.
func p(v int32) uint32 { return packSigned(v) }

// hfTestFrame returns a frame of 3 × 2 blocks, of a DCT16 and two DCT8
// to its right, in the given passes, with the HF of hf.
func hfTestFrame(passes Passes, hf *testHF) *testVarDCT {
	h, f := varDCTHeaders(24, 16)
	f.Passes = passes
	g := dct8Group(3, 2)
	g.types[0] = int32(DCT16)
	g.count = 2
	return &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{g}, hf: hf}
}

// TestDecodeHF decodes the HF coefficients of a frame in two passes, the
// first shifted by 1, of which the second permutes the coefficient
// order of Y of DCT8, and checks them against those worked out by hand
// from the natural orders of TestNaturalOrder. Each section must be read
// to its last byte.
func TestDecodeHF(t *testing.T) {
	// Each varblock codes Y, X and B in turn: the number of non-zero
	// coefficients and then the coefficients from the first after the
	// lowest frequencies, until the last non-zero one.
	pass0 := []uint32{
		2, p(5), 0, p(-2), 0, 1, p(1), // DCT16: Y at 32 and 3, B at 32
		1, p(-3), 0, 0, // DCT8 at 2, 0: Y at 1
		0, 1, 0, p(4), 0, // DCT8 at 2, 1: X at 8
	}
	pass1 := []uint32{
		1, p(1), 0, 0, // DCT16: Y at 32
		1, p(2), 0, 0, // DCT8 at 2, 0: Y at the first of its order, 8
		1, 0, p(-1), 1, p(1), 0, // DCT8 at 2, 1: Y at 1, X at 1
	}
	hf := &testHF{numHistograms: 1, passes: []testHFPass{
		{groups: []testHFGroup{{values: pass0}}},
		{orders: lehmerOrders(1, []uint32{0}, []uint32{2, 1, 0}, []uint32{0}), groups: []testHFGroup{{values: pass1}}},
	}}
	v := hfTestFrame(Passes{NumPasses: 2, Shift: []uint32{1, 0}}, hf)
	cs, h, fr := v.encode(t)
	if len(fr.Sections) == 1 {
		t.Fatal("frame of one section")
	}
	got, err := decodeVarDCT(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkHF(got, h, fr); err != nil {
		t.Fatal(err)
	}
	g := &got.Groups[0]
	if want := []Varblock{{0, 0, DCT16, 7}, {2, 0, DCT8, 7}, {2, 1, DCT8, 7}}; fmt.Sprint(g.Varblocks) != fmt.Sprint(want) {
		t.Errorf("varblocks %v, want %v", g.Varblocks, want)
	}
	want := [3]map[int]int32{
		{320 + 8: 8, 320 + 1: 1},
		{32: 11, 3: -4, 256 + 1: -6, 256 + 8: 2, 320 + 1: -1},
		{32: 2},
	}
	for c := range 3 {
		for i, k := range g.Coeffs[c] {
			if k != want[c][i] {
				t.Errorf("channel %d, coefficient %d: %d, want %d", c, i, k, want[c][i])
			}
		}
	}

	// HfGlobal and each group: one byte shorter, the frame ends early.
	for i := 2; i < len(fr.Sections); i++ {
		cut := *fr
		cut.Sections = append([]Section(nil), fr.Sections...)
		cut.Sections[i].End--
		if _, err := decodeVarDCT(cs, h, &cut); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("section %d one byte shorter: returned %v", i, err)
		}
	}
}

// TestDecodeHFOneSection decodes the HF of a frame of one section, which
// codes HfGlobal and the group after the LF group, and of each cut of it,
// which must end early.
func TestDecodeHFOneSection(t *testing.T) {
	hf := &testHF{numHistograms: 1, passes: []testHFPass{{groups: []testHFGroup{{values: []uint32{
		1, 0, p(7), 0, 0, // DCT16: Y at 2
		0, 0, 1, p(-1), // DCT8 at 2, 0: B at 1
		0, 0, 0,
	}}}}}}
	v := hfTestFrame(Passes{NumPasses: 1, Shift: []uint32{0}}, hf)
	cs, h, fr := v.encode(t)
	if len(fr.Sections) != 1 {
		t.Fatalf("%d sections", len(fr.Sections))
	}
	got, err := decodeVarDCT(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	g := &got.Groups[0]
	if g.Coeffs[1][2] != 7 || g.Coeffs[2][256+1] != -1 {
		t.Errorf("coefficients %v, %v", g.Coeffs[1][:4], g.Coeffs[2][256:260])
	}
	sec := fr.Sections[0]
	for n := sec.Start; n < sec.End; n++ {
		cut := *fr
		cut.Sections = []Section{{sec.Start, n}}
		if _, err := decodeVarDCT(cs, h, &cut); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("section of %d of %d bytes: returned %v", n-sec.Start, sec.End-sec.Start, err)
		}
	}
}

// histogramCode is an ANS code of 3 sets of histograms of the default
// block context map, whose contexts code with cluster i in set i, and
// the clusters different distributions, so that a group decodes its
// symbols only with the set that coded them.
func histogramCode() *testCode {
	contexts := numNonZeroContexts + numCoeffContexts
	m := make([]uint8, 3*15*contexts)
	for i := range m {
		m[i] = uint8(i / (15 * contexts))
	}
	return &testCode{
		contextMap: m, logAlphaSize: 5,
		configs: []hybridUint{{splitExponent: 4}, {splitExponent: 4}, {splitExponent: 4}},
		counts:  [][]int32{{2048, 2048}, {1024, 1024, 2048}, {4000, 96}},
	}
}

// histogramFrame returns a frame of 3 groups of DCT8 varblocks whose
// groups select the sets of histograms of histogramCode given, with
// extra symbols after them, or nil for those that the frame codes.
func histogramFrame(sets []uint32, extra []testSymbol) *testVarDCT {
	h, f := varDCTHeaders(520, 8)
	g := dct8Group(65, 1)
	var groups []testHFGroup
	for i, blocks := range []int{32, 32, 1} {
		var syms []testSymbol
		zero := func() { syms = append(syms, testSymbol{cluster: uint8(i)}) }
		for b := range blocks {
			switch {
			case i == 0 && b == 0:
				syms = append(syms, testSymbol{cluster: 0, value: 1}, testSymbol{cluster: 0, value: p(-1)})
			case i == 1 && b == 0:
				syms = append(syms, testSymbol{cluster: 1, value: 2}, testSymbol{cluster: 1, value: p(1)}, testSymbol{cluster: 1, value: p(-1)})
			default:
				zero()
			}
			zero()
			zero()
		}
		groups = append(groups, testHFGroup{set: uint32(i), syms: syms})
	}
	for i, s := range sets {
		groups[i].set = s
	}
	groups[2].syms = append(groups[2].syms, extra...)
	return &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 1000, quantLF: 16}, groups: []testLFGroup{g}, hf: &testHF{
		numHistograms: 3, passes: []testHFPass{{code: histogramCode(), groups: groups}},
	}}
}

// TestDecodeHFHistograms decodes a frame of 3 groups, each of which
// codes its coefficients with ANS in a set of histograms of its own,
// and checks the final ANS state of each.
func TestDecodeHFHistograms(t *testing.T) {
	cs, h, fr := histogramFrame(nil, nil).encode(t)
	got, err := decodeVarDCT(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkHF(got, h, fr); err != nil {
		t.Fatal(err)
	}
	if c := got.Groups[0].Coeffs[1]; c[1] != -1 {
		t.Errorf("group 0: %v", c[:9])
	}
	if c := got.Groups[1].Coeffs[1]; c[1] != 1 || c[8] != -1 {
		t.Errorf("group 1: %v", c[:9])
	}
}

// quantTables returns a writer of the quantisation tables that codes
// table i with f, which writes its mode and fields, and the others as
// the library's.
func quantTables(i int, f func(w *bitWriter)) func(w *bitWriter) {
	return func(w *bitWriter) {
		for j := range numQuantTables {
			if j == i {
				f(w)
			} else {
				w.u(3, quantLibrary)
			}
		}
	}
}

// f16s writes vs as F16.
func f16s(w *bitWriter, vs ...float32) {
	for _, v := range vs {
		w.f16(v)
	}
}

// rawTable returns a writer of a RAW table of 8 × 8 coefficients whose
// denominator is den and whose weights are 1 to 192 but at at, which is
// v unless at is negative.
func rawTable(t testing.TB, den float32, at int, v int32) func(w *bitWriter) {
	return func(w *bitWriter) {
		w.u(3, quantRAW)
		w.f16(den)
		vs := make([]int32, 192)
		for i := range vs {
			vs[i] = int32(i + 1)
		}
		if at >= 0 {
			vs[at] = v
		}
		w.modularStream(t, nil, []testNode{leaf(0)}, residuals(0, vs...), 8)
	}
}

// TestDecodeHFQuantTables decodes frames whose HfGlobal codes a
// quantisation table of each mode, valid, and checks what is read of
// them.
func TestDecodeHFQuantTables(t *testing.T) {
	for _, tc := range []struct {
		name  string
		table int
		write func(w *bitWriter)
		check func(e *quantEncoding) bool
	}{
		{"identity", 1, func(w *bitWriter) { w.u(3, quantIdentity); f16s(w, 1, 2, 3, 4, 5, 6, 7, 8, 9) },
			func(e *quantEncoding) bool { return e.identity[2][2] == 9*64 }},
		{"DCT2", 2, func(w *bitWriter) {
			w.u(3, quantDCT2)
			for range 18 {
				w.f16(0.5)
			}
		}, func(e *quantEncoding) bool { return e.dct2[1][5] == 32 }},
		{"DCT4", 3, func(w *bitWriter) { w.u(3, quantDCT4); f16s(w, 1, 2, 1, 2, 1, 2); w.u(4, 0); f16s(w, 10, 20, 30) },
			func(e *quantEncoding) bool { return e.dct4Mul[0][1] == 2 && e.bands.bands[2][0] == 30*64 }},
		{"DCT4x8", 9, func(w *bitWriter) { w.u(3, quantDCT4x8); f16s(w, 1, 2, 3); w.u(4, 1); f16s(w, 10, -1, 20, 0, 30, 1) },
			func(e *quantEncoding) bool { return e.dct4x8Mul[2] == 3 && e.bands.n == 2 && e.bands.bands[0][1] == -1 }},
		{"AFV", 10, func(w *bitWriter) {
			w.u(3, quantAFV)
			for range 3 {
				f16s(w, 1, 2, 3, 4, 5, 6, 0, -1, 0.5)
			}
			w.u(4, 0)
			f16s(w, 10, 10, 10)
			w.u(4, 0)
			f16s(w, 20, 20, 20)
		}, func(e *quantEncoding) bool {
			return e.afv[0][5] == 6*64 && e.afv[0][7] == -1 && e.afvBands.bands[1][0] == 20*64
		}},
		{"DCT", 4, func(w *bitWriter) { w.u(3, quantDCT); w.u(4, 2); f16s(w, 1, 0, 0, 2, 0, 0, 3, 0, 0) },
			func(e *quantEncoding) bool { return e.bands.n == 3 && e.bands.bands[1][0] == 128 }},
		{"RAW", 0, rawTable(t, 0.5, -1, 0),
			func(e *quantEncoding) bool { return e.rawDen == 0.5 && len(e.raw) == 192 && e.raw[191] == 192 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hf := &testHF{numHistograms: 1, quantTables: quantTables(tc.table, tc.write), passes: []testHFPass{{groups: []testHFGroup{{values: make([]uint32, 9)}}}}}
			v := hfTestFrame(Passes{NumPasses: 1, Shift: []uint32{0}}, hf)
			cs, h, fr := v.encode(t)
			got, err := decodeVarDCT(cs, h, fr)
			if err != nil {
				t.Fatal(err)
			}
			if e := &got.quantTables[tc.table]; !tc.check(e) {
				t.Errorf("table %d read as %+v", tc.table, *e)
			}
		})
	}
}

// TestDecodeHFMalformed decodes frames whose HfGlobal or groups are
// malformed, each of which must return a FormatError.
func TestDecodeHFMalformed(t *testing.T) {
	onePass := Passes{NumPasses: 1, Shift: []uint32{0}}
	frame := func(values ...uint32) *testVarDCT {
		return hfTestFrame(onePass, &testHF{numHistograms: 1, passes: []testHFPass{{groups: []testHFGroup{{values: values}}}}})
	}
	withTables := func(i int, f func(w *bitWriter)) *testVarDCT {
		v := frame(make([]uint32, 9)...)
		v.hf.quantTables = quantTables(i, f)
		return v
	}
	identity := func(types ...TransformType) *testVarDCT {
		v := withTables(1, func(w *bitWriter) { w.u(3, quantIdentity); f16s(w, -1, 2, 3, 4, 5, 6, 7, 8, 9) })
		for i, ty := range types {
			v.groups[0].types[i] = int32(ty)
		}
		return v
	}
	zeros := func(n int) []uint32 { return make([]uint32, n) }
	for _, tc := range []struct {
		name string
		v    *testVarDCT
		want string // empty for a frame that decodes
	}{
		{"non-zeros beyond the varblock", frame(253), "non-zero HF coefficients in a varblock of 252"},
		{"non-zeros beyond the coefficients left", frame(append([]uint32{2}, zeros(251)...)...), "left for 1"},
		{"non-zeros beyond the DCT8", frame(append(append([]uint32{0, 0, 0}, 64), zeros(10)...)...), "in a varblock of 63"},
		{"coefficient of more than 32 bits", func() *testVarDCT {
			v := hfTestFrame(Passes{NumPasses: 2, Shift: []uint32{3, 0}}, &testHF{numHistograms: 1, passes: []testHFPass{
				{groups: []testHFGroup{{values: append([]uint32{1, p(1 << 28)}, zeros(8)...)}}},
				{groups: []testHFGroup{{values: zeros(9)}}},
			}})
			return v
		}(), "more than 32 bits"},
		{"coefficient of 32 bits", func() *testVarDCT {
			v := hfTestFrame(Passes{NumPasses: 2, Shift: []uint32{3, 0}}, &testHF{numHistograms: 1, passes: []testHFPass{
				{groups: []testHFGroup{{values: append([]uint32{1, p(-1 << 28)}, zeros(8)...)}}},
				{groups: []testHFGroup{{values: zeros(9)}}},
			}})
			return v
		}(), ""},
		{"histogram set beyond those coded", histogramFrame([]uint32{0, 3}, nil), "histogram set 3 of 3"},
		{"symbol after the last", histogramFrame(nil, []testSymbol{{cluster: 2}}), "final ANS state"},
		{"Lehmer code number beyond the elements", func() *testVarDCT {
			v := frame(zeros(9)...)
			v.hf.passes[0].orders = lehmerOrders(1, []uint32{1, 63}, []uint32{0}, []uint32{0})
			return v
		}(), "Lehmer code number 63"},
		{"permutation of more numbers than elements", func() *testVarDCT {
			v := frame(zeros(9)...)
			v.hf.passes[0].orders = lehmerOrders(1, []uint32{64}, []uint32{0}, []uint32{0})
			return v
		}(), "permutation of 64 numbers given for 63"},
		{"identity mode for a DCT16 table", withTables(4, func(w *bitWriter) { w.u(3, quantIdentity) }), "larger varblock"},
		{"AFV mode for a DCT16 table", withTables(4, func(w *bitWriter) { w.u(3, quantAFV) }), "table 4 of mode 5"},
		{"weight too small", withTables(1, func(w *bitWriter) { w.u(3, quantIdentity); w.f16(0) }), "quantisation weight 0"},
		{"negative weight of a table in use", identity(DCT16, Identity), "table 1 with weight -64"},
		{"negative weight of a table not in use", identity(), ""},
		{"first distance band of 0", withTables(0, func(w *bitWriter) { w.u(3, quantDCT); w.u(4, 0); f16s(w, 0, 1, 1) }), "first distance band 0"},
		{"distance band that underflows", withTables(0, func(w *bitWriter) {
			w.u(3, quantDCT)
			w.u(4, 1)
			f16s(w, 1.0/(1<<24), -65504, 1, 0, 1, 0)
		}), "distance band"},
		{"distance band that overflows", withTables(0, func(w *bitWriter) {
			w.u(3, quantDCT)
			w.u(4, 15)
			for range 3 {
				w.f16(65504)
				for range 15 {
					w.f16(65504)
				}
			}
		}), "with weight"},
		{"AFV band of 0", withTables(10, func(w *bitWriter) {
			w.u(3, quantAFV)
			for range 3 {
				f16s(w, 1, 2, 3, 4, 5, 0, 0, 0, 0)
			}
			w.u(4, 0)
			f16s(w, 1, 1, 1)
			w.u(4, 0)
			f16s(w, 1, 1, 1)
		}), ""}, // no AFV varblock
		{"RAW weight of 0", withTables(0, rawTable(t, 1, 100, 0)), "RAW quantisation table 0 with weight 0"},
		{"RAW denominator of 0", withTables(0, rawTable(t, 0, -1, 0)), "denominator 0"},
		{"RAW weights at the largest denominator", withTables(0, rawTable(t, 65504, -1, 0)), ""},
		{"RAW weight below 10^-8", withTables(0, rawTable(t, 65504, 5, 1<<20)), "table 0 with weight 1.4559024e-11"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cs, h, fr := tc.v.encode(t)
			hf, err := decodeVarDCT(cs, h, fr)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				if err := checkHF(hf, h, fr); err != nil {
					t.Error(err)
				}
				return
			}
			var fe FormatError
			if !errors.As(err, &fe) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("returned %v, want a FormatError with %q", err, tc.want)
			}
		})
	}
	if _, err := DecodeHF(nil, nil, &Frame{Header: FrameHeader{Encoding: Modular}}, nil); err == nil {
		t.Error("DecodeHF of a Modular frame returned no error")
	}
}

// TestDecodeHFFixtures decodes the HF of the VarDCT frames of the
// fixtures, which cjxl wrote, to the end of their section.
func TestDecodeHFFixtures(t *testing.T) {
	for _, fx := range varDCTFixtures {
		if fx.kind != "nil" {
			continue
		}
		t.Run(fx.name, func(t *testing.T) {
			b := readFixture(t, fx.name)
			p, err := parseFile(b)
			if err != nil {
				t.Fatal(err)
			}
			fr := p.frames[len(p.frames)-1]
			lf, err := DecodeLF(p.codestream, p.headers, fr)
			if err != nil {
				t.Fatal(err)
			}
			hf, err := DecodeHF(p.codestream, p.headers, fr, lf)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkHF(hf, p.headers, fr); err != nil {
				t.Error(err)
			}
			if r := lf.modular.global; r.remaining() >= 8 {
				t.Errorf("%d bits left in the section", r.remaining())
			}
			for i, m := range imagetest.Mutations(b, 2, 300) {
				p, err := parseFile(m)
				if err != nil {
					continue
				}
				fr := p.frames[len(p.frames)-1]
				hf, err := decodeVarDCT(p.codestream, p.headers, fr)
				switch k := errorKind(err); k {
				case "nil":
					if err := checkHF(hf, p.headers, fr); err != nil {
						t.Errorf("mutation %d: %v", i, err)
					}
				case "format", "unsupported", "eof":
				default:
					t.Errorf("mutation %d: returned %v", i, err)
				}
			}
		})
	}
}
