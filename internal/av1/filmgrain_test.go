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
	"reflect"
	"slices"
	"testing"
)

// testFilmGrain returns film grain parameters of a 4:2:0 frame that code
// every syntax element of film_grain_params() but update_grain and
// film_grain_params_ref_idx, with the most points and coefficients.
func testFilmGrain() FilmGrainParams {
	g := FilmGrainParams{
		ApplyGrain: true, GrainSeed: 0xbeef, UpdateGrain: true,
		NumYPoints: maxYPoints, NumCbPoints: maxChromaPoints, NumCrPoints: maxChromaPoints,
		ScalingShift: 10, ARCoeffLag: 3, ARCoeffShift: 8, GrainScaleShift: 1,
		CbMult: 100, CbLumaMult: 200, CbOffset: 300, CrMult: 7, CrLumaMult: 255, CrOffset: 1,
		OverlapFlag: true, ClipToRestrictedRange: true,
	}
	for i := range maxYPoints {
		g.PointYValue[i], g.PointYScaling[i] = uint8(18*i+3), uint8(255-9*i)
	}
	for i := range maxChromaPoints {
		g.PointCbValue[i], g.PointCbScaling[i] = uint8(25*i), uint8(20*i)
		g.PointCrValue[i], g.PointCrScaling[i] = uint8(25*i+20), uint8(i)
	}
	for i := range g.ARCoeffsY {
		g.ARCoeffsY[i] = int8(11*i - 128)
	}
	for i := range g.ARCoeffsCb {
		g.ARCoeffsCb[i], g.ARCoeffsCr[i] = int8(127-10*i), int8(i-12)
	}
	return g
}

// TestFilmGrainInterFrame checks the syntax that only an inter frame
// reads, update_grain and film_grain_params_ref_idx, which
// ParseFrameHeader does not reach yet, and load_grain_params().
func TestFilmGrainInterFrame(t *testing.T) {
	c := &ColorConfig{BitDepth: 8, SubsamplingX: true, SubsamplingY: true}
	full := testFilmGrain()
	for _, g := range []FilmGrainParams{
		{ApplyGrain: true, GrainSeed: 0x1234, RefIdx: 5},
		{ApplyGrain: true, GrainSeed: 0x1234, RefIdx: 7},
		full,
		{},
	} {
		var w bitWriter
		g.write(&w, c, InterFrame)
		w.trailingBits()
		r := &bitReader{data: w.buf}
		var got FilmGrainParams
		if err := got.parse(r, c, InterFrame); err != nil || !r.trailingBits() || r.overrun || got != g {
			t.Errorf("read %+v, %v; want %+v", got, err, g)
		}
	}
	g := FilmGrainParams{ApplyGrain: true, GrainSeed: 0x1234, RefIdx: 5}
	g.load(&full)
	want := full
	want.GrainSeed = 0x1234
	if g != want {
		t.Errorf("load_grain_params() gave %+v, want %+v", g, want)
	}
}

// TestSynthesizeGrain checks synthesizeGrain against refSynthesizeGrain
// for parameters chosen at random, in each of fuzzFormats at 8, 10 and
// 12 bits, on planes of sizes around the 32 × 32 blocks of grain and the
// stripes of 32 rows.
func TestSynthesizeGrain(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i, c := range fuzzFormats {
		for _, bitDepth := range []int{8, 10, 12} {
			for _, size := range [][2]int{{1, 1}, {2, 3}, {31, 33}, {32, 32}, {65, 97}, {130, 70}} {
				for seed := range uint64(4) {
					t.Run(fmt.Sprintf("format%d/%d-bit/%dx%d/seed%d", i, bitDepth, size[0], size[1], seed), func(t *testing.T) {
						data := make([]byte, 200)
						for j := range data {
							data[j] = byte(r.Uint32())
						}
						g := fuzzFilmGrain(data, &c)
						checkGrain(t, g, &c, fuzzGrainPlanes(&c, size[0], size[1], bitDepth, seed))
					})
				}
			}
		}
	}
}

