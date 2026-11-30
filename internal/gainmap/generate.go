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
	"image"
	"math"

	"manael.org/x/image/internal/hdrcolor"
)

// DefaultScale is the factor by which DefaultOptions makes the gain map
// smaller than the base image along each dimension, the 1/16 of the size
// that Ultra HDR v1.1, "Gain map generation", recommends.
const DefaultScale = 4

// log2GainLimit bounds the log2 of every gain that Generate stores, so
// that GainMapMin and GainMapMax stay finite and moderate where one
// rendition is nearly black and the other is not, and the gain map
// multiplies a sample by at most 2^16 when it is applied. That is far beyond what a display shows:
// libultrahdr limits the gains to [-14.3, 15.6] (generateGainMap in
// jpegr.cpp).
const log2GainLimit = 16

// minHDRCapacity is the least HDRCapacityMax that Generate writes, as a
// log2. HDRCapacityMax must be greater than HDRCapacityMin, which is 0;
// when the HDR rendition is nowhere brighter than the SDR one, GainMapMax
// is 0 and cannot serve, and the gain map is applied in full from a
// display boost of 2^(1/64) instead.
const minHDRCapacity = 1.0 / 64

// Options are the choices that Ultra HDR v1.1, "Gain map generation",
// leaves to the encoder. DefaultOptions returns the ones that section
// recommends. GainMapMin, GainMapMax, HDRCapacityMin and HDRCapacityMax are
// not options: Generate derives them from the two renditions.
type Options struct {
	// Scale is the factor by which the gain map is smaller than the
	// base image along each dimension: a w × h base image has a gain map
	// of ⌈w/Scale⌉ × ⌈h/Scale⌉. It is at least 1, and a Scale larger
	// than the base image gives a gain map of one pixel along that
	// dimension.
	Scale int
	// MultiChannel selects a gain map with a gain for each of red,
	// green and blue, rather than one for the luminance. The section
	// says "Use a single-channel gain map whenever possible".
	MultiChannel bool
	// Gamma is the map_gamma the recovery values are encoded with,
	// greater than 0.
	Gamma float64
	// OffsetSDR and OffsetHDR are offset_sdr and offset_hdr, 0 or
	// greater, added to the SDR and HDR renditions before their ratio
	// is taken.
	OffsetSDR, OffsetHDR float64
}

// DefaultOptions returns the options that Ultra HDR v1.1, "Gain map
// generation", recommends in its tips: a single-channel gain map of 1/16
// of the base image's size, a map_gamma of 1.0, and offsets of 1/64.
func DefaultOptions() Options {
	return Options{Scale: DefaultScale, Gamma: DefaultGamma, OffsetSDR: DefaultOffset, OffsetHDR: DefaultOffset}
}

// validate checks the options against the constraints of Ultra HDR v1.1,
// "HDR Gain map metadata", on the fields they become.
func (o *Options) validate() error {
	if o.Scale < 1 {
		return fmt.Errorf("gainmap: scale %d is less than 1", o.Scale)
	}
	if !(o.Gamma > 0) || !hdrcolor.Finite(o.Gamma) {
		return fmt.Errorf("gainmap: gamma %g is not a finite number greater than 0", o.Gamma)
	}
	if !(o.OffsetSDR >= 0) || !hdrcolor.Finite(o.OffsetSDR) || !(o.OffsetHDR >= 0) || !hdrcolor.Finite(o.OffsetHDR) {
		return fmt.Errorf("gainmap: offsets %g and %g are not finite numbers of 0 or greater", o.OffsetSDR, o.OffsetHDR)
	}
	return nil
}

// boxTap is the share of one base pixel in the gain map pixels along one
// axis: weights w0 and w1 in gain map pixels i and i+1.
type boxTap struct {
	i      int
	w0, w1 float64
}

