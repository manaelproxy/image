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

import "math"

// defaultQuantBiases are the biases of the dequantisation of the HF
// coefficients of X, Y and B and the numerator of the others that an
// image has unless its custom transform data codes others
// (kDefaultQuantBias in libjxl's lib/jxl/quantizer.h).
var defaultQuantBiases = [4]float32{
	1 - 0.05465007330715401,
	1 - 0.07005449891748593,
	1 - 0.049935103337343655,
	0.145,
}

// A dequantizer dequantises the HF coefficients of the varblocks of a
// VarDCT frame (Sneyers et al. 2025, Sections 6.3 and 6.4.1; DequantBlock
// and DequantLane in libjxl's lib/jxl/dec_group.cc).
type dequantizer struct {
	// invGlobalScale is the reciprocal of the global scale, and xMul
	// and bMul scale the dequantisation of X and of B.
	invGlobalScale, xMul, bMul float32
	// biases are the biases of each channel and the numerator, of the
	// image's custom transform data or the defaults.
	biases [4]float32
	// tables are the encodings of the quantisation tables of the
	// frame, and matrices their dequantisation matrices, as the
	// varblocks need them.
	tables   *[numQuantTables]quantEncoding
	matrices [numQuantTables][]float32
}

// newDequantizer returns the dequantizer of the VarDCT frame fr of the
// image of headers h, whose LfGlobal lf holds and whose HfGlobal hf
// holds. The X and B scales of the frame header divide the
// dequantisation of X and B by 1.25 for each step above 2, and multiply
// it for each below (PassesDecoderState::Init in libjxl's
// lib/jxl/dec_cache.h).
func newDequantizer(h *Headers, fr *Frame, lf *LF, hf *HF) *dequantizer {
	dq := frameDequantizer(&fr.Header, lf.quant, &hf.quantTables)
	if m := h.Transform.OpsinInverse; m != nil {
		dq.biases = m.QuantBiases
	}
	return dq
}

// frameDequantizer returns the dequantizer of a VarDCT frame of header f
// whose quantiser is q and whose quantisation tables are tables, with the
// default biases, as newDequantizer describes.
func frameDequantizer(f *FrameHeader, q quantizer, tables *[numQuantTables]quantEncoding) *dequantizer {
	return &dequantizer{
		invGlobalScale: float32(float64(globalScaleDenominator) / float64(q.globalScale)),
		xMul:           float32(math.Pow(1/1.25, float64(f.XQMScale)-2)),
		bMul:           float32(math.Pow(1/1.25, float64(f.BQMScale)-2)),
		biases:         defaultQuantBiases,
		tables:         tables,
	}
}

// matrix returns the dequantisation matrix of the transform type t,
// computing it the first time.
func (dq *dequantizer) matrix(t TransformType) ([]float32, error) {
	i := transformQuantTable[t]
	if dq.matrices[i] == nil {
		m, err := dq.tables[i].dequantMatrix(int(i))
		if err != nil {
			return nil, err
		}
		dq.matrices[i] = m
	}
	return dq.matrices[i], nil
}

// bias returns the quantised coefficient q of channel c moved towards 0
// by the biases (AdjustQuantBias in libjxl's lib/jxl/quantizer-inl.h): 1
// becomes the bias of the channel, −1 its negation, and any other the
// coefficient less the numerator divided by it. libjxl approximates the
// division.
func (dq *dequantizer) bias(c int, q int32) float32 {
	switch q {
	case 0:
		return 0
	case 1:
		return dq.biases[c]
	case -1:
		return -dq.biases[c]
	}
	f := float32(q)
	return f - dq.biases[3]/f
}

