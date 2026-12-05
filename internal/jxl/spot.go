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

// spotChannels returns the indices among the extra channels of the image
// metadata m of its spot colour channels, in order, or nil if it has
// none.
func spotChannels(m *ImageMetadata) []int {
	var spots []int
	for i, e := range m.ExtraChannels {
		if e.Type == SpotColor {
			spots = append(spots, i)
		}
	}
	return spots
}

// renderSpot renders a spot colour channel, of samples spot in floating
// point and of colour and solidity col, into color, the colour channels
// of as many samples, in place (Sneyers et al. 2025, Section 4.3.6;
// SpotColorStage in libjxl's lib/jxl/render_pipeline/stage_spot.cc): the
// channel is the alpha of a layer of its colour over the image, times its
// solidity. Each sample v of colour channel c becomes m · col[c] +
// (1 − m) · v, where m is the spot sample times the solidity, computed in
// float32 with each product rounded, as libjxl's stage computes it where
// the compiler fuses no multiply-add. Neither m nor the result is
// clamped. color holds one channel of a
// greyscale image, which takes the first component of the colour, or
// three.
func renderSpot(color [][]float32, spot []float32, col *[4]float32) {
	solidity := col[3]
	for c, pix := range color {
		k := col[c]
		for i, v := range pix {
			m := float32(solidity * spot[i])
			pix[i] = float32(m*k) + float32((1-m)*v)
		}
	}
}

// spotPlanes returns, for each spot colour channel of the frame of r, in
// the order of spots, its samples in floating point at the size of the
// frame, upsampled if it is coded at a lower resolution.
func (r *renderer) spotPlanes(spots []int) [][]float32 {
	planes := make([][]float32, len(spots))
	for i, e := range spots {
		planes[i] = r.plane(r.numColor+e, 0, 0, r.width, r.height)
	}
	return planes
}

// renderSpots renders each spot colour channel of the image, of the
// indices spots among its extra channels and of samples planes, into
// color, in the order of the image metadata, as libjxl's render pipeline
// renders one after the other.
func (r *renderer) renderSpots(color [][]float32, spots []int, planes [][]float32) {
	for i, e := range spots {
		renderSpot(color, planes[i], &r.h.Metadata.ExtraChannels[e].SpotColor)
	}
}
