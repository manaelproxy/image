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

package imagetest

import (
	"fmt"
	"image"
	"image/color"
	"math"
)

// Diff summarizes how two images differ, pixel by pixel, in 8-bit
// non-premultiplied RGBA.
type Diff struct {
	// Mismatched is the number of pixels that differ in any channel.
	Mismatched int
	// First is the offset from the top-left corner of the first
	// mismatched pixel, in scan order. It is meaningful only when
	// Mismatched is non-zero.
	First image.Point
	// MaxDelta is the largest absolute difference in each of R, G, B and
	// A.
	MaxDelta [4]int
}

// CompareOptions changes what Compare counts as a difference.
type CompareOptions struct {
	// IgnoreHiddenColor treats two pixels that both have alpha 0 as
	// equal whatever their colour. Encoders may replace colour that
	// cannot be seen, as cwebp does unless given -exact.
	IgnoreHiddenColor bool
}

// Compare compares a and b pixel by pixel. The images must have the same
// size, but their bounds need not start at the same point, since a decoded
// image starts at the origin while the source may not.
func Compare(a, b image.Image, o CompareOptions) (Diff, error) {
	if err := sameSize(a, b); err != nil {
		return Diff{}, err
	}
	var d Diff
	ab, bb := a.Bounds(), b.Bounds()
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			ca := color.NRGBAModel.Convert(a.At(ab.Min.X+x, ab.Min.Y+y)).(color.NRGBA)
			cb := color.NRGBAModel.Convert(b.At(bb.Min.X+x, bb.Min.Y+y)).(color.NRGBA)
			if ca == cb || o.IgnoreHiddenColor && ca.A == 0 && cb.A == 0 {
				continue
			}
			if d.Mismatched == 0 {
				d.First = image.Pt(x, y)
			}
			d.Mismatched++
			for i, delta := range [4]int{
				absDiff(ca.R, cb.R), absDiff(ca.G, cb.G), absDiff(ca.B, cb.B), absDiff(ca.A, cb.A),
			} {
				d.MaxDelta[i] = max(d.MaxDelta[i], delta)
			}
		}
	}
	return d, nil
}

func (d Diff) String() string {
	if d.Mismatched == 0 {
		return "identical"
	}
	return fmt.Sprintf("%d pixels differ, first at %v, max delta R %d G %d B %d A %d",
		d.Mismatched, d.First, d.MaxDelta[0], d.MaxDelta[1], d.MaxDelta[2], d.MaxDelta[3])
}

// CompareYCbCr checks that a and b have the same size and subsampling and
// identical Y, Cb and Cr samples. It compares decoded VP8 or AV1 planes
// exactly, which the specifications define bit for bit, before any
// conversion to RGB, whose rounding they leave to the implementation.
func CompareYCbCr(a, b *image.YCbCr) error {
	if err := sameSize(a, b); err != nil {
		return err
	}
	if a.SubsampleRatio != b.SubsampleRatio {
		return fmt.Errorf("subsampling %v differs from %v", a.SubsampleRatio, b.SubsampleRatio)
	}
	ab, bb := a.Bounds(), b.Bounds()
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			ay, by := a.Y[a.YOffset(ab.Min.X+x, ab.Min.Y+y)], b.Y[b.YOffset(bb.Min.X+x, bb.Min.Y+y)]
			if ay != by {
				return fmt.Errorf("luma at (%d, %d) is %d, want %d", x, y, ay, by)
			}
			ai, bi := a.COffset(ab.Min.X+x, ab.Min.Y+y), b.COffset(bb.Min.X+x, bb.Min.Y+y)
			if a.Cb[ai] != b.Cb[bi] || a.Cr[ai] != b.Cr[bi] {
				return fmt.Errorf("CbCr covering (%d, %d) is (%d, %d), want (%d, %d)",
					x, y, a.Cb[ai], a.Cr[ai], b.Cb[bi], b.Cr[bi])
			}
		}
	}
	return nil
}

