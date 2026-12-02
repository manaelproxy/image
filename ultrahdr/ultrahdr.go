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
	"fmt"
	"image"
	"strings"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
)

// FormatError reports that the input is not a valid JPEG image, or that
// its gain map or the metadata that describes it is invalid.
type FormatError string

func (e FormatError) Error() string { return "ultrahdr: invalid format: " + string(e) }

// UnsupportedError reports that the input is valid but uses a feature
// that the package does not decode, such as a gain map that is larger
// than the base image or a JPEG encoding that image/jpeg does not read.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "ultrahdr: unsupported feature: " + string(e) }

// ErrNoGainMap is returned by Image.HDR for an image without a gain map,
// which a display shows as its base image.
var ErrNoGainMap = errors.New("ultrahdr: image has no gain map")

// Primaries names the red, green and blue primaries of an image. All of
// them have the D65 white point.
type Primaries uint8

// The primaries that the package recognises in a colour profile.
const (
	// BT709 is the primaries of ITU-R BT.709, which sRGB also uses.
	BT709 Primaries = iota + 1
	// DisplayP3 is the primaries of Display P3, which Ultra HDR v1.1,
	// "Color profile", recommends for the base image.
	DisplayP3
	// BT2100 is the primaries of ITU-R BT.2100, the same as those of
	// ITU-R BT.2020.
	BT2100
)

func (p Primaries) String() string {
	if p == 0 {
		return "unknown"
	}
	return hdrcolor.Primaries(p).String()
}

// valid reports whether p is one of the named primaries.
func (p Primaries) valid() bool { return p >= BT709 && p <= BT2100 }

// ReferenceWhite is the luminance, in cd/m², that LinearImage.PQ and
// LinearImage.HLG usually give to a sample of 1.0, the SDR white point:
// the HDR Reference White of ITU-R BT.2100 and Report ITU-R BT.2408,
// which libultrahdr also uses.
const ReferenceWhite = hdrcolor.ReferenceWhite

// Metadata describes how a gain map turns the base image into the HDR
// rendition, with the fields and units of the hdrgm XMP metadata of Ultra
// HDR v1.1, "HDR Gain map metadata". GainMapMin, GainMapMax,
// HDRCapacityMin and HDRCapacityMax are base-2 logarithms of boosts, not
// the boosts themselves.
//
// The per-channel fields hold the red, green and blue values in that
// order. Metadata that gives one value for every channel repeats it.
type Metadata struct {
	// GainMapMin and GainMapMax are log2 of the minimum and maximum
	// content boost, the gains that a gain map sample of 0 and 255 stands
	// for.
	GainMapMin, GainMapMax [3]float64
	// Gamma is the gamma that the gain map samples are encoded with.
	Gamma [3]float64
	// OffsetSDR and OffsetHDR are added to the base image and subtracted
	// from the result, so that black pixels have a gain.
	OffsetSDR, OffsetHDR [3]float64
	// HDRCapacityMin and HDRCapacityMax are log2 of the display boosts
	// at which the gain map starts to be applied and is applied in full.
	HDRCapacityMin, HDRCapacityMax float64
}

func (md *Metadata) internal() gainmap.Metadata {
	return gainmap.Metadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
	}
}

func publicMetadata(md *gainmap.Metadata) *Metadata {
	return &Metadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
	}
}

