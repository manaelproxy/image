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

	"manael.org/x/image/internal/imagetest"
)

// restorationHeader returns a function that sets in a frame header of a
// 4:2:0 frame lr_params() with the FrameRestorationType types, a
// LoopRestorationSize for luma of RESTORATION_TILESIZE_MAX >> (2 -
// shift), and one for chroma of that >> uvShift where a chroma plane
// uses loop restoration, as ParseFrameHeader returns them.
// monochromeHeader leaves those of luma for a monochrome frame.
func restorationHeader(types [3]RestorationType, shift, uvShift int) func(*FrameHeader) {
	return func(h *FrameHeader) {
		l := &h.LoopRestoration
		l.Type = types
		l.setSizes(restorationTileSizeMax>>(2-shift), uvShift)
	}
}

// randomUnits returns a function that sets every restoration unit of a
// frame to one that randomLRUnit chooses from seed.
func randomUnits(seed uint64) func(*frameState) {
	return func(f *frameState) {
		r := rand.New(rand.NewPCG(seed, 9))
		for p := range f.numPlanes {
			for i := range f.lr[p].units {
				f.lr[p].units[i] = randomLRUnit(r, f.hdr.LoopRestoration.Type[p])
			}
		}
	}
}

// randomLRUnit returns a restoration unit that read_lr_unit() can code
// in a plane whose FrameRestorationType is frameType: of a type chosen
// at random among those it can code, RESTORE_NONE for one unit in four
// where the frame type allows only one other, with every coefficient
// and the self guided filter set chosen at random in the range that
// the syntax codes. The coefficients that the syntax derives are left
// for it to set.
func randomLRUnit(r *rand.Rand, frameType RestorationType) lrUnit {
	var u lrUnit
	switch frameType {
	case RestoreWiener, RestoreSgrproj:
		if r.IntN(4) != 0 {
			u.typ = frameType
		}
	default:
		u.typ = RestorationType(r.IntN(3))
	}
	for pass := range u.wiener {
		for j := range u.wiener[pass] {
			u.wiener[pass][j] = int8(wienerTapsMin[j] + r.IntN(wienerTapsMax[j]-wienerTapsMin[j]+1))
		}
	}
	u.sgrSet = uint8(r.IntN(1 << sgrprojParamsBits))
	for i := range u.sgrXqd {
		u.sgrXqd[i] = int8(sgrprojXqdMin[i] + r.IntN(sgrprojXqdMax[i]-sgrprojXqdMin[i]+1))
	}
	return u
}

// refRound2 is Round2( x, n ) of Section 4.7.
func refRound2(x int64, n int) int64 {
	if n == 0 {
		return x
	}
	return (x + 1<<(n-1)) >> n
}

// refLR is the loop restoration process of Section 7.17 as the
// specification writes it, block by block and sample by sample in
// int64, which TestLoopRestoreReference checks loopRestore against.
type refLR struct {
	f                      *frameState
	cdef, curr             *[3]plane
	out                    [3]plane
	stripeStart, stripeEnd int
	planeEndX, planeEndY   int
}

// refLoopRestore returns LrFrame for the frame f, whose units f.lr
// holds, of UpscaledCdefFrame cdef and UpscaledCurrFrame curr.
func refLoopRestore(f *frameState, cdef, curr *[3]plane) [3]plane {
	r := &refLR{f: f, cdef: cdef, curr: curr}
	for p := range f.numPlanes {
		r.out[p] = plane{pix: slices.Clone(cdef[p].pix), stride: cdef[p].stride}
	}
	l := &f.hdr.LoopRestoration
	if !l.UsesLr {
		return r.out
	}
	for y := 0; y < f.hdr.FrameHeight; y += 4 {
		for x := 0; x < f.hdr.UpscaledWidth; x += 4 {
			for p := range f.numPlanes {
				if l.Type[p] != RestoreNone {
					r.block(p, y>>2, x>>2)
				}
			}
		}
	}
	return r.out
}

