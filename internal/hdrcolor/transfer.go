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
	"math"
)

// SRGBToLinear converts an sRGB-encoded value to linear light: CSS Color 4,
// Section 10.2, which defines the transfer function that sRGB uses and
// Section 10.4 gives Display P3 as well. Negative values are converted as
// the negation of their magnitude, as that section does, so that colours
// outside the gamut survive a round trip.
func SRGBToLinear(v float64) float64 {
	a := math.Abs(v)
	var l float64
	if a <= 0.04045 {
		l = a / 12.92
	} else {
		l = math.Pow((a+0.055)/1.055, 2.4)
	}
	return math.Copysign(l, v)
}

// LinearToSRGB converts a linear-light value to sRGB encoding, the inverse
// of SRGBToLinear that CSS Color 4, Section 19, gives as gam_sRGB, with
// the same extension to negative values.
func LinearToSRGB(l float64) float64 {
	a := math.Abs(l)
	var v float64
	if a <= 0.0031308 {
		v = 12.92 * a
	} else {
		v = 1.055*math.Pow(a, 1/2.4) - 0.055
	}
	return math.Copysign(v, l)
}

// The constants of the PQ transfer function, ITU-R BT.2100, Table 4.
const (
	pqM1 = 2610.0 / 16384
	pqM2 = 2523.0 / 4096 * 128
	pqC1 = 3424.0 / 4096
	pqC2 = 2413.0 / 4096 * 32
	pqC3 = 2392.0 / 4096 * 32
	// pqPeak is the luminance, in cd/m², of a PQ signal of 1.0.
	pqPeak = 10000.0
)

// PQToLuminance is the PQ EOTF, ITU-R BT.2100, Table 4: it returns the
// display luminance in cd/m² of a non-linear PQ signal in [0, 1].
func PQToLuminance(e float64) float64 {
	e = min(max(e, 0), 1)
	p := math.Pow(e, 1/pqM2)
	return pqPeak * math.Pow(max(p-pqC1, 0)/(pqC2-pqC3*p), 1/pqM1)
}

// LuminanceToPQ is the inverse of the PQ EOTF, ITU-R BT.2100, Table 4: it
// returns the PQ signal of a display luminance in cd/m², which is clamped
// to [0, 10000] first.
func LuminanceToPQ(fd float64) float64 {
	y := min(max(fd/pqPeak, 0), 1)
	p := math.Pow(y, pqM1)
	return math.Pow((pqC1+pqC2*p)/(1+pqC3*p), pqM2)
}

// The constants of the HLG OETF, ITU-R BT.2100, Table 5.
var (
	hlgA = 0.17883277
	hlgB = 1 - 4*hlgA
	hlgC = 0.5 - hlgA*math.Log(4*hlgA)
)

// HLGOETF is the HLG OETF, ITU-R BT.2100, Table 5: it returns the
// non-linear signal of a scene-linear value in [0, 1], which is clamped
// first.
func HLGOETF(e float64) float64 {
	e = min(max(e, 0), 1)
	if e <= 1.0/12 {
		return math.Sqrt(3 * e)
	}
	return hlgA*math.Log(12*e-hlgB) + hlgC
}

// HLGInverseOETF is the inverse of HLGOETF, ITU-R BT.2100, Table 5.
func HLGInverseOETF(v float64) float64 {
	v = min(max(v, 0), 1)
	if v <= 0.5 {
		return v * v / 3
	}
	return (math.Exp((v-hlgC)/hlgA) + hlgB) / 12
}

// hlgGamma returns the system gamma of the HLG OOTF for a display of
// nominal peak luminance peak in cd/m², ITU-R BT.2100, Table 5, note 5f:
// 1.2 + 0.42 log10(peak/1000) from 400 to 2000 cd/m², which is 1.2 at
// 1000 cd/m², and the extended formula 1.2 × 1.111^log2(peak/1000)
// outside that range. The note allows rounding to three significant
// digits; the gamma is not rounded here.
func hlgGamma(peak float64) float64 {
	if peak >= 400 && peak <= 2000 {
		return 1.2 + 0.42*math.Log10(peak/1000)
	}
	return 1.2 * math.Pow(1.111, math.Log2(peak/1000))
}

// hlgOOTF is the HLG reference OOTF, ITU-R BT.2100, Table 5,
// F_D = α·Y_S^(γ−1)·E with α the nominal peak luminance peak: it returns
// the display light in cd/m² of scene-linear RGB. lum holds the luminance
// coefficients of the primaries; Table 5 gives those of BT.2100, and the
// package derives them for the others in the same way.
func hlgOOTF(e [3]float64, lum [3]float64, peak float64) [3]float64 {
	ys := lum[0]*e[0] + lum[1]*e[1] + lum[2]*e[2]
	k := 0.0
	if ys > 0 {
		k = peak * math.Pow(ys, hlgGamma(peak)-1)
	}
	return [3]float64{k * e[0], k * e[1], k * e[2]}
}

// hlgInverseOOTF inverts hlgOOTF, ITU-R BT.2100, Table 5, note 5i: from
// display light in cd/m² it returns scene-linear RGB,
// R_S = (Y_D/α)^((1−γ)/γ) · R_D/α with α the peak luminance.
func hlgInverseOOTF(fd [3]float64, lum [3]float64, peak float64) [3]float64 {
	yd := lum[0]*fd[0] + lum[1]*fd[1] + lum[2]*fd[2]
	if !(yd > 0) {
		return [3]float64{}
	}
	g := hlgGamma(peak)
	k := 1 / (peak * math.Pow(yd/peak, (g-1)/g))
	return [3]float64{k * fd[0], k * fd[1], k * fd[2]}
}
