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
	"errors"
	"fmt"
	"math"
	"slices"
)

// RatePoint is one encoding of an image: its size in bytes and the SSIM of
// its decoding against the source.
type RatePoint struct {
	Bytes int
	SSIM  float64
}

// SizeRatio returns how many times larger the encodings a are than the
// encodings b of the same image at equal quality, and the range of SSIM
// over which they were compared. It is the Bjøntegaard delta rate (G.
// Bjøntegaard, "Calculation of average PSNR differences between
// RD-curves", ITU-T SG16/Q6 VCEG-M33, 2001) with SSIM in place of PSNR and
// linear interpolation between encodings in place of the cubic fit: the
// mean, over the SSIM range both sets reach, of the difference of their
// logarithmic sizes, raised back to a ratio. A ratio of 1.25 means a is 25% larger than b at the same SSIM
// on average, and 0.8 that it is 20% smaller.
//
// Each set is first reduced to its rate-quality frontier, the encodings
// that no smaller encoding in the same set matches in SSIM, so that the
// curve rises in both size and quality, as an encoder used for its best
// trade-off would; each set needs at least two encodings there. Quality is
// measured as SSIM in decibels, -10 log10(1 - SSIM), which spreads the
// values close to 1 as PSNR spreads small errors, and the curve is linear
// in it between encodings. An encoding with an SSIM of 1, which has no
// such value, is left out. SizeRatio returns an error when a set has fewer
// than two encodings on its frontier, or the sets share no range of SSIM.
func SizeRatio(a, b []RatePoint) (ratio, minSSIM, maxSSIM float64, err error) {
	ca, err := rateCurve(a)
	if err != nil {
		return 0, 0, 0, err
	}
	cb, err := rateCurve(b)
	if err != nil {
		return 0, 0, 0, err
	}
	lo := max(ca[0].q, cb[0].q)
	hi := min(ca[len(ca)-1].q, cb[len(cb)-1].q)
	if !(lo < hi) {
		return 0, 0, 0, fmt.Errorf("imagetest: the encodings share no range of SSIM: %.4f to %.4f against %.4f to %.4f",
			fromDB(ca[0].q), fromDB(ca[len(ca)-1].q), fromDB(cb[0].q), fromDB(cb[len(cb)-1].q))
	}

	// The difference of the two curves is linear between the qualities of
	// their encodings, so the trapezoid rule over those qualities
	// integrates it exactly.
	qs := []float64{lo, hi}
	for _, c := range [][]curvePoint{ca, cb} {
		for _, p := range c {
			if lo < p.q && p.q < hi {
				qs = append(qs, p.q)
			}
		}
	}
	slices.Sort(qs)
	qs = slices.Compact(qs)
	diff := func(q float64) float64 { return interpolate(ca, q) - interpolate(cb, q) }
	var area float64
	for i := 1; i < len(qs); i++ {
		area += (qs[i] - qs[i-1]) * (diff(qs[i-1]) + diff(qs[i])) / 2
	}
	return math.Exp(area / (hi - lo)), fromDB(lo), fromDB(hi), nil
}

// curvePoint is a RatePoint as SizeRatio interpolates it: q is the SSIM in
// decibels and r the natural logarithm of the size.
type curvePoint struct{ q, r float64 }

func toDB(ssim float64) float64 { return -10 * math.Log10(1-ssim) }

func fromDB(q float64) float64 { return 1 - math.Pow(10, -q/10) }

var errShortCurve = errors.New("imagetest: fewer than two encodings of distinct size and SSIM below 1")

// rateCurve returns the rate-quality frontier of ps, in increasing order of
// size and of quality.
func rateCurve(ps []RatePoint) ([]curvePoint, error) {
	ps = slices.Clone(ps)
	// By size, and the best quality first among encodings of one size.
	slices.SortFunc(ps, func(x, y RatePoint) int {
		if x.Bytes != y.Bytes {
			return x.Bytes - y.Bytes
		}
		switch {
		case x.SSIM > y.SSIM:
			return -1
		case x.SSIM < y.SSIM:
			return 1
		}
		return 0
	})
	var c []curvePoint
	for _, p := range ps {
		if p.Bytes <= 0 || !(p.SSIM < 1) || math.IsNaN(p.SSIM) {
			continue
		}
		q := toDB(p.SSIM)
		if len(c) > 0 && q <= c[len(c)-1].q {
			continue
		}
		c = append(c, curvePoint{q: q, r: math.Log(float64(p.Bytes))})
	}
	if len(c) < 2 {
		return nil, errShortCurve
	}
	return c, nil
}

// interpolate returns the logarithmic size of curve c at quality q, which
// lies within the range of c.
func interpolate(c []curvePoint, q float64) float64 {
	i, _ := slices.BinarySearchFunc(c, q, func(p curvePoint, q float64) int {
		switch {
		case p.q < q:
			return -1
		case p.q > q:
			return 1
		}
		return 0
	})
	switch {
	case i == 0:
		return c[0].r
	case i == len(c):
		return c[len(c)-1].r
	}
	p0, p1 := c[i-1], c[i]
	return p0.r + (p1.r-p0.r)*(q-p0.q)/(p1.q-p0.q)
}
