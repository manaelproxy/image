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
)

// maxHFCoefficient bounds the magnitude of a quantised HF coefficient, so
// that the decoder's sum of the coefficient over the passes, of 32 bits,
// holds it.
const maxHFCoefficient = math.MaxInt32

// hfZeroThreshold is the dead zone of quantizeHF, a fixed fraction of
// the step: an HF coefficient of magnitude below it, in steps, is
// quantised to 0, and every other is rounded to the nearest integer. A
// coefficient just over half a step would cost a non-zero token whose
// bits are worth more than the error it removes, so a dead zone wider
// than rounding's makes the files smaller at the same quality, as the
// quantisers of MPEG-2 Test Model 5 and of the H.264 reference software
// widen theirs, and as PIK zeroes the coefficients below a fraction of
// their step. It is one constant, chosen on the benchmark corpus with
// BenchmarkJXLSize, the same for every coefficient, channel, image and
// quality: nothing is tried, measured or adapted, as PATENTS.md records.
const hfZeroThreshold = 0.7

// errHFRange is returned for an HF coefficient that the quantiser takes
// beyond maxHFCoefficient, or that is not finite.
var errHFRange = errors.New("jxl: HF coefficient beyond the range of the quantiser")

// dct8Cosines holds, at f·8 + i, the factor of sample i in frequency f of
// the DCT of 8 samples whose first coefficient is their mean, the inverse
// of idct1D: 1/8 for f = 0, and (√2 / 8) cos((2i + 1)fπ / 16) for f > 0.
var dct8Cosines = func() [64]float64 {
	var t [64]float64
	for f := range 8 {
		for i := range 8 {
			v := 1.0 / 8
			if f > 0 {
				v = math.Sqrt2 / 8 * math.Cos(float64((2*i+1)*f)*math.Pi/16)
			}
			t[f*8+i] = v
		}
	}
	return t
}()

// dct8 writes to out the DCT of the 8 × 8 block of p whose top left pixel
// is at x0, y0, the inverse of idct2D of 8 rows and columns: out[fx·8 +
// fy] is the frequency fx across the columns and fy down the rows, and
// out[0] the mean of the block, which the LF image gives (Sneyers et al.
// 2025, Section 6.1). Pixels beyond the edge of p repeat its last column
// and row, as lfMeans repeats them.
func dct8(p *Plane, x0, y0 int, out []float32) {
	// rows[y·8 + fx] is the DCT of row y, and then out the DCT of each
	// of its columns.
	var rows [64]float64
	for y := range 8 {
		row := p.Pix[min(y0+y, p.Height-1)*p.Width:]
		var px [8]float64
		for x := range px {
			px[x] = float64(row[min(x0+x, p.Width-1)])
		}
		for f := range 8 {
			var s float64
			for x, v := range px {
				s += v * dct8Cosines[f*8+x]
			}
			rows[y*8+f] = s
		}
	}
	for fx := range 8 {
		for fy := range 8 {
			var s float64
			for y := range 8 {
				s += rows[y*8+fx] * dct8Cosines[fy*8+y]
			}
			out[fx*8+fy] = float32(s)
		}
	}
}

