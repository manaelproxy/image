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

// The constants of sigma of the edge-preserving filter (kInvSigmaNum and
// kMinSigma in libjxl's lib/jxl/epf.h). Sigma is kept as
// epfInvSigmaNum, a negative number, divided by it, and a block whose
// value is below epfMinInvSigma, that of a sigma of less than 0.3, is
// not filtered.
const (
	epfInvSigmaNum float32 = -1.1715728752538099024
	epfMinInvSigma float32 = -3.90524291751269967465540850526868
	// epfSADMul scales the distances between samples in each stage of the
	// filter (the factor 1.65 of the stages in libjxl's
	// lib/jxl/render_pipeline/stage_epf.cc).
	epfSADMul = 1.65
)

// restorationBorder is the number of samples beyond each edge of a
// channel that the restoration filters read: 3 for the first stage of
// the edge-preserving filter, which compares the patches of radius 1
// around samples at a distance of 2.
const restorationBorder = 3

// A restorer applies the restoration filters of a frame (Sneyers et al.
// 2025, Section 7.2) to its three colour channels, of the size at which
// the frame codes them, in the order of the render pipeline of libjxl's
// decoder (PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc):
// the Gabor-like transform and then each stage of the edge-preserving
// filter. The channels are X, Y and B in an XYB frame, Cb, Y and Cr in a
// YCbCr frame, and the channels as coded otherwise.
type restorer struct {
	f *RestorationFilter
	// invSigma holds, for each 8×8 block of the channels, row by row and
	// blocksX across, epfInvSigmaNum divided by its sigma.
	invSigma []float32
	blocksX  int

	width, height int
	// pad holds each channel with restorationBorder samples beyond each
	// edge, stride across.
	pad    [3][]float32
	stride int
}

// restore applies the restoration filters f to the channels ch, all of
// the same size, in place. invSigma holds, for each 8×8 block of the
// channels, row by row and blocksX across, epfInvSigmaNum divided by its
// sigma, and is not read when f has no iteration of the edge-preserving
// filter. It allocates a copy of the channels with the border that the
// filters read, about 12 bytes for each sample.
func restore(ch *[3]Plane, f *RestorationFilter, invSigma []float32, blocksX int) {
	if !f.Gaborish && f.EPFIterations == 0 {
		return
	}
	r := &restorer{
		f: f, invSigma: invSigma, blocksX: blocksX,
		width: ch[0].Width, height: ch[0].Height,
		stride: ch[0].Width + 2*restorationBorder,
	}
	for c := range r.pad {
		r.pad[c] = make([]float32, r.stride*(r.height+2*restorationBorder))
	}
	if f.Gaborish {
		r.fill(ch)
		r.gaborish(ch)
	}
	// One iteration of the edge-preserving filter is its second stage, two
	// are the second and the third, and three all three (Section 7.2.2).
	for _, s := range [...]struct {
		stage epfStage
		iters uint32
	}{{epfStage0, 3}, {epfStage1, 1}, {epfStage2, 2}} {
		if f.EPFIterations >= s.iters {
			r.fill(ch)
			r.epf(ch, s.stage)
		}
	}
}

// fill copies the channels ch into r.pad with the samples beyond their
// edges mirrored from those inside, the edge sample repeated, as the
// render pipeline of libjxl's decoder mirrors the input of each stage at
// the edges of the frame.
func (r *restorer) fill(ch *[3]Plane) {
	const b = restorationBorder
	w, h := r.width, r.height
	for c := range ch {
		src, dst := ch[c].Pix, r.pad[c]
		for y := -b; y < h+b; y++ {
			row := dst[(y+b)*r.stride:][:r.stride]
			srow := src[mirror(y, h)*w:][:w]
			copy(row[b:b+w], srow)
			for x := 1; x <= b; x++ {
				row[b-x] = srow[mirror(-x, w)]
				row[b+w-1+x] = srow[mirror(w-1+x, w)]
			}
		}
	}
}

// at returns the index in r.pad of the sample at x, y of a channel.
func (r *restorer) at(x, y int) int {
	return (y+restorationBorder)*r.stride + x + restorationBorder
}

