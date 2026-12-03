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

import (
	"math/big"

	"manael.org/x/image/internal/ycbcr"
)

// refSetupShear is the setup shear process of Section 7.11.3.6, written
// as the specification gives it, with refResolveDivisor.
func refSetupShear(warpParams [6]int64) (warpValid bool, alpha, beta, gamma, delta int64) {
	const warpedModelPrecBits = 16 // WARPEDMODEL_PREC_BITS
	const warpParamReduceBits = 6  // WARP_PARAM_REDUCE_BITS
	clip3 := func(lo, hi, v int64) int64 { return min(max(v, lo), hi) }
	abs := func(v int64) int64 { return max(v, -v) }
	alpha0 := clip3(-32768, 32767, warpParams[2]-(1<<warpedModelPrecBits))
	beta0 := clip3(-32768, 32767, warpParams[3])
	divShift, divFactor := refResolveDivisor(warpParams[2])
	v := warpParams[4] << warpedModelPrecBits
	gamma0 := clip3(-32768, 32767, refRound2Signed(v*divFactor, uint(divShift)))
	w := warpParams[3] * warpParams[4]
	delta0 := clip3(-32768, 32767, warpParams[5]-refRound2Signed(w*divFactor, uint(divShift))-(1<<warpedModelPrecBits))
	alpha = refRound2Signed(alpha0, warpParamReduceBits) << warpParamReduceBits
	beta = refRound2Signed(beta0, warpParamReduceBits) << warpParamReduceBits
	gamma = refRound2Signed(gamma0, warpParamReduceBits) << warpParamReduceBits
	delta = refRound2Signed(delta0, warpParamReduceBits) << warpParamReduceBits
	warpValid = true
	if 4*abs(alpha)+7*abs(beta) >= 1<<warpedModelPrecBits {
		warpValid = false
	}
	if 4*abs(gamma)+4*abs(delta) >= 1<<warpedModelPrecBits {
		warpValid = false
	}
	return warpValid, alpha, beta, gamma, delta
}

// refResolveDivisor is the resolve divisor process of Section 7.11.3.7,
// written as the specification gives it, with the Div_Lut of divLut.
func refResolveDivisor(d int64) (divShift int, divFactor int64) {
	const divLutBits = 8      // DIV_LUT_BITS
	const divLutPrecBits = 14 // DIV_LUT_PREC_BITS
	abs := func(v int64) int64 { return max(v, -v) }
	n := 0
	for x := abs(d); x > 1; x >>= 1 {
		n++
	}
	e := abs(d) - (1 << n)
	var f int64
	if n > divLutBits {
		f = (e + 1<<(n-divLutBits-1)) >> (n - divLutBits)
	} else {
		f = e << (divLutBits - n)
	}
	divShift = n + divLutPrecBits
	if d < 0 {
		divFactor = -int64(divLut[f])
	} else {
		divFactor = int64(divLut[f])
	}
	return divShift, divFactor
}

