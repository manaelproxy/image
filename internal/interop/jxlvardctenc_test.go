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
	"image"
	"image/color"
	"math"
	"testing"

	"manael.org/x/image/internal/jxl"
)

// jxlLinear returns the linear R, G and B of m, decoded from sRGB, with
// the colour of pixels that are not opaque unpremultiplied.
func jxlLinear(m image.Image) [3]jxl.Plane {
	b := m.Bounds()
	var p [3]jxl.Plane
	for c := range p {
		p[c] = jxl.Plane{Width: b.Dx(), Height: b.Dy(), Pix: make([]float32, b.Dx()*b.Dy())}
	}
	linear := func(v uint16) float32 {
		s := float64(v) / 0xffff
		if s <= 0.04045 {
			return float32(s / 12.92)
		}
		return float32(math.Pow((s+0.055)/1.055, 2.4))
	}
	for y := range b.Dy() {
		for x := range b.Dx() {
			n := color.NRGBA64Model.Convert(m.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
			i := y*b.Dx() + x
			p[0].Pix[i], p[1].Pix[i], p[2].Pix[i] = linear(n.R), linear(n.G), linear(n.B)
		}
	}
	return p
}

// jxlVarDCTEncodeQuantizers are the global scale, the LF quantisation and
// the quantisation of the varblocks with which the tests encode frames:
// fine and coarse.
var jxlVarDCTEncodeQuantizers = []struct {
	name                 string
	globalScale, quantLF uint32
	quant                int32
}{
	{"fine", 65536, 64, 64},
	{"coarse", 5000, 20, 7},
}

// TestJXLVarDCTEncodeDjxl encodes the corpus images, and one two LF groups
// wide, as XYB VarDCT frames with jxl.EncodeVarDCT, and checks that djxl
// decodes each to the same linear sRGB as jxl.ReconstructColor, within
// the tolerance of TestJXLVarDCTColorCjxl.
func TestJXLVarDCTEncodeDjxl(t *testing.T) {
	for _, c := range jxlVarDCTImages() {
		t.Run(c.Name, func(t *testing.T) {
			rgb := jxlLinear(c.Image)
			for _, qc := range jxlVarDCTEncodeQuantizers {
				t.Run(qc.name, func(t *testing.T) {
					data, err := jxl.EncodeVarDCT(&rgb, qc.globalScale, qc.quantLF, qc.quant)
					if err != nil {
						t.Fatal(err)
					}
					p, err := parseJXL(data)
					if err != nil {
						t.Fatal(err)
					}
					fr := p.frames[len(p.frames)-1]
					got, err := reconstructColor(p, fr)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("%d bytes", len(data))
					checkColor(t, got, djxlColor(t, data, "--color_space=RGB_D65_SRG_Rel_Lin"), 1e-4)
				})
			}
		})
	}
}
