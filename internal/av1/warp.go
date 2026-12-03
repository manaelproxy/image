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

package av1

import mathbits "math/bits"

// Warped motion: the setup shear process of Section 7.11.3.6, the
// resolve divisor process of Section 7.11.3.7 and the warp estimation
// process of Section 7.11.3.8, which fit the affine model of a block of
// motion_mode LOCALWARP to the samples that the find warp samples
// process of Section 7.10.4 finds around it, and the block warp process
// of Section 7.11.3.5, which predicts a block by such a model, or by
// the global motion of its reference frame, in 8 × 8 parts.

// Constants of Section 3 for warped motion.
const (
	warpedPixelPrecShifts         = 1 << 6  // WARPEDPIXEL_PREC_SHIFTS
	warpedDiffPrecBits            = 10      // WARPEDDIFF_PREC_BITS
	warpParamReduceBits           = 6       // WARP_PARAM_REDUCE_BITS
	divLutBits                    = 8       // DIV_LUT_BITS
	divLutPrecBits                = 14      // DIV_LUT_PREC_BITS
	divLutNum                     = 257     // DIV_LUT_NUM
	lsMVMax                       = 256     // LS_MV_MAX
	warpedModelTransClamp         = 1 << 23 // WARPEDMODEL_TRANS_CLAMP
	warpedModelNondiagaffineClamp = 1 << 13 // WARPEDMODEL_NONDIAGAFFINE_CLAMP
)

// shear holds alpha, beta, gamma and delta, the outputs of the setup
// shear process of Section 7.11.3.6 besides warpValid: the two shears
// that the block warp process applies, horizontally and then
// vertically, in units of 1 / (1 << WARPEDMODEL_PREC_BITS).
type shear struct{ alpha, beta, gamma, delta int32 }

// setupShear is the setup shear process of Section 7.11.3.6 for the
// affine model p, of the form of gm_params, whose p[ 2 ] is positive,
// as global_motion_params() and the warp estimation process give it. It
// returns the shears and warpValid: whether they are small enough that
// the block warp process reads only the 8 × 15 samples it filters, and
// selects only filters of Warped_Filters.
func setupShear(p *[6]int32) (shear, bool) {
	const one = 1 << warpedModelPrecBits
	clip := func(v int64) int64 { return min(max(v, -32768), 32767) }
	reduce := func(v int64) int32 {
		return int32(round2Signed(v, warpParamReduceBits) << warpParamReduceBits)
	}
	alpha0 := clip(int64(p[2]) - one)
	beta0 := clip(int64(p[3]))
	divShift, divFactor := resolveDivisor(int64(p[2]))
	v := int64(p[4]) << warpedModelPrecBits
	gamma0 := clip(round2Signed(v*divFactor, uint(divShift)))
	w := int64(p[3]) * int64(p[4])
	delta0 := clip(int64(p[5]) - round2Signed(w*divFactor, uint(divShift)) - one)
	s := shear{reduce(alpha0), reduce(beta0), reduce(gamma0), reduce(delta0)}
	abs := func(v int32) int32 { return max(v, -v) }
	valid := 4*abs(s.alpha)+7*abs(s.beta) < one && 4*abs(s.gamma)+4*abs(s.delta) < one
	return s, valid
}

// resolveDivisor is the resolve divisor process of Section 7.11.3.7 for
// d, which is not 0: it returns divShift and divFactor, for which
// multiplying by divFactor and shifting right by divShift divides by d
// approximately.
func resolveDivisor(d int64) (divShift int, divFactor int64) {
	a := uint64(max(d, -d))
	n := mathbits.Len64(a) - 1 // FloorLog2( Abs( d ) )
	e := a - 1<<n
	var f uint64
	if n > divLutBits {
		f = (e + 1<<(n-divLutBits-1)) >> (n - divLutBits)
	} else {
		f = e << (divLutBits - n)
	}
	divFactor = int64(divLut[f])
	if d < 0 {
		divFactor = -divFactor
	}
	return n + divLutPrecBits, divFactor
}

