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

import "slices"

// cdefSize4 is Num_4x4_Blocks_Wide[ BLOCK_64X64 ], the size in mode info
// units of the blocks that cdef_idx is coded for.
const cdefSize4 = 16

// cdefUVDir is Cdef_Uv_Dir of Section 7.15.1, the direction of the
// chroma of a block, by subsampling_x, subsampling_y and the direction
// of its luma.
var cdefUVDir = [2][2][8]int{
	{{0, 1, 2, 3, 4, 5, 6, 7}, {1, 2, 2, 2, 3, 4, 6, 0}},
	{{7, 0, 2, 4, 5, 6, 6, 6}, {0, 1, 2, 3, 4, 5, 6, 7}},
}

// cdefDivTable is Div_Table of Section 7.15.2.
var cdefDivTable = [9]int{0, 840, 420, 280, 210, 168, 140, 120, 105}

// cdefPriTaps and cdefSecTaps are Cdef_Pri_Taps and Cdef_Sec_Taps of
// Section 7.15.3.
var (
	cdefPriTaps = [2][2]int{{4, 2}, {3, 3}}
	cdefSecTaps = [2][2]int{{2, 1}, {2, 1}}
)

// cdefDirections is Cdef_Directions of Section 7.15.3: the offsets, in
// rows and then columns, of the first and second taps of each direction.
var cdefDirections = [8][2][2]int{
	{{-1, 1}, {-2, 2}},
	{{0, 1}, {-1, 2}},
	{{0, 1}, {0, 2}},
	{{0, 1}, {1, 2}},
	{{1, 1}, {2, 2}},
	{{1, 0}, {2, 1}},
	{{1, 0}, {2, 0}},
	{{1, 0}, {2, -1}},
}

// readsCDEF reports whether read_cdef() (Section 5.11.56) can read
// cdef_idx in the frame hdr of seq, so that the tile syntax keeps
// cdef_idx for it: in a frame that is not coded lossless and does not
// allow intra block copy, of a sequence with enable_cdef. In any other
// frame every cdef_idx stays -1, and the CDEF process leaves the frame
// as it is.
func readsCDEF(seq *SequenceHeader, hdr *FrameHeader) bool {
	return seq.EnableCDEF && !hdr.CodedLossless && !hdr.AllowIntraBC
}

// cdefIndex returns the index in frameState.cdefIdx of the 64 × 64 block
// of luma samples that holds mode info position r, c.
func (f *frameState) cdefIndex(r, c int) int {
	return r/cdefSize4*f.cdefCols + c/cdefSize4
}

// clearCDEF is clear_cdef() of Section 5.11.55, for the superblock at
// r, c, which sets cdef_idx to -1 over each 64 × 64 block of it that
// lies in the frame.
func (t *tileCoder) clearCDEF(r, c int) {
	f := t.f
	if f.cdefIdx == nil {
		return
	}
	for i := r; i < min(r+f.sbSize4, f.miRows); i += cdefSize4 {
		for j := c; j < min(c+f.sbSize4, f.miCols); j += cdefSize4 {
			f.cdefIdx[f.cdefIndex(i, j)] = -1
		}
	}
}

// readCDEF codes read_cdef(), Section 5.11.56: in a block that is not
// skipped, the first of the 64 × 64 block of luma samples that holds it,
// it codes cdef_idx as an L(cdef_bits) literal, and sets it over every
// 64 × 64 block that the current block covers, as a block of 128 samples
// covers several. When writing, the literal is b.cdefIdx, which must be
// less than 1 << cdef_bits; it is set to the cdef_idx in force either
// way. rdChooser, whose search would have to restore cdef_idx, never
// enables CDEF.
func (t *tileCoder) readCDEF() {
	f, b := t.f, &t.b
	if f.cdefIdx == nil || b.skip {
		return
	}
	r, c := b.miRow&^(cdefSize4-1), b.miCol&^(cdefSize4-1)
	if idx := f.cdefIdx[f.cdefIndex(r, c)]; idx != -1 {
		b.cdefIdx = int(idx)
		return
	}
	bits := f.hdr.CDEF.Bits
	if t.enc != nil && (b.cdefIdx < 0 || b.cdefIdx >= 1<<bits) {
		panic("av1: encoder chose a cdef_idx the syntax cannot code")
	}
	b.cdefIdx = t.literal(bits, b.cdefIdx)
	for i := r; i < min(r+int(numH4[b.miSize]), f.miRows); i += cdefSize4 {
		for j := c; j < min(c+int(numW4[b.miSize]), f.miCols); j += cdefSize4 {
			f.cdefIdx[f.cdefIndex(i, j)] = int8(b.cdefIdx)
		}
	}
	if t.uses != nil {
		t.uses.cdef++
	}
}

