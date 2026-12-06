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

//go:build interop

package interop

import (
	"testing"

	"manael.org/x/image/internal/jxl"
)

// dcSpline returns a curve through points whose colour and thickness are
// the constant quantised values color and sigma.
func dcSpline(points [][2]int32, color, sigma int32) jxl.Spline {
	var s jxl.Spline
	s.Points = points
	s.Sigma[0] = sigma
	for c := range s.Color {
		s.Color[c][0] = color
	}
	return s
}

// TestJXLDecodeSplines decodes still images whose frames draw splines,
// written by jxl.EncodeLayers because cjxl writes none, and checks that
// jxl.Decode returns what djxl decodes: an RGB curve of three control
// points, the same with alpha, two curves, a quantisation adjustment
// other than zero, and a greyscale image.
func TestJXLDecodeSplines(t *testing.T) {
	const w, h = 24, 16
	curve := dcSpline([][2]int32{{2, 3}, {12, 10}, {20, 4}}, 800, 6)
	cases := []struct {
		name    string
		gray    bool
		alpha   bool
		quant   int32
		splines []jxl.Spline
	}{
		{"rgb", false, false, 0, []jxl.Spline{curve}},
		{"alpha", false, true, 0, []jxl.Spline{curve}},
		{"two", false, false, 0, []jxl.Spline{curve, dcSpline([][2]int32{{4, 14}, {18, 2}}, 400, 4)}},
		// The quantisation adjustment is not 1, so the dequantised
		// coefficients are not the ones of a zero adjustment. Summing the
		// disks can fall on the other side of a rounding boundary from
		// djxl, by one code value.
		{"adjust", false, false, 2, []jxl.Spline{curve}},
		{"gray", true, false, 0, []jxl.Spline{dcSpline(curve.Points, 1200, 6)}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			hd := jxlEncodeHeaders(w, h, 8, tt.gray, tt.alpha)
			f := jxl.LayerHeader(hd)
			f.Flags = jxl.FlagSplines
			data, _, err := jxl.EncodeLayers(hd, []jxl.Layer{{
				Header:      f,
				Channels:    jxlLayerSamples(hd, w, h, 1),
				Splines:     tt.splines,
				SplineQuant: tt.quant,
			}})
			if err != nil {
				t.Fatal(err)
			}
			p, img, err := decodeJXL(t, data)
			if err != nil {
				t.Fatal(err)
			}
			tol := int32(0)
			var chans []int
			if tt.name == "adjust" {
				tol = 1
				chans = []int{0, 1, 2}
			}
			checkAgainstDjxl(t, data, p.headers, img, tol, chans...)
		})
	}
}
