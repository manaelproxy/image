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
	"math"

	"manael.org/x/image/internal/hdrcolor"
)

// FormatError reports metadata, or a gain map, that the format does not
// allow. The Ultra HDR decoder returns it for a file whose metadata or gain
// map is invalid; Ultra HDR v1.1, "Handle invalid metadata", says that
// such a gain map is ignored and the base image displayed.
type FormatError string

func (e FormatError) Error() string { return "gainmap: invalid format: " + string(e) }

// UnsupportedError reports a valid gain map that the package does not
// apply, such as one larger than the base image.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "gainmap: unsupported feature: " + string(e) }

// checkBuffer is hdrcolor.CheckBuffer, for the buffers of the gain map, with
// its error as an UnsupportedError of this package.
func checkBuffer(w, h, size int, limit uint64) error {
	err := hdrcolor.CheckBuffer(w, h, size, limit)
	if ue, ok := err.(hdrcolor.UnsupportedError); ok {
		return UnsupportedError(ue)
	}
	return err
}

// Metadata describes how a gain map relates the base rendition to the
// alternate one. The fields are those of the hdrgm XMP metadata, Ultra HDR
// v1.1, "HDR Gain map metadata", with the same units: GainMapMin,
// GainMapMax, HDRCapacityMin and HDRCapacityMax are base-2 logarithms of
// boosts, not the boosts themselves.
//
// The per-channel fields hold the red, green and blue values in that
// order. Metadata that gives one value for all channels repeats it, as
// Uniform does.
type Metadata struct {
	// GainMapMin and GainMapMax are log2 of the minimum and maximum
	// content boost, the gains that a recovery value of 0.0 and 1.0
	// stand for.
	GainMapMin, GainMapMax [3]float64
	// Gamma is the gamma that the recovery values are encoded with.
	Gamma [3]float64
	// OffsetSDR and OffsetHDR are added to the base rendition and
	// subtracted from the result, so that black pixels have a gain.
	OffsetSDR, OffsetHDR [3]float64
	// HDRCapacityMin and HDRCapacityMax are log2 of the display boosts
	// at which the gain map starts to be applied and is applied in full.
	HDRCapacityMin, HDRCapacityMax float64
	// BaseRenditionIsHDR reports that the base rendition is the HDR one
	// and the gain map produces the SDR rendition from it. The hdrgm XMP
	// metadata requires it to be false; ISO 21496-1 metadata can set it.
	BaseRenditionIsHDR bool
}

// The defaults of the optional hdrgm fields, Ultra HDR v1.1, "HDR Gain map
// metadata".
const (
	DefaultGainMapMin     = 0.0
	DefaultGamma          = 1.0
	DefaultOffset         = 1.0 / 64
	DefaultHDRCapacityMin = 0.0
)

// Uniform returns metadata that gives the same value for every channel,
// the form that a single hdrgm value takes. The optional fields take
// their defaults, and HDRCapacityMax is set to GainMapMax, as the tip
// under "HDR Gain map metadata" recommends.
func Uniform(gainMapMax float64) Metadata {
	var md Metadata
	for c := range 3 {
		md.GainMapMin[c] = DefaultGainMapMin
		md.GainMapMax[c] = gainMapMax
		md.Gamma[c] = DefaultGamma
		md.OffsetSDR[c] = DefaultOffset
		md.OffsetHDR[c] = DefaultOffset
	}
	md.HDRCapacityMin = DefaultHDRCapacityMin
	md.HDRCapacityMax = gainMapMax
	return md
}