// gaborish writes to ch the Gabor-like transform of r.pad (Sneyers et al.
// 2025, Section 7.2.1; GaborishStage in libjxl's
// lib/jxl/render_pipeline/stage_gaborish.cc): each sample becomes the
// sum of itself, of the four samples beside it times the first weight of
// its channel and of the four diagonal ones times the second, divided by
// the sum of the nine weights, by which libjxl divides each weight first.
// The neighbours are added in pairs, and the three sums multiplied and
// added as libjxl's fused multiply-adds do.
func (r *restorer) gaborish(ch *[3]Plane) {
	s := r.stride
	for c := range ch {
		w := r.f.GaborishWeights[c]
		mul := 1 / (1 + 4*(w[0]+w[1]))
		w0, w1, w2 := mul, w[0]*mul, w[1]*mul
		src, dst := r.pad[c], ch[c].Pix
		for y := range r.height {
			for x := range r.width {
				i := r.at(x, y)
				adjacent := (src[i-1] + src[i+1]) + (src[i-s] + src[i+s])
				diagonal := (src[i-s-1] + src[i-s+1]) + (src[i+s-1] + src[i+s+1])
				dst[y*r.width+x] = fma32(diagonal, w2, fma32(adjacent, w1, src[i]*w0))
			}
		}
	}
}

// An epfStage is one of the three stages of the edge-preserving filter,
// of which its iterations apply one to three.
type epfStage int

const (
	// epfStage0 weighs the 12 samples at a distance of 1 or 2 around
	// each sample by the distance between the patches around them and
	// the patch around the sample.
	epfStage0 epfStage = iota
	// epfStage1 weighs the 4 samples beside each sample in the same way.
	epfStage1
	// epfStage2 weighs the 4 samples beside each sample by their own
	// distance from it.
	epfStage2
)

// epfNeighbours are the offsets, in rows and columns, of the samples
// that the first stage weighs, the 12 within a distance of 2, in the
// order in which libjxl adds them.
var epfNeighbours = [...][2]int{
	{-2, 0}, {-1, -1}, {-1, 0}, {-1, 1}, {0, -2}, {0, -1},
	{0, 1}, {0, 2}, {1, -1}, {1, 0}, {1, 1}, {2, 0},
}

// epfAdjacent are the offsets of the samples that the second and the
// third stage weigh: above, left, right and below.
var epfAdjacent = [...][2]int{{-1, 0}, {0, -1}, {0, 1}, {1, 0}}

// epfPatch are the offsets of the samples of the patch around a sample, a
// plus sign, in the order in which libjxl adds their distances.
var epfPatch = [...][2]int{{0, 0}, {-1, 0}, {0, -1}, {1, 0}, {0, 1}}