// block is the loop restore block process of Section 7.17.1.
func (r *refLR) block(p, row, col int) {
	f := r.f
	lumaY := row * 4
	stripeNum := (lumaY + 8) / 64
	subX, subY := f.planeSubsampling(p)
	r.stripeStart = (-8 + stripeNum*64) >> subY
	r.stripeEnd = r.stripeStart + (64 >> subY) - 1
	unitSize := f.hdr.LoopRestoration.Size[p]
	unitRows := countUnitsInFrame(unitSize, int(refRound2(int64(f.hdr.FrameHeight), subY)))
	unitCols := countUnitsInFrame(unitSize, int(refRound2(int64(f.hdr.UpscaledWidth), subX)))
	unitRow := min(unitRows-1, ((row*4+8)>>subY)/unitSize)
	unitCol := min(unitCols-1, (col*4>>subX)/unitSize)
	r.planeEndX = int(refRound2(int64(f.hdr.UpscaledWidth), subX)) - 1
	r.planeEndY = int(refRound2(int64(f.hdr.FrameHeight), subY)) - 1
	x, y := col*4>>subX, row*4>>subY
	w, h := min(4>>subX, r.planeEndX-x+1), min(4>>subY, r.planeEndY-y+1)
	u := &f.lr[p].units[unitRow*unitCols+unitCol]
	switch u.typ {
	case RestoreWiener:
		r.wiener(p, u, x, y, w, h)
	case RestoreSgrproj:
		r.selfGuided(p, u, x, y, w, h)
	}
}

// sample is the get source sample process of Section 7.17.6.
func (r *refLR) sample(p, x, y int) int64 {
	x = max(0, min(r.planeEndX, x))
	y = max(0, min(r.planeEndY, y))
	src := &r.cdef[p]
	if y < r.stripeStart {
		y, src = max(r.stripeStart-2, y), &r.curr[p]
	} else if y > r.stripeEnd {
		y, src = min(r.stripeEnd+2, y), &r.curr[p]
	}
	return int64(src.pix[y*src.stride+x])
}

func (r *refLR) clip1(v int64) uint16 {
	return uint16(max(0, min(int64(1)<<r.f.bitDepth-1, v)))
}

// selfGuided is the self guided filter process of Section 7.17.2.
func (r *refLR) selfGuided(p int, u *lrUnit, x, y, w, h int) {
	set := int(u.sgrSet)
	flt0 := r.box(p, x, y, w, h, set, 0)
	flt1 := r.box(p, x, y, w, h, set, 1)
	w0, w1 := int64(u.sgrXqd[0]), int64(u.sgrXqd[1])
	w2 := (1 << sgrprojPrjBits) - w0 - w1
	r0, r1 := sgrParams[set][0], sgrParams[set][2]
	cdef := &r.cdef[p]
	for i := range h {
		for j := range w {
			uu := int64(cdef.pix[(y+i)*cdef.stride+x+j]) << sgrprojRstBits
			v := w1 * uu
			if r0 != 0 {
				v += w0 * flt0[i][j]
			} else {
				v += w0 * uu
			}
			if r1 != 0 {
				v += w2 * flt1[i][j]
			} else {
				v += w2 * uu
			}
			s := refRound2(v, sgrprojRstBits+sgrprojPrjBits)
			r.out[p].pix[(y+i)*r.out[p].stride+x+j] = r.clip1(s)
		}
	}
}

// box is the box filter process of Section 7.17.3, which returns F.
func (r *refLR) box(p, x, y, w, h, set, pass int) [][]int64 {
	rad := int(sgrParams[set][pass*2])
	if rad == 0 {
		return nil
	}
	eps := int64(sgrParams[set][pass*2+1])
	bd := r.f.bitDepth
	n := int64((2*rad + 1) * (2*rad + 1))
	n2e := n * n * eps
	s := ((1 << sgrprojMtableBits) + n2e/2) / n2e
	// A[ i ][ j ] is at A[ i + 1 ][ j + 1 ].
	A := make([][]int64, h+2)
	B := make([][]int64, h+2)
	for i := -1; i < h+1; i++ {
		A[i+1], B[i+1] = make([]int64, w+2), make([]int64, w+2)
		for j := -1; j < w+1; j++ {
			var a, b int64
			for dy := -rad; dy <= rad; dy++ {
				for dx := -rad; dx <= rad; dx++ {
					c := r.sample(p, x+j+dx, y+i+dy)
					a += c * c
					b += c
				}
			}
			a = refRound2(a, 2*(bd-8))
			d := refRound2(b, bd-8)
			pp := max(0, a*n-d*d)
			z := refRound2(pp*s, sgrprojMtableBits)
			var a2 int64
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = ((z << sgrprojSgrBits) + (z / 2)) / (z + 1)
			}
			oneOverN := ((1 << sgrprojRecipBits) + (n / 2)) / n
			b2 := ((1 << sgrprojSgrBits) - a2) * b * oneOverN
			A[i+1][j+1] = a2
			B[i+1][j+1] = refRound2(b2, sgrprojRecipBits)
		}
	}
	F := make([][]int64, h)
	cdef := &r.cdef[p]
	for i := range h {
		F[i] = make([]int64, w)
		shift := 5
		if pass == 0 && i&1 != 0 {
			shift = 4
		}
		for j := range w {
			var a, b int64
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					var weight int64
					if pass == 0 {
						if (i+dy)&1 != 0 {
							weight = 5
							if dx == 0 {
								weight = 6
							}
						}
					} else {
						weight = 3
						if dx == 0 || dy == 0 {
							weight = 4
						}
					}
					a += weight * A[i+dy+1][j+dx+1]
					b += weight * B[i+dy+1][j+dx+1]
				}
			}
			v := a*int64(cdef.pix[(y+i)*cdef.stride+x+j]) + b
			F[i][j] = refRound2(v, sgrprojSgrBits+shift-sgrprojRstBits)
		}
	}
	return F
}

