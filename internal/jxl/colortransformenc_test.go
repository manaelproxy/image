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
	"math/rand/v2"
	"testing"
)

// TestLinearToXYB checks linearToXYB against its inverse, xybToLinear
// with the default inverse XYB transform, at intensity targets of 255
// and 1000, and that white has an X of 0 and a B equal to its Y, since
// each row of the opsin matrix sums to 1.
func TestLinearToXYB(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for _, target := range []float32{255, 1000} {
		var p, want [3]Plane
		for c := range p {
			p[c] = Plane{Width: 64, Height: 1, Pix: make([]float32, 64)}
			for i := range p[c].Pix {
				p[c].Pix[i] = rng.Float32()
			}
			p[c].Pix[0] = 1
			want[c] = Plane{Width: 64, Height: 1, Pix: append([]float32(nil), p[c].Pix...)}
		}
		linearToXYB(&p, target)
		if target == 255 {
			if x, y, b := p[0].Pix[0], p[1].Pix[0], p[2].Pix[0]; math.Abs(float64(x)) > 1e-6 || math.Abs(float64(y-b)) > 1e-6 {
				t.Errorf("white is %g, %g, %g", x, y, b)
			}
		}
		xybToLinear(&p, &defaultOpsinInverse, target)
		for c := range p {
			for i, v := range p[c].Pix {
				if math.Abs(float64(v-want[c].Pix[i])) > 1e-5 {
					t.Fatalf("intensity target %g: channel %d of sample %d is %g after a round trip, want %g", target, c, i, v, want[c].Pix[i])
				}
			}
		}
	}
}