// epf writes to ch a stage of the edge-preserving filter of r.pad
// (Sneyers et al. 2025, Section 7.2.2; EPF0Stage, EPF1Stage and EPF2Stage
// in libjxl's lib/jxl/render_pipeline/stage_epf.cc). Each sample of a
// block whose sigma is not too small becomes the mean of itself, of
// weight 1, and of the samples that the stage weighs, each of weight
//
//	max(0, 1 − d · scale / sigma),
//
// where d is the distance of the sample from it, the sum over the three
// channels of the absolute differences between the samples, or between
// the samples of their patches in the first two stages, times the scale
// of the channel; and scale is 1.65 times the sigma scale of the stage, 1
// in the second, times the border multiplier at the edges of an 8×8
// block, its first and last rows and columns. The same weights average
// the three channels. libjxl's decoder does not use the zero-flush
// fields of the frame header, so they are ignored. The distances, the
// weights and the sums are rounded as libjxl's fused multiply-adds round
// them, though the distances of the patches of the second stage are
// added in another order.
func (r *restorer) epf(ch *[3]Plane, stage epfStage) {
	f := r.f
	var sm float32
	var neighbours [][2]int
	switch stage {
	case epfStage0:
		sm = float32(float64(f.EPFPass0SigmaScale) * epfSADMul)
		neighbours = epfNeighbours[:]
	case epfStage1:
		sm = epfSADMul
		neighbours = epfAdjacent[:]
	case epfStage2:
		sm = float32(float64(f.EPFPass2SigmaScale) * epfSADMul)
		neighbours = epfAdjacent[:]
	}
	bsm := sm * f.EPFBorderSADMul
	var offsets [len(epfNeighbours)]int
	for k, n := range neighbours {
		offsets[k] = n[0]*r.stride + n[1]
	}
	var patch [len(epfPatch)]int
	for k, p := range epfPatch {
		patch[k] = p[0]*r.stride + p[1]
	}
	n := len(neighbours)
	var sads [len(epfNeighbours)]float32
	for y := range r.height {
		rowBorder := y%8 == 0 || y%8 == 7
		sigmas := r.invSigma[y/8*r.blocksX:]
		for x := range r.width {
			o, i := y*r.width+x, r.at(x, y)
			invSigma := sigmas[x/8]
			if invSigma < epfMinInvSigma {
				for c := range ch {
					ch[c].Pix[o] = r.pad[c][i]
				}
				continue
			}
			if rowBorder || x%8 == 0 || x%8 == 7 {
				invSigma *= bsm
			} else {
				invSigma *= sm
			}
			clear(sads[:n])
			for c := range r.pad {
				p, scale := r.pad[c], f.EPFChannelScale[c]
				for k, d := range offsets[:n] {
					var sad float32
					if stage == epfStage2 {
						sad = absDiff(p[i+d], p[i])
					} else {
						for _, q := range patch {
							sad += absDiff(p[i+q], p[i+d+q])
						}
					}
					sads[k] = fma32(sad, scale, sads[k])
				}
			}
			sum := float32(1)
			acc := [3]float32{r.pad[0][i], r.pad[1][i], r.pad[2][i]}
			for k, d := range offsets[:n] {
				w := fma32(sads[k], invSigma, 1)
				if w < 0 {
					w = 0
				}
				sum += w
				for c := range acc {
					acc[c] = fma32(w, r.pad[c][i+d], acc[c])
				}
			}
			inv := 1 / sum
			for c := range ch {
				ch[c].Pix[o] = acc[c] * inv
			}
		}
	}
}

// absDiff returns |a − b|.
func absDiff(a, b float32) float32 {
	if a > b {
		return a - b
	}
	return b - a
}

// epfInvSigma returns, for each 8×8 block of the VarDCT frame fr, row by
// row, epfInvSigmaNum divided by its sigma (Sneyers et al. 2025, Section
// 7.2.2; ComputeSigma in libjxl's lib/jxl/epf.cc). Sigma is the
// quantisation multiplier of the frame header divided by the global
// scale of the quantisation and the quantisation of the varblock, times
// the factor of the sharpness of the block. libjxl computes it divided
// by epfInvSigmaNum, a negative number that it raises to −10^-4 if it is
// larger, and returns its inverse, all in float32, as this does.
func (lf *LF) epfInvSigma(fr *Frame) []float32 {
	d := &fr.Dimensions
	f := &fr.Header.Filter
	blocksX := int(d.BlocksX)
	out := make([]float32, blocksX*int(d.BlocksY))
	scale := float32(float64(lf.quant.globalScale) * (1.0 / globalScaleDenominator))
	for gi := range lf.Groups {
		g := &lf.Groups[gi]
		for _, v := range g.Varblocks {
			quant := f.EPFQuantMul / (scale * float32(v.Quant) * epfInvSigmaNum)
			bw, bh := v.Type.Blocks()
			for y := v.Y; y < v.Y+bh; y++ {
				for x := v.X; x < v.X+bw; x++ {
					sigma := quant * f.EPFSharpness[g.Sharpness[(y-g.Y0)*g.Width+x-g.X0]]
					// std::min(-1e-4f, sigma), which a NaN does not pass.
					if !(sigma < -1e-4) {
						sigma = -1e-4
					}
					out[y*blocksX+x] = 1 / sigma
				}
			}
		}
	}
	return out
}

// modularInvSigma returns, for each 8×8 block of channels of width ×
// height samples of a Modular frame of restoration filters f, row by
// row, epfInvSigmaNum divided by the sigma of the frame header, which
// is the same for every block (FrameDecoder::FinalizeDC in libjxl's
// lib/jxl/dec_frame.cc), and the number of blocks across.
func modularInvSigma(f *RestorationFilter, width, height int) ([]float32, int) {
	blocksX, blocksY := (width+7)/8, (height+7)/8
	out := make([]float32, blocksX*blocksY)
	v := epfInvSigmaNum / f.EPFSigmaForModular
	for i := range out {
		out[i] = v
	}
	return out, blocksX
}
