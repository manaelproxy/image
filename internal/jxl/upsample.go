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

// The non-separable upsampling of Sneyers et al. 2025, Section 7.3: each
// sample becomes a block of N × N, each sample of which is a weighted sum
// of the 5 × 5 samples around the one it comes from, clamped to the
// smallest and largest of them. The weights of the N × N kernels are
// symmetric, so that 15, 55 or 210 of them give all the kernels of 2×, 4×
// and 8× upsampling.

// Default weights of upsampling by 2, 4 and 8, which the custom
// transform data can replace (Sneyers et al. 2025, Figure 39, which gives
// them rounded; kWeights2, kWeights4 and kWeights8 of
// CustomTransformData::VisitFields in libjxl's
// lib/jxl/image_metadata.cc).
var (
	defaultUpsampling2 = [15]float32{
		-0.01716200, -0.03452303, -0.04022174, -0.02921014, -0.00624645,
		0.14111091, 0.28896755, 0.00278718, -0.01610267, 0.56661550,
		0.03777607, -0.01986694, -0.03144731, -0.01185068, -0.00213539,
	}
	defaultUpsampling4 = [55]float32{
		-0.02419067, -0.03491987, -0.03693351, -0.03094285, -0.00529785,
		-0.01663432, -0.03556863, -0.03888905, -0.03516850, -0.00989469,
		0.23651958, 0.33392945, -0.01073543, -0.01313181, -0.03556694,
		0.13048175, 0.40103025, 0.03951150, -0.02077584, 0.46914198,
		-0.00209270, -0.01484589, -0.04064806, 0.18942530, 0.56279892,
		0.06674400, -0.02335494, -0.03551682, -0.00754830, -0.02267919,
		-0.02363578, 0.00315804, -0.03399098, -0.01359519, -0.00091653,
		-0.00335467, -0.01163294, -0.01610294, -0.00974088, -0.00191622,
		-0.01095446, -0.03198464, -0.04455121, -0.02799790, -0.00645912,
		0.06390599, 0.22963888, 0.00630981, -0.01897349, 0.67537268,
		0.08483369, -0.02534994, -0.02205197, -0.01667999, -0.00384443,
	}
	defaultUpsampling8 = [210]float32{
		-0.02928613, -0.03706353, -0.03783812, -0.03324558, -0.00447632,
		-0.02519406, -0.03752601, -0.03901508, -0.03663285, -0.00646649,
		-0.02066407, -0.03838633, -0.04002101, -0.03900035, -0.00901973,
		-0.01626393, -0.03954148, -0.04046620, -0.03979621, -0.01224485,
		0.29895328, 0.35757708, -0.02447552, -0.01081748, -0.04314594,
		0.23903219, 0.41119301, -0.00573046, -0.01450239, -0.04246845,
		0.17567618, 0.45220643, 0.02287757, -0.01936783, -0.03583255,
		0.11572472, 0.47416733, 0.06284440, -0.02685066, 0.42720050,
		-0.02248939, -0.01155273, -0.04562755, 0.28689496, 0.49093869,
		-0.00007891, -0.01545926, -0.04562659, 0.21238920, 0.53980934,
		0.03369474, -0.02070211, -0.03866988, 0.14229550, 0.56593398,
		0.08045181, -0.02888298, -0.03680918, -0.00542229, -0.02920477,
		-0.02788574, -0.02118180, -0.03942402, -0.00775547, -0.02433614,
		-0.03193943, -0.02030828, -0.04044014, -0.01074016, -0.01930822,
		-0.03620399, -0.01974125, -0.03919545, -0.01456093, -0.00045072,
		-0.00360110, -0.01020207, -0.01231907, -0.00638988, -0.00071592,
		-0.00279122, -0.00957115, -0.01288327, -0.00730937, -0.00107783,
		-0.00210156, -0.00890705, -0.01317668, -0.00813895, -0.00153491,
		-0.02128481, -0.04173044, -0.04831487, -0.03293190, -0.00525260,
		-0.01720322, -0.04052736, -0.05045706, -0.03607317, -0.00738030,
		-0.01341764, -0.03965629, -0.05151616, -0.03814886, -0.01005819,
		0.18968273, 0.33063684, -0.01300105, -0.01372950, -0.04017465,
		0.13727832, 0.36402234, 0.01027890, -0.01832107, -0.03365072,
		0.08734506, 0.38194295, 0.04338228, -0.02525993, 0.56408126,
		0.00458352, -0.01648227, -0.04887868, 0.24585519, 0.62026135,
		0.04314807, -0.02213737, -0.04158014, 0.16637289, 0.65027023,
		0.09621636, -0.03101388, -0.04082742, -0.00904519, -0.02790922,
		-0.02117818, 0.00798662, -0.03995711, -0.01243427, -0.02231705,
		-0.02946266, 0.00992055, -0.03600283, -0.01684920, -0.00111684,
		-0.00411204, -0.01297130, -0.01723725, -0.01022545, -0.00165306,
		-0.00313110, -0.01218016, -0.01763266, -0.01125620, -0.00231663,
		-0.01374149, -0.03797620, -0.05142937, -0.03117307, -0.00581914,
		-0.01064003, -0.03608089, -0.05272168, -0.03375670, -0.00795586,
		0.09628104, 0.27129991, -0.00353779, -0.01734151, -0.03153981,
		0.05686230, 0.28500998, 0.02230594, -0.02374955, 0.68214326,
		0.05018048, -0.02320852, -0.04383616, 0.18459474, 0.71517975,
		0.10805613, -0.03263677, -0.03637639, -0.01394373, -0.02511203,
		-0.01728636, 0.05407331, -0.02867568, -0.01893131, -0.00240854,
		-0.00446511, -0.01636187, -0.02377053, -0.01522848, -0.00333334,
		-0.00819975, -0.02964169, -0.04499287, -0.02745350, -0.00612408,
		0.02727416, 0.19446600, 0.00159832, -0.02232473, 0.74982506,
		0.11452620, -0.03348048, -0.01605681, -0.02070339, -0.00458223,
	}
)