// Image is an Ultra HDR JPEG file as DecodeAll reads it and EncodeAll
// writes it: the base image, which is the SDR rendition, and the gain map
// that turns it into the HDR rendition, with its metadata. EncodeAll takes
// any image.Image for Base and GainMap, and ignores GainMapError.
type Image struct {
	// Base is the primary image of the file, as image/jpeg decodes it:
	// the SDR rendition, which a decoder without gain map support also
	// displays.
	Base image.Image
	// ICCProfile is the ICC profile of the primary image, which defines
	// the colour space of both renditions (Ultra HDR v1.1, "Gain map
	// generation"), or nil if it has none.
	ICCProfile []byte
	// Primaries are the primaries that ICCProfile names, or 0 when it
	// names none that the package recognises or there is none. HDR then
	// takes BT709, the primaries of sRGB, as libultrahdr does.
	Primaries Primaries
	// Exif is the Exif metadata of the primary image: the TIFF-structured
	// data that starts with its byte-order mark, "II*\x00" or "MM\x00*",
	// without the "Exif\x00\x00" identifier that its APP1 segment puts
	// before it, or nil if it has none. The gain map image has none.
	// DecodeAll returns the data of the first such segment as it is,
	// which EncodeAll rejects if it does not start with a byte-order mark.
	Exif []byte
	// XMP is the XMP packet of the primary image, serialized in UTF-8, or
	// nil if it has none. EncodeAll writes it as it is given in a file
	// without a gain map, and otherwise writes its properties into the
	// packet that holds the GContainer directory and hdrgm:Version, so it
	// then uses none of the hdrgm, Container and Item namespaces, whose
	// properties EncodeAll writes itself.
	//
	// DecodeAll returns the packet as the file holds it when the file
	// signals no gain map. When it signals one, DecodeAll leaves out the
	// properties in those namespaces, or that use them, and returns the
	// others in a packet serialized again, which holds their names, values
	// and languages but not the bytes of the file. It returns nil instead
	// when none remains, when the packet is not RDF/XML in the form that
	// EncodeAll reads, whose properties then cannot be told from the
	// container's, or when the packet serialized again would be longer
	// than the 65504 bytes that an APP1 segment holds, which a long
	// xml:lang written again with each property, or a long prefix that
	// the packet declares once written with each name, can make it. The
	// XMP of the gain map image is returned as Metadata only.
	XMP []byte
	// GainMap is the gain map image as image/jpeg decodes it, an
	// *image.Gray for a single-channel gain map or an *image.YCbCr for a
	// multi-channel one, with its bounds at the origin. It is nil when
	// the file has no gain map that can be used, which GainMapError
	// explains.
	GainMap image.Image
	// Metadata describes GainMap, and is nil when it is.
	Metadata *Metadata
	// GainMapError reports why a file whose primary image signals a gain
	// map is returned without one: the gain map or its metadata is
	// invalid, a FormatError, or uses what the package does not support,
	// an UnsupportedError, or the gain map image is truncated,
	// io.ErrUnexpectedEOF. Ultra HDR v1.1, "Handle invalid metadata", has
	// a display show the base image then. It is nil when GainMap is set,
	// and for a JPEG file that signals no gain map.
	GainMapError error
}

// HDR reconstructs the rendition of m for a display whose max display
// boost, the ratio of its HDR white point to its SDR white point, is
// maxDisplayBoost: Ultra HDR v1.1, "Use the gain map to create the adapted
// HDR rendition". The gain map is applied in full on a display whose boost
// reaches 2^HDRCapacityMax, not at all at or below 2^HDRCapacityMin, which
// shows the SDR rendition, and in proportion to log2(maxDisplayBoost) in
// between. maxDisplayBoost is at least 1, and math.Inf(1) gives the HDR
// rendition in full.
//
// The base image is converted from sRGB-encoded samples to linear light,
// and the gain map is sampled at each of its pixels with bilinear
// interpolation and applied in its colour space, as "Gain map generation"
// says that "the color profile of the SDR image defines the color space of
// the HDR image". The result has the primaries of m, BT709 when they are
// 0, and is not clipped or tone-mapped.
//
// HDR returns ErrNoGainMap when m has no gain map, and an UnsupportedError,
// before it reads a pixel, when one of its buffers would take more bytes
// than an int counts, as the package documentation describes under
// "Untrusted input". It allocates two linear images of 12 bytes per pixel
// of the base image, and up to 12 bytes per pixel of the gain map, and
// does a fixed amount of work for each pixel.
func (m *Image) HDR(maxDisplayBoost float64) (*LinearImage, error) {
	if m.GainMap == nil || m.Metadata == nil {
		return nil, ErrNoGainMap
	}
	p := m.Primaries
	if p == 0 {
		p = BT709
	}
	if !p.valid() {
		return nil, fmt.Errorf("ultrahdr: unknown primaries %d", p)
	}
	base, err := hdrcolor.FromSRGB(m.Base, hdrcolor.Primaries(p))
	if err != nil {
		return nil, publicError(err)
	}
	md := m.Metadata.internal()
	out, err := gainmap.Apply(base, m.GainMap, &md, maxDisplayBoost)
	if err != nil {
		return nil, publicError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: p}, nil
}

// publicError returns an error of internal/gainmap or internal/hdrcolor
// as one of the package.
func publicError(err error) error {
	if err == nil {
		return nil
	}
	var fe gainmap.FormatError
	var ue gainmap.UnsupportedError
	var ce hdrcolor.UnsupportedError
	switch {
	case errors.As(err, &fe):
		return FormatError(fe)
	case errors.As(err, &ue):
		return UnsupportedError(ue)
	case errors.As(err, &ce):
		return UnsupportedError(ce)
	}
	for _, prefix := range []string{"gainmap: ", "hdrcolor: "} {
		if s, ok := strings.CutPrefix(err.Error(), prefix); ok {
			return errors.New("ultrahdr: " + s)
		}
	}
	return err
}

