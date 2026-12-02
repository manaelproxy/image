package av1

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/ycbcr"
)

// randomPlanes returns 4:2:0 planes of w × h luma samples of random
// values at bitDepth.
func randomPlanes(r *rand.Rand, w, h, bitDepth int) *ycbcr.Planes {
	cw, ch := (w+1)>>1, (h+1)>>1
	p := &ycbcr.Planes{
		Width: w, Height: h, BitDepth: bitDepth, SubsamplingX: true, SubsamplingY: true,
		Y: make([]uint16, w*h), YStride: w, Cb: make([]uint16, cw*ch), Cr: make([]uint16, cw*ch), CStride: cw,
	}
	for _, s := range [][]uint16{p.Y, p.Cb, p.Cr} {
		for i := range s {
			s[i] = uint16(r.IntN(1 << bitDepth))
		}
	}
	return p
}

// TestIsScaled checks isScaled, is_scaled() of Section 5.11.27, which
// compares the scale of the motion vector scaling process rather than
// the sizes: a frame that uses superres is scaled from a reference frame
// of its UpscaledWidth, and a frame so wide that a sample more or less
// does not change the scale is not.
func TestIsScaled(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		frameW, frameH         int // FrameWidth and FrameHeight
		refW, refH             int // RefUpscaledWidth and RefFrameHeight
		want                   bool
		xStepWant, yStepWant   int // in units of 1/1024 of a sample
		xScaleWant, yScaleWant int
	}{
		{"same size", 72, 56, 72, 56, false, 1024, 1024, 1 << 14, 1 << 14},
		{"larger reference", 56, 40, 72, 56, true, 1317, 1434, 21065, 22938},
		{"smaller reference", 72, 56, 56, 40, true, 796, 731, 12743, 11703},
		{"twice as large", 36, 28, 72, 56, true, 2048, 2048, 2 << 14, 2 << 14},
		{"superres", 36, 56, 72, 56, true, 2048, 1024, 2 << 14, 1 << 14},
		{"one sample wider", 40000, 56, 40001, 56, false, 1024, 1024, 1 << 14, 1 << 14},
		{"one sample taller", 72, 40000, 72, 40001, false, 1024, 1024, 1 << 14, 1 << 14},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &frameState{hdr: &FrameHeader{FrameWidth: tc.frameW, FrameHeight: tc.frameH}}
			f.refPlanes[goldenFrame-lastFrame] = &ycbcr.Planes{Width: tc.refW, Height: tc.refH}
			tcr := &tileCoder{f: f}
			if got := tcr.isScaled(goldenFrame); got != tc.want {
				t.Errorf("isScaled = %v, want %v", got, tc.want)
			}
			xScale, yScale := refScale(f.hdr, tc.refW, tc.refH)
			if xScale != tc.xScaleWant || yScale != tc.yScaleWant {
				t.Errorf("refScale = %d, %d, want %d, %d", xScale, yScale, tc.xScaleWant, tc.yScaleWant)
			}
			if x, y := int(round2Signed(int64(xScale), 4)), int(round2Signed(int64(yScale), 4)); x != tc.xStepWant || y != tc.yStepWant {
				t.Errorf("xStep, yStep = %d, %d, want %d, %d", x, y, tc.xStepWant, tc.yStepWant)
			}
		})
	}
}

// TestPredictInter checks predictInter against refPredictInter, the
// prediction written as the specification gives it, for regions of
// each plane of 2 to 32 samples, the interpolation filters of each type
// in each direction, those of four taps among them, motion vectors that
// reach past every edge of the reference frame, and references of the
// frame's size and of other sizes, at 8, 10 and 12 bits.
func TestPredictInter(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	sizes := []int{2, 4, 8, 16, 32}
	for i := range 2000 {
		bitDepth := []int{8, 10, 12}[i%3]
		frameW, frameH := 24+r.IntN(80), 24+r.IntN(80)
		refW, refH := frameW, frameH
		if i%4 == 3 {
			// A reference of another size, within the ratios that Section
			// 7.11.3.3 allows.
			refW = min(max(frameW/2+r.IntN(frameW*3/2), (frameW+15)/16), 2*frameW)
			refH = min(max(frameH/2+r.IntN(frameH*3/2), (frameH+15)/16), 2*frameH)
		}
		ref := randomPlanes(r, refW, refH, bitDepth)
		pl := r.IntN(3)
		w, h := sizes[r.IntN(len(sizes))], sizes[r.IntN(len(sizes))]
		x, y := r.IntN(64), r.IntN(64)
		mv := motionVector{int32(r.IntN(1024) - 512), int32(r.IntN(1024) - 512)}
		typ := [2]InterpolationFilter{InterpolationFilter(r.IntN(4)), InterpolationFilter(r.IntN(4))}
		f := &frameState{
			hdr: &FrameHeader{FrameWidth: frameW, FrameHeight: frameH}, bitDepth: bitDepth,
			subX: 1, subY: 1, numPlanes: 3, miCols: 1, miRows: 1,
			refs: []miRef{{written: true, isInter: true, refFrame: [2]int8{altrefFrame, noneFrame}, mv: [2][2]int16{{int16(mv[0]), int16(mv[1])}}, filter: typ}},
		}
		f.refPlanes[altrefFrame-lastFrame] = ref
		for p := range f.cur {
			f.cur[p] = plane{pix: make([]uint16, 128*128), stride: 128}
		}
		tc := &tileCoder{f: f}
		tc.predictInter(pl, x, y, w, h, 0, 0)
		want := refPredictInter(ref, frameW, frameH, pl, x, y, w, h, mv, typ, bitDepth)
		for row := range h {
			for col := range w {
				if got := f.cur[pl].pix[(y+row)*128+x+col]; got != want[row*w+col] {
					t.Fatalf("case %d, plane %d, %d × %d at %d, %d from %d × %d into %d × %d, mv %v, filters %v, %d bits: sample %d, %d is %d, want %d",
						i, pl, w, h, x, y, refW, refH, frameW, frameH, mv, typ, bitDepth, col, row, got, want[row*w+col])
				}
			}
		}
	}
}