// TestSynthesizeGrainEffect checks that grain changes only the planes
// with points of their own or chroma scaled from luma, within the range
// that clip_to_restricted_range sets.
func TestSynthesizeGrainEffect(t *testing.T) {
	c := &ColorConfig{BitDepth: 10, SubsamplingX: true, SubsamplingY: true}
	in := fuzzGrainPlanes(c, 100, 60, 10, 3)
	for _, tc := range []struct {
		name                         string
		mutate                       func(g *FilmGrainParams)
		luma, chroma                 bool
		minValue, maxLuma, maxChroma uint16
	}{
		{"every plane", func(*FilmGrainParams) {}, true, true, 16 << 2, 235 << 2, 240 << 2},
		{"full range", func(g *FilmGrainParams) { g.ClipToRestrictedRange = false }, true, true, 0, 1023, 1023},
		{"no points", func(g *FilmGrainParams) {
			g.NumYPoints, g.NumCbPoints, g.NumCrPoints, g.ClipToRestrictedRange = 0, 0, 0, false
		}, false, false, 0, 1023, 1023},
		{"chroma scaled from luma", func(g *FilmGrainParams) {
			g.NumCbPoints, g.NumCrPoints, g.ChromaScalingFromLuma = 0, 0, true
		}, true, true, 16 << 2, 235 << 2, 240 << 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := testFilmGrain()
			g.ARCoeffsY, g.ARCoeffsCb, g.ARCoeffsCr = [maxARCoeffsY]int8{}, [maxARCoeffsUV]int8{}, [maxARCoeffsUV]int8{}
			tc.mutate(&g)
			out := synthesizeGrain(&g, c, in)
			cw := (in.Width + 1) / 2
			for _, p := range []struct {
				name               string
				got, src           []uint16
				gStride, srcStride int
				width, height      int
				changes            bool
				minValue, maxValue uint16
			}{
				{"luma", out.Y, in.Y, out.YStride, in.YStride, in.Width, in.Height, tc.luma, tc.minValue, tc.maxLuma},
				{"Cb", out.Cb, in.Cb, out.CStride, in.CStride, cw, (in.Height + 1) / 2, tc.chroma, tc.minValue, tc.maxChroma},
				{"Cr", out.Cr, in.Cr, out.CStride, in.CStride, cw, (in.Height + 1) / 2, tc.chroma, tc.minValue, tc.maxChroma},
			} {
				var changed bool
				for y := range p.height {
					row, src := p.got[y*p.gStride:][:p.width], p.src[y*p.srcStride:][:p.width]
					changed = changed || !slices.Equal(row, src)
					if !p.changes {
						continue
					}
					if lo, hi := slices.Min(row), slices.Max(row); lo < p.minValue || hi > p.maxValue {
						t.Fatalf("%s row %d from %d to %d, outside %d to %d", p.name, y, lo, hi, p.minValue, p.maxValue)
					}
				}
				if changed != p.changes {
					t.Errorf("%s changed %v, want %v", p.name, changed, p.changes)
				}
			}
		})
	}
}

// TestFrameOutput checks that the output process adds grain to a copy of
// CurrFrame, which the reference frame update process saves, and not to
// CurrFrame itself.
func TestFrameOutput(t *testing.T) {
	seq := withSeq(70, 40, func(s *SequenceHeader) { s.FilmGrainParamsPresent = true })
	hdr := keyFrame(seq, 100)
	hdr.FilmGrain = testFilmGrain()
	derive(seq, hdr)
	f := newFrameState(seq, hdr)
	for p := range f.numPlanes {
		for i := range f.cur[p].pix {
			f.cur[p].pix[i] = uint16(i * 7 % 256)
		}
	}
	cur := f.planes(hdr.UpscaledWidth, hdr.FrameHeight)
	before := slices.Clone(cur.Y)
	out := f.output()
	if !slices.Equal(f.cur[0].pix, before) {
		t.Fatal("the output process changed CurrFrame")
	}
	if want := synthesizeGrain(&hdr.FilmGrain, &seq.ColorConfig, cur); !reflect.DeepEqual(out, want) {
		t.Error("the output process did not add the frame's grain")
	}
	hdr.FilmGrain.ApplyGrain = false
	if out := f.output(); &out.Y[0] != &f.cur[0].pix[0] {
		t.Error("the output process copied a frame that applies no grain")
	}
}
