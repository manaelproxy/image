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

// TestLowerMVPrecision checks the lower precision process of Section
// 7.10.2.10: with force_integer_mv it rounds to whole samples, halves
// towards zero, without allow_high_precision_mv to quarter samples,
// towards zero, and with it it changes nothing.
func TestLowerMVPrecision(t *testing.T) {
	for _, tc := range []struct {
		name          string
		integer, high bool
		cases         [][2]int32
	}{
		{"force_integer_mv", true, false, [][2]int32{
			{0, 0}, {8, 8}, {-8, -8}, {4, 0}, {5, 8}, {3, 0}, {-4, 0}, {-5, -8}, {12, 8}, {-13, -16}, {11, 8},
		}},
		{"quarter samples", false, false, [][2]int32{{0, 0}, {1, 0}, {-1, 0}, {2, 2}, {3, 2}, {-3, -2}, {-6, -6}, {7, 6}}},
		{"allow_high_precision_mv", false, true, [][2]int32{{0, 0}, {1, 1}, {-1, -1}, {3, 3}, {-7, -7}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &tileCoder{f: &frameState{hdr: &FrameHeader{ForceIntegerMV: tc.integer, AllowHighPrecisionMV: tc.high}}}
			for _, v := range tc.cases {
				in, want := v[0], v[1]
				if got := c.lowerMVPrecision(motionVector{in, -in}); got != (motionVector{want, -want}) {
					t.Errorf("%d: %v, want %d", in, got, want)
				}
			}
		})
	}
}