// refWarpEstimation is the warp estimation process of Section 7.11.3.8,
// written as the specification gives it for the block of miSize at
// miRow, miCol with Mv[ 0 ] mv, and the first numSamples entries of
// candList. It computes in integers of any size, so that it shows
// whether the decoder's int64 arithmetic overflows.
func refWarpEstimation(miRow, miCol int, miSize blockSize, mv motionVector, numSamples int, candList [8][4]int) (localWarpParams [6]int64, localValid bool) {
	const (
		warpedModelPrecBits           = 16      // WARPEDMODEL_PREC_BITS
		lsMVMax                       = 256     // LS_MV_MAX
		warpedModelTransClamp         = 1 << 23 // WARPEDMODEL_TRANS_CLAMP
		warpedModelNondiagaffineClamp = 1 << 13 // WARPEDMODEL_NONDIAGAFFINE_CLAMP
	)
	n := func(v int64) *big.Int { return big.NewInt(v) }
	add := func(a, b *big.Int) *big.Int { return new(big.Int).Add(a, b) }
	sub := func(a, b *big.Int) *big.Int { return new(big.Int).Sub(a, b) }
	mul := func(a, b *big.Int) *big.Int { return new(big.Int).Mul(a, b) }
	abs := func(v int64) int64 { return max(v, -v) }
	lsProduct := func(a, b int64) *big.Int {
		return add(new(big.Int).Rsh(mul(n(a), n(b)), 2), n(a+b))
	}
	var A [2][2]*big.Int
	var Bx, By [2]*big.Int
	for i := range 2 {
		for j := range 2 {
			A[i][j] = n(0)
		}
		Bx[i] = n(0)
		By[i] = n(0)
	}
	w4 := int64(numW4[miSize])
	h4 := int64(numH4[miSize])
	midY := int64(miRow)*4 + h4*2 - 1
	midX := int64(miCol)*4 + w4*2 - 1
	suy := midY * 8
	sux := midX * 8
	duy := suy + int64(mv[0])
	dux := sux + int64(mv[1])
	for i := range numSamples {
		sy := int64(candList[i][0]) - suy
		sx := int64(candList[i][1]) - sux
		dy := int64(candList[i][2]) - duy
		dx := int64(candList[i][3]) - dux
		if abs(sx-dx) < lsMVMax && abs(sy-dy) < lsMVMax {
			A[0][0] = add(A[0][0], add(lsProduct(sx, sx), n(8)))
			A[0][1] = add(A[0][1], add(lsProduct(sx, sy), n(4)))
			A[1][1] = add(A[1][1], add(lsProduct(sy, sy), n(8)))
			Bx[0] = add(Bx[0], add(lsProduct(sx, dx), n(8)))
			Bx[1] = add(Bx[1], add(lsProduct(sy, dx), n(4)))
			By[0] = add(By[0], add(lsProduct(sx, dy), n(4)))
			By[1] = add(By[1], add(lsProduct(sy, dy), n(8)))
		}
	}
	det := sub(mul(A[0][0], A[1][1]), mul(A[0][1], A[0][1]))
	if det.Sign() == 0 {
		return localWarpParams, false
	}
	if !det.IsInt64() {
		panic("refWarpEstimation: det does not fit the resolve divisor process")
	}
	divShift, divFactor := refResolveDivisor(det.Int64())
	divShift -= warpedModelPrecBits
	if divShift < 0 {
		divFactor = divFactor << (-divShift)
		divShift = 0
	}
	round2Signed := func(v *big.Int) int64 {
		x := mul(v, n(divFactor))
		if divShift > 0 {
			half := new(big.Int).Lsh(n(1), uint(divShift-1))
			if x.Sign() >= 0 {
				x = new(big.Int).Rsh(add(x, half), uint(divShift))
			} else {
				x = new(big.Int).Neg(new(big.Int).Rsh(add(new(big.Int).Neg(x), half), uint(divShift)))
			}
		}
		// Every value that is clipped below fits in an int64 once
		// clipped.
		lim := n(1 << 40)
		if x.Cmp(lim) > 0 {
			return 1 << 40
		}
		if x.Cmp(new(big.Int).Neg(lim)) < 0 {
			return -1 << 40
		}
		return x.Int64()
	}
	clip3 := func(lo, hi, v int64) int64 { return min(max(v, lo), hi) }
	nondiag := func(v *big.Int) int64 {
		return clip3(-warpedModelNondiagaffineClamp+1, warpedModelNondiagaffineClamp-1, round2Signed(v))
	}
	diag := func(v *big.Int) int64 {
		return clip3((1<<warpedModelPrecBits)-warpedModelNondiagaffineClamp+1, (1<<warpedModelPrecBits)+warpedModelNondiagaffineClamp-1, round2Signed(v))
	}
	neg := func(v *big.Int) *big.Int { return new(big.Int).Neg(v) }
	localWarpParams[2] = diag(sub(mul(A[1][1], Bx[0]), mul(A[0][1], Bx[1])))
	localWarpParams[3] = nondiag(add(mul(neg(A[0][1]), Bx[0]), mul(A[0][0], Bx[1])))
	localWarpParams[4] = nondiag(sub(mul(A[1][1], By[0]), mul(A[0][1], By[1])))
	localWarpParams[5] = diag(add(mul(neg(A[0][1]), By[0]), mul(A[0][0], By[1])))
	mvx := int64(mv[1])
	mvy := int64(mv[0])
	vx := mvx*(1<<(warpedModelPrecBits-3)) - (midX*(localWarpParams[2]-(1<<warpedModelPrecBits)) + midY*localWarpParams[3])
	vy := mvy*(1<<(warpedModelPrecBits-3)) - (midX*localWarpParams[4] + midY*(localWarpParams[5]-(1<<warpedModelPrecBits)))
	localWarpParams[0] = clip3(-warpedModelTransClamp, warpedModelTransClamp-1, vx)
	localWarpParams[1] = clip3(-warpedModelTransClamp, warpedModelTransClamp-1, vy)
	return localWarpParams, true
}

