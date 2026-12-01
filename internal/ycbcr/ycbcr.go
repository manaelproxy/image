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

package ycbcr

// UnsupportedError reports a conversion that the package does not do.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "ycbcr: unsupported feature: " + string(e) }

// Values of MatrixCoefficients, H.273 Table 4, that the package converts
// with.
const (
	BT709     = 1 // Rec. ITU-R BT.709
	BT470BG   = 5 // Rec. ITU-R BT.601 625, functionally the same as BT601
	BT601     = 6 // Rec. ITU-R BT.601 525
	BT2020NCL = 9 // Rec. ITU-R BT.2020 non-constant luminance
)

// MaxSize is the largest width and height that FromImage converts, that
// of an AV1 frame that av1.Encode encodes.
const MaxSize = 1 << 16

// kDen is the denominator of the constants KR and KB, which Table 4 gives
// to at most four decimal places.
const kDen = 10000

// coefficients returns KR and KB of H.273 Table 4 for mc, in units of
// 1/kDen, and whether the package converts with mc.
func coefficients(mc uint8) (kr, kb int64, ok bool) {
	switch mc {
	case BT709:
		return 2126, 722, true // KR = 0.2126, KB = 0.0722
	case BT470BG, BT601:
		return 2990, 1140, true // KR = 0.299, KB = 0.114
	case BT2020NCL:
		return 2627, 593, true // KR = 0.2627, KB = 0.0593
	}
	return 0, 0, false
}

// roundDiv returns Round(p / q) for p >= 0 and q > 0.
func roundDiv(p, q int64) int64 { return (2*p + q) / (2 * q) }
