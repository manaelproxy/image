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

package alph

import (
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fuzzMaxPixels bounds the planes that FuzzDecode decodes, so that a
// large size does not slow the search down.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		a := Plane(c.Image)
		b := c.Image.Bounds()
		if a == nil || b.Dx()*b.Dy() > 128*96 {
			continue
		}
		d, err := Encode(a, b.Dx(), b.Dy())
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint16(b.Dx()), uint16(b.Dy()), append([]byte{d.Filtering<<2 | d.Compression}, d.Bitstream...))
	}
	plane := make([]uint8, 11*7)
	for i := range plane {
		plane[i] = uint8(i * 37 % 5 * 60)
	}
	for fm := range uint8(4) {
		for c := range uint8(2) {
			f.Add(uint16(11), uint16(7), chunk(f, plane, 11, fm, c, uint8(fm&1), 0))
		}
	}
	f.Fuzz(func(t *testing.T, width, height uint16, data []byte) {
		w, h := int(width%maxDimension)+1, int(height%maxDimension)+1
		if w*h > fuzzMaxPixels {
			return
		}
		got, err := Decode(data, w, h)
		if err != nil {
			checkError(t, "Decode", err)
			return
		}
		if len(got) != w*h {
			t.Fatalf("Decode returned %d values for %dx%d", len(got), w, h)
		}
	})
}
