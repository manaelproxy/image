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
	"math/rand/v2"
	"testing"
)

// TestOverlappedMotionCompensation checks the prediction of every plane
// of blocks of motion_mode OBMC against the literal transcriptions of
// Sections 7.11.3.1 to 7.11.3.4, 7.11.3.9 and 7.11.3.10: blocks of every
// size of 8 × 8 luma samples or more, some extending past the frame,
// with and without the blocks above and to the left available, whose
// neighbours are of random sizes, intra or predicting from random
// reference frames, of the frame's size and of other sizes, with random
// motion vectors and interpolation filters, in 4:2:0, 4:2:2, 4:4:4 and
// monochrome, at 8, 10 and 12 bits.
func TestOverlappedMotionCompensation(t *testing.T) {
	r := rand.New(rand.NewPCG(11, 12))
	var sizes []blockSize
	for bSize := block4x4; bSize < blockSizes; bSize++ {
		if blockWidth(bSize) >= 8 && blockHeight(bSize) >= 8 {
			sizes = append(sizes, bSize)
		}
	}
	const stride = 256
	overlaps := 0
	bySize := map[blockSize]int{}
	for i := range 1500 {
		bitDepth := []int{8, 10, 12}[i%3]
		// 4:2:0 two times in five, 4:2:2, 4:4:4 and monochrome.
		sub := [5][3]int{{1, 1, 3}, {1, 1, 3}, {1, 0, 3}, {0, 0, 3}, {1, 1, 1}}[i/3%5]
		frameW, frameH := 24+r.IntN(105), 24+r.IntN(105)
		miCols, miRows := 2*((frameW+7)>>3), 2*((frameH+7)>>3)
		// A size whose chroma 4:2:2 cannot subsample is drawn again.
		bSize := sizes[r.IntN(len(sizes))]
		for subsampledSize[bSize][sub[0]][sub[1]] == blockInvalid {
			bSize = sizes[r.IntN(len(sizes))]
		}
		bySize[bSize]++
		miRow, miCol := 2*r.IntN(miRows/2), 2*r.IntN(miCols/2)
		f := &frameState{
			hdr: &FrameHeader{FrameWidth: frameW, FrameHeight: frameH}, bitDepth: bitDepth,
			subX: sub[0], subY: sub[1], numPlanes: sub[2], miCols: miCols, miRows: miRows,
			refs: make([]miRef, miCols*miRows), miSizes: make([]blockSize, miCols*miRows),
		}
		fr := &refOBMCFrame{
			miRows: miRows, miCols: miCols, frameW: frameW, frameH: frameH, bitDepth: bitDepth, subX: sub[0], subY: sub[1],
			availU: miRow > 0 && r.IntN(6) > 0, availL: miCol > 0 && r.IntN(6) > 0,
			miRow: miRow, miCol: miCol, miSize: bSize, stride: stride,
			interRound0: 3, interRound1: 11,
		}
		if bitDepth == 12 {
			fr.interRound0, fr.interRound1 = 5, 9
		}
		for ref := range f.refPlanes {
			refW, refH := frameW, frameH
			if r.IntN(3) == 0 {
				refW = min(max(frameW/2+r.IntN(frameW*3/2), (frameW+15)/16), 2*frameW)
				refH = min(max(frameH/2+r.IntN(frameH*3/2), (frameH+15)/16), 2*frameH)
			}
			f.refPlanes[ref] = randomPlanesSubsampled(r, refW, refH, bitDepth, f.subX, f.subY)
			fr.refs[ref] = f.refPlanes[ref]
		}
		randomRef := func() miRef {
			m := miRef{written: true, isInter: true, refFrame: [2]int8{int8(lastFrame + r.IntN(refsPerFrame)), noneFrame}}
			if r.IntN(4) == 0 {
				m = miRef{written: true, refFrame: [2]int8{intraFrame, noneFrame}}
			}
			m.mv[0] = [2]int16{int16(r.IntN(1024) - 512), int16(r.IntN(1024) - 512)}
			m.filter = [2]InterpolationFilter{InterpolationFilter(r.IntN(4)), InterpolationFilter(r.IntN(4))}
			return m
		}
		// Every mode info unit is of a block of its own, but for those of
		// the current block.
		cur := randomRef()
		cur.isInter, cur.refFrame[0] = true, int8(lastFrame+r.IntN(refsPerFrame))
		for row := range miRows {
			for col := range miCols {
				k := row*miCols + col
				if row >= miRow && row < miRow+int(numH4[bSize]) && col >= miCol && col < miCol+int(numW4[bSize]) {
					f.refs[k], f.miSizes[k] = cur, bSize
					continue
				}
				f.refs[k], f.miSizes[k] = randomRef(), blockSize(r.IntN(int(blockSizes)))
			}
		}
		fr.miSizes = make([][]blockSize, miRows)
		fr.refFrames = make([][][2]int8, miRows)
		fr.mvs = make([][][2]motionVector, miRows)
		fr.interpFilters = make([][][2]InterpolationFilter, miRows)
		for row := range miRows {
			fr.miSizes[row] = f.miSizes[row*miCols:][:miCols]
			fr.refFrames[row] = make([][2]int8, miCols)
			fr.mvs[row] = make([][2]motionVector, miCols)
			fr.interpFilters[row] = make([][2]InterpolationFilter, miCols)
			for col := range miCols {
				m := &f.refs[row*miCols+col]
				fr.refFrames[row][col] = m.refFrame
				fr.mvs[row][col][0] = motionVector{int32(m.mv[0][0]), int32(m.mv[0][1])}
				fr.interpFilters[row][col] = m.filter
			}
		}
		for p := range f.cur {
			f.cur[p] = plane{pix: make([]uint16, stride*stride), stride: stride}
		}
		tc := &tileCoder{f: f}
		tc.b = block{
			miRow: miRow, miCol: miCol, miSize: bSize, hasChroma: f.numPlanes > 1, isInter: true,
			availU: fr.availU, availL: fr.availL, refFrame: cur.refFrame, motionMode: motionOBMC,
		}
		tc.predictInterBlock()
		for p := range f.numPlanes {
			subX, subY := f.planeSubsampling(p)
			x, y := miCol*4>>subX, miRow*4>>subY
			w, h := blockWidth(bSize)>>subX, blockHeight(bSize)>>subY
			mv := motionVector{int32(cur.mv[0][0]), int32(cur.mv[0][1])}
			pred := refPredictInter(f.refPlanes[cur.refFrame[0]-lastFrame], frameW, frameH, p, x, y, w, h, mv, cur.filter, bitDepth)
			fr.currFrame = make([]uint16, stride*stride)
			for row := range h {
				copy(fr.currFrame[(y+row)*stride+x:], pred[row*w:][:w])
			}
			n := fr.predictOverlaps
			refOverlappedMotionCompensation(fr, p, w, h)
			overlaps += fr.predictOverlaps - n
			for row := range h {
				for col := range w {
					k := (y+row)*stride + x + col
					if got, want := f.cur[p].pix[k], fr.currFrame[k]; got != want {
						t.Fatalf("case %d, plane %d subsampled by %d, %d, %d bits, block size %d at %d, %d, above %v, left %v: sample %d, %d is %d, want %d",
							i, p, subX, subY, bitDepth, bSize, miCol, miRow, fr.availU, fr.availL, col, row, got, want)
					}
				}
			}
		}
	}
	if overlaps == 0 {
		t.Error("no prediction from a neighbour")
	}
	for _, bSize := range sizes {
		if bySize[bSize] == 0 {
			t.Errorf("no block of size %d", bSize)
		}
	}
}

// TestOBMCMask checks that get_obmc_mask() returns the masks of Section
// 7.11.3.9 by length, each of which gives the current block's prediction
// all the weight past the first three quarters of its length.
func TestOBMCMask(t *testing.T) {
	for _, length := range []int{2, 4, 8, 16, 32} {
		m := obmcMask(length)
		if len(m) != length {
			t.Fatalf("length %d: mask of %d weights", length, len(m))
		}
		for i := length * 3 / 4; i < length; i++ {
			if m[i] != 64 {
				t.Errorf("length %d: weight %d is %d, want 64", length, i, m[i])
			}
		}
	}
}