// cdefFilters reports whether a cdef_idx of the CDEF parameters c can
// select a strength that is not 0. With every strength 0, the CDEF
// filter process of Section 7.15.3 adds nothing to any sample, which it
// clips to the range of the sample and its taps, so that the CDEF
// process leaves the frame as it is.
func (c *CDEFParams) cdefFilters() bool {
	for i := range 1 << c.Bits {
		if c.YPriStrength[i]|c.YSecStrength[i]|c.UVPriStrength[i]|c.UVSecStrength[i] != 0 {
			return true
		}
	}
	return false
}

// cdef is the CDEF process of Section 7.15: it filters each 8 × 8 block
// of luma samples, and the chroma samples at the same place, with the
// CDEF block process, reading the samples of CurrFrame and writing those
// of CdefFrame, which then takes the place of CurrFrame. CdefFrame
// starts as a copy of CurrFrame, as the block process copies each block
// before it filters it, so that a block it does not filter keeps its
// samples. It reports whether it filtered the frame: where it returns
// false, CdefFrame would equal CurrFrame, which it leaves as it is.
func (f *frameState) cdef() bool {
	if f.cdefIdx == nil || !f.hdr.CDEF.cdefFilters() {
		return false
	}
	var out [3]plane
	for p := range f.numPlanes {
		out[p] = plane{pix: slices.Clone(f.cur[p].pix), stride: f.cur[p].stride}
	}
	for r := 0; r < f.miRows; r += 2 {
		for c := 0; c < f.miCols; c += 2 {
			if idx := f.cdefIdx[f.cdefIndex(r, c)]; idx != -1 {
				f.cdefBlock(&out, r, c, int(idx))
			}
		}
	}
	f.cur = out
	return true
}

// cdefBlock is the CDEF block process of Section 7.15.1, after the copy,
// for the 8 × 8 block of luma samples at mode info position r, c, whose
// cdef_idx is idx, writing the filtered samples to out. The direction
// process of Section 7.15.2 is left out where no primary strength reads
// it, since its outputs change nothing else.
func (f *frameState) cdefBlock(out *[3]plane, r, c, idx int) {
	cols := f.miCols
	if f.skips[r*cols+c] && f.skips[(r+1)*cols+c] && f.skips[r*cols+c+1] && f.skips[(r+1)*cols+c+1] {
		return
	}
	h := &f.hdr.CDEF
	coeffShift := f.bitDepth - 8
	priStr := int(h.YPriStrength[idx]) << coeffShift
	secStr := int(h.YSecStrength[idx]) << coeffShift
	uvPriStr := int(h.UVPriStrength[idx]) << coeffShift
	var yDir, v int
	if priStr != 0 || uvPriStr != 0 {
		yDir, v = f.cdefDirection(r, c)
	}
	if priStr != 0 || secStr != 0 {
		dir := 0
		if priStr != 0 {
			dir = yDir
		}
		f.cdefFilter(&out[0], 0, r, c, cdefLumaStrength(priStr, v), secStr, h.Damping+coeffShift, dir)
	}
	if f.numPlanes == 1 {
		return
	}
	secStr = int(h.UVSecStrength[idx]) << coeffShift
	if uvPriStr == 0 && secStr == 0 {
		return
	}
	dir := 0
	if uvPriStr != 0 {
		dir = cdefUVDir[f.subX][f.subY][yDir]
	}
	damping := h.Damping + coeffShift - 1
	f.cdefFilter(&out[1], 1, r, c, uvPriStr, secStr, damping, dir)
	f.cdefFilter(&out[2], 2, r, c, uvPriStr, secStr, damping, dir)
}

// cdefLumaStrength returns the primary strength with which the CDEF
// block process of Section 7.15.1 filters luma, for the strength priStr
// that cdef_idx selects, shifted by coeffShift, in a block whose var is
// v: priStr scaled by 4 + varStr over 16, where varStr grows with the
// logarithm of v, or 0 if v is 0.
func cdefLumaStrength(priStr, v int) int {
	if v == 0 {
		return 0
	}
	varStr := 0
	if v>>6 != 0 {
		varStr = min(floorLog2(uint32(v>>6)), 12)
	}
	return (priStr*(4+varStr) + 8) >> 4
}

