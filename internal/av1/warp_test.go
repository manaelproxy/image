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

// TestWarpedFilters checks that every filter of Warped_Filters, which
// warpedFilters transcribes, sums to 128, as a filter that keeps the
// level of what it filters does.
func TestWarpedFilters(t *testing.T) {
	for i, taps := range warpedFilters {
		var s int32
		for _, tap := range taps {
			s += tap
		}
		if s != 128 {
			t.Errorf("filter %d sums to %d", i, s)
		}
	}
}

// TestResolveDivisor checks resolveDivisor against the literal
// transcription of Section 7.11.3.7 for every divisor of up to 1 << 16
// either way and random ones of up to 1 << 62, and that dividing by it
// is within 1 / 256 of the quotient.
func TestResolveDivisor(t *testing.T) {
	r := rand.New(rand.NewPCG(21, 22))
	check := func(d int64) {
		shift, factor := resolveDivisor(d)
		wantShift, wantFactor := refResolveDivisor(d)
		if shift != wantShift || factor != wantFactor {
			t.Fatalf("d %d: divShift %d, divFactor %d, want %d and %d", d, shift, factor, wantShift, wantFactor)
		}
		// factor / (1 << shift) approximates 1 / d.
		got := float64(factor) / float64(int64(1)<<min(shift, 62)) * float64(int64(1)<<(shift-min(shift, 62)))
		if q := got * float64(d); q < 1-1.0/256 || q > 1+1.0/256 {
			t.Fatalf("d %d: divFactor %d >> %d gives %v times d", d, factor, shift, q)
		}
	}
	for d := int64(1); d <= 1<<16; d++ {
		check(d)
		check(-d)
	}
	for range 100000 {
		d := r.Int64N(1<<r.IntN(47)) + 1
		check(d)
		check(-d)
	}
}

// randomWarpParams returns random parameters of an affine model as
// global_motion_params() reads them for a model of type typ, ROTZOOM or
// AFFINE: diagonal entries of one plus up to 1 << 13 either way and the
// others of up to 1 << 13, in steps of 1 << 1, with translations of up
// to 1 << 22 in steps of 1 << 10. One time in two the non-translational
// entries are within limit, so that both valid and invalid shears are
// common.
func randomWarpParams(r *rand.Rand, typ GlobalMotionType, limit int32) [6]int32 {
	const one = 1 << warpedModelPrecBits
	span := int32(1 << 12)
	if r.IntN(2) == 0 {
		span = limit
	}
	alpha := func() int32 { return 2 * (r.Int32N(2*span+1) - span) }
	trans := func() int32 { return (r.Int32N(1<<13+1) - 1<<12) << 10 }
	p := [6]int32{trans(), trans(), one + alpha(), alpha(), 0, 0}
	if typ == Affine {
		p[4], p[5] = alpha(), one+alpha()
	} else {
		p[4], p[5] = -p[3], p[2]
	}
	return p
}

// TestSetupShear checks setupShear against the literal transcription of
// Section 7.11.3.6 on random models of the ranges of global motion and
// of local warp, and that every valid model selects only filters of
// Warped_Filters, which the block warp process indexes by the shears.
func TestSetupShear(t *testing.T) {
	r := rand.New(rand.NewPCG(23, 24))
	var valid, invalid int
	for i := range 200000 {
		var p [6]int32
		switch i % 3 {
		case 0:
			p = randomWarpParams(r, RotZoom, 600)
		case 1:
			p = randomWarpParams(r, Affine, 600)
		default:
			// LocalWarpParams, whose entries the warp estimation process
			// clamps.
			const one = 1 << warpedModelPrecBits
			c := int32(warpedModelNondiagaffineClamp - 1)
			if r.IntN(2) == 0 {
				c = 1500
			}
			entry := func() int32 { return r.Int32N(2*c+1) - c }
			p = [6]int32{r.Int32N(1<<24) - 1<<23, r.Int32N(1<<24) - 1<<23, one + entry(), entry(), entry(), one + entry()}
		}
		s, ok := setupShear(&p)
		var wp [6]int64
		for k, v := range p {
			wp[k] = int64(v)
		}
		wantValid, alpha, beta, gamma, delta := refSetupShear(wp)
		if ok != wantValid || int64(s.alpha) != alpha || int64(s.beta) != beta || int64(s.gamma) != gamma || int64(s.delta) != delta {
			t.Fatalf("params %v: %v, valid %v, want %v %v %v %v, valid %v", p, s, ok, alpha, beta, gamma, delta, wantValid)
		}
		if !ok {
			invalid++
			continue
		}
		valid++
		// The offsets of the horizontal and vertical filters at the
		// extremes of the 8 × 15 and 8 × 8 samples, from the extremes of
		// sx4 and sy4.
		for _, sx4 := range []int32{0, 1<<warpedModelPrecBits - 1} {
			for _, i1 := range []int32{-7, 7} {
				for _, i2 := range []int32{-4, 3} {
					for _, v := range []int32{sx4 + s.alpha*i2 + s.beta*i1, sx4 + s.gamma*i2 + s.delta*max(min(i1, 3), -4)} {
						if offs := round2(v, warpedDiffPrecBits) + warpedPixelPrecShifts; offs < 0 || offs >= int32(len(warpedFilters)) {
							t.Fatalf("params %v: offset %d outside Warped_Filters", p, offs)
						}
					}
				}
			}
		}
	}
	if valid == 0 || invalid == 0 {
		t.Errorf("%d valid models and %d invalid", valid, invalid)
	}
}