// wiener is the Wiener filter process of Section 7.17.4.
func (r *refLR) wiener(p int, u *lrUnit, x, y, w, h int) {
	bd := r.f.bitDepth
	round0, round1 := 3, 11
	if bd == 12 {
		round0, round1 = 5, 9
	}
	coeff := func(c [wienerCoeffs]int8) [7]int64 {
		var filter [7]int64
		filter[3] = 128
		for i := range 3 {
			filter[i], filter[6-i] = int64(c[i]), int64(c[i])
			filter[3] -= 2 * int64(c[i])
		}
		return filter
	}
	vfilter, hfilter := coeff(u.wiener[0]), coeff(u.wiener[1])
	offset := int64(1) << (bd + 7 - round0 - 1)
	limit := int64(1)<<(bd+1+7-round0) - 1
	inter := make([][]int64, h+6)
	for rr := range h + 6 {
		inter[rr] = make([]int64, w)
		for c := range w {
			var s int64
			for t := range 7 {
				s += hfilter[t] * r.sample(p, x+c+t-3, y+rr-3)
			}
			v := refRound2(s, round0)
			inter[rr][c] = max(-offset, min(limit-offset, v))
		}
	}
	for rr := range h {
		for c := range w {
			var s int64
			for t := range 7 {
				s += vfilter[t] * inter[rr+t][c]
			}
			r.out[p].pix[(y+rr)*r.out[p].stride+x+c] = r.clip1(refRound2(s, round1))
		}
	}
}

// lrTestFrame returns the state of a frame of w × h samples, at
// bitDepth, of one plane if mono is set and of three in 4:2:0
// otherwise, whose lr_params() are those of restorationHeader for
// types, shift and uvShift, and whose restoration units are chosen at
// random with r, of any type, in a plane whose type is not RESTORE_NONE.
// It returns too a frame of the same size to stand for
// UpscaledCurrFrame. The samples of both are chosen at random with r,
// each frame from a different distribution: uniform over the range of
// the samples, its extremes only, or a smooth gradient with noise.
func lrTestFrame(r *rand.Rand, w, h int, mono bool, bitDepth int, types [3]RestorationType, shift, uvShift int) (*frameState, [3]plane) {
	f := &frameState{
		hdr:       &FrameHeader{FrameWidth: w, UpscaledWidth: w, FrameHeight: h},
		numPlanes: 3, bitDepth: bitDepth, subX: 1, subY: 1,
	}
	if mono {
		f.numPlanes, types[1], types[2] = 1, RestoreNone, RestoreNone
	}
	restorationHeader(types, shift, uvShift)(f.hdr)
	f.initRestoration()
	for p := range f.numPlanes {
		for i := range f.lr[p].units {
			f.lr[p].units[i] = randomLRUnit(r, RestoreSwitchable)
		}
	}
	maxV := 1<<bitDepth - 1
	var curr [3]plane
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		pw, ph := (w+subX)>>subX, (h+subY)>>subY
		stride := pw + r.IntN(5)
		for _, pl := range []*plane{&f.cur[p], &curr[p]} {
			*pl = plane{pix: make([]uint16, stride*ph), stride: stride}
			kind := r.IntN(3)
			for y := range ph {
				for x := range pw {
					var v int
					switch kind {
					case 0:
						v = r.IntN(maxV + 1)
					case 1:
						v = maxV * r.IntN(2)
					default:
						v = (x*7+y*5)<<(bitDepth-8) + r.IntN(1<<(bitDepth-4)) - 1<<(bitDepth-5)
					}
					pl.pix[y*stride+x] = uint16(max(0, min(maxV, v)))
				}
			}
		}
	}
	return f, curr
}

