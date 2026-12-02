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
	"testing"
)

// encodeLFFrame returns a codestream of an 8-bit XYB image of the size of
// xyb, whose only frame has the header of vardctFrameHeader and the
// sections of encodeLF of xyb, q and quant, with empty HfGlobal and group
// sections, and what ParseHeaders and ParseFrame read of it. It returns
// the error of encodeLF.
func encodeLFFrame(t testing.TB, xyb *[3]Plane, q quantizer, quant int32) ([]byte, *Headers, *Frame, error) {
	t.Helper()
	h, _ := varDCTHeaders(uint32(xyb[0].Width), uint32(xyb[0].Height))
	cs := encodeHeaders(h)
	h, err := ParseHeaders(cs, 5)
	if err != nil {
		t.Fatal(err)
	}
	f := vardctFrameHeader(&h.Metadata, h.Size)
	d := f.dimensions()
	sections, err := encodeLF(xyb, &d, q, quant)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(sections) != 1+int(d.NumLFGroups()) {
		t.Fatalf("%d sections for %d LF groups", len(sections), d.NumLFGroups())
	}
	var out bitWriter
	out.frameHeader(&f, &h.Metadata, h.Size)
	var sizes []uint32
	var body bitWriter
	if tocEntries(&d, 1) == 1 {
		for _, s := range sections {
			body.append(s)
		}
		body.pad()
		sizes = []uint32{uint32(len(body.b))}
	} else {
		for _, s := range sections {
			s.pad()
			sizes = append(sizes, uint32(len(s.b)))
			body.append(s)
		}
		for range tocEntries(&d, 1) - uint64(len(sections)) {
			sizes = append(sizes, 0)
		}
	}
	if err := writeTOC(&out, sizes, nil); err != nil {
		t.Fatal(err)
	}
	out.append(&body)
	cs = append(cs, out.b...)
	fr, err := ParseFrame(cs, h.Len, h, 5)
	if err != nil {
		t.Fatal(err)
	}
	return cs, h, fr, nil
}

// randomXYB returns the XYB of an image of width × height pixels of
// linear RGB that varies smoothly, with noise, from the seed.
func randomXYB(width, height int, seed uint64) [3]Plane {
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
	linearToXYB(&p, 255)
	return p
}

// checkEncodedLF checks what DecodeLF decodes of the frame fr of codestream cs,
// of headers h, against the XYB samples xyb that encodeLF encoded with
// the quantiser q and quantisation quant: every block is a DCT8 varblock
// of quantisation quant, with sharpness 0 and no colour correlation, and
// each sample of the dequantised LF image is within half a step of the
// mean of its block, and of a millionth of the sample more for the
// rounding of float32.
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
	var means [3]Plane
	for c := range means {
		means[c] = lfMeans(&xyb[c], d)
	}
	for i := range lf.Groups {
		g := &lf.Groups[i]
		if len(g.Varblocks) != g.Width*g.Height {
			t.Fatalf("LF group %d: %d varblocks for %d blocks", i, len(g.Varblocks), g.Width*g.Height)
		}
		for j, v := range g.Varblocks {
			x, y := g.X0+j%g.Width, g.Y0+j/g.Width
			if v != (Varblock{X: x, Y: y, Type: DCT8, Quant: quant}) {
				t.Fatalf("LF group %d: varblock %d is %+v", i, j, v)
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
					want := means[c].Pix[(g.Y0+y)*means[c].Width+g.X0+x]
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
			cs, h, fr, err := encodeLFFrame(t, &xyb, qc.q, qc.quant)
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
			if _, _, _, err := encodeLFFrame(t, &xyb, c.q, c.quant); !errors.Is(err, c.want) {
				t.Errorf("error %v, want %v", err, c.want)
			}
		})
	}
	for _, quant := range []int32{0, -1, maxQuant + 1} {
		if _, _, _, err := encodeLFFrame(t, &xyb, quantizer{globalScale: 1, quantLF: 1}, quant); err == nil {
			t.Errorf("quantisation %d: no error", quant)
		}
	}
	for _, v := range []float32{float32(math.NaN()), float32(math.Inf(1)), 1e30} {
		bad := randomXYB(16, 8, 1)
		bad[1].Pix[5] = v
		if _, _, _, err := encodeLFFrame(t, &bad, quantizer{globalScale: 5000, quantLF: 20}, 1); !errors.Is(err, errLFRange) {
			t.Errorf("Y sample %g: error %v, want %v", v, err, errLFRange)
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
