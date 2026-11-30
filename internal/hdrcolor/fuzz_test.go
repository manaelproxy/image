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

package hdrcolor

import (
	"encoding/binary"
	"image"
	"math"
	"slices"
	"testing"
)

// FuzzColour feeds the functions that read and change samples arbitrary
// samples, primaries and parameters, as a caller passes them through the
// ultrahdr package's LinearImage. It checks that each returns an error or
// a result whose samples are all finite, that ConvertPrimaries and ToneMap
// leave the image as it was when they return an error, and that ToneMap
// never increases a sample's magnitude.
func FuzzColour(f *testing.F) {
	seed := func(w, from, to uint8, headroom, white, peak float64, samples ...float32) {
		var b []byte
		for _, v := range samples {
			b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
		}
		f.Add(w, from, to, headroom, white, peak, b)
	}
	seed(2, 1, 3, 4, ReferenceWhite, 1000, 0, 0.5, 1, 2, 8, -0.25)
	seed(1, 3, 2, 1000/ReferenceWhite, 100, 400, 60, 0, -1)
	seed(3, 2, 2, 1, 1, 1, 1, 1, 1, float32(math.NaN()), 0, 0, 0.1, 0.2, 0.3)
	seed(1, 1, 0, 0.5, 0, 2e7, math.MaxFloat32, 0, 0)
	f.Fuzz(func(t *testing.T, w, from, to uint8, headroom, white, peak float64, b []byte) {
		n := len(b) / 4
		if w == 0 || n < 3 {
			return
		}
		w = min(w, 64)
		h := max(n/(3*int(w)), 1)
		if 3*int(w)*h > n {
			w = uint8(n / 3)
			h = 1
		}
		m := NewImage(image.Rect(-1, 2, int(w)-1, h+2), Primaries(from%5))
		for i := range m.Pix {
			m.Pix[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
		}
		finite := func(name string, s []float32) {
			t.Helper()
			for _, v := range s {
				if !Finite(float64(v)) {
					t.Fatalf("%s returned a sample %g", name, v)
				}
			}
		}
		orig := slices.Clone(m.Pix)
		same := func(name string) {
			t.Helper()
			if !slices.EqualFunc(m.Pix, orig, func(a, b float32) bool { return math.Float32bits(a) == math.Float32bits(b) }) {
				t.Fatalf("%s changed the image and returned an error", name)
			}
		}
		for name, enc := range map[string]func() (*image.RGBA64, int, error){
			"SRGB": m.SRGB,
			"PQ":   func() (*image.RGBA64, int, error) { return m.PQ(white) },
			"HLG":  func() (*image.RGBA64, int, error) { return m.HLG(white, peak) },
		} {
			out, clipped, err := enc()
			if err == nil && (out.Rect != m.Rect || clipped < 0 || clipped > len(m.Pix)) {
				t.Fatalf("%s: bounds %v, %d clipped", name, out.Rect, clipped)
			}
		}
		if err := ToneMap(m, headroom); err != nil {
			same("ToneMap")
		} else {
			finite("ToneMap", m.Pix)
			for i, v := range m.Pix {
				if math.Abs(float64(v)) > math.Abs(float64(orig[i])) {
					t.Fatalf("ToneMap increased sample %d from %g to %g", i, orig[i], v)
				}
			}
			orig = slices.Clone(m.Pix)
		}
		if err := ConvertPrimaries(m, Primaries(to%5)); err != nil {
			same("ConvertPrimaries")
		} else {
			finite("ConvertPrimaries", m.Pix)
		}
	})
}
