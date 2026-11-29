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

package gainmap

import (
	"fmt"
)

// Primaries names the red, green and blue primaries of an Image. All three
// share the D65 white point, so converting between them changes no white.
type Primaries uint8

// The primaries that Ultra HDR images use. Ultra HDR v1.1, "Color
// profile", recommends Display P3 for the base image, and BT.2100 is the
// colorimetry of PQ and HLG.
const (
	// BT709 is the primaries of ITU-R BT.709-6, item 1.3, which sRGB
	// also uses (CSS Color 4, Section 10.2).
	BT709 Primaries = iota + 1
	// DisplayP3 is the primaries of DCI-P3 with the D65 white point, as
	// CSS Color 4, Section 10.4, defines display-p3.
	DisplayP3
	// BT2100 is the primaries of ITU-R BT.2100, Table 2, the same as
	// those of ITU-R BT.2020.
	BT2100
)

func (p Primaries) valid() bool { return p >= BT709 && p <= BT2100 }

func (p Primaries) String() string {
	switch p {
	case BT709:
		return "BT.709"
	case DisplayP3:
		return "Display P3"
	case BT2100:
		return "BT.2100"
	}
	return fmt.Sprintf("Primaries(%d)", uint8(p))
}

// chromaticity is a CIE 1931 xy chromaticity coordinate.
type chromaticity struct{ x, y float64 }

// d65 is the white point of every Primaries: ITU-R BT.709-6, item 1.4,
// ITU-R BT.2100, Table 2, and CSS Color 4, Section 2.
var d65 = chromaticity{0.3127, 0.3290}

// chromaticities returns the red, green and blue primaries of p.
func (p Primaries) chromaticities() [3]chromaticity {
	switch p {
	case BT709:
		return [3]chromaticity{{0.640, 0.330}, {0.300, 0.600}, {0.150, 0.060}}
	case DisplayP3:
		return [3]chromaticity{{0.680, 0.320}, {0.265, 0.690}, {0.150, 0.060}}
	case BT2100:
		return [3]chromaticity{{0.708, 0.292}, {0.170, 0.797}, {0.131, 0.046}}
	}
	panic("gainmap: unknown primaries")
}

// mat3 is a 3 × 3 matrix in row-major order.
type mat3 [3][3]float64

func (a mat3) mul(b mat3) mat3 {
	var c mat3
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				c[i][j] += a[i][k] * b[k][j]
			}
		}
	}
	return c
}

func (a mat3) apply(v [3]float64) [3]float64 {
	return [3]float64{
		a[0][0]*v[0] + a[0][1]*v[1] + a[0][2]*v[2],
		a[1][0]*v[0] + a[1][1]*v[1] + a[1][2]*v[2],
		a[2][0]*v[0] + a[2][1]*v[1] + a[2][2]*v[2],
	}
}

func (a mat3) inverse() mat3 {
	det := a[0][0]*(a[1][1]*a[2][2]-a[1][2]*a[2][1]) -
		a[0][1]*(a[1][0]*a[2][2]-a[1][2]*a[2][0]) +
		a[0][2]*(a[1][0]*a[2][1]-a[1][1]*a[2][0])
	var b mat3
	b[0][0] = (a[1][1]*a[2][2] - a[1][2]*a[2][1]) / det
	b[0][1] = (a[0][2]*a[2][1] - a[0][1]*a[2][2]) / det
	b[0][2] = (a[0][1]*a[1][2] - a[0][2]*a[1][1]) / det
	b[1][0] = (a[1][2]*a[2][0] - a[1][0]*a[2][2]) / det
	b[1][1] = (a[0][0]*a[2][2] - a[0][2]*a[2][0]) / det
	b[1][2] = (a[0][2]*a[1][0] - a[0][0]*a[1][2]) / det
	b[2][0] = (a[1][0]*a[2][1] - a[1][1]*a[2][0]) / det
	b[2][1] = (a[0][1]*a[2][0] - a[0][0]*a[2][1]) / det
	b[2][2] = (a[0][0]*a[1][1] - a[0][1]*a[1][0]) / det
	return b
}

// xyz returns the XYZ tristimulus values of a chromaticity at Y = 1.
func (c chromaticity) xyz() [3]float64 {
	return [3]float64{c.x / c.y, 1, (1 - c.x - c.y) / c.y}
}

// toXYZ returns the matrix that converts linear RGB of primaries p to CIE
// XYZ, normalised so that RGB (1, 1, 1) is the white point at Y = 1. It is
// derived from the chromaticities rather than copied from a table: the
// columns are the XYZ of the primaries, each scaled so that they sum to
// the white point. The luminance row it gives for BT.2100 rounds to the
// coefficients that ITU-R BT.2100, Table 5, states for Y_S.
func (p Primaries) toXYZ() mat3 {
	cs := p.chromaticities()
	var m mat3
	for j, c := range cs {
		v := c.xyz()
		for i := range 3 {
			m[i][j] = v[i]
		}
	}
	s := m.inverse().apply(d65.xyz())
	for i := range 3 {
		for j := range 3 {
			m[i][j] *= s[j]
		}
	}
	return m
}

// luminance returns the coefficients that give the relative luminance Y
// of linear RGB of primaries p, the middle row of toXYZ.
func (p Primaries) luminance() [3]float64 { return p.toXYZ()[1] }

// conversion returns the matrix that converts linear RGB of primaries from
// to linear RGB of primaries to.
func conversion(from, to Primaries) mat3 {
	return to.toXYZ().inverse().mul(from.toXYZ())
}

// ConvertPrimaries converts the samples of m, in place, to the primaries
// to, and sets m.Primaries. Colours outside the gamut of the new primaries
// get negative samples, and are kept rather than clipped, so that
// converting back restores them.
func ConvertPrimaries(m *Image, to Primaries) error {
	if err := m.check(); err != nil {
		return err
	}
	if !to.valid() {
		return fmt.Errorf("gainmap: unknown primaries %d", to)
	}
	if to == m.Primaries {
		return nil
	}
	c := conversion(m.Primaries, to)
	w := m.Rect.Dx()
	for y := range m.Rect.Dy() {
		row := m.Pix[y*m.Stride : y*m.Stride+3*w]
		for i := 0; i < len(row); i += 3 {
			s := row[i : i+3 : i+3]
			v := c.apply([3]float64{float64(s[0]), float64(s[1]), float64(s[2])})
			s[0], s[1], s[2] = float32(v[0]), float32(v[1]), float32(v[2])
		}
	}
	m.Primaries = to
	return nil
}
