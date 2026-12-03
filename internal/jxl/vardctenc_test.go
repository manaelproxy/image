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
	"math"
	"math/rand/v2"
	"slices"
	"testing"
)

// encodeVarDCTFrame returns a codestream of an 8-bit XYB image of the
// size of xyb, with the default inverse XYB transform and quant biases,
// whose only frame writeVarDCTFrame writes from xyb, q and quant, and
// what ParseHeaders and ParseFrame read of it. It returns the error of
// writeVarDCTFrame.
func encodeVarDCTFrame(t testing.TB, xyb *[3]Plane, q quantizer, quant int32) ([]byte, *Headers, *Frame, error) {
	t.Helper()
	h, _ := varDCTHeaders(uint32(xyb[0].Width), uint32(xyb[0].Height))
	h.Transform = CustomTransformData{}
	cs := encodeHeaders(h)
	h, err := ParseHeaders(cs, 5)
	if err != nil {
		t.Fatal(err)
	}
	var w bitWriter
	if err := writeVarDCTFrame(&w, &h.Metadata, h.Size, xyb, nil, q, quant); err != nil {
		return nil, nil, nil, err
	}
	cs = append(cs, w.b...)
	fr, err := ParseFrame(cs, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	return cs, h, fr, nil
}

// randomLinear returns an image of width × height pixels of linear RGB
// that varies smoothly, with noise, from the seed.
func randomLinear(width, height int, seed uint64) [3]Plane {
	rng := rand.New(rand.NewPCG(seed, 1))
	var p [3]Plane
	for c := range p {
		p[c] = Plane{Width: width, Height: height, Pix: make([]float32, width*height)}
		fx, fy := rng.Float64()*0.2, rng.Float64()*0.2
		for y := range height {
			for x := range width {
				v := 0.5 + 0.4*math.Sin(fx*float64(x)+fy*float64(y)+float64(c)) + 0.1*(rng.Float64()-0.5)
				p[c].Pix[y*width+x] = float32(v)
			}
		}
	}
	return p
}

// randomXYB returns the XYB of randomLinear of width, height and seed.
func randomXYB(width, height int, seed uint64) [3]Plane {
	p := randomLinear(width, height, seed)
	linearToXYB(&p, 255)
	return p
}

// checkEncodedLF checks what DecodeLF decodes of the frame fr of codestream cs,
// of headers h, against the XYB samples xyb that writeVarDCTFrame
// encoded with the quantiser q and quantisation quant: the varblocks are
// those that quantizeHF chooses, each of quantisation quant, and cover
// every block once, with sharpness 0 and no colour correlation, and each
// sample of the dequantised LF image is within half a step of the LF
// sample of its block that quantizeHF gives, and of a millionth of the
// sample more for the rounding of float32.
func checkEncodedLF(t *testing.T, cs []byte, h *Headers, fr *Frame, xyb *[3]Plane, q quantizer, quant int32) {
	t.Helper()
	lf, err := DecodeLF(cs, h, fr)
	if err != nil {
		t.Fatal(err)
	}
	d := &fr.Dimensions
	if len(lf.Groups) != int(d.NumLFGroups()) {
		t.Fatalf("%d LF groups, want %d", len(lf.Groups), d.NumLFGroups())
	}
	steps := q.lfSteps(&defaultLFFactors)
	var tables [numQuantTables]quantEncoding
	qf, err := quantizeHF(xyb, d, frameDequantizer(&fr.Header, q, &tables), q.lfSteps(&defaultLFFactors), quant)
	if err != nil {
		t.Fatal(err)
	}
	for i := range lf.Groups {
		g := &lf.Groups[i]
		var want []Varblock
		for y := g.Y0; y < g.Y0+g.Height; y++ {
			for x := g.X0; x < g.X0+g.Width; x++ {
				if tt := qf.types[y*int(d.BlocksX)+x]; tt != noVarblock {
					want = append(want, Varblock{X: x, Y: y, Type: tt, Quant: quant})
				}
			}
		}
		if !slices.Equal(g.Varblocks, want) {
			t.Fatalf("LF group %d: varblocks %+v, want %+v", i, g.Varblocks, want)
		}
		covered := make([]int, g.Width*g.Height)
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			for y := v.Y; y < v.Y+bh; y++ {
				for x := v.X; x < v.X+bw; x++ {
					covered[(y-g.Y0)*g.Width+x-g.X0]++
				}
			}
		}
		for j, n := range covered {
			if n != 1 {
				t.Fatalf("LF group %d: block %d covered %d times", i, j, n)
			}
		}
		for j := range g.Sharpness {
			if g.Sharpness[j] != 0 {
				t.Fatalf("LF group %d: sharpness %d at block %d", i, g.Sharpness[j], j)
			}
		}
		for j := range g.YToX {
			if g.YToX[j] != 0 || g.YToB[j] != 0 {
				t.Fatalf("LF group %d: colour correlation %d, %d in tile %d", i, g.YToX[j], g.YToB[j], j)
			}
		}
		for c := range g.LF {
			p := &g.LF[c]
			if p.Width != g.Width || p.Height != g.Height {
				t.Fatalf("LF group %d: LF of channel %d is %d×%d", i, c, p.Width, p.Height)
			}
			for y := range p.Height {
				for x := range p.Width {
					got := p.Pix[y*p.Width+x]
					want := qf.lf[c].Pix[(g.Y0+y)*qf.lf[c].Width+g.X0+x]
					if diff := math.Abs(float64(got - want)); diff > float64(steps[c])/2+1e-6*math.Abs(float64(want)) {
						t.Fatalf("LF group %d: LF of channel %d at %d, %d is %g, want %g within %g", i, c, x, y, got, want, steps[c]/2)
					}
				}
			}
		}
	}
}