// cdefDirection is the CDEF direction process of Section 7.15.2 for the
// 8 × 8 block of luma samples at mode info position r, c: it returns
// yDir and var. Each sample is reduced to 8 bits and centred on 0, so
// that a partial sum is at most 8 × 128 in magnitude and every cost at
// most 8 × 1024² × 105, which fits in 32 bits.
func (f *frameState) cdefDirection(r, c int) (yDir, v int) {
	var cost [8]int
	var partial [8][15]int
	pl := &f.cur[0]
	shift := f.bitDepth - 8
	pos := r*4*pl.stride + c*4
	for i := range 8 {
		row := pl.pix[pos+i*pl.stride:][:8]
		for j, s := range row {
			x := int(s)>>shift - 128
			partial[0][i+j] += x
			partial[1][i+j/2] += x
			partial[2][i] += x
			partial[3][3+i-j/2] += x
			partial[4][7+i-j] += x
			partial[5][3-i/2+j] += x
			partial[6][j] += x
			partial[7][i/2+j] += x
		}
	}
	for i := range 8 {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= cdefDivTable[8]
	cost[6] *= cdefDivTable[8]
	for i := range 7 {
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * cdefDivTable[i+1]
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * cdefDivTable[i+1]
	}
	cost[0] += partial[0][7] * partial[0][7] * cdefDivTable[8]
	cost[4] += partial[4][7] * partial[4][7] * cdefDivTable[8]
	for i := 1; i < 8; i += 2 {
		for j := range 4 + 1 {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= cdefDivTable[8]
		for j := range 4 - 1 {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * cdefDivTable[2*j+2]
		}
	}
	bestCost := 0
	for i, c := range cost {
		if c > bestCost {
			bestCost, yDir = c, i
		}
	}
	return yDir, (bestCost - cost[(yDir+4)&7]) >> 10
}

// cdefTap is a tap of the CDEF filter process: the strength and the
// damping adjustment of constrain(), and the weight of the tap.
type cdefTap struct{ threshold, dampingAdj, weight int }

// newCDEFTap returns the tap of weight weight for constrain() with
// threshold and damping.
func newCDEFTap(threshold, damping, weight int) cdefTap {
	t := cdefTap{threshold: threshold, weight: weight}
	if threshold != 0 {
		t.dampingAdj = max(0, damping-floorLog2(uint32(threshold)))
	}
	return t
}

// constrain is constrain() of Section 7.15.3, multiplied by the weight
// of the tap.
func (t *cdefTap) constrain(diff int) int {
	if t.threshold == 0 {
		return 0
	}
	a := absInt(diff)
	v := min(max(t.threshold-a>>t.dampingAdj, 0), a) * t.weight
	if diff < 0 {
		return -v
	}
	return v
}

// cdefFilter is the CDEF filter process of Section 7.15.3 for plane of
// the 8 × 8 block of luma samples at mode info position r, c, writing to
// out. cdef_get_at() finds a sample available where
// is_inside_filter_region() places it inside the frame of MiRows × MiCols
// mode info units, so that a tap may read the samples past FrameWidth
// and FrameHeight that the blocks of the frame decode, and never one
// outside CurrFrame.
func (f *frameState) cdefFilter(out *plane, plane, r, c, priStr, secStr, damping, dir int) {
	subX, subY := f.planeSubsampling(plane)
	x0, y0 := c*4>>subX, r*4>>subY
	w, h := 8>>subX, 8>>subY
	maxX, maxY := f.miCols*4>>subX, f.miRows*4>>subY
	pl := &f.cur[plane]
	taps := (priStr >> (f.bitDepth - 8)) & 1
	var pri, sec [2]cdefTap
	for k := range 2 {
		pri[k] = newCDEFTap(priStr, damping, cdefPriTaps[taps][k])
		sec[k] = newCDEFTap(secStr, damping, cdefSecTaps[taps][k])
	}
	dirs := [3]int{dir, (dir - 2) & 7, (dir + 2) & 7}
	for i := range h {
		for j := range w {
			y, x := y0+i, x0+j
			s := int(pl.pix[y*pl.stride+x])
			sum, lo, hi := 0, s, s
			for k := range 2 {
				for sign := -1; sign <= 1; sign += 2 {
					for n, d := range dirs {
						ty := y + sign*cdefDirections[d][k][0]
						tx := x + sign*cdefDirections[d][k][1]
						if ty < 0 || ty >= maxY || tx < 0 || tx >= maxX {
							continue // CdefAvailable is 0.
						}
						p := int(pl.pix[ty*pl.stride+tx])
						if n == 0 {
							sum += pri[k].constrain(p - s)
						} else {
							sum += sec[k].constrain(p - s)
						}
						lo, hi = min(lo, p), max(hi, p)
					}
				}
			}
			if sum < 0 {
				sum--
			}
			out.pix[y*out.stride+x] = uint16(min(max(s+(8+sum)>>4, lo), hi))
		}
	}
}