// PSNR returns the peak signal-to-noise ratio of b against a in decibels,
// over 8-bit premultiplied R, G and B. Premultiplying weights each pixel's
// colour by its visibility, so colour under alpha 0 does not count. It
// returns +Inf for identical colour.
func PSNR(a, b image.Image) (float64, error) {
	if err := sameSize(a, b); err != nil {
		return 0, err
	}
	ab, bb := a.Bounds(), b.Bounds()
	var sum float64
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			ra, ga, ba := premultiplied8(a.At(ab.Min.X+x, ab.Min.Y+y))
			rb, gb, bb := premultiplied8(b.At(bb.Min.X+x, bb.Min.Y+y))
			for _, d := range [3]float64{ra - rb, ga - gb, ba - bb} {
				sum += d * d
			}
		}
	}
	if sum == 0 {
		return math.Inf(1), nil
	}
	mse := sum / float64(3*ab.Dx()*ab.Dy())
	return 10 * math.Log10(255*255/mse), nil
}

// SSIM returns the mean structural similarity of b against a, as defined by
// Wang, Bovik, Sheikh and Simoncelli, "Image Quality Assessment: From Error
// Visibility to Structural Similarity", IEEE Transactions on Image
// Processing 13(4), 2004: an 11×11 Gaussian window with σ = 1.5, K1 = 0.01
// and K2 = 0.03, here over the BT.601 luma of premultiplied 8-bit RGB. At
// the image edges the window is cut off and renormalized, so that images
// smaller than the window still have a score. It returns 1 for identical
// images.
func SSIM(a, b image.Image) (float64, error) {
	if err := sameSize(a, b); err != nil {
		return 0, err
	}
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	la, lb := luma(a), luma(b)
	sq := func(p, q []float64) []float64 {
		r := make([]float64, len(p))
		for i := range p {
			r[i] = p[i] * q[i]
		}
		return r
	}
	muA, muB := blur(la, w, h), blur(lb, w, h)
	eAA, eBB, eAB := blur(sq(la, la), w, h), blur(sq(lb, lb), w, h), blur(sq(la, lb), w, h)

	const (
		c1 = (0.01 * 255) * (0.01 * 255)
		c2 = (0.03 * 255) * (0.03 * 255)
	)
	var sum float64
	for i := range la {
		ma, mb := muA[i], muB[i]
		varA, varB, cov := eAA[i]-ma*ma, eBB[i]-mb*mb, eAB[i]-ma*mb
		sum += (2*ma*mb + c1) * (2*cov + c2) / ((ma*ma + mb*mb + c1) * (varA + varB + c2))
	}
	return sum / float64(len(la)), nil
}

// ssimKernel is the one-dimensional Gaussian of the SSIM window, radius 5
// and σ = 1.5; the two-dimensional window is its outer product.
var ssimKernel = func() [11]float64 {
	var k [11]float64
	for i := range k {
		d := float64(i - 5)
		k[i] = math.Exp(-d * d / (2 * 1.5 * 1.5))
	}
	return k
}()

// blur filters p, a w × h plane, with the SSIM window. The window is
// separable, and so is its renormalization at the edges.
func blur(p []float64, w, h int) []float64 {
	pass := func(src []float64, n, count, step, stride int) []float64 {
		dst := make([]float64, len(src))
		for line := 0; line < count; line++ {
			base := line * stride
			for i := 0; i < n; i++ {
				var sum, weight float64
				for k, kv := range ssimKernel {
					j := i + k - 5
					if j < 0 || j >= n {
						continue
					}
					sum += kv * src[base+j*step]
					weight += kv
				}
				dst[base+i*step] = sum / weight
			}
		}
		return dst
	}
	horizontal := pass(p, w, h, 1, w)
	return pass(horizontal, h, w, w, 1)
}

func luma(m image.Image) []float64 {
	b := m.Bounds()
	l := make([]float64, 0, b.Dx()*b.Dy())
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl := premultiplied8(m.At(x, y))
			l = append(l, 0.299*r+0.587*g+0.114*bl)
		}
	}
	return l
}

func premultiplied8(c color.Color) (r, g, b float64) {
	cr, cg, cb, _ := c.RGBA()
	return float64(cr) / 257, float64(cg) / 257, float64(cb) / 257
}

func sameSize(a, b image.Image) error {
	if sa, sb := a.Bounds().Size(), b.Bounds().Size(); sa != sb {
		return fmt.Errorf("size %v differs from %v", sa, sb)
	}
	return nil
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
