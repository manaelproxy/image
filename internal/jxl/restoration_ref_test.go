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

// refChannels are three channels of w × h samples in float64, row by
// row, for the plain model of the restoration filters.
type refChannels struct {
	w, h int
	pix  [3][]float64
}

// at returns the sample at x, y of channel c, mirrored at the edges with
// the edge sample repeated, however far outside x and y are.
func (r *refChannels) at(c, x, y int) float64 {
	for x < 0 || x >= r.w {
		if x < 0 {
			x = -x - 1
		} else {
			x = 2*r.w - 1 - x
		}
	}
	for y < 0 || y >= r.h {
		if y < 0 {
			y = -y - 1
		} else {
			y = 2*r.h - 1 - y
		}
	}
	return r.pix[c][y*r.w+x]
}

// refRestore applies the restoration filters f to the channels in in
// float64, as Sneyers et al. 2025, Section 7.2, and the stages of
// libjxl's decoder describe them, each stage computing every sample
// from the samples of the stage before: the Gabor-like transform, and
// then the stages of the edge-preserving filter that its number of
// iterations selects. invSigma gives epfInvSigmaNum divided by the sigma
// of each 8×8 block, blocksX across.
func refRestore(in refChannels, f *RestorationFilter, invSigma []float32, blocksX int) refChannels {
	r := in
	if f.Gaborish {
		r = refGaborish(r, f)
	}
	if f.EPFIterations >= 3 {
		r = refEPF(r, f, invSigma, blocksX, 0)
	}
	if f.EPFIterations >= 1 {
		r = refEPF(r, f, invSigma, blocksX, 1)
	}
	if f.EPFIterations >= 2 {
		r = refEPF(r, f, invSigma, blocksX, 2)
	}
	return r
}

// refGaborish returns the convolution of in with the 3 × 3 kernel of
// each channel: 1 at the centre, the first weight beside it and the
// second at the corners, divided by its sum.
func refGaborish(in refChannels, f *RestorationFilter) refChannels {
	out := refChannels{w: in.w, h: in.h}
	for c := range out.pix {
		out.pix[c] = make([]float64, in.w*in.h)
		w1, w2 := float64(f.GaborishWeights[c][0]), float64(f.GaborishWeights[c][1])
		for y := range in.h {
			for x := range in.w {
				var sum float64
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						k := 1.0
						switch dx*dx + dy*dy {
						case 1:
							k = w1
						case 2:
							k = w2
						}
						sum += k * in.at(c, x+dx, y+dy)
					}
				}
				out.pix[c][y*in.w+x] = sum / (1 + 4*w1 + 4*w2)
			}
		}
	}
	return out
}

// refEPF returns stage 0, 1 or 2 of the edge-preserving filter of in.
// Stage 0 weighs the samples at a Manhattan distance of 1 or 2, and the
// others those at 1. Stages 0 and 1 measure the distance of a sample as
// the sum of the absolute differences between the plus sign of five
// samples around it and that around the sample filtered, and stage 2 as
// the absolute difference of the samples alone, each channel's times its
// scale. The weight of a sample is max(0, 1 + distance · invSigma ·
// 1.65 · the sigma scale of the stage), times the border multiplier in
// the first and last row and column of a block, and the sample
// filtered has weight 1. A block of invSigma below epfMinInvSigma is
// copied.
func refEPF(in refChannels, f *RestorationFilter, invSigma []float32, blocksX, stage int) refChannels {
	out := refChannels{w: in.w, h: in.h}
	for c := range out.pix {
		out.pix[c] = make([]float64, in.w*in.h)
	}
	scale := 1.65
	switch stage {
	case 0:
		scale *= float64(f.EPFPass0SigmaScale)
	case 2:
		scale *= float64(f.EPFPass2SigmaScale)
	}
	reach := 1
	if stage == 0 {
		reach = 2
	}
	plus := [][2]int{{0, 0}, {-1, 0}, {1, 0}, {0, -1}, {0, 1}}
	if stage == 2 {
		plus = plus[:1]
	}
	for y := range in.h {
		for x := range in.w {
			s := invSigma[y/8*blocksX+x/8]
			if s < epfMinInvSigma {
				for c := range out.pix {
					out.pix[c][y*in.w+x] = in.at(c, x, y)
				}
				continue
			}
			k := float64(s) * scale
			if x%8 == 0 || x%8 == 7 || y%8 == 0 || y%8 == 7 {
				k *= float64(f.EPFBorderSADMul)
			}
			wsum := 1.0
			var acc [3]float64
			for c := range acc {
				acc[c] = in.at(c, x, y)
			}
			for dy := -reach; dy <= reach; dy++ {
				for dx := -reach; dx <= reach; dx++ {
					if m := abs(dx) + abs(dy); m == 0 || m > reach {
						continue
					}
					var dist float64
					for c := range acc {
						var d float64
						for _, q := range plus {
							d += math.Abs(in.at(c, x+q[0], y+q[1]) - in.at(c, x+dx+q[0], y+dy+q[1]))
						}
						dist += d * float64(f.EPFChannelScale[c])
					}
					w := max(0, 1+dist*k)
					wsum += w
					for c := range acc {
						acc[c] += w * in.at(c, x+dx, y+dy)
					}
				}
			}
			for c := range acc {
				out.pix[c][y*in.w+x] = acc[c] / wsum
			}
		}
	}
	return out
}

// abs returns |v|.
func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
