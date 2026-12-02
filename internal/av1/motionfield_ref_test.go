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

// refMFFrame is what the projection process of Section 7.9.2 reads of a
// reference frame, as the specification holds it: RefMiRows,
// RefMiCols, RefFrameType, SavedOrderHints, and SavedRefFrames and
// SavedMvs at every mode info position.
type refMFFrame struct {
	miRows, miCols  int
	frameType       FrameType
	savedOrderHints [totalRefsPerFrame]uint32
	savedRefFrames  [][]int8
	savedMvs        [][][2]int32
}

// refMotionFieldEstimation is the motion field estimation process of
// Section 7.9, as the specification writes it, for the frame hdr of
// seq, whose reference frames, by RefFrame - LAST_FRAME, are refs. It
// returns MotionFieldMvs, and how many positions each reference frame,
// as src, projected a motion vector to.
func refMotionFieldEstimation(seq *SequenceHeader, hdr *FrameHeader, refs [refsPerFrame]*refMFFrame) (mfs [totalRefsPerFrame][][][2]int32, writes [totalRefsPerFrame]int) {
	// The constants of Section 3, as the specification gives them.
	const (
		stackSize = 3  // MFMV_STACK_SIZE
		maxDist   = 31 // MAX_FRAME_DISTANCE
		maxOffW   = 8  // MAX_OFFSET_WIDTH
		maxOffH   = 0  // MAX_OFFSET_HEIGHT
		miLog2    = 2  // MI_SIZE_LOG2
	)
	getRelativeDist := func(a, b uint32) int { return relativeDist(seq, a, b) }
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	clip3 := func(lo, hi, v int64) int64 { return min(max(v, lo), hi) }
	round2Signed := func(x int64, n uint) int64 {
		if x >= 0 {
			return (x + 1<<(n-1)) >> n
		}
		return -((-x + 1<<(n-1)) >> n)
	}
	w8, h8 := hdr.MiCols>>1, hdr.MiRows>>1
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		mfs[ref] = make([][][2]int32, h8)
		for y := range h8 {
			mfs[ref][y] = make([][2]int32, w8)
			for x := range w8 {
				for j := range 2 {
					mfs[ref][y][x][j] = -1 << 15
				}
			}
		}
	}
	// Section 7.9.3.
	getMvProjection := func(mv [2]int32, numerator, denominator int) [2]int32 {
		clippedDenominator := min(maxDist, denominator)
		clippedNumerator := clip3(-maxDist, maxDist, int64(numerator))
		var projMv [2]int32
		for i := range 2 {
			scaled := round2Signed(int64(mv[i])*clippedNumerator*divMult[clippedDenominator], 14)
			projMv[i] = int32(clip3(-(1<<14)+1, (1<<14)-1, scaled))
		}
		return projMv
	}
	// Section 7.9.4.
	var posValid bool
	project := func(v8 int, delta int32, dstSign, max8, maxOff8 int) int {
		base8 := (v8 >> 3) << 3
		var offset8 int
		if delta >= 0 {
			offset8 = int(delta >> (3 + 1 + miLog2))
		} else {
			offset8 = -int((-delta) >> (3 + 1 + miLog2))
		}
		v8 += dstSign * offset8
		if v8 < 0 || v8 >= max8 || v8 < base8-maxOff8 || v8 >= base8+8+maxOff8 {
			posValid = false
		}
		return v8
	}
	// Section 7.9.2.
	projection := func(src, dstSign int) bool {
		r := refs[src-lastFrame]
		if r.miRows != hdr.MiRows || r.miCols != hdr.MiCols || r.frameType == IntraOnlyFrame || r.frameType == KeyFrame {
			return false
		}
		for y8 := range h8 {
			for x8 := range w8 {
				row, col := 2*y8+1, 2*x8+1
				srcRef := r.savedRefFrames[row][col]
				if srcRef > intraFrame {
					refToCur := getRelativeDist(hdr.OrderHints[src], hdr.OrderHint)
					refOffset := getRelativeDist(hdr.OrderHints[src], r.savedOrderHints[srcRef])
					posValid = abs(refToCur) <= maxDist && abs(refOffset) <= maxDist && refOffset > 0
					if posValid {
						mv := r.savedMvs[row][col]
						projMv := getMvProjection(mv, refToCur*dstSign, refOffset)
						posY8 := project(y8, projMv[0], dstSign, hdr.MiRows>>1, maxOffH)
						posX8 := project(x8, projMv[1], dstSign, hdr.MiCols>>1, maxOffW)
						if posValid {
							writes[src]++
							for dst := lastFrame; dst <= altrefFrame; dst++ {
								refToDst := getRelativeDist(hdr.OrderHint, hdr.OrderHints[dst])
								mfs[dst][posY8][posX8] = getMvProjection(mv, refToDst, refOffset)
							}
						}
					}
				}
			}
		}
		return true
	}
	// Section 7.9.1.
	lastAltOrderHint := refs[0].savedOrderHints[altrefFrame]
	curGoldOrderHint := hdr.OrderHints[goldenFrame]
	if lastAltOrderHint != curGoldOrderHint {
		projection(lastFrame, -1)
	}
	refStamp := stackSize - 2
	if getRelativeDist(hdr.OrderHints[bwdrefFrame], hdr.OrderHint) > 0 && projection(bwdrefFrame, 1) {
		refStamp--
	}
	if getRelativeDist(hdr.OrderHints[altref2Frame], hdr.OrderHint) > 0 && projection(altref2Frame, 1) {
		refStamp--
	}
	if getRelativeDist(hdr.OrderHints[altrefFrame], hdr.OrderHint) > 0 && refStamp >= 0 && projection(altrefFrame, 1) {
		refStamp--
	}
	if refStamp >= 0 {
		projection(last2Frame, -1)
	}
	return mfs, writes
}

// refMotionFieldStorage is the motion field motion vector storage
// process of Section 7.19, as the specification writes it, for the
// frame hdr of seq, whose RefFrames and Mvs are refFrames and mvs, with
// the order hints of the slots refOrderHint. It returns MfRefFrames and
// MfMvs.
func refMotionFieldStorage(seq *SequenceHeader, hdr *FrameHeader, refOrderHint [numRefFrames]uint32, refFrames [][][2]int8, mvs [][][2][2]int32) ([][]int8, [][][2]int32) {
	const limit = (1 << 12) - 1 // REFMVS_LIMIT
	mfRefFrames := make([][]int8, hdr.MiRows)
	mfMvs := make([][][2]int32, hdr.MiRows)
	for row := range hdr.MiRows {
		mfRefFrames[row] = make([]int8, hdr.MiCols)
		mfMvs[row] = make([][2]int32, hdr.MiCols)
		for col := range hdr.MiCols {
			mfRefFrames[row][col] = noneFrame
			mfMvs[row][col] = [2]int32{}
			for list := range 2 {
				r := refFrames[row][col][list]
				if r > intraFrame {
					refIdx := hdr.RefFrameIdx[r-lastFrame]
					dist := relativeDist(seq, refOrderHint[refIdx], hdr.OrderHint)
					if dist < 0 {
						mvRow, mvCol := mvs[row][col][list][0], mvs[row][col][list][1]
						if max(mvRow, -mvRow) <= limit && max(mvCol, -mvCol) <= limit {
							mfRefFrames[row][col] = r
							mfMvs[row][col] = [2]int32{mvRow, mvCol}
						}
					}
				}
			}
		}
	}
	return mfRefFrames, mfMvs
}
