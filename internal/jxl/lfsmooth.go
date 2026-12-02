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

// The weights of the adaptive smoothing of the LF image: of the sample
// itself, of the four next to it and of the four diagonal to it
// (compressed_dc.cc in libjxl's lib/jxl).
const (
	lfSmoothSide   = 0.20345139757231578
	lfSmoothCorner = 0.0334829185968739
	lfSmoothCenter = 1 - 4*(lfSmoothSide+lfSmoothCorner)
)

// smoothLF smooths the LF image of X, Y and B, lf, none of them
// subsampled, whose quantisation steps are steps (Sneyers et al. 2025,
// Section 6.2; AdaptiveDCSmoothing in libjxl's lib/jxl/compressed_dc.cc).
// Each sample but those of the outer rows and columns, which are kept,
// is moved towards the mean of the samples around it, weighted by
// distance, by a factor of 3 − 4·gap, between 0 and 1, where gap is the
// largest difference of the three channels between the sample and the
// mean, in steps, and at least 0.5. The image is unchanged where a
// sample differs from its neighbours by three quarters of a step or
// more, and moves fully to the mean where none differs by more than half
// a step. An image of 2 samples or fewer across or down is kept.
func smoothLF(lf *[3]Plane, steps [3]float32) {
	w, h := lf[0].Width, lf[0].Height
	if w <= 2 || h <= 2 {
		return
	}
	var out [3][]float32
	for c := range out {
		out[c] = make([]float32, len(lf[c].Pix))
		copy(out[c], lf[c].Pix)
	}
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			gap := float32(0.5)
			var mean, at [3]float32
			for c := range lf {
				p := lf[c].Pix[y*w+x-w-1:]
				side := p[1] + p[w] + p[w+2] + p[2*w+1]
				corner := p[0] + p[2] + p[2*w] + p[2*w+2]
				at[c] = p[w+1]
				mean[c] = corner*lfSmoothCorner + side*lfSmoothSide + at[c]*lfSmoothCenter
				gap = max(gap, abs32((at[c]-mean[c])/steps[c]))
			}
			factor := max(3-4*gap, 0)
			for c := range out {
				out[c][y*w+x] = (mean[c]-at[c])*factor + at[c]
			}
		}
	}
	for c := range lf {
		lf[c].Pix = out[c]
	}
}
