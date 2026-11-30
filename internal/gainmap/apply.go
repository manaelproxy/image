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
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"

	"manael.org/x/image/internal/hdrcolor"
)

// recovery is a gain map image as recovery values in [0, 1], one or three
// per pixel, with the depth it was coded with.
type recovery struct {
	pix      []float32
	w, h     int
	channels int
	eightBit bool
}

// CheckDimensions checks the size of a gain map against that of the base
// image. Ultra HDR v1.1, "Gain map generation", lets the gain map have any
// resolution, which a decoder samples "over the range of the primary image
// width and height", and says that it "needs a similar aspect ratio to the
// primary image". A gain map larger than the base image is rejected as
// unsupported, so that the work and memory of Apply stay proportional to
// the base image. Its aspect ratio must be that of the base image scaled
// by one factor in both directions and each dimension rounded to a whole
// pixel: there must be a scale s with |mw - w/s| < 1 and |mh - h/s| < 1,
// which holds exactly when |w·mh - h·mw| < w + h.
//
// Apply checks it, and the Ultra HDR decoder checks it from the headers of
// the gain map image before decoding it, so that a gain map it would
// reject costs no memory.
func CheckDimensions(w, h, mw, mh int) error {
	if mw > w || mh > h {
		return UnsupportedError(fmt.Sprintf("gain map %dx%d is larger than the %dx%d base image", mw, mh, w, h))
	}
	d := int64(w)*int64(mh) - int64(h)*int64(mw)
	if d < 0 {
		d = -d
	}
	if d >= int64(w)+int64(h) {
		return FormatError(fmt.Sprintf("gain map %dx%d does not have the aspect ratio of the %dx%d base image", mw, mh, w, h))
	}
	return nil
}