// boxTaps returns the area weights with which each of n base pixels along
// an axis contributes to m ≤ n gain map pixels. Gain map pixel i covers
// the base pixels from i·n/m to (i+1)·n/m, the area whose centre Apply
// samples it at (see taps), so a base pixel, of length 1 against the n/m
// of a gain map pixel, falls in at most two of them. The weights are the
// lengths of the overlaps scaled by m, which are whole numbers, and the
// weights of each gain map pixel sum to n.
func boxTaps(n, m int) []boxTap {
	t := make([]boxTap, n)
	nn, mm := int64(n), int64(m)
	for x := range t {
		lo, hi := int64(x)*mm, int64(x+1)*mm
		i := lo / nn
		edge := (i + 1) * nn
		if hi <= edge {
			t[x] = boxTap{i: int(i), w0: float64(mm)}
		} else {
			t[x] = boxTap{i: int(i), w0: float64(edge - lo), w1: float64(hi - edge)}
		}
	}
	return t
}

// Generate computes a gain map, and the metadata that describes it, from
// an SDR rendition and an HDR rendition of the same image, as Ultra HDR
// v1.1, "Gain map generation", defines it. sdr is the linear SDR
// rendition, which becomes the base image, as hdrcolor.FromSRGB returns
// it; hdr is the linear HDR rendition, with 1.0 at the SDR white point, as
// hdrcolor.FromPQ and hdrcolor.FromHLG return it. o may be nil for
// DefaultOptions.
//
// The two must have the same dimensions and the same primaries, since
// "the color profile of the SDR image defines the color space of the HDR
// image": a caller with an HDR rendition in other primaries converts it
// with hdrcolor.ConvertPrimaries first. SDR samples must lie in [0, 1],
// the range of SDR. HDR samples may be anything finite; a negative one,
// which hdrcolor.ConvertPrimaries gives a colour outside the gamut, counts
// as 0, as libultrahdr clips it (clipNegatives in generateGainMap,
// jpegr.cpp).
// Generate returns an error for a sample that breaks these rules and for
// invalid options, and an UnsupportedError for a gain map whose
// accumulators take more bytes than an int counts.
//
// A single-channel gain map, the default, holds the gain of the luminance
// of each pixel, from the luminance coefficients of the primaries; a
// multi-channel one the gain of each channel:
//
//	pixel_gain(x, y) = (Yhdr(x, y) + offset_hdr) / (Ysdr(x, y) + offset_sdr)
//
// A gain map smaller than the base image is computed from the renditions
// averaged in linear light over the area of each gain map pixel, a box
// filter. The section requires a filter that is "bilinear or better", and
// the box filter takes in every pixel of the base image, where bilinear
// sampling at the centre of each gain map pixel would skip all but four
// of them. A gain map pixel covers the area of the base image whose centre
// Apply samples it at. The gains are then encoded relative to their range,
//
//	log_recovery(x, y) = (log2(pixel_gain(x, y)) - map_min_log2)
//	                   / (map_max_log2 - map_min_log2)
//	recovery(x, y) = pow(clamp(log_recovery(x, y), 0.0, 1.0), map_gamma)
//	encoded_recovery(x, y) = floor(recovery(x, y) * 255.0 + 0.5)
//
// in an *image.Gray for a single-channel gain map and an opaque
// *image.NRGBA for a multi-channel one, with bounds starting at (0, 0).
//
// The returned metadata follows the section and the tip under "HDR Gain
// map metadata":
//
//   - GainMapMin and GainMapMax are the least and greatest log2 gain of
//     the gain map, per channel for a multi-channel one, so that the
//     gain map uses its whole range. GainMapMax is at least 0 and
//     GainMapMin at most 0, because the section requires a max content
//     boost of at least 1.0 and a min content boost of at most 1.0.
//     Both are limited to [-16, 16].
//   - Gamma, OffsetSDR and OffsetHDR are those of the options, the same
//     for every channel.
//   - HDRCapacityMin is 0, the greater of GainMapMin and 0, and
//     HDRCapacityMax is the greatest GainMapMax, so that a display shows
//     the whole HDR rendition once its boost reaches the greatest gain.
//     HDRCapacityMax is at least 1/64, since it must be greater than
//     HDRCapacityMin (see minHDRCapacity).
//   - BaseRenditionIsHDR is false, as hdrgm requires.
//
// The pixel gain is undefined where Ysdr(x, y) + offset_sdr is 0; Generate
// takes it as 1.0, as the section suggests. Where Yhdr(x, y) + offset_hdr
// is 0, the gain is 0 and its log2 is not finite; Generate leaves it out
// of the range and encodes it as 0, GainMapMin, the greatest attenuation
// the gain map can store, as the section suggests.
//
// Generate reads each pixel of both renditions once, and allocates the
// gain map and two accumulators of its size in float64, so its time is
// proportional to the size of the base image and its memory to that of
// the gain map. The package documentation describes the error of the
// result.
func Generate(sdr, hdr *hdrcolor.Image, o *Options) (image.Image, *Metadata, error) {
	if err := sdr.Check(); err != nil {
		return nil, nil, err
	}
	if err := hdr.Check(); err != nil {
		return nil, nil, err
	}
	opts := DefaultOptions()
	if o != nil {
		opts = *o
	}
	if err := opts.validate(); err != nil {
		return nil, nil, err
	}
	w, h := sdr.Rect.Dx(), sdr.Rect.Dy()
	if hw, hh := hdr.Rect.Dx(), hdr.Rect.Dy(); hw != w || hh != h {
		return nil, nil, fmt.Errorf("gainmap: HDR rendition %dx%d does not have the size of the %dx%d SDR rendition", hw, hh, w, h)
	}
	if hdr.Primaries != sdr.Primaries {
		return nil, nil, fmt.Errorf("gainmap: HDR rendition in %v primaries, the SDR rendition in %v", hdr.Primaries, sdr.Primaries)
	}
	mw, mh := (w-1)/opts.Scale+1, (h-1)/opts.Scale+1
	ch := 1
	if opts.MultiChannel {
		ch = 3
	}

	// The accumulators take 8 bytes for each sample of the gain map,
	// more than the gain map image itself, of at most 4.
	if err := checkBuffer(mw, mh, 8*ch, hdrcolor.MaxBuffer); err != nil {
		return nil, nil, err
	}

	// Accumulate both renditions over the area of each gain map pixel,
	// one row of the base image at a time.
	lum := sdr.Primaries.Luminance()
	xt, yt := boxTaps(w, mw), boxTaps(h, mh)
	accS := make([]float64, mw*mh*ch)
	accH := make([]float64, mw*mh*ch)
	rowS := make([]float64, mw*ch)
	rowH := make([]float64, mw*ch)
	for y := range h {
		clear(rowS)
		clear(rowH)
		src := sdr.Pix[y*sdr.Stride : y*sdr.Stride+3*w]
		alt := hdr.Pix[y*hdr.Stride : y*hdr.Stride+3*w]
		for x := range w {
			var s, a [3]float64
			for c := range 3 {
				s[c], a[c] = float64(src[3*x+c]), float64(alt[3*x+c])
				if !(s[c] >= 0 && s[c] <= 1) {
					return nil, nil, fmt.Errorf("gainmap: sample %g of the SDR rendition at (%d, %d) is not in [0, 1]",
						s[c], sdr.Rect.Min.X+x, sdr.Rect.Min.Y+y)
				}
				if !hdrcolor.Finite(a[c]) {
					return nil, nil, fmt.Errorf("gainmap: sample %g of the HDR rendition at (%d, %d) is not finite",
						a[c], hdr.Rect.Min.X+x, hdr.Rect.Min.Y+y)
				}
				a[c] = max(a[c], 0)
			}
			if ch == 1 {
				s[0] = lum[0]*s[0] + lum[1]*s[1] + lum[2]*s[2]
				a[0] = lum[0]*a[0] + lum[1]*a[1] + lum[2]*a[2]
			}
			t := xt[x]
			for c := range ch {
				rowS[t.i*ch+c] += t.w0 * s[c]
				rowH[t.i*ch+c] += t.w0 * a[c]
				if t.w1 != 0 {
					rowS[(t.i+1)*ch+c] += t.w1 * s[c]
					rowH[(t.i+1)*ch+c] += t.w1 * a[c]
				}
			}
		}
		t := yt[y]
		for k := range rowS {
			accS[t.i*mw*ch+k] += t.w0 * rowS[k]
			accH[t.i*mw*ch+k] += t.w0 * rowH[k]
			if t.w1 != 0 {
				accS[(t.i+1)*mw*ch+k] += t.w1 * rowS[k]
				accH[(t.i+1)*mw*ch+k] += t.w1 * rowH[k]
			}
		}
	}

	// The log2 gain of each gain map sample, kept in accS, and its
	// range per channel. The weights of a gain map pixel sum to w·h.
	area := float64(w) * float64(h)
	lo := [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi := [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for k := range accS {
		c := k % ch
		g := logGain(accS[k]/area+opts.OffsetSDR, accH[k]/area+opts.OffsetHDR)
		accS[k] = g
		if !math.IsInf(g, -1) {
			lo[c], hi[c] = min(lo[c], g), max(hi[c], g)
		}
	}

	md := &Metadata{HDRCapacityMin: 0, HDRCapacityMax: minHDRCapacity}
	for c := range 3 {
		mc := min(c, ch-1)
		// A channel whose every gain is 0 has no finite gain; its
		// range is then [0, 0].
		md.GainMapMin[c] = max(min(lo[mc], 0), -log2GainLimit)
		md.GainMapMax[c] = min(max(hi[mc], 0), log2GainLimit)
		md.Gamma[c] = opts.Gamma
		md.OffsetSDR[c] = opts.OffsetSDR
		md.OffsetHDR[c] = opts.OffsetHDR
		md.HDRCapacityMax = max(md.HDRCapacityMax, md.GainMapMax[c])
	}

	var gm image.Image
	var pix []uint8
	stride, step := mw, 1
	if ch == 1 {
		g := image.NewGray(image.Rect(0, 0, mw, mh))
		gm, pix = g, g.Pix
	} else {
		g := image.NewNRGBA(image.Rect(0, 0, mw, mh))
		gm, pix, stride, step = g, g.Pix, 4*mw, 4
		for i := 3; i < len(pix); i += 4 {
			pix[i] = 0xff
		}
	}
	for j := range mh {
		for i := range mw {
			for c := range ch {
				v := encodeRecovery(accS[(j*mw+i)*ch+c], md.GainMapMin[c], md.GainMapMax[c], opts.Gamma)
				pix[j*stride+i*step+c] = v
			}
		}
	}
	return gm, md, nil
}

// logGain returns log2(num/den), the log2 of pixel_gain for the offset
// renditions num and den, both 0 or greater: 0 where den is 0, which
// takes the gain as 1.0, and -Inf where only num is 0. Otherwise it is
// clamped to [-log2GainLimit, log2GainLimit], and computed as a difference
// of logarithms so that the ratio cannot overflow.
func logGain(den, num float64) float64 {
	switch {
	case den == 0:
		return 0
	case num == 0:
		return math.Inf(-1)
	}
	return min(max(math.Log2(num)-math.Log2(den), -log2GainLimit), log2GainLimit)
}

// encodeRecovery encodes the log2 gain g for a gain map whose range is
// [lo, hi] and whose gamma is gamma, Ultra HDR v1.1, "Gain map
// generation":
//
//	log_recovery = (g - map_min_log2) / (map_max_log2 - map_min_log2)
//	recovery = pow(clamp(log_recovery, 0.0, 1.0), map_gamma)
//	encoded_recovery = floor(recovery * 255.0 + 0.5)
//
// An empty range, where every gain is 1.0, encodes everything as 0.
func encodeRecovery(g, lo, hi, gamma float64) uint8 {
	if !(hi > lo) {
		return 0
	}
	r := min(max((g-lo)/(hi-lo), 0), 1)
	if gamma != 1 {
		r = math.Pow(r, gamma)
	}
	return uint8(math.Floor(r*255 + 0.5))
}
