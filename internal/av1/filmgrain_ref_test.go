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

// refAddNoise is the add noise synthesis process of Section 7.18.3.5 as
// the specification writes it, with noiseStripe and noiseImage whole and
// OutY, OutU and OutV modified in place, for the tests to compare
// synthesizeGrain with, which makes one stripe of noise at a time and
// writes new planes. It takes the grain templates and the scaling lookup
// tables from s, whose generate grain and scaling lookup initialization
// processes are written as the specification writes them, and returns
// copies of the planes in modified, at a stride of their width.
func refAddNoise(s *grainSynthesis, in *ycbcr.Planes, identity bool) *ycbcr.Planes {
	g := s.g
	w, h, subX, subY := in.Width, in.Height, s.subX, s.subY
	cw, ch := (w+subX)>>subX, (h+subY)>>subY
	outY := make([][]int, h)
	for y := range outY {
		outY[y] = make([]int, w)
		for x := range w {
			outY[y][x] = int(in.Y[y*in.YStride+x])
		}
	}
	var outU, outV [][]int
	if s.numPlanes > 1 {
		outU, outV = make([][]int, ch), make([][]int, ch)
		for y := range ch {
			outU[y], outV[y] = make([]int, cw), make([]int, cw)
			for x := range cw {
				outU[y][x], outV[y][x] = int(in.Cb[y*in.CStride+x]), int(in.Cr[y*in.CStride+x])
			}
		}
	}
	round2 := func(x, n int) int {
		if n == 0 {
			return x
		}
		return (x + 1<<(n-1)) >> n
	}
	clip3 := func(lo, hi, x int) int { return max(lo, min(hi, x)) }
	grainMin, grainMax := int(s.grainMin), int(s.grainMax)
	bitDepth := s.bitDepth

	// noiseStripe[ lumaNum ][ plane ], each row wide enough for the
	// samples that the blocks write past the width.
	numStripes := ((h+1)/2 + 15) / 16
	stripeW := ((w+1)/2+15)/16*32 + 34
	noiseStripe := make([][3][][]int, numStripes)
	lumaNum := 0
	for y := 0; y < (h+1)/2; y += 16 {
		for plane := range s.numPlanes {
			rows := make([][]int, 34)
			for i := range rows {
				rows[i] = make([]int, stripeW)
			}
			noiseStripe[lumaNum][plane] = rows
		}
		s.random = g.GrainSeed
		s.random ^= uint16(((lumaNum*37 + 178) & 255) << 8)
		s.random ^= uint16((lumaNum*173 + 105) & 255)
		for x := 0; x < (w+1)/2; x += 16 {
			rand := s.getRandomNumber(8)
			offsetX := rand >> 4
			offsetY := rand & 15
			for plane := range s.numPlanes {
				planeSubX, planeSubY := 0, 0
				if plane > 0 {
					planeSubX, planeSubY = subX, subY
				}
				planeOffsetX := 9 + offsetX*2
				if planeSubX != 0 {
					planeOffsetX = 6 + offsetX
				}
				planeOffsetY := 9 + offsetY*2
				if planeSubY != 0 {
					planeOffsetY = 6 + offsetY
				}
				for i := 0; i < 34>>planeSubY; i++ {
					for j := 0; j < 34>>planeSubX; j++ {
						g := int(s.grain[plane][planeOffsetY+i][planeOffsetX+j])
						if planeSubX == 0 {
							if j < 2 && s.g.OverlapFlag && x > 0 {
								old := noiseStripe[lumaNum][plane][i][x*2+j]
								if j == 0 {
									g = old*27 + g*17
								} else {
									g = old*17 + g*27
								}
								g = clip3(grainMin, grainMax, round2(g, 5))
							}
							noiseStripe[lumaNum][plane][i][x*2+j] = g
						} else {
							if j == 0 && s.g.OverlapFlag && x > 0 {
								old := noiseStripe[lumaNum][plane][i][x+j]
								g = old*23 + g*22
								g = clip3(grainMin, grainMax, round2(g, 5))
							}
							noiseStripe[lumaNum][plane][i][x+j] = g
						}
					}
				}
			}
		}
		lumaNum++
	}

	var noiseImage [3][][]int
	for plane := range s.numPlanes {
		planeSubX, planeSubY := 0, 0
		if plane > 0 {
			planeSubX, planeSubY = subX, subY
		}
		noiseImage[plane] = make([][]int, (h+planeSubY)>>planeSubY)
		for y := 0; y < (h+planeSubY)>>planeSubY; y++ {
			lumaNum := y >> (5 - planeSubY)
			i := y - lumaNum<<(5-planeSubY)
			noiseImage[plane][y] = make([]int, (w+planeSubX)>>planeSubX)
			for x := 0; x < (w+planeSubX)>>planeSubX; x++ {
				g := noiseStripe[lumaNum][plane][i][x]
				if planeSubY == 0 {
					if i < 2 && lumaNum > 0 && s.g.OverlapFlag {
						old := noiseStripe[lumaNum-1][plane][i+32][x]
						if i == 0 {
							g = old*27 + g*17
						} else {
							g = old*17 + g*27
						}
						g = clip3(grainMin, grainMax, round2(g, 5))
					}
				} else {
					if i < 1 && lumaNum > 0 && s.g.OverlapFlag {
						old := noiseStripe[lumaNum-1][plane][i+16][x]
						g = old*23 + g*22
						g = clip3(grainMin, grainMax, round2(g, 5))
					}
				}
				noiseImage[plane][y][x] = g
			}
		}
	}

	var minValue, maxLuma, maxChroma int
	if g.ClipToRestrictedRange {
		minValue = 16 << (bitDepth - 8)
		maxLuma = 235 << (bitDepth - 8)
		if identity {
			maxChroma = maxLuma
		} else {
			maxChroma = 240 << (bitDepth - 8)
		}
	} else {
		minValue = 0
		maxLuma = (256 << (bitDepth - 8)) - 1
		maxChroma = maxLuma
	}
	scaleLUT := func(plane, index int) int { return int(s.scaleLUT(plane, int32(index))) }
	clip1 := func(x int) int { return clip3(0, 1<<bitDepth-1, x) }
	scalingShift := g.ScalingShift
	if s.numPlanes > 1 {
		for y := 0; y < (h+subY)>>subY; y++ {
			for x := 0; x < (w+subX)>>subX; x++ {
				lumaX := x << subX
				lumaY := y << subY
				lumaNextX := min(lumaX+1, w-1)
				var averageLuma int
				if subX != 0 {
					averageLuma = round2(outY[lumaY][lumaX]+outY[lumaY][lumaNextX], 1)
				} else {
					averageLuma = outY[lumaY][lumaX]
				}
				if g.NumCbPoints > 0 || g.ChromaScalingFromLuma {
					orig := outU[y][x]
					var merged int
					if g.ChromaScalingFromLuma {
						merged = averageLuma
					} else {
						combined := averageLuma*(int(g.CbLumaMult)-128) + orig*(int(g.CbMult)-128)
						merged = clip1((combined >> 6) + ((int(g.CbOffset) - 256) << (bitDepth - 8)))
					}
					noise := noiseImage[1][y][x]
					noise = round2(scaleLUT(1, merged)*noise, scalingShift)
					outU[y][x] = clip3(minValue, maxChroma, orig+noise)
				}
				if g.NumCrPoints > 0 || g.ChromaScalingFromLuma {
					orig := outV[y][x]
					var merged int
					if g.ChromaScalingFromLuma {
						merged = averageLuma
					} else {
						combined := averageLuma*(int(g.CrLumaMult)-128) + orig*(int(g.CrMult)-128)
						merged = clip1((combined >> 6) + ((int(g.CrOffset) - 256) << (bitDepth - 8)))
					}
					noise := noiseImage[2][y][x]
					noise = round2(scaleLUT(2, merged)*noise, scalingShift)
					outV[y][x] = clip3(minValue, maxChroma, orig+noise)
				}
			}
		}
	}
	for y := range h {
		for x := range w {
			orig := outY[y][x]
			noise := noiseImage[0][y][x]
			noise = round2(scaleLUT(0, orig)*noise, scalingShift)
			if g.NumYPoints > 0 {
				outY[y][x] = clip3(minValue, maxLuma, orig+noise)
			}
		}
	}

	out := &ycbcr.Planes{
		Width: w, Height: h, BitDepth: in.BitDepth, Monochrome: in.Monochrome,
		SubsamplingX: in.SubsamplingX, SubsamplingY: in.SubsamplingY,
		Y: make([]uint16, w*h), YStride: w,
	}
	for y := range h {
		for x := range w {
			out.Y[y*w+x] = uint16(outY[y][x])
		}
	}
	if s.numPlanes > 1 {
		out.Cb, out.Cr, out.CStride = make([]uint16, cw*ch), make([]uint16, cw*ch), cw
		for y := range ch {
			for x := range cw {
				out.Cb[y*cw+x], out.Cr[y*cw+x] = uint16(outU[y][x]), uint16(outV[y][x])
			}
		}
	}
	return out
}

// refSynthesizeGrain is synthesizeGrain with the add noise synthesis
// process of refAddNoise.
func refSynthesizeGrain(g *FilmGrainParams, c *ColorConfig, in *ycbcr.Planes) *ycbcr.Planes {
	return refAddNoise(newGrainSynthesis(g, c, in.BitDepth), in, c.MatrixCoefficients == mcIdentity)
}
