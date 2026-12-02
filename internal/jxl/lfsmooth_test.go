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
	"math"
	"testing"
)

// lfPlanes returns three planes of w × h samples, each sample of channel
// c f(c, x, y).
func lfPlanes(w, h int, f func(c, x, y int) float32) [3]Plane {
	var p [3]Plane
	for c := range p {
		p[c] = Plane{Width: w, Height: h, Pix: make([]float32, w*h)}
		for y := range h {
			for x := range w {
				p[c].Pix[y*w+x] = f(c, x, y)
			}
		}
	}
	return p
}

// TestSmoothLF smooths LF images and checks each sample against the
// weighted mean of the samples around it and the factor of the gap,
// computed here in float64: a ramp of a third of a step, which is kept,
// as a weighted mean of a linear ramp is the ramp itself; a spike of
// half a step in one channel, which moves fully to the mean; one of
// 0.6 steps, which moves by 3 − 4 × gap of the way; one of one step,
// which is kept; and the outer rows and columns, which are kept.
func TestSmoothLF(t *testing.T) {
	steps := [3]float32{0.5, 0.25, 1}
	mean := func(p *Plane, x, y int) float64 {
		at := func(dx, dy int) float64 { return float64(p.Pix[(y+dy)*p.Width+x+dx]) }
		return lfSmoothCenter*at(0, 0) +
			lfSmoothSide*(at(-1, 0)+at(1, 0)+at(0, -1)+at(0, 1)) +
			lfSmoothCorner*(at(-1, -1)+at(1, -1)+at(-1, 1)+at(1, 1))
	}
	for _, tc := range []struct {
		name  string
		spike float32 // in steps of Y, at 2, 2
	}{
		{"ramp", 0}, {"half step", 0.5}, {"0.6 step", 0.6}, {"one step", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := lfPlanes(5, 4, func(c, x, y int) float32 {
				v := float32(x+2*y) * steps[c] / 3
				if c == 1 && x == 2 && y == 2 {
					v += tc.spike * steps[c]
				}
				return v
			})
			got := in
			for c := range got {
				got[c].Pix = append([]float32(nil), in[c].Pix...)
			}
			smoothLF(&got, steps)
			for y := range 4 {
				for x := range 5 {
					var m [3]float64
					gap := 0.5
					inner := x > 0 && y > 0 && x < 4 && y < 3
					if inner {
						for c := range 3 {
							m[c] = mean(&in[c], x, y)
							gap = max(gap, math.Abs(float64(in[c].Pix[y*5+x])-m[c])/float64(steps[c]))
						}
					}
					factor := max(3-4*gap, 0)
					for c := range 3 {
						v := float64(in[c].Pix[y*5+x])
						want := v
						if inner {
							want = v + (m[c]-v)*factor
						}
						if g := float64(got[c].Pix[y*5+x]); math.Abs(g-want) > 1e-6 {
							t.Errorf("channel %d at %d, %d: %g, want %g", c, x, y, g, want)
						}
					}
				}
			}
			// The spike: moved to the mean at half a step, kept at one.
			v, sm := float64(in[1].Pix[12]), mean(&in[1], 2, 2)
			switch g := float64(got[1].Pix[12]); tc.spike {
			case 0.5:
				if math.Abs(g-sm) > 1e-6 {
					t.Errorf("spike of half a step: %g, want the mean %g", g, sm)
				}
			case 1:
				if g != v {
					t.Errorf("spike of one step: %g, want %g", g, v)
				}
			}
		})
	}

	// An image of 2 samples down is kept.
	p := lfPlanes(5, 2, func(c, x, y int) float32 { return float32(x * y) })
	smoothLF(&p, steps)
	for i, v := range p[0].Pix {
		if want := float32(i % 5 * (i / 5)); v != want {
			t.Errorf("image of 2 rows: sample %d is %g, want %g", i, v, want)
		}
	}
}