// refBlockWarp is the block warp process of Section 7.11.3.5, written as
// the specification gives it, for the part i8, j8 of the region of plane
// of w × h samples at x, y, from the reference frame ref, whose
// RefUpscaledWidth and RefFrameHeight are its Width and Height, by
// warpParams, with the Warped_Filters of warpedFilters. It writes the
// part into pred, in rows of w.
func refBlockWarp(ref *ycbcr.Planes, plane, x, y, i8, j8, w, h int, warpParams [6]int64, interRound0, interRound1 int, pred []int32) {
	const (
		warpedModelPrecBits   = 16     // WARPEDMODEL_PREC_BITS
		warpedDiffPrecBits    = 10     // WARPEDDIFF_PREC_BITS
		warpedPixelPrecShifts = 1 << 6 // WARPEDPIXEL_PREC_SHIFTS
	)
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	round2 := func(x int64, n int) int64 { return (x + 1<<(n-1)) >> n }
	subX, subY := 0, 0
	pix, stride := ref.Y, ref.YStride
	if plane > 0 {
		subX, subY = b2i(ref.SubsamplingX), b2i(ref.SubsamplingY)
		pix, stride = ref.Cb, ref.CStride
		if plane == 2 {
			pix = ref.Cr
		}
	}
	lastX := ((ref.Width + subX) >> subX) - 1
	lastY := ((ref.Height + subY) >> subY) - 1
	srcX := int64((x + j8*8 + 4) << subX)
	srcY := int64((y + i8*8 + 4) << subY)
	dstX := warpParams[2]*srcX + warpParams[3]*srcY + warpParams[0]
	dstY := warpParams[4]*srcX + warpParams[5]*srcY + warpParams[1]
	_, alpha, beta, gamma, delta := refSetupShear(warpParams)
	var intermediate [15][8]int64
	x4 := dstX >> subX
	y4 := dstY >> subY
	ix4 := int(x4 >> warpedModelPrecBits)
	sx4 := x4 & ((1 << warpedModelPrecBits) - 1)
	iy4 := int(y4 >> warpedModelPrecBits)
	sy4 := y4 & ((1 << warpedModelPrecBits) - 1)
	for i1 := -7; i1 < 8; i1++ {
		for i2 := -4; i2 < 4; i2++ {
			sx := sx4 + alpha*int64(i2) + beta*int64(i1)
			offs := round2(sx, warpedDiffPrecBits) + warpedPixelPrecShifts
			var s int64
			for i3 := range 8 {
				s += int64(warpedFilters[offs][i3]) *
					int64(pix[clip3(0, lastY, iy4+i1)*stride+clip3(0, lastX, ix4+i2-3+i3)])
			}
			intermediate[i1+7][i2+4] = round2(s, interRound0)
		}
	}
	for i1 := -4; i1 < min(4, h-i8*8-4); i1++ {
		for i2 := -4; i2 < min(4, w-j8*8-4); i2++ {
			sy := sy4 + gamma*int64(i2) + delta*int64(i1)
			offs := round2(sy, warpedDiffPrecBits) + warpedPixelPrecShifts
			var s int64
			for i3 := range 8 {
				s += int64(warpedFilters[offs][i3]) * intermediate[i1+i3+4][i2+4]
			}
			pred[(i8*8+i1+4)*w+j8*8+i2+4] = int32(round2(s, interRound1))
		}
	}
}