// warpEstimation is the warp estimation process of Section 7.11.3.8
// for the current block, whose Mv[ 0 ] is set, from the NumSamples
// entries of CandList that the find warp samples process left in
// t.warp: the least squares fit of LocalWarpParams to them, and
// LocalValid, which is false where the fit has no solution.
//
// The bounds on the samples keep every product within an int64: each
// sample's source position is within a block or two of the centre of
// the current block, and a sample whose destination moves more than
// LS_MV_MAX from its source is left out, so the entries of A, Bx and By
// stay under 1 << 24.
func (t *tileCoder) warpEstimation() (params [6]int32, valid bool) {
	b, w := &t.b, &t.warp
	var a [2][2]int64
	var bx, by [2]int64
	midY := int64(b.miRow*4 + int(numH4[b.miSize])*2 - 1)
	midX := int64(b.miCol*4 + int(numW4[b.miSize])*2 - 1)
	suy, sux := midY*8, midX*8
	duy, dux := suy+int64(b.mv[0][0]), sux+int64(b.mv[0][1])
	lsProduct := func(a, b int64) int64 { return a*b>>2 + (a + b) }
	for _, c := range w.cands[:w.n] {
		sy, sx := int64(c[0])-suy, int64(c[1])-sux
		dy, dx := int64(c[2])-duy, int64(c[3])-dux
		if max(sx-dx, dx-sx) < lsMVMax && max(sy-dy, dy-sy) < lsMVMax {
			a[0][0] += lsProduct(sx, sx) + 8
			a[0][1] += lsProduct(sx, sy) + 4
			a[1][1] += lsProduct(sy, sy) + 8
			bx[0] += lsProduct(sx, dx) + 8
			bx[1] += lsProduct(sy, dx) + 4
			by[0] += lsProduct(sx, dy) + 4
			by[1] += lsProduct(sy, dy) + 8
		}
	}
	det := a[0][0]*a[1][1] - a[0][1]*a[0][1]
	if det == 0 {
		return params, false
	}
	// The sources are the centres of blocks, in units of 1/8 sample, so
	// sx and sy are multiples of 8, and a sample of sx and sy adds
	// (sx/2 + 2)² + 4 to A[ 0 ][ 0 ], (sy/2 + 2)² + 4 to A[ 1 ][ 1 ] and
	// their product to A[ 0 ][ 1 ], and det is at least 16 times the
	// square of the number of samples. divShift less
	// WARPEDMODEL_PREC_BITS is then at least 2, and the specification's
	// case of a negative one never arises.
	divShift, divFactor := resolveDivisor(det)
	divShift -= warpedModelPrecBits
	div := func(v int64) int64 { return round2Signed(v*divFactor, uint(divShift)) }
	const one = 1 << warpedModelPrecBits
	nondiag := func(v int64) int32 {
		return int32(min(max(div(v), -warpedModelNondiagaffineClamp+1), warpedModelNondiagaffineClamp-1))
	}
	diag := func(v int64) int32 {
		return int32(min(max(div(v), one-warpedModelNondiagaffineClamp+1), one+warpedModelNondiagaffineClamp-1))
	}
	params[2] = diag(a[1][1]*bx[0] - a[0][1]*bx[1])
	params[3] = nondiag(-a[0][1]*bx[0] + a[0][0]*bx[1])
	params[4] = nondiag(a[1][1]*by[0] - a[0][1]*by[1])
	params[5] = diag(-a[0][1]*by[0] + a[0][0]*by[1])
	vx := int64(b.mv[0][1])*(1<<(warpedModelPrecBits-3)) - (midX*(int64(params[2])-one) + midY*int64(params[3]))
	vy := int64(b.mv[0][0])*(1<<(warpedModelPrecBits-3)) - (midX*int64(params[4]) + midY*(int64(params[5])-one))
	params[0] = int32(min(max(vx, -warpedModelTransClamp), warpedModelTransClamp-1))
	params[1] = int32(min(max(vy, -warpedModelTransClamp), warpedModelTransClamp-1))
	return params, true
}

