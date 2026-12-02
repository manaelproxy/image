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

// The forward colour transform of the VarDCT encoder: linear RGB to XYB
// (Sneyers et al. 2025, Section 4.2.1; ToXYB in libjxl's
// lib/jxl/enc_xyb.cc), the inverse of xybToLinear with the default
// inverse XYB transform, which is the only one the encoder writes.

// opsinMatrix is the matrix that mixes linear RGB into the three mixes of
// XYB, the inverse of the matrix of defaultOpsinInverse, which the
// article gives as the inverse of this one.
var opsinMatrix = func() mat3 {
	m, ok := mat3From32(defaultOpsinInverse.Matrix).inverse()
	if !ok {
		panic("jxl: the default inverse XYB matrix is singular")
	}
	return m
}()

// linearToXYB converts the linear R, G and B of p, in place, to X, Y and
// B, with 1 the white of intensityTarget, as xybToLinear with
// defaultOpsinInverse converts them back: each mix of the channels,
// scaled by intensityTarget / 255, has the negated bias of
// defaultOpsinInverse added, and its cube root, less the cube root of
// that bias, is taken; X is half the difference of the first two, Y half
// their sum, and B the third.
func linearToXYB(p *[3]Plane, intensityTarget float32) {
	m := opsinMatrix
	scale := float64(intensityTarget) / 255
	for i := range m {
		for j := range m[i] {
			m[i][j] *= scale
		}
	}
	var bias, cbrtBias [3]float64
	for c, b := range defaultOpsinInverse.Biases {
		bias[c] = float64(b)
		cbrtBias[c] = math.Cbrt(bias[c])
	}
	for i := range p[0].Pix {
		mix := m.apply([3]float64{float64(p[0].Pix[i]), float64(p[1].Pix[i]), float64(p[2].Pix[i])})
		var v [3]float64
		for c := range v {
			v[c] = math.Cbrt(mix[c]-bias[c]) + cbrtBias[c]
		}
		p[0].Pix[i] = float32((v[0] - v[1]) / 2)
		p[1].Pix[i] = float32((v[0] + v[1]) / 2)
		p[2].Pix[i] = float32(v[2])
	}
}
