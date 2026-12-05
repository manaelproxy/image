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
	"math/rand/v2"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fewValueChannels returns n channels of w × h samples, each one of the
// values of vals, in runs, so that palettes have colours to take.
func fewValueChannels(rng *rand.Rand, n, w, h int, vals []int32) []Channel {
	chans := make([]Channel, n)
	for i := range chans {
		chans[i] = Channel{Width: w, Height: h, Pix: make([]int32, w*h)}
	}
	for j := 0; j < w*h; {
		run := 1 + rng.IntN(6)
		col := make([]int32, n)
		for c := range col {
			col[c] = vals[rng.IntN(len(vals))]
		}
		for ; run > 0 && j < w*h; run-- {
			for c := range chans {
				chans[c].Pix[j] = col[c]
			}
			j++
		}
	}
	return chans
}

// checkTransformed writes p with the first and the last fixed tree, the
// simplest and one that tests the most properties, decodes each stream
// with decodeModular, undoes its transforms and compares the channels
// with want.
func checkTransformed(t *testing.T, p *transformed, want []Channel) {
	t.Helper()
	trees := fixedTrees(channelRoles(p.chans, p.index), p.bits)
	for k, tree := range [][]maNode{trees[0], trees[len(trees)-1]} {
		w := p.write(tree)
		// The encoder compares streams by the sizes it counts without
		// writing them, which must be what it writes.
		if n := p.plan(tree, nil).n; n != w.n {
			t.Errorf("tree %d: stream counted as %d bits, written in %d", k, n, w.n)
		}
		got, err := decodeTransformed(w.b, want, int(p.bits), ungrouped)
		if err != nil {
			t.Fatalf("tree %d: %v", k, err)
		}
		checkChannels(t, got, want)
	}
}

// TestTransformedStreams checks that the streams of each transform that
// the encoder tries, alone and with the palettes that can follow it,
// decode to the channels: each RCT, the palette of the colours, and a
// palette of the values of each channel, on images in colour or grey,
// with an extra channel of the same size or subsampled, and of 1 to 16
// bits. Under the race detector, each layout is checked in one depth,
// and each depth in one layout.
func TestTransformedStreams(t *testing.T) {
	for i, bits := range []uint32{1, 8, 12, 16} {
		top := int32(1)<<bits - 1
		vals := []int32{0, top, top / 3, top / 2, top / 5}
		for j, layout := range []string{"gray", "rgb", "rgba", "rgb-subsampled"} {
			if raceEnabled && i != j {
				continue
			}
			t.Run(fmt.Sprintf("%s/%d", layout, bits), func(t *testing.T) {
				t.Parallel()
				rng := rand.New(rand.NewPCG(uint64(bits), uint64(len(layout))))
				var chans []Channel
				numColor := 3
				switch layout {
				case "gray":
					numColor = 1
					chans = fewValueChannels(rng, 1, 13, 9, vals)
				case "rgb":
					chans = fewValueChannels(rng, 3, 13, 9, vals)
				case "rgba":
					chans = fewValueChannels(rng, 4, 13, 9, vals)
				case "rgb-subsampled":
					chans = append(fewValueChannels(rng, 3, 13, 9, vals), fewValueChannels(rng, 1, 7, 5, vals)...)
					chans[3].HShift, chans[3].VShift = 1, 1
				}
				base := &transformed{bits: bits, chans: chans, index: make([]bool, len(chans))}
				// Each RCT alone, and the palettes of the values of the
				// channels after the first, after none and after the
				// palette of the colours.
				firsts := []*transformed{base}
				if numColor == 3 {
					for i, k := range rctTypes {
						if i == 0 {
							firsts = append(firsts, base.withRCT(k))
						} else {
							checkTransformed(t, base.withRCT(k), chans)
						}
					}
				}
				if p := base.withColorPalette(); p != nil {
					firsts = append(firsts, p)
				} else if layout != "gray" {
					t.Fatal("no palette of the colours")
				}
				for _, p := range firsts {
					checkTransformed(t, p, chans)
					// Each channel palette in turn on top of the others.
					orig := p
					for j := orig.nbMeta; j < len(orig.chans); j++ {
						at := j + p.nbMeta - orig.nbMeta
						if p.index[at] {
							continue
						}
						if next := p.withChannelPalette(at); next != nil {
							p = next
							checkTransformed(t, p, chans)
						}
					}
				}
			})
		}
	}
}

