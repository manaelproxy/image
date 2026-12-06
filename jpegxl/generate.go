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

package jpegxl

import (
	"errors"
	"image"
	"slices"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
)

// GainMapOptions are the choices that Ultra HDR v1.1, "Gain map
// generation", leaves to the encoder, for GenerateGainMap, as
// avif.GainMapOptions and ultrahdr.GainMapOptions hold them.
// DefaultGainMapOptions returns the ones that section recommends; a
// GainMapOptions is best made from them, since its zero value has a Scale
// and a Gamma that GenerateGainMap rejects.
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
// generation", recommends in its tips, which avif.DefaultGainMapOptions
// and ultrahdr.DefaultGainMapOptions return too: a single-channel gain
// map of a quarter of the base image's width and height, a gamma of 1.0
// and offsets of 1/64, for an SDR rendition in BT709 primaries.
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
// avif.GenerateGainMap and ultrahdr.GenerateGainMap do, by the formulas
// of Ultra HDR v1.1, "Gain map generation", with the same options and
// defaults, so that a JPEG XL file, an AVIF file and an Ultra HDR JPEG
// file made from the same renditions hold the same gain map. A nil o uses
// DefaultGainMapOptions.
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
// The gain map is an *image.Gray, or an opaque *image.NRGBA for a
// multi-channel one, with bounds at the origin, of ⌈w/Scale⌉ × ⌈h/Scale⌉
// pixels, each holding the gain of the renditions averaged in linear
// light over its area. Its metadata follows the section and the tip under
// "HDR Gain map metadata": GainMapMin and GainMapMax span the gains of
// the gain map, widened to include a gain of 1.0, Gamma and the offsets
// are those of o, HDRCapacityMin is 0 and HDRCapacityMax the greatest
// GainMapMax, so that a display shows the HDR rendition in full once its
// boost reaches the greatest gain, and UseBaseColorSpace is set. The base
// rendition is the SDR one: the metadata has no backward direction.
//
// The Color of the result describes sdr as Encode writes an sRGB image
// when the primaries are BT709: an RGB colour space, the D65 white point,
// those primaries, the sRGB transfer function, the relative rendering
// intent and an intensity target of 255. The Alternate describes the HDR
// rendition by the same primaries and the PQ transfer function, as
// avif.GenerateGainMap does; a caller that knows more sets it before
// calling EncodeGainMap. Encode writes a greyscale image as greyscale,
// which names no primaries, so a greyscale base in primaries other than
// BT709 is an UnsupportedError from EncodeGainMap.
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
		return nil, errors.New("jpegxl: unknown primaries of the SDR rendition")
	}
	if sdr == nil || hdr == nil {
		return nil, errors.New("jpegxl: no SDR or HDR rendition")
	}
	s, err := hdrcolor.FromSRGB(sdr, hdrcolor.Primaries(p))
	if err != nil {
		return nil, publicError(err)
	}
	h := hdr.internal()
	if hdr.Primaries != p {
		if !hdr.Primaries.valid() {
			return nil, errors.New("jpegxl: unknown primaries of the HDR rendition")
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
		return nil, gainMapError(err)
	}
	return &GainMapImage{
		Base:      sdr,
		Color:     described(p, TransferFunctionSRGB),
		GainMap:   gm,
		Metadata:  metadataFrom(*md, true),
		Alternate: described(p, TransferFunctionPQ),
	}, nil
}

// valid reports whether p is one of the primaries the package names.
func (p Primaries) valid() bool { return p >= BT709 && p <= BT2100 }

// described returns the colour encoding of an RGB image in primaries p
// and transfer function tf, with the relative rendering intent and the
// intensity target of 255 that Encode writes for sRGB.
func described(p Primaries, tf TransferFunction) Color {
	c := Color{
		ColorSpace:       ColorSpaceRGB,
		WhitePoint:       WhitePointD65,
		TransferFunction: tf,
		RenderingIntent:  RenderingIntentRelative,
		ToneMapping:      ToneMapping{IntensityTarget: 255},
	}
	switch p {
	case DisplayP3:
		c.ColorPrimaries = ColorPrimariesP3
	case BT2100:
		c.ColorPrimaries = ColorPrimariesBT2100
	default:
		c.ColorPrimaries = ColorPrimariesSRGB
	}
	return c
}
