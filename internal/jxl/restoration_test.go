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

package jxl

import (
	"fmt"
	"math"
	"math/rand/v2"
	"testing"
)

// randomPlanes returns three channels of w × h random samples in [0,
// 1), as float32 and as the same values in float64.
func randomPlanes(rng *rand.Rand, w, h int) ([3]Plane, refChannels) {
	var ch [3]Plane
	ref := refChannels{w: w, h: h}
	for c := range ch {
		ch[c] = Plane{Width: w, Height: h, Pix: make([]float32, w*h)}
		ref.pix[c] = make([]float64, w*h)
		for i := range ch[c].Pix {
			v := rng.Float32()
			ch[c].Pix[i] = v
			ref.pix[c][i] = float64(v)
		}
	}
	return ch, ref
}

// randomInvSigma returns epfInvSigmaNum divided by a sigma for each 8×8
// block of w × h samples, from sigmas of 0.1, which is too small to
// filter, to 4, none of them near the smallest that filters, and the
// number of blocks across.
func randomInvSigma(rng *rand.Rand, w, h int) ([]float32, int) {
	bx, by := (w+7)/8, (h+7)/8
	sigmas := []float32{0.1, 0.5, 1, 2, 4}
	inv := make([]float32, bx*by)
	for i := range inv {
		inv[i] = epfInvSigmaNum / sigmas[rng.IntN(len(sigmas))]
	}
	return inv, bx
}

