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

// The colour transforms of the colour channels of a frame, after its
// inverse transforms: XYB to linear RGB, and YCbCr to RGB after chroma
// subsampled channels are upsampled (Sneyers et al. 2025, Sections 4.2.1
// to 4.2.3; the stages that PassesDecoderState::PreparePipeline in
// libjxl's lib/jxl/dec_cache.cc adds).

// defaultOpsinInverse is the inverse XYB transform of an image whose
// custom transform data codes none (kDefaultInverseOpsinAbsorbanceMatrix
// and kNegOpsinAbsorbanceBiasRGB in libjxl's lib/jxl/cms/opsin_params.h,
// and kDefaultQuantBias in lib/jxl/quantizer.h): the inverse of the
// matrix that mixes linear RGB, and the negated bias of each mix,
// 0.0037930732552754493, that Section 4.2.1 gives.
var defaultOpsinInverse = OpsinInverseMatrix{
	Matrix: [3][3]float32{
		{11.031566901960783, -9.866943921568629, -0.16462299647058826},
		{-3.254147380392157, 4.418770392156863, -0.16462299647058826},
		{-3.6588512862745097, 2.7129230470588235, 1.9459282392156863},
	},
	Biases:      [3]float32{-0.0037930732552754493, -0.0037930732552754493, -0.0037930732552754493},
	QuantBiases: defaultQuantBiases,
}

// xybToLinear converts the X, Y and B of p, in place, to linear RGB
// (Sneyers et al. 2025, Section 4.2.1; XybToRgb in libjxl's
// lib/jxl/dec_xyb-inl.h): the sum and the difference of Y and X, and B,
// each less the cube root of the negated bias of its mix, are cubed,
// the negated bias is added, and the matrix of m unmixes them. The
// matrix is scaled by 255 / intensityTarget, so that 1 is white at the
// intensity target of the image (InitSIMDInverseMatrix in
// lib/jxl/opsin_params.cc).
func xybToLinear(p *[3]Plane, m *OpsinInverseMatrix, intensityTarget float32) {
	var mat [3][3]float32
	scale := 255 / intensityTarget
	for i := range mat {
		for j := range mat[i] {
			mat[i][j] = m.Matrix[i][j] * scale
		}
	}
	var cbrt [3]float32
	for c, b := range m.Biases {
		cbrt[c] = float32(math.Cbrt(float64(b)))
	}
	for i, y := range p[1].Pix {
		x, b := p[0].Pix[i], p[2].Pix[i]
		l := y + x - cbrt[0]
		n := y - x - cbrt[1]
		s := b - cbrt[2]
		l = l*l*l + m.Biases[0]
		n = n*n*n + m.Biases[1]
		s = s*s*s + m.Biases[2]
		for c := range p {
			p[c].Pix[i] = mat[c][0]*l + mat[c][1]*n + mat[c][2]*s
		}
	}
}

// The factors of Cb and Cr in R, G and B of the YCbCr of JPEG, which JFIF
// defines (ITU-T T.871, Clause 7; the YCbCr stage of libjxl's
// lib/jxl/render_pipeline/stage_ycbcr.cc).
const (
	crR = 1.402
	cbG = -0.114 * 1.772 / 0.587
	crG = -0.299 * 1.402 / 0.587
	cbB = 1.772
)

// ycbcrToRGB converts the Cb, Y and Cr of p, in place, to R, G and B,
// with Y offset by 128/255, as Section 4.2.2 gives.
func ycbcrToRGB(p *[3]Plane) {
	for i, y := range p[1].Pix {
		cb, cr := p[0].Pix[i], p[2].Pix[i]
		y += 128.0 / 255
		p[0].Pix[i] = y + crR*cr
		p[1].Pix[i] = y + cbG*cb + crG*cr
		p[2].Pix[i] = y + cbB*cb
	}
}

// upsampleChroma returns the samples of p, which a channel subsampled
// across if horizontal is true and down otherwise holds, upsampled by 2
// in that direction: each sample becomes two, each three quarters of it
// and a quarter of the sample next to it on its side, mirrored at the
// edges (the chroma upsampling stages of libjxl's
// lib/jxl/render_pipeline/stage_chroma_upsampling.cc, which libjxl's
// render pipeline mirrors as Mirror in lib/jxl/image_ops.h does). It
// keeps the first n samples of that direction.
func upsampleChroma(p Plane, horizontal bool, n int) Plane {
	if horizontal {
		out := Plane{Width: n, Height: p.Height, Pix: make([]float32, n*p.Height)}
		for y := range p.Height {
			in := p.Pix[y*p.Width : (y+1)*p.Width]
			o := out.Pix[y*n : (y+1)*n]
			for x := range n {
				sx := x / 2
				next := sx - 1
				if x%2 == 1 {
					next = sx + 1
				}
				next = min(max(next, 0), p.Width-1)
				o[x] = 0.25*in[next] + 0.75*in[sx]
			}
		}
		return out
	}
	out := Plane{Width: p.Width, Height: n, Pix: make([]float32, p.Width*n)}
	for y := range n {
		sy := y / 2
		next := sy - 1
		if y%2 == 1 {
			next = sy + 1
		}
		next = min(max(next, 0), p.Height-1)
		in, nb := p.Pix[sy*p.Width:(sy+1)*p.Width], p.Pix[next*p.Width:(next+1)*p.Width]
		o := out.Pix[y*p.Width : (y+1)*p.Width]
		for x := range o {
			o[x] = 0.25*nb[x] + 0.75*in[x]
		}
	}
	return out
}
