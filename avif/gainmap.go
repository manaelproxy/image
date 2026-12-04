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

package avif

import (
	"fmt"

	"manael.org/x/image/internal/gainmap"
)

// HDR reconstructs the rendition of m for a display whose max display
// boost, the ratio of its HDR white point to its SDR white point, is
// maxDisplayBoost, as ultrahdr.Image.HDR does: Ultra HDR v1.1, "Use the
// gain map to create the adapted HDR rendition". The gain map is applied
// in full on a display whose boost reaches 2^HDRCapacityMax, not at all at
// or below 2^HDRCapacityMin, which shows the base image, and in proportion
// to log2(maxDisplayBoost) in between. maxDisplayBoost is at least 1, and
// math.Inf(1) gives the alternate rendition in full.
//
// The base image is converted to linear light as HDRImage.Linear converts
// it, with ReferenceWhite and DefaultHLGPeak, so that an ICC profile, or
// colour primaries or transfer characteristics that Color.Space does not
// convert, return its UnsupportedError: libavif does not tone map an
// image with an ICC profile either (avifImageApplyGainMap in
// src/gainmap.c). The gain map is sampled at each pixel of the base image
// with bilinear interpolation and applied in the colour space of the base
// image, or, when Metadata.UseBaseColorSpace is false, in that of the
// alternate rendition, to which the base image is converted first, as
// libavif applies it (avifRGBImageApplyGainMap in src/gainmap.c). The
// alternate rendition gives no colour space when its colour primaries
// are 2, unspecified, or 0, and then the base image's is used, as libavif
// uses it; an ICC profile of the alternate rendition, or primaries other
// than those of BT709, DisplayP3 and BT2100, return an UnsupportedError
// then. The result has the primaries of the colour space the gain map is
// applied in, and is not clipped or tone-mapped.
//
// HDR returns ErrNoGainMap when m has no gain map, and an UnsupportedError,
// before it reads a pixel, when one of its buffers would take more bytes
// than an int counts. It allocates two linear images of 12 bytes per pixel
// of the base image, and up to 12 bytes per pixel of the gain map, and
// does a fixed amount of work for each pixel.
func (m *GainMapImage) HDR(maxDisplayBoost float64) (*LinearImage, error) {
	if m.GainMap == nil || m.Metadata == nil {
		return nil, ErrNoGainMap
	}
	var alt Primaries
	if !m.Metadata.UseBaseColorSpace {
		var err error
		if alt, err = m.Alternate.alternatePrimaries(); err != nil {
			return nil, err
		}
	}
	base, err := (&HDRImage{Pixels: m.Base, Color: m.Color}).Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		return nil, err
	}
	if alt != 0 && alt != base.Primaries {
		if err := base.ConvertPrimaries(alt); err != nil {
			return nil, err
		}
	}
	md := m.Metadata.internal()
	out, err := gainmap.Apply(base.internal(), m.GainMap, &md, maxDisplayBoost)
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: base.Primaries}, nil
}

// alternatePrimaries returns the primaries of the alternate rendition
// that c describes, as HDR uses them, or 0 when it gives none.
func (c *Color) alternatePrimaries() (Primaries, error) {
	if len(c.ICCProfile) != 0 {
		return 0, UnsupportedError("colour space of the ICC profile of the alternate rendition")
	}
	switch c.CICP.ColorPrimaries {
	case 0, 2:
		return 0, nil
	}
	p, _, err := (CICP{ColorPrimaries: c.CICP.ColorPrimaries, TransferCharacteristics: cicpSRGB}).space()
	if err != nil {
		return 0, UnsupportedError(fmt.Sprintf("colour primaries %d of the alternate rendition", c.CICP.ColorPrimaries))
	}
	return p, nil
}

// internal returns md as internal/gainmap takes it.
func (md *GainMapMetadata) internal() gainmap.Metadata {
	return gainmap.Metadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
	}
}