// blockWarp is the block warp process of Section 7.11.3.5, invoked for
// every 8 × 8 part of the region of plane of w × h samples at x, y of
// CurrFrame, w and h being 8 or more, from the reference frame refFrame
// by the affine model p, whose setup shear process gave s and found it
// valid, with the rounding variables InterRound0 and InterRound1 round0
// and round1. It writes the w × h samples of pred, by rows, to pred,
// or if pred is nil, as for a block that predicts from one reference
// frame, clipped into CurrFrame.
func (t *tileCoder) blockWarp(p *[6]int32, s shear, plane int, refFrame int8, x, y, w, h, round0, round1 int, pred []int32) {
	f := t.f
	ref := f.refPlanes[refFrame-lastFrame]
	refPix, refStride := ref.Y, ref.YStride
	switch plane {
	case 1:
		refPix, refStride = ref.Cb, ref.CStride
	case 2:
		refPix, refStride = ref.Cr, ref.CStride
	}
	subX, subY := f.planeSubsampling(plane)
	lastX := (ref.Width+subX)>>subX - 1
	lastY := (ref.Height+subY)>>subY - 1
	cur := &f.cur[plane]
	maxV := int32(1)<<f.bitDepth - 1
	const precMask = 1<<warpedModelPrecBits - 1
	var intermediate [15][8]int32
	for i8 := range (h-1)>>3 + 1 {
		for j8 := range (w-1)>>3 + 1 {
			srcX := int64((x + j8*8 + 4) << subX)
			srcY := int64((y + i8*8 + 4) << subY)
			dstX := int64(p[2])*srcX + int64(p[3])*srcY + int64(p[0])
			dstY := int64(p[4])*srcX + int64(p[5])*srcY + int64(p[1])
			x4, y4 := dstX>>subX, dstY>>subY
			ix4, sx4 := int(x4>>warpedModelPrecBits), int32(x4&precMask)
			iy4, sy4 := int(y4>>warpedModelPrecBits), int32(y4&precMask)
			for i1 := -7; i1 < 8; i1++ {
				row := refPix[min(max(iy4+i1, 0), lastY)*refStride:]
				for i2 := -4; i2 < 4; i2++ {
					sx := sx4 + s.alpha*int32(i2) + s.beta*int32(i1)
					taps := &warpedFilters[round2(sx, warpedDiffPrecBits)+warpedPixelPrecShifts]
					x0 := ix4 + i2 - 3
					var sum int32
					for k, tap := range taps {
						sum += tap * int32(row[min(max(x0+k, 0), lastX)])
					}
					intermediate[i1+7][i2+4] = round2(sum, round0)
				}
			}
			for i1 := -4; i1 < min(4, h-i8*8-4); i1++ {
				r := i8*8 + i1 + 4
				for i2 := -4; i2 < min(4, w-j8*8-4); i2++ {
					sy := sy4 + s.gamma*int32(i2) + s.delta*int32(i1)
					taps := &warpedFilters[round2(sy, warpedDiffPrecBits)+warpedPixelPrecShifts]
					var sum int32
					for k, tap := range taps {
						sum += tap * intermediate[i1+k+4][i2+4]
					}
					c := j8*8 + i2 + 4
					v := round2(sum, round1)
					if pred != nil {
						pred[r*w+c] = v
					} else {
						cur.pix[(y+r)*cur.stride+x+c] = uint16(min(max(v, 0), maxV))
					}
				}
			}
		}
	}
}

