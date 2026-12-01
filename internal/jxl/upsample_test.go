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

func TestUpsamplingKernels(t *testing.T) {
	for shift := 1; shift <= 3; shift++ {
		n := 1 << shift
		k := upsamplingKernels(shift, &CustomTransformData{})
		// The kernels mirror each other across the middle of the block,
		// horizontally, vertically and along the diagonal.
		for oy := range n {
			for ox := range n {
				for py := range 5 {
					for px := range 5 {
						w := k[oy*n+ox][py*5+px]
						if k[oy*n+n-1-ox][py*5+4-px] != w || k[(n-1-oy)*n+ox][(4-py)*5+px] != w || k[ox*n+oy][px*5+py] != w {
							t.Fatalf("shift %d: kernels are not symmetric at %d, %d, %d, %d", shift, ox, oy, px, py)
						}
					}
				}
			}
		}
		// The weights of a default kernel sum to about 1.
		for i, kernel := range k {
			var sum float64
			for _, w := range kernel {
				sum += float64(w)
			}
			if math.Abs(sum-1) > 0.01 {
				t.Errorf("shift %d: kernel %d sums to %v", shift, i, sum)
			}
		}
	}
}

// TestUpsample upsamples with custom weights that make each sample of a
// block that of the input sample, nearest-neighbour upsampling, and with
// the default weights, against a sum in float64.
func TestUpsample(t *testing.T) {
	const w, h = 5, 3
	src := make([]float32, w*h)
	for i := range src {
		src[i] = float32(i*i%7) / 7
	}
	for shift := 1; shift <= 3; shift++ {
		n := 1 << shift
		size := 5 * n / 2
		nn := make([]float32, size*(size+1)/2)
		for ky := range n / 2 {
			for kx := range n / 2 {
				lo, hi := min(5*kx+2, 5*ky+2), max(5*kx+2, 5*ky+2)
				nn[lo*size-lo*(lo-1)/2+hi-lo] = 1
			}
		}
		var tr CustomTransformData
		switch shift {
		case 1:
			tr.Upsampling2 = nn
		case 2:
			tr.Upsampling4 = nn
		case 3:
			tr.Upsampling8 = nn
		}
		dw, dh := w*n-1, h*n-2
		got := upsample(src, w, h, shift, upsamplingKernels(shift, &tr), 1, 1, dw, dh)
		for y := 1; y < dh; y++ {
			for x := 1; x < dw; x++ {
				if v := got[(y-1)*(dw-1)+x-1]; v != src[y>>shift*w+x>>shift] {
					t.Fatalf("shift %d: sample %d, %d is %v, want %v", shift, x, y, v, src[y>>shift*w+x>>shift])
				}
			}
		}

		k := upsamplingKernels(shift, &CustomTransformData{})
		got = upsample(src, w, h, shift, k, 0, 0, w*n, h*n)
		for y := range h * n {
			for x := range w * n {
				var sum float64
				lo, hi := math.Inf(1), math.Inf(-1)
				for iy := range 5 {
					for ix := range 5 {
						v := float64(src[mirror(y>>shift+iy-2, h)*w+mirror(x>>shift+ix-2, w)])
						sum += v * float64(k[(y%n)*n+x%n][iy*5+ix])
						lo, hi = min(lo, v), max(hi, v)
					}
				}
				want := min(max(sum, lo), hi)
				if v := float64(got[y*w*n+x]); math.Abs(v-want) > 1e-6 {
					t.Fatalf("shift %d: sample %d, %d is %v, want %v", shift, x, y, v, want)
				}
			}
		}
	}
}

func TestMirror(t *testing.T) {
	for _, tt := range []struct{ x, size, want int }{
		{-1, 5, 0}, {-2, 5, 1}, {5, 5, 4}, {6, 5, 3}, {-2, 1, 0}, {3, 1, 0}, {-3, 2, 1}, {4, 2, 0},
	} {
		if got := mirror(tt.x, tt.size); got != tt.want {
			t.Errorf("mirror(%d, %d) = %d, want %d", tt.x, tt.size, got, tt.want)
		}
	}
}
