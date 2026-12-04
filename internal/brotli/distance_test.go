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

package brotli

import "testing"

func TestShortDistanceCodes(t *testing.T) {
	d := &decoder{dist: [4]int{40, 30, 20, 10}}
	want := []int{40, 30, 20, 10, 39, 41, 38, 42, 37, 43, 29, 31, 28, 32, 27, 33}
	for code, w := range want {
		got, push := d.distanceCode(uint32(code), 0, 0)
		if got != w || push != (code != 0) {
			t.Errorf("code %d: distance %d, push %v; want %d, %v", code, got, push, w, code != 0)
		}
	}
	d.dist = [4]int{2, 1, 3, 4}
	for _, code := range []uint32{6, 8, 10, 12, 14} {
		if got, _ := d.distanceCode(code, 0, 0); got != 0 {
			t.Errorf("code %d of last distances 2 and 1: %d, want 0", code, got)
		}
	}
}

// TestDistanceCodes checks the distances with extra bits of RFC 7932,
// Section 4, against distanceCodeOf of the test writer, which inverts its
// formula, and the direct distance codes.
func TestDistanceCodes(t *testing.T) {
	for npostfix := range 4 {
		for _, ndirect := range []int{0, 1 << npostfix, 15 << npostfix} {
			for distance := 1; distance < 70000; distance += 1 + distance/7 {
				w := &streamWriter{}
				var code uint32
				if distance <= ndirect {
					code = uint32(15 + distance)
				} else {
					c, extra, n := distanceCodeOf(distance, npostfix, ndirect)
					code = uint32(c)
					if c >= 16+ndirect+48<<npostfix {
						t.Fatalf("npostfix %d, ndirect %d, distance %d: code %d past the alphabet", npostfix, ndirect, distance, c)
					}
					w.bits(extra, n)
				}
				d := &decoder{r: bitReader{data: w.bytes()}}
				got, push := d.distanceCode(code, uint(npostfix), uint32(ndirect))
				if got != distance || !push || d.r.err != nil {
					t.Fatalf("npostfix %d, ndirect %d, code %d: distance %d, push %v, err %v; want %d", npostfix, ndirect, code, got, push, d.r.err, distance)
				}
			}
		}
	}
	// The last code has 24 extra bits.
	d := &decoder{r: bitReader{data: []byte{0xff, 0xff, 0xff}}}
	if got, _ := d.distanceCode(16+47, 0, 0); got != ((3<<24-4)+1<<24-1)+1 {
		t.Errorf("largest distance %d", got)
	}
}

func TestPushDistance(t *testing.T) {
	d := &decoder{dist: [4]int{4, 11, 15, 16}}
	d.pushDistance(7)
	if d.dist != [4]int{7, 4, 11, 15} {
		t.Errorf("after a push: %v", d.dist)
	}
}
