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
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"
)

// specPredict is a literal transcription of the intra prediction
// process of Section 7.11.2 without the intra edge filter, kept as close
// to the text as Go allows, with maps for AboveRow and LeftCol so that
// index -1 reads as it does there. predictIntra is checked against it.
func specPredict(cur [][]int, q *intraParams) [][]int {
	w, h := 1<<q.log2W, 1<<q.log2H
	x, y := q.x, q.y
	bd := q.bitDepth
	aboveRow, leftCol := map[int]int{}, map[int]int{}
	for i := 0; i <= w+h-1; i++ {
		switch {
		case !q.haveAbove && q.haveLeft:
			aboveRow[i] = cur[y][x-1]
		case !q.haveAbove && !q.haveLeft:
			aboveRow[i] = 1<<(bd-1) - 1
		default:
			aboveLimit := min(q.maxX, x+w-1)
			if q.haveAboveRight {
				aboveLimit = min(q.maxX, x+2*w-1)
			}
			aboveRow[i] = cur[y-1][min(aboveLimit, x+i)]
		}
		switch {
		case !q.haveLeft && q.haveAbove:
			leftCol[i] = cur[y-1][x]
		case !q.haveLeft && !q.haveAbove:
			leftCol[i] = 1<<(bd-1) + 1
		default:
			leftLimit := min(q.maxY, y+h-1)
			if q.haveBelowLeft {
				leftLimit = min(q.maxY, y+2*h-1)
			}
			leftCol[i] = cur[min(leftLimit, y+i)][x-1]
		}
	}
	switch {
	case q.haveAbove && q.haveLeft:
		aboveRow[-1] = cur[y-1][x-1]
	case q.haveAbove:
		aboveRow[-1] = cur[y-1][x]
	case q.haveLeft:
		aboveRow[-1] = cur[y][x-1]
	default:
		aboveRow[-1] = 1 << (bd - 1)
	}
	leftCol[-1] = aboveRow[-1]
	clip1 := func(v int) int { return min(max(v, 0), 1<<bd-1) }
	pred := make([][]int, h)
	for i := range pred {
		pred[i] = make([]int, w)
	}
	mode := q.mode
	switch {
	case q.filterIntra:
		// Section 7.11.2.3.
		w4, h2 := w>>2, h>>1
		for i2 := 0; i2 < h2; i2++ {
			for j4 := 0; j4 < w4; j4++ {
				var p [7]int
				for i := 0; i < 7; i++ {
					if i < 5 {
						switch {
						case i2 == 0:
							p[i] = aboveRow[(j4<<2)+i-1]
						case j4 == 0 && i == 0:
							p[i] = leftCol[(i2<<1)-1]
						default:
							p[i] = pred[(i2<<1)-1][(j4<<2)+i-1]
						}
					} else {
						if j4 == 0 {
							p[i] = leftCol[(i2<<1)+i-5]
						} else {
							p[i] = pred[(i2<<1)+i-5][(j4<<2)-1]
						}
					}
				}
				for i1 := 0; i1 <= 1; i1++ {
					for j1 := 0; j1 <= 3; j1++ {
						pr := 0
						for i := 0; i < 7; i++ {
							pr += int(intraFilterTaps[q.filterMode][(i1<<2)+j1][i]) * p[i]
						}
						pred[(i2<<1)+i1][(j4<<2)+j1] = clip1(r2s(pr, 4))
					}
				}
			}
		}
	case mode >= vPred && mode <= d67Pred:
		pAngle := int(modeToAngle[mode]) + q.angleDelta*angleStep
		upsampleAbove, upsampleLeft := 0, 0
		if q.edgeFilter {
			if pAngle != 90 && pAngle != 180 {
				if pAngle > 90 && pAngle < 180 && w+h >= 24 {
					// Section 7.11.2.7.
					c := r2(leftCol[0]*5+aboveRow[-1]*6+aboveRow[0]*5, 4)
					leftCol[-1], aboveRow[-1] = c, c
				}
				if q.haveAbove {
					strength := specEdgeStrength(w, h, q.filterType, pAngle-90)
					numPx := min(w, q.maxX-x+1) + 1
					if pAngle < 90 {
						numPx += h
					}
					specEdgeFilter(aboveRow, numPx, strength)
				}
				if q.haveLeft {
					strength := specEdgeStrength(w, h, q.filterType, pAngle-180)
					numPx := min(h, q.maxY-y+1) + 1
					if pAngle > 180 {
						numPx += w
					}
					specEdgeFilter(leftCol, numPx, strength)
				}
			}
			upsampleAbove = specUpsample(w, h, q.filterType, pAngle-90)
			numPx := w
			if pAngle < 90 {
				numPx += h
			}
			if upsampleAbove == 1 {
				specUpsampleEdge(aboveRow, numPx, clip1)
			}
			upsampleLeft = specUpsample(w, h, q.filterType, pAngle-180)
			numPx = h
			if pAngle > 180 {
				numPx += w
			}
			if upsampleLeft == 1 {
				specUpsampleEdge(leftCol, numPx, clip1)
			}
		}
		var dx, dy int
		if pAngle < 90 {
			dx = int(drIntraDerivative[pAngle])
		} else if pAngle > 90 && pAngle < 180 {
			dx = int(drIntraDerivative[180-pAngle])
		}
		if pAngle > 90 && pAngle < 180 {
			dy = int(drIntraDerivative[pAngle-90])
		} else if pAngle > 180 {
			dy = int(drIntraDerivative[270-pAngle])
		}
		for i := range h {
			for j := range w {
				switch {
				case pAngle < 90:
					idx := (i + 1) * dx
					base := (idx >> (6 - upsampleAbove)) + (j << upsampleAbove)
					shift := ((idx << upsampleAbove) >> 1) & 0x1F
					maxBaseX := (w + h - 1) << upsampleAbove
					if base < maxBaseX {
						pred[i][j] = r2(at(aboveRow, base)*(32-shift)+at(aboveRow, base+1)*shift, 5)
					} else {
						pred[i][j] = at(aboveRow, maxBaseX)
					}
				case pAngle > 90 && pAngle < 180:
					idx := j<<6 - (i+1)*dx
					base := idx >> (6 - upsampleAbove)
					if base >= -(1 << upsampleAbove) {
						shift := ((idx << upsampleAbove) >> 1) & 0x1F
						pred[i][j] = r2(at(aboveRow, base)*(32-shift)+at(aboveRow, base+1)*shift, 5)
					} else {
						idx = i<<6 - (j+1)*dy
						base = idx >> (6 - upsampleLeft)
						shift := ((idx << upsampleLeft) >> 1) & 0x1F
						pred[i][j] = r2(at(leftCol, base)*(32-shift)+at(leftCol, base+1)*shift, 5)
					}
				case pAngle > 180:
					idx := (j + 1) * dy
					base := (idx >> (6 - upsampleLeft)) + (i << upsampleLeft)
					shift := ((idx << upsampleLeft) >> 1) & 0x1F
					pred[i][j] = r2(at(leftCol, base)*(32-shift)+at(leftCol, base+1)*shift, 5)
				case pAngle == 90:
					pred[i][j] = aboveRow[j]
				default:
					pred[i][j] = leftCol[i]
				}
			}
		}
	case mode == smoothPred || mode == smoothVPred || mode == smoothHPred:
		smWeightsX, smWeightsY := smWeights[q.log2W], smWeights[q.log2H]
		for i := range h {
			for j := range w {
				wy, wx := int(smWeightsY[i]), int(smWeightsX[j])
				switch mode {
				case smoothPred:
					smoothPred := wy*aboveRow[j] + (256-wy)*leftCol[h-1] + wx*leftCol[i] + (256-wx)*aboveRow[w-1]
					pred[i][j] = r2(smoothPred, 9)
				case smoothVPred:
					pred[i][j] = r2(wy*aboveRow[j]+(256-wy)*leftCol[h-1], 8)
				default:
					pred[i][j] = r2(wx*leftCol[i]+(256-wx)*aboveRow[w-1], 8)
				}
			}
		}
	case mode == dcPred:
		var avg int
		switch {
		case q.haveLeft && q.haveAbove:
			sum := 0
			for k := range h {
				sum += leftCol[k]
			}
			for k := range w {
				sum += aboveRow[k]
			}
			sum += (w + h) >> 1
			avg = sum / (w + h)
		case q.haveLeft:
			sum := 0
			for k := range h {
				sum += leftCol[k]
			}
			avg = clip1((sum + h>>1) >> q.log2H)
		case q.haveAbove:
			sum := 0
			for k := range w {
				sum += aboveRow[k]
			}
			avg = clip1((sum + w>>1) >> q.log2W)
		default:
			avg = 1 << (bd - 1)
		}
		for i := range h {
			for j := range w {
				pred[i][j] = avg
			}
		}
	default: // PAETH_PRED
		for i := range h {
			for j := range w {
				base := aboveRow[j] + leftCol[i] - aboveRow[-1]
				pLeft := abs(base - leftCol[i])
				pTop := abs(base - aboveRow[j])
				pTopLeft := abs(base - aboveRow[-1])
				switch {
				case pLeft <= pTop && pLeft <= pTopLeft:
					pred[i][j] = leftCol[i]
				case pTop <= pTopLeft:
					pred[i][j] = aboveRow[j]
				default:
					pred[i][j] = aboveRow[-1]
				}
			}
		}
	}
	return pred
}