// randomWarpSamples returns NumSamples and CandList, as the find warp
// samples process could leave them, for the block of miSize at miRow,
// miCol with Mv[ 0 ] mv: from 1 to 8 samples, from blocks of random
// sizes above, to the left, above and to the left, and above and to the
// right of it, with motion vectors that differ from mv by up to spread
// in each component.
func randomWarpSamples(r *rand.Rand, miRow, miCol int, miSize blockSize, mv motionVector, spread int32) (int, [leastSquaresSamplesMax][4]int) {
	n := 1 + r.IntN(leastSquaresSamplesMax)
	w4, h4 := int(numW4[miSize]), int(numH4[miSize])
	var cands [leastSquaresSamplesMax][4]int
	for i := range n {
		candSz := blockSize(r.IntN(int(blockSizes)))
		candW4, candH4 := int(numW4[candSz]), int(numH4[candSz])
		var mvRow, mvCol int
		switch r.IntN(4) {
		case 0:
			mvRow, mvCol = miRow-1, miCol+r.IntN(w4)
		case 1:
			mvRow, mvCol = miRow+r.IntN(h4), miCol-1
		case 2:
			mvRow, mvCol = miRow-1, miCol-1
		default:
			mvRow, mvCol = miRow-1, miCol+w4
		}
		candRow, candCol := mvRow&^(candH4-1), mvCol&^(candW4-1)
		midY, midX := candRow*4+candH4*2-1, candCol*4+candW4*2-1
		candMV := [2]int{
			min(max(int(mv[0]+r.Int32N(2*spread+1)-spread), -(1<<14-1)), 1<<14-1),
			min(max(int(mv[1]+r.Int32N(2*spread+1)-spread), -(1<<14-1)), 1<<14-1),
		}
		cands[i] = [4]int{midY * 8, midX * 8, midY*8 + candMV[0], midX*8 + candMV[1]}
	}
	return n, cands
}

// TestWarpEstimation checks warpEstimation against the literal
// transcription of Section 7.11.3.8, which computes in integers of any
// size, on blocks of every size of 8 × 8 samples or more, up to the far
// corner of the largest frame, with random samples around them whose
// motion vectors are close to the block's, far from it, which the
// process leaves out, or anywhere in the range of a motion vector.
func TestWarpEstimation(t *testing.T) {
	r := rand.New(rand.NewPCG(25, 26))
	var sizes []blockSize
	for bSize := block8x8; bSize < blockSizes; bSize++ {
		if blockWidth(bSize) >= 8 && blockHeight(bSize) >= 8 {
			sizes = append(sizes, bSize)
		}
	}
	var valid, invalid, shearValid int
	for i := range 100000 {
		bSize := sizes[r.IntN(len(sizes))]
		maxMi := []int{64, 1024, 1 << 14}[i%3]
		miRow := 32 + r.IntN(maxMi)&^(int(numH4[bSize])-1)
		miCol := 32 + r.IntN(maxMi)&^(int(numW4[bSize])-1)
		mv := motionVector{r.Int32N(1<<15-1) - (1<<14 - 1), r.Int32N(1<<15-1) - (1<<14 - 1)}
		spread := []int32{8, 64, 256, 1 << 14}[r.IntN(4)]
		n, cands := randomWarpSamples(r, miRow, miCol, bSize, mv, spread)
		tc := &tileCoder{}
		tc.b = block{miRow: miRow, miCol: miCol, miSize: bSize}
		tc.b.mv[0] = mv
		tc.warp = warpSamples{n: n, scanned: n, cands: cands}
		got, ok := tc.warpEstimation()
		want, wantOK := refWarpEstimation(miRow, miCol, bSize, mv, n, cands)
		var got64 [6]int64
		for k, v := range got {
			got64[k] = int64(v)
		}
		if ok != wantOK || ok && got64 != want {
			t.Fatalf("case %d, block size %d at %d, %d, Mv %v, %d samples %v: LocalWarpParams %v, LocalValid %v, want %v, %v",
				i, bSize, miCol, miRow, mv, n, cands[:n], got, ok, want, wantOK)
		}
		if !ok {
			invalid++
			continue
		}
		valid++
		if _, ok := setupShear(&got); ok {
			shearValid++
		}
	}
	t.Logf("%d fits, %d with valid shears, and %d without a solution", valid, shearValid, invalid)
	if invalid == 0 || shearValid == 0 || shearValid == valid {
		t.Error("want fits whose shears are valid and invalid, and samples without a solution")
	}
}

