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

// Package gainmap applies an HDR gain map: given a base rendition, a gain
// map image and the metadata that describes it, it reconstructs the
// alternate rendition for a display of a given boost, as the "Display"
// section of the Ultra HDR Image Format v1.1 defines it.
//
// The package is written from the Android specification, cited by heading
// because its headings are not numbered, and from libultrahdr where the
// specification leaves a detail open; CONTRIBUTING.md explains why
// ISO 21496-1 is not used. It is internal, for the Ultra HDR JPEG decoder,
// which parses the XMP or ISO 21496-1 metadata into a Metadata.
//
// # Samples
//
// An Image holds linear-light RGB samples as float32, with the colour
// primaries they are relative to. A sample value of 1.0 is the SDR white
// point, the brightest white of an SDR rendition: the gain map formulas
// relate the two renditions to each other, not to an absolute luminance.
// The conversions to and from PQ and HLG, which do carry absolute
// luminance, take the luminance of that white as a parameter, and
// ReferenceWhite, 203 cd/m², is the HDR Reference White of ITU-R BT.2100
// and BT.2408, which libultrahdr also uses.
//
// Samples are not clipped. A reconstructed HDR rendition goes above 1.0
// where it is brighter than SDR white, and can go below 0.0 where the
// offsets make it so, or outside the gamut after ConvertPrimaries.
// Image.SRGB, Image.PQ and Image.HLG clip to the range their signal can
// carry, and return how many samples they clipped, so that the caller
// knows; none of them tone-maps.
//
// # Application
//
// Apply samples the gain map at each pixel of the base image with bilinear
// interpolation, the least the specification allows when the two differ
// in size, converts the result to a gain per channel for the weight that
// Weight derives from the display's boost, and multiplies the base by it.
// The work is a fixed number of operations per pixel of the base image,
// and the gain map may be no larger than the base image, so time and
// memory are proportional to the size of the base image.
//
// # Patents
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it.
package gainmap