// r2 is Round2 and r2s Round2Signed, Section 4.7.
func r2(x, n int) int { return (x + 1<<(n-1)) >> n }

func r2s(x, n int) int {
	if x < 0 {
		return -r2(-x, n)
	}
	return r2(x, n)
}

// at returns m[i], and panics if the specification's arrays do not
// define it, so that specPredict reads only samples that the
// specification sets.
func at(m map[int]int, i int) int {
	v, ok := m[i]
	if !ok {
		panic(fmt.Sprintf("read of undefined index %d", i))
	}
	return v
}

// specEdgeStrength transcribes the intra edge filter strength selection
// process of Section 7.11.2.9.
func specEdgeStrength(w, h, filterType, delta int) int {
	d := abs(delta)
	blkWh := w + h
	strength := 0
	if filterType == 0 {
		if blkWh <= 8 {
			if d >= 56 {
				strength = 1
			}
		} else if blkWh <= 12 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 16 {
			if d >= 40 {
				strength = 1
			}
		} else if blkWh <= 24 {
			if d >= 8 {
				strength = 1
			}
			if d >= 16 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else if blkWh <= 32 {
			strength = 1
			if d >= 4 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		} else {
			strength = 3
		}
	} else {
		if blkWh <= 8 {
			if d >= 40 {
				strength = 1
			}
			if d >= 64 {
				strength = 2
			}
		} else if blkWh <= 16 {
			if d >= 20 {
				strength = 1
			}
			if d >= 48 {
				strength = 2
			}
		} else if blkWh <= 24 {
			if d >= 4 {
				strength = 3
			}
		} else {
			strength = 3
		}
	}
	return strength
}

// specUpsample transcribes the intra edge upsample selection process of
// Section 7.11.2.10.
func specUpsample(w, h, filterType, delta int) int {
	d := abs(delta)
	blkWh := w + h
	switch {
	case d <= 0 || d >= 40:
		return 0
	case filterType == 0:
		return b2i(blkWh <= 16)
	}
	return b2i(blkWh <= 8)
}

// specEdgeFilter transcribes the intra edge filter process of Section
// 7.11.2.12 for buf, AboveRow or LeftCol.
func specEdgeFilter(buf map[int]int, sz, strength int) {
	if strength == 0 {
		return
	}
	edge := make([]int, sz)
	for i := 0; i < sz; i++ {
		edge[i] = at(buf, i-1)
	}
	for i := 1; i < sz; i++ {
		s := 0
		for j := 0; j < 5; j++ {
			k := min(max(i-2+j, 0), sz-1)
			s += int(intraEdgeKernel[strength-1][j]) * edge[k]
		}
		buf[i-1] = (s + 8) >> 4
	}
}

// specUpsampleEdge transcribes the intra edge upsample process of
// Section 7.11.2.11 for buf, AboveRow or LeftCol.
func specUpsampleEdge(buf map[int]int, numPx int, clip1 func(int) int) {
	dup := make([]int, numPx+3)
	dup[0] = at(buf, -1)
	for i := -1; i < numPx; i++ {
		dup[i+2] = at(buf, i)
	}
	dup[numPx+2] = at(buf, numPx-1)
	buf[-2] = dup[0]
	for i := 0; i < numPx; i++ {
		s := -dup[i] + (9 * dup[i+1]) + (9 * dup[i+2]) - dup[i+3]
		s = clip1(r2(s, 4))
		buf[2*i-1] = s
		buf[2*i] = dup[i+2]
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// TestPredictIntra checks predictIntra against specPredict for every
// mode and angle delta, every square and rectangular transform size,
// every combination of available edges, edges cut short by maxX and
// maxY, and 8-bit and 10-bit samples: each directional mode without
// and with the intra edge filter, of either filter type, and DC_PRED
// also with filter intra, in each of its modes, at every transform size
// up to 32 × 32.
func TestPredictIntra(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	const size = 160
	for _, bd := range []int{8, 10} {
		cur := make([][]int, size)
		p := plane{pix: make([]uint16, size*size), stride: size}
		for y := range cur {
			cur[y] = make([]int, size)
			for x := range cur[y] {
				cur[y][x] = r.IntN(1 << bd)
				p.pix[y*size+x] = uint16(cur[y][x])
			}
		}
		for tx := range txSizes {
			for m := dcPred; m <= paethPred; m++ {
				deltas := []int{0}
				// Each variant sets the tools that q is predicted with.
				variants := []func(*intraParams){func(*intraParams) {}}
				if isDirectional(m) {
					deltas = []int{-3, -2, -1, 0, 1, 2, 3}
					for ft := range 2 {
						variants = append(variants, func(q *intraParams) { q.edgeFilter, q.filterType = true, ft })
					}
				}
				if m == dcPred && txWidth[tx] <= 32 && txHeight[tx] <= 32 {
					for fm := range filterIntraMode(intraFilterModes) {
						variants = append(variants, func(q *intraParams) { q.filterIntra, q.filterMode = true, fm })
					}
				}
				for _, d := range deltas {
					for _, variant := range variants {
						for avail := range 16 {
							q := intraParams{
								x: 4 * (1 + r.IntN(8)), y: 4 * (1 + r.IntN(8)),
								haveLeft: avail&1 != 0, haveAbove: avail&2 != 0, haveAboveRight: avail&4 != 0, haveBelowLeft: avail&8 != 0,
								mode: m, angleDelta: d, log2W: int(txWidthLog2[tx]), log2H: int(txHeightLog2[tx]),
								maxX: size - 1, maxY: size - 1, bitDepth: bd,
							}
							variant(&q)
							if r.IntN(2) == 0 {
								// An edge that the frame ends inside.
								q.maxX = q.x + r.IntN(2<<q.log2W)
								q.maxY = q.y + r.IntN(2<<q.log2H)
							}
							want := specPredict(cur, &q)
							pp := plane{pix: slices.Clone(p.pix), stride: size}
							predictIntra(&pp, &q)
							for i, row := range want {
								for j, v := range row {
									if got := int(pp.pix[(q.y+i)*size+q.x+j]); got != v {
										t.Fatalf("%d-bit, %dx%d, mode %d, delta %d, %+v: pred[%d][%d] = %d, want %d",
											bd, txWidth[tx], txHeight[tx], m, d, q, i, j, got, v)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

// specCFL is a literal transcription of the predict chroma from luma
// process of Section 7.11.5, for the chroma plane cur, whose DC
// prediction it holds, and the luma plane luma.
func specCFL(cur, luma [][]int, startX, startY int, txSz txSize, subX, subY, maxLumaW, maxLumaH, alpha, bd int) {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	L := make([][]int, h)
	lumaAvg := 0
	for i := 0; i < h; i++ {
		L[i] = make([]int, w)
		lumaY := (startY + i) << subY
		lumaY = min(lumaY, maxLumaH-(1<<subY))
		for j := 0; j < w; j++ {
			lumaX := (startX + j) << subX
			lumaX = min(lumaX, maxLumaW-(1<<subX))
			t := 0
			for dy := 0; dy <= subY; dy += 1 {
				for dx := 0; dx <= subX; dx += 1 {
					t += luma[lumaY+dy][lumaX+dx]
				}
			}
			v := t << (3 - subX - subY)
			L[i][j] = v
			lumaAvg += v
		}
	}
	lumaAvg = r2(lumaAvg, int(txWidthLog2[txSz])+int(txHeightLog2[txSz]))
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			dc := cur[startY+i][startX+j]
			scaledLuma := r2s(alpha*(L[i][j]-lumaAvg), 6)
			cur[startY+i][startX+j] = min(max(dc+scaledLuma, 0), 1<<bd-1)
		}
	}
}

// TestPredictCFL checks predictCFL against specCFL for every transform
// size that chroma from luma can predict, each subsampling, the extremes
// of alpha, luma cut short by MaxLumaW and MaxLumaH, and 8-bit and 12-bit
// samples.
func TestPredictCFL(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	const size = 96
	for _, bd := range []int{8, 12} {
		newPlane := func() ([][]int, *plane) {
			s := make([][]int, size)
			p := &plane{pix: make([]uint16, size*size), stride: size}
			for y := range s {
				s[y] = make([]int, size)
				for x := range s[y] {
					s[y][x] = r.IntN(1 << bd)
					p.pix[y*size+x] = uint16(s[y][x])
				}
			}
			return s, p
		}
		for tx := range txSizes {
			if txWidth[tx] > 32 || txHeight[tx] > 32 {
				continue
			}
			for _, sub := range [][2]int{{0, 0}, {1, 0}, {1, 1}} {
				subX, subY := sub[0], sub[1]
				for _, alpha := range []int{-16, -5, -1, 1, 7, 16} {
					luma, lp := newPlane()
					want, cp := newPlane()
					startX, startY := 4*r.IntN(3), 4*r.IntN(3)
					// The luma of the block may end 4 samples short of the
					// chroma, when it is longer than that.
					maxLumaW, maxLumaH := (startX+int(txWidth[tx]))<<subX, (startY+int(txHeight[tx]))<<subY
					if int(txWidth[tx])<<subX > 4 {
						maxLumaW -= 4 * r.IntN(2)
					}
					if int(txHeight[tx])<<subY > 4 {
						maxLumaH -= 4 * r.IntN(2)
					}
					specCFL(want, luma, startX, startY, tx, subX, subY, maxLumaW, maxLumaH, alpha, bd)
					predictCFL(cp, lp, startX, startY, tx, subX, subY, maxLumaW, maxLumaH, alpha, bd)
					for y := range size {
						for x := range size {
							if got := int(cp.pix[y*size+x]); got != want[y][x] {
								t.Fatalf("%d-bit, %dx%d, subsampling %d,%d, alpha %d: sample %d,%d = %d, want %d",
									bd, txWidth[tx], txHeight[tx], subX, subY, alpha, x, y, got, want[y][x])
							}
						}
					}
				}
			}
		}
	}
}

// TestPredictIntraValues checks predictIntra against values worked out
// by hand from Section 7.11.2 for a 4 × 4 block at (4, 4) whose row
// above holds 10, 20, ..., 80, whose column to the left holds 11, 21,
// ..., 81, and whose top left neighbour holds 5.
func TestPredictIntraValues(t *testing.T) {
	newPlane := func() *plane {
		p := &plane{pix: make([]uint16, 16*16), stride: 16}
		p.pix[3*16+3] = 5
		for i := range 8 {
			p.pix[3*16+4+i] = uint16(10 * (i + 1))
			p.pix[(4+i)*16+3] = uint16(10*(i+1) + 1)
		}
		return p
	}
	block := func(p *plane) [4][4]int {
		var b [4][4]int
		for i := range 4 {
			for j := range 4 {
				b[i][j] = int(p.pix[(4+i)*16+4+j])
			}
		}
		return b
	}
	all := func(v int) [4][4]int {
		var b [4][4]int
		for i := range 4 {
			for j := range 4 {
				b[i][j] = v
			}
		}
		return b
	}
	for _, tc := range []struct {
		name                string
		left, above, aboveR bool
		mode                predMode
		delta               int
		want                [4][4]int
	}{
		// (11 + 21 + 31 + 41 + 10 + 20 + 30 + 40 + 4) / 8.
		{name: "DC", left: true, above: true, mode: dcPred, want: all(26)},
		// (11 + 21 + 31 + 41 + 2) >> 2 and (10 + 20 + 30 + 40 + 2) >> 2.
		{name: "DC left", left: true, mode: dcPred, want: all(26)},
		{name: "DC above", above: true, mode: dcPred, want: all(25)},
		{name: "DC none", mode: dcPred, want: all(128)},
		// Without the row above, AboveRow is the sample to the left, 11.
		{name: "V without above", left: true, mode: vPred, want: all(11)},
		// Without either edge, LeftCol is 1 << (BitDepth - 1) plus 1.
		{name: "H none", mode: hPred, want: all(129)},
		{name: "V", left: true, above: true, mode: vPred, want: [4][4]int{{10, 20, 30, 40}, {10, 20, 30, 40}, {10, 20, 30, 40}, {10, 20, 30, 40}}},
		{name: "H", left: true, above: true, mode: hPred, want: [4][4]int{{11, 11, 11, 11}, {21, 21, 21, 21}, {31, 31, 31, 31}, {41, 41, 41, 41}}},
		// pAngle 45: dx is 64, so each sample is AboveRow[i + j + 1],
		// up to AboveRow[7]; with the samples above to the right, those
		// are 50 to 80.
		{name: "D45", left: true, above: true, aboveR: true, mode: d45Pred, want: [4][4]int{{20, 30, 40, 50}, {30, 40, 50, 60}, {40, 50, 60, 70}, {50, 60, 70, 80}}},
		// Without them, AboveRow stops at the last sample above, 40.
		{name: "D45 without above right", left: true, above: true, mode: d45Pred, want: [4][4]int{{20, 30, 40, 40}, {30, 40, 40, 40}, {40, 40, 40, 40}, {40, 40, 40, 40}}},
		// pAngle 135: dx and dy are 64, so a sample on or above the
		// diagonal is AboveRow[j - i - 1], with AboveRow[-1] the top
		// left 5, and one below it LeftCol[i - j - 1].
		{name: "D135", left: true, above: true, mode: d135Pred, want: [4][4]int{{5, 10, 20, 30}, {11, 5, 10, 20}, {21, 11, 5, 10}, {31, 21, 11, 5}}},
		// Paeth: base = AboveRow[j] + LeftCol[i] − 5, so pLeft is
		// |AboveRow[j] − 5| = 10j + 5, pTop |LeftCol[i] − 5| = 10i + 6,
		// and pTopLeft larger than both: the sample to the left is taken
		// on and below the diagonal, and the one above beyond it.
		{name: "Paeth", left: true, above: true, mode: paethPred, want: [4][4]int{{11, 20, 30, 40}, {21, 21, 30, 40}, {31, 31, 31, 40}, {41, 41, 41, 41}}},
		// SMOOTH_V: Round2(w[i] × AboveRow[j] + (256 − w[i]) × LeftCol[3], 8)
		// with weights 255, 149, 85, 64 and LeftCol[3] = 41.
		{name: "SMOOTH_V", left: true, above: true, mode: smoothVPred, want: [4][4]int{
			{10, 20, 30, 40},
			{(149*10 + 107*41 + 128) >> 8, (149*20 + 107*41 + 128) >> 8, (149*30 + 107*41 + 128) >> 8, (149*40 + 107*41 + 128) >> 8},
			{(85*10 + 171*41 + 128) >> 8, (85*20 + 171*41 + 128) >> 8, (85*30 + 171*41 + 128) >> 8, (85*40 + 171*41 + 128) >> 8},
			{(64*10 + 192*41 + 128) >> 8, (64*20 + 192*41 + 128) >> 8, (64*30 + 192*41 + 128) >> 8, (64*40 + 192*41 + 128) >> 8},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newPlane()
			predictIntra(p, &intraParams{
				x: 4, y: 4, haveLeft: tc.left, haveAbove: tc.above, haveAboveRight: tc.aboveR,
				mode: tc.mode, angleDelta: tc.delta, log2W: 2, log2H: 2, maxX: 15, maxY: 15, bitDepth: 8,
			})
			if got := block(p); got != tc.want {
				t.Errorf("prediction %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTables checks the tables copied from the specification against
// each other and against what the processes that read them need.
func TestTables(t *testing.T) {
	for b := range blockSizes {
		if numW4[b] != 1<<miWidthLog2[b] || numH4[b] != 1<<miHeightLog2[b] {
			t.Errorf("block size %d: %d × %d units, log2 %d × %d", b, numW4[b], numH4[b], miWidthLog2[b], miHeightLog2[b])
		}
		tx := maxTxSizeRect[b]
		if int(txWidth[tx]) != min(blockWidth(b), 64) || int(txHeight[tx]) != min(blockHeight(b), 64) {
			t.Errorf("block size %d: largest transform %d × %d", b, txWidth[tx], txHeight[tx])
		}
		for sx := range 2 {
			for sy := range 2 {
				s := subsampledSize[b][sx][sy]
				if s == blockInvalid {
					continue
				}
				if blockWidth(s) != max(blockWidth(b)>>sx, 4) || blockHeight(s) != max(blockHeight(b)>>sy, 4) {
					t.Errorf("block size %d subsampled %d, %d: %d × %d", b, sx, sy, blockWidth(s), blockHeight(s))
				}
			}
		}
	}
	for b := block8x8; b <= block128x128; b += 3 {
		w, h := blockWidth(b), blockHeight(b)
		for p, want := range map[partition][2]int{
			partitionNone: {w, h}, partitionHorz: {w, h / 2}, partitionVert: {w / 2, h}, partitionSplit: {w / 2, h / 2},
			partitionHorzA: {w, h / 2}, partitionHorzB: {w, h / 2}, partitionVertA: {w / 2, h}, partitionVertB: {w / 2, h},
			partitionHorz4: {w, h / 4}, partitionVert4: {w / 4, h},
		} {
			s := partitionSubsize[p][b]
			if (p == partitionHorz4 || p == partitionVert4) && (b == block8x8 || b == block128x128) {
				if s != blockInvalid {
					t.Errorf("partition %d of block size %d: %d, want BLOCK_INVALID", p, b, s)
				}
				continue
			}
			if s == blockInvalid || blockWidth(s) != want[0] || blockHeight(s) != want[1] {
				t.Errorf("partition %d of block size %d: %d", p, b, s)
			}
		}
	}
	for tx := range txSizes {
		if txWidth[tx] != 1<<txWidthLog2[tx] || txHeight[tx] != 1<<txHeightLog2[tx] {
			t.Errorf("transform size %d: %d × %d, log2 %d × %d", tx, txWidth[tx], txHeight[tx], txWidthLog2[tx], txHeightLog2[tx])
		}
	}
	for log2, w := range smWeights {
		if w != nil && len(w) != 1<<log2 {
			t.Errorf("smWeights[%d] has %d weights", log2, len(w))
		}
	}
	// Every angle that a directional mode and delta give has a
	// derivative where the process reads one.
	for m := vPred; m <= d67Pred; m++ {
		for d := -maxAngleDelta; d <= maxAngleDelta; d++ {
			a := int(modeToAngle[m]) + d*angleStep
			var idx []int
			switch {
			case a < 90:
				idx = []int{a}
			case a > 90 && a < 180:
				idx = []int{180 - a, a - 90}
			case a > 180:
				idx = []int{270 - a}
			}
			for _, i := range idx {
				if drIntraDerivative[i] == 0 {
					t.Errorf("mode %d, delta %d: Dr_Intra_Derivative[%d] is 0", m, d, i)
				}
			}
		}
	}
}

// TestDefaultCDFs checks that every default CDF increases to 32768 and
// has a zero count after it, as Section 8.2.6 requires.
func TestDefaultCDFs(t *testing.T) {
	c := defaultCDFs
	var all [][]uint16
	for i := range c.intraFrameYMode {
		for j := range c.intraFrameYMode[i] {
			all = append(all, c.intraFrameYMode[i][j][:])
		}
	}
	for i := range intraModes {
		all = append(all, c.uvModeCflNotAllowed[i][:], c.uvModeCflAllowed[i][:])
	}
	for i := range c.angleDelta {
		all = append(all, c.angleDelta[i][:])
	}
	for i := range 4 {
		all = append(all, c.partitionW8[i][:], c.partitionW16[i][:], c.partitionW32[i][:], c.partitionW64[i][:], c.partitionW128[i][:])
	}
	for i := range c.skip {
		all = append(all, c.skip[i][:])
	}
	for k, cdf := range all {
		n := len(cdf) - 1
		if cdf[n-1] != 1<<15 || cdf[n] != 0 || !slices.IsSorted(cdf[:n]) {
			t.Errorf("CDF %d: %v", k, cdf)
		}
	}
	for i := range c.filterIntra {
		all = append(all, c.filterIntra[i][:])
	}
	all = append(all, c.filterIntraMode[:], c.cflSign[:])
	for i := range c.cflAlpha {
		all = append(all, c.cflAlpha[i][:])
	}
	if got := fmt.Sprint(len(all)); got != "112" {
		t.Errorf("%s CDFs, want 112", got)
	}
}