// TestLoopRestoreReference checks loopRestore against refLoopRestore,
// the process of Section 7.17 transcribed block by block, on frames of
// sizes from 1 × 1 to several stripes and units in each direction, in
// 4:2:0 and monochrome, at 8, 10 and 12 bits, with each
// LoopRestorationSize, chroma units of half the size of luma ones, and
// random units, samples and UpscaledCurrFrame, which the filters read
// above and below each stripe.
func TestLoopRestoreReference(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	all := []RestorationType{RestoreWiener, RestoreSgrproj, RestoreSwitchable}
	for _, sz := range [][2]int{{1, 1}, {3, 5}, {17, 13}, {64, 64}, {70, 130}, {130, 70}, {300, 200}, {513, 77}} {
		for _, mono := range []bool{false, true} {
			for _, bitDepth := range []int{8, 10, 12} {
				for shift := range 3 {
					name := fmt.Sprintf("%dx%d/mono=%v/%d-bit/%d", sz[0], sz[1], mono, bitDepth, restorationTileSizeMax>>(2-shift))
					t.Run(name, func(t *testing.T) {
						for range 3 {
							types := [3]RestorationType{all[r.IntN(3)], all[r.IntN(3)], all[r.IntN(3)]}
							if r.IntN(4) == 0 {
								types[r.IntN(3)] = RestoreNone
							}
							f, curr := lrTestFrame(r, sz[0], sz[1], mono, bitDepth, types, shift, r.IntN(2))
							cdef := f.cur
							for p := range f.numPlanes {
								cdef[p].pix = slices.Clone(f.cur[p].pix)
							}
							want := refLoopRestore(f, &cdef, &curr)
							f.loopRestore(&curr)
							for p := range f.numPlanes {
								subX, subY := f.planeSubsampling(p)
								for y := range (sz[1] + subY) >> subY {
									for x := range (sz[0] + subX) >> subX {
										if g, w := f.cur[p].pix[y*f.cur[p].stride+x], want[p].pix[y*want[p].stride+x]; g != w {
											t.Fatalf("types %v: plane %d sample (%d, %d) is %d, want %d", types, p, x, y, g, w)
										}
									}
								}
							}
						}
					})
				}
			}
		}
	}
}

// TestLoopRestoreValues checks the filters of loop restoration against
// values worked out by hand from Section 7.17 on a flat plane. A Wiener
// filter has unit DC gain: the horizontal pass gives 128c >> 3 = 16c
// and the vertical 2048c >> 11 = c, so that it leaves every sample as
// it is. For 8-bit samples of 100 and set 0, the first box filter, of
// radius 2 and eps 12, gives A of 1 and B of Round2( 255 · 2500 · 164,
// 12 ) = 25524 everywhere, so that F is Round2( 32 · 100 + 32 · 25524,
// 9 ) = 1602 in the even rows and Round2( 16 · 100 + 16 · 25524, 8 ) =
// 1602 in the odd too; the second, of radius 1 and eps 4, gives B of
// Round2( 255 · 900 · 455, 12 ) = 25494 and F of Round2( 32 · 100 + 32
// · 25494, 9 ) = 1600.
func TestLoopRestoreValues(t *testing.T) {
	for _, bitDepth := range []int{8, 10, 12} {
		maxV := 1<<bitDepth - 1
		for _, c := range []int{0, 1, 100, maxV / 2, maxV} {
			f, curr := lrTestFrame(rand.New(rand.NewPCG(3, 4)), 40, 90, true, bitDepth, [3]RestorationType{RestoreWiener}, 0, 0)
			for _, pl := range []*plane{&f.cur[0], &curr[0]} {
				for i := range pl.pix {
					pl.pix[i] = uint16(c)
				}
			}
			for i := range f.lr[0].units {
				f.lr[0].units[i].typ = RestoreWiener
			}
			f.loopRestore(&curr)
			for y := range 90 {
				for x := range 40 {
					if v := f.cur[0].pix[y*f.cur[0].stride+x]; int(v) != c {
						t.Fatalf("%d-bit Wiener filter of a flat plane of %d: sample (%d, %d) is %d", bitDepth, c, x, y, v)
					}
				}
			}
		}
	}
	var s lrScratch
	w, h := 6, 4
	sw := w + 2*lrPad
	s.src = make([]int32, sw*(h+2*lrPad))
	for i := range s.src {
		s.src[i] = 100
	}
	f := &frameState{bitDepth: 8}
	f.boxFilter(w, h, sgrParams[0][0], sgrParams[0][1], 0, &s)
	f.boxFilter(w, h, sgrParams[0][2], sgrParams[0][3], 1, &s)
	for i := range h {
		for j := range w {
			if g := s.flt[0][i*w+j]; g != 1602 {
				t.Errorf("first box filter at (%d, %d): %d, want 1602", j, i, g)
			}
			if g := s.flt[1][i*w+j]; g != 1600 {
				t.Errorf("second box filter at (%d, %d): %d, want 1600", j, i, g)
			}
		}
	}
}

