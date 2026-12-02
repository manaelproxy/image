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
	"math"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// checkColor checks that the colour channels out are of the size of
// frame fr, as ReconstructColor must return them.
func checkColor(out [3]Plane, fr *Frame) error {
	w, h := int(fr.Dimensions.Width), int(fr.Dimensions.Height)
	for c, p := range out {
		if p.Width != w || p.Height != h || len(p.Pix) != w*h {
			return fmt.Errorf("channel %d of %d × %d and %d samples, want %d × %d", c, p.Width, p.Height, len(p.Pix), w, h)
		}
	}
	return nil
}

// lowestBasis returns the lowest frequencies, n of them, of a DCT of 8n
// samples whose inverse has as the means of its blocks of 8 the samples
// lf, solved here as a system of n equations, for n of 1 or 2.
func lowestBasis(lf []float64) []float64 {
	n := len(lf)
	if n == 1 {
		return []float64{lf[0]}
	}
	// The mean over each block of the basis functions of frequencies 0
	// and 1.
	var m [2][2]float64
	for j := range 2 {
		for f := range 2 {
			for i := range 8 {
				m[j][f] += dctBasis(16, f, 8*j+i) / 8
			}
		}
	}
	det := m[0][0]*m[1][1] - m[0][1]*m[1][0]
	return []float64{
		(lf[0]*m[1][1] - lf[1]*m[0][1]) / det,
		(lf[1]*m[0][0] - lf[0]*m[1][0]) / det,
	}
}

// TestReconstructColor reconstructs a frame of 21 × 13 pixels, of a
// DCT16 and two DCT8 to its right, with an LF image of its own, a
// colour correlation for its tile, scales of X and B of 3 and 1, a
// custom inverse XYB transform, the smoothing of the LF image skipped and
// no restoration filter, and checks it against the pixels
// computed here from the decoded LF image and coefficients: each
// coefficient dequantised by its weight of the library's table, its bias
// of the custom transform and its scales, X and B adding Y times their
// ratios; the lowest
// frequencies solved so that each block has its LF sample as its mean;
// the sums of the basis functions evaluated directly; and the XYB that
// they give converted to linear RGB by the custom matrix.
func TestReconstructColor(t *testing.T) {
	h, f := varDCTHeaders(21, 13)
	f.Flags |= FlagSkipAdaptiveLFSmoothing
	f.Filter.Gaborish, f.Filter.EPFIterations = false, 0
	f.XQMScale, f.BQMScale = 3, 1
	g := dct8Group(3, 2)
	g.types[0] = int32(DCT16)
	g.count = 2
	g.quants = []int32{3, 6, 9}
	g.ytox, g.ytob = []int32{5}, []int32{-3}
	for c := range g.lf {
		for i := range g.lf[c].Pix {
			g.lf[c].Pix[i] = int32((i*5+c*7)%11) - 5
		}
	}
	hf := &testHF{numHistograms: 1, passes: []testHFPass{{groups: []testHFGroup{{values: []uint32{
		3, p(5), 0, p(-2), p(1), 0, 2, p(1), 0, 0, 0, p(3), // DCT16: X, Y and B
		1, p(-3), 0, 0, // DCT8 at 2, 0: Y
		1, p(2), 0, 1, 0, p(4), 0, // DCT8 at 2, 1: Y, X
	}}}}}}
	v := &testVarDCT{h: h, f: f, quant: quantizer{globalScale: 30000, quantLF: 16}, groups: []testLFGroup{g}, hf: hf}
	cs, h, fr := v.encode(t)
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	hfd, err := DecodeHF(cs, h, fr, lf)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReconstructColor(h, fr, lf, hfd)
	if err != nil {
		t.Fatal(err)
	}

	lfg, hg := &lf.Groups[0], &hfd.Groups[0]
	xRatio, bRatio := 5.0/84, 1-3.0/84
	muls := [3]float64{65536.0 / 30000 / 1.25, 65536.0 / 30000, 65536.0 / 30000 * 1.25}
	// The headers of xyb have a custom inverse XYB transform, of quant
	// biases and a matrix of their own.
	opsin := h.Transform.OpsinInverse
	if opsin == nil {
		t.Fatal("headers without a custom inverse XYB transform")
	}
	dq := &dequantizer{biases: opsin.QuantBiases}
	var xyb [3][24 * 16]float64
	var offset int
	for _, vb := range hg.Varblocks {
		bw, bh := vb.Type.Blocks()
		rows, cols := 8*bh, 8*bw
		size := rows * cols
		w, err := (&quantEncoding{mode: quantLibrary}).weights(int(transformQuantTable[vb.Type]))
		if err != nil {
			t.Fatal(err)
		}
		var deq [3][]float64
		for c := range deq {
			deq[c] = make([]float64, size)
			for k, q := range hg.Coeffs[c][offset : offset+size] {
				deq[c][k] = float64(dq.bias(c, q)) / float64(w[c*size+k]) * muls[c] / float64(vb.Quant)
			}
		}
		for k := range size {
			deq[0][k] += xRatio * deq[1][k]
			deq[2][k] += bRatio * deq[1][k]
		}
		for c := range deq {
			// The lowest frequencies: across each row of blocks, then down
			// each column of frequencies.
			l := &lfg.LF[c]
			across := make([][]float64, bh)
			for by := range bh {
				row := make([]float64, bw)
				for bx := range bw {
					row[bx] = float64(l.Pix[(vb.Y+by)*l.Width+vb.X+bx])
				}
				across[by] = lowestBasis(row)
			}
			for u := range bw {
				col := make([]float64, bh)
				for by := range bh {
					col[by] = across[by][u]
				}
				for v, llf := range lowestBasis(col) {
					deq[c][u*cols+v] = llf // square: row across, column down
				}
			}
			for r := range rows {
				for q := range cols {
					var sum float64
					for a := range rows {
						for b := range cols {
							sum += deq[c][a*cols+b] * dctBasis(cols, a, q) * dctBasis(rows, b, r)
						}
					}
					xyb[c][(8*vb.Y+r)*24+8*vb.X+q] = sum
				}
			}
		}
		offset += size
	}
	var want [3]Plane
	for c := range want {
		want[c] = Plane{Width: 21, Height: 13, Pix: make([]float32, 21*13)}
		for y := range 13 {
			for x := range 21 {
				want[c].Pix[y*21+x] = float32(xyb[c][y*24+x])
			}
		}
	}
	xybToLinear(&want, opsin, h.Metadata.ToneMapping.IntensityTarget)
	for c := range got {
		if got[c].Width != 21 || got[c].Height != 13 {
			t.Fatalf("channel %d of %d × %d, want 21 × 13", c, got[c].Width, got[c].Height)
		}
		for i, w := range want[c].Pix {
			if d := math.Abs(float64(got[c].Pix[i] - w)); d > 1e-5 {
				t.Errorf("channel %d at %d, %d: %g, want %g", c, i%21, i/21, got[c].Pix[i], w)
			}
		}
	}

	// A Modular frame is not reconstructed.
	modular := *fr
	modular.Header.Encoding = Modular
	if _, err := ReconstructColor(h, &modular, lf, hfd); err == nil {
		t.Error("Modular frame: no error")
	}
}

