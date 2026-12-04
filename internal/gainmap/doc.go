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

// Package gainmap generates and applies HDR gain maps. Given an SDR and an
// HDR rendition of an image, it computes a gain map and the metadata that
// describes it, as the "Gain map generation" section of the Ultra HDR
// Image Format v1.1 defines it; given a base rendition, a gain map image
// and its metadata, it reconstructs the alternate rendition for a display
// of a given boost, as the "Display" section defines it.
//
// The package is written from the Android specification, cited by heading
// because its headings are not numbered, and from libultrahdr where the
// specification leaves a detail open; CONTRIBUTING.md explains why
// ISO 21496-1 is not used. It is internal, for the Ultra HDR JPEG decoder,
// which parses the XMP or ISO 21496-1 metadata into a Metadata, and the
// Ultra HDR JPEG encoder, which writes the Metadata that Generate returns.
//
// ParseISO and AppendISO read and write the binary ISO 21496-1 metadata,
// in the byte layout that libultrahdr reads and writes, as a payload
// without framing: each container puts its own before it, as Ultra HDR
// puts the namespace of its APP2 segment, and decides what may follow it.
// ToISO converts a Metadata to the fractions that the payload holds, the
// nearest to each value.
//
// # Samples
//
// The renditions are hdrcolor.Image values: linear-light RGB samples as
// float32, relative to their primaries and to the SDR white point, which
// is 1.0, so that the gain map formulas relate the two renditions to each
// other rather than to an absolute luminance. internal/hdrcolor converts
// them to and from sRGB, PQ and HLG, converts their primaries, and
// tone-maps them; this package does none of that.
//
// Samples are not clipped. A reconstructed HDR rendition goes above 1.0
// where it is brighter than SDR white, and can go below 0.0 where the
// offsets make it so. The encoders of internal/hdrcolor clip, and count
// what they clip.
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
// # Generation
//
// Generate takes both renditions: the SDR one, which becomes the base
// image, and the HDR one, the target that the gain map reproduces. It
// does not invent HDR content. Given only an SDR image there is nothing to
// recover, and an HDR rendition made from it by expanding its range is a
// tone-mapping choice that the caller makes before calling Generate.
//
// The specification leaves a number of choices to the encoder. Options
// holds those a caller may want to change, and DefaultOptions sets them to
// the specification's tips: a single-channel gain map of a quarter of the
// base image's width and height, a gamma of 1.0 and offsets of 1/64.
// Generate derives the rest from the renditions, as its documentation
// details: the range of the gain map is the range of the gains it holds,
// widened to include a gain of 1.0, and the HDR capacity is set so that a
// display shows the HDR rendition in full once its boost reaches the
// greatest gain. A gain map smaller than the base image holds the gain of
// the renditions averaged, in linear light, over the area of each of its
// pixels.
//
// The error of the HDR rendition that Apply reconstructs at full weight
// comes from three places.
//
//   - Quantisation. A recovery value is stored in 8 bits, so it is off by
//     at most 1/510, which moves the log2 gain of a gain map of range
//     GainMapMax - GainMapMin by up to that range times
//     (1/510)^(1/Gamma) for a Gamma of 1 or more, and
//     1 - (1 - 1/510)^(1/Gamma) for a smaller one. At the default Gamma
//     of 1.0 and a range of 4 stops, (HDR + OffsetHDR) comes back within
//     0.55% of itself. This bound is reached, and the tests check it.
//   - Resolution. A gain map smaller than the base image holds one gain
//     for each of its pixels, which Apply interpolates. Where the gain
//     changes within that area, at the edge of a highlight, the gain of a
//     base pixel is not its own, and the error has no bound but the range
//     of the gain map.
//   - Channels. A single-channel gain map holds the gain of the
//     luminance, which Apply gives every channel, so the reconstructed
//     HDR rendition has the colour of the SDR one, changed only by the
//     offsets; a multi-channel gain map keeps the colour of the HDR one.
//
// The samples themselves are float32, whose rounding is far below these,
// and a JPEG encoder that compresses the gain map adds its own error,
// which the specification leaves to it.
//
// # Patents
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it.
package gainmap