// dequantize writes to out the dequantised coefficients of X, Y and B of
// varblock v from its quantised coefficients q, nil for a channel that
// does not code it, with the ratios xRatio and bRatio of the colour
// correlation of its tile (Sneyers et al. 2025, Sections 6.3, 6.4.1 and
// 6.5; DequantBlock in libjxl's lib/jxl/dec_group.cc). Each coefficient,
// moved towards 0 by the biases, is multiplied by the weight that the
// dequantisation matrix gives its position and channel, by the global
// scale divided by the quantisation of the varblock and, for X and B, by
// their scales; X and B then add Y times their ratio. The lowest
// frequencies are left for lowestFrequencies to fill.
func (dq *dequantizer) dequantize(v Varblock, q [3][]int32, xRatio, bRatio float32, out *[3][]float32) error {
	m, err := dq.matrix(v.Type)
	if err != nil {
		return err
	}
	bw, bh := v.Type.Blocks()
	size := 64 * bw * bh
	scale := dq.invGlobalScale / float32(v.Quant)
	muls := [3]float32{scale * dq.xMul, scale, scale * dq.bMul}
	for c := range out {
		o := out[c][:size]
		if q[c] == nil {
			clear(o)
			continue
		}
		w := m[c*size : (c+1)*size]
		for k, qk := range q[c][:size] {
			o[k] = dq.bias(c, qk) * (w[k] * muls[c])
		}
	}
	y := out[1][:size]
	for k, yk := range y {
		out[0][k] += xRatio * yk
		out[2][k] += bRatio * yk
	}
	return nil
}

// lfBases holds, for each number n = 2^l of blocks of a side of a
// varblock, 1 to 32, at index l, the n × n values by which
// lowestFrequencies multiplies the LF sample of block j of the side for
// frequency f, at f·n + j: the DCT of n samples whose first coefficient
// is their mean, (√2 / n) cos((2j + 1)fπ / 2n) for f > 0, times the
// factor that makes the DCT of 8n pixels have the samples as the means
// of its blocks, 8 sin(fπ / 16n) / sin(fπ / 2n) (Sneyers et al. 2025,
// Section 6.2; ReinterpretingDCT in libjxl's
// lib/jxl/dec_transforms-inl.h, with the factors of DCTResampleScales in
// lib/jxl/dct_scales.h, which this formula gives).
var lfBases = func() [6][]float32 {
	var b [6][]float32
	for l := range b {
		n := 1 << l
		b[l] = make([]float32, n*n)
		for f := range n {
			for j := range n {
				v := 1 / float64(n)
				if f > 0 {
					a := float64(f) * math.Pi
					v = math.Sqrt2 / float64(n) * math.Cos(float64(2*j+1)*a/float64(2*n)) *
						8 * math.Sin(a/float64(16*n)) / math.Sin(a/float64(2*n))
				}
				b[l][f*n+j] = float32(v)
			}
		}
	}
	return b
}()

// lfBasis returns the values of lfBases for a side of n blocks.
func lfBasis(n int) []float32 {
	l := 0
	for 1<<l < n {
		l++
	}
	return lfBases[l]
}

// lowestFrequencies writes to the coefficients c of a varblock of type t
// its lowest frequencies, one for each of its blocks, from the LF
// samples of its blocks, lf, stride to a row (Sneyers et al. 2025,
// Section 6.2; LowestFrequenciesFromDC in libjxl's
// lib/jxl/dec_transforms-inl.h): those of the DCT of the varblock whose
// inverse has the samples as the means of its blocks. A varblock of one
// block has its sample as its lowest frequency.
func lowestFrequencies(t TransformType, lf []float32, stride int, c []float32) {
	bw, bh := t.Blocks()
	if bw == 1 && bh == 1 {
		c[0] = lf[0]
		return
	}
	cols := 8 * max(bw, bh)
	ky, kx := lfBasis(bh), lfBasis(bw)
	for fy := range bh {
		for fx := range bw {
			var sum float32
			for j := range bh {
				var row float32
				for i := range bw {
					row += lf[j*stride+i] * kx[fx*bw+i]
				}
				sum += row * ky[fy*bh+j]
			}
			if bh < bw {
				c[fy*cols+fx] = sum
			} else {
				c[fx*cols+fy] = sum
			}
		}
	}
}