// TestEncodeLF encodes the LF image and the HF metadata of frames of one
// group, of several groups and of several LF groups across and down,
// with fine and coarse quantisers, and decodes them back.
func TestEncodeLF(t *testing.T) {
	sizes := [][2]int{{1, 1}, {13, 7}, {64, 64}, {300, 260}, {2056, 9}, {9, 2060}}
	quants := []struct {
		q     quantizer
		quant int32
	}{
		{quantizer{globalScale: 5000, quantLF: 20}, 7},
		{quantizer{globalScale: 1, quantLF: 1}, 1},
		{quantizer{globalScale: 65536, quantLF: 64}, 256},
	}
	for _, size := range sizes {
		for k, qc := range quants {
			xyb := randomXYB(size[0], size[1], uint64(size[0]*size[1]+k))
			cs, h, fr, err := encodeVarDCTFrame(t, &xyb, qc.q, qc.quant)
			if err != nil {
				t.Fatalf("%d×%d, quantiser %+v: %v", size[0], size[1], qc.q, err)
			}
			checkEncodedLF(t, cs, h, fr, &xyb, qc.q, qc.quant)
		}
	}
}

// TestEncodeLFErrors checks the errors of encodeLF for quantisers that
// cannot be coded and for LF samples beyond the range of the quantiser.
func TestEncodeLFErrors(t *testing.T) {
	xyb := randomXYB(16, 8, 1)
	for _, c := range []struct {
		name  string
		q     quantizer
		quant int32
		want  error
	}{
		{"zero global scale", quantizer{globalScale: 0, quantLF: 1}, 1, errQuantizer},
		{"global scale too large", quantizer{globalScale: 8193 + 1<<16, quantLF: 1}, 1, errQuantizer},
		{"zero LF quantisation", quantizer{globalScale: 1, quantLF: 0}, 1, errQuantizer},
		{"LF quantisation too large", quantizer{globalScale: 1, quantLF: 2 + 1<<16}, 1, errQuantizer},
		{"fine LF quantisation", quantizer{globalScale: 1 << 16, quantLF: 1 << 16}, 1, errLFRange},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, _, _, err := encodeVarDCTFrame(t, &xyb, c.q, c.quant); !errors.Is(err, c.want) {
				t.Errorf("error %v, want %v", err, c.want)
			}
		})
	}
	for _, quant := range []int32{0, -1, maxQuant + 1} {
		if _, _, _, err := encodeVarDCTFrame(t, &xyb, quantizer{globalScale: 1, quantLF: 1}, quant); err == nil {
			t.Errorf("quantisation %d: no error", quant)
		}
	}
	// Samples that are all the same have HF coefficients of 0, and so
	// only the LF image out of range.
	for _, v := range []float32{1e30, -1e30} {
		bad := randomXYB(16, 8, 1)
		for i := range bad[1].Pix {
			bad[1].Pix[i] = v
		}
		if _, _, _, err := encodeVarDCTFrame(t, &bad, quantizer{globalScale: 5000, quantLF: 20}, 1); !errors.Is(err, errLFRange) {
			t.Errorf("Y samples %g: error %v, want %v", v, err, errLFRange)
		}
	}
}

// TestVarDCTFrameHeader checks that the header of the frame survives
// coding and has neither restoration filter.
func TestVarDCTFrameHeader(t *testing.T) {
	h, _ := varDCTHeaders(300, 200)
	f := vardctFrameHeader(&h.Metadata, h.Size)
	var w bitWriter
	w.frameHeader(&f, &h.Metadata, h.Size)
	got := readFrameHeader(newBitReader(w.b), &h.Metadata, h.Size, false)
	if got.Encoding != VarDCT || got.ColorTransform != ColorTransformXYB || got.Filter.Gaborish || got.Filter.EPFIterations != 0 ||
		got.Flags != 0 || got.XQMScale != 3 || got.BQMScale != 2 || got.Passes.NumPasses != 1 || !got.IsLast {
		t.Errorf("frame header %+v", got)
	}
	if d := got.dimensions(); d.GroupDim != 256 {
		t.Errorf("groups of %d", d.GroupDim)
	}
}