// TestPredictInterCompound checks predictInter for compound blocks
// against refPredictCompound, the prediction written as the
// specification gives it, for regions of each plane of 8 to 32 samples,
// COMPOUND_AVERAGE and COMPOUND_DISTANCE, with reference frames before
// and after the frame, at the frame's order hint, and beyond
// MAX_FRAME_DISTANCE, so that each of Quant_Dist_Lookup weights them,
// motion vectors that reach past the edges of the reference frames, and
// references of the frame's size and of other sizes, at 8, 10 and 12
// bits.
func TestPredictInterCompound(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	seq := &SequenceHeader{EnableOrderHint: true, OrderHintBits: 7}
	sizes := []int{8, 16, 32}
	weights := map[int32]int{}
	for i := range 2000 {
		bitDepth := []int{8, 10, 12}[i%3]
		distance := i%2 == 1
		frameW, frameH := 24+r.IntN(80), 24+r.IntN(80)
		orderHint := uint32(r.IntN(128))
		f := &frameState{
			seq: seq, hdr: &FrameHeader{FrameWidth: frameW, FrameHeight: frameH, OrderHint: orderHint}, bitDepth: bitDepth,
			subX: 1, subY: 1, numPlanes: 3, miCols: 1, miRows: 1,
		}
		var refs [2]*ycbcr.Planes
		var hints [2]uint32
		var mvs [2]motionVector
		cand := miRef{written: true, isInter: true, refFrame: compoundPairs[r.IntN(len(compoundPairs))], compoundIdx: uint8(b2i(!distance))}
		cand.filter = [2]InterpolationFilter{InterpolationFilter(r.IntN(4)), InterpolationFilter(r.IntN(4))}
		for list, ref := range cand.refFrame {
			refW, refH := frameW, frameH
			if r.IntN(4) == 0 {
				refW = min(max(frameW/2+r.IntN(frameW*3/2), (frameW+15)/16), 2*frameW)
				refH = min(max(frameH/2+r.IntN(frameH*3/2), (frameH+15)/16), 2*frameH)
			}
			refs[list] = randomPlanes(r, refW, refH, bitDepth)
			f.refPlanes[ref-lastFrame] = refs[list]
			// Reference frames up to 40 frames away, on either side.
			hints[list] = uint32(int(orderHint)+r.IntN(81)-40) & 127
			f.hdr.OrderHints[ref] = hints[list]
			mvs[list] = motionVector{int32(r.IntN(1024) - 512), int32(r.IntN(1024) - 512)}
			cand.mv[list] = [2]int16{int16(mvs[list][0]), int16(mvs[list][1])}
		}
		f.refs = []miRef{cand}
		for p := range f.cur {
			f.cur[p] = plane{pix: make([]uint16, 128*128), stride: 128}
		}
		pl := r.IntN(3)
		w, h := sizes[r.IntN(len(sizes))], sizes[r.IntN(len(sizes))]
		x, y := r.IntN(64), r.IntN(64)
		tc := &tileCoder{f: f}
		tc.b.compoundIdx = int(cand.compoundIdx)
		tc.predictInter(pl, x, y, w, h, 0, 0)
		want := refPredictCompound(seq, refs, hints, orderHint, frameW, frameH, pl, x, y, w, h, mvs, cand.filter, bitDepth, distance)
		for row := range h {
			for col := range w {
				if got := f.cur[pl].pix[(y+row)*128+x+col]; got != want[row*w+col] {
					t.Fatalf("case %d, plane %d, %d × %d at %d, %d, references %v of order hints %v into %d, mvs %v, filters %v, %d bits, distance %v: sample %d, %d is %d, want %d",
						i, pl, w, h, x, y, cand.refFrame, hints, orderHint, mvs, cand.filter, bitDepth, distance, col, row, got, want[row*w+col])
				}
			}
		}
		if distance {
			fwd, _ := tc.distanceWeights(&cand)
			weights[fwd]++
		}
	}
	// Each entry of Quant_Dist_Lookup, in either order.
	if len(weights) != 8 {
		t.Errorf("FwdWeight took the values %v, want each of the 8 of Quant_Dist_Lookup", weights)
	}
}