// upsamplingKernels returns the N × N kernels of upsampling by N = 2^shift,
// shift 1 to 3, with the custom weights of t or the default ones: kernel
// N·oy + ox gives the weights, row by row, of the 5 × 5 samples around
// the input sample for output sample ox, oy of its block.
//
// The weights are the upper triangle, row by row, of a symmetric matrix of
// 5N/2 × 5N/2, whose blocks of 5 × 5 are the kernels of the top-left
// quadrant of the block, block ky, kx that of output sample kx, ky; the
// other quadrants mirror them (Sneyers et al. 2025, Figure 39;
// UpsamplingStage in libjxl's lib/jxl/render_pipeline/stage_upsampling.cc).
func upsamplingKernels(shift int, t *CustomTransformData) [][25]float32 {
	var weights []float32
	switch shift {
	case 1:
		weights = t.Upsampling2
		if weights == nil {
			weights = defaultUpsampling2[:]
		}
	case 2:
		weights = t.Upsampling4
		if weights == nil {
			weights = defaultUpsampling4[:]
		}
	default:
		weights = t.Upsampling8
		if weights == nil {
			weights = defaultUpsampling8[:]
		}
	}
	n := 1 << shift
	half := n / 2
	size := 5 * half
	kernels := make([][25]float32, n*n)
	for ky := range half {
		for kx := range half {
			for py := range 5 {
				for px := range 5 {
					i, j := 5*kx+px, 5*ky+py
					lo, hi := min(i, j), max(i, j)
					w := weights[lo*size-lo*(lo-1)/2+hi-lo]
					kernels[ky*n+kx][py*5+px] = w
					kernels[ky*n+n-1-kx][py*5+4-px] = w
					kernels[(n-1-ky)*n+kx][(4-py)*5+px] = w
					kernels[(n-1-ky)*n+n-1-kx][(4-py)*5+4-px] = w
				}
			}
		}
	}
	return kernels
}

// mirror maps a position x outside [0, size) into it by reflecting it at
// the edges, the edge sample repeated (Mirror in libjxl's
// lib/jxl/image_ops.h).
func mirror(x, size int) int {
	for x < 0 || x >= size {
		if x < 0 {
			x = -x - 1
		} else {
			x = 2*size - 1 - x
		}
	}
	return x
}

// fma32 returns a·b + c rounded once to float32, as a fused multiply-add
// does, except where rounding the exact sum first to float64 rounds it to
// another float32. The product of two float32 values is exact in float64,
// so the result is the same whether or not the compiler fuses the
// float64 operations.
func fma32(a, b, c float32) float32 {
	return float32(float64(a)*float64(b) + float64(c))
}

// upsample returns the samples of rect, in the coordinates of the
// upsampled channel, of the channel of w × h samples src upsampled by
// 2^shift with kernels, row by row. Samples outside src are mirrored
// into it, and rect must lie within the upsampled channel.
//
// Each output sample sums the products of the 25 samples and weights in
// three accumulators, the first of which takes the 25th, as libjxl's
// UpsamplingStage::ProcessRowImpl does with fused multiply-adds, which
// the libjxl decoder uses on processors that have them. It then clamps
// the sum to the smallest and largest of the 25 samples.
func upsample(src []float32, w, h, shift int, kernels [][25]float32, x0, y0, x1, y1 int) []float32 {
	n := 1 << shift
	dw := x1 - x0
	dst := make([]float32, dw*(y1-y0))
	var in [25]float32
	for sy := y0 >> shift; sy<<shift < y1; sy++ {
		for sx := x0 >> shift; sx<<shift < x1; sx++ {
			lo, hi := src[sy*w+sx], src[sy*w+sx]
			for iy := range 5 {
				row := src[mirror(sy+iy-2, h)*w:]
				for ix := range 5 {
					v := row[mirror(sx+ix-2, w)]
					in[iy*5+ix] = v
					lo, hi = min(lo, v), max(hi, v)
				}
			}
			for oy := range n {
				y := sy<<shift + oy
				if y < y0 || y >= y1 {
					continue
				}
				out := dst[(y-y0)*dw:]
				for ox := range n {
					x := sx<<shift + ox
					if x < x0 || x >= x1 {
						continue
					}
					k := &kernels[oy*n+ox]
					acc0 := float32(in[0] * k[0])
					acc1 := float32(in[1] * k[1])
					acc2 := float32(in[2] * k[2])
					for i := 3; i < 24; i += 3 {
						acc0 = fma32(in[i], k[i], acc0)
						acc1 = fma32(in[i+1], k[i+1], acc1)
						acc2 = fma32(in[i+2], k[i+2], acc2)
					}
					acc0 = fma32(in[24], k[24], acc0)
					out[x-x0] = min(max(float32(acc1+acc2)+acc0, lo), hi)
				}
			}
		}
	}
	return dst
}