// TestWarpedPrediction checks the prediction of every plane of blocks
// that may warp against the literal transcriptions of Sections 7.11.3.1
// to 7.11.3.8: blocks of every size of 8 × 8 luma samples or more, some
// extending past the frame, of motion_mode LOCALWARP with random samples
// around them, and of GLOBALMV and GLOBAL_GLOBALMV, whose two
// predictions are averaged, from reference frames with random global
// motion of each type, valid or not, of the frame's size and of other
// sizes, with and without force_integer_mv, in 4:2:0, 4:2:2, 4:4:4 and
// monochrome, at 8, 10 and 12 bits.
func TestWarpedPrediction(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 28))
	var sizes []blockSize
	for bSize := block8x8; bSize < blockSizes; bSize++ {
		if blockWidth(bSize) >= 8 && blockHeight(bSize) >= 8 {
			sizes = append(sizes, bSize)
		}
	}
	const stride = 256
	// local counts the blocks of LOCALWARP by LocalValid, global the
	// lists predicted from global motion other than a translation by
	// whether they warp, and chroma the warped chroma planes.
	var local, global [2]int
	chroma := 0
	for i := range 3000 {
		bitDepth := []int{8, 10, 12}[i%3]
		sub := [5][3]int{{1, 1, 3}, {1, 1, 3}, {1, 0, 3}, {0, 0, 3}, {1, 1, 1}}[i/3%5]
		frameW, frameH := 24+r.IntN(105), 24+r.IntN(105)
		miCols, miRows := 2*((frameW+7)>>3), 2*((frameH+7)>>3)
		bSize := sizes[r.IntN(len(sizes))]
		for subsampledSize[bSize][sub[0]][sub[1]] == blockInvalid {
			bSize = sizes[r.IntN(len(sizes))]
		}
		miRow, miCol := r.IntN(miRows)&^(int(numH4[bSize])-1), r.IntN(miCols)&^(int(numW4[bSize])-1)
		hdr := &FrameHeader{FrameWidth: frameW, FrameHeight: frameH}
		f := &frameState{
			hdr: hdr, bitDepth: bitDepth,
			subX: sub[0], subY: sub[1], numPlanes: sub[2], miCols: miCols, miRows: miRows,
			refs: make([]miRef, miCols*miRows), miSizes: make([]blockSize, miCols*miRows),
		}
		rb := &refWarpBlock{frameW: frameW, frameH: frameH, bitDepth: bitDepth}
		for ref := range f.refPlanes {
			refW, refH := frameW, frameH
			if r.IntN(4) == 0 {
				refW = min(max(frameW/2+r.IntN(frameW*3/2), (frameW+15)/16), 2*frameW)
				refH = min(max(frameH/2+r.IntN(frameH*3/2), (frameH+15)/16), 2*frameH)
			}
			f.refPlanes[ref] = randomPlanesSubsampled(r, refW, refH, bitDepth, f.subX, f.subY)
			rb.refs[ref] = f.refPlanes[ref]
		}
		for ref := lastFrame; ref <= altrefFrame; ref++ {
			typ := GlobalMotionType(r.IntN(4))
			hdr.GmType[ref], hdr.GmParams[ref] = typ, identityGm
			switch typ {
			case Translation:
				hdr.GmParams[ref][0], hdr.GmParams[ref][1] = (r.Int32N(1<<10+1)-1<<9)<<13, (r.Int32N(1<<10+1)-1<<9)<<13
			case RotZoom, Affine:
				hdr.GmParams[ref] = randomWarpParams(r, typ, 600)
			}
			rb.gmType[ref] = typ
			for k, v := range hdr.GmParams[ref] {
				rb.gmParams[ref][k] = int64(v)
			}
		}
		randomMV := func() motionVector {
			return motionVector{r.Int32N(1024) - 512, r.Int32N(1024) - 512}
		}
		b := block{
			miRow: miRow, miCol: miCol, miSize: bSize, hasChroma: f.numPlanes > 1, isInter: true,
			compoundType: compoundAverage,
			interpFilter: [2]InterpolationFilter{InterpolationFilter(r.IntN(4)), InterpolationFilter(r.IntN(4))},
		}
		b.mv = [2]motionVector{randomMV(), randomMV()}
		switch i % 3 {
		case 0:
			// LOCALWARP, which read_motion_mode() codes only from a
			// reference frame that is not is_scaled(), without
			// force_integer_mv.
			b.yMode, b.motionMode = nearestMV+predMode(r.IntN(4)), motionLocalWarp
			ref := int8(lastFrame + r.IntN(refsPerFrame))
			f.refPlanes[ref-lastFrame] = randomPlanesSubsampled(r, frameW, frameH, bitDepth, f.subX, f.subY)
			rb.refs[ref-lastFrame] = f.refPlanes[ref-lastFrame]
			b.refFrame = [2]int8{ref, noneFrame}
			n, cands := randomWarpSamples(r, miRow, miCol, bSize, b.mv[0], []int32{8, 32, 128, 512}[r.IntN(4)])
			rb.localWarpParams, rb.localValid = refWarpEstimation(miRow, miCol, bSize, b.mv[0], n, cands)
			if rb.localValid {
				rb.localValid, _, _, _, _ = refSetupShear(rb.localWarpParams)
			}
			local[b2i(rb.localValid)]++
			runWarpedPrediction(t, i, f, &b, rb, &warpSamples{n: n, scanned: n, cands: cands}, stride, &chroma)
			continue
		case 1:
			b.yMode = globalMV
			b.refFrame = [2]int8{int8(lastFrame + r.IntN(refsPerFrame)), noneFrame}
		default:
			b.yMode = globalGlobalMV
			b.refFrame = [2]int8{int8(lastFrame + r.IntN(refsPerFrame)), int8(lastFrame + r.IntN(refsPerFrame))}
		}
		hdr.ForceIntegerMV = r.IntN(6) == 0
		warped := runWarpedPrediction(t, i, f, &b, rb, nil, stride, &chroma)
		for list := range 1 + b2i(b.refFrame[1] > intraFrame) {
			if hdr.GmType[b.refFrame[list]] > Translation {
				global[b2i(warped[list])]++
			}
		}
	}
	t.Logf("LOCALWARP blocks by LocalValid %v, lists of global motion by whether they warp %v, %d warped chroma planes", local, global, chroma)
	if local[0] == 0 || local[1] == 0 || global[0] == 0 || global[1] == 0 || chroma == 0 {
		t.Error("want blocks of LOCALWARP and of global motion that warp and that do not, and warped chroma")
	}
}