// Validate checks the constraints that Ultra HDR v1.1, "HDR Gain map
// metadata", places on each field, and returns a FormatError for the first
// that fails. Nothing is adjusted: invalid metadata is an error, because
// "Handle invalid metadata" makes it a reason to ignore the gain map.
//
//   - Every field is finite.
//   - GainMapMin is at most GainMapMax, channel by channel.
//   - Gamma is greater than 0.
//   - OffsetSDR, OffsetHDR and HDRCapacityMin are 0 or greater.
//   - HDRCapacityMax is greater than HDRCapacityMin, so that the weight
//     formula of "Use the gain map to create the adapted HDR rendition"
//     does not divide by zero or a negative number.
//
// A negative GainMapMin is valid: the specification's own example has one,
// for a gain map that darkens part of the image.
func (md *Metadata) Validate() error {
	names := [...]string{"red", "green", "blue"}
	for c := range 3 {
		for _, f := range []struct {
			name string
			v    float64
		}{
			{"GainMapMin", md.GainMapMin[c]},
			{"GainMapMax", md.GainMapMax[c]},
			{"Gamma", md.Gamma[c]},
			{"OffsetSDR", md.OffsetSDR[c]},
			{"OffsetHDR", md.OffsetHDR[c]},
		} {
			if !hdrcolor.Finite(f.v) {
				return FormatError(fmt.Sprintf("%s of the %s channel is not finite", f.name, names[c]))
			}
		}
		if md.GainMapMin[c] > md.GainMapMax[c] {
			return FormatError(fmt.Sprintf("GainMapMin %g is greater than GainMapMax %g in the %s channel",
				md.GainMapMin[c], md.GainMapMax[c], names[c]))
		}
		if !(md.Gamma[c] > 0) {
			return FormatError(fmt.Sprintf("Gamma %g of the %s channel is not greater than 0", md.Gamma[c], names[c]))
		}
		if md.OffsetSDR[c] < 0 {
			return FormatError(fmt.Sprintf("OffsetSDR %g of the %s channel is negative", md.OffsetSDR[c], names[c]))
		}
		if md.OffsetHDR[c] < 0 {
			return FormatError(fmt.Sprintf("OffsetHDR %g of the %s channel is negative", md.OffsetHDR[c], names[c]))
		}
	}
	if !hdrcolor.Finite(md.HDRCapacityMin) || !hdrcolor.Finite(md.HDRCapacityMax) {
		return FormatError("HDRCapacityMin or HDRCapacityMax is not finite")
	}
	if md.HDRCapacityMin < 0 {
		return FormatError(fmt.Sprintf("HDRCapacityMin %g is negative", md.HDRCapacityMin))
	}
	if !(md.HDRCapacityMax > md.HDRCapacityMin) {
		return FormatError(fmt.Sprintf("HDRCapacityMax %g is not greater than HDRCapacityMin %g",
			md.HDRCapacityMax, md.HDRCapacityMin))
	}
	return nil
}

// uniform reports whether every channel has the same metadata.
func (md *Metadata) uniform() bool {
	for c := 1; c < 3; c++ {
		if md.GainMapMin[c] != md.GainMapMin[0] || md.GainMapMax[c] != md.GainMapMax[0] ||
			md.Gamma[c] != md.Gamma[0] || md.OffsetSDR[c] != md.OffsetSDR[0] ||
			md.OffsetHDR[c] != md.OffsetHDR[0] {
			return false
		}
	}
	return true
}

// Weight returns the weight factor with which the gain map is applied on a
// display whose max display boost, the ratio of its HDR white point to its
// SDR white point, is maxDisplayBoost: Ultra HDR v1.1, "Use the gain map to
// create the adapted HDR rendition",
//
//	unclamped_weight_factor = (log2(max_display_boost) - hdr_capacity_min)
//	                        / (hdr_capacity_max - hdr_capacity_min)
//	weight_factor = clamp(unclamped_weight_factor, 0.0, 1.0)
//
// and 1 - weight_factor when the base rendition is HDR. The weight is 0 at
// or below a boost of HDRCapacityMin, which shows the SDR rendition, and 1
// at or above HDRCapacityMax, which shows the HDR rendition.
//
// The specification's "Definitions" make the max display boost at least
// 1.0, since a display shows HDR white at least as bright as SDR white, so
// a smaller or NaN boost is an error; +Inf stands for a display without a
// limit. The metadata is validated first.
func (md *Metadata) Weight(maxDisplayBoost float64) (float64, error) {
	if err := md.Validate(); err != nil {
		return 0, err
	}
	if !(maxDisplayBoost >= 1) {
		return 0, fmt.Errorf("gainmap: max display boost %g is less than 1", maxDisplayBoost)
	}
	w := (math.Log2(maxDisplayBoost) - md.HDRCapacityMin) / (md.HDRCapacityMax - md.HDRCapacityMin)
	w = min(max(w, 0), 1)
	if md.BaseRenditionIsHDR {
		w = 1 - w
	}
	return w, nil
}