// newRecovery reads the recovery values of a gain map image, Ultra HDR
// v1.1, "Use the gain map to create the adapted HDR rendition":
// recovery = encoded_recovery / 255.0 for an 8-bit image, which is how the
// specification stores it, and the value divided by 65535 for a 16-bit
// one. *image.Gray and *image.Gray16 are single-channel gain maps; any
// other image is a multi-channel gain map of its red, green and blue
// samples, with a *image.YCbCr converted without rounding to 8 bits. It
// returns an UnsupportedError, before reading any pixel, when the recovery
// values take more than hdrcolor.MaxBuffer bytes.
func newRecovery(gm image.Image) (*recovery, error) {
	b := gm.Bounds()
	r := &recovery{w: b.Dx(), h: b.Dy(), channels: 3}
	switch gm.(type) {
	case *image.Gray, *image.Gray16:
		r.channels = 1
	}
	if err := checkBuffer(r.w, r.h, 4*r.channels, hdrcolor.MaxBuffer); err != nil {
		return nil, err
	}
	switch s := gm.(type) {
	case *image.Gray:
		r.eightBit = true
		r.pix = make([]float32, r.w*r.h)
		for y := range r.h {
			row := s.Pix[s.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range r.w {
				r.pix[y*r.w+x] = float32(row[x]) / 255
			}
		}
	case *image.Gray16:
		r.pix = make([]float32, r.w*r.h)
		for y := range r.h {
			row := s.Pix[s.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range r.w {
				r.pix[y*r.w+x] = float32(uint16(row[2*x])<<8|uint16(row[2*x+1])) / 0xffff
			}
		}
	case *image.YCbCr:
		r.pix = make([]float32, 3*r.w*r.h)
		for y := range r.h {
			for x := range r.w {
				px, py := b.Min.X+x, b.Min.Y+y
				c := s.COffset(px, py)
				cr, cg, cb := hdrcolor.YCbCrToRGB(s.Y[s.YOffset(px, py)], s.Cb[c], s.Cr[c])
				i := 3 * (y*r.w + x)
				r.pix[i], r.pix[i+1], r.pix[i+2] = float32(cr), float32(cg), float32(cb)
			}
		}
	case *image.NRGBA:
		r.eightBit = true
		r.pix = make([]float32, 3*r.w*r.h)
		for y := range r.h {
			row := s.Pix[s.PixOffset(b.Min.X, b.Min.Y+y):]
			for x := range r.w {
				i := 3 * (y*r.w + x)
				r.pix[i] = float32(row[4*x]) / 255
				r.pix[i+1] = float32(row[4*x+1]) / 255
				r.pix[i+2] = float32(row[4*x+2]) / 255
			}
		}
	default:
		r.pix = make([]float32, 3*r.w*r.h)
		for y := range r.h {
			for x := range r.w {
				c := color.NRGBA64Model.Convert(gm.At(b.Min.X+x, b.Min.Y+y)).(color.NRGBA64)
				i := 3 * (y*r.w + x)
				r.pix[i] = float32(c.R) / 0xffff
				r.pix[i+1] = float32(c.G) / 0xffff
				r.pix[i+2] = float32(c.B) / 0xffff
			}
		}
	}
	return r, nil
}

// tap is where one output coordinate samples the gain map along one
// axis: between samples i0 and i1, at fraction f from i0.
type tap struct {
	i0, i1 int
	f      float64
}

// taps returns the bilinear taps along an axis of n output pixels that
// samples a gain map of m pixels. Pixel centres are aligned, so output
// pixel x samples the gain map at u = (x + 0.5)·m/n − 0.5, clamped to the
// first and last samples at the edges. u is computed as the exact
// fraction ((2x + 1)·m − n) / 2n, so that a gain map of the size of the
// base image is sampled at its own pixels, with f = 0.
//
// The specification requires "bilinear or better" and leaves the filter
// to the implementation. libultrahdr uses Shepard's inverse distance
// weighting instead, at u = x·m/n (sampleMap in gainmapmath.cpp), so the
// two agree exactly only where the gain map has the size of the base
// image; internal/interop documents how they are compared otherwise.
func taps(n, m int) []tap {
	t := make([]tap, n)
	den := 2 * int64(n)
	for x := range t {
		num := (2*int64(x)+1)*int64(m) - int64(n)
		var i int
		var f float64
		if num > 0 {
			i = int(num / den)
			f = float64(num%den) / float64(den)
		}
		if i >= m-1 {
			i, f = m-1, 0
		}
		t[x] = tap{i0: i, i1: min(i+1, m-1), f: f}
	}
	return t
}

// channelGain converts recovery values to linear gains for one channel
// and one weight, Ultra HDR v1.1, "Use the gain map to create the adapted
// HDR rendition":
//
//	log_recovery = pow(recovery, 1.0 / map_gamma)
//	log_boost = gain_map_min * (1.0f - log_recovery)
//	          + gain_map_max * log_recovery
//	gain = exp2(log_boost * weight_factor)
type channelGain struct {
	invGamma, min, max, weight float64
	table                      *[256]float64 // gains of the 8-bit recovery values
}

func newChannelGain(md *Metadata, c int, weight float64, eightBit bool) channelGain {
	g := channelGain{invGamma: 1 / md.Gamma[c], min: md.GainMapMin[c], max: md.GainMapMax[c], weight: weight}
	if eightBit {
		g.table = new([256]float64)
		for i := range g.table {
			g.table[i] = g.gain(float64(float32(i) / 255))
		}
	}
	return g
}

func (g *channelGain) gain(r float64) float64 {
	lr := r
	if g.invGamma != 1 {
		lr = math.Pow(r, g.invGamma)
	}
	return math.Exp2((g.min*(1-lr) + g.max*lr) * g.weight)
}

// Apply applies a gain map to a base image and returns the alternate
// rendition for a display whose max display boost is maxDisplayBoost, as
// Ultra HDR v1.1, "Use the gain map to create the adapted HDR rendition",
// defines it:
//
//	HDR(x, y) = (SDR(x, y) + offset_sdr) * exp2(log_boost(x, y) * weight_factor)
//	          - offset_hdr
//
// channel by channel, with the weight that Weight returns. base is the
// linear base rendition, as hdrcolor.FromSRGB returns it for an SDR base; the
// result has its bounds and primaries, since "the color profile of the
// SDR image defines the color space of the HDR image". When
// md.BaseRenditionIsHDR is set, base is the HDR rendition and the result
// is the SDR one, by the same formula: OffsetSDR is still added to the
// base and OffsetHDR subtracted from the result, which is how libultrahdr
// reads the base and alternate offsets of ISO 21496-1 metadata
// (gainmapMetadataFractionToFloat in gainmapmetadata.cpp).
//
// The gain map is sampled at each pixel of base by bilinear interpolation
// of its encoded values, before the gamma is undone, as the specification
// orders the steps; see taps. A single-channel gain map gives each channel
// the same recovery value, which the metadata of that channel converts to
// a gain. The gain map's bounds may start anywhere: its first pixel
// corresponds to the first pixel of base.
//
// Apply returns a FormatError for invalid metadata or a gain map whose
// aspect ratio is not that of base, and an UnsupportedError for a gain map
// larger than base, a result that a float32 cannot hold, such as an
// infinite gain from a GainMapMax of a thousand, or a result or recovery
// values that take more bytes than an int counts.
func Apply(base *hdrcolor.Image, gainMap image.Image, md *Metadata, maxDisplayBoost float64) (*hdrcolor.Image, error) {
	if err := base.Check(); err != nil {
		return nil, err
	}
	if md == nil {
		return nil, errors.New("gainmap: nil metadata")
	}
	weight, err := md.Weight(maxDisplayBoost)
	if err != nil {
		return nil, err
	}
	if gainMap == nil || gainMap.Bounds().Empty() {
		return nil, FormatError("empty gain map")
	}
	w, h := base.Rect.Dx(), base.Rect.Dy()
	mb := gainMap.Bounds()
	if err := CheckDimensions(w, h, mb.Dx(), mb.Dy()); err != nil {
		return nil, err
	}
	rec, err := newRecovery(gainMap)
	if err != nil {
		return nil, err
	}
	var gains [3]channelGain
	for c := range gains {
		gains[c] = newChannelGain(md, c, weight, rec.eightBit)
	}
	// A single-channel gain map with the same metadata for every channel
	// gives every channel the same gain, computed once.
	shared := rec.channels == 1 && md.uniform()
	xt, yt := taps(w, rec.w), taps(h, rec.h)
	// base holds as many samples as out, so out is not too large.
	out := hdrcolor.NewImage(base.Rect, base.Primaries)
	var r [3]float64
	for y := range h {
		ty := yt[y]
		row0 := rec.pix[ty.i0*rec.w*rec.channels:]
		row1 := rec.pix[ty.i1*rec.w*rec.channels:]
		src := base.Pix[y*base.Stride : y*base.Stride+3*w]
		dst := out.Pix[y*out.Stride : y*out.Stride+3*w]
		for x := range w {
			tx := xt[x]
			exact := tx.f == 0 && ty.f == 0
			for c := range rec.channels {
				a0, a1 := float64(row0[tx.i0*rec.channels+c]), float64(row0[tx.i1*rec.channels+c])
				b0, b1 := float64(row1[tx.i0*rec.channels+c]), float64(row1[tx.i1*rec.channels+c])
				r[c] = (1-ty.f)*((1-tx.f)*a0+tx.f*a1) + ty.f*((1-tx.f)*b0+tx.f*b1)
			}
			var gain float64
			for c := range 3 {
				rc := r[0]
				if rec.channels == 3 {
					rc = r[c]
				}
				g := &gains[c]
				switch {
				case shared && c > 0:
				case exact && g.table != nil:
					gain = g.table[int(rc*255+0.5)]
				default:
					gain = g.gain(rc)
				}
				s := float64(src[3*x+c])
				v := (s+md.OffsetSDR[c])*gain - md.OffsetHDR[c]
				f := float32(v)
				if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
					if !hdrcolor.Finite(s) {
						return nil, fmt.Errorf("gainmap: sample %g of the base image at (%d, %d) is not finite",
							s, base.Rect.Min.X+x, base.Rect.Min.Y+y)
					}
					return nil, UnsupportedError(fmt.Sprintf("the result %g at (%d, %d) is outside the range of float32",
						v, base.Rect.Min.X+x, base.Rect.Min.Y+y))
				}
				dst[3*x+c] = f
			}
		}
	}
	return out, nil
}