// TestRestore applies the restoration filters to random channels of
// sizes that mirror the edges more than once, fit in one block or span
// several, with the default parameters and custom ones, each filter
// alone and both, and compares them with the plain model of
// refRestore: no sample may differ by more than 10^-5, about 100 times
// the rounding of float32 near 1.
func TestRestore(t *testing.T) {
	def := defaultRestorationFilter()
	custom := def
	custom.GaborishWeights = [3][2]float32{{0.2, 0.05}, {0.1, -0.02}, {0.3, 0.1}}
	custom.EPFChannelScale = [3]float32{10, 2, 0.5}
	custom.EPFPass0SigmaScale = 0.5
	custom.EPFPass2SigmaScale = 3
	custom.EPFBorderSADMul = 0.25
	filters := map[string]RestorationFilter{}
	for _, base := range []struct {
		name string
		f    RestorationFilter
	}{{"default", def}, {"custom", custom}} {
		for _, gab := range []bool{false, true} {
			for iters := range uint32(4) {
				if !gab && iters == 0 {
					continue
				}
				f := base.f
				f.Gaborish, f.EPFIterations = gab, iters
				filters[fmt.Sprintf("%s/gaborish=%v/epf=%d", base.name, gab, iters)] = f
			}
		}
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, size := range [][2]int{{1, 1}, {2, 3}, {5, 1}, {8, 8}, {17, 11}, {24, 20}} {
		for name, f := range filters {
			t.Run(fmt.Sprintf("%dx%d/%s", size[0], size[1], name), func(t *testing.T) {
				ch, ref := randomPlanes(rng, size[0], size[1])
				inv, bx := randomInvSigma(rng, size[0], size[1])
				restore(&ch, &f, inv, bx)
				want := refRestore(ref, &f, inv, bx)
				for c := range ch {
					for i, v := range ch[c].Pix {
						if d := math.Abs(float64(v) - want.pix[c][i]); d > 1e-5 {
							t.Fatalf("channel %d at %d, %d: %g, want %g", c, i%size[0], i/size[0], v, want.pix[c][i])
						}
					}
				}
			})
		}
	}
}

// TestEPFInvSigma computes the sigma of the blocks of a VarDCT frame of
// two LF groups from the quantisation of their varblocks and their
// sharpness, with a custom quantisation multiplier and sharpness
// factors, and checks it against the formula in float64. A sharpness
// whose factor is 0 or negative gives the smallest sigma, which is not
// filtered.
func TestEPFInvSigma(t *testing.T) {
	f := defaultRestorationFilter()
	f.EPFQuantMul = 0.75
	f.EPFSharpness = [8]float32{0, 0.25, 0.5, 1, 2, 3, 4, -1}
	fr := &Frame{Header: FrameHeader{Filter: f}, Dimensions: FrameDimensions{BlocksX: 4, BlocksY: 2}}
	lf := &LF{
		Groups: []LFGroup{
			{
				X0: 0, Y0: 0, Width: 2, Height: 2,
				Varblocks: []Varblock{{X: 0, Y: 0, Type: DCT16, Quant: 5}},
				Sharpness: []uint8{1, 2, 3, 0},
			},
			{
				X0: 2, Y0: 0, Width: 2, Height: 2,
				Varblocks: []Varblock{
					{X: 2, Y: 0, Type: DCT8, Quant: 1},
					{X: 3, Y: 0, Type: DCT8, Quant: 256},
					{X: 2, Y: 1, Type: DCT8x16, Quant: 40},
				},
				Sharpness: []uint8{4, 5, 6, 7},
			},
		},
	}
	lf.quant = quantizer{globalScale: 20000}
	got := lf.epfInvSigma(fr)
	scale := 20000.0 / 65536
	for _, tt := range []struct {
		x, y      int
		quant     float64
		sharpness int
	}{
		{0, 0, 5, 1}, {1, 0, 5, 2}, {0, 1, 5, 3}, {1, 1, 5, 0},
		{2, 0, 1, 4}, {3, 0, 256, 5}, {2, 1, 40, 6}, {3, 1, 40, 7},
	} {
		v := got[tt.y*4+tt.x]
		sigma := float64(f.EPFQuantMul) * float64(f.EPFSharpness[tt.sharpness]) / (scale * tt.quant)
		if sigma <= 0 {
			if v >= epfMinInvSigma {
				t.Errorf("block %d, %d of sharpness %d: %g, want below %g", tt.x, tt.y, tt.sharpness, v, epfMinInvSigma)
			}
			continue
		}
		want := float64(epfInvSigmaNum) / sigma
		if math.Abs(float64(v)-want) > 1e-6*math.Abs(want) {
			t.Errorf("block %d, %d: %g, want %g", tt.x, tt.y, v, want)
		}
	}
}

// TestDecodeRestoration decodes Modular frames of random samples, in
// colour and in grey, with each restoration filter and with both, with
// sigmas large enough for the edge-preserving filter to change samples
// of 8 bits, and with a sigma too small to filter, and compares the samples with
// those of refRestore of the samples divided by 2^8 − 1, multiplied
// back and rounded: they may differ by 1 where rounding the float32
// result goes the other way. The channel of a grey image is filtered as
// three equal ones.
func TestDecodeRestoration(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	const w, h = 19, 10
	for _, grey := range []bool{false, true} {
		for _, tt := range []struct {
			name  string
			gab   bool
			iters uint32
			sigma float32
		}{
			{"gaborish", true, 0, 1},
			{"epf1", false, 1, 100},
			{"epf3", false, 3, 64},
			{"both", true, 2, 200},
			{"small-sigma", false, 3, 0.25},
		} {
			t.Run(fmt.Sprintf("grey=%v/%s", grey, tt.name), func(t *testing.T) {
				hd := rgba(Dimensions{w, h})
				numColor := 3
				if grey {
					hd = gray()
					hd.Size = Dimensions{w, h}
					numColor = 1
				}
				f := plainFrame(hd)
				f.Filter.Gaborish, f.Filter.EPFIterations = tt.gab, tt.iters
				f.Filter.EPFSigmaForModular = tt.sigma
				chans := make([][]int32, numColor)
				ref := refChannels{w: w, h: h}
				for c := range chans {
					chans[c] = make([]int32, w*h)
					for i := range chans[c] {
						chans[c][i] = 100 + rng.Int32N(40)
					}
				}
				for c := range ref.pix {
					src := chans[min(c, numColor-1)]
					ref.pix[c] = make([]float64, w*h)
					for i, v := range src {
						ref.pix[c][i] = float64(float32(float32(v) * float32(1.0/255)))
					}
				}
				img, err := decodeFrame(t, hd, &f, chans...)
				if err != nil {
					t.Fatal(err)
				}
				inv, bx := modularInvSigma(&f.Filter, w, h)
				want := refRestore(ref, &f.Filter, inv, bx)
				changed := false
				for c := range numColor {
					for i, v := range img.Channels[c].Int {
						exact := want.pix[c][i] * 255
						if math.Abs(float64(v)-exact) > 0.5+1e-3 {
							t.Fatalf("channel %d at %d, %d: %d, want %.4f", c, i%w, i/w, v, exact)
						}
						changed = changed || int32(v) != chans[c][i]
					}
				}
				if filters := tt.sigma >= 0.3 || tt.gab; changed != filters {
					t.Errorf("samples changed %v, want %v", changed, filters)
				}
			})
		}
	}
}