// warpedFilters is Warped_Filters of Section 7.11.3.5: the filters of
// eight taps by the position of a sample in units of 1 /
// WARPEDPIXEL_PREC_SHIFTS of a sample, from -1 to 2 samples.
var warpedFilters = [warpedPixelPrecShifts*3 + 1][8]int32{
	{0, 0, 127, 1, 0, 0, 0, 0}, {0, -1, 127, 2, 0, 0, 0, 0},
	{1, -3, 127, 4, -1, 0, 0, 0}, {1, -4, 126, 6, -2, 1, 0, 0},
	{1, -5, 126, 8, -3, 1, 0, 0}, {1, -6, 125, 11, -4, 1, 0, 0},
	{1, -7, 124, 13, -4, 1, 0, 0}, {2, -8, 123, 15, -5, 1, 0, 0},
	{2, -9, 122, 18, -6, 1, 0, 0}, {2, -10, 121, 20, -6, 1, 0, 0},
	{2, -11, 120, 22, -7, 2, 0, 0}, {2, -12, 119, 25, -8, 2, 0, 0},
	{3, -13, 117, 27, -8, 2, 0, 0}, {3, -13, 116, 29, -9, 2, 0, 0},
	{3, -14, 114, 32, -10, 3, 0, 0}, {3, -15, 113, 35, -10, 2, 0, 0},
	{3, -15, 111, 37, -11, 3, 0, 0}, {3, -16, 109, 40, -11, 3, 0, 0},
	{3, -16, 108, 42, -12, 3, 0, 0}, {4, -17, 106, 45, -13, 3, 0, 0},
	{4, -17, 104, 47, -13, 3, 0, 0}, {4, -17, 102, 50, -14, 3, 0, 0},
	{4, -17, 100, 52, -14, 3, 0, 0}, {4, -18, 98, 55, -15, 4, 0, 0},
	{4, -18, 96, 58, -15, 3, 0, 0}, {4, -18, 94, 60, -16, 4, 0, 0},
	{4, -18, 91, 63, -16, 4, 0, 0}, {4, -18, 89, 65, -16, 4, 0, 0},
	{4, -18, 87, 68, -17, 4, 0, 0}, {4, -18, 85, 70, -17, 4, 0, 0},
	{4, -18, 82, 73, -17, 4, 0, 0}, {4, -18, 80, 75, -17, 4, 0, 0},
	{4, -18, 78, 78, -18, 4, 0, 0}, {4, -17, 75, 80, -18, 4, 0, 0},
	{4, -17, 73, 82, -18, 4, 0, 0}, {4, -17, 70, 85, -18, 4, 0, 0},
	{4, -17, 68, 87, -18, 4, 0, 0}, {4, -16, 65, 89, -18, 4, 0, 0},
	{4, -16, 63, 91, -18, 4, 0, 0}, {4, -16, 60, 94, -18, 4, 0, 0},
	{3, -15, 58, 96, -18, 4, 0, 0}, {4, -15, 55, 98, -18, 4, 0, 0},
	{3, -14, 52, 100, -17, 4, 0, 0}, {3, -14, 50, 102, -17, 4, 0, 0},
	{3, -13, 47, 104, -17, 4, 0, 0}, {3, -13, 45, 106, -17, 4, 0, 0},
	{3, -12, 42, 108, -16, 3, 0, 0}, {3, -11, 40, 109, -16, 3, 0, 0},
	{3, -11, 37, 111, -15, 3, 0, 0}, {2, -10, 35, 113, -15, 3, 0, 0},
	{3, -10, 32, 114, -14, 3, 0, 0}, {2, -9, 29, 116, -13, 3, 0, 0},
	{2, -8, 27, 117, -13, 3, 0, 0}, {2, -8, 25, 119, -12, 2, 0, 0},
	{2, -7, 22, 120, -11, 2, 0, 0}, {1, -6, 20, 121, -10, 2, 0, 0},
	{1, -6, 18, 122, -9, 2, 0, 0}, {1, -5, 15, 123, -8, 2, 0, 0},
	{1, -4, 13, 124, -7, 1, 0, 0}, {1, -4, 11, 125, -6, 1, 0, 0},
	{1, -3, 8, 126, -5, 1, 0, 0}, {1, -2, 6, 126, -4, 1, 0, 0},
	{0, -1, 4, 127, -3, 1, 0, 0}, {0, 0, 2, 127, -1, 0, 0, 0},
	{0, 0, 0, 127, 1, 0, 0, 0}, {0, 0, -1, 127, 2, 0, 0, 0},
	{0, 1, -3, 127, 4, -2, 1, 0}, {0, 1, -5, 127, 6, -2, 1, 0},
	{0, 2, -6, 126, 8, -3, 1, 0}, {-1, 2, -7, 126, 11, -4, 2, -1},
	{-1, 3, -8, 125, 13, -5, 2, -1}, {-1, 3, -10, 124, 16, -6, 3, -1},
	{-1, 4, -11, 123, 18, -7, 3, -1}, {-1, 4, -12, 122, 20, -7, 3, -1},
	{-1, 4, -13, 121, 23, -8, 3, -1}, {-2, 5, -14, 120, 25, -9, 4, -1},
	{-1, 5, -15, 119, 27, -10, 4, -1}, {-1, 5, -16, 118, 30, -11, 4, -1},
	{-2, 6, -17, 116, 33, -12, 5, -1}, {-2, 6, -17, 114, 35, -12, 5, -1},
	{-2, 6, -18, 113, 38, -13, 5, -1}, {-2, 7, -19, 111, 41, -14, 6, -2},
	{-2, 7, -19, 110, 43, -15, 6, -2}, {-2, 7, -20, 108, 46, -15, 6, -2},
	{-2, 7, -20, 106, 49, -16, 6, -2}, {-2, 7, -21, 104, 51, -16, 7, -2},
	{-2, 7, -21, 102, 54, -17, 7, -2}, {-2, 8, -21, 100, 56, -18, 7, -2},
	{-2, 8, -22, 98, 59, -18, 7, -2}, {-2, 8, -22, 96, 62, -19, 7, -2},
	{-2, 8, -22, 94, 64, -19, 7, -2}, {-2, 8, -22, 91, 67, -20, 8, -2},
	{-2, 8, -22, 89, 69, -20, 8, -2}, {-2, 8, -22, 87, 72, -21, 8, -2},
	{-2, 8, -21, 84, 74, -21, 8, -2}, {-2, 8, -22, 82, 77, -21, 8, -2},
	{-2, 8, -21, 79, 79, -21, 8, -2}, {-2, 8, -21, 77, 82, -22, 8, -2},
	{-2, 8, -21, 74, 84, -21, 8, -2}, {-2, 8, -21, 72, 87, -22, 8, -2},
	{-2, 8, -20, 69, 89, -22, 8, -2}, {-2, 8, -20, 67, 91, -22, 8, -2},
	{-2, 7, -19, 64, 94, -22, 8, -2}, {-2, 7, -19, 62, 96, -22, 8, -2},
	{-2, 7, -18, 59, 98, -22, 8, -2}, {-2, 7, -18, 56, 100, -21, 8, -2},
	{-2, 7, -17, 54, 102, -21, 7, -2}, {-2, 7, -16, 51, 104, -21, 7, -2},
	{-2, 6, -16, 49, 106, -20, 7, -2}, {-2, 6, -15, 46, 108, -20, 7, -2},
	{-2, 6, -15, 43, 110, -19, 7, -2}, {-2, 6, -14, 41, 111, -19, 7, -2},
	{-1, 5, -13, 38, 113, -18, 6, -2}, {-1, 5, -12, 35, 114, -17, 6, -2},
	{-1, 5, -12, 33, 116, -17, 6, -2}, {-1, 4, -11, 30, 118, -16, 5, -1},
	{-1, 4, -10, 27, 119, -15, 5, -1}, {-1, 4, -9, 25, 120, -14, 5, -2},
	{-1, 3, -8, 23, 121, -13, 4, -1}, {-1, 3, -7, 20, 122, -12, 4, -1},
	{-1, 3, -7, 18, 123, -11, 4, -1}, {-1, 3, -6, 16, 124, -10, 3, -1},
	{-1, 2, -5, 13, 125, -8, 3, -1}, {-1, 2, -4, 11, 126, -7, 2, -1},
	{0, 1, -3, 8, 126, -6, 2, 0}, {0, 1, -2, 6, 127, -5, 1, 0},
	{0, 1, -2, 4, 127, -3, 1, 0}, {0, 0, 0, 2, 127, -1, 0, 0},
	{0, 0, 0, 1, 127, 0, 0, 0}, {0, 0, 0, -1, 127, 2, 0, 0},
	{0, 0, 1, -3, 127, 4, -1, 0}, {0, 0, 1, -4, 126, 6, -2, 1},
	{0, 0, 1, -5, 126, 8, -3, 1}, {0, 0, 1, -6, 125, 11, -4, 1},
	{0, 0, 1, -7, 124, 13, -4, 1}, {0, 0, 2, -8, 123, 15, -5, 1},
	{0, 0, 2, -9, 122, 18, -6, 1}, {0, 0, 2, -10, 121, 20, -6, 1},
	{0, 0, 2, -11, 120, 22, -7, 2}, {0, 0, 2, -12, 119, 25, -8, 2},
	{0, 0, 3, -13, 117, 27, -8, 2}, {0, 0, 3, -13, 116, 29, -9, 2},
	{0, 0, 3, -14, 114, 32, -10, 3}, {0, 0, 3, -15, 113, 35, -10, 2},
	{0, 0, 3, -15, 111, 37, -11, 3}, {0, 0, 3, -16, 109, 40, -11, 3},
	{0, 0, 3, -16, 108, 42, -12, 3}, {0, 0, 4, -17, 106, 45, -13, 3},
	{0, 0, 4, -17, 104, 47, -13, 3}, {0, 0, 4, -17, 102, 50, -14, 3},
	{0, 0, 4, -17, 100, 52, -14, 3}, {0, 0, 4, -18, 98, 55, -15, 4},
	{0, 0, 4, -18, 96, 58, -15, 3}, {0, 0, 4, -18, 94, 60, -16, 4},
	{0, 0, 4, -18, 91, 63, -16, 4}, {0, 0, 4, -18, 89, 65, -16, 4},
	{0, 0, 4, -18, 87, 68, -17, 4}, {0, 0, 4, -18, 85, 70, -17, 4},
	{0, 0, 4, -18, 82, 73, -17, 4}, {0, 0, 4, -18, 80, 75, -17, 4},
	{0, 0, 4, -18, 78, 78, -18, 4}, {0, 0, 4, -17, 75, 80, -18, 4},
	{0, 0, 4, -17, 73, 82, -18, 4}, {0, 0, 4, -17, 70, 85, -18, 4},
	{0, 0, 4, -17, 68, 87, -18, 4}, {0, 0, 4, -16, 65, 89, -18, 4},
	{0, 0, 4, -16, 63, 91, -18, 4}, {0, 0, 4, -16, 60, 94, -18, 4},
	{0, 0, 3, -15, 58, 96, -18, 4}, {0, 0, 4, -15, 55, 98, -18, 4},
	{0, 0, 3, -14, 52, 100, -17, 4}, {0, 0, 3, -14, 50, 102, -17, 4},
	{0, 0, 3, -13, 47, 104, -17, 4}, {0, 0, 3, -13, 45, 106, -17, 4},
	{0, 0, 3, -12, 42, 108, -16, 3}, {0, 0, 3, -11, 40, 109, -16, 3},
	{0, 0, 3, -11, 37, 111, -15, 3}, {0, 0, 2, -10, 35, 113, -15, 3},
	{0, 0, 3, -10, 32, 114, -14, 3}, {0, 0, 2, -9, 29, 116, -13, 3},
	{0, 0, 2, -8, 27, 117, -13, 3}, {0, 0, 2, -8, 25, 119, -12, 2},
	{0, 0, 2, -7, 22, 120, -11, 2}, {0, 0, 1, -6, 20, 121, -10, 2},
	{0, 0, 1, -6, 18, 122, -9, 2}, {0, 0, 1, -5, 15, 123, -8, 2},
	{0, 0, 1, -4, 13, 124, -7, 1}, {0, 0, 1, -4, 11, 125, -6, 1},
	{0, 0, 1, -3, 8, 126, -5, 1}, {0, 0, 1, -2, 6, 126, -4, 1},
	{0, 0, 0, -1, 4, 127, -3, 1}, {0, 0, 0, 0, 2, 127, -1, 0},
	{0, 0, 0, 0, 2, 127, -1, 0},
}