// refWarpBlock describes a block for refPredictWarp: the inputs of the
// inter prediction process of Section 7.11.3.1 that decide whether it
// warps, and those of the block inter prediction process it falls back
// to.
type refWarpBlock struct {
	frameW, frameH  int
	bitDepth        int
	forceIntegerMV  bool
	yMode           predMode
	motionMode      motionMode
	localValid      bool
	localWarpParams [6]int64
	gmType          [totalRefsPerFrame]GlobalMotionType
	gmParams        [totalRefsPerFrame][6]int64
	refFrame        [2]int8
	mv              [2]motionVector
	interpFilter    [2]InterpolationFilter
	// refs holds the reference frames from LAST_FRAME, each of its own
	// size.
	refs [refsPerFrame]*ycbcr.Planes
}

// refPredictWarp is the prediction of predictInter for the region of
// plane of w × h samples at x, y of the block b, written as Section
// 7.11.3.1 gives it, for a block that predicts from one reference frame
// or from two whose predictions it averages: the derivation of useWarp,
// with the setup shear process for globalValid, and for each reference
// frame refBlockWarp over every part of the region or, where useWarp is
// 0, refBlockInterPrediction. It returns the samples, clipped as
// CurrFrame holds them, in rows of w, and whether each reference frame
// was warped.
func refPredictWarp(b *refWarpBlock, plane, x, y, w, h int) ([]uint16, [2]bool) {
	isCompound := b.refFrame[1] > intraFrame
	// Section 7.11.3.2.
	interRound0, interRound1 := 3, 11
	if isCompound {
		interRound1 = 7
	}
	if b.bitDepth == 12 {
		interRound0 = interRound0 + 2
		if !isCompound {
			interRound1 = interRound1 - 2
		}
	}
	interPostRound := 7
	if isCompound {
		interPostRound = 2*7 - (interRound0 + interRound1)
	}
	var preds [2][]int32
	var warped [2]bool
	for refList := range 1 + b2i(isCompound) {
		refFrame := b.refFrame[refList]
		ref := b.refs[refFrame-lastFrame]
		globalValid := false
		if (b.yMode == globalMV || b.yMode == globalGlobalMV) && b.gmType[refFrame] > Translation {
			globalValid, _, _, _, _ = refSetupShear(b.gmParams[refFrame])
		}
		xScale := ((ref.Width << 14) + (b.frameW / 2)) / b.frameW
		yScale := ((ref.Height << 14) + (b.frameH / 2)) / b.frameH
		isScaled := xScale != 1<<14 || yScale != 1<<14
		useWarp := 0
		switch {
		case w < 8 || h < 8:
			useWarp = 0
		case b.forceIntegerMV:
			useWarp = 0
		case b.motionMode == motionLocalWarp && b.localValid:
			useWarp = 1
		case (b.yMode == globalMV || b.yMode == globalGlobalMV) && b.gmType[refFrame] > Translation && !isScaled && globalValid:
			useWarp = 2
		}
		if useWarp != 0 {
			warpParams := b.localWarpParams
			if useWarp == 2 {
				warpParams = b.gmParams[refFrame]
			}
			preds[refList] = make([]int32, w*h)
			for i8 := 0; i8 <= (h-1)>>3; i8++ {
				for j8 := 0; j8 <= (w-1)>>3; j8++ {
					refBlockWarp(ref, plane, x, y, i8, j8, w, h, warpParams, interRound0, interRound1, preds[refList])
				}
			}
			warped[refList] = true
			continue
		}
		preds[refList] = refBlockInterPrediction(ref, b.frameW, b.frameH, plane, x, y, w, h, b.mv[refList], b.interpFilter, interRound0, interRound1)
	}
	out := make([]uint16, w*h)
	for i := range out {
		v := preds[0][i]
		if isCompound {
			v = round2(preds[0][i]+preds[1][i], 1+interPostRound)
		}
		out[i] = uint16(min(max(v, 0), 1<<b.bitDepth-1))
	}
	return out, warped
}