// TestPredictInterBlock checks that compute_prediction() predicts the
// chroma of a 4:2:0 block narrower or shorter than 8 luma samples in
// parts, each with the motion vector, the reference frame and the
// filters of the block whose luma it covers, and whole with those of the
// block itself if one of those blocks is intra.
func TestPredictInterBlock(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for _, tc := range []struct {
		size         blockSize
		row, col     int
		intra        bool
		wantW, wantH int // of each part of the chroma, in samples.
	}{
		{block4x4, 1, 1, false, 2, 2},
		{block4x4, 1, 1, true, 4, 4},
		{block4x8, 0, 1, false, 2, 4},
		{block8x4, 1, 0, false, 4, 2},
		{block4x16, 0, 1, false, 2, 8},
		{block16x4, 1, 0, false, 8, 2},
		{block8x8, 0, 0, false, 4, 4},
	} {
		t.Run(fmt.Sprintf("%dx%d intra %v", blockWidth(tc.size), blockHeight(tc.size), tc.intra), func(t *testing.T) {
			const miCols, miRows = 8, 8
			f := &frameState{
				hdr: &FrameHeader{FrameWidth: 32, FrameHeight: 32}, bitDepth: 8,
				subX: 1, subY: 1, numPlanes: 3, miCols: miCols, miRows: miRows, refs: make([]miRef, miCols*miRows),
			}
			for i := range f.refPlanes {
				f.refPlanes[i] = randomPlanes(r, 32, 32, 8)
			}
			for p := range f.cur {
				f.cur[p] = plane{pix: make([]uint16, 32*32), stride: 32}
			}
			// The blocks before the current one, each with a motion vector,
			// a reference frame and filters of its own.
			for i := range f.refs {
				f.refs[i] = miRef{
					written: true, isInter: true, refFrame: [2]int8{int8(lastFrame + r.IntN(refsPerFrame)), noneFrame},
					mv:     [2][2]int16{{int16(r.IntN(256) - 128), int16(r.IntN(256) - 128)}},
					filter: [2]InterpolationFilter{InterpolationFilter(r.IntN(4)), InterpolationFilter(r.IntN(4))},
				}
			}
			if tc.intra {
				f.refs[0] = miRef{written: true, refFrame: [2]int8{intraFrame, noneFrame}}
			}
			tcr := &tileCoder{f: f}
			tcr.b = block{miRow: tc.row, miCol: tc.col, miSize: tc.size, hasChroma: true, isInter: true}
			tcr.predictInterBlock()
			// The chroma covers luma from the even position at or before
			// the block, its parts each the luma of one block.
			for p := 1; p < 3; p++ {
				cw, ch := max(4, blockWidth(tc.size)>>1), max(4, blockHeight(tc.size)>>1)
				x0, y0 := tc.col>>1*4, tc.row>>1*4
				for py := 0; py < ch; py += tc.wantH {
					for px := 0; px < cw; px += tc.wantW {
						candRow, candCol := tc.row>>1<<1+py/tc.wantH, tc.col>>1<<1+px/tc.wantW
						if tc.intra || tc.wantW == cw && tc.wantH == ch {
							candRow, candCol = tc.row, tc.col
						}
						cand := &f.refs[candRow*miCols+candCol]
						mv := motionVector{int32(cand.mv[0][0]), int32(cand.mv[0][1])}
						want := refPredictInter(f.refPlanes[cand.refFrame[0]-lastFrame], 32, 32, p, x0+px, y0+py, tc.wantW, tc.wantH, mv, cand.filter, 8)
						for row := range tc.wantH {
							for col := range tc.wantW {
								if got := f.cur[p].pix[(y0+py+row)*32+x0+px+col]; got != want[row*tc.wantW+col] {
									t.Fatalf("plane %d, part at %d, %d: sample %d, %d is %d, want %d", p, px, py, col, row, got, want[row*tc.wantW+col])
								}
							}
						}
					}
				}
			}
		})
	}
}
