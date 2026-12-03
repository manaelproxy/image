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

// refWarpFrame is what the find warp samples process of Section 7.10.4
// reads, as the specification names it: MiSizes, RefFrames, Mvs, which
// of RefFrames the frame has written, MiRows and MiCols, the tile, and
// the current block.
type refWarpFrame struct {
	miRows, miCols                             int
	miRowStart, miRowEnd, miColStart, miColEnd int
	miSizes                                    [][]blockSize
	refFrames                                  [][][2]int8
	written                                    [][]bool
	mvs                                        [][][2]motionVector
	miRow, miCol                               int
	miSize                                     blockSize
	availU, availL                             bool
	refFrame                                   [2]int8
	mv                                         [2]motionVector
}

// refFindWarpSamples is the find warp samples process of Section 7.10.4,
// with the add sample process of Section 7.10.4.2, written as the
// specification gives it. It returns NumSamples, NumSamplesScanned and
// CandList.
func refFindWarpSamples(fr *refWarpFrame) (numSamples, numSamplesScanned int, candList [8][4]int) {
	const leastSquaresSamplesMax = 8 // LEAST_SQUARES_SAMPLES_MAX
	isInside := func(candR, candC int) bool {
		return candC >= fr.miColStart && candC < fr.miColEnd && candR >= fr.miRowStart && candR < fr.miRowEnd
	}
	clip3 := func(lo, hi, v int) int { return min(max(v, lo), hi) }
	abs := func(v int) int { return max(v, -v) }
	addSample := func(deltaRow, deltaCol int) {
		if numSamplesScanned >= leastSquaresSamplesMax {
			return
		}
		mvRow := fr.miRow + deltaRow
		mvCol := fr.miCol + deltaCol
		if !isInside(mvRow, mvCol) {
			return
		}
		if !fr.written[mvRow][mvCol] {
			return
		}
		if fr.refFrames[mvRow][mvCol][0] != fr.refFrame[0] {
			return
		}
		if fr.refFrames[mvRow][mvCol][1] != noneFrame {
			return
		}
		candSz := fr.miSizes[mvRow][mvCol]
		candW4 := int(numW4[candSz])
		candH4 := int(numH4[candSz])
		candRow := mvRow & ^(candH4 - 1)
		candCol := mvCol & ^(candW4 - 1)
		midY := candRow*4 + candH4*2 - 1
		midX := candCol*4 + candW4*2 - 1
		threshold := clip3(16, 112, max(blockWidth(fr.miSize), blockHeight(fr.miSize)))
		mvDiffRow := abs(int(fr.mvs[candRow][candCol][0][0] - fr.mv[0][0]))
		mvDiffCol := abs(int(fr.mvs[candRow][candCol][0][1] - fr.mv[0][1]))
		valid := mvDiffRow+mvDiffCol <= threshold
		var cand [4]int
		cand[0] = midY * 8
		cand[1] = midX * 8
		cand[2] = midY*8 + int(fr.mvs[candRow][candCol][0][0])
		cand[3] = midX*8 + int(fr.mvs[candRow][candCol][0][1])
		numSamplesScanned++
		if !valid && numSamplesScanned > 1 {
			return
		}
		candList[numSamples] = cand
		if valid {
			numSamples++
		}
	}
	w4 := int(numW4[fr.miSize])
	h4 := int(numH4[fr.miSize])
	doTopLeft := true
	doTopRight := true
	if fr.availU {
		srcSize := fr.miSizes[fr.miRow-1][fr.miCol]
		srcW := int(numW4[srcSize])
		if w4 <= srcW {
			colOffset := -(fr.miCol & (srcW - 1))
			if colOffset < 0 {
				doTopLeft = false
			}
			if colOffset+srcW > w4 {
				doTopRight = false
			}
			addSample(-1, 0)
		} else {
			var miStep int
			for i := 0; i < min(w4, fr.miCols-fr.miCol); i += miStep {
				srcSize = fr.miSizes[fr.miRow-1][fr.miCol+i]
				srcW = int(numW4[srcSize])
				miStep = min(w4, srcW)
				addSample(-1, i)
			}
		}
	}
	if fr.availL {
		srcSize := fr.miSizes[fr.miRow][fr.miCol-1]
		srcH := int(numH4[srcSize])
		if h4 <= srcH {
			rowOffset := -(fr.miRow & (srcH - 1))
			if rowOffset < 0 {
				doTopLeft = false
			}
			addSample(0, -1)
		} else {
			var miStep int
			for i := 0; i < min(h4, fr.miRows-fr.miRow); i += miStep {
				srcSize = fr.miSizes[fr.miRow+i][fr.miCol-1]
				srcH = int(numH4[srcSize])
				miStep = min(h4, srcH)
				addSample(i, -1)
			}
		}
	}
	if doTopLeft {
		addSample(-1, -1)
	}
	if doTopRight {
		if max(w4, h4) <= 16 {
			addSample(-1, w4)
		}
	}
	if numSamples == 0 && numSamplesScanned > 0 {
		numSamples = 1
	}
	return numSamples, numSamplesScanned, candList
}