// LinearImage is an RGB image of linear-light samples, as HDR returns it.
// Pix holds three float32 samples per pixel, red, green and blue, in rows
// of Stride samples; the pixel at (x, y) starts at
// Pix[(y-Rect.Min.Y)*Stride+(x-Rect.Min.X)*3].
//
// A sample is relative to the SDR white point, which is 1.0, and to the
// primaries that Primaries names. It is not limited to [0, 1]: an HDR
// rendition goes above 1.0 where it is brighter than SDR white, and the
// offsets of the metadata can take a sample below 0.
type LinearImage struct {
	Pix       []float32
	Stride    int
	Rect      image.Rectangle
	Primaries Primaries
}

// Bounds returns the image's bounds.
func (m *LinearImage) Bounds() image.Rectangle { return m.Rect }

// RGB returns the samples of the pixel at (x, y), or zeros outside the
// bounds.
func (m *LinearImage) RGB(x, y int) (r, g, b float32) {
	return m.internal().RGB(x, y)
}

func (m *LinearImage) internal() *hdrcolor.Image {
	return &hdrcolor.Image{Pix: m.Pix, Stride: m.Stride, Rect: m.Rect, Primaries: hdrcolor.Primaries(m.Primaries)}
}

// ConvertPrimaries converts the samples of m, in place, to the primaries
// p, and sets m.Primaries. Colours outside the gamut of p get negative
// samples, and are kept rather than clipped. BT.2100 pairs PQ and HLG
// with its own primaries, so a caller that writes BT.2100 PQ or HLG
// converts to BT2100 first. It returns an error, and changes nothing, for
// a sample that is NaN or infinite or that the conversion takes beyond
// the range of float32.
func (m *LinearImage) ConvertPrimaries(p Primaries) error {
	g := m.internal()
	if err := hdrcolor.ConvertPrimaries(g, hdrcolor.Primaries(p)); err != nil {
		return publicError(err)
	}
	m.Primaries = p
	return nil
}

// ToneMap compresses the samples of m, in place, from black to a peak of
// headroom times SDR white into the range of SDR, so that SRGB keeps the
// highlights below that peak rather than clip them. headroom is the ratio
// of the peak luminance of the content to that of SDR white, from 1 to
// 10^7, such as 1000/ReferenceWhite for content mastered to 1000 cd/m².
//
// The curve is the global operator of Reinhard et al. (2002): the
// luminance Y of each pixel becomes Y·(1 + Y/headroom²)/(1 + Y), and its
// channels are scaled with it, which keeps its chromaticity. It maps the
// peak to 1.0, leaves the shadows nearly as they are, and is the same for
// every image; a headroom of 1 changes nothing. ToneMap clips nothing:
// a channel of a saturated colour can stay above 1.0, and one outside
// the gamut below 0.
//
// The SDR rendition of an HDR image is ToneMap, ConvertPrimaries to the
// primaries of the SDR image, then SRGB, which clips what remains and
// counts it. ToneMap returns an error, and changes nothing, for a headroom
// outside its range or a sample that is NaN or infinite.
func (m *LinearImage) ToneMap(headroom float64) error {
	return publicError(hdrcolor.ToneMap(m.internal(), headroom))
}

// SRGB encodes m as SDR, in its primaries: each sample is clipped to
// [0, 1], from black to SDR white, and encoded with the sRGB transfer
// function. It returns the image and the number of samples it clipped.
// Nothing is tone-mapped; ToneMap does that first.
func (m *LinearImage) SRGB() (*image.RGBA64, int, error) {
	out, n, err := m.internal().SRGB()
	return out, n, publicError(err)
}

// PQ encodes m as a PQ signal, ITU-R BT.2100, Table 4, in its primaries,
// with a sample of 1.0 at white cd/m², ReferenceWhite being the usual
// value. Samples outside the range of PQ, below 0 or above 10000 cd/m²,
// are clipped, and their number returned.
func (m *LinearImage) PQ(white float64) (*image.RGBA64, int, error) {
	out, n, err := m.internal().PQ(white)
	return out, n, publicError(err)
}

// HLG encodes m as an HLG signal, ITU-R BT.2100, Table 5, in its
// primaries, with a sample of 1.0 at white cd/m², rendered by the inverse
// of the HLG OOTF for a display of nominal peak luminance peak; libultrahdr
// uses ReferenceWhite on a display of 1000 cd/m². Samples that the signal
// cannot carry are clipped, and their number returned.
func (m *LinearImage) HLG(white, peak float64) (*image.RGBA64, int, error) {
	out, n, err := m.internal().HLG(white, peak)
	return out, n, publicError(err)
}