// TestLRUnitsCoverFrame checks that read_lr(), as lrUnitsIn gives its
// units, codes each restoration unit of each plane exactly once over the
// superblocks of the tiles of a frame, at each unit size, with 64 × 64
// and 128 × 128 superblocks, with and without superres, whose units it
// counts in the upscaled frame, and with tiles.
func TestLRUnitsCoverFrame(t *testing.T) {
	for _, sz := range [][2]int{{1, 1}, {17, 13}, {100, 60}, {255, 136}, {640, 330}, {1000, 600}} {
		for _, sb128 := range []bool{false, true} {
			for _, denom := range []int{superresNum, 9, 13, 16} {
				for shift := range 3 {
					if sb128 && shift == 0 {
						continue
					}
					for uvShift := range 2 {
						for tiles := range 3 {
							seq := encoderSequence(&source{width: sz[0], height: sz[1], numPlanes: 3})
							seq.Use128x128Superblock, seq.EnableRestoration = sb128, true
							seq.EnableSuperres = denom != superresNum
							h := encoderFrameHeader(seq, testBaseQIdx, tiles, tiles/2, denom)
							restorationHeader([3]RestorationType{RestoreWiener, RestoreSgrproj, RestoreSwitchable}, shift, uvShift)(h)
							f := newFrameState(seq, h)
							seen := [3][]int{}
							for p := range 3 {
								seen[p] = make([]int, len(f.lr[p].units))
							}
							ti := &h.TileInfo
							for tr := range ti.TileRows {
								for tc := range ti.TileCols {
									for r := ti.MiRowStarts[tr]; r < ti.MiRowStarts[tr+1]; r += f.sbSize4 {
										for c := ti.MiColStarts[tc]; c < ti.MiColStarts[tc+1]; c += f.sbSize4 {
											for p := range 3 {
												r0, r1, c0, c1 := f.lrUnitsIn(p, r, c)
												for row := r0; row < r1; row++ {
													for col := c0; col < c1; col++ {
														seen[p][row*f.lr[p].cols+col]++
													}
												}
											}
										}
									}
								}
							}
							for p := range 3 {
								for i, n := range seen[p] {
									if n != 1 {
										t.Fatalf("%dx%d, 128x128 %v, denom %d, unit size %d, plane %d: unit %d of %d × %d coded %d times",
											sz[0], sz[1], sb128, denom, f.lr[p].unitSize, p, i, f.lr[p].cols, f.lr[p].rows, n)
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

// TestSubexpRef writes with signedSubexpRef every value of each range
// that read_lr_unit() codes, against every reference in it, and checks
// that the reading direction reads them back, and that it reads values
// in the range from any data.
func TestSubexpRef(t *testing.T) {
	type rng struct{ low, high, k int }
	var ranges []rng
	for j := range wienerCoeffs {
		ranges = append(ranges, rng{wienerTapsMin[j], wienerTapsMax[j] + 1, wienerTapsK[j]})
	}
	for i := range 2 {
		ranges = append(ranges, rng{sgrprojXqdMin[i], sgrprojXqdMax[i] + 1, sgrprojPrjSubexpK})
	}
	w := &tileCoder{enc: &symbolEncoder{}}
	w.enc.init(false)
	var want []int
	for _, g := range ranges {
		for ref := g.low; ref < g.high; ref++ {
			for v := g.low; v < g.high; v++ {
				if got := w.signedSubexpRef(g.low, g.high, g.k, ref, v); got != v {
					t.Fatalf("writing %d in [%d, %d) against %d returned %d", v, g.low, g.high, ref, got)
				}
				want = append(want, v)
			}
		}
	}
	rd := &tileCoder{dec: &symbolDecoder{}}
	rd.dec.init(w.enc.finish(), false)
	i := 0
	for _, g := range ranges {
		for ref := g.low; ref < g.high; ref++ {
			for range g.high - g.low {
				if got := rd.signedSubexpRef(g.low, g.high, g.k, ref, 0); got != want[i] {
					t.Fatalf("read %d in [%d, %d) against %d, want %d", got, g.low, g.high, ref, want[i])
				}
				i++
			}
		}
	}
	r := rand.New(rand.NewPCG(5, 6))
	data := make([]byte, 4096)
	for i := range data {
		data[i] = byte(r.Uint32())
	}
	rd.dec.init(data, false)
	for range 20000 {
		g := ranges[r.IntN(len(ranges))]
		ref := g.low + r.IntN(g.high-g.low)
		if v := rd.signedSubexpRef(g.low, g.high, g.k, ref, 0); v < g.low || v >= g.high {
			t.Fatalf("read %d in [%d, %d) against %d", v, g.low, g.high, ref)
		}
	}
}

// TestReadLRUnits checks that the reading direction of read_lr() reads
// back every restoration unit that the writing direction wrote, with
// the coefficients that the syntax derives set as the writing direction
// sets them, in frames with each FrameRestorationType, with superres,
// with tiles and with 128 × 128 superblocks, that it counts the units of
// each filter, and that the units use both filters, in luma and in
// chroma, over all the frames.
func TestReadLRUnits(t *testing.T) {
	img := toYCbCr420(imagetest.Corpus()[1].Image)
	types := [3]RestorationType{RestoreSwitchable, RestoreWiener, RestoreSgrproj}
	var counts [3][3]int
	for _, tc := range []struct {
		name   string
		params encodeParams
	}{
		{"switchable", encodeParams{header: restorationHeader(types, 0, 1)}},
		{"superres", encodeParams{superresDenom: 11, header: restorationHeader(types, 1, 0)}},
		{"tiles", encodeParams{tileColsLog2: 2, tileRowsLog2: 1, header: restorationHeader(types, 0, 1)}},
		{"sb128", encodeParams{sb128: true, superresDenom: 15, tileColsLog2: 1, header: restorationHeader(types, 1, 1)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.params
			p.baseQIdx = testBaseQIdx
			var wrote *frameState
			p.restoration = func(f *frameState) {
				randomUnits(7)(f)
				wrote = f
			}
			p.choose = func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(1, 1))} }
			e, err := encode(img, p)
			if err != nil {
				t.Fatal(err)
			}
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			var u intraToolUse
			fr := tu.Frames[0]
			f, err := decodeTilesWith(tu.Sequence, fr.Header, fr.Tiles, func(t *tileCoder) { t.uses = &u })
			if err != nil {
				t.Fatal(err)
			}
			var wiener, sgrproj int
			for p := range 3 {
				got, want := f.lr[p], wrote.lr[p]
				if got.rows != want.rows || got.cols != want.cols || got.unitSize != want.unitSize || len(got.units) != len(want.units) {
					t.Fatalf("plane %d: %d × %d units of %d, want %d × %d of %d", p, got.cols, got.rows, got.unitSize, want.cols, want.rows, want.unitSize)
				}
				for i, unit := range got.units {
					if coded := codedLRUnit(want.units[i]); unit != coded {
						t.Fatalf("plane %d: read unit %d %+v, want %+v", p, i, unit, coded)
					}
					counts[p][unit.typ]++
					wiener += b2i(unit.typ == RestoreWiener)
					sgrproj += b2i(unit.typ == RestoreSgrproj)
				}
			}
			if u.wiener != wiener || u.sgrproj != sgrproj {
				t.Errorf("counted %d Wiener and %d self guided units, want %d and %d", u.wiener, u.sgrproj, wiener, sgrproj)
			}
		})
	}
	t.Logf("units by plane and type: %v", counts)
	if counts[0][RestoreWiener] == 0 || counts[0][RestoreSgrproj] == 0 || counts[1][RestoreWiener] == 0 || counts[2][RestoreSgrproj] == 0 {
		t.Errorf("units by plane and type %v; want both filters in luma and each in chroma", counts)
	}
}

// codedLRUnit returns the unit u with only what read_lr_unit() codes for
// it, the fields of the filter of its type, and the rest zero, as the
// reading direction leaves them.
func codedLRUnit(u lrUnit) lrUnit {
	c := lrUnit{typ: u.typ}
	switch u.typ {
	case RestoreWiener:
		c.wiener = u.wiener
	case RestoreSgrproj:
		c.sgrSet, c.sgrXqd = u.sgrSet, u.sgrXqd
	}
	return c
}