// divLut is Div_Lut of Section 7.11.3.7: (1 << 14) × 256 / (256 + i),
// rounded, for i from 0 to 256.
var divLut = [divLutNum]uint16{
	16384, 16320, 16257, 16194, 16132, 16070, 16009, 15948, 15888, 15828, 15768, 15709,
	15650, 15592, 15534, 15477, 15420, 15364, 15308, 15252, 15197, 15142, 15087, 15033,
	14980, 14926, 14873, 14821, 14769, 14717, 14665, 14614, 14564, 14513, 14463, 14413,
	14364, 14315, 14266, 14218, 14170, 14122, 14075, 14028, 13981, 13935, 13888, 13843,
	13797, 13752, 13707, 13662, 13618, 13574, 13530, 13487, 13443, 13400, 13358, 13315,
	13273, 13231, 13190, 13148, 13107, 13066, 13026, 12985, 12945, 12906, 12866, 12827,
	12788, 12749, 12710, 12672, 12633, 12596, 12558, 12520, 12483, 12446, 12409, 12373,
	12336, 12300, 12264, 12228, 12193, 12157, 12122, 12087, 12053, 12018, 11984, 11950,
	11916, 11882, 11848, 11815, 11782, 11749, 11716, 11683, 11651, 11619, 11586, 11555,
	11523, 11491, 11460, 11429, 11398, 11367, 11336, 11305, 11275, 11245, 11215, 11185,
	11155, 11125, 11096, 11067, 11038, 11009, 10980, 10951, 10923, 10894, 10866, 10838,
	10810, 10782, 10755, 10727, 10700, 10673, 10645, 10618, 10592, 10565, 10538, 10512,
	10486, 10460, 10434, 10408, 10382, 10356, 10331, 10305, 10280, 10255, 10230, 10205,
	10180, 10156, 10131, 10107, 10082, 10058, 10034, 10010, 9986, 9963, 9939, 9916,
	9892, 9869, 9846, 9823, 9800, 9777, 9754, 9732, 9709, 9687, 9664, 9642,
	9620, 9598, 9576, 9554, 9533, 9511, 9489, 9468, 9447, 9425, 9404, 9383,
	9362, 9341, 9321, 9300, 9279, 9259, 9239, 9218, 9198, 9178, 9158, 9138,
	9118, 9098, 9079, 9059, 9039, 9020, 9001, 8981, 8962, 8943, 8924, 8905,
	8886, 8867, 8849, 8830, 8812, 8793, 8775, 8756, 8738, 8720, 8702, 8684,
	8666, 8648, 8630, 8613, 8595, 8577, 8560, 8542, 8525, 8508, 8490, 8473,
	8456, 8439, 8422, 8405, 8389, 8372, 8355, 8339, 8322, 8306, 8289, 8273,
	8257, 8240, 8224, 8208, 8192,
}
