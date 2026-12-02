package av1

import "manael.org/x/image/internal/ycbcr"

// refPredictInter is the prediction of predictInter, written as Sections
// 7.11.3.2 to 7.11.3.4 give it, without compound prediction: the motion
// vector scaling process from a reference frame ref of its own size to a
// frame of frameW × frameH luma samples, and the block inter prediction
// process with every tap of Subpel_Filters, horizontal filter typ[ 1 ]
// and vertical filter typ[ 0 ], for the region of plane of w × h samples
// at x, y, with the motion vector mv. It returns the samples, clipped as
// CurrFrame holds them, in rows of w.
func refPredictInter(ref *ycbcr.Planes, frameW, frameH, plane, x, y, w, h int, mv motionVector, typ [2]InterpolationFilter, bitDepth int) []uint16 {
	interRound0, interRound1 := 3, 11
	if bitDepth == 12 {
		interRound0, interRound1 = 5, 9
	}
	subX, subY := 0, 0
	pix, stride := ref.Y, ref.YStride
	if plane > 0 {
		subX, subY = 1, 1
		pix, stride = ref.Cb, ref.CStride
		if plane == 2 {
			pix = ref.Cr
		}
	}
	// Section 7.11.3.3.
	xScale := ((ref.Width << 14) + (frameW / 2)) / frameW
	yScale := ((ref.Height << 14) + (frameH / 2)) / frameH
	halfSample := 1 << (4 - 1)
	origX := ((x << 4) + ((2 * int(mv[1])) >> subX) + halfSample)
	origY := ((y << 4) + ((2 * int(mv[0])) >> subY) + halfSample)
	baseX := (origX*xScale - (halfSample << 14))
	baseY := (origY*yScale - (halfSample << 14))
	off := ((1 << (10 - 4)) / 2)
	startX := int(round2Signed(int64(baseX), 14+4-10)) + off
	startY := int(round2Signed(int64(baseY), 14+4-10)) + off
	xStep := int(round2Signed(int64(xScale), 14-10))
	yStep := int(round2Signed(int64(yScale), 14-10))
	// Section 7.11.3.4.
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	lastX := ((ref.Width + subX) >> subX) - 1
	lastY := ((ref.Height + subY) >> subY) - 1
	intermediateHeight := (((h-1)*yStep + (1 << 10) - 1) >> 10) + 8
	small := func(f InterpolationFilter, n int) int {
		if n <= 4 {
			switch f {
			case EightTap, EightTapSharp:
				return 4
			case EightTapSmooth:
				return 5
			}
		}
		return int(f)
	}
	intermediate := make([][]int32, intermediateHeight)
	interpFilter := small(typ[1], w)
	for r := range intermediateHeight {
		intermediate[r] = make([]int32, w)
		for c := range w {
			var s int32
			p := startX + xStep*c
			for t := range 8 {
				s += subpelFilters[interpFilter][(p>>6)&15][t] *
					int32(pix[clip3(0, lastY, (startY>>10)+r-3)*stride+clip3(0, lastX, (p>>10)+t-3)])
			}
			intermediate[r][c] = round2(s, interRound0)
		}
	}
	interpFilter = small(typ[0], h)
	pred := make([]uint16, w*h)
	for r := range h {
		for c := range w {
			var s int32
			p := (startY & 1023) + yStep*r
			for t := range 8 {
				s += subpelFilters[interpFilter][(p>>6)&15][t] * intermediate[(p>>10)+t][c]
			}
			pred[r*w+c] = uint16(clip3(0, 1<<bitDepth-1, int(round2(s, interRound1))))
		}
	}
	return pred
}
