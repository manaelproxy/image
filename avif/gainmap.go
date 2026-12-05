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
	"errors"
	"fmt"
	"image"
	"slices"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
)

// GainMapOptions are the choices that Ultra HDR v1.1, "Gain map
// generation", leaves to the encoder, for GenerateGainMap, as
// ultrahdr.GainMapOptions holds them. DefaultGainMapOptions returns the
// ones that section recommends; a GainMapOptions is best made from them,
// since its zero value has a Scale and a Gamma that GenerateGainMap
// rejects.
type GainMapOptions struct {
	// Primaries are those of the SDR rendition, the base image, which
	// the HDR rendition is converted to when it has others, so that the
	// gain map is applied in the colour space of the base image. 0 means
	// BT709, the primaries of sRGB.
	Primaries Primaries
	// Scale is the factor by which the gain map is smaller than the
	// base image along each dimension: a w × h base image has a gain
	// map of ⌈w/Scale⌉ × ⌈h/Scale⌉. It is at least 1.
	Scale int
	// MultiChannel selects a gain map with a gain for each of red,
	// green and blue, rather than one for the luminance. The section
	// says "Use a single-channel gain map whenever possible".
	MultiChannel bool
	// Gamma is the gamma the gain map is encoded with, greater than 0.
	Gamma float64
	// OffsetSDR and OffsetHDR are added to the SDR and HDR renditions
	// before their ratio is taken, 0 or greater.
	OffsetSDR, OffsetHDR float64
}

// DefaultGainMapOptions returns the options that Ultra HDR v1.1, "Gain map
// generation", recommends in its tips, which ultrahdr.DefaultGainMapOptions
// returns too: a single-channel gain map of a quarter of the base image's
// width and height, a gamma of 1.0 and offsets of 1/64, for an SDR
// rendition in BT709 primaries.
func DefaultGainMapOptions() GainMapOptions {
	d := gainmap.DefaultOptions()
	return GainMapOptions{
		Primaries: BT709, Scale: d.Scale, MultiChannel: d.MultiChannel,
		Gamma: d.Gamma, OffsetSDR: d.OffsetSDR, OffsetHDR: d.OffsetHDR,
	}
}

// GenerateGainMap computes the gain map that turns sdr, the SDR rendition,
// into hdr, the HDR rendition of the same image, and returns a
// GainMapImage of sdr with that gain map and its metadata, for
// EncodeGainMap to write. It generates the gain map as
// ultrahdr.GenerateGainMap does, by the formulas of Ultra HDR v1.1, "Gain
// map generation", with the same options and defaults, so that an AVIF
// file and an Ultra HDR JPEG file made from the same renditions hold the
// same gain map. A nil o uses DefaultGainMapOptions.
//
// sdr is the base image, with samples encoded by the sRGB transfer
// function in the primaries o.Primaries, the encoding of an SDR image in
// both sRGB and Display P3; any image.Image will do, and its alpha is
// ignored in generating the gain map, though EncodeGainMap keeps it. hdr
// has linear-light samples with 1.0 at the SDR white point, as
// HDRImage.Linear and GainMapImage.HDR return them; it is converted to
// o.Primaries if it has others, without changing hdr, and a colour outside
// their gamut counts its negative samples as 0. The two must have the same
// width and height, and hdr's samples must be finite. GenerateGainMap does
// not invent HDR content: an SDR image alone has none to recover.
//
// The gain map is an *image.Gray, or an *image.NRGBA for a multi-channel
// one, with bounds at the origin, of ⌈w/Scale⌉ × ⌈h/Scale⌉ pixels, each
// holding the gain of the renditions averaged in linear light over its
// area. Its metadata follows the section and the tip under "HDR Gain map
// metadata": GainMapMin and GainMapMax span the gains of the gain map,
// widened to include a gain of 1.0, Gamma and the offsets are those of o,
// HDRCapacityMin is 0 and HDRCapacityMax the greatest GainMapMax, so that a
// display shows the HDR rendition in full once its boost reaches the
// greatest gain, and UseBaseColorSpace is set.
//
// The Color of the result is the colour description that EncodeGainMap
// writes for sdr, which DecodeGainMap returns: the colour primaries of
// o.Primaries in ITU-T H.273, Table 2, the sRGB transfer characteristics
// (13), and the matrix coefficients by which EncodeHDR converts samples in
// those primaries, in the full range. The Alternate describes the HDR
// rendition by the same primaries and matrix coefficients and the PQ
// transfer characteristics (16), as avifgainmaputil convert assumes when
// it is given none (ConvertCommand::Run in
// apps/avifgainmaputil/convert_command.cc of libavif v1.4.2); a caller
// that knows more, such as the content light level, sets it before
// calling EncodeGainMap.
//
// GenerateGainMap returns an error for invalid options, renditions of
// different sizes, or samples outside those ranges, and an
// UnsupportedError, before it reads a pixel, when the linear version of
// sdr or the accumulators of the gain map would take more bytes than an
// int counts. It converts sdr, and hdr when its primaries differ, to
// linear images of 12 bytes per pixel, and takes time in proportion to
// the number of pixels.
func GenerateGainMap(sdr image.Image, hdr *LinearImage, o *GainMapOptions) (*GainMapImage, error) {
	opts := DefaultGainMapOptions()
	if o != nil {
		opts = *o
	}
	p := opts.Primaries
	if p == 0 {
		p = BT709
	}
	if !p.valid() {
		return nil, errors.New("avif: unknown primaries of the SDR rendition")
	}
	if sdr == nil || hdr == nil {
		return nil, errors.New("avif: no SDR or HDR rendition")
	}
	s, err := hdrcolor.FromSRGB(sdr, hdrcolor.Primaries(p))
	if err != nil {
		return nil, publicError(err)
	}
	h := hdr.internal()
	if hdr.Primaries != p {
		if !hdr.Primaries.valid() {
			return nil, errors.New("avif: unknown primaries of the HDR rendition")
		}
		h = &hdrcolor.Image{Pix: slices.Clone(hdr.Pix), Stride: hdr.Stride, Rect: hdr.Rect, Primaries: hdrcolor.Primaries(hdr.Primaries)}
		if err := hdrcolor.ConvertPrimaries(h, hdrcolor.Primaries(p)); err != nil {
			return nil, publicError(err)
		}
	}
	gm, md, err := gainmap.Generate(s, h, &gainmap.Options{
		Scale: opts.Scale, MultiChannel: opts.MultiChannel,
		Gamma: opts.Gamma, OffsetSDR: opts.OffsetSDR, OffsetHDR: opts.OffsetHDR,
	})
	if err != nil {
		return nil, publicError(err)
	}
	cp, mc := codePoints(p)
	return &GainMapImage{
		Base:      sdr,
		Color:     Color{CICP: CICP{ColorPrimaries: cp, TransferCharacteristics: cicpSRGB, MatrixCoefficients: mc, FullRange: true}},
		GainMap:   gm,
		Metadata:  publicMetadata(md),
		Alternate: Color{CICP: CICP{ColorPrimaries: cp, TransferCharacteristics: cicpPQ, MatrixCoefficients: mc, FullRange: true}},
	}, nil
}

// valid reports whether p is one of the primaries the package names.
func (p Primaries) valid() bool { return p >= BT709 && p <= BT2100 }

// publicMetadata returns md, which internal/gainmap generated in the
// colour space of the base image, as a GainMapMetadata.
func publicMetadata(md *gainmap.Metadata) *GainMapMetadata {
	return &GainMapMetadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
		UseBaseColorSpace: true,
	}
}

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
