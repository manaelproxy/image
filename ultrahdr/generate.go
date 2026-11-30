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

package ultrahdr

import (
	"errors"
	"image"
	"slices"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
)

// GainMapOptions are the choices that Ultra HDR v1.1, "Gain map
// generation", leaves to the encoder, for GenerateGainMap.
// DefaultGainMapOptions returns the ones that section recommends; a
// GainMapOptions is best made from them, since its zero value has a Scale
// and a Gamma that GenerateGainMap rejects.
type GainMapOptions struct {
	// Primaries are those of the SDR rendition, which the HDR rendition
	// is converted to when it has others, since "the color profile of
	// the SDR image defines the color space of the HDR image". 0 means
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
// generation", recommends in its tips: a single-channel gain map of a
// quarter of the base image's width and height, a gamma of 1.0 and offsets
// of 1/64, for an SDR rendition in BT709 primaries.
func DefaultGainMapOptions() GainMapOptions {
	d := gainmap.DefaultOptions()
	return GainMapOptions{
		Primaries: BT709, Scale: d.Scale, MultiChannel: d.MultiChannel,
		Gamma: d.Gamma, OffsetSDR: d.OffsetSDR, OffsetHDR: d.OffsetHDR,
	}
}

// GenerateGainMap computes the gain map that turns sdr, the SDR rendition,
// into hdr, the HDR rendition of the same image, and returns an Image of
// sdr with that gain map and its metadata, for EncodeAll to write: Ultra
// HDR v1.1, "Gain map generation". A nil o uses DefaultGainMapOptions.
//
// sdr is the base image, with samples encoded by the sRGB transfer
// function in the primaries o.Primaries, the encoding of an SDR image in
// both sRGB and Display P3; any image.Image will do, and its alpha is
// ignored. hdr has linear-light samples with 1.0 at the SDR white point,
// as FromPQ and FromHLG return them and Image.HDR does; it is converted to
// o.Primaries if it has others, without changing hdr, and a colour outside
// their gamut counts its negative samples as 0. The two must have the same
// width and height, since "The SDR and HDR images must be the same
// resolution", and hdr's samples must be finite. GenerateGainMap does not
// invent HDR content: an SDR image alone has none to recover.
//
// The gain map is an *image.Gray, or an *image.NRGBA for a multi-channel
// one, with bounds at the origin, of ⌈w/Scale⌉ × ⌈h/Scale⌉ pixels, each
// holding the gain of the renditions averaged in linear light over its
// area. Its metadata follows the section and the tip under "HDR Gain map
// metadata": GainMapMin and GainMapMax span the gains of the gain map,
// widened to include a gain of 1.0, Gamma and the offsets are those of o,
// HDRCapacityMin is 0 and HDRCapacityMax the greatest GainMapMax, so that a
// display shows the HDR rendition in full once its boost reaches the
// greatest gain. The returned Image has the Primaries of o and no ICC
// profile, which a caller with primaries other than BT709 sets before
// calling EncodeAll.
//
// GenerateGainMap returns an error for invalid options, renditions of
// different sizes, or samples outside those ranges, and an
// UnsupportedError, before it reads a pixel, when the linear version of
// sdr or the accumulators of the gain map would take more bytes than an
// int counts, as the package documentation describes under "Untrusted
// input". It converts sdr, and
// hdr when its primaries differ, to linear images of 12 bytes per pixel,
// and takes time in proportion to the number of pixels.
func GenerateGainMap(sdr image.Image, hdr *LinearImage, o *GainMapOptions) (*Image, error) {
	opts := DefaultGainMapOptions()
	if o != nil {
		opts = *o
	}
	p := opts.Primaries
	if p == 0 {
		p = BT709
	}
	if !p.valid() {
		return nil, errors.New("ultrahdr: unknown primaries of the SDR rendition")
	}
	if sdr == nil || hdr == nil {
		return nil, errors.New("ultrahdr: no SDR or HDR rendition")
	}
	s, err := hdrcolor.FromSRGB(sdr, hdrcolor.Primaries(p))
	if err != nil {
		return nil, publicError(err)
	}
	h := hdr.internal()
	if hdr.Primaries != p {
		if !hdr.Primaries.valid() {
			return nil, errors.New("ultrahdr: unknown primaries of the HDR rendition")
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
	return &Image{Base: sdr, Primaries: p, GainMap: gm, Metadata: publicMetadata(md)}, nil
}

// FromPQ converts an image whose samples are a PQ signal, ITU-R BT.2100,
// Table 4, in the primaries p, to linear light with a sample of 1.0 at
// white cd/m², ReferenceWhite being the usual value, for GenerateGainMap.
// It is the inverse of LinearImage.PQ. white is from 1 to 10^7. Alpha is
// ignored. FromPQ returns an UnsupportedError, before it reads a pixel,
// for an image whose linear version, of 12 bytes per pixel, would take
// more bytes than an int counts.
func FromPQ(m image.Image, p Primaries, white float64) (*LinearImage, error) {
	if !p.valid() {
		return nil, errors.New("ultrahdr: unknown primaries")
	}
	out, err := hdrcolor.FromPQ(m, hdrcolor.Primaries(p), white)
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: p}, nil
}

// FromHLG converts an image whose samples are an HLG signal, ITU-R
// BT.2100, Table 5, in the primaries p, to linear light with a sample of
// 1.0 at white cd/m², rendered by the HLG OOTF for a display of nominal
// peak luminance peak, for GenerateGainMap. It is the inverse of
// LinearImage.HLG; libultrahdr uses ReferenceWhite on a display of
// 1000 cd/m². white and peak are from 1 to 10^7. Alpha is ignored.
// FromHLG returns an UnsupportedError, before it reads a pixel, for an
// image whose linear version, of 12 bytes per pixel, would take more bytes
// than an int counts.
func FromHLG(m image.Image, p Primaries, white, peak float64) (*LinearImage, error) {
	if !p.valid() {
		return nil, errors.New("ultrahdr: unknown primaries")
	}
	out, err := hdrcolor.FromHLG(m, hdrcolor.Primaries(p), white, peak)
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: p}, nil
}
