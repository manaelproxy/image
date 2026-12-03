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

import "manael.org/x/image/internal/ycbcr"

// refOBMCFrame is what the overlapped motion compensation process of
// Section 7.11.3.9 reads of a frame of frameW × frameH luma samples and
// miRows × miCols mode info units, as the specification names it:
// MiSizes, RefFrames, Mvs and InterpFilters by mode info position, the
// reference frames from LAST_FRAME to ALTREF_FRAME, the bit depth and
// the subsampling of the chroma.
type refOBMCFrame struct {
	miRows, miCols  int
	frameW, frameH  int
	bitDepth        int
	subX, subY      int
	miSizes         [][]blockSize
	refFrames       [][][2]int8
	mvs             [][][2]motionVector
	interpFilters   [][][2]InterpolationFilter
	refs            [refsPerFrame]*ycbcr.Planes
	availU, availL  bool
	miRow, miCol    int
	miSize          blockSize
	currFrame       []uint16 // CurrFrame[ plane ], in rows of stride.
	stride          int
	interRound0     int
	interRound1     int
	predictOverlaps int
}

// refOverlappedMotionCompensation is the overlapped motion compensation
// process of Section 7.11.3.9 for plane, with w and h, written as the
// specification gives it, with the overlap blending process of Section
// 7.11.3.10 and the block inter prediction of refBlockInterPrediction.
func refOverlappedMotionCompensation(fr *refOBMCFrame, plane, w, h int) {
	subX, subY := 0, 0
	if plane > 0 {
		subX, subY = fr.subX, fr.subY
	}
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	predictOverlap := func(candRow, candCol, x4, y4, predW, predH, pass int, mask []int) {
		fr.predictOverlaps++
		mv := fr.mvs[candRow][candCol][0]
		ref := fr.refs[fr.refFrames[candRow][candCol][0]-lastFrame]
		predX := (x4 * 4) >> subX
		predY := (y4 * 4) >> subY
		obmcPred := refBlockInterPrediction(ref, fr.frameW, fr.frameH, plane, predX, predY, predW, predH, mv,
			fr.interpFilters[candRow][candCol], fr.interRound0, fr.interRound1)
		for i := range obmcPred {
			obmcPred[i] = min(max(obmcPred[i], 0), 1<<fr.bitDepth-1)
		}
		// Section 7.11.3.10.
		for i := range predH {
			for j := range predW {
				var m int
				if pass == 0 {
					m = mask[i]
				} else {
					m = mask[j]
				}
				c := &fr.currFrame[(predY+i)*fr.stride+predX+j]
				*c = uint16(round2(int32(m)*int32(*c)+int32(64-m)*obmcPred[i*predW+j], 6))
			}
		}
	}
	getObmcMask := func(length int) []int {
		switch length {
		case 2:
			return []int{45, 64}
		case 4:
			return []int{39, 50, 59, 64}
		case 8:
			return []int{36, 42, 48, 53, 57, 61, 64, 64}
		case 16:
			return []int{34, 37, 40, 43, 46, 49, 52, 54, 56, 58, 60, 61, 64, 64, 64, 64}
		default:
			return []int{33, 35, 36, 38, 40, 41, 43, 44, 45, 47, 48, 50, 51, 52, 53, 55,
				56, 57, 58, 59, 60, 60, 61, 62, 64, 64, 64, 64, 64, 64, 64, 64}
		}
	}
	const miSize = 4 // MI_SIZE
	if fr.availU {
		if subsampledSize[fr.miSize][subX][subY] >= block8x8 {
			pass := 0
			w4 := int(numW4[fr.miSize])
			x4 := fr.miCol
			y4 := fr.miRow
			nCount := 0
			nLimit := min(4, int(miWidthLog2[fr.miSize]))
			for nCount < nLimit && x4 < min(fr.miCols, fr.miCol+w4) {
				candRow := fr.miRow - 1
				candCol := x4 | 1
				candSz := fr.miSizes[candRow][candCol]
				step4 := clip3(2, 16, int(numW4[candSz]))
				if fr.refFrames[candRow][candCol][0] > intraFrame {
					nCount++
					predW := min(w, (step4*miSize)>>subX)
					predH := min(h>>1, 32>>subY)
					mask := getObmcMask(predH)
					predictOverlap(candRow, candCol, x4, y4, predW, predH, pass, mask)
				}
				x4 += step4
			}
		}
	}
	if fr.availL {
		pass := 1
		h4 := int(numH4[fr.miSize])
		x4 := fr.miCol
		y4 := fr.miRow
		nCount := 0
		nLimit := min(4, int(miHeightLog2[fr.miSize]))
		for nCount < nLimit && y4 < min(fr.miRows, fr.miRow+h4) {
			candCol := fr.miCol - 1
			candRow := y4 | 1
			candSz := fr.miSizes[candRow][candCol]
			step4 := clip3(2, 16, int(numH4[candSz]))
			if fr.refFrames[candRow][candCol][0] > intraFrame {
				nCount++
				predW := min(w>>1, 32>>subX)
				predH := min(h, (step4*miSize)>>subY)
				mask := getObmcMask(predW)
				predictOverlap(candRow, candCol, x4, y4, predW, predH, pass, mask)
			}
			y4 += step4
		}
	}
}