// quantizeHF returns the groups of an XYB VarDCT frame of layout d, whose
// X, Y and B are xyb, of d.Width × d.Height samples each, and whose
// varblocks are each a DCT8 of quantisation quant, with the quantised HF
// coefficients of each, as DecodeHF returns them. dq gives the steps:
// each coefficient but the lowest frequency, which the LF image gives, is
// divided by the weight of the DCT8 quantisation table at its position
// and channel, by the global scale divided by quant and, for X and B, by
// their scales, and rounded to the nearest integer, or to 0 below
// hfZeroThreshold. X and B are quantised less the dequantised Y, as
// dequantize computes it, times the ratios of the default colour
// correlation, 0 for X and 1 for B, which the decoder adds back (Sneyers
// et al. 2025, Sections 6.3 and 6.4.1). It returns errHFRange for a
// coefficient beyond maxHFCoefficient or that is not finite.
func quantizeHF(xyb *[3]Plane, d *FrameDimensions, dq *dequantizer, quant int32) ([]HFGroup, error) {
	m, err := dq.matrix(DCT8)
	if err != nil {
		return nil, err
	}
	scale := dq.invGlobalScale / float32(quant)
	muls := [3]float32{scale * dq.xMul, scale, scale * dq.bMul}
	var steps [3][64]float32
	for c := range steps {
		for k := range steps[c] {
			steps[c][k] = m[c*64+k] * muls[c]
		}
	}
	cfl := colorCorrelation{colorFactor: defaultColorFactor, baseB: 1}
	xRatio, bRatio := cfl.ratios(0, 0)
	ratios := [3]float32{xRatio, 0, bRatio}

	gb := int(d.GroupDim) / 8
	groups := make([]HFGroup, d.NumGroups())
	var coeffs [3][64]float32
	var y [64]float32
	for i := range groups {
		g := &groups[i]
		g.X0, g.Y0 = i%int(d.GroupsX)*gb, i/int(d.GroupsX)*gb
		g.Width = min(gb, int(d.BlocksX)-g.X0)
		g.Height = min(gb, int(d.BlocksY)-g.Y0)
		n := g.Width * g.Height
		g.Varblocks = make([]Varblock, 0, n)
		for c := range g.Coeffs {
			g.Coeffs[c] = make([]int32, 64*n)
		}
		for by := g.Y0; by < g.Y0+g.Height; by++ {
			for bx := g.X0; bx < g.X0+g.Width; bx++ {
				j := len(g.Varblocks)
				g.Varblocks = append(g.Varblocks, Varblock{X: bx, Y: by, Type: DCT8, Quant: quant})
				for c := range coeffs {
					dct8(&xyb[c], 8*bx, 8*by, coeffs[c][:])
				}
				// Y first, whose dequantised coefficients predict X
				// and B.
				for _, c := range hfChannels {
					q := g.Coeffs[c][64*j : 64*j+64]
					for k := 1; k < 64; k++ {
						v := coeffs[c][k]
						if c != 1 {
							v -= ratios[c] * y[k]
						}
						x := float64(v / steps[c][k])
						var r float64
						if !(math.Abs(x) < hfZeroThreshold) {
							r = math.Round(x)
						}
						if !(math.Abs(r) <= maxHFCoefficient) {
							return nil, errHFRange
						}
						q[k] = int32(r)
						if c == 1 {
							y[k] = dq.bias(1, q[k]) * steps[1][k]
						}
					}
				}
			}
		}
	}
	return groups, nil
}

// hfSymbols returns the symbols of the HF coefficients of group g, whose
// varblocks are DCT8s, in the contexts of the one set of histograms of a
// frame of the block context map bc whose LF samples give every block
// the LF context 0, as decodeGroup reads them (Sneyers et al. 2025,
// Section 6.4.4): for each varblock in raster order, Y, X and B in turn,
// the number of its non-zero coefficients in a context of its
// prediction from the blocks to the left and above, and then each of its
// coefficients in the natural order, after the lowest frequency, up to
// the last non-zero one, in a context of its position, of the non-zero
// coefficients left and of whether the coefficient before was 0.
func hfSymbols(g *HFGroup, bc *blockContextMap) []entropySymbol {
	order := naturalOrder(DCT8)
	numCtx := bc.numContexts
	var counts [3][]int32
	for c := range counts {
		counts[c] = make([]int32, g.Width*g.Height)
	}
	var syms []entropySymbol
	for j, v := range g.Varblocks {
		for _, c := range hfChannels {
			coeffs := g.Coeffs[c][64*j : 64*j+64]
			nonZeros := 0
			for _, at := range order[1:] {
				if coeffs[at] != 0 {
					nonZeros++
				}
			}
			nz := blockNonZeros{counts: counts[c], stride: g.Width, x: v.X - g.X0, y: v.Y - g.Y0, w: 1, h: 1}
			blockCtx := bc.context(c, int(transformOrder[DCT8]), v.Quant, 0)
			syms = append(syms, entropySymbol{
				ctx:   uint32(nonZeroContext(nz.predict())*numCtx + blockCtx),
				value: uint32(nonZeros),
			})
			nz.set(int32(nonZeros))

			histo := numCtx*numNonZeroContexts + numCoeffContexts*blockCtx
			prev := 1
			if nonZeros > 64/16 {
				prev = 0
			}
			for k := 1; k < 64 && nonZeros > 0; k++ {
				q := coeffs[order[k]]
				syms = append(syms, entropySymbol{
					ctx:   uint32(histo + coeffContext(nonZeros, k, 1, 0, prev)),
					value: packSigned(q),
				})
				prev = 0
				if q != 0 {
					prev = 1
					nonZeros--
				}
			}
		}
	}
	return syms
}