// TestReconstructColorFixtures reconstructs the colour channels of the
// VarDCT frames of the fixtures, which cjxl wrote, and checks that they
// are of the size of the frame and finite; their values, which the
// restoration filters of the fixtures change, are checked against djxl
// by the interop tests. Mutations of the fixtures whose HF decodes must
// reconstruct too.
func TestReconstructColorFixtures(t *testing.T) {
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
			out, err := ReconstructColor(p.headers, fr, lf, hf)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkColor(out, fr); err != nil {
				t.Fatal(err)
			}
			for c, pl := range out {
				for i, v := range pl.Pix {
					if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
						t.Fatalf("channel %d, sample %d is %g", c, i, v)
					}
				}
			}
			for i, m := range imagetest.Mutations(b, 2, 300) {
				p, err := parseFile(m)
				if err != nil {
					continue
				}
				fr := p.frames[len(p.frames)-1]
				lf, err := DecodeLF(p.codestream, p.headers, fr)
				if err != nil {
					continue
				}
				hf, err := DecodeHF(p.codestream, p.headers, fr, lf)
				if err != nil {
					continue
				}
				out, err := ReconstructColor(p.headers, fr, lf, hf)
				switch k := errorKind(err); k {
				case "nil":
					if err := checkColor(out, fr); err != nil {
						t.Errorf("mutation %d: %v", i, err)
					}
				case "format":
				default:
					t.Errorf("mutation %d: returned %v", i, err)
				}
			}
		})
	}
}