// TestMVComponent writes every difference that read_mv_component() can
// code at each precision, those of 1/8, 1/4 and whole samples, with the
// tile syntax, and checks that reading them gives them back.
func TestMVComponent(t *testing.T) {
	for _, tc := range []struct {
		name          string
		integer, high bool
		unit          int32
	}{
		{"force_integer_mv", true, false, 8},
		{"quarter samples", false, false, 2},
		{"allow_high_precision_mv", false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hdr := &FrameHeader{ForceIntegerMV: tc.integer, AllowHighPrecisionMV: tc.high}
			var values []int32
			for v := tc.unit; v <= 1<<14; v += tc.unit {
				values = append(values, v, -v)
			}
			w := &tileCoder{f: &frameState{hdr: hdr}, cdf: newDefaultCDFs(0), enc: &symbolEncoder{}}
			w.enc.init(false)
			for i, v := range values {
				w.mvComponent(&w.cdf.mv[0], i&1, v)
			}
			data := w.enc.finish()
			var dec symbolDecoder
			dec.init(data, false)
			r := &tileCoder{f: &frameState{hdr: hdr}, cdf: newDefaultCDFs(0), dec: &dec}
			for i, v := range values {
				if got := r.mvComponent(&r.cdf.mv[0], i&1, 0); got != v {
					t.Fatalf("difference %d read as %d", v, got)
				}
			}
			if err := dec.exit(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestSetupGlobalMV checks the setup global MV process of Section
// 7.10.2.1: none for INTRA_FRAME or IDENTITY, the translation of
// TRANSLATION, its row from gm_params[ ref ][ 0 ] as the process takes
// it, and for ROTZOOM the motion of the centre of the block, rounded to
// the precision of the frame.
func TestSetupGlobalMV(t *testing.T) {
	one := int32(1 << warpedModelPrecBits)
	for _, tc := range []struct {
		name  string
		ref   int8
		typ   GlobalMotionType
		gm    [6]int32
		high  bool
		block block
		want  motionVector
	}{
		{"intra", intraFrame, Translation, [6]int32{8 << 13, 8 << 13, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{}},
		{"identity", lastFrame, Identity, [6]int32{0, 0, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{}},
		{"translation", lastFrame, Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{3, -5}},
		{"translation in quarter samples", lastFrame, Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}, false, block{miSize: block8x8}, motionVector{2, -4}},
		// The centre of a 16 × 16 block at 32, 64 is 39, 71: xc is
		// 2000 * 39 + 1000 * 71 + 3072 = 152072 and yc is
		// -1000 * 39 + 2000 * 71 - 7168 = 95832, in units of 1 << 16,
		// which round to 19 and 12 eighths of a sample, or 9 and 6
		// quarters.
		{"rotation and zoom", lastFrame, RotZoom, [6]int32{3 << 10, -7 << 10, one + 2000, 1000, -1000, one + 2000}, true,
			block{miRow: 16, miCol: 8, miSize: block16x16}, motionVector{12, 19}},
		{"rotation and zoom in quarter samples", lastFrame, RotZoom, [6]int32{3 << 10, -7 << 10, one + 2000, 1000, -1000, one + 2000}, false,
			block{miRow: 16, miCol: 8, miSize: block16x16}, motionVector{12, 18}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hdr := &FrameHeader{AllowHighPrecisionMV: tc.high}
			hdr.GmType[lastFrame], hdr.GmParams[lastFrame] = tc.typ, tc.gm
			c := &tileCoder{f: &frameState{hdr: hdr}, b: tc.block}
			c.b.refFrame = [2]int8{tc.ref, noneFrame}
			if got := c.setupGlobalMV(0); got != tc.want {
				t.Errorf("%v, want %v", got, tc.want)
			}
		})
	}
}

// TestFindWarpSamples checks the find warp samples process of Section
// 7.10.4 against its literal transcription in refFindWarpSamples, for
// blocks of 8 × 8 luma samples or more among blocks of random partitions,
// some not yet written, that predict from one reference frame or two, or
// are intra or inter-intra, with motion vectors near or far from that
// of the block, in frames and tiles that end at the block or past it.
// Every number of samples must be reached, and the case where only a
// sample whose motion vector is too far is found.
func TestFindWarpSamples(t *testing.T) {
	r := rand.New(rand.NewPCG(13, 14))
	sizeOf := func(w4, h4 int) blockSize {
		for s := range blockSizes {
			if int(numW4[s]) == w4 && int(numH4[s]) == h4 {
				return s
			}
		}
		panic("no block size")
	}
	var counts [leastSquaresSamplesMax + 1]int
	farOnly := 0
	for i := range 3000 {
		miCols, miRows := 2*(4+r.IntN(29)), 2*(4+r.IntN(29))
		fr := &refWarpFrame{miRows: miRows, miCols: miCols, miRowEnd: miRows, miColEnd: miCols}
		fr.miSizes = make([][]blockSize, miRows)
		fr.refFrames = make([][][2]int8, miRows)
		fr.written = make([][]bool, miRows)
		fr.mvs = make([][][2]motionVector, miRows)
		for row := range miRows {
			fr.miSizes[row] = make([]blockSize, miCols)
			fr.refFrames[row] = make([][2]int8, miCols)
			fr.written[row] = make([]bool, miCols)
			fr.mvs[row] = make([][2]motionVector, miCols)
		}
		base := motionVector{int32(r.IntN(256) - 128), int32(r.IntN(256) - 128)}
		spread := []int32{8, 32, 128}[i%3]
		type placed struct{ row, col int }
		var blocks []placed
		var place func(row, col, w4, h4 int)
		place = func(row, col, w4, h4 int) {
			if row >= miRows || col >= miCols {
				return
			}
			switch {
			case w4 == h4 && w4 > 1 && r.IntN(4) > 0:
				n := w4 / 2
				place(row, col, n, n)
				place(row, col+n, n, n)
				place(row+n, col, n, n)
				place(row+n, col+n, n, n)
				return
			case w4 == h4 && w4 > 1 && r.IntN(2) == 0:
				place(row, col, w4, h4/2)
				place(row+h4/2, col, w4, h4/2)
				return
			case w4 == h4 && w4 > 1 && r.IntN(2) == 0:
				place(row, col, w4/2, h4)
				place(row, col+w4/2, w4/2, h4)
				return
			}
			size := sizeOf(w4, h4)
			ref := [2]int8{lastFrame, noneFrame}
			if r.IntN(4) == 0 {
				ref[0] = goldenFrame
			}
			switch r.IntN(8) {
			case 0:
				ref = [2]int8{intraFrame, noneFrame}
			case 1:
				ref[1] = int8(bwdrefFrame + r.IntN(3))
			case 2:
				ref[1] = intraFrame
			}
			mv := motionVector{base[0] + r.Int32N(2*spread+1) - spread, base[1] + r.Int32N(2*spread+1) - spread}
			written := r.IntN(8) > 0
			for y := row; y < min(row+h4, miRows); y++ {
				for x := col; x < min(col+w4, miCols); x++ {
					fr.miSizes[y][x], fr.refFrames[y][x], fr.written[y][x] = size, ref, written
					fr.mvs[y][x][0] = mv
				}
			}
			if w4 >= 2 && h4 >= 2 {
				blocks = append(blocks, placed{row, col})
			}
		}
		for row := 0; row < miRows; row += 32 {
			for col := 0; col < miCols; col += 32 {
				place(row, col, 32, 32)
			}
		}
		if len(blocks) == 0 {
			continue
		}
		// The largest block one time in four, so that blocks of 128
		// samples, whose threshold Clip3() bounds, are among them.
		cur := blocks[r.IntN(len(blocks))]
		if r.IntN(4) == 0 {
			for _, p := range blocks {
				if numW4[fr.miSizes[p.row][p.col]]+numH4[fr.miSizes[p.row][p.col]] > numW4[fr.miSizes[cur.row][cur.col]]+numH4[fr.miSizes[cur.row][cur.col]] {
					cur = p
				}
			}
		}
		fr.miRow, fr.miCol, fr.miSize = cur.row, cur.col, fr.miSizes[cur.row][cur.col]
		if r.IntN(3) == 0 {
			// A tile of superblocks of 64 × 64 samples that starts at the
			// block's superblock and ends one past it.
			fr.miRowStart, fr.miColStart = cur.row&^15, cur.col&^15
			fr.miRowEnd, fr.miColEnd = min(fr.miRowStart+32, miRows), min(fr.miColStart+32, miCols)
		}
		fr.refFrame = [2]int8{lastFrame, noneFrame}
		if r.IntN(4) == 0 {
			fr.refFrame[0] = goldenFrame
		}
		fr.mv[0] = motionVector{base[0] + r.Int32N(17) - 8, base[1] + r.Int32N(17) - 8}
		isInside := func(row, col int) bool {
			return col >= fr.miColStart && col < fr.miColEnd && row >= fr.miRowStart && row < fr.miRowEnd
		}
		fr.availU, fr.availL = isInside(fr.miRow-1, fr.miCol), isInside(fr.miRow, fr.miCol-1)

		f := &frameState{miCols: miCols, miRows: miRows, refs: make([]miRef, miCols*miRows), miSizes: make([]blockSize, miCols*miRows)}
		for row := range miRows {
			for col := range miCols {
				k := row*miCols + col
				mv := fr.mvs[row][col][0]
				f.miSizes[k] = fr.miSizes[row][col]
				f.refs[k] = miRef{written: fr.written[row][col], refFrame: fr.refFrames[row][col], mv: [2][2]int16{{int16(mv[0]), int16(mv[1])}}}
			}
		}
		tc := &tileCoder{f: f, miRowStart: fr.miRowStart, miRowEnd: fr.miRowEnd, miColStart: fr.miColStart, miColEnd: fr.miColEnd}
		tc.b = block{miRow: fr.miRow, miCol: fr.miCol, miSize: fr.miSize, availU: fr.availU, availL: fr.availL, refFrame: fr.refFrame, mv: fr.mv}
		tc.findWarpSamples()
		n, scanned, cands := refFindWarpSamples(fr)
		if tc.warp.n != n || tc.warp.scanned != scanned || tc.warp.cands != cands {
			t.Fatalf("case %d, block size %d at %d, %d: NumSamples %d, NumSamplesScanned %d, CandList %v, want %d, %d, %v",
				i, fr.miSize, fr.miCol, fr.miRow, tc.warp.n, tc.warp.scanned, tc.warp.cands, n, scanned, cands)
		}
		counts[n]++
		if n == 1 && scanned > 0 {
			d := cands[0]
			mv := motionVector{int32(d[2] - d[0]), int32(d[3] - d[1])}
			if max(mv[0]-fr.mv[0][0], fr.mv[0][0]-mv[0])+max(mv[1]-fr.mv[0][1], fr.mv[0][1]-mv[1]) > int32(min(max(blockWidth(fr.miSize), blockHeight(fr.miSize), 16), 112)) {
				farOnly++
			}
		}
	}
	t.Logf("blocks by NumSamples %v, %d with only a sample too far", counts, farOnly)
	for n, c := range counts {
		if c == 0 {
			t.Errorf("no block with NumSamples %d", n)
		}
	}
	if farOnly == 0 {
		t.Error("no block whose only sample is too far")
	}
}