// TestChooseStream checks the transforms that the encoder chooses for
// corpus images that each call for one, and that the stream it chooses is
// no larger than the stream without transforms. It is skipped under the
// race detector, as the encoder chooses the streams of the smaller images
// of TestEncodeModularCorpus.
func TestChooseStream(t *testing.T) {
	if raceEnabled {
		t.Skip("the race detector makes the encoder ten times as slow")
	}
	cases := map[string]func(ts []transform) bool{
		// A photograph in colour takes an RCT and no palette.
		"photo-rgba": func(ts []transform) bool { return len(ts) == 1 && ts[0].id == transformRCT },
		// A greyscale photograph takes nothing.
		"photo-gray": func(ts []transform) bool { return len(ts) == 0 },
		// An illustration of a few colours takes a palette of them.
		"illustration-paletted": func(ts []transform) bool {
			return len(ts) >= 1 && ts[0].id == transformPalette && ts[0].numC == 3 && ts[0].nbColors == 7
		},
		// A mask over a few colours takes a palette of the colours with
		// their alpha.
		"alpha-binary": func(ts []transform) bool {
			return len(ts) >= 1 && ts[0].id == transformPalette && ts[0].numC == 4
		},
	}
	for _, c := range imagetest.Corpus() {
		check, ok := cases[c.Name]
		if !ok {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			t.Parallel()
			h, chans := corpusImage(t, c, false)
			w, p := chooseStream(chans, numColorChannels(&h.Metadata), 0, 8, true)
			if !check(p.ts) {
				t.Errorf("transforms %+v", p.ts)
			}
			base := &transformed{bits: 8, chans: chans, index: make([]bool, len(chans))}
			if bw := base.writeBest(); w.n > bw.n {
				t.Errorf("%d bits, %d without transforms", w.n, bw.n)
			}
		})
	}
}

// TestChooseStreamChannelPalette checks that a channel of noise whose
// values are 17 of the 256 that its bits code takes a palette of them.
func TestChooseStreamChannelPalette(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	ch := Channel{Width: 64, Height: 64, Pix: make([]int32, 64*64)}
	for i := range ch.Pix {
		ch.Pix[i] = rng.Int32N(17) * 15
	}
	chans := []Channel{ch}
	w, p := chooseStream(chans, 1, 0, 8, true)
	if len(p.ts) != 1 || p.ts[0].id != transformPalette || p.ts[0].numC != 1 || p.ts[0].nbColors != 17 {
		t.Fatalf("transforms %+v", p.ts)
	}
	got, err := decodeTransformed(w.b, chans, 8, ungrouped)
	if err != nil {
		t.Fatal(err)
	}
	checkChannels(t, got, chans)
}

// TestChooseRCTRepeatedChannels checks that the RCT that chooseRCT
// chooses, and the size of its stream, are those of planning the stream
// with every RCT, without sharing residuals, on images whose RCTs give
// the channels of others: grey in all three channels, and two channels
// alike.
func TestChooseRCTRepeatedChannels(t *testing.T) {
	rng := rand.New(rand.NewPCG(15, 16))
	noise := func() Channel {
		c := Channel{Width: 48, Height: 40, Pix: make([]int32, 48*40)}
		for i := range c.Pix {
			c.Pix[i] = int32(i%48*4) + rng.Int32N(9)
		}
		return c
	}
	grey, other := noise(), noise()
	for name, chans := range map[string][]Channel{
		"grey":        {grey, grey, grey},
		"two alike":   {grey, grey, other},
		"outer alike": {grey, other, grey},
	} {
		t.Run(name, func(t *testing.T) {
			base := &transformed{bits: 8, chans: chans, index: make([]bool, 3)}
			want, wantPlan := base, base.trialPlan(nil)
			for _, k := range rctTypes {
				p := base.withRCT(k)
				if s := p.trialPlan(nil); s.n < wantPlan.n {
					want, wantPlan = p, s
				}
			}
			var rc residualCache
			defer rc.release()
			got, plan := base.chooseRCT(&rc)
			if !reflect.DeepEqual(got.ts, want.ts) || plan.n != wantPlan.n {
				t.Errorf("transforms %+v of %d bits, want %+v of %d", got.ts, plan.n, want.ts, wantPlan.n)
			}
		})
	}
}