// runWarpedPrediction predicts the block b of the frame f, of
// LOCALWARP with the samples warp if warp is not nil, with
// predictInterBlock, and checks every plane against refPredictWarp with
// rb, to which it copies the block. It returns whether the luma of each
// list warped, and adds the chroma planes that warp to chroma.
func runWarpedPrediction(t *testing.T, i int, f *frameState, b *block, rb *refWarpBlock, warp *warpSamples, stride int, chroma *int) [2]bool {
	t.Helper()
	m := miRef{written: true, isInter: true, refFrame: b.refFrame, filter: b.interpFilter}
	for list := range m.mv {
		m.mv[list] = [2]int16{int16(b.mv[list][0]), int16(b.mv[list][1])}
	}
	for row := b.miRow; row < min(f.miRows, b.miRow+int(numH4[b.miSize])); row++ {
		for col := b.miCol; col < min(f.miCols, b.miCol+int(numW4[b.miSize])); col++ {
			f.refs[row*f.miCols+col], f.miSizes[row*f.miCols+col] = m, b.miSize
		}
	}
	for p := range f.cur {
		f.cur[p] = plane{pix: make([]uint16, stride*stride), stride: stride}
	}
	rb.forceIntegerMV = f.hdr.ForceIntegerMV
	rb.yMode, rb.motionMode, rb.refFrame, rb.mv, rb.interpFilter = b.yMode, b.motionMode, b.refFrame, b.mv, b.interpFilter
	tc := &tileCoder{f: f, b: *b}
	if warp != nil {
		tc.warp = *warp
	}
	tc.predictInterBlock()
	var lumaWarped [2]bool
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		x, y := b.miCol*4>>subX, b.miRow*4>>subY
		w, h := blockWidth(b.miSize)>>subX, blockHeight(b.miSize)>>subY
		want, warped := refPredictWarp(rb, p, x, y, w, h)
		if p == 0 {
			lumaWarped = warped
		} else if warped[0] || warped[1] {
			*chroma++
		}
		for row := range h {
			for col := range w {
				if got := f.cur[p].pix[(y+row)*stride+x+col]; got != want[row*w+col] {
					t.Fatalf("case %d, plane %d subsampled by %d, %d, %d bits, block size %d at %d, %d, YMode %d, motion_mode %d, RefFrame %v, force_integer_mv %v, warped %v: sample %d, %d is %d, want %d",
						i, p, subX, subY, f.bitDepth, b.miSize, b.miCol, b.miRow, b.yMode, b.motionMode, b.refFrame, f.hdr.ForceIntegerMV, warped, col, row, got, want[row*w+col])
				}
			}
		}
	}
	return lumaWarped
}
